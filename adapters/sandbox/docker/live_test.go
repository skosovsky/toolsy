//go:build integration

package docker

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy/exectool"
)

// Only test fixtures read this flag. The library requires an explicit option.
func integrationOptions(t *testing.T, opts ...Option) ([]Option, bool) {
	t.Helper()
	if os.Getenv("TOOLSY_DEV_NO_CGROUPS") != "1" {
		return opts, false
	}
	strict, err := New(opts...)
	require.NoError(t, err)
	info, err := strict.client.Info(t.Context(), client.InfoOptions{})
	require.NoError(t, err)
	if info.Info.CgroupDriver != "none" {
		return opts, false
	}
	_, err = strict.Run(t.Context(), exectool.RunRequest{Language: "python", Code: "print(1)"})
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	t.Log("development only: daemon has no cgroups; strict mode refused execution")
	return append(opts, WithDevelopmentCgroupFallback()), true
}

// TestIntegrationDockerProfile requires a running local Linux Docker daemon and all
// six pinned images already installed. Unit assertions do not prove isolation.
func TestIntegrationDockerProfile(t *testing.T) {
	t.Run("current", func(t *testing.T) { verifyProfile(t, nil) })
	t.Run("previous", func(t *testing.T) {
		verifyProfile(t, map[string]string{
			"bash":   "bash@sha256:49b882089531d6457c176fd8b0268c732b45a9312a76fe0a28901867edfceee0",   // bash:5.2
			"node":   "node@sha256:83d923b3c7447fd998cbada9d918d67f64efc7375a104f4ce681f0e8cd496400",   // node:22-alpine
			"python": "python@sha256:66efe2080936ef8bc36355278e0df15159d1287a020af34176d0079e9b8d4586", // python:3.11-alpine
		})
	})
}

func verifyProfile(t *testing.T, images map[string]string) {
	// Arrange.
	workspace := t.TempDir()
	opts, development := integrationOptions(t, WithWorkspaceRoot(workspace), WithImageMapping(images))
	sb, err := New(opts...)
	require.NoError(t, err)
	for _, tc := range []struct{ language, code, stdout string }{
		{"python", "print('python-ok')", "python-ok\n"},
		{"bash", "printf 'bash-ok\\n'", "bash-ok\n"},
		{"node", "console.log('node-ok')", "node-ok\n"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			// Act.
			result, err := sb.Run(ctx, exectool.RunRequest{Language: tc.language, Code: tc.code})
			// Assert.
			require.NoError(t, err)
			require.Equal(t, 0, result.ExitCode)
			require.Equal(t, tc.stdout, result.Stdout)
		})
	}
	t.Run("restrictions", func(t *testing.T) {
		// Arrange.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		code := `import os, socket
assert os.getuid() == 65534
status = open('/proc/self/status').read()
assert 'CapEff:\t0000000000000000' in status
assert 'NoNewPrivs:\t1' in status
assert 'Seccomp:\t2' in status
shm = os.statvfs('/dev/shm')
assert shm.f_blocks * shm.f_frsize == 33554432
for path in ['/workspace/main.py','/rootfs-probe']:
    try:
        open(path,'w').write('bad')
    except OSError:
        pass
    else:
        raise AssertionError(path+' writable')
open('/tmp/scratch','w').write('ok')
for _, name in socket.if_nameindex():
    if name != 'lo':
        assert not int(open('/sys/class/net/'+name+'/flags').read(),16) & 1, name
assert not open('/proc/net/route').read().splitlines()[1:]
assert os.statvfs('/workspace').f_flag & os.ST_RDONLY
`
		if !development {
			code += `assert open('/sys/fs/cgroup/memory.max').read().strip() == '268435456'
assert open('/sys/fs/cgroup/memory.swap.max').read().strip() == '0'
assert open('/sys/fs/cgroup/pids.max').read().strip() == '64'
assert open('/sys/fs/cgroup/cpu.max').read().strip() == '100000 100000'
`
		}
		code += `try:
    with open('/tmp/fill','wb') as f:
        for i in range(40):
            f.write(b'x' * (1 << 20))
except OSError:
    pass
else:
    raise AssertionError('tmpfs unbounded')
print('restrictions-ok')`
		// Act.
		result, err := sb.Run(ctx, exectool.RunRequest{Language: "python", Code: code})
		// Assert.
		require.NoError(t, err)
		require.Equal(t, 0, result.ExitCode, result.Stderr)
		require.Equal(t, "restrictions-ok\n", result.Stdout)
	})
	t.Run("output-limit", func(t *testing.T) {
		// Arrange.
		p := DefaultPolicy()
		p.OutputBytes = 1024
		limited, err := New(append(opts, WithPolicy(p))...)
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// Act.
		_, err = limited.Run(ctx, exectool.RunRequest{Language: "python", Code: "print('x' * 2048)"})
		// Assert.
		require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	})
}

func TestIntegrationDockerOCIRuntime(t *testing.T) {
	// Arrange. Ask Docker for an explicit runtime, preferring gVisor when installed.
	opts, _ := integrationOptions(t, WithWorkspaceRoot(t.TempDir()))
	probe, err := New(opts...)
	require.NoError(t, err)
	caps, err := probe.Capabilities(t.Context())
	require.NoError(t, err)
	name := caps.Runtime
	if slices.Contains(caps.Runtimes, "runsc") {
		name = "runsc"
	}
	t.Logf("explicit runtime %s", name)
	sb, err := New(append(opts, WithOCIRuntime(name))...)
	require.NoError(t, err)
	// Act.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	result, err := sb.Run(
		ctx,
		exectool.RunRequest{Language: "python", Code: "import os; assert os.getuid() == 65534; print('runtime-ok')"},
	)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, 0, result.ExitCode, result.Stderr)
	require.Equal(t, "runtime-ok\n", result.Stdout)
}

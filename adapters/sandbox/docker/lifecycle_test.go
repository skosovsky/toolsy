//go:build integration

package docker

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy/exectool"
)

type lifecycleClient struct {
	*client.Client

	mode                   string
	starts                 int
	id                     string
	cancel                 context.CancelFunc
	killBound, removeBound bool
}

func hasCleanupBudget(ctx context.Context) bool {
	deadline, ok := ctx.Deadline()
	return ok && ctx.Err() == nil && time.Until(deadline) > 0 && time.Until(deadline) <= cleanupTimeout
}

func (c *lifecycleClient) ContainerStart(
	ctx context.Context,
	id string,
	opts client.ContainerStartOptions,
) (client.ContainerStartResult, error) {
	c.starts++
	c.id = id
	r, err := c.Client.ContainerStart(ctx, id, opts)
	if err == nil && c.mode == "cancel" {
		c.cancel()
	}
	return r, err
}

func (c *lifecycleClient) ContainerKill(
	ctx context.Context,
	id string,
	signal client.ContainerKillOptions,
) (client.ContainerKillResult, error) {
	c.killBound = hasCleanupBudget(ctx)
	return c.Client.ContainerKill(ctx, id, signal)
}

func (c *lifecycleClient) ContainerRemove(
	ctx context.Context,
	id string,
	opts client.ContainerRemoveOptions,
) (client.ContainerRemoveResult, error) {
	c.removeBound = hasCleanupBudget(ctx)
	r, err := c.Client.ContainerRemove(ctx, id, opts)
	if err == nil && c.mode == "frame" {
		err = errors.New("synthetic lost removal confirmation")
	}
	return r, err
}

type partialFrame struct {
	io.Reader
	io.Closer
}

func (c *lifecycleClient) ContainerLogs(
	ctx context.Context,
	id string,
	opts client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	stream, err := c.Client.ContainerLogs(ctx, id, opts)
	if err == nil && c.mode == "frame" {
		return &partialFrame{Reader: io.LimitReader(stream, 3), Closer: stream}, nil
	}
	return stream, err
}

func TestIntegrationDockerLifecycle(t *testing.T) {
	// Arrange. Hold the guest open in the interruption cases.
	native, err := client.New(client.WithHostFromEnv())
	require.NoError(t, err)
	defer native.Close()
	require.True(t, strings.HasPrefix(native.DaemonHost(), "unix://"))
	for _, tc := range []struct{ mode, code string }{
		{"exit", `import sys
with open("input.txt") as f: print(f.read())
try:
    open("input.txt","w")
except OSError:
    pass
else:
    raise AssertionError("writable input")
print("err",file=sys.stderr)
sys.exit(17)`},
		{"cancel", "import time; time.sleep(30)"},
		{"frame", "import time; print('line',flush=True); time.sleep(30)"},
		{"overflow", "import time; print('x'*8192,flush=True); time.sleep(30)"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			root := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			observer := &lifecycleClient{Client: native, mode: tc.mode, cancel: cancel}
			p := DefaultPolicy()
			p.OutputBytes = 1024
			opts, _ := integrationOptions(t, WithWorkspaceRoot(root), WithClient(observer), WithPolicy(p))
			sb, e := New(opts...)
			require.NoError(t, e)
			// Act.
			result, e := sb.Run(
				ctx,
				exectool.RunRequest{
					Language: "python",
					Code:     tc.code,
					Files:    map[string][]byte{"input.txt": []byte("out")},
				},
			)
			// Assert. Check the actual daemon, even after a lost acknowledgement.
			require.Equal(t, 1, observer.starts)
			require.True(t, observer.removeBound)
			verify, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			_, inspectErr := native.ContainerInspect(verify, observer.id, client.ContainerInspectOptions{})
			require.True(t, errdefs.IsNotFound(inspectErr), "%v", inspectErr)
			files, readErr := os.ReadDir(root)
			require.NoError(t, readErr)
			require.Empty(t, files)
			t.Logf(
				"API=%s starts=%d killDeadline=%t removeDeadline=%t containers=0 directories=0",
				native.ClientVersion(),
				observer.starts,
				observer.killBound,
				observer.removeBound,
			)
			if tc.mode == "exit" {
				require.NoError(t, e)
				require.Equal(t, 17, result.ExitCode)
				require.Equal(t, "out\n", result.Stdout)
				require.Equal(t, "err\n", result.Stderr)
				return
			}
			require.True(t, observer.killBound)
			require.Empty(t, result.Stdout)
			require.Empty(t, result.Stderr)
			if tc.mode == "cancel" {
				require.ErrorIs(t, e, context.Canceled)
				return
			}
			require.ErrorIs(t, e, exectool.ErrSandboxFailure)
			if tc.mode == "frame" {
				require.ErrorIs(t, e, io.ErrUnexpectedEOF)
				var cleanup *exectool.CleanupError
				require.ErrorAs(t, e, &cleanup)
			}
		})
	}
}

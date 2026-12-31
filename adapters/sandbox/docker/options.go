package docker

import (
	"strconv"
	"time"

	"github.com/moby/moby/api/types/container"
)

const (
	languageBash   = "bash"
	languagePython = "python"
)

// Runtime describes a language-specific Docker execution template.
type Runtime struct {
	Image      string
	Command    []string
	ScriptName string
}

// Policy contains mandatory limits. Zero/negative limits are rejected.
// Workspace is immutable; TmpBytes limits /tmp and, independently, /dev/shm.
type Policy struct {
	MemoryBytes int64
	CPUQuota    int64
	PIDs        int64
	TmpBytes    int64
	OutputBytes int
	InputBytes  int
	MaxFiles    int
	LogTimeout  time.Duration
}

// DefaultPolicy disables networking and bounds memory, CPU, processes and writable scratch.
func DefaultPolicy() Policy {
	const (
		defaultMemory   = 256 << 20
		defaultCPUQuota = 100000
		defaultPIDs     = 64
		defaultTmp      = 32 << 20
		defaultOutput   = 8 << 20
		defaultInput    = 64 << 20
		defaultFiles    = 256
	)
	return Policy{
		MemoryBytes: defaultMemory,
		CPUQuota:    defaultCPUQuota,
		PIDs:        defaultPIDs,
		TmpBytes:    defaultTmp,
		OutputBytes: defaultOutput,
		InputBytes:  defaultInput,
		MaxFiles:    defaultFiles,
		LogTimeout:  logsTimeout,
	}
}

// Option configures the Docker sandbox.
type Option func(*options)
type options struct {
	runtimes            map[string]Runtime
	policy              Policy
	workspaceRoot       string
	client              Client
	clientSet           bool
	developmentFallback bool
	ociRuntime          *string
}

// WithDevelopmentCgroupFallback allows trusted development code on daemons
// reporting no cgroup driver. Memory, swap, CPU and PID limits then do not
// apply. Never use it for untrusted code or in production.
func WithDevelopmentCgroupFallback() Option {
	return func(o *options) { o.developmentFallback = true }
}

// WithPolicy selects bounds; CPUQuota is microseconds per 100ms period.
func WithPolicy(policy Policy) Option { return func(o *options) { o.policy = policy } }

// WithWorkspaceRoot selects a local directory visible at the SAME path to the Docker daemon.
// A remote daemon cannot use this adapter's immutable local workspace contract.
func WithWorkspaceRoot(root string) Option { return func(o *options) { o.workspaceRoot = root } }

// WithImageMapping overrides runtime images. Images must support the unprivileged readonly profile.
func WithImageMapping(images map[string]string) Option {
	return func(o *options) {
		for language, image := range images {
			r := o.runtimes[language]
			r.Image = image
			o.runtimes[language] = r
		}
	}
}

// WithMemoryLimit selects a cgroup memory bound; nonpositive values are rejected.
func WithMemoryLimit(bytes int64) Option { return func(o *options) { o.policy.MemoryBytes = bytes } }

// WithClient injects a non-nil client. Info must truthfully report the cgroup driver and capabilities;
// the client must target a local daemon with access to the workspace paths.
func WithClient(client Client) Option {
	return func(o *options) { o.client = client; o.clientSet = true }
}

func defaultRuntimes() map[string]Runtime {
	return map[string]Runtime{
		languageBash: {
			Image:      "bash@sha256:86e6fc84d9b6aee1501da6eeaf3b5c89b7c3dc2b57de12fa4c642d02f8b66fd1", // bash:5.3.20
			Command:    []string{languageBash, "/workspace/main.sh"},
			ScriptName: "main.sh",
		},
		"node": {
			Image:      "node@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33", // node:26.15.1-alpine
			Command:    []string{"node", "/workspace/main.js"},
			ScriptName: "main.js",
		},
		languagePython: {
			Image:      "python@sha256:13776e2caf0d34b5e76aedb7cec8682d4912b694e2cfda15ec7391124c1d211b", // python:3.15.3-alpine
			Command:    []string{languagePython, "/workspace/main.py"},
			ScriptName: "main.py",
		},
	}
}
func hostConfig(p Policy, workspace string, enforceCgroups bool) *container.HostConfig {
	const cpuPeriod = 100000
	var hc container.HostConfig
	hc.NetworkMode = "none"
	hc.ReadonlyRootfs = true
	hc.ShmSize = p.TmpBytes
	hc.CapDrop = []string{"ALL"}
	hc.SecurityOpt = []string{"no-new-privileges:true"}
	hc.Binds = []string{workspace + ":/workspace:ro"}
	hc.Tmpfs = map[string]string{
		"/tmp": "rw,noexec,nosuid,nodev,size=" + strconv.FormatInt(p.TmpBytes, 10) + ",mode=1777",
	}
	hc.LogConfig.Type = "json-file"
	if enforceCgroups {
		hc.Memory = p.MemoryBytes
		hc.MemorySwap = p.MemoryBytes
		hc.CPUPeriod = cpuPeriod
		hc.CPUQuota = p.CPUQuota
		hc.PidsLimit = &p.PIDs
	}
	return &hc
}

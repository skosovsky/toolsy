package docker

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/moby/moby/client"
)

const noCgroupDriver = "none"

var runtimeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// WithOCIRuntime selects a registered Docker runtime by name, for example
// "runsc". Selection is host-owned and never falls back to a different runtime.
func WithOCIRuntime(name string) Option {
	return func(o *options) { o.ociRuntime = &name }
}

// Capabilities is a snapshot of the configured profile and the daemon's report.
// Ready does not guarantee image availability or successful container startup.
// Missing lists unmet requirements. DevelopmentFallback marks an active exception.
type Capabilities struct {
	Runtime               string
	Runtimes              []string
	CgroupDriver          string
	CgroupVersion         string
	CgroupLimitsSupported bool
	DevelopmentFallback   bool
	Ready                 bool
	Missing               []string
}

// Capabilities checks policy prerequisites without creating a workspace or
// container. An incompatible daemon returns diagnostics and a nil error.
func (s *Sandbox) Capabilities(ctx context.Context) (Capabilities, error) {
	result, err := s.client.Info(ctx, client.InfoOptions{})
	if err != nil {
		return Capabilities{}, classifySetupError(ctx, err, "daemon capabilities")
	}
	info := result.Info
	var caps Capabilities
	caps.Runtime = info.DefaultRuntime
	if s.ociRuntime != "" {
		caps.Runtime = s.ociRuntime
	}
	caps.Runtimes = slices.Sorted(maps.Keys(info.Runtimes))
	caps.CgroupDriver = info.CgroupDriver
	caps.CgroupVersion = info.CgroupVersion
	caps.DevelopmentFallback = s.developmentFallback && info.CgroupDriver == noCgroupDriver
	if !caps.DevelopmentFallback {
		caps.require(info.CgroupDriver != "" && info.CgroupDriver != noCgroupDriver, "cgroup driver")
		caps.require(info.CgroupVersion == "2", "cgroup v2")
		caps.require(info.MemoryLimit, "memory")
		caps.require(info.SwapLimit, "swap")
		caps.require(info.CPUCfsPeriod, "CPU period")
		caps.require(info.CPUCfsQuota, "CPU quota")
		caps.require(info.PidsLimit, "PIDs")
		caps.CgroupLimitsSupported = len(caps.Missing) == 0
	}
	caps.require(info.OSType == "linux", "Linux")
	caps.require(daemonSeccomp(info.SecurityOptions), "built-in seccomp")
	_, registered := info.Runtimes[caps.Runtime]
	caps.require(registered && caps.Runtime != "", fmt.Sprintf("runtime: %s", caps.Runtime))
	caps.Ready = len(caps.Missing) == 0
	return caps, nil
}

func (c *Capabilities) require(ok bool, name string) {
	if !ok {
		c.Missing = append(c.Missing, name)
	}
}

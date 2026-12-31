package docker

import (
	"context"
	"errors"
	"testing"

	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy/exectool"
)

type capabilityClient struct {
	mockClient

	info client.SystemInfoResult
	err  error
}

func (c *capabilityClient) Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error) {
	return c.info, c.err
}

func TestOCIRuntimeSelection(t *testing.T) {
	// Arrange.
	for _, name := range []string{"", " runsc", "/runsc", "runsc --debug"} {
		_, err := New(WithOCIRuntime(name))
		require.Error(t, err)
	}
	cli := &capabilityClient{}
	cli.info, cli.err = cli.mockClient.Info(t.Context(), client.InfoOptions{})
	cli.info.Info.Runtimes["runsc"] = system.RuntimeWithStatus{}
	sb, err := New(WithClient(cli), WithOCIRuntime("runsc"))
	require.NoError(t, err)
	// Act.
	caps, err := sb.Capabilities(t.Context())
	require.NoError(t, err)
	require.True(t, caps.Ready)
	require.True(t, caps.CgroupLimitsSupported)
	require.Equal(t, "runsc", caps.Runtime)
	require.Equal(t, []string{"runc", "runsc"}, caps.Runtimes)
	require.Nil(t, cli.createdConfig)
	_, err = sb.Run(t.Context(), exectool.RunRequest{Language: "python"})
	// Assert.
	require.NoError(t, err)
	require.Equal(t, "runsc", cli.createdHostConfig.Runtime)
	require.Positive(t, cli.createdHostConfig.Memory)
	require.True(t, cli.createdHostConfig.ReadonlyRootfs)
}

func TestCapabilitiesRecheckedBeforeCreate(t *testing.T) {
	// Arrange.
	cli := &capabilityClient{}
	cli.info, cli.err = cli.mockClient.Info(t.Context(), client.InfoOptions{})
	sb, err := New(WithClient(cli), WithOCIRuntime("runc"), WithDevelopmentCgroupFallback())
	require.NoError(t, err)
	caps, err := sb.Capabilities(t.Context())
	require.NoError(t, err)
	require.True(t, caps.Ready)
	// Act / Assert. A previous successful probe never authorizes a later run.
	cli.info.Info.Runtimes = nil
	_, err = sb.Run(t.Context(), exectool.RunRequest{Language: "python"})
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	require.Nil(t, cli.createdConfig)
	cli.info.Info.CgroupVersion = "1"
	cli.info.Info.SwapLimit = false
	caps, err = sb.Capabilities(t.Context())
	require.NoError(t, err)
	require.False(t, caps.Ready)
	require.ElementsMatch(t, []string{"runtime: runc", "cgroup v2", "swap"}, caps.Missing)
	cli.err = errors.New("unreachable")
	_, err = sb.Capabilities(t.Context())
	require.ErrorIs(t, err, cli.err)
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
}

func TestCapabilitiesDevelopment(t *testing.T) {
	// Arrange.
	cli := &developmentClient{driver: "none"}
	strict, err := New(WithClient(cli))
	require.NoError(t, err)
	dev, err := New(WithClient(cli), WithDevelopmentCgroupFallback())
	require.NoError(t, err)
	// Act / Assert.
	caps, err := strict.Capabilities(t.Context())
	require.NoError(t, err)
	require.False(t, caps.Ready)
	require.Equal(t, "runc", caps.Runtime)
	caps, err = dev.Capabilities(t.Context())
	require.NoError(t, err)
	require.True(t, caps.Ready)
	require.False(t, caps.CgroupLimitsSupported)
	require.True(t, caps.DevelopmentFallback)
}

func TestCgroupV2RequiredEvenWithAllLimits(t *testing.T) {
	// Arrange.
	cli := &capabilityClient{}
	cli.info, cli.err = cli.mockClient.Info(t.Context(), client.InfoOptions{})
	cli.info.Info.CgroupVersion = "1"
	sb, err := New(WithClient(cli), WithDevelopmentCgroupFallback())
	require.NoError(t, err)
	// Act.
	caps, err := sb.Capabilities(t.Context())
	require.NoError(t, err)
	_, err = sb.Run(t.Context(), exectool.RunRequest{Language: "python"})
	// Assert.
	require.Equal(t, []string{"cgroup v2"}, caps.Missing)
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	require.Nil(t, cli.createdConfig)
}

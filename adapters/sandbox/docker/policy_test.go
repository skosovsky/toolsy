package docker

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy/exectool"
)

func TestSecurePolicyRequest(t *testing.T) {
	// Arrange.
	client := &mockClient{}
	sb, err := New(WithClient(client))
	require.NoError(t, err)
	// Act.
	_, err = sb.Run(context.Background(), exectool.RunRequest{Language: "python", Code: "print(1)"})
	// Assert.
	require.NoError(t, err)
	hc := client.createdHostConfig
	require.True(t, hc.ReadonlyRootfs)
	require.Equal(t, container.NetworkMode("none"), hc.NetworkMode)
	require.Equal(t, []string{"ALL"}, hc.CapDrop)
	require.Contains(t, hc.SecurityOpt, "no-new-privileges:true")
	require.Positive(t, hc.Memory)
	require.Equal(t, hc.Memory, hc.MemorySwap)
	require.Positive(t, hc.CPUQuota)
	require.Positive(t, *hc.PidsLimit)
	require.Equal(t, "65534:65534", client.createdConfig.User)
	require.Contains(t, hc.Binds[0], ":/workspace:ro")
	require.Contains(t, hc.Tmpfs["/tmp"], "size=33554432")
	require.EqualValues(t, 33554432, hc.ShmSize)
	require.Equal(t, container.LogConfig{Type: "json-file"}, hc.LogConfig)
}
func TestPolicyRefusesMissingBoundsAndCapabilities(t *testing.T) {
	// Arrange / Act / Assert.
	_, err := New(WithMemoryLimit(0))
	require.Error(t, err)
	client := &unsupportedClient{}
	sb, err := New(WithClient(client))
	require.NoError(t, err)
	_, err = sb.Run(context.Background(), exectool.RunRequest{Language: "python"})
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	require.Nil(t, client.createdConfig)
}

type unsupportedClient struct{ mockClient }

func (*unsupportedClient) Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error) {
	return client.SystemInfoResult{}, nil
}

func TestLogCollectionFailureNeverSucceeds(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      []byte
		transport error
	}{
		{name: "transport", transport: errors.New("logs disconnected")},
		{name: "short header", body: []byte{1, 0, 0}},
		{name: "short payload", body: []byte{1, 0, 0, 0, 0, 0, 0, 3, 'x'}},
		{name: "bad stream", body: []byte{7, 0, 0, 0, 0, 0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			client := &logFailureClient{logs: tc.body, logErr: tc.transport}
			sb, err := New(WithClient(client))
			require.NoError(t, err)
			// Act.
			_, err = sb.Run(context.Background(), exectool.RunRequest{Language: "python"})
			// Assert.
			require.ErrorIs(t, err, exectool.ErrSandboxFailure)
			require.True(t, client.removed)
		})
	}
}

type logFailureClient struct {
	mockClient

	logErr error
}

func (c *logFailureClient) ContainerLogs(
	context.Context,
	string,
	client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	if c.logErr != nil {
		return nil, c.logErr
	}
	return io.NopCloser(strings.NewReader(string(c.logs))), nil
}

func TestCleanupFailurePreservesGuestResultAndPrimary(t *testing.T) {
	for _, transport := range []error{nil, errors.New("lost logs")} {
		// Arrange.
		client := &cleanupFailureClient{
			waitResponse: container.WaitResponse{StatusCode: 7}, logs: muxLogs("ok", ""),
			logErr: transport,
		}
		sb, err := New(WithClient(client))
		require.NoError(t, err)
		// Act.
		result, err := sb.Run(context.Background(), exectool.RunRequest{Language: "python"})
		// Assert.
		require.ErrorIs(t, err, exectool.ErrSandboxCleanup)
		if transport == nil {
			require.Equal(t, 7, result.ExitCode)
			require.Equal(t, "ok", result.Stdout)
		} else {
			require.ErrorIs(t, err, transport)
		}
	}
}

type cleanupFailureClient struct{ logFailureClient }

func (*cleanupFailureClient) ContainerRemove(
	context.Context,
	string,
	client.ContainerRemoveOptions,
) (client.ContainerRemoveResult, error) {
	return client.ContainerRemoveResult{}, errors.New("remove refused")
}

func TestOwnedLogBodyClosedOnCancellation(t *testing.T) {
	// Arrange.
	body := &blockedLogBody{done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	client := &blockingLogClient{body: body, acquired: cancel}
	sb, err := New(WithClient(client))
	require.NoError(t, err)
	defer cancel()
	// Act.
	_, err = sb.Run(ctx, exectool.RunRequest{Language: "python"})
	// Assert.
	require.ErrorIs(t, err, context.Canceled)
	select {
	case <-body.done:
	default:
		t.Fatal("owned body was not closed")
	}
}

type blockedLogBody struct {
	done chan struct{}
	once sync.Once
}

func (b *blockedLogBody) Read([]byte) (int, error) { <-b.done; return 0, io.ErrClosedPipe }
func (b *blockedLogBody) Close() error             { b.once.Do(func() { close(b.done) }); return nil }

type blockingLogClient struct {
	mockClient

	body     *blockedLogBody
	acquired func()
}

func (c *blockingLogClient) ContainerLogs(
	context.Context,
	string,
	client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	if c.acquired != nil {
		c.acquired()
	}
	return c.body, nil
}

func TestOutputOverflowDoesNotLeakInternalCancellation(t *testing.T) {
	// Arrange.
	p := DefaultPolicy()
	p.OutputBytes = 10
	client := &timeoutClient{logs: muxLogs(strings.Repeat("x", 20), "")}
	sb, err := New(WithClient(client), WithPolicy(p))
	require.NoError(t, err)
	// Act.
	_, err = sb.Run(context.Background(), exectool.RunRequest{Language: "python"})
	// Assert.
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	require.NotErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, context.DeadlineExceeded)
	require.True(t, client.killed)
}
func TestCollectionDeadlineRemainsInfrastructureFailure(t *testing.T) {
	// Arrange.
	client := &logFailureClient{logErr: context.DeadlineExceeded}
	sb, err := New(WithClient(client))
	require.NoError(t, err)
	// Act.
	_, err = sb.Run(context.Background(), exectool.RunRequest{Language: "python"})
	// Assert.
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	require.NotErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, exectool.ErrTimeout)
}

func TestActualLogDeadlineClosesBodyAndRemainsInfrastructure(t *testing.T) {
	// Arrange.
	p := DefaultPolicy()
	p.LogTimeout = 20 * time.Millisecond
	body := &blockedLogBody{done: make(chan struct{})}
	client := &blockingLogClient{body: body}
	sb, err := New(WithClient(client), WithPolicy(p))
	require.NoError(t, err)
	// Act.
	_, err = sb.Run(context.Background(), exectool.RunRequest{Language: "python"})
	// Assert.
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	require.NotErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, exectool.ErrTimeout)
	select {
	case <-body.done:
	default:
		t.Fatal("owned body not closed")
	}
}

type failedKillClient struct {
	timeoutClient

	bounded bool
}

func (c *failedKillClient) ContainerKill(
	ctx context.Context,
	_ string,
	_ client.ContainerKillOptions,
) (client.ContainerKillResult, error) {
	deadline, ok := ctx.Deadline()
	c.bounded = ok && ctx.Err() == nil && time.Until(deadline) > 0 && time.Until(deadline) <= cleanupTimeout
	return client.ContainerKillResult{}, errors.New("kill not confirmed")
}

func TestKillFailureRetainsPrimary(t *testing.T) {
	// Arrange.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	port := &failedKillClient{}
	port.expire = cancel
	sb, err := New(WithClient(port))
	require.NoError(t, err)
	// Act.
	_, err = sb.Run(ctx, exectool.RunRequest{Language: "python"})
	// Assert.
	require.True(t, port.bounded)
	require.True(t, port.removed)
	require.ErrorIs(t, err, context.Canceled)
	var diagnostic *exectool.CleanupError
	require.ErrorAs(t, err, &diagnostic)
	require.ErrorContains(t, diagnostic.Cause, "kill not confirmed")
}

type developmentClient struct {
	mockClient

	driver    string
	noSeccomp bool
}

func (c *developmentClient) Info(ctx context.Context, opts client.InfoOptions) (client.SystemInfoResult, error) {
	result, err := c.mockClient.Info(ctx, opts)
	result.Info.CgroupDriver = c.driver
	if c.driver != "systemd" {
		result.Info.MemoryLimit = false
	}
	if c.noSeccomp {
		result.Info.SecurityOptions = nil
	}
	return result, err
}

func TestDevelopmentCgroupFallback(t *testing.T) {
	for _, tc := range []struct {
		name, driver            string
		dev, noSeccomp, allowed bool
	}{
		{"strict", "none", false, false, false},
		{"development", "none", true, false, true},
		{"seccomp required", "none", true, true, false},
		{"partial support", "cgroupfs", true, false, false},
		{"unknown", "", true, false, false},
		{"capable daemon", "systemd", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			cli := &developmentClient{driver: tc.driver, noSeccomp: tc.noSeccomp}
			opts := []Option{WithClient(cli)}
			if tc.dev {
				opts = append(opts, WithDevelopmentCgroupFallback())
			}
			sb, err := New(opts...)
			require.NoError(t, err)
			// Act.
			_, err = sb.Run(t.Context(), exectool.RunRequest{Language: "python"})
			// Assert.
			if !tc.allowed {
				require.ErrorIs(t, err, exectool.ErrSandboxFailure)
				require.Nil(t, cli.createdConfig)
				return
			}
			require.NoError(t, err)
			want := hostConfig(
				DefaultPolicy(),
				strings.TrimSuffix(cli.createdHostConfig.Binds[0], ":/workspace:ro"),
				true,
			)
			want.Runtime = "runc"
			if tc.driver == "none" {
				want.Resources = container.Resources{}
			}
			require.Equal(t, want, cli.createdHostConfig)
			require.Equal(t, "65534:65534", cli.createdConfig.User)
		})
	}
}

func TestReservationMatchesConfiguredPolicy(t *testing.T) {
	// Arrange.
	policy := DefaultPolicy()
	policy.PIDs = 23
	policy.CPUQuota = 50000
	sb, err := New(WithClient(&mockClient{}), WithPolicy(policy), WithMemoryLimit(12345678))
	require.NoError(t, err)
	// Act.
	cost := sb.Reservation()
	// Assert.
	require.Equal(t, exectool.Resources{MemoryBytes: 12345678, CPUQuota: policy.CPUQuota, PIDs: 23}, cost)
}

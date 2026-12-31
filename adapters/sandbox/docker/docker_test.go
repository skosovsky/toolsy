package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/exectool"
	"github.com/skosovsky/toolsy/textprocessor"
)

type mockClient struct {
	createdConfig     *container.Config
	createdHostConfig *container.HostConfig
	started           bool
	killed            bool
	removed           bool
	removeCtxErr      error
	removeDeadlineIn  time.Duration
	waitResponse      container.WaitResponse
	waitErr           error
	logs              []byte
}

func (m *mockClient) ContainerCreate(
	_ context.Context,
	opts client.ContainerCreateOptions,
) (client.ContainerCreateResult, error) {
	m.createdConfig = opts.Config
	m.createdHostConfig = opts.HostConfig
	return client.ContainerCreateResult{ID: "abc123"}, nil
}

func (m *mockClient) ContainerStart(
	_ context.Context,
	_ string,
	_ client.ContainerStartOptions,
) (client.ContainerStartResult, error) {
	m.started = true
	return client.ContainerStartResult{}, nil
}

func (m *mockClient) ContainerWait(
	_ context.Context,
	_ string,
	_ client.ContainerWaitOptions,
) client.ContainerWaitResult {
	statusCh := make(chan container.WaitResponse, 1)
	errCh := make(chan error, 1)
	if m.waitErr != nil {
		errCh <- m.waitErr
	} else {
		statusCh <- m.waitResponse
	}
	return client.ContainerWaitResult{Result: statusCh, Error: errCh}
}

func (m *mockClient) ContainerLogs(
	_ context.Context,
	_ string,
	_ client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	return io.NopCloser(bytes.NewReader(m.logs)), nil
}

func (m *mockClient) ContainerKill(
	_ context.Context,
	_ string,
	_ client.ContainerKillOptions,
) (client.ContainerKillResult, error) {
	m.killed = true
	return client.ContainerKillResult{}, nil
}

func (m *mockClient) ContainerRemove(
	ctx context.Context,
	_ string,
	_ client.ContainerRemoveOptions,
) (client.ContainerRemoveResult, error) {
	m.removed = true
	m.removeCtxErr = ctx.Err()
	if deadline, ok := ctx.Deadline(); ok {
		m.removeDeadlineIn = time.Until(deadline)
	}
	return client.ContainerRemoveResult{}, nil
}

func TestRunSuccess(t *testing.T) {
	client := &mockClient{
		waitResponse: container.WaitResponse{StatusCode: 0},
		logs:         muxLogs("hello", ""),
	}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	res, err := sb.Run(context.Background(), exectool.RunRequest{
		Language: "python",
		Code:     "print(1)",
	})
	require.NoError(t, err)
	require.Equal(t, 0, res.ExitCode)
	require.Equal(t, "hello", res.Stdout)
	require.NotEmpty(t, client.createdHostConfig.Binds)
	require.True(t, client.started)
	require.True(t, client.removed)
}

func TestRunReturnsNonZeroExitAsResult(t *testing.T) {
	client := &mockClient{
		waitResponse: container.WaitResponse{StatusCode: 3},
		logs:         muxLogs("", "boom"),
	}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	res, err := sb.Run(context.Background(), exectool.RunRequest{
		Language: "bash",
		Code:     "exit 3",
	})
	require.NoError(t, err)
	require.Equal(t, 3, res.ExitCode)
	require.Equal(t, "boom", res.Stderr)
}

func TestRunRejectsUnsupportedLanguage(t *testing.T) {
	sb, err := New(WithClient(&mockClient{}))
	require.NoError(t, err)

	_, err = sb.Run(context.Background(), exectool.RunRequest{
		Language: "ruby",
		Code:     "puts 1",
	})
	require.Error(t, err)
	require.ErrorIs(t, err, exectool.ErrUnsupportedLanguage)
}

func TestRunRejectsReservedScriptNames(t *testing.T) {
	client := &mockClient{}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	testCases := []string{
		"main.py",
		"dir/../main.py",
	}

	for _, name := range testCases {
		t.Run(name, func(t *testing.T) {
			client.createdConfig = nil

			_, err := sb.Run(context.Background(), exectool.RunRequest{
				Language: "python",
				Code:     "print(1)",
				Files:    map[string][]byte{name: []byte("collision")},
			})
			require.Error(t, err)
			require.ErrorIs(t, err, exectool.ErrSandboxFailure)
			require.Nil(t, client.createdConfig)
		})
	}
}

func TestRunKillsContainerOnTimeout(t *testing.T) {
	// Arrange.
	ctx, expire := newTriggeredDeadlineContext()
	client := &timeoutClient{expire: expire}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	defer expire()
	// Act.
	_, err = sb.Run(ctx, exectool.RunRequest{
		Language: "python",
		Code:     "while True: pass",
	})
	// Assert.
	require.Error(t, err)
	require.ErrorIs(t, err, exectool.ErrTimeout)
	require.True(t, client.killed)
	require.True(t, client.removed)
}

func TestRunMapsErrChTimeoutToErrTimeout(t *testing.T) {
	// Arrange.
	client := &timeoutErrClient{}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	ctx := context.Background()
	// Act.
	_, err = sb.Run(ctx, exectool.RunRequest{
		Language: "python",
		Code:     "while True: pass",
	})
	// Assert.
	require.Error(t, err)
	require.ErrorIs(t, err, exectool.ErrTimeout)
	require.True(t, client.killed)
	require.True(t, client.removed)
}

func TestRunReturnsTimeoutDuringSetup(t *testing.T) {
	testCases := []struct {
		name   string
		stage  string
		viaCtx bool
	}{
		{name: "create direct deadline", stage: "create", viaCtx: false},
		{name: "create expired ctx", stage: "create", viaCtx: true},
		{name: "start direct deadline", stage: "start", viaCtx: false},
		{name: "start expired ctx", stage: "start", viaCtx: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			ctx, expire := newTriggeredDeadlineContext()
			defer expire()
			client := &setupTimeoutClient{stage: tc.stage, viaCtx: tc.viaCtx, expire: expire}
			sb, err := New(WithClient(client))
			require.NoError(t, err)

			// Act.
			_, err = sb.Run(ctx, exectool.RunRequest{
				Language: "python",
				Code:     "print(1)",
			})
			// Assert.
			require.Error(t, err)
			require.ErrorIs(t, err, exectool.ErrTimeout)
			if tc.stage != "create" {
				require.True(t, client.removed)
			}
		})
	}
}

func TestRunCreatesCleanupTimeoutAtRemoveTime(t *testing.T) {
	client := &delayedWaitClient{
		waitResponse: container.WaitResponse{StatusCode: 0},
		logs:         muxLogs("hello", ""),
		delay:        60 * time.Millisecond,
	}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	res, err := sb.Run(context.Background(), exectool.RunRequest{
		Language: "python",
		Code:     "print(1)",
	})
	require.NoError(t, err)
	require.Equal(t, "hello", res.Stdout)
	require.True(t, client.removed)
	require.NoError(t, client.removeCtxErr)
	// Remove uses cleanupTimeout (5s): deadline must comfortably exceed the wait delay.
	require.Greater(t, client.removeDeadlineIn, 80*time.Millisecond)
}

func TestRunCollectsLogsAfterContextExpires(t *testing.T) {
	client := &delayedLogsClient{
		waitResponse: container.WaitResponse{StatusCode: 0},
		logs:         muxLogs("done", ""),
		delay:        30 * time.Millisecond,
	}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	res, err := sb.Run(context.Background(), exectool.RunRequest{
		Language: "python",
		Code:     "print(1)",
	})
	require.NoError(t, err)
	require.Equal(t, 0, res.ExitCode)
	require.Equal(t, "done", res.Stdout)
}

func TestRunDurationExcludesLogCollection(t *testing.T) {
	client := &durationClient{
		waitResponse: container.WaitResponse{StatusCode: 0},
		logs:         muxLogs("done", ""),
		waitDelay:    30 * time.Millisecond,
		logsDelay:    60 * time.Millisecond,
	}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	res, err := sb.Run(context.Background(), exectool.RunRequest{
		Language: "python",
		Code:     "print(1)",
	})
	require.NoError(t, err)
	require.Greater(t, res.Duration, 20*time.Millisecond)
	require.Less(t, res.Duration, 70*time.Millisecond)
}

func TestNewAppliesImageMappingAndResourceOptions(t *testing.T) {
	client := &mockClient{
		waitResponse: container.WaitResponse{StatusCode: 0},
		logs:         muxLogs("", ""),
	}
	sb, err := New(
		WithClient(client),
		WithImageMapping(map[string]string{"python": "python:3.12-alpine"}),

		WithMemoryLimit(256*1024*1024),
	)
	require.NoError(t, err)

	_, err = sb.Run(context.Background(), exectool.RunRequest{
		Language: "python",
		Code:     "print(1)",
	})
	require.NoError(t, err)
	require.Equal(t, "python:3.12-alpine", client.createdConfig.Image)
	require.Equal(t, container.NetworkMode("none"), client.createdHostConfig.NetworkMode)
	require.EqualValues(t, 256*1024*1024, client.createdHostConfig.Memory)
}

func TestClassifySetupError_ArchiveReadLimitMapsValidation(t *testing.T) {
	capErr := fmt.Errorf(
		"%w: file data.txt exceeds %d byte limit: %w",
		exectool.ErrSandboxFailure,
		4,
		textprocessor.ErrReadLimitExceeded,
	)
	err := classifySetupError(context.Background(), capErr, "archive workspace")
	te, ok := toolsy.AsToolError(err)
	require.True(t, ok)
	require.Equal(t, toolsy.CodeValidationFailed, te.Code)
	require.Contains(t, te.Reason, "data.txt")
}

func TestClassifySetupError_TimeoutOverReadLimit(t *testing.T) {
	t.Parallel()
	err := classifySetupError(
		context.Background(),
		fmt.Errorf("archive: %w", exectool.ErrTimeout),
		"archive workspace",
	)
	require.ErrorIs(t, err, exectool.ErrTimeout)
}

func TestClassifySetupError_CancelOverReadLimit(t *testing.T) {
	t.Parallel()
	capErr := fmt.Errorf(
		"%w: file data.txt exceeds %d byte limit: %w",
		exectool.ErrSandboxFailure,
		4,
		textprocessor.ErrReadLimitExceeded,
	)
	wrapped := fmt.Errorf("archive: %w", context.Canceled)
	inner := fmt.Errorf("setup: %w", errors.Join(wrapped, capErr))
	err := classifySetupError(context.Background(), inner, "archive workspace")
	require.ErrorIs(t, err, context.Canceled)
}

type timeoutClient struct {
	mockClient

	expire func()
}

func (m *timeoutClient) ContainerWait(
	ctx context.Context,
	_ string,
	_ client.ContainerWaitOptions,
) client.ContainerWaitResult {
	statusCh := make(chan container.WaitResponse)
	errCh := make(chan error, 1)
	context.AfterFunc(ctx, func() { errCh <- ctx.Err() })
	if m.expire != nil {
		m.expire()
	}
	return client.ContainerWaitResult{Result: statusCh, Error: errCh}
}

type timeoutErrClient struct {
	mockClient
}

func (m *timeoutErrClient) ContainerWait(
	_ context.Context,
	_ string,
	_ client.ContainerWaitOptions,
) client.ContainerWaitResult {
	statusCh := make(chan container.WaitResponse)
	errCh := make(chan error, 1)
	errCh <- context.DeadlineExceeded
	return client.ContainerWaitResult{Result: statusCh, Error: errCh}
}

type delayedWaitClient struct {
	mockClient

	delay time.Duration
}

func (m *delayedWaitClient) ContainerWait(
	_ context.Context,
	_ string,
	_ client.ContainerWaitOptions,
) client.ContainerWaitResult {
	statusCh := make(chan container.WaitResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		time.Sleep(m.delay)
		statusCh <- m.waitResponse
	}()
	return client.ContainerWaitResult{Result: statusCh, Error: errCh}
}

type delayedLogsClient struct {
	mockClient

	delay time.Duration
}

func (m *delayedLogsClient) ContainerLogs(
	ctx context.Context,
	_ string,
	_ client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	time.Sleep(m.delay)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(m.logs)), nil
}

type durationClient struct {
	mockClient

	waitDelay time.Duration
	logsDelay time.Duration
}

func (m *durationClient) ContainerWait(
	_ context.Context,
	_ string,
	_ client.ContainerWaitOptions,
) client.ContainerWaitResult {
	statusCh := make(chan container.WaitResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		time.Sleep(m.waitDelay)
		statusCh <- m.waitResponse
	}()
	return client.ContainerWaitResult{Result: statusCh, Error: errCh}
}

func (m *durationClient) ContainerLogs(
	_ context.Context,
	_ string,
	_ client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	time.Sleep(m.logsDelay)
	return io.NopCloser(bytes.NewReader(m.logs)), nil
}

type setupTimeoutClient struct {
	mockClient

	stage  string
	viaCtx bool
	expire func()
}

func (m *setupTimeoutClient) timeoutErr(ctx context.Context) error {
	if m.viaCtx {
		m.expire()
		<-ctx.Done()
		return ctx.Err()
	}
	return context.DeadlineExceeded
}

func (m *setupTimeoutClient) ContainerCreate(
	ctx context.Context,
	opts client.ContainerCreateOptions,
) (client.ContainerCreateResult, error) {
	if m.stage == "create" {
		return client.ContainerCreateResult{}, m.timeoutErr(ctx)
	}
	return m.mockClient.ContainerCreate(ctx, opts)
}

func (m *setupTimeoutClient) ContainerStart(
	ctx context.Context,
	containerID string,
	options client.ContainerStartOptions,
) (client.ContainerStartResult, error) {
	if m.stage == "start" {
		return client.ContainerStartResult{}, m.timeoutErr(ctx)
	}
	return m.mockClient.ContainerStart(ctx, containerID, options)
}

func TestCollectContainerLogs_ExceedsLimit(t *testing.T) {
	policy := DefaultPolicy()
	policy.OutputBytes = 1024
	large := strings.Repeat("x", policy.OutputBytes+1)
	s := &Sandbox{client: &mockClient{logs: muxLogs(large, "")}, policy: policy}
	ctx, fail := context.WithCancelCause(t.Context())
	defer fail(nil)
	output := s.collectContainerLogs(ctx, "abc123", fail)
	outBuf, errBuf, err := output.stdout, output.stderr, context.Cause(ctx)
	require.Error(t, err)
	require.NotNil(t, outBuf)
	require.NotNil(t, errBuf)
	require.ErrorIs(t, err, exectool.ErrSandboxFailure)
	require.ErrorIs(t, err, textprocessor.ErrReadLimitExceeded)
	require.Contains(t, err.Error(), "stdout")
}

func TestDocker_Run_LogOverflowWithCanceledCtx_InterruptWins(t *testing.T) {
	large := strings.Repeat("x", DefaultPolicy().OutputBytes+1)
	ctx, cancel := context.WithCancel(context.Background())
	client := &cancelOnLogsClient{
		waitResponse: container.WaitResponse{StatusCode: 0},
		logs:         muxLogs(large, ""),
		runCtx:       ctx,
		cancel:       cancel,
	}
	sb, err := New(WithClient(client))
	require.NoError(t, err)

	_, err = sb.Run(ctx, exectool.RunRequest{
		Language: "python",
		Code:     "print(1)",
	})
	require.Error(t, err)
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, textprocessor.ErrReadLimitExceeded)
}

type cancelOnLogsClient struct {
	mockClient

	runCtx context.Context
	cancel context.CancelFunc
}

func (c *cancelOnLogsClient) ContainerLogs(
	ctx context.Context,
	containerID string,
	options client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	c.cancel()
	return c.mockClient.ContainerLogs(ctx, containerID, options)
}

func muxLogs(stdout, stderr string) []byte {
	var buf bytes.Buffer
	for i, data := range []string{stdout, stderr} {
		if data == "" {
			continue
		}
		var header [8]byte
		header[0] = byte(i + 1)
		binary.BigEndian.PutUint32(header[4:], uint32(len(data)))
		buf.Write(header[:])
		buf.WriteString(data)
	}
	return buf.Bytes()
}

func (m *mockClient) Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error) {
	return client.SystemInfoResult{Info: system.Info{
		OSType:          "linux",
		CgroupDriver:    "systemd",
		CgroupVersion:   "2",
		DefaultRuntime:  "runc",
		Runtimes:        map[string]system.RuntimeWithStatus{"runc": {}},
		SecurityOptions: []string{"name=seccomp,profile=builtin"},
		MemoryLimit:     true,
		SwapLimit:       true,
		CPUCfsPeriod:    true,
		CPUCfsQuota:     true,
		PidsLimit:       true,
	}}, nil
}

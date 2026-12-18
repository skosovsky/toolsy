package docker

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy/exectool"
)

type profileClient struct {
	mockClient

	options []string
}

func (m *profileClient) Info(ctx context.Context, o client.InfoOptions) (client.SystemInfoResult, error) {
	r, err := m.mockClient.Info(ctx, o)
	r.Info.SecurityOptions = m.options
	return r, err
}

func TestRefuseUnknownSeccompBeforeCreate(t *testing.T) {
	const builtin = "name=seccomp,profile=builtin"
	for _, opts := range [][]string{nil, {"name=seccomp"}, {"name=seccomp,profile=unconfined"}, {"name=seccomp,profile=custom"}, {builtin, "name=seccomp,profile=unconfined"}, {builtin, builtin}} {
		port := &profileClient{options: opts}
		sb, err := New(WithClient(port))
		require.NoError(t, err)

		_, err = sb.Run(t.Context(), exectool.RunRequest{Language: "python"})

		require.ErrorIs(t, err, exectool.ErrSandboxFailure)
		require.Nil(t, port.createdConfig)
		require.False(t, port.started)
	}
}

type terminalClient struct {
	mockClient

	wait   client.ContainerWaitResult
	cancel context.CancelFunc
}

func (c *terminalClient) ContainerWait(
	context.Context,
	string,
	client.ContainerWaitOptions,
) client.ContainerWaitResult {
	if c.cancel != nil {
		c.cancel()
	}
	return c.wait
}

func TestWaitPreservesBufferedTerminalWhenBothChannelsClose(t *testing.T) {
	failure := errors.New("wait failed")
	for _, want := range []error{nil, failure} {
		for range 32 {
			status := make(chan container.WaitResponse, 1)
			failures := make(chan error, 1)
			if want == nil {
				status <- container.WaitResponse{StatusCode: 17}
			} else {
				failures <- want
			}
			close(status)
			close(failures)
			port := &terminalClient{wait: client.ContainerWaitResult{Result: status, Error: failures}}
			sb, err := New(WithClient(port))
			require.NoError(t, err)

			ctx, fail := context.WithCancelCause(t.Context())
			outcome := sb.waitForContainer(ctx, "test", fail)
			cause := context.Cause(ctx)
			fail(nil)

			require.ErrorIs(t, cause, want)
			if want == nil {
				require.EqualValues(t, 17, outcome.code)
			}
		}
	}
}

func TestCancelMissingWaitConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		status := make(chan container.WaitResponse)
		close(status)
		port := &terminalClient{
			wait:   client.ContainerWaitResult{Result: status, Error: make(chan error)},
			cancel: cancel,
		}
		sb, err := New(WithClient(port))
		require.NoError(t, err)

		_, err = sb.Run(ctx, exectool.RunRequest{Language: "bash", Code: "exit 17"})

		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, err, exectool.ErrSandboxCleanup)
		require.True(t, port.killed)
		require.True(t, port.removed)
	})
}

type slowStopClient struct{ mockClient }

func (*slowStopClient) ContainerKill(
	ctx context.Context,
	_ string,
	_ client.ContainerKillOptions,
) (client.ContainerKillResult, error) {
	<-ctx.Done()
	return client.ContainerKillResult{}, ctx.Err()
}

func TestStopDrainsWaitDuringSlowKill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sb, err := New(WithClient(&slowStopClient{}))
		require.NoError(t, err)
		status := make(chan container.WaitResponse)
		sent := make(chan struct{})
		go func() { status <- container.WaitResponse{StatusCode: 17}; close(sent) }()
		synctest.Wait()

		err = sb.stopContainer("test", &client.ContainerWaitResult{Result: status})
		synctest.Wait()

		require.ErrorIs(t, err, context.DeadlineExceeded)
		select {
		case <-sent:
		default:
			t.Fatal("wait sender left blocked")
		}
	})
}

type failedCloseClient struct {
	mockClient

	body *failedCloseBody
}
type failedCloseBody struct {
	io.Reader

	count int
	err   error
}

func (b *failedCloseBody) Close() error { b.count++; return b.err }

func (c *failedCloseClient) ContainerLogs(
	context.Context,
	string,
	client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	return c.body, nil
}

func TestLogCloseDiagnosticPreservesOutcome(t *testing.T) {
	for _, broken := range []bool{false, true} {
		data := muxLogs("complete", "")
		if broken {
			data = data[:3]
		}
		body := &failedCloseBody{Reader: strings.NewReader(string(data)), err: errors.New("close failed")}
		sb, err := New(WithClient(&failedCloseClient{body: body}))
		require.NoError(t, err)

		res, err := sb.Run(t.Context(), exectool.RunRequest{Language: "bash"})

		require.Equal(t, 1, body.count)
		var cleanup *exectool.CleanupError
		require.ErrorAs(t, err, &cleanup)
		require.ErrorIs(t, cleanup.Cause, body.err)
		if broken {
			require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		} else {
			require.Equal(t, "complete", res.Stdout)
		}
	}
}

type lateLogsClient struct {
	slowStopClient

	body io.ReadCloser
}

func (c *lateLogsClient) ContainerLogs(
	context.Context,
	string,
	client.ContainerLogsOptions,
) (client.ContainerLogsResult, error) {
	return c.body, nil
}

type lateCloseBody struct {
	readErr error
	closes  int
}

func (b *lateCloseBody) Read([]byte) (int, error) {
	time.Sleep(time.Second - time.Millisecond)
	return 0, b.readErr
}
func (b *lateCloseBody) Close() error {
	b.closes++
	time.Sleep(2 * time.Millisecond)
	return errors.New("close failed")
}

func TestFirstFailurePrecedesCleanup(t *testing.T) {
	for _, op := range []string{"kill", "close"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := DefaultPolicy()
				p.LogTimeout = time.Second
				body := &lateCloseBody{readErr: errors.New("read failed")}
				port := &lateLogsClient{body: body}
				want := body.readErr
				if op == "kill" {
					port.waitErr = context.DeadlineExceeded
					port.body = &blockedLogBody{done: make(chan struct{})}
					want = exectool.ErrTimeout
				}
				sb, err := New(WithClient(port), WithPolicy(p))
				require.NoError(t, err)

				_, err = sb.Run(t.Context(), exectool.RunRequest{Language: "bash"})

				require.ErrorIs(t, err, want)
				require.ErrorIs(t, err, exectool.ErrSandboxCleanup)
				require.True(t, port.removed)
				if op == "close" {
					require.Equal(t, 1, body.closes)
				}
			})
		})
	}
}

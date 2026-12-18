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

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/exectool"
	"github.com/skosovsky/toolsy/textprocessor"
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

type finalRead struct {
	data []byte
	err  error
}

func (r *finalRead) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	if len(r.data) == 0 {
		return n, r.err
	}
	return n, nil
}

func TestFrameBoundaryPreservesTransportFailure(t *testing.T) {
	fault := errors.New("stream lost")
	for _, tc := range []struct {
		name string
		data []byte
		err  error
	}{
		{"header", []byte{1, 0, 0, 0, 0, 0, 0, 0}, fault},
		{"payload", muxLogs("x", ""), fault},
		{"stderr", muxLogs("", "y"), fault},
		{"partial", muxLogs("xx", "")[:9], fault},
		{"complete", muxLogs("x", ""), io.EOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &failedCloseBody{Reader: &finalRead{data: tc.data, err: tc.err}}
			port := &failedCloseClient{body: body}
			sb, err := New(WithClient(port))
			require.NoError(t, err)

			result, err := sb.Run(t.Context(), exectool.RunRequest{Language: "bash"})

			require.True(t, port.removed)
			require.Equal(t, 1, body.count)
			if errors.Is(tc.err, io.EOF) {
				require.NoError(t, err)
				require.Equal(t, "x", result.Stdout)
				return
			}
			require.ErrorIs(t, err, fault)
			require.ErrorIs(t, err, exectool.ErrSandboxFailure)
			require.Empty(t, result.Stdout)
			require.Empty(t, result.Stderr)
		})
	}
}

type partialCreate struct {
	mockClient

	id                   string
	cancel               context.CancelFunc
	createErr, removeErr error
	removedID            string
}

func (c *partialCreate) ContainerCreate(
	context.Context,
	client.ContainerCreateOptions,
) (client.ContainerCreateResult, error) {
	if c.cancel != nil {
		c.cancel()
	}
	return client.ContainerCreateResult{ID: c.id}, c.createErr
}

func (c *partialCreate) ContainerRemove(
	ctx context.Context,
	id string,
	opts client.ContainerRemoveOptions,
) (client.ContainerRemoveResult, error) {
	c.removedID = id
	result, err := c.mockClient.ContainerRemove(ctx, id, opts)
	return result, errors.Join(err, c.removeErr)
}

func TestCreateOwnershipOnInterruption(t *testing.T) {
	failure := errors.New("partial response")
	for _, tc := range []struct {
		name, id                   string
		cancel                     bool
		createErr, removeErr, want error
	}{
		{"partial", "owned", false, failure, nil, failure},
		{"cancel", "owned", true, context.Canceled, nil, context.Canceled},
		{"late", "owned", true, nil, nil, context.Canceled},
		{"competing deadlines", "owned", true, context.DeadlineExceeded, errors.New("remove failed"), context.Canceled},
		{"cleanup", "owned", false, failure, errors.New("remove failed"), failure},
		{"unknown", "", false, failure, nil, failure},
		{"missing", "", false, nil, nil, exectool.ErrSandboxFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			port := &partialCreate{id: tc.id, createErr: tc.createErr, removeErr: tc.removeErr}
			if tc.cancel {
				port.cancel = cancel
			}
			sb, err := New(WithClient(port))
			require.NoError(t, err)

			_, err = sb.Run(ctx, exectool.RunRequest{Language: "bash"})

			require.ErrorIs(t, err, tc.want)
			require.False(t, port.started)
			require.Equal(t, tc.id != "", port.removed)
			require.Equal(t, tc.id, port.removedID)
			if tc.id != "" {
				require.NoError(t, port.removeCtxErr)
				require.Positive(t, port.removeDeadlineIn)
			}
			if tc.removeErr != nil || tc.id == "" {
				require.ErrorIs(t, err, exectool.ErrSandboxCleanup)
			} else {
				require.NotErrorIs(t, err, exectool.ErrSandboxCleanup)
			}
		})
	}
}

func TestTransportInterruptIsNotExecutionTimeout(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, exectool.ErrTimeout} {
		t.Run(cause.Error(), func(t *testing.T) {
			body := &failedCloseBody{Reader: &finalRead{data: muxLogs("ok", ""), err: cause}}
			port := &failedCloseClient{body: body}
			sb, err := New(WithClient(port))
			require.NoError(t, err)
			tool, err := exectool.New(sb)
			require.NoError(t, err)
			input := toolsy.ToolInput{ArgsJSON: []byte("{\"language\":\"bash\",\"code\":\"exit 0\"}")}

			err = tool.Execute(t.Context(), toolsy.NewRunEnv(nil), input, func(toolsy.Chunk) error {
				t.Fatal("unexpected result")
				return nil
			})

			require.ErrorIs(t, err, exectool.ErrSandboxFailure)
			require.NotErrorIs(t, err, cause)
			te, ok := toolsy.AsToolError(err)
			require.True(t, ok)
			require.Equal(t, toolsy.CodeInternal, te.Code)
			require.False(t, te.Retryable)
			require.True(t, port.removed)
		})
	}
}

func TestOverflowAlsoRetainsFinalReadError(t *testing.T) {
	fault := errors.New("lost transport")
	for _, cause := range []error{
		fault, errors.Join(fault, io.EOF), errors.Join(io.EOF, fault),
		errors.Join(context.DeadlineExceeded, io.EOF, fault),
		errors.Join(fault, io.EOF, context.Canceled),
		errors.Join(fault, exectool.ErrTimeout),
	} {
		for _, frame := range [][]byte{muxLogs("xx", ""), muxLogs("", "xx")} {
			body := &failedCloseBody{Reader: &finalRead{data: frame, err: cause}}
			policy := DefaultPolicy()
			policy.OutputBytes = 1
			sb, err := New(WithClient(&failedCloseClient{body: body}), WithPolicy(policy))
			require.NoError(t, err)

			result, err := sb.Run(t.Context(), exectool.RunRequest{Language: "bash"})

			require.ErrorIs(t, err, fault)
			require.ErrorIs(t, err, textprocessor.ErrReadLimitExceeded)
			require.False(t, logInterrupted(err))
			require.Empty(t, result.Stdout)
			require.Empty(t, result.Stderr)
		}
	}
}

func TestMissingActiveStatusIsExecutionFailure(t *testing.T) {
	for _, empty := range []bool{true, false} {
		failures := make(chan error, 1)
		if !empty {
			failures <- nil
		}
		close(failures)
		port := new(terminalClient)
		port.wait.Error = failures
		sb, err := New(WithClient(port))
		require.NoError(t, err)

		_, err = sb.Run(t.Context(), exectool.RunRequest{Language: "bash"})

		require.ErrorIs(t, err, exectool.ErrSandboxFailure)
		require.NotErrorIs(t, err, exectool.ErrSandboxCleanup)
		require.True(t, port.removed)
	}
}

type deadlineBody struct {
	stream  finalRead
	stopped chan struct{}
}

func (b *deadlineBody) Close() error { close(b.stopped); return nil }
func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.stream.Read(p)
	if err != nil {
		<-b.stopped
	}
	return n, err
}

func TestReadFailsWhileLogDeadlineClosesStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fault := errors.New("transport lost")
		body := &deadlineBody{
			stream:  finalRead{data: muxLogs("xx", ""), err: errors.Join(context.DeadlineExceeded, io.EOF, fault)},
			stopped: make(chan struct{}),
		}
		port := &lateLogsClient{body: body}
		p := DefaultPolicy()
		p.OutputBytes = 1
		p.LogTimeout = time.Second
		sb, err := New(WithClient(port), WithPolicy(p))
		require.NoError(t, err)

		result, err := sb.Run(t.Context(), exectool.RunRequest{Language: "bash"})

		require.NoError(t, t.Context().Err())
		require.True(t, port.removed)
		require.ErrorIs(t, err, exectool.ErrSandboxFailure)
		require.ErrorIs(t, err, fault)
		require.ErrorIs(t, err, textprocessor.ErrReadLimitExceeded)
		require.False(t, logInterrupted(err))
		require.Empty(t, result.Stdout)
	})
}

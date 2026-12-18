package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/textprocessor"
)

func TestCreateTask_Accepts202Accepted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"artifacts":[],"task_id":"task-1","status":"pending"}`))
	}))
	t.Cleanup(srv.Close)

	client := mustClient(t, srv.URL, WithAllowPrivateIPs(true))
	task, err := client.CreateTask(context.Background(), json.RawMessage(`{"q":"x"}`), "")
	require.NoError(t, err)
	require.Equal(t, "task-1", task.TaskID)
}

func TestCancelTask_Accepts204NoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	client := mustClient(t, srv.URL, WithAllowPrivateIPs(true))
	require.NoError(t, client.CancelTask(context.Background(), "task-1", ""))
}

func TestCreateTask_Non2xxStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fail", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	client := mustClient(t, srv.URL, WithAllowPrivateIPs(true))
	_, err := client.CreateTask(context.Background(), json.RawMessage(`{"q":"x"}`), "")
	require.Error(t, err)
	var outcome *RemoteOutcomeError
	require.ErrorAs(t, err, &outcome)
	require.Contains(t, outcome.Cause.Error(), "500")
}

func TestCancelTask_Non2xxStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fail", http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)

	client := mustClient(t, srv.URL, WithAllowPrivateIPs(true))
	err := client.CancelTask(context.Background(), "task-1", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "400")
}

func TestCreateTask_ExceedsResponseLimit(t *testing.T) {
	largeBody := strings.Repeat("x", 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(largeBody))
	}))
	t.Cleanup(srv.Close)

	client := mustClient(t,
		srv.URL,
		WithAllowPrivateIPs(true),
		WithMaxResponseBody(20),
	)
	_, err := client.CreateTask(context.Background(), json.RawMessage(`{"q":"x"}`), "")
	require.Error(t, err)
	te, ok := toolsy.AsToolError(err)
	require.True(t, ok)
	require.Equal(t, toolsy.CodeValidationFailed, te.Code)
	require.Contains(t, te.Reason, "20")
	require.NotErrorIs(t, err, textprocessor.ErrReadLimitExceeded)
	require.ErrorIs(t, err, toolsy.ErrValidation)
}

func TestStreamStepsOnce_Non2xxStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "fail", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	client := mustClient(t, srv.URL, WithAllowPrivateIPs(true))
	_, _, err := client.streamStepsOnce(
		context.Background(),
		"task-1",
		"",
		"",
		&streamBudget{remaining: 1 << 20, limit: 1 << 20},
		&streamState{seen: make(map[string]string)},
		func(Step, error) bool { return true },
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "500")
}

func TestCreateTask_CancelOverResponseLimit(t *testing.T) {
	t.Parallel()
	const responseCap = 64
	largeBody := strings.Repeat("z", responseCap+100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tasks") {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(largeBody))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	client := mustClient(t,
		srv.URL,
		WithAllowPrivateIPs(true),
		WithMaxResponseBody(responseCap),
	)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.CreateTask(ctx, json.RawMessage(`{}`), "")
	require.ErrorIs(t, err, context.Canceled)
}

func TestMapCreateTaskReadError_InterruptInChainOverReadLimit(t *testing.T) {
	t.Parallel()
	composite := fmt.Errorf(
		"read: %w",
		errors.Join(context.Canceled, textprocessor.ErrReadLimitExceeded),
	)
	err := mapCreateTaskReadError(context.Background(), composite, 1024)
	require.Error(t, err)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRESTBodyLimitScope(t *testing.T) {
	for _, mode := range []string{"create", "reject", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange. The response headers and first bytes decide the outcome.
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "reject" {
					w.WriteHeader(http.StatusForbidden)
				}
				_, _ = w.Write([]byte("{}"))
				_ = http.NewResponseController(w).Flush()
				<-r.Context().Done()
			}))
			defer server.Close()
			client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithMaxResponseBody(1))
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			// Act.
			var err error
			if mode == "cancel" {
				err = client.CancelTask(ctx, "t", "")
			} else {
				_, err = client.CreateTask(ctx, []byte("{}"), "")
			}
			// Assert.
			require.NoError(t, ctx.Err())
			switch mode {
			case "cancel":
				require.NoError(t, err)
			case "create":
				te, ok := toolsy.AsToolError(err)
				require.True(t, ok)
				require.Equal(t, toolsy.CodeValidationFailed, te.Code)
			default:
				var remote *RemoteOutcomeError
				require.ErrorAs(t, err, &remote)
				require.Equal(t, OutcomeUnknown, remote.Outcome)
				require.ErrorContains(t, remote.Cause, "status 403")
			}
		})
	}
}

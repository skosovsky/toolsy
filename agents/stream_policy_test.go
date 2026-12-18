package agents

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy/textprocessor"
)

func TestLogicalStreamBudgetAcrossReconnect(t *testing.T) {
	// Arrange: each connection below its old per-connection cap.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(":" + strings.Repeat("x", 60) + "\n\n"))
	}))
	defer server.Close()
	policy := testPolicy()
	policy.MaxReconnects = 5
	client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithStreamPolicy(policy), WithMaxSSEStreamBytes(100))
	var streamErr error
	// Act.
	for _, err := range client.StreamSteps(t.Context(), "t", "") {
		streamErr = err
	}
	// Assert: second read consumes remaining logical budget, no third connection.
	require.ErrorIs(t, streamErr, textprocessor.ErrReadLimitExceeded)
	var outcome *RemoteOutcomeError
	require.ErrorAs(t, streamErr, &outcome)
	require.Equal(t, OutcomeUnknown, outcome.Outcome)
	require.EqualValues(t, 2, requests.Load())
}

func TestResumeDuplicateEvents(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(strconv.FormatBool(conflict), func(t *testing.T) {
			// Arrange: upstream repeats acknowledged ID on resume.
			var requests atomic.Int32
			headers := make(chan string, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				headers <- r.Header.Get("Last-Event-ID")
				if requests.Add(1) == 1 {
					_, _ = w.Write([]byte(stepFrame("s", "running", false)))
					return
				}
				duplicate := stepFrame("s", "running", false)
				if conflict {
					duplicate = stepFrame("s", "completed", true)
				}
				_, _ = w.Write([]byte(duplicate + stepFrame("done", "completed", true)))
			}))
			defer server.Close()
			policy := testPolicy()
			policy.MaxReconnects = 2
			client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithStreamPolicy(policy))
			var steps []Step
			var streamErr error
			// Act.
			for step, err := range client.StreamSteps(t.Context(), "t", "") {
				if err != nil {
					streamErr = err
				} else {
					steps = append(steps, step)
				}
			}
			// Assert.
			require.Empty(t, <-headers)
			require.Equal(t, "s", <-headers)
			require.EqualValues(t, 2, requests.Load())
			if conflict {
				var outcome *RemoteOutcomeError
				require.ErrorAs(t, streamErr, &outcome)
				require.Equal(t, OutcomeMalformed, outcome.Outcome)
				require.Len(t, steps, 1)
				return
			}
			require.NoError(t, streamErr)
			require.Len(t, steps, 2)
			require.True(t, steps[1].IsLast)
		})
	}
}

func TestEmptyEventIDResetsResumeCursor(t *testing.T) {
	// Arrange: ID-only empty frame clears prior acknowledged cursor.
	var requests atomic.Int32
	headers := make(chan string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers <- r.Header.Get("Last-Event-ID")
		switch requests.Add(1) {
		case 1:
			_, _ = w.Write([]byte(stepFrame("s", "running", false)))
		case 2:
			_, _ = w.Write([]byte("id:\n\n"))
		default:
			_, _ = w.Write([]byte(stepFrame("done", "completed", true)))
		}
	}))
	defer server.Close()
	policy := testPolicy()
	policy.MaxReconnects = 2
	client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithStreamPolicy(policy))
	// Act.
	for _, err := range client.StreamSteps(t.Context(), "t", "") {
		require.NoError(t, err)
	}
	// Assert.
	require.Empty(t, <-headers)
	require.Equal(t, "s", <-headers)
	require.Empty(t, <-headers)
}

func TestSSEAggregateEventAndUnterminatedFrame(t *testing.T) {
	tests := []struct {
		name, frame string
		cap         int
		wantLimit   bool
	}{
		{"many small lines", strings.Repeat("data: a\n", 100) + "\n", 128, true},
		{"unterminated valid JSON", strings.TrimSuffix(stepFrame("s", "completed", true), "\n\n"), 4096, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange.
			var count int
			// Act.
			_, terminal, _, err := parseSSESteps(
				t.Context(),
				strings.NewReader(tt.frame),
				tt.cap,
				func(Step, error) bool { count++; return true },
			)
			// Assert: no incomplete frame is dispatched, aggregate lines cannot evade event cap.
			require.Zero(t, count)
			require.False(t, terminal)
			if tt.wantLimit {
				require.ErrorIs(t, err, textprocessor.ErrReadLimitExceeded)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestStreamConsumerStopsWithoutReconnect(t *testing.T) {
	// Arrange.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(stepFrame("s", "running", false)))
	}))
	defer server.Close()
	client := mustClient(t, server.URL, WithAllowPrivateIPs(true))
	// Act.
	for _, err := range client.StreamSteps(t.Context(), "t", "") {
		require.NoError(t, err)
		break
	}
	// Assert.
	require.EqualValues(t, 1, requests.Load())
}

func TestInvalidStreamPolicyFailsBeforeCreation(t *testing.T) {
	// Arrange.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	policy := testPolicy()
	policy.MaxEventBytes = math.MaxInt
	client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithStreamPolicy(policy))
	// Act.
	_, err := client.CreateTask(t.Context(), []byte(`{}`), "")
	// Assert.
	require.Error(t, err)
	require.Zero(t, requests.Load())
}

func TestBackoffCancellationDoesNotReconnect(t *testing.T) {
	// Arrange: cancellation triggered by first delivered progress observation.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(stepFrame("s", "running", false)))
	}))
	defer server.Close()
	policy := testPolicy()
	policy.MaxReconnects = 2
	policy.Backoff = time.Hour
	client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithStreamPolicy(policy))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var streamErr error
	// Act.
	for _, err := range client.StreamSteps(ctx, "t", "") {
		if err != nil {
			streamErr = err
		} else {
			cancel()
		}
	}
	// Assert.
	require.ErrorIs(t, streamErr, context.Canceled)
	require.EqualValues(t, 1, requests.Load())
}

func TestCRLFPhysicalEventLimit(t *testing.T) {
	// Arrange: actual bytes exceed cap; LF-normalized frame would be below it.
	frame := strings.Repeat(":\r\n", 30) + "\r\n"
	// Act.
	_, _, _, err := parseSSESteps(t.Context(), strings.NewReader(frame), 70, func(Step, error) bool { return true })
	// Assert.
	require.ErrorIs(t, err, textprocessor.ErrReadLimitExceeded)
}

func TestInvalidUTF8SSEFieldsCannotConfirmCompletion(t *testing.T) {
	for _, field := range []string{"id: ", ":", "event: "} {
		t.Run(field, func(t *testing.T) {
			// Arrange: invalid metadata/comment before otherwise valid completed data.
			frame := field + string([]byte{0xff}) + "\n" + stepFrame("s", "completed", true)
			var count int
			// Act.
			_, done, _, err := parseSSESteps(
				t.Context(),
				strings.NewReader(frame),
				4096,
				func(Step, error) bool { count++; return true },
			)
			// Assert.
			var outcome *RemoteOutcomeError
			require.ErrorAs(t, err, &outcome)
			require.Equal(t, OutcomeMalformed, outcome.Outcome)
			require.False(t, done)
			require.Zero(t, count)
		})
	}
}

func TestStreamStopsWithoutWaitingForEOF(t *testing.T) {
	for _, tt := range []struct {
		mode, status string
		limit        int
	}{
		{"terminal", "completed", 4096},
		{"malformed", "working", 4096},
		{"limit", "completed", 32},
		{"break", "running", 4096},
	} {
		t.Run(tt.mode, func(t *testing.T) { checkHeldStream(t, tt.mode, tt.status, tt.limit) })
	}
}

func checkHeldStream(t *testing.T, mode, status string, limit int) {
	t.Helper()
	// Arrange. The peer deliberately keeps the connection open after flushing.
	var requests atomic.Int32
	closed := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(stepFrame("s", status, mode != "break")))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
		closed <- struct{}{}
	}))
	defer server.Close()
	policy := testPolicy()
	policy.Timeout = 5 * time.Second
	client := mustClient(
		t,
		server.URL,
		WithAllowPrivateIPs(true),
		WithStreamPolicy(policy),
		WithMaxSSEStreamBytes(limit),
	)
	// Act.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	count := 0
	var streamErr error
	for step, err := range client.StreamSteps(ctx, "t", "") {
		count++
		streamErr = err
		if mode == "break" {
			require.Equal(t, "running", step.Status)
			break
		}
		if mode == "terminal" {
			require.Equal(t, "completed", step.Status)
		}
	}
	// Assert.
	require.NoError(t, ctx.Err())
	require.Equal(t, 1, count)
	require.EqualValues(t, 1, requests.Load())
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("connection still open")
	}
	switch mode {
	case "malformed":
		var outcome *RemoteOutcomeError
		require.ErrorAs(t, streamErr, &outcome)
		require.Equal(t, OutcomeMalformed, outcome.Outcome)
	case "limit":
		require.ErrorIs(t, streamErr, textprocessor.ErrReadLimitExceeded)
	default:
		require.NoError(t, streamErr)
	}
}

func TestStepBudgetBeforeLineEnd(t *testing.T) {
	// Arrange. The last two bytes exceed the budget without an LF.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(":abcde\n:1"))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	policy := testPolicy()
	policy.MaxEventBytes = 8
	client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithStreamPolicy(policy))
	// Act.
	var failures []error
	for _, err := range client.StreamSteps(t.Context(), "t", "") {
		failures = append(failures, err)
	}
	// Assert.
	require.Len(t, failures, 1)
	require.ErrorIs(t, failures[0], textprocessor.ErrReadLimitExceeded)
	// Two full events in one read have independent budgets.
	_, _, _, err := parseSSESteps(
		t.Context(),
		strings.NewReader(":abcde\n\n:abcde\n\n"),
		8,
		func(Step, error) bool { return true },
	)
	require.NoError(t, err)
}

func TestDeliveredFinalEndsStream(t *testing.T) {
	// Arrange.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(stepFrame("done", "completed", true)))
	}))
	defer server.Close()
	client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithStreamPolicy(testPolicy()))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Act. A consumer can cancel on the first terminal observation.
	var seen []string
	for step, err := range client.StreamSteps(ctx, "t", "") {
		require.NoError(t, err)
		seen = append(seen, step.Status)
		if step.IsLast {
			cancel()
		}
	}
	// Assert.
	require.Equal(t, []string{"completed"}, seen)
}

func TestStepStreamDoesNotReuseHTTP1(t *testing.T) {
	for _, limit := range []int{32, 4096} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			// Arrange. A permitted same-origin redirect must retain the close policy.
			var closed atomic.Int32
			var stream, rest atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					rest.Store(r.RemoteAddr)
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if r.Close {
					closed.Add(1)
				}
				if r.URL.Path != "/target" {
					http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
					return
				}
				stream.Store(r.RemoteAddr)
				_, _ = w.Write([]byte(stepFrame("s", "completed", true)))
				_ = http.NewResponseController(w).Flush()
				_, _ = w.Write([]byte(strings.Repeat("x", 128*1024)))
			}))
			defer server.Close()
			client := mustClient(
				t,
				server.URL,
				WithAllowPrivateIPs(true),
				WithMaxSSEStreamBytes(limit),
				WithStreamPolicy(testPolicy()),
			)
			// Act.
			var results []error
			for _, err := range client.StreamSteps(t.Context(), "t", "") {
				results = append(results, err)
			}
			err := client.CancelTask(t.Context(), "t", "")
			// Assert.
			require.NoError(t, err)
			require.Len(t, results, 1)
			if limit == 32 {
				require.ErrorIs(t, results[0], textprocessor.ErrReadLimitExceeded)
			} else {
				require.NoError(t, results[0])
			}
			require.EqualValues(t, 2, closed.Load())
			require.NotNil(t, stream.Load())
			require.NotNil(t, rest.Load())
			require.NotEqual(t, stream.Load(), rest.Load())
		})
	}
}

func TestExactStreamBudgetAtEOF(t *testing.T) {
	for _, mode := range []string{"reconnect", "no-reconnect", "terminal"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange. Serve a known Content-Length so the final read also returns EOF.
			frame := ":hello\n\n"
			if mode == "terminal" {
				frame = stepFrame("done", "completed", true)
			}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) > 1 {
					<-r.Context().Done()
					return
				}
				w.Header().Set("Content-Length", strconv.Itoa(len(frame)))
				_, _ = w.Write([]byte(frame))
			}))
			defer server.Close()
			policy := testPolicy()
			if mode != "no-reconnect" {
				policy.MaxReconnects = 1
			}
			client := mustClient(
				t,
				server.URL,
				WithAllowPrivateIPs(true),
				WithMaxSSEStreamBytes(len(frame)),
				WithStreamPolicy(policy),
			)
			// Act.
			var results []error
			for _, err := range client.StreamSteps(t.Context(), "t", "") {
				results = append(results, err)
			}
			// Assert.
			require.EqualValues(t, 1, requests.Load())
			require.Len(t, results, 1)
			if mode == "terminal" {
				require.NoError(t, results[0])
				return
			}
			var remote *RemoteOutcomeError
			require.ErrorAs(t, results[0], &remote)
			require.Equal(t, "t", remote.TaskID)
			if mode == "no-reconnect" {
				require.Equal(t, OutcomeIncomplete, remote.Outcome)
				return
			}
			require.ErrorIs(t, remote, textprocessor.ErrReadLimitExceeded)
			require.Equal(t, len(frame), textprocessor.ReadLimitMaxBytes(remote))
		})
	}
}

func TestMaximumCreateTaskLimit(t *testing.T) {
	// Arrange.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"task_id":"t","artifacts":[]}`))
	}))
	defer server.Close()
	client := mustClient(t, server.URL, WithAllowPrivateIPs(true), WithMaxResponseBody(math.MaxInt))
	// Act.
	task, err := client.CreateTask(t.Context(), []byte("{}"), "")
	// Assert.
	require.NoError(t, err)
	require.Equal(t, "t", task.TaskID)
}

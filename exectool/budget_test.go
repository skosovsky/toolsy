package exectool

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSharedBudget(t *testing.T) {
	for _, tc := range []struct {
		name     string
		runs     int
		capacity Resources
	}{
		{"parallelism", 1, Resources{2, 2, 2}},
		{"memory", 2, Resources{1, 2, 2}},
		{"cpu", 2, Resources{2, 1, 2}},
		{"pids", 2, Resources{2, 2, 1}},
		{"admit both", 2, Resources{2, 2, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange. Hold one reservation across a real concurrent call.
			budget, err := NewBudget(tc.runs, tc.capacity)
			require.NoError(t, err)
			started := make(chan struct{})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			first, err := budget.Wrap(&mockSandbox{runFn: func(ctx context.Context, _ RunRequest) (RunResult, error) {
				close(started)
				<-ctx.Done()
				return RunResult{}, ctx.Err()
			}}, Resources{1, 1, 1})
			require.NoError(t, err)
			secondBackend := &mockSandbox{languages: []string{"python"}}
			second, err := budget.Wrap(secondBackend, Resources{1, 1, 1})
			require.NoError(t, err)
			require.Equal(t, secondBackend.languages, second.SupportedLanguages())
			finished := make(chan error, 1)
			go func() { _, runErr := first.Run(ctx, RunRequest{}); finished <- runErr }()
			select {
			case <-started:
			case runErr := <-finished:
				t.Fatalf("not started: %v", runErr)
			}
			// Act.
			req := RunRequest{Language: "python"}
			_, err = second.Run(t.Context(), req)
			// Assert. No wait queue. Cancellation releases the first slot.
			if tc.name == "admit both" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrBudgetExceeded)
				require.Empty(t, secondBackend.lastReq.Language)
			}
			cancel()
			require.ErrorIs(t, <-finished, context.Canceled)
			_, err = second.Run(t.Context(), req)
			require.NoError(t, err)
			require.Equal(t, req, secondBackend.lastReq)
		})
	}
}

func TestBudgetValidationAndResults(t *testing.T) {
	// Arrange.
	full := Resources{math.MaxInt64, 1, 1}
	_, err := NewBudget(0, full)
	require.Error(t, err)
	_, err = NewBudget(1, Resources{1, 0, 1})
	require.Error(t, err)
	b, err := NewBudget(2, full)
	require.NoError(t, err)
	_, err = b.Wrap(nil, full)
	require.Error(t, err)
	_, err = b.Wrap(&mockSandbox{}, Resources{0, 1, 1})
	require.Error(t, err)
	_, err = b.Wrap(&mockSandbox{}, Resources{1, 1, 2})
	require.ErrorIs(t, err, ErrBudgetExceeded)
	backend := &mockSandbox{runFn: func(context.Context, RunRequest) (RunResult, error) {
		return RunResult{ExitCode: 17}, ErrSandboxCleanup
	}}
	sb, err := b.Wrap(backend, full)
	require.NoError(t, err)
	// Act / Assert. Preserve partial results, including repeated calls.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = sb.Run(ctx, RunRequest{Language: "canceled"})
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, backend.lastReq.Language)
	for range 2 {
		result, runErr := sb.Run(t.Context(), RunRequest{})
		require.Equal(t, 17, result.ExitCode)
		require.ErrorIs(t, runErr, ErrSandboxCleanup)
	}
}

func TestBudgetReleasesOnPanic(t *testing.T) {
	// Arrange.
	cost := Resources{1, 1, 1}
	budget, err := NewBudget(1, cost)
	require.NoError(t, err)
	broken, err := budget.Wrap(&mockSandbox{runFn: func(context.Context, RunRequest) (RunResult, error) {
		panic("backend panic")
	}}, cost)
	require.NoError(t, err)
	healthy, err := budget.Wrap(&mockSandbox{}, cost)
	require.NoError(t, err)
	// Act / Assert.
	require.PanicsWithValue(t, "backend panic", func() { _, _ = broken.Run(t.Context(), RunRequest{}) })
	_, err = healthy.Run(t.Context(), RunRequest{})
	require.NoError(t, err)
}

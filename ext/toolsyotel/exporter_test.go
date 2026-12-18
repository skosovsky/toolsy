package toolsyotel

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/skosovsky/toolsy"
)

type failingExporter struct {
	slow                                 bool
	received, deadlines, active, stopped atomic.Int32
}

func (e *failingExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	e.active.Add(1)
	defer e.active.Add(-1)
	e.received.Add(int32(len(spans)))
	if e.slow {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				e.deadlines.Add(1)
			}
			return ctx.Err()
		case <-time.After(time.Second):
			return errors.New("missing export deadline")
		}
	}
	return errors.New("synthetic export failure")
}

func (e *failingExporter) Shutdown(context.Context) error {
	e.stopped.Add(1)
	return nil
}

func TestExporterFailureIsolation(t *testing.T) {
	for _, mode := range []string{"failure", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange. One host queue with a finite timeout, alongside a local observer.
			exporter := &failingExporter{slow: mode == "deadline"}
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec), sdktrace.WithBatcher(
				exporter,
				sdktrace.WithMaxQueueSize(
					8,
				),
				sdktrace.WithMaxExportBatchSize(1),
				sdktrace.WithExportTimeout(25*time.Millisecond),
			))
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = tp.Shutdown(ctx)
			})
			traceTool := WithTracing(WithTracerProvider(tp))
			failure := errors.New("AUDIT_MARKER")
			var effects int
			tool := traceTool(
				&stubTool{
					manifest: toolsy.ToolManifest{Name: "probe"},
					execute: func(ctx context.Context, _ *toolsy.RunEnv, input toolsy.ToolInput, _ func(toolsy.Chunk) error) error {
						if ctx.Err() != nil {
							return context.Cause(ctx)
						}
						effects++
						if input.CallID == "failure" {
							return failure
						}
						return nil
					},
				},
			)
			run := func(ctx context.Context, id string) error {
				return tool.Execute(
					ctx,
					toolsy.NewRunEnv(nil),
					toolsy.ToolInput{CallID: id},
					func(toolsy.Chunk) error { return nil },
				)
			}
			canceled, cancel := context.WithCancelCause(t.Context())
			cause := errors.New("host canceled")
			cancel(cause)
			// Act.
			ok := run(t.Context(), "ok")
			failed := run(t.Context(), "failure")
			aborted := run(canceled, "canceled")
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			shutdown := tp.Shutdown(ctx)
			// Assert.
			require.NoError(t, ok)
			require.ErrorIs(t, failed, failure)
			require.ErrorIs(t, aborted, cause)
			require.Equal(t, 2, effects)
			require.NoError(t, shutdown)
			require.Len(t, rec.Ended(), 3)
			require.NotContains(t, spanContent(rec.Ended()[1]), "AUDIT_MARKER")
			require.EqualValues(t, 3, exporter.received.Load())
			if exporter.slow {
				require.EqualValues(t, 3, exporter.deadlines.Load())
			}
			require.Zero(t, exporter.active.Load())
			require.EqualValues(t, 1, exporter.stopped.Load())
		})
	}
}

func TestJournalReplayReportsTwoCallsOneEffect(t *testing.T) {
	// Arrange.
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	var effects int
	tool, err := toolsy.NewTool(
		"value",
		"value",
		func(context.Context, *toolsy.RunEnv, struct{}) (string, error) { effects++; return "AUDIT_MARKER", nil },
		toolsy.WithIdempotent(),
	)
	require.NoError(t, err)
	profile, err := toolsy.NewOperationProfile(toolsy.OperationProfileConfig{
		Store:  toolsy.NewMemoryOperationStore(),
		Issuer: "tracing",
		Clock:  time.Now,
		Lease:  time.Minute,
		Codec:  toolsy.JSONResultCodec[string, string]{},
		Prepare: func(_ context.Context, call toolsy.PreparedCall) (toolsy.OperationIntent, error) {
			return toolsy.OperationIntent{
				Namespace:         "example",
				Scope:             "local",
				Subject:           "host",
				OperationID:       "fixed",
				AttemptID:         call.Input.CallID,
				PolicyFingerprint: "current",
				CanonicalDigest:   "fixed",
				CanonicalRules:    "json",
				DisplayJSON:       []byte(`{"display":"AUDIT_MARKER"}`),
			}, nil
		},
	})
	require.NoError(t, err)
	reg, err := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile)).
		Use(WithTracing(WithTracerProvider(tp))).
		Add(tool).
		Build()
	require.NoError(t, err)
	call := toolsy.ToolCall{ToolName: "value", Input: toolsy.ToolInput{CallID: "attempt", ArgsJSON: []byte(`{}`)}}
	var results []string
	yield := func(c toolsy.Chunk) error { results = append(results, string(c.Data)); return nil }
	// Act.
	first := reg.Execute(t.Context(), call, yield)
	call.Input.CallID = "replay"
	replay := reg.Execute(t.Context(), call, yield)
	// Assert.
	require.NoError(t, first)
	require.NoError(t, replay)
	require.Equal(t, 1, effects)
	require.Len(t, results, 2)
	require.NotEmpty(t, results[0])
	require.Equal(t, results[0], results[1])
	require.Len(t, rec.Ended(), 2)
	require.False(t, hasAttrKey(rec.Ended()[0], toolsy.ReplaySourceMetadata))
	source, ok := attrValue(rec.Ended()[1], toolsy.ReplaySourceMetadata)
	require.True(t, ok)
	require.Equal(t, toolsy.ReplaySourceOperation, source.AsString())
	id, ok := attrValue(rec.Ended()[1], "gen_ai.tool.call.id")
	require.True(t, ok)
	require.Equal(t, "replay", id.AsString())
	require.NotContains(t, spanContent(rec.Ended()[1]), "AUDIT_MARKER")
	require.NotContains(t, spanContent(rec.Ended()[0]), "AUDIT_MARKER")
}

package toolsyotel

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/skosovsky/toolsy"
)

type stubTool struct {
	manifest toolsy.ToolManifest
	execute  func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error
}

func (s *stubTool) Manifest() toolsy.ToolManifest { return s.manifest }

func (s *stubTool) Execute(
	ctx context.Context,
	run *toolsy.RunEnv,
	input toolsy.ToolInput,
	yield func(toolsy.Chunk) error,
) error {
	if s.execute != nil {
		return s.execute(ctx, run, input, yield)
	}
	return nil
}

func newSpanRecorder() (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	return tp, rec
}

func attrValue(span sdktrace.ReadOnlySpan, key string) (attribute.Value, bool) {
	for _, kv := range span.Attributes() {
		if string(kv.Key) == key {
			return kv.Value, true
		}
	}
	return attribute.Value{}, false
}

func hasAttrKey(span sdktrace.ReadOnlySpan, key string) bool {
	_, ok := attrValue(span, key)
	return ok
}

func hasEvent(span sdktrace.ReadOnlySpan, name string) bool {
	for _, ev := range span.Events() {
		if ev.Name == name {
			return true
		}
	}
	return false
}

func TestWithTracing_SetsSpanNameAndAttributes(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "weather"},
	}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)

	err := wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{CallID: "call-1", ArgsJSON: []byte(`{}`)},
		func(toolsy.Chunk) error { return nil },
	)
	require.NoError(t, err)

	spans := rec.Ended()
	require.Len(t, spans, 1)
	span := spans[0]
	assert.Equal(t, "execute_tool weather", span.Name())
	assert.Equal(
		t,
		"https://opentelemetry.io/schemas/semconv-genai-dev/0.1.0-dev",
		span.InstrumentationScope().SchemaURL,
	)
	assert.Equal(t, instrumentationName, span.InstrumentationScope().Name)
	provider, ok := attrValue(span, "gen_ai.provider.name")
	require.True(t, ok)
	assert.Equal(t, "unknown", provider.AsString())
	assert.Equal(t, codes.Unset, span.Status().Code)

	toolName, ok := attrValue(span, "gen_ai.tool.name")
	require.True(t, ok)
	assert.Equal(t, "weather", toolName.AsString())

	callID, ok := attrValue(span, "gen_ai.tool.call.id")
	require.True(t, ok)
	assert.Equal(t, "call-1", callID.AsString())
}

func TestWithTracing_ErrorMarksSpan(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "db_tool"},
		execute: func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
			return errors.New("db down")
		},
	}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)

	err := wrapped.Execute(context.Background(), toolsy.NewRunEnv(nil), toolsy.ToolInput{}, func(toolsy.Chunk) error {
		return nil
	})
	require.Error(t, err)

	spans := rec.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, codes.Error, spans[0].Status().Code)
}

func TestWithTracing_ControlPauseIsNeutral(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "human_approval"},
		execute: func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
			return toolsy.ErrPause
		},
	}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)

	err := wrapped.Execute(context.Background(), toolsy.NewRunEnv(nil), toolsy.ToolInput{}, func(toolsy.Chunk) error {
		return nil
	})
	require.ErrorIs(t, err, toolsy.ErrPause)

	spans := rec.Ended()
	require.Len(t, spans, 1)
	span := spans[0]
	assert.Equal(t, codes.Unset, span.Status().Code)
	assert.True(t, hasEvent(span, "tool.control"))

	control, ok := attrValue(span, "toolsy.tool.control_signal")
	require.True(t, ok)
	assert.True(t, control.AsBool())
}

func TestWithTracing_StreamAbortedIsNeutral(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "stream_tool"},
		execute: func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
			return toolsy.ErrStreamAborted
		},
	}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)

	err := wrapped.Execute(context.Background(), toolsy.NewRunEnv(nil), toolsy.ToolInput{}, func(toolsy.Chunk) error {
		return nil
	})
	require.ErrorIs(t, err, toolsy.ErrStreamAborted)

	spans := rec.Ended()
	require.Len(t, spans, 1)
	span := spans[0]
	assert.Equal(t, codes.Unset, span.Status().Code)
	assert.True(t, hasEvent(span, "tool.stream_aborted"))

	aborted, ok := attrValue(span, "toolsy.tool.stream_aborted")
	require.True(t, ok)
	assert.True(t, aborted.AsBool())
}

func TestWithTracing_SoftErrorChunkMarksSpan(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "soft_error_tool"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			if err := yield(toolsy.Chunk{
				Event:    toolsy.EventResult,
				Data:     []byte("budget exceeded"),
				MimeType: toolsy.MimeTypeText,
				IsError:  true,
			}); err != nil {
				return err
			}
			return nil
		},
	}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)

	err := wrapped.Execute(context.Background(), toolsy.NewRunEnv(nil), toolsy.ToolInput{}, func(toolsy.Chunk) error {
		return nil
	})
	require.NoError(t, err)

	spans := rec.Ended()
	require.Len(t, spans, 1)
	span := spans[0]
	assert.Equal(t, codes.Error, span.Status().Code)
	assert.True(t, hasEvent(span, "tool.soft_error"))

	soft, ok := attrValue(span, "toolsy.tool.soft_error")
	require.True(t, ok)
	assert.True(t, soft.AsBool())

	assert.False(t, hasAttrKey(span, "toolsy.tool.soft_error_text"))
}

func TestWithTracing_SoftErrorChunkViaRegistry(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "registry_soft_error"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			return yield(toolsy.Chunk{
				Event:    toolsy.EventResult,
				Data:     []byte("budget exceeded"),
				MimeType: toolsy.MimeTypeText,
				IsError:  true,
			})
		},
	}
	reg, err := toolsy.NewRegistryBuilder().
		Add(tool).
		Use(WithTracing(WithTracerProvider(tp))).
		Build()
	require.NoError(t, err)

	err = reg.Execute(context.Background(), toolsy.ToolCall{
		ToolName: "registry_soft_error",
		Input:    toolsy.ToolInput{CallID: "1", ArgsJSON: []byte(`{}`)},
	}, func(toolsy.Chunk) error { return nil })
	require.NoError(t, err)

	spans := rec.Ended()
	require.Len(t, spans, 1)
	span := spans[0]
	assert.Equal(t, codes.Error, span.Status().Code)

	assert.False(t, hasAttrKey(span, "toolsy.tool.soft_error_text"))
}

func TestMiddleware_ContentCapture_SoftErrorLegacyTextViaRegistry(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "capture_registry_soft_error"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			return yield(toolsy.Chunk{
				Event:    toolsy.EventResult,
				Data:     []byte("budget exceeded"),
				MimeType: toolsy.MimeTypeText,
				IsError:  true,
			})
		},
	}
	reg, err := toolsy.NewRegistryBuilder().
		Add(tool).
		Use(WithTracing(
			WithTracerProvider(tp),
			WithContentCapture(true),
			WithLangfuseCompatibility(true),
		)).
		Build()
	require.NoError(t, err)

	err = reg.Execute(context.Background(), toolsy.ToolCall{
		ToolName: "capture_registry_soft_error",
		Input:    toolsy.ToolInput{CallID: "1", ArgsJSON: []byte(`{}`)},
	}, func(toolsy.Chunk) error { return nil })
	require.NoError(t, err)

	span := rec.Ended()[0]
	output, ok := attrValue(span, "langfuse.observation.output")
	require.True(t, ok)
	assert.Contains(t, output.AsString(), "malformed error chunk")
	assert.Contains(t, output.AsString(), "budget exceeded")

	softText, ok := attrValue(span, "toolsy.tool.soft_error_text")
	require.True(t, ok)
	assert.Equal(t, output.AsString(), softText.AsString())
}

func TestMiddleware_ContentCapture_DisabledDefault_ErrorPath(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "capture_off_err"},
		execute: func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
			return errors.New("sensitive failure")
		},
	}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)

	err := wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{ArgsJSON: []byte(`{"secret":true}`)},
		func(toolsy.Chunk) error { return nil },
	)
	require.Error(t, err)

	span := rec.Ended()[0]
	assert.False(t, hasAttrKey(span, "langfuse.observation.input"))
	assert.False(t, hasAttrKey(span, "langfuse.observation.output"))
	assert.False(t, hasAttrKey(span, "gen_ai.tool.call.arguments"))
	assert.False(t, hasAttrKey(span, "gen_ai.tool.call.result"))
}

func TestMiddleware_ContentCapture_YieldErrorSkipsUndeliveredChunk(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "yield_err"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			if err := yield(toolsy.Chunk{Data: []byte("delivered"), MimeType: toolsy.MimeTypeText}); err != nil {
				return err
			}
			_ = yield(toolsy.Chunk{Data: []byte("undelivered"), MimeType: toolsy.MimeTypeText})
			return nil
		},
	}
	wrapped := WithTracing(
		WithTracerProvider(tp),
		WithContentCapture(true),
		WithLangfuseCompatibility(true),
	)(tool)

	require.NoError(t, wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{ArgsJSON: []byte(`{}`)},
		func(c toolsy.Chunk) error {
			if string(c.Data) == "undelivered" {
				return errors.New("consumer rejected")
			}
			return nil
		},
	))

	span := rec.Ended()[0]
	output, ok := attrValue(span, "langfuse.observation.output")
	require.True(t, ok)
	assert.Equal(t, "delivered", output.AsString())
	assert.NotContains(t, output.AsString(), "undelivered")
}

func TestMiddleware_ContentCapture_DisabledDefault(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{manifest: toolsy.ToolManifest{Name: "capture_off"}}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)

	err := wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{ArgsJSON: []byte(`{"q":"secret"}`)},
		func(toolsy.Chunk) error { return nil },
	)
	require.NoError(t, err)

	span := rec.Ended()[0]
	assert.False(t, hasAttrKey(span, "langfuse.observation.input"))
	assert.False(t, hasAttrKey(span, "langfuse.observation.output"))
	assert.False(t, hasAttrKey(span, "gen_ai.tool.call.arguments"))
	assert.False(t, hasAttrKey(span, "gen_ai.tool.call.result"))
}

func TestMiddleware_ContentCapture_AlwaysSetsOperationAttrs(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tool := &stubTool{manifest: toolsy.ToolManifest{Name: "op_attrs"}}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)

	require.NoError(t, wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{},
		func(toolsy.Chunk) error { return nil },
	))

	span := rec.Ended()[0]
	op, ok := attrValue(span, "gen_ai.operation.name")
	require.True(t, ok)
	assert.Equal(t, "execute_tool", op.AsString())

	assert.False(t, hasAttrKey(span, "langfuse.observation.type"))
}

func TestMiddleware_ContentCapture_Enabled(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	args := []byte(`{"city":"Berlin"}`)
	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "capture_on"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			if err := yield(toolsy.Chunk{Data: []byte("part-1"), MimeType: toolsy.MimeTypeText}); err != nil {
				return err
			}
			return yield(toolsy.Chunk{Data: []byte("part-2"), MimeType: toolsy.MimeTypeText})
		},
	}
	wrapped := WithTracing(
		WithTracerProvider(tp),
		WithContentCapture(true),
		WithLangfuseCompatibility(true),
	)(tool)

	require.NoError(t, wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{ArgsJSON: args},
		func(toolsy.Chunk) error { return nil },
	))

	span := rec.Ended()[0]
	input, ok := attrValue(span, "langfuse.observation.input")
	require.True(t, ok)
	assert.Equal(t, string(args), input.AsString())

	arguments, ok := attrValue(span, "gen_ai.tool.call.arguments")
	require.True(t, ok)
	assert.Equal(t, string(args), displayValue(t, arguments))

	output, ok := attrValue(span, "langfuse.observation.output")
	require.True(t, ok)
	assert.Equal(t, "part-1part-2", output.AsString())

	result, ok := attrValue(span, "gen_ai.tool.call.result")
	require.True(t, ok)
	assert.Equal(t, "part-1part-2", displayValue(t, result))
}

func TestMiddleware_ContentCapture_Truncation(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	hugeArgs := []byte(`{"payload":"` + strings.Repeat("x", 64) + `"}`)
	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "capture_trunc"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			return yield(toolsy.Chunk{Data: []byte(strings.Repeat("y", 64)), MimeType: toolsy.MimeTypeText})
		},
	}
	wrapped := WithTracing(
		WithTracerProvider(tp),
		WithContentCapture(true),
		WithLangfuseCompatibility(true),
		WithMaxPayloadSize(10),
	)(tool)

	require.NoError(t, wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{ArgsJSON: hugeArgs},
		func(toolsy.Chunk) error { return nil },
	))

	span := rec.Ended()[0]
	limit := 10

	input, ok := attrValue(span, "langfuse.observation.input")
	require.True(t, ok)
	assert.NotEmpty(t, input.AsString())
	assert.LessOrEqual(t, len(input.AsString()), limit)

	output, ok := attrValue(span, "langfuse.observation.output")
	require.True(t, ok)
	assert.NotEmpty(t, output.AsString())
	assert.LessOrEqual(t, len(output.AsString()), limit)
}

func TestMiddleware_ContentCapture_ErrorOutput(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	hugeErr := errors.New(strings.Repeat("e", 64))
	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "capture_err"},
		execute: func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
			return hugeErr
		},
	}
	wrapped := WithTracing(
		WithTracerProvider(tp),
		WithContentCapture(true),
		WithLangfuseCompatibility(true),
		WithMaxPayloadSize(10),
	)(tool)

	err := wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{},
		func(toolsy.Chunk) error { return nil },
	)
	require.Error(t, err)

	span := rec.Ended()[0]
	output, ok := attrValue(span, "langfuse.observation.output")
	require.True(t, ok)
	assert.NotEmpty(t, output.AsString())
	assert.LessOrEqual(t, len(output.AsString()), 10)
	assert.False(t, hasAttrKey(span, "gen_ai.tool.call.result"))
}

func TestWithTracing_AsyncToolViaRegistry_SpanEndsAfterBackground(t *testing.T) {
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	block := make(chan struct{})
	var started atomic.Bool
	base := &stubTool{
		manifest: toolsy.ToolManifest{Name: "async_traced"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			started.Store(true)
			<-block
			return yield(toolsy.Chunk{
				Event:    toolsy.EventResult,
				Data:     []byte(`{"ok":true}`),
				MimeType: toolsy.MimeTypeJSON,
			})
		},
	}

	reg, err := toolsy.NewRegistryBuilder().
		Use(WithTracing(WithTracerProvider(tp))).
		Add(toolsy.AsAsyncTool(base)).
		Build()
	require.NoError(t, err)

	err = reg.Execute(
		context.Background(),
		toolsy.ToolCall{
			ToolName: "async_traced",
			Input:    toolsy.ToolInput{CallID: "async-1", ArgsJSON: []byte(`{}`)},
		},
		func(toolsy.Chunk) error { return nil },
	)
	require.NoError(t, err)
	assert.Empty(t, rec.Ended(), "tracing span must not end on sync AsyncAccepted path")

	require.Eventually(t, started.Load, time.Second, 10*time.Millisecond)
	close(block)
	require.Eventually(t, func() bool { return len(rec.Ended()) == 1 }, time.Second, 10*time.Millisecond)

	span := rec.Ended()[0]
	assert.Equal(t, "execute_tool async_traced", span.Name())
}

func TestWithTracing_NestedAsyncTool_FailsRegistryBuild(t *testing.T) {
	tp, _ := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	base := &stubTool{
		manifest: toolsy.ToolManifest{Name: "nested_otel_base", Parameters: map[string]any{"type": "object"}},
	}
	nested := WithTracing(WithTracerProvider(tp))(toolsy.AsAsyncTool(toolsy.AsAsyncTool(base)))

	_, err := toolsy.NewRegistryBuilder().Add(nested).Build()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "multiple AsAsyncTool layers")
	assert.Contains(t, err.Error(), "nested_otel_base")
}

type observedProfile struct{ input string }

func (p *observedProfile) ExecutePrepared(
	_ context.Context,
	c toolsy.PreparedCall,
	invoke toolsy.InvocationHandler,
	yield func(toolsy.Chunk) error,
) error {
	p.input = string(c.Input.ArgsJSON)
	return invoke(yield)
}
func TestTracingPreparedExecution(t *testing.T) {
	// Arrange.
	var calls int
	base, err := toolsy.NewTool(
		"observed",
		"observed",
		func(context.Context, *toolsy.RunEnv, struct{}) (string, error) { calls++; return "ok", nil },
	)
	require.NoError(t, err)
	profile := &observedProfile{}
	build := func(tool toolsy.Tool) (*toolsy.Registry, error) {
		return toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile)).Use(WithTracing()).Add(tool).Build()
	}
	// Act.
	_, unsupported := build(&stubTool{manifest: base.Manifest()})
	reg, err := build(base)
	require.NoError(t, err)
	const raw = `{ }`
	err = reg.Execute(
		t.Context(),
		toolsy.ToolCall{ToolName: "observed", Input: toolsy.ToolInput{ArgsJSON: []byte(raw)}},
		func(toolsy.Chunk) error { return nil },
	)
	// Assert.
	require.ErrorContains(t, unsupported, "no prepared execution boundary")
	require.NoError(t, err)
	require.Equal(t, raw, profile.input)
	require.Equal(t, 1, calls)
}

func TestTracingInputAdmission(t *testing.T) {
	// Arrange.
	tp, rec := newSpanRecorder()
	traceTool := WithTracing(WithTracerProvider(tp))
	base, err := toolsy.NewTypedTool(toolsy.TypedToolSpec[toolsy.NoSubject, toolsy.NoScope, struct{}, string, string]{
		Name: "validate",
		Handler: func(context.Context, toolsy.TypedCallContext[toolsy.NoSubject, toolsy.NoScope], *toolsy.RunEnv, toolsy.ValidatedArgs[struct{}]) (toolsy.ToolResult[string, string], error) {
			t.Fatal("admission dispatched")
			return toolsy.NewToolResult[string, string](""), nil
		},
	})
	require.NoError(t, err)
	input := toolsy.ToolInput{ArgsJSON: []byte("{ }")}
	// Act.
	accepted, err := toolsy.AdmitInput(t.Context(), traceTool(base), toolsy.CallContext{}, input)
	_, unsupported := toolsy.AdmitInput(
		t.Context(),
		traceTool(&stubTool{manifest: base.Manifest()}),
		toolsy.CallContext{},
		input,
	)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, input.ArgsJSON, accepted.ArgsJSON)
	require.ErrorIs(t, unsupported, toolsy.ErrInputAdmissionUnsupported)
	require.Empty(t, rec.Ended())
}

func TestTracingAdmissionLimit(t *testing.T) {
	// Arrange.
	base, err := toolsy.NewTypedTool(toolsy.TypedToolSpec[toolsy.NoSubject, toolsy.NoScope, struct{}, string, string]{
		Name: "limited",
		Handler: func(context.Context, toolsy.TypedCallContext[toolsy.NoSubject, toolsy.NoScope], *toolsy.RunEnv, toolsy.ValidatedArgs[struct{}]) (toolsy.ToolResult[string, string], error) {
			t.Fatal("admission dispatched")
			return toolsy.NewToolResult[string, string](""), nil
		},
	})
	require.NoError(t, err)
	chain := base
	traceTool := WithTracing()
	for range 31 {
		chain = toolsy.WithErrorFormatter()(traceTool(chain))
	}
	chain = traceTool(chain)
	input := toolsy.ToolInput{ArgsJSON: []byte("{}")}
	// Act.
	_, limit := toolsy.AdmitInput(t.Context(), chain, toolsy.CallContext{}, input)
	outer := traceTool(chain)
	_, excess := toolsy.AdmitInput(t.Context(), outer, toolsy.CallContext{}, input)
	direct, ok := outer.(toolsy.InputAdmitter)
	require.True(t, ok)
	_, methodErr := direct.AdmitInput(t.Context(), toolsy.CallContext{}, input)
	// Assert.
	require.NoError(t, limit)
	require.ErrorIs(t, excess, toolsy.ErrInputAdmissionUnsupported)
	require.ErrorIs(t, methodErr, toolsy.ErrInputAdmissionUnsupported)
}

func displayValue(t *testing.T, v attribute.Value) string {
	t.Helper()
	require.Equal(t, attribute.MAP, v.Type())
	kv := v.AsMap()
	require.Len(t, kv, 1)
	require.Equal(t, attribute.Key("metry.value"), kv[0].Key)
	require.Equal(t, attribute.STRING, kv[0].Value.Type())
	return kv[0].Value.AsString()
}

func TestAbortDiagnosticCannotHideFailure(t *testing.T) {
	for _, cause := range []error{
		&toolsy.OperationOutcomeError{Cause: toolsy.ErrStreamAborted, DispatchInvoked: true},
		toolsy.NewInternalError(&toolsy.ResultContractError{Kind: "postcondition", Cause: toolsy.ErrStreamAborted}),
		&toolsy.ToolError{Code: toolsy.CodePolicyDenied, Err: toolsy.ErrStreamAborted},
	} {
		// Arrange.
		tp, rec := newSpanRecorder()
		t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
		tool := &stubTool{
			manifest: toolsy.ToolManifest{Name: "abort"},
			execute:  func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error { return cause },
		}
		wrapped := WithTracing(WithTracerProvider(tp))(tool)
		// Act.
		err := wrapped.Execute(
			t.Context(),
			toolsy.NewRunEnv(nil),
			toolsy.ToolInput{},
			func(toolsy.Chunk) error { return nil },
		)
		// Assert.
		require.ErrorIs(t, err, cause)
		require.Len(t, rec.Ended(), 1)
		span := rec.Ended()[0]
		assert.Equal(t, codes.Error, span.Status().Code)
		assert.False(t, hasAttrKey(span, "toolsy.tool.stream_aborted"))
	}
}

func TestSoftErrorChecksEncodingBeforeSummary(t *testing.T) {
	for _, tc := range []struct{ name, mime, body, want string }{
		{"binary", toolsy.MimeTypeOctetStream, "\xff", ""},
		{"damaged JSON", toolsy.MimeTypeToolErrorJSON, "{\"message\":\"A\xffAUDIT_MARKER\"}", ""},
		{"damaged text", toolsy.MimeTypeText, "A\xffB", "A�B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			tp, rec := newSpanRecorder()
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
			tool := &stubTool{
				manifest: toolsy.ToolManifest{Name: "soft"},
				execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
					return yield(
						toolsy.Chunk{
							IsError:  true,
							Event:    toolsy.EventResult,
							MimeType: tc.mime,
							Data:     []byte(tc.body),
						},
					)
				},
			}
			var seen []string
			redactor := func(kind ContentKind, text string) string {
				if kind == ContentError {
					seen = append(seen, text)
				}
				return text
			}
			wrapped := WithTracing(
				WithTracerProvider(tp),
				WithContentCapture(true),
				WithLangfuseCompatibility(true),
				WithContentRedactor(redactor),
			)(
				tool,
			)
			// Act.
			err := wrapped.Execute(
				t.Context(),
				toolsy.NewRunEnv(nil),
				toolsy.ToolInput{},
				func(toolsy.Chunk) error { return nil },
			)
			// Assert.
			require.NoError(t, err)
			require.Len(t, rec.Ended(), 1)
			span := rec.Ended()[0]
			require.Equal(t, codes.Error, span.Status().Code)
			require.False(t, hasAttrKey(span, "gen_ai.tool.call.result"))
			require.NotContains(t, spanContent(span), "AUDIT_MARKER")
			if tc.want == "" {
				require.Empty(t, seen)
				require.False(t, hasAttrKey(span, "toolsy.tool.soft_error_text"))
			} else {
				require.Len(t, seen, 1)
				require.Contains(t, seen[0], tc.want)
			}
		})
	}
}

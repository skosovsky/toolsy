package toolsyotel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/skosovsky/toolsy"
)

// Include every observable span location, particularly exception event attributes
// and status descriptions, rather than checking only the primary output attribute.
func spanContent(span sdktrace.ReadOnlySpan) string {
	var b strings.Builder
	fmt.Fprint(&b, span.Name(), span.Status().Description, span.Attributes())
	for _, event := range span.Events() {
		fmt.Fprint(&b, event.Name, event.Attributes)
	}
	return b.String()
}

func TestContentPolicy_AllPayloadPaths(t *testing.T) {
	const secret = "SECRET_MARKER_938"
	for _, path := range []string{"result", "soft", "hard", "panic"} {
		for _, capture := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/capture=%t", path, capture), func(t *testing.T) {
				// Arrange.
				tp, rec := newSpanRecorder()
				t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
				opts := []Option{WithTracerProvider(tp), WithContentCapture(capture)}
				tool := contentPolicyTool(path, secret)
				// Act.
				executeContentPolicyPath(t, path, secret, tool, opts)
				// Assert.
				require.Len(t, rec.Ended(), 1)
				text := spanContent(rec.Ended()[0])
				if capture {
					require.Contains(t, text, secret)
				} else {
					require.NotContains(t, text, secret)
				}
			})
		}
	}
}

func TestContentPolicy_RedactionPrecedesExactCap(t *testing.T) {
	const secret = "SECRET_MARKER_AFTER_LONG_PREFIX"
	for _, path := range []string{"result", "soft", "hard", "panic"} {
		t.Run(path, func(t *testing.T) {
			// Arrange: matching the end of a long input proves redaction sees uncapped content.
			tp, rec := newSpanRecorder()
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
			raw := strings.Repeat("界", 100) + secret
			opts := []Option{
				WithTracerProvider(tp),
				WithContentCapture(true),
				WithMaxPayloadSize(7),
				WithContentRedactor(func(_ ContentKind, text string) string {
					if strings.Contains(text, secret) {
						return "SAFE"
					}
					return text
				}),
			}
			tool := contentPolicyTool(path, raw)
			// Act.
			executeContentPolicyPath(t, path, raw, tool, opts)
			// Assert.
			require.Len(t, rec.Ended(), 1)
			span := rec.Ended()[0]
			require.Contains(t, spanContent(span), "SAFE")
			require.NotContains(t, spanContent(span), secret)
			assertCapturedByteCap(t, span, 7)
		})
	}
}

func TestContentPolicy_RedactorPanicFailsClosed(t *testing.T) {
	// Arrange.
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "redactor_failure"},
		execute: func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
			return errors.New("SECRET_MARKER")
		},
	}
	wrapped := WithTracing(
		WithTracerProvider(tp),
		WithContentCapture(true),
		WithMaxPayloadSize(8),
		WithContentRedactor(func(ContentKind, string) string { panic("SECRET_MARKER") }),
	)(
		tool,
	)
	// Act.
	err := wrapped.Execute(
		context.Background(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{ArgsJSON: []byte("SECRET_MARKER")},
		func(toolsy.Chunk) error { return nil },
	)
	// Assert.
	require.EqualError(t, err, "SECRET_MARKER")
	require.Len(t, rec.Ended(), 1)
	require.NotContains(t, spanContent(rec.Ended()[0]), "SECRET_MARKER")
}

func contentPolicyTool(path, content string) *stubTool {
	return &stubTool{
		manifest: toolsy.ToolManifest{Name: "policy"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			switch path {
			case "hard":
				return errors.New(content)
			case "panic":
				panic(content)
			default:
				return yield(
					toolsy.Chunk{IsError: path == "soft", Data: []byte(content), MimeType: toolsy.MimeTypeText},
				)
			}
		},
	}
}

func executeContentPolicyPath(t *testing.T, path, content string, tool *stubTool, opts []Option) {
	t.Helper()
	if path == "panic" {
		defer func() { require.Equal(t, content, recover()) }()
	}
	_ = WithTracing(
		opts...)(
		tool,
	).Execute(context.Background(), toolsy.NewRunEnv(nil), toolsy.ToolInput{ArgsJSON: []byte(content)}, func(toolsy.Chunk) error { return nil })
}

func assertCapturedByteCap(t *testing.T, span sdktrace.ReadOnlySpan, limit int) {
	t.Helper()
	check := func(key, value string) {
		if strings.Contains(key, "input") || strings.Contains(key, "output") || strings.Contains(key, "arguments") ||
			strings.Contains(key, "result") ||
			strings.Contains(key, "error") ||
			strings.Contains(key, "text") ||
			key == "exception.message" {
			require.LessOrEqual(t, len(value), limit)
			require.True(t, utf8.ValidString(value))
		}
	}
	for _, attr := range span.Attributes() {
		if attr.Key == "gen_ai.tool.call.arguments" || attr.Key == "gen_ai.tool.call.result" {
			check(string(attr.Key), displayValue(t, attr.Value))
			continue
		}
		check(string(attr.Key), attr.Value.AsString())
	}
	for _, ev := range span.Events() {
		for _, attr := range ev.Attributes {
			check(string(attr.Key), attr.Value.AsString())
		}
	}
}

func TestControlAndAbortNeverPublishResult(t *testing.T) {
	const marker = "AUDIT_MARKER"
	approval := &toolsy.PendingApprovalError{
		Challenge: toolsy.ApprovalChallenge{DisplayJSON: []byte(`{"reason":"AUDIT_MARKER"}`)},
	}
	for _, cause := range []error{approval, fmt.Errorf("%w %s", toolsy.ErrStreamAborted, marker)} {
		for _, capture := range []bool{false, true} {
			// Arrange.
			tp, rec := newSpanRecorder()
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
			tool := &stubTool{
				manifest: toolsy.ToolManifest{Name: "stop"},
				execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
					if err := yield(toolsy.Chunk{Data: []byte(marker), MimeType: toolsy.MimeTypeText}); err != nil {
						return err
					}
					return cause
				},
			}
			wrapped := WithTracing(
				WithTracerProvider(tp),
				WithContentCapture(capture),
				WithLangfuseCompatibility(true),
			)(
				tool,
			)
			// Act.
			err := wrapped.Execute(
				t.Context(),
				toolsy.NewRunEnv(nil),
				toolsy.ToolInput{ArgsJSON: []byte(marker)},
				func(toolsy.Chunk) error { return nil },
			)
			// Assert.
			require.ErrorIs(t, err, cause)
			require.Len(t, rec.Ended(), 1)
			span := rec.Ended()[0]
			require.False(t, hasAttrKey(span, "gen_ai.tool.call.result"))
			require.False(t, hasAttrKey(span, "toolsy.tool.output"))
			if !capture {
				require.NotContains(t, spanContent(span), marker)
			}
		}
	}
}

func TestExceptionTypeDoesNotExposeDynamicTags(t *testing.T) {
	// Arrange. Even the type of a recovered value can contain caller input.
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	value := &struct {
		Value string `json:"AUDIT_MARKER"`
	}{}
	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "panic"},
		execute:  func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error { panic(value) },
	}
	wrapped := WithTracing(WithTracerProvider(tp))(tool)
	// Act.
	require.PanicsWithValue(t, value, func() {
		_ = wrapped.Execute(
			t.Context(),
			toolsy.NewRunEnv(nil),
			toolsy.ToolInput{},
			func(toolsy.Chunk) error { return nil },
		)
	})
	// Assert.
	require.Len(t, rec.Ended(), 1)
	require.NotContains(t, spanContent(rec.Ended()[0]), "AUDIT_MARKER")
}

type brokenDiagnosticError struct{}

func (*brokenDiagnosticError) Error() string { panic("AUDIT_MARKER") }

func TestCapturePreservesBrokenDiagnostic(t *testing.T) {
	// Arrange.
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	failure := &brokenDiagnosticError{}
	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "error"},
		execute: func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
			return failure
		},
	}
	wrapped := WithTracing(WithTracerProvider(tp), WithContentCapture(true))(tool)
	// Act.
	err := wrapped.Execute(
		t.Context(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{},
		func(toolsy.Chunk) error { return nil },
	)
	// Assert.
	require.Same(t, failure, err)
	require.Len(t, rec.Ended(), 1)
	require.NotContains(t, spanContent(rec.Ended()[0]), "AUDIT_MARKER")
}

func TestExceptionCategoryIsMetadata(t *testing.T) {
	for _, path := range []string{"hard", "panic"} {
		for _, capture := range []bool{false, true} {
			// Arrange.
			tp, rec := newSpanRecorder()
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
			opts := []Option{WithTracerProvider(tp), WithMaxPayloadSize(1), WithContentCapture(capture)}
			want := "error"
			if path == "panic" {
				want = "panic"
			}
			// Act.
			executeContentPolicyPath(t, path, "text", contentPolicyTool(path, "text"), opts)
			// Assert.
			require.Len(t, rec.Ended(), 1)
			events := rec.Ended()[0].Events()
			require.Len(t, events, 1)
			require.Equal(t, "exception", events[0].Name)
			require.Equal(t, "exception.type", string(events[0].Attributes[0].Key))
			require.Equal(t, want, events[0].Attributes[0].Value.AsString())
			assertCapturedByteCap(t, rec.Ended()[0], 1)
		}
	}
}

func TestSkippedBinaryDoesNotReachRedactor(t *testing.T) {
	// Arrange.
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	tool := &stubTool{
		manifest: toolsy.ToolManifest{Name: "binary"},
		execute: func(_ context.Context, _ *toolsy.RunEnv, _ toolsy.ToolInput, yield func(toolsy.Chunk) error) error {
			return yield(
				toolsy.Chunk{Event: toolsy.EventResult, MimeType: toolsy.MimeTypeOctetStream, Data: []byte{0xff}},
			)
		},
	}
	var calls int
	wrapped := WithTracing(
		WithTracerProvider(tp),
		WithContentCapture(true),
		WithContentRedactor(func(kind ContentKind, text string) string {
			if kind == ContentOutput {
				calls++
				return "[empty]"
			}
			return text
		}),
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
	require.Zero(t, calls)
	require.NotContains(t, spanContent(rec.Ended()[0]), "[empty]")
}

func TestStreamToolSummaryBoundary(t *testing.T) {
	for _, mime := range []string{"", toolsy.MimeTypeText, toolsy.MimeTypeOctetStream, toolsy.MimeTypeToolErrorJSON} {
		for _, mode := range []string{"off", "capture", "omit"} {
			t.Run(mode+"/"+mime, func(t *testing.T) {
				checkStreamSummary(t, mime, mode)
			})
		}
	}
}

func checkStreamSummary(t *testing.T, mime, mode string) {
	t.Helper()
	// Arrange. The built-in stream tool can normalize errors before middleware.
	tp, rec := newSpanRecorder()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	chunk := toolsy.Chunk{
		Event:    toolsy.EventResult,
		IsError:  true,
		MimeType: mime,
		Data:     []byte("{\"message\":\"A\xffAUDIT_MARKER\"}"),
	}
	tool, err := toolsy.NewStreamTool(
		"read",
		"read",
		func(_ context.Context, _ *toolsy.RunEnv, _ struct{}, yield func(toolsy.Chunk) error) error {
			return yield(chunk)
		},
		toolsy.WithIndependentStream(),
	)
	require.NoError(t, err)
	var calls int
	redact := func(kind ContentKind, text string) string {
		if kind == ContentError {
			calls++
			if mode == "omit" {
				return "[omitted]"
			}
		}
		return text
	}
	mw := WithTracing(
		WithTracerProvider(tp),
		WithContentCapture(mode != "off"),
		WithLangfuseCompatibility(true),
		WithContentRedactor(redact),
	)
	reg, err := toolsy.NewRegistryBuilder().Use(mw).Add(tool).Build()
	require.NoError(t, err)
	call := toolsy.ToolCall{ToolName: "read", Input: toolsy.ToolInput{ArgsJSON: []byte(`{}`)}}
	var delivered []byte
	// Act.
	err = reg.Execute(
		t.Context(),
		call,
		func(c toolsy.Chunk) error { delivered = append(delivered, c.Data...); return nil },
	)
	// Assert. Explicit opt-in exposes a normalized summary unless the host omits it.
	require.NoError(t, err)
	require.NotEmpty(t, delivered)
	normalized := mime != toolsy.MimeTypeToolErrorJSON
	require.Equal(t, normalized, utf8.Valid(delivered))
	if mode != "off" && normalized {
		require.Equal(t, 1, calls)
	} else {
		require.Zero(t, calls)
	}
	require.Len(t, rec.Ended(), 1)
	span := rec.Ended()[0]
	require.True(t, hasAttrKey(span, "toolsy.tool.soft_error"))
	require.False(t, hasAttrKey(span, "gen_ai.tool.call.result"))
	exposed := mode == "capture" && (mime == "" || mime == toolsy.MimeTypeText)
	require.Equal(t, exposed, strings.Contains(spanContent(span), "AUDIT_MARKER"))
	for _, key := range []string{"toolsy.tool.output", "langfuse.observation.output", "toolsy.tool.soft_error_text"} {
		v, _ := attrValue(span, key)
		require.Equal(t, exposed, strings.Contains(v.AsString(), "AUDIT_MARKER"))
	}
}

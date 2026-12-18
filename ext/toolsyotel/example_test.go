package toolsyotel_test

import (
	"context"
	"fmt"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/ext/toolsyotel"
)

func ExampleWithTracing() {
	ctx := context.Background()
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { _ = tp.Shutdown(ctx) }()
	tool, err := toolsy.NewTool(
		"lookup",
		"Look up a public value",
		func(context.Context, *toolsy.RunEnv, struct{}) (string, error) { return "found", nil },
	)
	if err != nil {
		panic(err)
	}
	registry, err := toolsy.NewRegistryBuilder().
		Use(toolsyotel.WithTracing(toolsyotel.WithTracerProvider(tp))).
		Add(tool).
		Build()
	if err != nil {
		panic(err)
	}
	call := toolsy.ToolCall{ToolName: "lookup", Input: toolsy.ToolInput{CallID: "example", ArgsJSON: []byte(`{}`)}}
	if err := registry.Execute(ctx, call, func(toolsy.Chunk) error { return nil }); err != nil {
		panic(err)
	}
	fmt.Println(recorder.Ended()[0].Name())
	// Output: execute_tool lookup
}

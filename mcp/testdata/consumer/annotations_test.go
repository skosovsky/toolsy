package consumer_test

import (
	"context"
	"errors"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/skosovsky/toolsy"
	bridge "github.com/skosovsky/toolsy/mcp"
)

func TestConsumerAnnotations(t *testing.T) {
	// Arrange.
	local, err := toolsy.NewTool(
		"status",
		"Status",
		func(context.Context, *toolsy.RunEnv, struct{}) (string, error) { return "ok", nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := toolsy.NewRegistry(local)
	if err != nil {
		t.Fatal(err)
	}
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: reg.ToolNames(), Owner: "tenant"})
	if err != nil {
		t.Fatal(err)
	}
	config := bridge.ExportConfig{
		Names: reg.ToolNames(), Implementation: &sdk.Implementation{Name: "tenant", Version: "1"},
		Resolve: func(context.Context, sdk.Request) (toolsy.CallContext, error) {
			return toolsy.NewCallContext("user", "tenant"), nil
		},
		Annotations: map[string]map[string]any{"status": {"readOnlyHint": true, "destructiveHint": false}},
	}
	// Act. Keep the first server after rejecting a new invalid configuration.
	server, err := bridge.Export(view, config)
	if err != nil {
		t.Fatal(err)
	}
	config.Annotations["status"]["readOnlyHint"] = "true"
	invalid, err := bridge.Export(view, config)
	// Assert.
	if invalid != nil || !errors.Is(err, bridge.ErrUnsupported) {
		t.Fatalf("invalid configuration: %v", err)
	}
	a, b := sdk.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "client", Version: "1"}, nil).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	page, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Tools) != 1 || page.Tools[0].Name != "status" {
		t.Fatal("unexpected catalog")
	}
	hints := page.Tools[0].Annotations
	if hints == nil || !hints.ReadOnlyHint || hints.DestructiveHint == nil || *hints.DestructiveHint {
		t.Fatal("lost declared hints")
	}
}

// Example selection keeps discovery, disclosure and step authorization separate.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"sync/atomic"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/examples/host_dispatch/recipe"
	bridge "github.com/skosovsky/toolsy/mcp"
)

// A single host goroutine owns Discover, Updates and all decisions. The SDK
// may enqueue invalidations concurrently. Never share this queue with a reader.
type host struct {
	revision     uint64
	fixture      *sdk.Server
	importer     *bridge.Importer
	source, role string
	current      recipe.CatalogKey
}

type bound struct {
	view    *toolsy.RegistryView
	catalog *recipe.Catalog
	name    string
}

func connect(ctx context.Context, source string, calls *atomic.Int32) (*host, func(), error) {
	server := sdk.NewServer(&sdk.Implementation{Name: "reports", Version: "1"}, nil)
	server.AddTool(
		&sdk.Tool{Name: "report", Description: source + " detail", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			calls.Add(1)
			return &sdk.CallToolResult{StructuredContent: map[string]any{"source": source}}, nil
		},
	)
	hooks, opts, err := bridge.ComposeClient(
		nil,
		bridge.ImportConfig{
			LocalNames: map[string]string{"report": source + "_report"},
			Classify: func(context.Context, *sdk.Tool) ([]toolsy.ToolOption, error) {
				return []toolsy.ToolOption{toolsy.WithReadOnly()}, nil
			},
		},
	)
	if err != nil {
		return nil, nil, err
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "host", Version: "1"}, opts)
	if err = hooks.Install(client); err != nil {
		return nil, nil, err
	}
	a, b := sdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, b, nil)
	if err != nil {
		return nil, nil, err
	}
	cs, err := client.Connect(ctx, a, nil)
	if err != nil {
		_ = ss.Close()
		return nil, nil, err
	}
	imp, err := hooks.Bind(cs, source)
	if err != nil {
		_ = cs.Close()
		_ = ss.Close()
		return nil, nil, err
	}
	return &host{
		fixture: server, importer: imp,
		source: source,
		role:   "analyst",
	}, func() { _ = imp.Close(); _ = cs.Close(); _ = ss.Close() }, nil
}

// The fixture models a separate live ACL for the authenticated principal.
// A real host reloads its revision and step grant from its policy service.
func (h *host) allowed() []string {
	if h.source == "east" && h.role == "analyst" {
		return []string{"east_report"}
	}
	return []string{}
}

// All grant changes go through this method, including a return to a prior role.
func (h *host) setRole(role string) {
	h.current = recipe.CatalogKey{}
	h.revision++
	h.role = role
}

func (h *host) access(context.Context) (recipe.Access, error) {
	for {
		select {
		case event, ok := <-h.importer.Updates():
			if !ok || event.Generation > h.current.Generation {
				h.current = recipe.CatalogKey{}
				return recipe.Access{}, recipe.ErrUnavailable
			}
		default:
			if h.importer.Err() != nil || h.role != h.current.Role || h.current.Source != h.source {
				h.current = recipe.CatalogKey{}
				return recipe.Access{}, recipe.ErrUnavailable
			}
			return recipe.Access{Key: h.current, Show: h.allowed(), Step: h.allowed()}, nil
		}
	}
}

func (h *host) rebuild(ctx context.Context) (*bound, error) {
	h.current = recipe.CatalogKey{}
	snapshot, err := h.importer.Discover(ctx)
	if err != nil {
		return nil, err
	}
	reg, err := toolsy.NewRegistry(snapshot.Tools...)
	if err != nil {
		return nil, err
	}
	view, err := reg.View(toolsy.RegistryViewSpec{Owner: h.source, ToolNames: h.allowed()})
	if err != nil {
		return nil, err
	}
	h.current = recipe.CatalogKey{
		Source:     snapshot.Identity,
		Generation: snapshot.Generation,
		Role:       h.role,
		Revision:   strconv.FormatUint(h.revision, 10),
		Snapshot:   view.Snapshot().ID,
	}
	catalog, err := recipe.NewCatalog(ctx, view, h.current, h.access)
	if err != nil {
		return nil, err
	}
	return &bound{catalog: catalog, view: view, name: h.source + "_report"}, nil
}

func limits() recipe.Budget {
	const maxBytes = 4096
	return recipe.Budget{Count: 1, Bytes: maxBytes, Cost: func(s []recipe.Schema) (int, error) {
		data, err := json.Marshal(struct {
			Tools []recipe.Schema `json:"tools"`
		}{s})
		return len(data), err
	}}
}

// This is a specific application action. The model cannot supply a route.
func (b *bound) read(ctx context.Context) error {
	if err := b.catalog.Admit(ctx, b.name); err != nil {
		return err
	}
	return b.view.Execute(
		ctx,
		toolsy.ToolCall{ToolName: b.name, Input: toolsy.ToolInput{ArgsJSON: []byte("{}")}},
		func(toolsy.Chunk) error { return nil },
	)
}

func run(ctx context.Context) error {
	var calls atomic.Int32
	h, closeHost, err := connect(ctx, "east", &calls)
	if err != nil {
		return err
	}
	defer closeHost()
	b, err := h.rebuild(ctx)
	if err != nil {
		return err
	}
	selected, err := b.catalog.Select(ctx, recipe.Local, "east_report", nil, limits())
	if err != nil {
		return err
	}
	if len(selected.Hits) != 1 {
		return recipe.ErrUnavailable
	}
	schema, err := b.catalog.Schema(ctx, selected.Hits[0].Name)
	if err != nil {
		return err
	}
	fmt.Println(schema.Name, selected.Hits[0].Reason)
	return b.read(ctx)
}

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

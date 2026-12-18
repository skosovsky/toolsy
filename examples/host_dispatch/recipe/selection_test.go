package recipe

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/testutil"
)

func TestSelectionBoundary(t *testing.T) {
	// Arrange.
	var effects int
	var tools []toolsy.Tool
	for _, name := range []string{"report", "breakdown", "documents", "find_slot", "request_booking", "hidden", "foreign"} {
		tools = append(
			tools,
			&testutil.MockTool{
				ManifestVal: toolsy.ToolManifest{
					Name:        name,
					Description: name + " detail",
					Parameters: map[string]any{
						"type":       "object",
						"properties": map[string]any{name + "_key": map[string]any{"type": "string"}},
					},
				},
				ExecuteFn: func(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
					effects++
					return nil
				},
			},
		)
	}
	reg, err := toolsy.NewRegistry(tools...)
	require.NoError(t, err)
	names := []string{"report", "breakdown", "documents", "find_slot", "request_booking"}
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: append(slices.Clone(names), "hidden")})
	require.NoError(t, err)
	ms, err := view.ManifestSet()
	require.NoError(t, err)
	require.NoError(t, toolsy.ValidateManifestContract(ms, []string{"report", "breakdown", "documents"}))
	access := Access{
		Key:  CatalogKey{Source: "local", Generation: 1, Role: "staff", Revision: "r1", Snapshot: view.Snapshot().ID},
		Show: names,
		Step: []string{"report"},
	}
	load := func(context.Context) (Access, error) { return access, nil }
	ctx := t.Context()
	index, err := NewCatalog(ctx, view, access.Key, load)
	require.NoError(t, err)
	limits := Budget{Count: 5, Bytes: 4096, Cost: wireSize}
	// Act.
	found, err := index.Select(ctx, Local, "foreign foreign_key hidden hidden_key", nil, limits)
	// Assert.
	require.NoError(t, err)
	require.Empty(t, found.Hits)
	require.Empty(t, found.Names)
	for _, name := range []string{"foreign", "hidden"} {
		schema, deny := index.Schema(ctx, name)
		require.ErrorIs(t, deny, ErrUnavailable)
		require.Empty(t, schema)
		require.ErrorIs(t, index.Admit(ctx, name), ErrUnavailable)
	}
	require.ErrorIs(t, index.Admit(ctx, "documents"), ErrUnavailable)
	require.NoError(t, index.Admit(ctx, "report"))
	// Selection is not enforcement. The original view still permits documents.
	require.NoError(
		t,
		view.Execute(
			ctx,
			toolsy.ToolCall{ToolName: "documents", Input: toolsy.ToolInput{ArgsJSON: []byte("{}")}},
			func(toolsy.Chunk) error { return nil },
		),
	)
	require.Equal(t, 1, effects)
	checkBudget(t, index)
	checkRevocation(t, index, &access, limits)
	require.Equal(t, 1, effects)
}

func wireSize(s []Schema) (int, error) {
	data, err := json.Marshal(struct {
		Tools []Schema `json:"tools"`
	}{s})
	return len(data), err
}

func checkBudget(t *testing.T, index *Catalog) {
	t.Helper()
	// Arrange.
	ctx := t.Context()
	pair := []string{"find_slot", "request_booking"}
	var schemas []Schema
	for _, name := range pair {
		schema, err := index.Schema(ctx, name)
		require.NoError(t, err)
		schemas = append(schemas, schema)
	}
	exact, err := wireSize(schemas)
	require.NoError(t, err)
	// Act.
	selected, err := index.Select(ctx, Local, "report", pair, Budget{Count: 3, Bytes: exact, Cost: wireSize})
	// Assert.
	require.NoError(t, err)
	require.Equal(t, pair, selected.Names)
	require.Empty(t, selected.Hits)
	require.True(t, selected.Limited)
	for _, b := range []Budget{{Count: 1, Bytes: 4096, Cost: wireSize}, {Count: 3, Bytes: exact - 1, Cost: wireSize}} {
		none, fail := index.Select(ctx, Local, "", pair, b)
		require.ErrorIs(t, fail, ErrBudget)
		require.Empty(t, none)
	}
}

func checkRevocation(t *testing.T, index *Catalog, a *Access, b Budget) {
	t.Helper()
	// Arrange.
	before := *a
	for _, change := range []func(*Access){
		func(v *Access) { v.Key.Source = "other" },
		func(v *Access) { v.Key.Role = "guest" },
		func(v *Access) { v.Key.Generation++ },
		func(v *Access) { v.Key.Revision = "r2" },
		func(v *Access) { v.Key.Snapshot = "changed" },
		func(v *Access) { v.Show = nil },
	} {
		*a = before
		change(a)
		// Act.
		none, err := index.Select(t.Context(), Full, "report", nil, b)
		schema, denied := index.Schema(t.Context(), "report")
		// Assert.
		require.ErrorIs(t, err, ErrUnavailable)
		require.Empty(t, none)
		require.ErrorIs(t, denied, ErrUnavailable)
		require.Empty(t, schema)
		require.ErrorIs(t, index.Admit(t.Context(), "report"), ErrUnavailable)
	}
	*a = before
	b.Cost = func([]Schema) (int, error) { a.Key.Generation++; return 1, nil }
	none, err := index.Select(t.Context(), Local, "report", nil, b)
	require.ErrorIs(t, err, ErrUnavailable)
	require.Empty(t, none)
}

func TestRankReasonsAndSchemaOwnership(t *testing.T) {
	// Arrange. The same query matches a different field in each manifest.
	var tools []toolsy.Tool
	for _, m := range []toolsy.ToolManifest{
		{Name: "alpha", Description: "duplicate"},
		{Name: "beta", Description: "duplicate"},
		{Name: "needle", Description: "duplicate"},
		{Name: "tag", Tags: []string{"needle"}},
		{Name: "desc", Description: "needle"},
		{Name: "parameter", Parameters: map[string]any{"type": "object", "properties": map[string]any{"needle": map[string]any{"type": "string"}}}},
	} {
		tools = append(tools, &testutil.MockTool{ManifestVal: m})
	}
	reg, err := toolsy.NewRegistry(tools...)
	require.NoError(t, err)
	view, err := reg.View(
		toolsy.RegistryViewSpec{ToolNames: []string{"alpha", "beta", "needle", "tag", "desc", "parameter"}},
	)
	require.NoError(t, err)
	a := Access{
		Key:  CatalogKey{Source: "local", Role: "tester", Revision: "1", Generation: 1, Snapshot: view.Snapshot().ID},
		Show: view.ToolNames(),
	}
	ctx := t.Context()
	index, err := NewCatalog(ctx, view, a.Key, func(context.Context) (Access, error) { return a, nil })
	require.NoError(t, err)
	b := Budget{Count: 6, Bytes: 4096, Cost: wireSize}
	// Act.
	result, err := index.Select(ctx, Local, "needle needle", nil, b)
	tied, tieErr := index.Select(ctx, Local, "duplicate", nil, b)
	schema, schemaErr := index.Schema(ctx, "parameter")
	// Assert.
	require.NoError(t, err)
	require.Equal(
		t,
		[]Hit{{"needle", "name"}, {"tag", "tag"}, {"desc", "description"}, {"parameter", "parameter"}},
		result.Hits,
	)
	require.NoError(t, tieErr)
	require.Equal(t, []string{"alpha", "beta", "needle"}, tied.Names)
	require.NoError(t, schemaErr)
	delete(schema.InputSchema, "properties")
	again, err := index.Schema(ctx, "parameter")
	require.NoError(t, err)
	require.Contains(t, again.InputSchema, "properties")
}

func TestQualifiedNameAndTypedProperties(t *testing.T) {
	// Arrange.
	names := []string{"report", "daily", "report.daily", "report-daily", "Report.daily", "invoice"}
	var tools []toolsy.Tool
	for _, name := range names {
		m := toolsy.ToolManifest{Name: name, Description: "same"}
		if name == "invoice" {
			m.Parameters = map[string]any{
				"type":       "object",
				"properties": map[string]map[string]any{"invoice_id": {"type": "string"}},
			}
		}
		tools = append(tools, &testutil.MockTool{ManifestVal: m})
	}
	reg, err := toolsy.NewRegistry(tools...)
	require.NoError(t, err)
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: names})
	require.NoError(t, err)
	a := Access{
		Key:  CatalogKey{Source: "local", Generation: 1, Revision: "1", Role: "analyst", Snapshot: view.Snapshot().ID},
		Show: names,
	}
	idx, err := NewCatalog(t.Context(), view, a.Key, func(context.Context) (Access, error) { return a, nil })
	require.NoError(t, err)
	for query, want := range map[string]Hit{
		"show report.daily": {"report.daily", "name"}, "report-daily": {"report-daily", "name"}, "Report.daily": {"Report.daily", "name"}, "invoice_id": {"invoice", "parameter"},
	} {
		// Act.
		found, findErr := idx.Select(t.Context(), Local, query, nil, Budget{Count: 1, Bytes: 4096, Cost: wireSize})
		// Assert.
		require.NoError(t, findErr)
		if !slices.Equal(found.Hits, []Hit{want}) {
			t.Errorf("%s: got %v, want %v", query, found.Hits, want)
		}
	}
}

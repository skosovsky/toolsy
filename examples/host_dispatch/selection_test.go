package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/examples/host_dispatch/recipe"
)

func TestLocalReportGroup(t *testing.T) {
	// Arrange. Instructions and step order are application decisions.
	ctx := t.Context()
	effects := map[string]int{}
	group := []string{"report", "breakdown", "documents"}
	var tools []toolsy.Tool
	for _, name := range group {
		tool, err := toolsy.NewTool(
			name,
			"Read "+name,
			func(context.Context, *toolsy.RunEnv, struct{}) (string, error) { effects[name]++; return name, nil },
		)
		require.NoError(t, err)
		tools = append(tools, tool)
	}
	reg, err := toolsy.NewRegistry(tools...)
	require.NoError(t, err)
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: group, Owner: "analyst"})
	require.NoError(t, err)
	manifests, err := view.ManifestSet()
	require.NoError(t, err)
	require.NoError(t, toolsy.ValidateManifestContract(manifests, group))
	session, err := view.NewSession()
	require.NoError(t, err)
	saved, err := session.ExportCheckpoint()
	require.NoError(t, err)
	now := recipe.Access{
		Key: recipe.CatalogKey{
			Source:     "reports",
			Generation: 1,
			Role:       "analyst",
			Revision:   "1",
			Snapshot:   view.Snapshot().ID,
		},
		Show: group,
		Step: []string{"report"},
	}
	load := func(context.Context) (recipe.Access, error) { return now, nil }
	index, err := recipe.NewCatalog(ctx, view, now.Key, load)
	require.NoError(t, err)
	budget := recipe.Budget{Count: 3, Bytes: 8192, Cost: func(s []recipe.Schema) (int, error) {
		p, e := json.Marshal(map[string]any{"tools": s})
		return len(p), e
	}}
	// Act. Request a schema only after selection. Admit independently.
	result, err := index.Select(ctx, recipe.Local, "report", group, budget)
	require.NoError(t, err)
	require.Equal(t, group, result.Names)
	schema, err := index.Schema(ctx, "report")
	require.NoError(t, err)
	require.Equal(t, "report", schema.Name)
	call := func(name string) toolsy.ToolCall {
		return toolsy.ToolCall{ToolName: name, Input: toolsy.ToolInput{ArgsJSON: []byte("{}")}}
	}
	yield := func(toolsy.Chunk) error { return nil }
	require.NoError(t, index.Admit(ctx, "report"))
	require.NoError(t, session.Execute(ctx, call("report"), yield))
	require.ErrorIs(t, index.Admit(ctx, "documents"), recipe.ErrUnavailable)
	// Independent rights change after selection and before the next step.
	now.Key.Role = "guest"
	now.Key.Revision = "2"
	now.Show = []string{"breakdown"}
	now.Step = now.Show
	current, resumed, err := refreshAfterRestore(
		ctx,
		reg,
		saved,
		func(context.Context) ([]string, int, error) { return now.Show, 1, nil },
	)
	require.NoError(t, err)
	now.Key.Snapshot = current.Snapshot().ID
	fresh, err := recipe.NewCatalog(ctx, current, now.Key, load)
	require.NoError(t, err)
	// Assert. The old session stays behind its original admission check.
	for _, idx := range []*recipe.Catalog{index, fresh} {
		require.ErrorIs(t, idx.Admit(ctx, "report"), recipe.ErrUnavailable)
		hidden, denied := idx.Schema(ctx, "documents")
		require.ErrorIs(t, denied, recipe.ErrUnavailable)
		require.Empty(t, hidden)
		require.ErrorIs(t, idx.Admit(ctx, "documents"), recipe.ErrUnavailable)
	}
	old, err := index.Select(ctx, recipe.Full, "", nil, budget)
	require.ErrorIs(t, err, recipe.ErrUnavailable)
	require.Empty(t, old)
	visible, err := fresh.Select(ctx, recipe.Full, "", nil, budget)
	require.NoError(t, err)
	require.Equal(t, []string{"breakdown"}, visible.Names)
	require.Error(t, resumed.Execute(ctx, call("documents"), yield))
	require.Equal(t, map[string]int{"report": 1}, effects)
}

package main

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy/examples/host_dispatch/recipe"
)

func TestSourceAndGeneration(t *testing.T) {
	// Arrange. Both servers expose report. Only east is granted.
	ctx := t.Context()
	var east, west atomic.Int32
	left, closeLeft, err := connect(ctx, "east", &east)
	require.NoError(t, err)
	defer closeLeft()
	right, closeRight, err := connect(ctx, "west", &west)
	require.NoError(t, err)
	defer closeRight()
	a, err := left.rebuild(ctx)
	require.NoError(t, err)
	b, err := right.rebuild(ctx)
	require.NoError(t, err)
	first, err := a.catalog.Select(ctx, recipe.Local, "east_report", nil, limits())
	require.NoError(t, err)
	require.Equal(t, []string{"east_report"}, first.Names)
	// Act.
	hidden, err := b.catalog.Select(ctx, recipe.Full, "report", nil, limits())
	guessed, denied := a.catalog.Schema(ctx, "west_report")
	current, refreshErr := left.rebuild(ctx)
	// Assert.
	require.NoError(t, err)
	require.Empty(t, hidden.Names)
	require.Empty(t, hidden.Hits)
	require.ErrorIs(t, denied, recipe.ErrUnavailable)
	require.Empty(t, guessed)
	require.NoError(t, refreshErr)
	checkRejected(t, a)
	require.ErrorIs(t, b.read(ctx), recipe.ErrUnavailable)
	require.Zero(t, west.Load())
	require.Zero(t, east.Load())
	require.NoError(t, current.read(ctx))
	require.EqualValues(t, 1, east.Load())
	left.setRole("guest")
	checkRejected(t, current)
	require.EqualValues(t, 1, east.Load())
}

func checkRejected(t *testing.T, old *bound) {
	t.Helper()
	// Arrange.
	ctx := t.Context()
	// Act.
	result, err := old.catalog.Select(ctx, recipe.Full, "", nil, limits())
	schema, schemaErr := old.catalog.Schema(ctx, "east_report")
	// Assert.
	require.ErrorIs(t, err, recipe.ErrUnavailable)
	require.Empty(t, result)
	require.ErrorIs(t, schemaErr, recipe.ErrUnavailable)
	require.Equal(t, recipe.Schema{}, schema)
	require.ErrorIs(t, old.read(ctx), recipe.ErrUnavailable)
}

func TestRebuildAfterNotification(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	var calls atomic.Int32
	h, closeHost, err := connect(ctx, "east", &calls)
	require.NoError(t, err)
	defer closeHost()
	old, err := h.rebuild(ctx)
	require.NoError(t, err)
	// Act. Add an ungranted tool to trigger a real SDK list change.
	h.fixture.AddTool(
		&sdk.Tool{Name: "private", Description: "hidden", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			calls.Add(1)
			return nil, recipe.ErrUnavailable
		},
	)
	require.Eventually(
		t,
		func() bool { return old.catalog.Admit(ctx, "east_report") != nil },
		5*time.Second,
		10*time.Millisecond,
	)
	current, err := h.rebuild(ctx)
	// Assert.
	require.NoError(t, err)
	checkRejected(t, old)
	all, err := current.catalog.Select(ctx, recipe.Full, "", nil, limits())
	require.NoError(t, err)
	require.Equal(t, []string{"east_report"}, all.Names)
	require.ErrorIs(t, current.catalog.Admit(ctx, "private"), recipe.ErrUnavailable)
	require.Zero(t, calls.Load())
}

func TestReturningRoleNeedsFreshCatalog(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	var effects atomic.Int32
	h, closeHost, err := connect(ctx, "east", &effects)
	require.NoError(t, err)
	defer closeHost()
	before, err := h.rebuild(ctx)
	require.NoError(t, err)
	revision := h.current.Revision
	// Act.
	h.setRole("guest")
	checkRejected(t, before)
	h.setRole("analyst")
	// Assert.
	checkRejected(t, before)
	fresh, err := h.rebuild(ctx)
	require.NoError(t, err)
	require.NotEqual(t, revision, h.current.Revision)
	checkRejected(t, before)
	require.Zero(t, effects.Load())
	require.NoError(t, fresh.read(ctx))
	require.EqualValues(t, 1, effects.Load())
}

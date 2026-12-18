package main

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
)

func TestRefreshAfterRestore(t *testing.T) {
	// Arrange. The durable snapshot still includes pay.
	effects := 0
	pay, err := toolsy.NewTool(
		"pay",
		"Pay",
		func(context.Context, *toolsy.RunEnv, struct{}) (string, error) { effects++; return "paid", nil },
	)
	require.NoError(t, err)
	read, err := toolsy.NewTool(
		"read",
		"Read",
		func(context.Context, *toolsy.RunEnv, struct{}) (string, error) { return "read", nil },
	)
	require.NoError(t, err)
	reg, err := toolsy.NewRegistryBuilder().Add(pay, read).Build()
	require.NoError(t, err)
	old, err := reg.View(toolsy.RegistryViewSpec{ToolNames: reg.ToolNames(), Owner: "host", Reason: "demo"})
	require.NoError(t, err)
	session, err := old.NewSession(toolsy.WithMaxCalls(50))
	require.NoError(t, err)
	require.NoError(t, toolsy.SetSessionState(session, "marker", "stored"))
	saved, err := session.ExportCheckpoint()
	require.NoError(t, err)
	require.Contains(t, saved.Binding.View.ToolNames, "pay")
	call := func(name, id string) toolsy.ToolCall {
		return toolsy.ToolCall{ToolName: name, Input: toolsy.ToolInput{CallID: id, ArgsJSON: []byte("{}")}}
	}
	yield := func(toolsy.Chunk) error { return nil }
	for _, names := range [][]string{{"read"}, nil, reg.ToolNames()} {
		// Act. Current grants are loaded from the host, independent of the checkpoint.
		view, current, refreshErr := refreshAfterRestore(
			t.Context(),
			reg,
			saved,
			func(context.Context) ([]string, int, error) { return names, 1, nil },
		)
		require.NoError(t, refreshErr)
		catalog, catalogErr := view.ManifestSet()
		require.NoError(t, catalogErr)
		// Assert.
		require.ElementsMatch(t, names, catalog.Names())
		require.ElementsMatch(t, names, current.Binding().ToolNames)
		marker, ok := toolsy.GetSessionState[string](current, "marker")
		require.Equal(t, len(names) == 2, ok)
		if ok {
			require.Equal(t, "stored", marker)
		}
		if len(names) < 2 {
			require.False(t, catalog.Has("pay"))
			require.Error(t, current.Execute(t.Context(), call("pay", "denied"), yield))
			require.Zero(t, effects)
		}
		if len(names) > 0 {
			_, limited, limitErr := refreshAfterRestore(
				t.Context(),
				reg,
				saved,
				func(context.Context) ([]string, int, error) { return names, 1, nil },
			)
			require.NoError(t, limitErr)
			require.NoError(t, limited.Execute(t.Context(), call("read", "first"), yield))
			require.ErrorIs(t, limited.Execute(t.Context(), call("read", "second"), yield), toolsy.ErrMaxCallsExceeded)
		}
	}
	for _, loadErr := range []error{nil, errors.New("permissions offline")} {
		_, current, refreshErr := refreshAfterRestore(
			t.Context(),
			reg,
			saved,
			func(context.Context) ([]string, int, error) { return reg.ToolNames(), 0, loadErr },
		)
		require.Error(t, refreshErr)
		require.Nil(t, current)
	}
}

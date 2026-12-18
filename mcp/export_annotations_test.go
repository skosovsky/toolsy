package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
)

func catalogConfig(
	t *testing.T,
	names []string,
	owner string,
	calls *atomic.Int32,
) (*toolsy.RegistryView, ExportConfig) {
	t.Helper()
	builder := toolsy.NewRegistryBuilder()
	for name, desc := range map[string]string{"status": "Status", "departments": "Departments", "stores": "Stores"} {
		local, err := toolsy.NewProxyTool(
			name,
			desc,
			[]byte(`{"type":"object"}`),
			func(_ context.Context, _ *toolsy.RunEnv, _ []byte, yield func(toolsy.Chunk) error) error {
				calls.Add(1)
				return yield(toolsy.Chunk{Event: toolsy.EventResult, Data: []byte("ok"), MimeType: "text/plain"})
			},
		)
		require.NoError(t, err)
		builder.Add(local)
	}
	registry, err := builder.Build()
	require.NoError(t, err)
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: names, Owner: owner})
	require.NoError(t, err)
	return view, ExportConfig{
		Names:          names,
		Implementation: &sdk.Implementation{Name: "catalog", Version: "1"},
		Resolve: func(context.Context, sdk.Request) (toolsy.CallContext, error) {
			return toolsy.NewCallContext("user", owner), nil
		},
	}
}

func catalogServer(t *testing.T, mode string) *sdk.Server {
	t.Helper()
	view, config := catalogConfig(t, []string{"status", "departments", "stores"}, "scope", new(atomic.Int32))
	switch mode {
	case "scoped":
		config.Annotations = make(map[string]map[string]any)
		for _, name := range config.Names {
			config.Annotations[name] = map[string]any{"readOnlyHint": true, "destructiveHint": false}
		}
	case "explicit":
		config.Annotations = map[string]map[string]any{
			"departments": {"readOnlyHint": false, "idempotentHint": false},
			"status":      {"idempotentHint": true, "openWorldHint": false, "title": "Status"},
		}
	}
	server, err := Export(view, config)
	require.NoError(t, err)
	if config.Annotations != nil {
		config.Annotations["status"]["readOnlyHint"] = false
		clear(config.Annotations["departments"])
		clear(config.Annotations)
	}
	return server
}

func catalogHTTP(t *testing.T, server *sdk.Server) *httptest.Server {
	t.Helper()
	host := httptest.NewServer(
		sdk.NewStreamableHTTPHandler(
			func(*http.Request) *sdk.Server { return server },
			&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
		),
	)
	t.Cleanup(host.Close)
	return host
}

func TestAnnotationStdioHelper(t *testing.T) {
	mode := os.Getenv("TOOLSY_ANNOTATION_MODE")
	if mode == "" {
		return
	}
	server := catalogServer(t, mode)
	if err := server.Run(t.Context(), &sdk.StdioTransport{}); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func catalogSTDIO(t *testing.T, mode string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAnnotationStdioHelper$")
	cmd.Env = append(os.Environ(), "TOOLSY_ANNOTATION_MODE="+mode)
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	raw, err := json.Marshal(
		map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/list",
			"params": map[string]any{
				"_meta": map[string]any{
					sdk.MetaKeyProtocolVersion:    "2026-07-28",
					sdk.MetaKeyClientCapabilities: map[string]any{},
				},
			},
		},
	)
	require.NoError(t, err)
	_, err = in.Write(append(raw, '\n'))
	require.NoError(t, err)
	var response json.RawMessage
	err = json.NewDecoder(out).Decode(&response)
	require.NoError(t, in.Close())
	require.NoError(t, cmd.Wait())
	require.NoError(t, err)
	return string(response)
}

func catalogTools(t *testing.T, body string) string {
	t.Helper()
	var envelope struct {
		Result struct {
			Tools      json.RawMessage `json:"tools"`
			ResultType string          `json:"resultType"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &envelope))
	require.Equal(t, "complete", envelope.Result.ResultType, body)
	return string(envelope.Result.Tools)
}

func TestAnnotationWire(t *testing.T) {
	// Arrange.
	raw, err := os.ReadFile("testdata/annotations.json")
	require.NoError(t, err)
	var fixture map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fixture))
	for _, mode := range []string{"plain", "scoped", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			host := catalogHTTP(t, catalogServer(t, mode))
			// Act.
			status, body := sendFilesRPC(t, host, "tools/list", "{}", false)
			stdio := catalogSTDIO(t, mode)
			// Assert.
			require.Equal(t, http.StatusOK, status)
			for _, result := range []string{body, stdio} {
				require.JSONEq(t, string(fixture[mode]), catalogTools(t, result))
			}
		})
	}
}

func TestAnnotationValidation(t *testing.T) {
	// Arrange.
	view, config := catalogConfig(t, []string{"status", "stores"}, "scope", new(atomic.Int32))
	config.Names = []string{"status"}
	for _, bad := range []map[string]map[string]any{
		{"missing": {"title": "Unknown"}}, {"stores": {"readOnlyHint": true}},
		{"status": {"title": false}}, {"status": {"title": "\xff"}}, {"status": {"readOnlyHint": "true"}},
		{"status": {"destructiveHint": nil}}, {"status": {"openWorldHint": 1}}, {"status": {"idempotentHint": []bool{}}},
		{"status": {"ReadOnlyHint": true}}, {"status": nil}, {"status": {}},
	} {
		if _, ok := bad["status"]; !ok {
			bad["status"] = map[string]any{"readOnlyHint": true}
		}
		config.Annotations = bad
		// Act.
		server, err := Export(view, config)
		// Assert.
		require.ErrorIs(t, err, ErrUnsupported)
		require.Nil(t, server)
	}
}

func TestAnnotationScopes(t *testing.T) {
	// Arrange. The same name carries different hints in two host scopes.
	var effectsA, effectsB, resolves atomic.Int32
	a, left := catalogConfig(t, []string{"status"}, "a", &effectsA)
	b, right := catalogConfig(t, []string{"status", "stores"}, "b", &effectsB)
	left.Annotations = map[string]map[string]any{"status": {"readOnlyHint": true, "idempotentHint": true}}
	right.Annotations = map[string]map[string]any{"status": {"readOnlyHint": false}}
	left.Resolve = func(context.Context, sdk.Request) (toolsy.CallContext, error) {
		if resolves.Add(1) >= 3 {
			return toolsy.CallContext{}, ErrUnsupported
		}
		return toolsy.NewCallContext("user", "a"), nil
	}
	first, err := Export(a, left)
	require.NoError(t, err)
	second, err := Export(b, right)
	require.NoError(t, err)
	one, two := catalogHTTP(t, first), catalogHTTP(t, second)
	// Act. Revoke between authorization in middleware and the registered handler.
	_, listA := sendFilesRPC(t, one, toolListMethod, "{}", false)
	_, listB := sendFilesRPC(t, two, toolListMethod, "{}", false)
	const call = `{"name":"status","arguments":{}}`
	_, denied := sendFilesRPC(t, one, toolCallMethod, call, false)
	_, allowed := sendFilesRPC(t, two, toolCallMethod, call, false)
	// Assert.
	require.NotContains(t, catalogTools(t, listA), "stores")
	require.Contains(t, catalogTools(t, listA), `"readOnlyHint":true`)
	require.Contains(t, catalogTools(t, listB), "stores")
	require.Contains(t, catalogTools(t, listB), `"readOnlyHint":false`)
	require.NotContains(t, catalogTools(t, listB), "idempotentHint")
	require.Contains(t, denied, "export authority")
	require.Contains(t, allowed, `"text":"ok"`)
	require.EqualValues(t, 3, resolves.Load())
	require.Zero(t, effectsA.Load())
	require.EqualValues(t, 1, effectsB.Load())
}

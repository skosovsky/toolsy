package mcp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/mcp"
)

// attachmentHTTP is an example of configuring an application-owned endpoint.
func attachmentHTTP(resolve func(context.Context, sdk.Request) (toolsy.CallContext, error)) (http.Handler, error) {
	const name = "describe_attachment"
	const inlineBytes = 64 << 10
	file := mcp.InlineFileInputSchema()
	file["x-mcp-file"] = map[string]any{"maxSize": inlineBytes, "accept": []string{"application/pdf", ".txt"}}
	schema, err := json.Marshal(map[string]any{
		"type": "object", "required": []string{"label", "attachment"},
		"properties": map[string]any{"label": map[string]any{"type": "string"}, "attachment": file},
	})
	if err != nil {
		return nil, err
	}
	tool, err := toolsy.NewProxyTool(name, "Describe an attachment", schema, describeAttachment)
	if err != nil {
		return nil, err
	}
	registry, err := toolsy.NewRegistry(tool)
	if err != nil {
		return nil, err
	}
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: []string{name}, Owner: "attachments"})
	if err != nil {
		return nil, err
	}
	server, err := mcp.Export(view, mcp.ExportConfig{
		Names: []string{name}, Implementation: &sdk.Implementation{Name: "attachments", Version: "1"},
		Resolve: resolve, MaxInlineFileBytes: inlineBytes,
	})
	if err != nil {
		return nil, err
	}
	return sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return server },
		&sdk.StreamableHTTPOptions{Stateless: true, MaxRequestBodyBytes: 128 << 10},
	), nil
}

// Both the attachment and its business projection belong to the application.
type attachment struct {
	ID       string `json:"id"`
	Filename string `json:"name"`
	MIMEType string `json:"mimeType"`
	Bytes    []byte `json:"data"`
}

func describeAttachment(_ context.Context, _ *toolsy.RunEnv, raw []byte, yield func(toolsy.Chunk) error) error {
	var input struct {
		Label string     `json:"label"`
		File  attachment `json:"attachment"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return err
	}
	// Keep the response about the file, without reflecting the file bytes.
	result, err := json.Marshal(
		map[string]any{"label": input.Label, "type": input.File.MIMEType, "size": len(input.File.Bytes)},
	)
	if err != nil {
		return err
	}
	return yield(toolsy.Chunk{Event: toolsy.EventResult, MimeType: toolsy.MimeTypeJSON, Data: result})
}

func TestInlineFileExample(t *testing.T) {
	// Arrange the example endpoint with the application's resolver.
	handler, err := attachmentHTTP(func(context.Context, sdk.Request) (toolsy.CallContext, error) {
		return toolsy.NewCallContext("user", "attachments"), nil
	})
	require.NoError(t, err)
	host := httptest.NewServer(handler)
	t.Cleanup(host.Close)
	client := sdk.NewClient(&sdk.Implementation{Name: "example host", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{
		Endpoint: host.URL, HTTPClient: host.Client(),
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, session.Close()) })

	// Act and assert: the same app type works for two media types.
	for _, tc := range []struct{ raw, result string }{
		{
			`{"label":"one","attachment":{"id":"p","mimeType":"application/pdf","size":4,"data":"JVBERg=="}}`,
			`{"label":"one","type":"application/pdf","size":4}`,
		},
		{
			`{"label":"two","attachment":{"id":"t","mimeType":"text/plain","size":3,"data":"YWJj"}}`,
			`{"label":"two","type":"text/plain","size":3}`,
		},
	} {
		result, callErr := session.CallTool(t.Context(), &sdk.CallToolParams{
			Name: "describe_attachment", Arguments: json.RawMessage(tc.raw),
		})
		require.NoError(t, callErr)
		require.False(t, result.IsError)
		raw, marshalErr := json.Marshal(result.StructuredContent)
		require.NoError(t, marshalErr)
		require.JSONEq(t, tc.result, string(raw))
	}
}

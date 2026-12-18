package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
)

func filesTestSchema(t *testing.T) []byte {
	t.Helper()
	first := InlineFileInputSchema()
	first[inlineFileKeyword] = map[string]any{"accept": []string{"application/octet-stream"}, "maxSize": 4}
	first["required"] = []string{"id", "mimeType", "size", "digest"}
	larger, smaller := InlineFileInputSchema(), InlineFileInputSchema()
	larger[inlineFileKeyword] = map[string]any{"maxSize": 4}
	smaller[inlineFileKeyword] = map[string]any{"maxSize": 2}
	raw, err := json.Marshal(map[string]any{
		"type": "object", "required": []string{"label", "items"},
		"properties": map[string]any{
			"label": map[string]any{"type": "string", "minLength": 1},
			"extra": map[string]any{"anyOf": []any{larger, smaller, map[string]any{"type": "boolean"}}},
			"items": map[string]any{"type": "array", "items": map[string]any{"oneOf": []any{
				first, map[string]any{"type": "string", "const": "none"},
			}}},
		},
	})
	require.NoError(t, err)
	return raw
}

func TestExportInlineFilesHTTP(t *testing.T) {
	// Arrange: an SDK HTTP server and an application that owns its input type.
	var calls atomic.Int32
	host := newFilesTestHost(t, 6, 1024, &calls, filesTestAuthority{})

	// Act: discover, list with the host's capabilities, then call without them.
	status, body := sendFilesRPC(t, host, "server/discover", `{}`, true)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"io.modelcontextprotocol/files":{"maxInlineBytes":6}`)
	status, body = sendFilesRPC(t, host, "tools/list", `{}`, true)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"x-mcp-file"`)
	require.Contains(t, body, `"required":["id","mimeType","size"]`)
	require.Contains(t, body, `"maxSize":4`)
	require.Contains(t, body, `"oneOf"`)
	require.Contains(t, body, `"anyOf"`)
	require.Contains(t, body, `"label":{"minLength":1,"type":"string"}`)
	status, body = sendFilesRPC(t, host, "tools/call", `{"name":"inspect","arguments":{"label":"payload","items":[
	  {"id":"first","mimeType":"application/octet-stream","size":4,"data":"AP+A/w==",
	   "digest":{"algorithm":"sha-256","value":"uZLEjq-luLkcThy8yNqCP2fbdRbLy_fFexOj5syEu_0"}},
	  {"id":"second","mimeType":"text/plain","size":0,
	   "digest":{"algorithm":"sha-256","value":"47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU"}}]}}`, false)

	// Assert: each byte arrived unchanged, including the empty file, once.
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"text":"payload:first:application/octet-stream:00ff80ff;second:text/plain:;"`)
	require.EqualValues(t, 1, calls.Load())
}

type filesTestAuthority struct {
	annotations map[string]map[string]any
	resolve     func(context.Context, sdk.Request) (toolsy.CallContext, error)
	deny        bool
	approval    bool
	schema      []byte
	pageSize    int
}

func newFilesTestHost(
	t *testing.T,
	limit, bodyLimit int64,
	calls *atomic.Int32,
	authority filesTestAuthority,
) *httptest.Server {
	t.Helper()
	var options []toolsy.ToolOption
	if authority.approval {
		options = append(options, toolsy.WithRequiresConfirmation())
	}
	schema := authority.schema
	if schema == nil {
		schema = filesTestSchema(t)
	}
	tool, err := toolsy.NewProxyTool("inspect", "Inspect attachments", schema,
		func(_ context.Context, _ *toolsy.RunEnv, args []byte, yield func(toolsy.Chunk) error) error {
			calls.Add(1)
			return inspectTestFiles(args, yield)
		}, options...)
	require.NoError(t, err)
	plain, err := toolsy.NewProxyTool("plain", "Plain tool", []byte(`{"type":"object"}`),
		func(_ context.Context, _ *toolsy.RunEnv, _ []byte, yield func(toolsy.Chunk) error) error {
			return yield(toolsy.Chunk{Event: toolsy.EventResult, MimeType: "text/plain", Data: []byte("plain")})
		})
	require.NoError(t, err)
	builder := toolsy.NewRegistryBuilder()
	if authority.deny {
		builder = toolsy.NewRegistryBuilder(
			toolsy.WithPolicy("current", toolsy.PolicyFunc(func(context.Context, toolsy.PolicyRequest) toolsy.Decision {
				return toolsy.DenyDecision("denied")
			})),
		)
	}
	if authority.approval {
		profile, profileErr := toolsy.NewOperationProfile(toolsy.OperationProfileConfig{
			Store: toolsy.NewMemoryOperationStore(), Issuer: "host", Clock: time.Now, Lease: time.Minute,
			Codec: toolsy.JSONResultCodec[any, string]{},
			Prepare: func(_ context.Context, call toolsy.PreparedCall) (toolsy.OperationIntent, error) {
				return toolsy.OperationIntent{
					Namespace: "export", Scope: "tenant", Subject: "user", OperationID: "inspect",
					AttemptID: call.Input.CallID, PolicyFingerprint: "current", CanonicalDigest: "fixed",
					CanonicalRules: "json", DisplayJSON: []byte(`{}`),
				}, nil
			},
		})
		require.NoError(t, profileErr)
		builder = toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile))
	}
	registry, err := builder.Add(tool, plain).Build()
	require.NoError(t, err)
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: []string{"inspect", "plain"}, Owner: "tenant"})
	require.NoError(t, err)
	if authority.resolve == nil {
		authority.resolve = func(context.Context, sdk.Request) (toolsy.CallContext, error) {
			return toolsy.NewCallContext("user", "tenant"), nil
		}
	}
	server, err := Export(view, ExportConfig{
		Names:              []string{"inspect", "plain"},
		Annotations:        authority.annotations,
		Implementation:     &sdk.Implementation{Name: "inspect", Version: "1"},
		Resolve:            authority.resolve,
		MaxInlineFileBytes: limit,
		ServerOptions: &sdk.ServerOptions{
			PageSize: authority.pageSize,
			Capabilities: &sdk.ServerCapabilities{Extensions: map[string]any{
				"io.modelcontextprotocol/files": map[string]any{"upload": map[string]any{}},
				"example.com/unrelated":         map[string]any{},
			}},
		},
		Control: func(_ context.Context, _ *sdk.CallToolRequest, err error) (*sdk.CallToolResult, error) {
			if _, pending := errors.AsType[*toolsy.PendingApprovalError](err); !pending {
				return nil, err
			}
			return &sdk.CallToolResult{InputRequests: sdk.InputRequestMap{}, RequestState: "approval-needed"}, nil
		},
	})
	require.NoError(t, err)
	host := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server },
		&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: bodyLimit}))
	t.Cleanup(host.Close)
	return host
}

func sendFilesRPC(t *testing.T, host *httptest.Server, method, params string, declareFiles bool) (int, string) {
	t.Helper()
	return sendFilesRPCVersion(t, host, method, params, declareFiles, "2026-07-28")
}

func sendFilesRPCVersion(
	t *testing.T,
	host *httptest.Server,
	method, params string,
	declareFiles bool,
	revision string,
) (int, string) {
	t.Helper()
	meta := map[string]any{sdk.MetaKeyProtocolVersion: revision, sdk.MetaKeyClientCapabilities: map[string]any{}}
	if declareFiles {
		meta[sdk.MetaKeyClientCapabilities] = map[string]any{"extensions": map[string]any{
			"io.modelcontextprotocol/files": map[string]any{},
		}}
	}
	var decoded map[string]any
	decoder := json.NewDecoder(strings.NewReader(params))
	decoder.UseNumber()
	require.NoError(t, decoder.Decode(&decoded))
	if revision >= "2026-07-28" {
		decoded["_meta"] = meta
	}
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": decoded})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, host.URL, bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", revision)
	req.Header.Set("Mcp-Method", method)
	if method == "tools/call" {
		req.Header.Set("Mcp-Name", decoded["name"].(string))
	}
	res, err := host.Client().Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res.StatusCode, string(body)
}

func inspectTestFiles(args []byte, yield func(toolsy.Chunk) error) error {
	var input struct {
		Label string            `json:"label"`
		Items []json.RawMessage `json:"items"`
		Extra json.RawMessage   `json:"extra"`
	}
	if err := json.Unmarshal(args, &input); err != nil {
		return err
	}
	var observed strings.Builder
	observed.WriteString(input.Label + ":")
	if len(input.Extra) > 0 && input.Extra[0] == '{' {
		input.Items = append(input.Items, input.Extra)
	}
	for _, item := range input.Items {
		if string(item) == `"none"` {
			continue
		}
		var attachment struct {
			ID   string `json:"id"`
			MIME string `json:"mimeType"`
			Data []byte `json:"data"`
		}
		if err := json.Unmarshal(item, &attachment); err != nil {
			return err
		}
		fmt.Fprintf(&observed, "%s:%s:%x;", attachment.ID, attachment.MIME, attachment.Data)
	}
	return yield(toolsy.Chunk{Event: toolsy.EventResult, MimeType: "text/plain", Data: []byte(observed.String())})
}

func TestExportInlineFilesDiscoveryAndDisabledHTTP(t *testing.T) {
	// Arrange: two independent servers, one opted in.
	var calls atomic.Int32
	enabled := newFilesTestHost(t, 6, 1024, &calls, filesTestAuthority{})
	disabled := newFilesTestHost(t, 0, 1024, &calls, filesTestAuthority{})

	// Act and assert: old initialize and disabled discovery never advertise Files.
	status, body := sendFilesRPCVersion(
		t,
		enabled,
		"initialize",
		`{"protocolVersion":"2025-11-25","clientInfo":{"name":"host","version":"1"},"capabilities":{}}`,
		false,
		"2025-11-25",
	)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"protocolVersion":"2025-11-25"`)
	require.NotContains(t, body, filesExtension)
	status, body = sendFilesRPC(t, disabled, "server/discover", `{}`, true)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "example.com/unrelated")
	require.NotContains(t, body, filesExtension)
	status, body = sendFilesRPC(t, disabled, "tools/list", `{}`, true)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"x-mcp-file"`)
	require.Contains(t, body, `"required":["id","mimeType","size"]`)
	var listing struct {
		Result struct {
			Tools []struct {
				Name        string          `json:"name"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &listing))
	require.Len(t, listing.Result.Tools, 2)
	for _, tool := range listing.Result.Tools {
		if tool.Name == "inspect" {
			require.JSONEq(t, string(filesTestSchema(t)), string(tool.InputSchema))
		}
	}
	_, with := sendFilesRPC(t, enabled, "tools/call", `{"name":"plain","arguments":{}}`, false)
	_, without := sendFilesRPC(t, disabled, "tools/call", `{"name":"plain","arguments":{}}`, false)
	require.Contains(t, without, `"text":"plain"`)
	require.JSONEq(t, with, without)
}

func TestExportInlineFilesRejectsBeforeHandlerHTTP(t *testing.T) {
	marker := "DO-NOT-REPORT-FILE-CONTENT"
	tests := []struct {
		name  string
		items []any
	}{
		{"duplicate ID", []any{testFile("same", "abc"), testFile("same", "def")}},
		{"empty ID", []any{testFile("", "abc")}},
		{"long ID", []any{testFile(strings.Repeat("x", 129), "")}},
		{"wrong MIME type field", []any{alterFile("mimeType", false)}},
		{"wrong name field", []any{alterFile("name", 1)}},
		{"invalid base64", []any{alterFile("data", "!abc")}},
		{"noncanonical base64", []any{alterFile("data", "AB==")}},
		{"base64 newline", []any{alterFile("data", "YQ==\n")}},
		{"mismatched size", []any{alterFile("size", 2)}},
		{"fractional size", []any{alterFile("size", 1.5)}},
		{"negative size", []any{alterFile("size", -1)}},
		{"unbounded exponent", []any{alterFile("size", json.Number("1e-999999999"))}},
		{"invalid digest", []any{alterFile("digest", map[string]any{"algorithm": "sha-256", "value": marker})}},
		{"missing digest", []any{map[string]any{"id": "a", "mimeType": "text/plain", "size": 0}}},
		{"null data", []any{alterFile("data", nil)}},
		{
			"folded data in empty file",
			[]any{
				map[string]any{
					"id":       "a",
					"mimeType": "text/plain",
					"size":     0,
					"Data":     "YWJj",
					"digest":   testFile("a", "")["digest"],
				},
			},
		},
		{
			"folded data following canonical data",
			[]any{
				map[string]any{
					"id":       "a",
					"mimeType": "text/plain",
					"size":     0,
					"DATA":     "YWJj",
					"data":     "",
					"digest":   testFile("a", "")["digest"],
				},
			},
		},
		{
			"folded digest member",
			[]any{
				alterFile(
					"digest",
					map[string]any{
						"algorithm": "sha-256",
						"value":     testFile("a", "a")["digest"].(map[string]any)["value"],
						"Value":     "fake",
					},
				),
			},
		},
		{
			"missing data",
			[]any{
				map[string]any{"id": "a", "mimeType": "text/plain", "size": 1, "digest": testFile("a", "a")["digest"]},
			},
		},
		{"per file limit plus one", []any{testFile("a", "12345")}},
		{"total limit plus one", []any{testFile("a", "1234"), testFile("b", "123")}},
		{"understated size", []any{alterFile("data", base64.StdEncoding.EncodeToString([]byte(marker)))}},
	}
	var calls atomic.Int32
	host := newFilesTestHost(t, 6, 1024, &calls, filesTestAuthority{})
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			params := filesTestParams(t, tc.items...)
			// Act.
			status, body := sendFilesRPC(t, host, "tools/call", params, false)
			// Assert.
			require.Equal(t, http.StatusOK, status, body)
			require.Contains(t, body, `"isError":true`)
			require.Contains(t, body, invalidInlineFilesMessage)
			require.NotContains(t, body, marker)
			require.NotContains(t, body, base64.StdEncoding.EncodeToString([]byte(marker)))
			require.Zero(t, calls.Load())
		})
	}
}

func TestExportInlineFilesLimitsAndAuthorityHTTP(t *testing.T) {
	// Arrange: two valid files total exactly the call budget and one hits the per-file budget.
	params := filesTestParams(t, testFile("one", "1234"), "none", testFile("two", "56"))
	var calls atomic.Int32
	allowed := newFilesTestHost(t, 6, 1024, &calls, filesTestAuthority{})
	// Act and assert: exact decoded limits accept once.
	status, body := sendFilesRPC(t, allowed, "tools/call", params, false)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "one:text/plain:31323334;two:text/plain:3536;")
	require.EqualValues(t, 1, calls.Load())

	calls.Store(0)
	// Arrange separate transport and authority failures using the same file inputs.
	tests := []struct {
		name      string
		limit     int64
		authority filesTestAuthority
		expected  string
	}{
		{"body", 64, filesTestAuthority{}, "body"},
		{
			"authorization",
			1024,
			filesTestAuthority{resolve: func(context.Context, sdk.Request) (toolsy.CallContext, error) {
				return toolsy.CallContext{}, errors.New("missing identity")
			}},
			"export authority",
		},
		{"hidden scope tool", 1024, filesTestAuthority{}, "unknown tool"},
		{"policy", 1024, filesTestAuthority{deny: true}, "export execution"},
		{"approval", 1024, filesTestAuthority{approval: true}, "approval-needed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.authority.annotations = map[string]map[string]any{
				"inspect": {"readOnlyHint": true, "idempotentHint": true},
			}
			host := newFilesTestHost(t, 6, tc.limit, &calls, tc.authority)
			request := params
			if tc.name == "hidden scope tool" {
				request = strings.Replace(params, `"name":"inspect"`, `"name":"hidden"`, 1)
			}
			// Act and assert: the transport/scope/policy can stop a valid request.
			status, body := sendFilesRPC(t, host, "tools/call", request, false)
			if tc.name == "body" {
				require.NotEqual(t, http.StatusOK, status, body)
			}
			require.Contains(t, body, tc.expected)
			require.NotContains(t, body, "MTIzNA==")
			require.Zero(t, calls.Load())
		})
	}
}

func testFile(id, data string) map[string]any {
	hash := sha256.Sum256([]byte(data))
	return map[string]any{
		"id": id, "mimeType": "text/plain", "size": len(data),
		"data":   base64.StdEncoding.EncodeToString([]byte(data)),
		"digest": map[string]any{"algorithm": "sha-256", "value": base64.RawURLEncoding.EncodeToString(hash[:])},
	}
}

func alterFile(key string, value any) map[string]any {
	file := testFile("a", "a")
	file[key] = value
	return file
}

func filesTestParams(t *testing.T, items ...any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"name": "inspect", "arguments": map[string]any{"label": "input", "items": items},
	})
	require.NoError(t, err)
	return string(raw)
}

func TestExportInlineFilesAnyOfHTTP(t *testing.T) {
	// Arrange: two anyOf schemas mark the same object. Both bounds apply, but
	// the object and ID count exactly once. The limit leaves no spare bytes.
	var calls atomic.Int32
	host := newFilesTestHost(t, 2, 1024, &calls, filesTestAuthority{})
	request := func(id, size, data string) string {
		return fmt.Sprintf(
			`{"name":"inspect","arguments":{"label":"input","items":[],"extra":{"id":%q,"size":%s,"mimeType":"text/plain","data":%q}}}`,
			id,
			size,
			data,
		)
	}

	// Act and assert: a valid inline object may omit its optional digest.
	status, body := sendFilesRPC(t, host, "tools/call", request("a", "2.0", "YWI="), false)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "a:text/plain:6162;")
	require.EqualValues(t, 1, calls.Load())

	// Act and assert: the tighter annotation remains effective when both branches match.
	host = newFilesTestHost(t, 6, 1024, &calls, filesTestAuthority{})
	status, body = sendFilesRPC(t, host, "tools/call", request("b", "3", "YWJj"), false)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"isError":true`)
	require.EqualValues(t, 1, calls.Load())
}

func TestExportInlineFilesFiltersListByCapabilityHTTP(t *testing.T) {
	// Arrange: pagination with the file tool on the first page.
	var calls atomic.Int32
	host := newFilesTestHost(
		t,
		6,
		1024,
		&calls,
		filesTestAuthority{
			pageSize:    1,
			annotations: map[string]map[string]any{"inspect": {"readOnlyHint": true}, "plain": {"readOnlyHint": false}},
		},
	)

	// Act: the same first page is requested by clients with and without Files.
	status, announced := sendFilesRPC(t, host, "tools/list", `{}`, true)
	require.Equal(t, http.StatusOK, status, announced)
	status, absent := sendFilesRPC(t, host, "tools/list", `{}`, false)
	require.Equal(t, http.StatusOK, status, absent)

	// Assert: the unannounced page is filtered without losing its cursor.
	require.Contains(t, announced, `"name":"inspect"`)
	require.Contains(t, announced, `"annotations":{"readOnlyHint":true}`)
	require.JSONEq(t, "[]", catalogTools(t, absent))
	var envelope struct {
		Result sdk.ListToolsResult `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(absent), &envelope))
	require.Empty(t, envelope.Result.Tools)
	require.NotEmpty(t, envelope.Result.NextCursor)
	require.Zero(t, envelope.Result.TTLMs)
	status, plain := sendFilesRPC(
		t,
		host,
		"tools/list",
		fmt.Sprintf(`{"cursor":%q}`, envelope.Result.NextCursor),
		false,
	)
	require.Equal(t, http.StatusOK, status, plain)
	require.Contains(t, plain, `"name":"plain"`)
	require.Contains(t, plain, `"annotations":{"readOnlyHint":false}`)
}

func TestExportInlineFilesPreservesSchemaAndChecksLocalRefHTTP(t *testing.T) {
	// Arrange: a local pointer reached through array items and oneOf. The
	// application explicitly forbids unevaluated properties, including name.
	file := InlineFileInputSchema()
	props := file["properties"].(map[string]any)
	props["name"] = false
	file["unevaluatedProperties"] = false
	schema := map[string]any{
		"type": "object", "required": []string{"label", "items"}, "x-shared": file,
		"properties": map[string]any{
			"label": map[string]any{"type": "string"},
			"items": map[string]any{"type": "array", "items": map[string]any{"oneOf": []any{
				map[string]any{"$ref": "#/x-shared"},
				map[string]any{"type": "object", "required": []string{"text"}},
			}}},
		},
	}
	raw, err := json.Marshal(schema)
	require.NoError(t, err)
	var calls atomic.Int32
	host := newFilesTestHost(t, 6, 1024, &calls, filesTestAuthority{schema: raw})

	// Act and assert: wire and core use the same schema, including the
	// oneOf split between the file shape and the ordinary object branch.
	status, body := sendFilesRPC(t, host, "tools/list", `{}`, true)
	require.Equal(t, http.StatusOK, status, body)
	var envelope struct {
		Result sdk.ListToolsResult `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &envelope))
	require.Len(t, envelope.Result.Tools, 2)
	listed, err := json.Marshal(envelope.Result.Tools[0].InputSchema)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(listed))
	normal := map[string]any{"text": "ordinary"}
	status, body = sendFilesRPC(t, host, "tools/call", filesTestParams(t, normal), false)
	require.Equal(t, http.StatusOK, status, body)
	require.NotContains(t, body, `"isError":true`)
	require.EqualValues(t, 1, calls.Load())

	fileInput := testFile("a", "x")
	status, body = sendFilesRPC(t, host, "tools/call", filesTestParams(t, fileInput), false)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, "a:text/plain:78;")
	require.EqualValues(t, 2, calls.Load())

	// The ref participates in wire validation and never broadens the app's schema.
	for _, invalid := range []map[string]any{
		{"id": "a", "size": 0, "data": nil},
		alterFile("name", "denied by unevaluatedProperties"),
		alterFile("Data", "YXNk"),
		alterFile("size", 0),
	} {
		status, body = sendFilesRPC(t, host, "tools/call", filesTestParams(t, invalid), false)
		require.Equal(t, http.StatusOK, status, body)
		require.Contains(t, body, `"isError":true`)
		require.EqualValues(t, 2, calls.Load())
	}
}

func TestExportInlineFilesRejectsFoldedArgumentHTTP(t *testing.T) {
	// Arrange: Extra would decode into the optional extra field in the BYOT type.
	var calls atomic.Int32
	host := newFilesTestHost(t, 6, 1024, &calls, filesTestAuthority{})
	params := `{"name":"inspect","arguments":{"label":"input","items":[],
		"Extra":{"id":"a","mimeType":"text/plain","size":0,"data":"YWJj"}}}`

	// Act and assert: an alias cannot bypass the schema's file path.
	status, body := sendFilesRPC(t, host, "tools/call", params, false)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"isError":true`)
	require.Zero(t, calls.Load())
}

func TestExportInlineFilesKeepsCaseSensitiveBranchesHTTP(t *testing.T) {
	// Arrange: distinct exact spellings selected by the JSON Schema branch.
	file := InlineFileInputSchema()
	raw, err := json.Marshal(map[string]any{
		"type": "object", "required": []string{"label", "items"},
		"properties": map[string]any{
			"label": map[string]any{"type": "string"},
			"items": map[string]any{"type": "array"},
		},
		"oneOf": []any{
			map[string]any{"required": []string{"extra"}, "properties": map[string]any{"extra": file}},
			map[string]any{
				"required":   []string{"Extra"},
				"properties": map[string]any{"Extra": map[string]any{"type": "string"}},
			},
		},
	})
	require.NoError(t, err)
	var calls atomic.Int32
	host := newFilesTestHost(t, 6, 1024, &calls, filesTestAuthority{schema: raw})
	// Act.
	status, body := sendFilesRPC(t, host, "tools/call",
		`{"name":"inspect","arguments":{"label":"input","items":[],"Extra":"ordinary"}}`, false)
	// Assert: the ordinary exact property is preserved even on a file tool.
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, `"text":"input:"`)
	require.EqualValues(t, 1, calls.Load())
}

func TestExportInlineFilesRequiresTypedOptionalWireMembers(t *testing.T) {
	// Arrange: the pattern makes data legal despite additionalProperties.
	file := InlineFileInputSchema()
	props := file["properties"].(map[string]any)
	delete(props, fileFieldData)
	file["additionalProperties"] = false
	file["patternProperties"] = map[string]any{"^data$": true}
	schema, err := json.Marshal(map[string]any{"type": "object", "properties": map[string]any{"file": file}})
	require.NoError(t, err)
	local, err := toolsy.NewProxyTool("inspect", "Inspect", schema, func(
		_ context.Context, _ *toolsy.RunEnv, _ []byte, _ func(toolsy.Chunk) error,
	) error {
		t.Fatal("handler called during registration")
		return nil
	})
	require.NoError(t, err)
	registry, err := toolsy.NewRegistry(local)
	require.NoError(t, err)
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: []string{"inspect"}})
	require.NoError(t, err)

	// Act.
	server, err := Export(view, ExportConfig{
		Names: []string{"inspect"}, Implementation: &sdk.Implementation{Name: "export", Version: "1"},
		MaxInlineFileBytes: 6,
		Resolve: func(context.Context, sdk.Request) (toolsy.CallContext, error) {
			return toolsy.NewCallContext("user", "tenant"), nil
		},
	})

	// Assert: the adapter cannot advertise a FileInput schema allowing null data.
	require.ErrorAs(t, err, new(*BridgeError))
	require.Nil(t, server)
}

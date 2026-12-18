package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
)

const auditTask = `{"resultType":"task","taskId":"work_42","status":"working","createdAt":"2026-12-18T00:00:00Z","lastUpdatedAt":"2026-12-18T00:00:00Z","ttlMs":60000,"pollIntervalMs":1000}`
const fakeValue = `"structuredContent":{"n":1}`
const auditResource = "resource://report"
const legacyRevision = "2025-11-25"

type replyPeer struct {
	calls     atomic.Int32
	lists     atomic.Int32
	observed  chan sdk.Result
	responses []string
	params    chan json.RawMessage
}

func (p *replyPeer) handler(fallback http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			fallback.ServeHTTP(w, r)
			return
		}
		body, e := io.ReadAll(r.Body)
		if e != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(body, &request) == nil && request.Method == "tools/list" {
			p.lists.Add(1)
		}
		if request.Method == "" ||
			request.Method != toolCallMethod && request.Method != resourceReadMethod {
			fallback.ServeHTTP(w, r)
			return
		}
		index := int(p.calls.Add(1)) - 1
		if index >= len(p.responses) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		p.params <- request.Params
		field := `"result":` + p.responses[index]
		if p.responses[index] == "fault" {
			field = `"error":{"code":-32602,"message":"private-failure"}`
		}
		if p.responses[index] == "mismatch" {
			field = `"error":{"code":-32020,"message":"private-failure"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,%s}`, request.ID, field)
	})
}

// Keep negotiation and discovery on the SDK. Substitute only the peer's
// tools/call or resources/read response, including malformed variants.
func auditPeer(t *testing.T, schema bool, version string, replies ...string) (*Importer, *replyPeer) {
	t.Helper()
	server := sdk.NewServer(&sdk.Implementation{Name: "tasks", Version: "1"}, nil)
	descriptor := &sdk.Tool{Name: "report", InputSchema: json.RawMessage(`{"type":"object"}`)}
	if schema {
		descriptor.OutputSchema = json.RawMessage(objectSchema)
	}
	server.AddTool(descriptor, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{}, nil
	})
	server.AddResource(
		&sdk.Resource{Name: "report", URI: auditResource},
		func(context.Context, *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			return &sdk.ReadResourceResult{}, nil
		},
	)
	handler := sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return server },
		&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
	peer := &replyPeer{
		observed:  make(chan sdk.Result, len(replies)),
		responses: replies,
		params:    make(chan json.RawMessage, len(replies)),
	}
	host := httptest.NewServer(peer.handler(handler))
	t.Cleanup(host.Close)
	hooks, opts, err := ComposeClient(nil, importConfig())
	require.NoError(t, err)
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, opts)
	client.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			r, e := next(ctx, method, req)
			if e == nil && (method == toolCallMethod || method == resourceReadMethod) {
				peer.observed <- r
			}
			return r, e
		}
	})
	require.NoError(t, hooks.Install(client))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	session, err := client.Connect(
		ctx,
		&sdk.StreamableClientTransport{Endpoint: host.URL, HTTPClient: host.Client()},
		&sdk.ClientSessionOptions{ProtocolVersion: version},
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	require.Equal(t, version, session.InitializeResult().ProtocolVersion)
	importer, err := hooks.Bind(session, "owner")
	require.NoError(t, err)
	t.Cleanup(func() { _ = importer.Close() })
	return importer, peer
}

type auditCache struct {
	gets, puts int
}

func (c *auditCache) Get(context.Context, string) ([]byte, bool, error) {
	c.gets++
	return nil, false, nil
}
func (c *auditCache) Put(context.Context, string, []byte) error { c.puts++; return nil }

func auditProfile(
	t *testing.T,
	path string,
	cache *auditCache,
	journal *toolsy.MemoryOperationStore,
) []toolsy.RegistryOption {
	t.Helper()
	codec := toolsy.JSONResultCodec[*sdk.CallToolResult, string]{}
	var profile toolsy.ExecutionProfile
	var err error
	switch path {
	case "cache":
		profile, err = toolsy.NewResultCache(
			cache,
			func(context.Context, toolsy.PreparedCall) (bool, error) { return true, nil },
			func(context.Context, toolsy.PreparedCall) (string, error) { return "owner", nil },
			codec,
			0,
		)
	case "operation":
		profile, err = toolsy.NewOperationProfile(
			toolsy.OperationProfileConfig{
				Store:  journal,
				Issuer: "host",
				Clock:  time.Now,
				Lease:  time.Minute,
				Codec:  codec,
				Prepare: func(_ context.Context, c toolsy.PreparedCall) (toolsy.OperationIntent, error) {
					return toolsy.OperationIntent{
						Namespace:         "remote",
						Scope:             "tenant",
						Subject:           "host",
						OperationID:       "effect",
						AttemptID:         c.Input.CallID,
						PolicyFingerprint: "current",
						CanonicalDigest:   "fixed",
						CanonicalRules:    "json",
						DisplayJSON:       []byte("{}"),
					}, nil
				},
			},
		)
	default:
		return nil
	}
	require.NoError(t, err)
	return []toolsy.RegistryOption{toolsy.WithExecutionProfile(profile)}
}

func auditCall() toolsy.ToolCall {
	return toolsy.ToolCall{ToolName: "report", Input: toolsy.ToolInput{ArgsJSON: []byte("{}"), CallID: "first"}}
}

func TestAuditTaskResult(t *testing.T) {
	cases := map[string]string{
		"task":           auditTask,
		"task_fake":      `{"resultType":"task","taskId":"work_42",` + fakeValue + `}`,
		"future":         `{"resultType":"private-failure"}`,
		"future_fake":    `{"resultType":"private-failure",` + fakeValue + `}`,
		"complete_state": `{"resultType":"complete","requestState":"private-failure",` + fakeValue + `}`,
		"complete_map":   `{"resultType":"complete","inputRequests":{}}`,
		"input_error":    `{"resultType":"input_required","requestState":"state","isError":true}`,
		"input_value":    `{"resultType":"input_required","inputRequests":{},` + fakeValue + `}`,
		"input_content":  `{"resultType":"input_required","requestState":"s","content":[{"type":"text","text":"private-failure"}]}`,
		"input_missing":  `{"resultType":"input_required"}`,
		"unknown_error":  `{"resultType":"task","isError":true}`,
		"missing_type":   `{` + fakeValue + `}`,
		"null_type":      `{"resultType":null,` + fakeValue + `}`,
		"empty_type":     `{"resultType":"",` + fakeValue + `}`,
	}
	for name, raw := range cases {
		for _, schema := range []bool{false, true} {
			for _, path := range []string{"direct", "cache", "operation"} {
				t.Run(fmt.Sprintf("%s/schema=%t/%s", name, schema, path), func(t *testing.T) {
					rejectReply(t, path, schema, raw)
				})
			}
		}
	}
}

func rejectReply(t *testing.T, path string, schema bool, raw string) {
	t.Helper()
	importer, peer := auditPeer(t, schema, resultRevision, raw)
	snapshot, err := importer.Discover(t.Context())
	require.NoError(t, err)
	journal := toolsy.NewMemoryOperationStore()
	cache := new(auditCache)
	reg, err := toolsy.NewRegistryBuilder(auditProfile(t, path, cache, journal)...).Add(snapshot.Tools...).Build()
	require.NoError(t, err)
	call := auditCall()
	var chunks []toolsy.Chunk
	yield := func(c toolsy.Chunk) error { chunks = append(chunks, c); return nil }

	err = reg.Execute(t.Context(), call, yield)

	var bridge *BridgeError
	require.ErrorAs(t, err, &bridge)
	require.ErrorIs(t, err, ErrUnsupported)
	require.NotContains(t, fmt.Sprintf("%+v", err), "private-failure")
	require.NotContains(t, fmt.Sprintf("%+v", err), "work_42")
	require.Zero(t, cache.puts)
	if path == "cache" {
		require.Equal(t, 1, cache.gets)
	} else {
		require.Zero(t, cache.gets)
	}
	if path == "operation" {
		var uncertain *toolsy.OperationOutcomeError
		require.ErrorAs(t, err, &uncertain)
		records := journal.Snapshot().Records
		require.Len(t, records, 1)
		for _, r := range records {
			require.Equal(t, toolsy.OperationUnknown, r.State)
			require.Empty(t, r.Result)
		}
		call.Input.CallID = "second"
		retry := reg.Execute(t.Context(), call, yield)
		var state *toolsy.OperationStateError
		require.ErrorAs(t, retry, &state)
		require.Equal(t, toolsy.OperationUnknown, state.Record.State)
	} else {
		require.Empty(t, journal.Snapshot().Records)
	}
	require.Empty(t, chunks)
	require.EqualValues(t, 1, peer.calls.Load())
}

func TestAuditTerminals(t *testing.T) {
	for _, revision := range []string{resultRevision, legacyRevision} {
		prefix := ""
		if revision == resultRevision {
			prefix = `"resultType":"complete",`
		}
		for name, response := range map[string]string{
			"valid":    "{" + prefix + fakeValue + "}",
			"wrong":    "{" + prefix + `"structuredContent":{"n":"bad"}}`,
			"missing":  "{" + prefix + `"content":[]}`,
			"error":    "{" + prefix + `"isError":true,"content":[{"type":"text","text":"private-failure"}]}`,
			"protocol": "fault",
		} {
			t.Run(revision+"/"+name, func(t *testing.T) {
				importer, peer := auditPeer(t, true, revision, response)
				snapshot, err := importer.Discover(t.Context())
				require.NoError(t, err)
				chunks, err := execute(t, snapshot.Tools[0], "{}")
				require.EqualValues(t, 1, peer.calls.Load())
				switch name {
				case "valid":
					require.NoError(t, err)
					require.Len(t, chunks, 1)
					require.False(t, chunks[0].IsError)
					require.JSONEq(t, `{"n":1}`, string(chunks[0].Data))
				case "error":
					require.NoError(t, err)
					require.Len(t, chunks, 1)
					require.True(t, chunks[0].IsError)
					require.Equal(t, toolsy.CodeRemoteExecution, chunks[0].ToolEnvelope().Error.Code)
					require.NotContains(t, string(chunks[0].Data), "private-failure")
				case "protocol":
					var bridge *BridgeError
					var wire *jsonrpc.Error
					require.ErrorAs(t, err, &bridge)
					require.ErrorAs(t, err, &wire)
					require.EqualValues(t, jsonrpc.CodeInvalidParams, wire.Code)
					require.NotContains(t, err.Error(), "private-failure")
					require.Empty(t, chunks)
				default:
					require.Error(t, err)
					require.Empty(t, chunks)
				}
			})
		}
	}
}

const resourceArgs = `{"uri":"resource://report"}`
const resourceComplete = `{"resultType":"complete","contents":[{"uri":"resource://report","text":"ok"}]}`

func TestAuditResourceCacheRejectsUnsupported(t *testing.T) {
	for _, bad := range []string{auditTask, `{"resultType":"other","ttlMs":60000,"contents":[]}`, `{"resultType":"complete","requestState":"x","ttlMs":60000}`, `{"resultType":"input_required","inputRequests":{},"contents":[{"uri":"resource://report","text":"private-failure"}]}`} {
		importer, peer := auditPeer(t, false, resultRevision, bad, resourceComplete)
		tool, err := importer.ResourceTool()
		require.NoError(t, err)

		first, err := execute(t, tool, resourceArgs)

		require.ErrorAs(t, err, new(*BridgeError))
		require.ErrorIs(t, err, ErrUnsupported)
		require.Empty(t, first)
		require.EqualValues(t, 1, peer.calls.Load())
		// A separate authorized read must reach the peer despite the invalid TTL hint.
		second, err := execute(t, tool, resourceArgs)
		require.NoError(t, err)
		require.Len(t, second, 1)
		require.EqualValues(t, 2, peer.calls.Load())
	}
}

func TestAuditSDKDiscriminator(t *testing.T) {
	for _, raw := range []string{auditTask, `{"resultType":"other"}`, `{"resultType":"input_required","inputRequests":{}}`, `{"resultType":"complete"}`, `{}`, `{"resultType":null}`, `{"resultType":""}`} {
		var input struct {
			Type string `json:"resultType"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &input))
		for _, dto := range []interface{ NeedsInput() bool }{new(sdk.CallToolResult), new(sdk.ReadResourceResult)} {
			require.NoError(t, json.Unmarshal([]byte(raw), dto))
			data, err := json.Marshal(dto)
			require.NoError(t, err)
			var seen map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(data, &seen))
			require.NotContains(t, seen, "taskId")
			require.Equal(t, input.Type == "input_required", dto.NeedsInput())
			if input.Type == "" {
				require.NotContains(t, seen, "resultType")
			} else {
				require.Equal(t, fmt.Sprintf("%q", input.Type), string(seen["resultType"]))
			}
			t.Logf("%T type=%q needsInput=%t", dto, input.Type, dto.NeedsInput())
		}
	}
}

func TestAuditHostRound(t *testing.T) {
	_, _, err := ComposeClient(&sdk.ClientOptions{MultiRoundTrip: &sdk.MultiRoundTripOptions{}}, importConfig())
	require.Error(t, err)
	for _, method := range []string{toolCallMethod, resourceReadMethod} {
		t.Run(method, func(t *testing.T) { manualRound(t, method) })
	}
}

func manualRound(t *testing.T, method string) {
	t.Helper()
	state := "opaque-✓"
	raw := `{"resultType":"input_required","requestState":"opaque-✓","inputRequests":{"question":{"method":"elicitation/create","params":{"message":"confirm","requestedSchema":{"type":"object"}}}}}`
	finish := `{"resultType":"complete","structuredContent":{"resultType":"task","taskId":"business"}}`
	if method == resourceReadMethod {
		finish = resourceComplete
	}
	importer, peer := auditPeer(t, false, resultRevision, raw, finish)
	snapshot, err := importer.Discover(t.Context())
	require.NoError(t, err)
	tool := snapshot.Tools[0]
	call := auditCall()
	if method == resourceReadMethod {
		tool, err = importer.ResourceTool()
		require.NoError(t, err)
		call.ToolName = tool.Manifest().Name
		call.Input.ArgsJSON = []byte(resourceArgs)
	}
	checks := 0
	denied := false
	registry, err := toolsy.NewRegistryBuilder(toolsy.WithPolicy("host", toolsy.PolicyFunc(func(context.Context, toolsy.PolicyRequest) toolsy.Decision {
		checks++
		if denied {
			return toolsy.DenyDecision("revoked")
		}
		return toolsy.AllowDecision()
	}))).
		Add(tool).
		Build()
	require.NoError(t, err)
	var got []toolsy.Chunk
	yield := func(c toolsy.Chunk) error { got = append(got, c); return nil }

	err = registry.Execute(t.Context(), call, yield)

	var needs *NeedsInputError
	require.ErrorAs(t, err, &needs)
	require.Equal(t, method, needs.Method)
	require.Empty(t, got)
	require.EqualValues(t, 1, peer.calls.Load())
	<-peer.params
	switch original := (<-peer.observed).(type) {
	case *sdk.CallToolResult:
		original.RequestState = "mutated"
		delete(original.InputRequests, "question")
	case *sdk.ReadResourceResult:
		original.RequestState = "mutated"
		delete(original.InputRequests, "question")
	default:
		t.Fatal("unexpected SDK result")
	}
	data, err := json.Marshal(needs.Result)
	require.NoError(t, err)
	require.Contains(t, string(data), state)
	require.Contains(t, string(data), "confirm")
	answer := &sdk.ElicitResult{Action: "accept", Content: map[string]any{"value": int64(7)}}
	round := Round{RequestState: state, InputResponses: sdk.InputResponseMap{"question": answer}}
	ctx, err := WithRound(t.Context(), round)
	require.NoError(t, err)
	answer.Content["value"] = int64(99)
	round.RequestState = "mutated"
	denied = true
	require.ErrorIs(t, registry.Execute(ctx, call, yield), toolsy.ErrPolicyDenied)
	require.EqualValues(t, 1, peer.calls.Load())
	require.Empty(t, got)

	denied = false
	call.Input.CallID = "continue"
	require.NoError(t, registry.Execute(ctx, call, yield))

	require.EqualValues(t, 2, peer.calls.Load())
	require.Equal(t, 3, checks)
	require.Len(t, got, 1)
	if method == toolCallMethod {
		require.JSONEq(t, `{"resultType":"task","taskId":"business"}`, string(got[0].Data))
	}
	var params struct {
		RequestState   string          `json:"requestState"`
		InputResponses json.RawMessage `json:"inputResponses"`
	}
	require.NoError(t, json.Unmarshal(<-peer.params, &params))
	require.Equal(t, state, params.RequestState)
	// Compare the wire token before an SDK decode can collapse 7.0 to 7.
	expected := json.RawMessage(`{"question":{"action":"accept","content":{"value":7}}}`)
	require.Equal(t, expected, params.InputResponses)
}

func TestAuditVersionMismatch(t *testing.T) {
	for _, reply := range []string{`{"resultType":"complete"}`, `{"resultType":"input_required","inputRequests":{}}`, `{"requestState":"x"}`, auditTask} {
		importer, peer := auditPeer(t, false, legacyRevision, reply)
		snapshot, err := importer.Discover(t.Context())
		require.NoError(t, err)
		chunks, err := execute(t, snapshot.Tools[0], "{}")
		require.ErrorIs(t, err, ErrUnsupported)
		require.Empty(t, chunks)
		require.EqualValues(t, 1, peer.calls.Load())
	}
}

func TestAuditProgressBeforeRejection(t *testing.T) {
	// The SDK peer acknowledges progress, then a middleware supplies the invalid DTO.
	ack := make(chan struct{})
	server := sdk.NewServer(&sdk.Implementation{Name: "progress", Version: "1"}, nil)
	var calls atomic.Int32
	server.AddTool(
		&sdk.Tool{Name: "report", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			calls.Add(1)
			if err := req.Session.NotifyProgress(
				ctx,
				&sdk.ProgressNotificationParams{ProgressToken: req.Params.GetProgressToken(), Progress: 1},
			); err != nil {
				return nil, err
			}
			select {
			case <-ack:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &sdk.CallToolResult{}, nil
		},
	)
	hooks, opts, err := ComposeClient(
		&sdk.ClientOptions{
			ProgressNotificationHandler: func(context.Context, *sdk.ProgressNotificationClientRequest) { close(ack) },
		},
		importConfig(),
	)
	require.NoError(t, err)
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, opts)
	var held sdk.CallToolResult
	require.NoError(t, json.Unmarshal([]byte(auditTask), &held))
	client.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			r, e := next(ctx, method, req)
			if method == toolCallMethod && e == nil {
				return &held, nil
			}
			return r, e
		}
	})
	require.NoError(t, hooks.Install(client))
	a, b := sdk.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	remote, err := server.Connect(ctx, b, nil)
	require.NoError(t, err)
	defer remote.Close()
	session, err := client.Connect(ctx, a, nil)
	require.NoError(t, err)
	defer session.Close()
	importer, err := hooks.Bind(session, "owner")
	require.NoError(t, err)
	defer importer.Close()
	snapshot, err := importer.Discover(ctx)
	require.NoError(t, err)
	var got []toolsy.Chunk

	err = snapshot.Tools[0].Execute(
		ctx,
		nil,
		auditCall().Input,
		func(c toolsy.Chunk) error { got = append(got, c); return nil },
	)

	require.ErrorIs(t, err, ErrUnsupported)
	require.Len(t, got, 1)
	require.Equal(t, toolsy.EventProgress, got[0].Event)
	require.EqualValues(t, 1, calls.Load())
}

func TestAuditHeaderMismatch(t *testing.T) {
	importer, peer := auditPeer(t, false, resultRevision, "mismatch")
	snapshot, err := importer.Discover(t.Context())
	require.NoError(t, err)
	before := peer.lists.Load()

	chunks, err := execute(t, snapshot.Tools[0], "{}")

	var wire *jsonrpc.Error
	require.ErrorAs(t, err, &wire)
	require.EqualValues(t, sdk.CodeHeaderMismatch, wire.Code)
	require.EqualValues(t, 1, peer.calls.Load())
	require.Equal(t, before, peer.lists.Load())
	require.Empty(t, chunks)
}

func TestAuditEmptyRoundResourceTTL(t *testing.T) {
	for _, order := range []string{"before", "after"} {
		for _, empty := range []sdk.InputResponseMap{nil, {}} {
			t.Run(fmt.Sprintf("%s/nil=%t", order, empty == nil), func(t *testing.T) {
				// Arrange: ordinary reads and explicit load-shedding retries share the URI.
				pending := `{"resultType":"input_required","inputRequests":{}}`
				cached := `{"resultType":"complete","ttlMs":60000,"contents":[{"uri":"resource://report","text":"cached"}]}`
				importer, peer := auditPeer(t, false, resultRevision, pending, cached, resourceComplete)
				tool, err := importer.ResourceTool()
				require.NoError(t, err)
				reg, err := toolsy.NewRegistry(tool)
				require.NoError(t, err)
				call := toolsy.ToolCall{
					ToolName: tool.Manifest().Name,
					Input:    toolsy.ToolInput{ArgsJSON: []byte(resourceArgs)},
				}
				var results []string
				yield := func(c toolsy.Chunk) error {
					results = append(results, c.TypedResult.(*sdk.ReadResourceResult).Contents[0].Text)
					return nil
				}
				require.ErrorAs(t, reg.Execute(t.Context(), call, yield), new(*NeedsInputError))
				require.EqualValues(t, 1, peer.calls.Load())
				ctx, err := WithRound(t.Context(), Round{InputResponses: empty})
				require.NoError(t, err)
				first, second := ctx, t.Context()
				if order == "before" {
					first, second = second, first
				}

				// Act.
				require.NoError(t, reg.Execute(first, call, yield))
				require.NoError(t, reg.Execute(second, call, yield))

				// Assert: neither the ordinary read nor the round can supply the other.
				require.EqualValues(t, 3, peer.calls.Load())
				require.Equal(t, []string{"cached", "ok"}, results)
			})
		}
	}
}

func TestAuditConcurrentCatalogRetry(t *testing.T) {
	// A concurrent list may have filled the SDK TTL cache after invalidation.
	// In that case the SDK can request another send without any tools/list
	// through the middleware. Model exactly those two entries.
	ctx := new(Importer).singleAttempt(t.Context(), toolCallMethod, 0)
	wire := &jsonrpc.Error{
		Code:    sdk.CodeHeaderMismatch,
		Message: "private-failure",
		Data:    json.RawMessage(`{"reason":"mismatch"}`),
	}
	original := fmt.Errorf("host: %w", wire)
	calls := 0
	next := func(context.Context, string, sdk.Request) (sdk.Result, error) {
		calls++
		return nil, original
	}

	_, first := sendOnce(ctx, toolCallMethod, nil, next)
	_, retry := sendOnce(ctx, toolCallMethod, nil, next)

	require.ErrorIs(t, first, original)
	require.Equal(t, 1, calls)
	require.ErrorIs(t, retry, original)
	var cause *jsonrpc.Error
	require.ErrorAs(t, retry, &cause)
	require.Same(t, wire, cause)
	require.NotContains(t, retry.Error(), "private-failure")
}

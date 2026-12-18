package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
)

func TestRouteRebind(t *testing.T) {
	var calls atomic.Int32
	a, _ := adapterPair(t, echoServer(&calls, ""), false, importConfig(), nil)
	b, _ := adapterPair(t, echoServer(&calls, ""), false, importConfig(), nil)
	first, err := a.Discover(t.Context())
	require.NoError(t, err)
	left, err := toolsy.NewRegistry(first.Tools...)
	require.NoError(t, err)
	session, err := toolsy.NewSession(left)
	require.NoError(t, err)
	checkpoint, err := session.ExportCheckpoint()
	require.NoError(t, err)

	second, err := b.Discover(t.Context())
	require.NoError(t, err)
	right, err := toolsy.NewRegistry(second.Tools...)
	require.NoError(t, err)
	_, restoreErr := toolsy.NewSessionFromCheckpoint(right, checkpoint)

	require.Error(t, restoreErr)
	require.Equal(t, first.Generation, second.Generation)
	require.NotEqual(t, first.Digest, second.Digest)
	require.NotEqual(t, first.Tools[0].Manifest().Version, second.Tools[0].Manifest().Version)
	require.Zero(t, calls.Load())
}

func searchServer(label string, calls *atomic.Int32) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "catalog", Version: "1"}, nil)
	s.AddTool(
		&sdk.Tool{Name: "search", InputSchema: json.RawMessage(objectSchema)},
		func(_ context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			calls.Add(1)
			return &sdk.CallToolResult{
				StructuredContent: map[string]any{"server": label, "method": req.Params.Name},
			}, nil
		},
	)
	return s
}

const routeArgs = `{"n":1}`

func routedPair(
	t *testing.T,
	server *sdk.Server,
	identity string,
	config ImportConfig,
	middleware ...sdk.Middleware,
) *Importer {
	t.Helper()
	hooks, opts, err := ComposeClient(nil, config)
	require.NoError(t, err)
	client := sdk.NewClient(&sdk.Implementation{Name: "host", Version: "1"}, opts)
	require.NoError(t, hooks.Install(client))
	client.AddSendingMiddleware(middleware...)
	a, b := sdk.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), b, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })
	session, err := client.Connect(t.Context(), a, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	imp, err := hooks.Bind(session, identity)
	require.NoError(t, err)
	t.Cleanup(func() { _ = imp.Close() })
	return imp
}

func routeConfig(local string) ImportConfig {
	return ImportConfig{
		LocalNames: map[string]string{"search": local},
		Classify: func(context.Context, *sdk.Tool) ([]toolsy.ToolOption, error) {
			return []toolsy.ToolOption{toolsy.WithReadOnly(), toolsy.WithVersion("host")}, nil
		},
	}
}

func routeTool(t *testing.T, label, local string, calls *atomic.Int32) (*Importer, toolsy.Tool) {
	t.Helper()
	imp := routedPair(t, searchServer(label, calls), label, routeConfig(local))
	snapshot, err := imp.Discover(t.Context())
	require.NoError(t, err)
	return imp, snapshot.Tools[0]
}

func routeExecute(t *testing.T, reg *toolsy.Registry, local string) string {
	t.Helper()
	var result []byte
	err := reg.Execute(
		t.Context(),
		toolsy.ToolCall{ToolName: local, Input: toolsy.ToolInput{ArgsJSON: []byte(routeArgs)}},
		func(chunk toolsy.Chunk) error {
			require.Nil(t, result)
			result = chunk.Data
			return nil
		},
	)
	require.NoError(t, err)
	return string(result)
}

func TestRouteLocalNames(t *testing.T) {
	var eastCalls, westCalls atomic.Int32
	cfg := routeConfig("east_search")
	cfg.Classify = func(_ context.Context, tool *sdk.Tool) ([]toolsy.ToolOption, error) {
		require.Equal(t, "search", tool.Name)
		tool.Name = "changed"
		tool.InputSchema = nil
		return []toolsy.ToolOption{toolsy.WithVersion("host")}, nil
	}
	east := routedPair(t, searchServer("east", &eastCalls), "east", cfg)
	cfg.LocalNames["search"] = "changed"
	west, second := routeTool(t, "west", "west_search", &westCalls)
	first, err := east.Discover(t.Context())
	require.NoError(t, err)
	require.Equal(t, map[string]string{"east_search": "search"}, first.Routes)
	require.Equal(t, "search", first.Descriptors[0].Name)
	require.NotNil(t, first.Descriptors[0].InputSchema)
	require.Equal(t, "mcp/v2/"+first.Digest+"/east_search/host", first.Tools[0].Manifest().Version)
	first.Descriptors[0].Name = "forged"
	first.Routes["east_search"] = "forged"

	reg, err := toolsy.NewRegistry(first.Tools[0], second)
	require.NoError(t, err)
	require.Equal(t, []string{"east_search", "west_search"}, reg.ToolNames())
	require.JSONEq(t, `{"server":"east","method":"search"}`, routeExecute(t, reg, "east_search"))
	require.NoError(t, east.Close())
	require.JSONEq(t, `{"server":"west","method":"search"}`, routeExecute(t, reg, "west_search"))

	require.EqualValues(t, 1, eastCalls.Load())
	require.EqualValues(t, 1, westCalls.Load())
	require.NoError(t, west.Err())
}

func TestRouteRejectPartial(t *testing.T) {
	for name, mapping := range map[string]map[string]string{
		"unknown": {"missing": "valid"}, "empty": {"search": ""}, "bad": {"search": "bad name"}, "long": {"search": strings.Repeat("x", 129)}, "duplicate": {"search": "same", "lookup": "same"}, "collision": {"search": "lookup"},
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			server := searchServer("east", &calls)
			server.AddTool(
				&sdk.Tool{Name: "lookup", InputSchema: json.RawMessage(objectSchema)},
				func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
					calls.Add(1)
					return &sdk.CallToolResult{}, nil
				},
			)
			cfg := importConfig()
			cfg.LocalNames = mapping
			importer := routedPair(t, server, "east", cfg)

			snap, err := importer.Discover(t.Context())

			require.ErrorIs(t, err, ErrUnsupported)
			require.Equal(t, ToolSnapshot{}, snap)
			generation, err := importer.current()
			require.NoError(t, err)
			require.Zero(t, generation)
			require.Zero(t, calls.Load())
		})
	}
}

func TestRouteCacheAndAuthority(t *testing.T) {
	var eastCalls, westCalls atomic.Int32
	east, first := routeTool(t, "east", "find", &eastCalls)
	_, second := routeTool(t, "west", "find", &westCalls)
	// Deliberately collide the host partition to exercise the mandatory manifest binding.
	profile, err := toolsy.NewResultCache(
		toolsy.NewMemoryResultCacheStore(),
		func(context.Context, toolsy.PreparedCall) (bool, error) { return true, nil },
		func(context.Context, toolsy.PreparedCall) (string, error) { return "constant", nil },
		toolsy.JSONResultCodec[*sdk.CallToolResult, string]{},
		0,
	)
	require.NoError(t, err)
	revoked := false
	policy := toolsy.WithPolicy(
		"rights",
		toolsy.PolicyFunc(func(context.Context, toolsy.PolicyRequest) toolsy.Decision {
			if revoked {
				return toolsy.DenyDecision("revoked")
			}
			return toolsy.AllowDecision()
		}),
	)
	makeRegistry := func(tool toolsy.Tool) *toolsy.Registry {
		reg, e := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile), policy).Add(tool).Build()
		require.NoError(t, e)
		return reg
	}
	a, b := makeRegistry(first), makeRegistry(second)
	session, err := toolsy.NewSession(a)
	require.NoError(t, err)
	cp, err := session.ExportCheckpoint()
	require.NoError(t, err)

	for range 2 {
		require.JSONEq(t, `{"server":"east","method":"search"}`, routeExecute(t, a, "find"))
		require.JSONEq(t, `{"server":"west","method":"search"}`, routeExecute(t, b, "find"))
	}
	_, err = toolsy.NewSessionFromCheckpoint(b, cp)
	require.Error(t, err)
	revoked = true
	call := toolsy.ToolCall{ToolName: "find", Input: toolsy.ToolInput{ArgsJSON: []byte(routeArgs)}}
	noYield := func(toolsy.Chunk) error { t.Fatal("stale replay"); return nil }
	require.ErrorIs(t, a.Execute(t.Context(), call, noYield), toolsy.ErrPolicyDenied)
	revoked = false
	_, err = east.Discover(t.Context())
	require.NoError(t, err)
	require.ErrorIs(t, a.Execute(t.Context(), call, noYield), ErrStale)
	require.EqualValues(t, 1, eastCalls.Load())
	require.EqualValues(t, 1, westCalls.Load())
}

func TestRouteGrantAndOutstandingOperation(t *testing.T) {
	var calls atomic.Int32
	store := toolsy.NewMemoryOperationStore()
	now := time.Now()
	grant := ""
	profile, err := toolsy.NewOperationProfile(
		toolsy.OperationProfileConfig{
			Store:  store,
			Issuer: "host",
			Clock:  func() time.Time { return now },
			Lease:  time.Minute,
			Codec:  toolsy.JSONResultCodec[*sdk.CallToolResult, string]{},
			Prepare: func(context.Context, toolsy.PreparedCall) (toolsy.OperationIntent, error) {
				return toolsy.OperationIntent{
					Namespace:         "mcp",
					Scope:             "tenant",
					Subject:           "host",
					OperationID:       "same",
					AttemptID:         "new",
					GrantID:           grant,
					PolicyFingerprint: "same",
					CanonicalDigest:   "same",
					CanonicalRules:    "json",
					DisplayJSON:       []byte(routeArgs),
				}, nil
			},
		},
	)
	require.NoError(t, err)
	build := func(identity string) *toolsy.Registry {
		cfg := routeConfig("find")
		cfg.Classify = func(context.Context, *sdk.Tool) ([]toolsy.ToolOption, error) {
			return []toolsy.ToolOption{toolsy.WithRequiresConfirmation()}, nil
		}
		imp := routedPair(t, searchServer(identity, &calls), identity, cfg)
		snap, e := imp.Discover(t.Context())
		require.NoError(t, e)
		reg, e := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile)).Add(snap.Tools...).Build()
		require.NoError(t, e)
		return reg
	}
	a, b := build("east"), build("west")
	call := toolsy.ToolCall{ToolName: "find", Input: toolsy.ToolInput{ArgsJSON: []byte(routeArgs)}}
	yield := func(chunk toolsy.Chunk) error { require.Equal(t, toolsy.EventControl, chunk.Event); return nil }
	var pending *toolsy.PendingApprovalError
	require.ErrorAs(t, a.Execute(t.Context(), call, yield), &pending)
	binding := pending.Challenge.Binding
	grant = "east-grant"
	require.NoError(
		t,
		store.PutGrant(
			t.Context(),
			toolsy.ApprovalGrant{
				ID:        grant,
				Issuer:    "host",
				Binding:   binding,
				IssuedAt:  now,
				ExpiresAt: now.Add(time.Hour),
			},
		),
	)

	var mismatch *toolsy.OperationError
	require.ErrorAs(t, b.Execute(t.Context(), call, yield), &mismatch)
	require.Equal(t, "binding_mismatch", mismatch.Kind)
	decision, err := store.Claim(
		t.Context(),
		toolsy.OperationClaim{
			Binding:          binding,
			AttemptID:        "original",
			GrantID:          grant,
			Issuer:           "host",
			RequiresApproval: true,
			Now:              now,
			LeaseUntil:       now.Add(time.Minute),
		},
	)
	require.NoError(t, err)
	require.True(t, decision.Dispatch)
	before := store.Snapshot()
	require.ErrorAs(t, b.Execute(t.Context(), call, yield), &mismatch)
	require.Equal(t, "binding_mismatch", mismatch.Kind)
	require.Equal(t, before, store.Snapshot())
	require.Zero(t, calls.Load())
}

func TestRouteConcurrentRefresh(t *testing.T) {
	for _, event := range []string{"discover", "notification"} {
		t.Run(event, func(t *testing.T) { checkRouteRefresh(t, event) })
	}
}
func checkRouteRefresh(t *testing.T, event string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var calls, delivered atomic.Int32
	server := sdk.NewServer(&sdk.Implementation{Name: "catalog", Version: "1"}, nil)
	server.AddTool(
		&sdk.Tool{Name: "search", InputSchema: json.RawMessage(objectSchema)},
		func(ctx context.Context, _ *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			if calls.Add(1) == 1 {
				close(entered)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
			}
			return &sdk.CallToolResult{StructuredContent: map[string]any{"n": 1}}, nil
		},
	)
	imp := routedPair(t, server, "east", routeConfig("find"))
	snap, err := imp.Discover(ctx)
	require.NoError(t, err)
	cache := new(auditCache)
	reg, err := toolsy.NewRegistryBuilder(auditProfile(t, "cache", cache, nil)...).Add(snap.Tools...).Build()
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() {
		done <- reg.Execute(ctx, toolsy.ToolCall{ToolName: "find", Input: toolsy.ToolInput{ArgsJSON: []byte(routeArgs)}}, func(toolsy.Chunk) error { delivered.Add(1); return nil })
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if event == "notification" {
		server.RemoveTools("search")
		select {
		case <-imp.Updates():
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	} else {
		refreshed, e := imp.Discover(ctx)
		require.NoError(t, e)
		require.NotEqual(t, snap.Digest, refreshed.Digest)
	}
	unblock()

	select {
	case e := <-done:
		require.ErrorIs(t, e, ErrStale)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err = execute(t, snap.Tools[0], routeArgs)
	require.ErrorIs(t, err, ErrStale)
	require.Zero(t, delivered.Load())
	require.Equal(t, 1, cache.gets)
	require.Zero(t, cache.puts)
	require.EqualValues(t, 1, calls.Load())
}

func TestRouteDigestDimensions(t *testing.T) {
	source := &Importer{identity: "source", binding: "fixed"}
	descriptors := []*sdk.Tool{{Name: "search", InputSchema: json.RawMessage(objectSchema)}}
	routes := map[string]string{"find": "search"}
	hash := func(imp *Importer, generation uint64, tools []*sdk.Tool, names map[string]string) string {
		d, err := imp.routeDigest(generation, toolListMethod, tools, names)
		require.NoError(t, err)
		return d
	}

	current := hash(source, 1, descriptors, routes)
	changed := []string{
		hash(&Importer{identity: "other", binding: "fixed"}, 1, descriptors, routes),
		hash(&Importer{identity: "source", binding: "other"}, 1, descriptors, routes),
		hash(source, 2, descriptors, routes),
		hash(source, 1, descriptors, map[string]string{"other": "search"}),
		hash(source, 1, []*sdk.Tool{{Name: "search", InputSchema: json.RawMessage(`{"type":"object"}`)}}, routes),
		hash(
			source,
			1,
			[]*sdk.Tool{{Name: "other", InputSchema: json.RawMessage(objectSchema)}},
			map[string]string{"find": "other"},
		),
	}

	require.Equal(t, current, hash(source, 1, descriptors, routes))
	require.NotContains(t, changed, current)
}

func TestRouteRevokedBeforeSend(t *testing.T) {
	for _, method := range []string{toolCallMethod, resourceReadMethod} {
		t.Run(method, func(t *testing.T) { checkWaitingRoute(t, method) })
	}
}

func checkWaitingRoute(t *testing.T, method string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var calls, delivered atomic.Int32
	server := searchServer("east", &calls)
	server.AddResource(
		&sdk.Resource{Name: "one", URI: auditResource},
		func(context.Context, *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			calls.Add(1)
			return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: auditResource, Text: "ok"}}}, nil
		},
	)
	wait := func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, m string, req sdk.Request) (sdk.Result, error) {
			if m == method {
				close(entered)
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-release:
				}
			}
			return next(ctx, m, req)
		}
	}
	imp := routedPair(t, server, "east", routeConfig("find"), wait)
	snap, err := imp.Discover(ctx)
	require.NoError(t, err)
	tool, args := snap.Tools[0], routeArgs
	if method == resourceReadMethod {
		tool, err = imp.ResourceTool()
		require.NoError(t, err)
		args = resourceArgs
	}
	done := make(chan error, 1)
	go func() {
		done <- tool.Execute(ctx, nil, toolsy.ToolInput{ArgsJSON: []byte(args)}, func(toolsy.Chunk) error { delivered.Add(1); return nil })
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	_, err = imp.Discover(ctx)
	require.NoError(t, err)
	require.Zero(t, calls.Load())
	unblock()

	select {
	case e := <-done:
		require.ErrorIs(t, e, ErrStale)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.Zero(t, delivered.Load())
	require.Zero(t, calls.Load())
}

func TestRouteResourceLateCache(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var calls atomic.Int32
	var delayed atomic.Bool
	server := searchServer("east", new(atomic.Int32))
	server.AddResource(
		&sdk.Resource{Name: "one", URI: auditResource},
		func(_ context.Context, r *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			if r.Params.InputResponses != nil || r.Params.RequestState != "" {
				t.Error("ordinary request exposed round state")
			}
			text := "fresh"
			if calls.Add(1) == 1 {
				text = "old"
			}
			result := &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: auditResource, Text: text}}}
			result.TTLMs = 60000
			return result, nil
		},
	)
	wait := func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			response, err := next(ctx, method, req)
			if method == resourceReadMethod && !delayed.Swap(true) {
				close(entered)
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-release:
				}
			}
			return response, err
		}
	}
	imp := routedPair(t, server, "east", routeConfig("find"), wait)
	first, err := imp.ResourceTool()
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() {
		done <- first.Execute(ctx, nil, toolsy.ToolInput{ArgsJSON: []byte(resourceArgs)}, func(toolsy.Chunk) error { t.Error("stale delivery"); return nil })
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	imp.invalidate("resource", auditResource)
	unblock()
	select {
	case e := <-done:
		require.ErrorIs(t, e, ErrStale)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	fresh, err := imp.ResourceTool()
	require.NoError(t, err)
	chunks, err := execute(t, fresh, resourceArgs)

	require.NoError(t, err)
	require.EqualValues(t, 2, calls.Load())
	require.Equal(t, "fresh", chunks[0].TypedResult.(*sdk.ReadResourceResult).Contents[0].Text)
}

func TestRouteDirectResourceCache(t *testing.T) {
	old := `{"resultType":"complete","ttlMs":60000,"contents":[{"uri":"resource://report","text":"direct"}]}`
	imp, peer := auditPeer(t, false, resultRevision, old, resourceComplete)
	tool, err := imp.ResourceTool()
	require.NoError(t, err)
	direct := func() {
		r, e := imp.session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: auditResource})
		require.NoError(t, e)
		require.Equal(t, "direct", r.Contents[0].Text)
	}
	direct()

	chunks, err := execute(t, tool, resourceArgs)
	direct()

	require.NoError(t, err)
	require.EqualValues(t, 2, peer.calls.Load())
	require.Equal(t, "ok", chunks[0].TypedResult.(*sdk.ReadResourceResult).Contents[0].Text)
	<-peer.params
	wire := string(<-peer.params)
	require.NotContains(t, wire, "inputResponses")
	require.NotContains(t, wire, "requestState")
}

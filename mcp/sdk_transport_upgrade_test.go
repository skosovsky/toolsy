package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/skosovsky/toolsy"
)

type observedSSE struct {
	io.ReadCloser

	seen      func()
	tail      []byte
	interrupt bool
}

func (s *observedSSE) Read(buf []byte) (int, error) {
	n, err := s.ReadCloser.Read(buf)
	s.tail = append(s.tail, buf[:n]...)
	if bytes.Contains(s.tail, []byte(":\n\n")) {
		s.seen()
		if s.interrupt {
			return n, io.ErrUnexpectedEOF
		}
	}
	if len(s.tail) > 2 {
		s.tail = s.tail[len(s.tail)-2:]
	}
	return n, err
}

func TestProxyKeepAlive(t *testing.T) {
	for _, drop := range []bool{false, true} {
		t.Run(strconv.FormatBool(drop), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			release := make(chan struct{})
			seen := sync.OnceFunc(func() { close(release) })
			var effects, requests atomic.Int32
			server := sdk.NewServer(&sdk.Implementation{Name: "proxy", Version: "1"}, nil)
			server.AddTool(
				&sdk.Tool{Name: "slow", InputSchema: json.RawMessage(`{"type":"object"}`)},
				func(ctx context.Context, _ *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
					effects.Add(1)
					select {
					case <-release:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "ok"}}}, nil
				},
			)
			backend := httptest.NewServer(
				sdk.NewStreamableHTTPHandler(
					func(*http.Request) *sdk.Server { return server },
					&sdk.StreamableHTTPOptions{Stateless: true, StreamKeepAlive: 10 * time.Millisecond},
				),
			)
			defer backend.Close()
			target, err := url.Parse(backend.URL)
			require.NoError(t, err)
			proxy := httputil.NewSingleHostReverseProxy(target)
			proxy.ModifyResponse = func(r *http.Response) error {
				if r.Request.Header.Get("Mcp-Method") == toolCallMethod {
					requests.Add(1)
					r.Body = &observedSSE{ReadCloser: r.Body, seen: seen, interrupt: drop}
				}
				return nil
			}
			front := httptest.NewServer(proxy)
			defer front.Close()
			front.Client().Timeout = 5 * time.Second
			defer seen()
			hooks, opts, err := ComposeClient(nil, importConfig())
			require.NoError(t, err)
			client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, opts)
			require.NoError(t, hooks.Install(client))
			session, err := client.Connect(
				ctx,
				&sdk.StreamableClientTransport{Endpoint: front.URL, HTTPClient: front.Client()},
				nil,
			)
			require.NoError(t, err)
			defer session.Close()
			importer, err := hooks.Bind(session, "host")
			require.NoError(t, err)
			defer importer.Close()
			snapshot, err := importer.Discover(ctx)
			require.NoError(t, err)

			chunks, err := execute(t, snapshot.Tools[0], "{}")

			require.NoError(t, ctx.Err())
			require.EqualValues(t, 1, requests.Load())
			require.EqualValues(t, 1, effects.Load())
			select {
			case <-release:
			default:
				t.Fatal("proxy observed no idle SSE comment")
			}
			if drop {
				require.ErrorAs(t, err, new(*BridgeError))
				require.Empty(t, chunks)
			} else {
				require.NoError(t, err)
				require.Len(t, chunks, 1)
			}
		})
	}
}

type challengeProbe struct {
	token  atomic.Value
	status atomic.Int32
	allow  bool
}

func (p *challengeProbe) TokenSource(context.Context) (oauth2.TokenSource, error) {
	return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: p.token.Load().(string), TokenType: "Bearer"}), nil
}
func (p *challengeProbe) Authorize(_ context.Context, _ *http.Request, r *http.Response) error {
	_ = r.Body.Close()
	p.status.Store(int32(r.StatusCode))
	if !p.allow {
		return errors.New("synthetic denial")
	}
	p.token.Store("synthetic-alice-secret")
	return nil
}

func TestBearerAttemptAndEffectCounts(t *testing.T) {
	for _, tc := range []struct {
		token  string
		status int
	}{{"invalid", 401}, {"insufficient", 403}} {
		for _, allow := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/allow=%t", tc.status, allow), func(t *testing.T) {
				f := newOAuthFixture(t, "success")
				p := &challengeProbe{allow: allow}
				p.token.Store("synthetic-alice-secret")
				importer, _, err := connectOAuth(t.Context(), t, f, p, "verified/alice")
				require.NoError(t, err)
				snap, err := importer.Discover(t.Context())
				require.NoError(t, err)
				p.token.Store(tc.token)

				chunks, err := execute(t, snap.Tools[0], `{"n":7}`)

				t.Logf("challenge=%d requests=%d effects=%d", p.status.Load(), f.attempts.Load(), f.calls.Load())
				require.EqualValues(t, tc.status, p.status.Load())
				if allow {
					require.NoError(t, err)
					require.Len(t, chunks, 1)
					require.EqualValues(t, 2, f.attempts.Load())
					require.EqualValues(t, 1, f.calls.Load())
				} else {
					require.Error(t, err)
					require.Empty(t, chunks)
					require.EqualValues(t, 1, f.attempts.Load())
					require.Zero(t, f.calls.Load())
				}
			})
		}
	}
}

func TestOAuthCachePartitionOnBind(t *testing.T) {
	f := oauthFixtureWithName(t, "success", "lookup")
	store := toolsy.NewMemoryResultCacheStore()
	for index, principal := range []string{"alice", "bob"} {
		handler := new(challengeProbe)
		handler.token.Store("synthetic-" + principal + "-secret")
		importer, session, err := connectOAuth(t.Context(), t, f, handler, "verified/"+principal)
		require.NoError(t, err)
		snap, err := importer.Discover(t.Context())
		require.NoError(t, err)
		cache, err := toolsy.NewResultCache(store,
			func(context.Context, toolsy.PreparedCall) (bool, error) { return true, nil },
			func(context.Context, toolsy.PreparedCall) (string, error) { return snap.Identity, nil },
			toolsy.JSONResultCodec[*sdk.CallToolResult, string]{}, 0)
		require.NoError(t, err)
		registry, err := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(cache)).Add(snap.Tools...).Build()
		require.NoError(t, err)
		call := toolsy.ToolCall{ToolName: "lookup", Input: toolsy.ToolInput{ArgsJSON: []byte(`{"n":7}`)}}

		for range 2 {
			require.NoError(t, registry.Execute(t.Context(), call, func(toolsy.Chunk) error { return nil }))
		}

		require.EqualValues(t, index+1, f.calls.Load())
		require.NoError(t, importer.Close())
		require.NoError(t, session.Close())
	}
}

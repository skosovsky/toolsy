package sdkcheck_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type frameReader struct {
	io.Reader

	size int
}

func (r frameReader) Read(buf []byte) (int, error) { return r.Reader.Read(buf[:min(len(buf), r.size)]) }

type discardWriter struct{ io.Writer }

func (discardWriter) Close() error { return nil }

func TestFrameBoundary(t *testing.T) {
	const limit = 128
	for _, step := range []int{1, 7, 127, 128, 256} {
		for _, over := range []int{0, 1} {
			t.Run(fmt.Sprintf("read=%d/over=%d", step, over), func(t *testing.T) {
				first := `{"jsonrpc":"2.0","id":1,"method":"first"}`
				next := "\n" + `{"jsonrpc":"2.0","id":2,"method":"second","params":{"pad":"`
				end := `"}}`
				wire := first + next + strings.Repeat("x", limit+over-len(next)-len(end)) + end
				transport := &mcp.IOTransport{
					Reader:        io.NopCloser(frameReader{strings.NewReader(wire), step}),
					Writer:        discardWriter{io.Discard},
					MaxLineLength: limit,
				}
				conn, err := transport.Connect(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if _, err = conn.Read(t.Context()); err != nil {
					t.Fatal(err)
				}

				_, err = conn.Read(t.Context())

				if (err != nil) != (over == 1) {
					t.Fatalf("frame size %d, err=%v", limit+over, err)
				}
			})
		}
	}
}

func TestBoundedResourceCache(t *testing.T) {
	var calls atomic.Int32
	server := mcp.NewServer(
		&mcp.Implementation{Name: "cache", Version: "1"},
		&mcp.ServerOptions{SetCacheable: func(_ context.Context, req mcp.Request, c *mcp.Cacheable) {
			if p, ok := req.GetParams().(*mcp.ReadResourceParams); ok && p.URI != "cache://zero" {
				c.TTLMs = 60000
			}
		}},
	)
	server.AddResourceTemplate(
		&mcp.ResourceTemplate{Name: "cache", URITemplate: "cache://{key}"},
		func(_ context.Context, r *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			calls.Add(1)
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: r.Params.URI, Text: "ok"}}}, nil
		},
	)
	session := connect(t, server, newClient(true), false)
	read := func(key string) {
		t.Helper()
		if _, e := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "cache://" + key}); e != nil {
			t.Fatal(e)
		}
	}
	for i := range 512 {
		read(strconv.Itoa(i))
	}
	read("0")
	if calls.Load() != 512 {
		t.Fatalf("expected hit at 512, reads=%d", calls.Load())
	}
	read("zero")
	read("zero")
	read("0")
	if calls.Load() != 514 {
		t.Fatalf("uncacheable replies must not evict, reads=%d", calls.Load())
	}

	read("512")
	read("511")
	read("0")

	if calls.Load() != 516 {
		t.Fatalf("expected oldest eviction at 513, reads=%d", calls.Load())
	}
}

func TestCrossOriginRefusal(t *testing.T) {
	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			var sent, hits atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(http.StatusForbidden)
			}))
			defer other.Close()
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "Bearer synthetic" {
					sent.Add(1)
				}
				http.Redirect(w, r, other.URL, code)
			}))
			defer origin.Close()
			client := origin.Client()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			session, err := newClient(
				true,
			).Connect(ctx, &mcp.StreamableClientTransport{HTTPClient: client, Endpoint: origin.URL, OAuthHandler: &cancelledOAuth{cancel: cancel}}, nil)
			if session != nil {
				_ = session.Close()
			}

			if err == nil || sent.Load() == 0 || hits.Load() != 0 {
				t.Fatalf("accepted=%v requests=%d other=%d", err == nil, sent.Load(), hits.Load())
			}
		})
	}
}

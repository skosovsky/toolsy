package sdkcheck_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type integerArgs struct {
	N int64 `json:"n"`
}

func TestIntegerInputs(t *testing.T) {
	for _, tc := range []struct{ token, want string }{{"3.0", "3"}, {"1e2", "100"}, {"3.5", ""}, {exactInteger, exactInteger}, {"null", ""}, {"absent", ""}} {
		t.Run(tc.token, func(t *testing.T) {
			checkIntegerInput(t, tc.token, tc.want)
		})
	}
}
func checkIntegerInput(t *testing.T, token, want string) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "numbers", Version: "1"}, nil)
	typedWire := make(chan []byte, 1)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if r, ok := req.(*mcp.CallToolRequest); ok && r.Params.Name == "typed" {
				typedWire <- bytes.Clone(r.Params.Arguments)
			}
			return next(ctx, method, req)
		}
	})
	typed := make(chan int64, 1)
	raw := make(chan []byte, 1)
	mcp.AddTool(
		server,
		&mcp.Tool{Name: "typed"},
		func(_ context.Context, _ *mcp.CallToolRequest, a integerArgs) (*mcp.CallToolResult, any, error) {
			typed <- a.N
			return &mcp.CallToolResult{}, nil, nil
		},
	)
	server.AddTool(
		&mcp.Tool{
			Name:        "raw",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"]}`),
		},
		func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			raw <- bytes.Clone(r.Params.Arguments)
			return &mcp.CallToolResult{}, nil
		},
	)
	session := connect(t, server, newClient(true), true)
	args := `{"n":` + token + `}`
	if token == "absent" {
		args = "{}"
	}
	request := &mcp.CallToolParams{Name: "raw", Arguments: json.RawMessage(args)}

	_, err := session.CallTool(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	got := <-raw
	if string(got) != args {
		t.Fatalf("raw=%s expected=%s", got, args)
	}
	request.Name = "typed"
	result, err := session.CallTool(t.Context(), request)

	select {
	case input := <-typedWire:
		if string(input) != args {
			t.Errorf("typed received %s instead of %s", input, args)
		}
	default:
		t.Error("typed request missing")
	}
	value := ""
	select {
	case n := <-typed:
		value = strconv.FormatInt(n, 10)
	default:
	}
	failed := err != nil || result == nil || result.IsError
	t.Logf("raw=%s typed=%q refused=%v", got, value, failed)
	if value != want || failed != (want == "") {
		t.Fatalf("typed expected %q, got %q, refusal=%v", want, value, failed)
	}
}

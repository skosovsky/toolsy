package consumer_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/skosovsky/toolsy"
	bridge "github.com/skosovsky/toolsy/mcp"
)

func consumerCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestConsumerRoutesAndCutover(t *testing.T) {
	old, err := os.ReadFile("testdata/mcp-v0.20.9.checkpoint.json")
	consumerCheck(t, err)
	var cp toolsy.SessionCheckpoint
	consumerCheck(t, json.Unmarshal(old, &cp))
	for _, local := range []string{"echo", "east_echo"} {
		t.Run(local, func(t *testing.T) {
			var calls atomic.Int32
			impl := &sdk.Implementation{Name: "fixture", Version: "1"}
			server := sdk.NewServer(impl, nil)
			server.AddTool(
				&sdk.Tool{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)},
				func(_ context.Context, r *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
					calls.Add(1)
					return &sdk.CallToolResult{StructuredContent: r.Params.Arguments}, nil
				},
			)
			config := bridge.ImportConfig{Classify: func(context.Context, *sdk.Tool) ([]toolsy.ToolOption, error) {
				return []toolsy.ToolOption{toolsy.WithReadOnly()}, nil
			}}
			if local != "echo" {
				config.LocalNames = map[string]string{"echo": local}
			}
			hooks, options, e := bridge.ComposeClient(nil, config)
			consumerCheck(t, e)
			client := sdk.NewClient(impl, options)
			consumerCheck(t, hooks.Install(client))
			a, b := sdk.NewInMemoryTransports()
			ss, e := server.Connect(t.Context(), b, nil)
			consumerCheck(t, e)
			defer ss.Close()
			cs, e := client.Connect(t.Context(), a, nil)
			consumerCheck(t, e)
			defer cs.Close()
			imp, e := hooks.Bind(cs, "host-fixture-scope")
			consumerCheck(t, e)
			defer imp.Close()
			snapshot, e := imp.Discover(t.Context())
			consumerCheck(t, e)
			reg, e := toolsy.NewRegistry(snapshot.Tools...)
			consumerCheck(t, e)

			_, restoreErr := toolsy.NewSessionFromCheckpoint(reg, cp)

			var mismatch *toolsy.ToolError
			if !errors.As(restoreErr, &mismatch) || mismatch.Code != toolsy.CodeToolsContractMissing ||
				mismatch.Reason != "session binding manifest digest mismatch" ||
				calls.Load() != 0 {
				t.Fatalf("cutover: %v", restoreErr)
			}
			if snapshot.Routes[local] != "echo" || snapshot.Descriptors[0].Name != "echo" {
				t.Fatal("wrong projection")
			}
			var data string
			consumerCheck(
				t,
				reg.Execute(
					t.Context(),
					toolsy.ToolCall{ToolName: local, Input: toolsy.ToolInput{ArgsJSON: []byte(`{"n":7}`)}},
					func(c toolsy.Chunk) error { data = string(c.Data); return nil },
				),
			)
			if calls.Load() != 1 || data != `{"n":7}` {
				t.Fatal("wrong result")
			}
		})
	}
}

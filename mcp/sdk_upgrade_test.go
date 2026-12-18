package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
)

func TestIntegerProxyContract(t *testing.T) {
	for _, token := range []string{"3.0", "1e2", "3.5", "9007199254740993", "null", "absent"} {
		t.Run(token, func(t *testing.T) {
			expected := token != "null" && token != "absent" && token != "3.5"
			args := `{"n":` + token + `}`
			if token == "absent" {
				args = "{}"
			}
			var seen []byte
			tool, err := toolsy.NewProxyTool(
				"echo",
				"echo",
				[]byte(objectSchema),
				func(_ context.Context, _ *toolsy.RunEnv, raw []byte, yield func(toolsy.Chunk) error) error {
					seen = bytes.Clone(raw)
					return yield(toolsy.Chunk{Event: toolsy.EventResult, Data: raw, MimeType: toolsy.MimeTypeJSON})
				},
			)
			require.NoError(t, err)

			var calls atomic.Int32
			_, session := adapterPair(t, scopedExport(t, &calls, new(atomic.Bool)), true, importConfig(), nil)

			chunks, err := execute(t, tool, args)
			response, wireErr := session.CallTool(
				t.Context(),
				&sdk.CallToolParams{Name: "local", Arguments: json.RawMessage(args)},
			)

			t.Logf("args=%s proxy=%s accepted=%v", args, seen, err == nil)
			if expected {
				require.NoError(t, err)
				require.NoError(t, wireErr)
				require.EqualValues(t, 1, calls.Load())
				wire, e := json.Marshal(response.StructuredContent)
				require.NoError(t, e)
				require.Equal(t, args, string(wire))
				require.Equal(t, args, string(seen))
				require.Equal(t, args, string(chunks[0].Data))
			} else {
				require.Error(t, err)
				require.Error(t, wireErr)
				require.Zero(t, calls.Load())
				require.Nil(t, seen)
				require.Empty(t, chunks)
			}
		})
	}
}

func hostRound(token string) Round {
	fields := map[string]any{"mode": "test"}
	if token != "absent" {
		fields["n"] = json.RawMessage(token)
	}
	return Round{
		RequestState:   "state",
		InputResponses: sdk.InputResponseMap{"question": &sdk.ElicitResult{Action: "accept", Content: fields}},
	}
}

func TestSavedRoundUpgrade(t *testing.T) {
	for _, token := range []string{"3.0", "1e2", "3.5", "9007199254740993", "null", "absent"} {
		t.Run(token, func(t *testing.T) {
			prior, err := os.ReadFile(filepath.Join("testdata", "rounds", token+".json"))
			require.NoError(t, err)
			fresh := hostRound(token)
			current, err := json.Marshal(fresh)
			require.NoError(t, err)
			require.Equal(t, prior, current)
			exact := token == "3.5" || token == "null" || token == "absent"
			for _, wire := range [][]byte{prior, current} {
				copyOfInput := bytes.Clone(wire)
				var restored Round
				err = json.Unmarshal(copyOfInput, &restored)
				if !exact {
					require.ErrorIs(t, err, ErrUnsupported)
					require.Empty(t, restored)
				} else {
					require.NoError(t, err)
					encoded, e := json.Marshal(restored)
					require.NoError(t, e)
					require.Equal(t, wire, encoded)
				}
				require.Equal(t, wire, copyOfInput)
			}
			_, err = WithRound(t.Context(), fresh)
			t.Logf("token=%s exact=%t", token, err == nil)
			if exact {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrUnsupported)
			}
		})
	}
}

func TestHostContinueVerifiedRound(t *testing.T) {
	for _, scenario := range []string{"prior", "current", "changed", "modified", "lossy", "unverified", "rollback", "uncertain"} {
		t.Run(scenario, func(t *testing.T) {
			// Arrange: the fixture models host verification of the original identity and outcome separately.
			importer, peer := auditPeer(
				t,
				false,
				resultRevision,
				`{"resultType":"complete","structuredContent":{"n":7}}`,
			)
			snapshot, err := importer.Discover(t.Context())
			require.NoError(t, err)
			raw := roundRecord(t, scenario)
			expected, err := json.Marshal(hostRound("3.5"))
			require.NoError(t, err)
			identity := "owner"
			if scenario == "changed" {
				identity = "new owner"
			}
			verified := scenario != "unverified" && scenario != "rollback"
			known := scenario != "uncertain"
			reg, err := toolsy.NewRegistry(snapshot.Tools...)
			require.NoError(t, err)
			// Act.
			var r Round
			decodeErr := json.Unmarshal(raw, &r)
			if verified && known && identity == snapshot.Identity && decodeErr == nil && bytes.Equal(raw, expected) {
				ctx, e := WithRound(t.Context(), r)
				require.NoError(t, e)
				require.NoError(t, reg.Execute(ctx, auditCall(), func(toolsy.Chunk) error { return nil }))
			}
			// Assert.
			if scenario == "prior" || scenario == "current" {
				require.EqualValues(t, 1, peer.calls.Load())
				require.Contains(t, string(<-peer.params), `"n":3.5`)
			} else {
				require.Zero(t, peer.calls.Load())
			}
			if scenario == "lossy" {
				require.ErrorIs(t, decodeErr, ErrUnsupported)
			}
		})
	}
}

func TestRejectAmbiguousRound(t *testing.T) {
	for _, bad := range []string{`null`, `{"requestState":"x","requestState":"y"}`, `{"requestState":"x","extra":1}`, `{"requestState":"\ud800"}`, `{"RequestState":"s"}`} {
		r := Round{RequestState: "before"}

		err := json.Unmarshal([]byte(bad), &r)

		require.ErrorIs(t, err, ErrUnsupported)
		require.Equal(t, "before", r.RequestState)
	}
}

func roundRecord(t *testing.T, scenario string) []byte {
	t.Helper()
	if scenario == "current" {
		raw, err := json.Marshal(hostRound("3.5"))
		require.NoError(t, err)
		return raw
	}
	file := "3.5"
	switch scenario {
	case "lossy":
		file = "9007199254740993"
	case "modified":
		file = "null"
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "rounds", file+".json"))
	require.NoError(t, err)
	return raw
}

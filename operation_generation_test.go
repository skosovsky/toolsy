package toolsy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestJournalGeneration(t *testing.T) {
	now := time.Now()
	s := NewMemoryOperationStore()
	require.NoError(t, s.PutGrant(t.Context(), testApprovalGrant(now)))
	raw, err := json.Marshal(s.Snapshot())
	require.NoError(t, err)
	var obj map[string]any
	require.NoError(t, json.Unmarshal(raw, &obj))
	for _, k := range []string{"format", "active_records", "active_grants", "active_consumed", "retired", "retired_sha256"} {
		t.Run(k, func(t *testing.T) {
			var damaged map[string]any
			require.NoError(t, json.Unmarshal(raw, &damaged))
			delete(damaged, k)
			b, e := json.Marshal(damaged)
			require.NoError(t, e)
			var image OperationSnapshot
			require.NoError(t, json.Unmarshal(b, &image))
			_, e = RestoreOperationStore(image)
			require.Error(t, e)
		})
	}
	obj["format"] = "future"
	b, err := json.Marshal(obj)
	require.NoError(t, err)
	var image OperationSnapshot
	require.NoError(t, json.Unmarshal(b, &image))
	_, err = RestoreOperationStore(image)
	require.Error(t, err)
}

func TestJournalFenceIntegrity(t *testing.T) {
	now := time.Now()
	s := NewMemoryOperationStore()
	g := testApprovalGrant(now)
	require.NoError(t, s.PutGrant(t.Context(), g))
	for _, key := range []string{"operation:" + operationKey(g.Binding), "grant:" + g.ID, "bad", "operation:[]"} {
		image := s.Snapshot()
		image.Retired[key] = strings.Repeat("a", 64)
		image.RetiredSHA256 = retiredChecksum(image.Retired)
		_, err := RestoreOperationStore(image)
		require.Error(t, err)
	}
	for _, rules := range []string{"", "future"} {
		image := s.Snapshot()
		g.Binding.InputRules = rules
		image.Grants[g.ID] = g
		_, err := RestoreOperationStore(image)
		require.Error(t, err)
		require.Error(t, s.PutGrant(t.Context(), g))
	}
}

func TestPreviousCacheEntryIsCold(t *testing.T) {
	calls := 0
	tool, err := NewTool(
		"read",
		"read",
		func(context.Context, *RunEnv, struct{}) (string, error) { calls++; return "current", nil },
		WithIdempotent(),
	)
	require.NoError(t, err)
	cache := mustResultCache(t, constantPartition)
	reg, err := NewRegistryBuilder(WithExecutionProfile(cache)).Add(tool).Build()
	require.NoError(t, err)
	h := sha256.New()
	require.NoError(t, writeManifestDigest(h, tool.Manifest()))
	args := json.RawMessage("{}")
	old, e := json.Marshal(struct {
		Partition   string               `json:"partition"`
		Manifest    string               `json:"manifest"`
		Args        json.RawMessage      `json:"args"`
		Attachments []any                `json:"attachments"`
		View        RegistryViewSnapshot `json:"view"`
	}{"trusted-test-partition", hex.EncodeToString(h.Sum(nil)), args, []any{}, RegistryViewSnapshot{}})
	require.NoError(t, e)
	sum := sha256.Sum256(old)
	data := []byte(`"previous"`)
	encoded, e := cache.codec.EncodeResult(
		Chunk{
			Event:       EventResult,
			Data:        data,
			TypedResult: "previous",
			MimeType:    "application/json",
			Envelope: NewResultEnvelope(
				"previous",
				data,
				"application/json",
				DeliveryClassStructured,
				AudienceInternal,
				nil,
			),
		},
	)
	require.NoError(t, e)
	require.NoError(t, cache.store.Put(t.Context(), hex.EncodeToString(sum[:]), encoded))

	call := ToolCall{ToolName: "read", Input: ToolInput{ArgsJSON: args, CallID: "read"}}
	first := runCacheCall(t, reg, call)
	second := runCacheCall(t, reg, call)

	require.Equal(t, 1, calls)
	require.Equal(t, "current", first.TypedResult)
	require.Equal(t, "current", second.TypedResult)
	require.Equal(t, ReplaySourceCache, second.ToolEnvelope().Metadata[ReplaySourceMetadata])
}

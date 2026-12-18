package toolsy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Consumer adapter, mirroring the booking host's replacement of Claim.
type receiptAdapter struct{ OperationStore }

func (s receiptAdapter) Claim(ctx context.Context, c OperationClaim) (ClaimResult, error) {
	r, ok, err := s.Inspect(ctx, c.Binding)
	if err != nil {
		return ClaimResult{}, err
	}
	if !ok {
		return ClaimResult{}, errors.New("receipt absent")
	}
	return ClaimResult{Record: r, Dispatch: false}, nil
}

// Test-only alternative at the prepared execution boundary.
type receiptPrototype struct{ *OperationProfile }

func (p receiptPrototype) ExecutePrepared(
	ctx context.Context,
	call PreparedCall,
	_ InvocationHandler,
	yield func(Chunk) error,
) error {
	intent, err := p.prepare(ctx, clonePreparedCall(call))
	if err != nil {
		return err
	}
	b, err := p.binding(call, intent)
	if err != nil {
		return err
	}
	if len(intent.DisplayJSON) > p.maxBytes || !json.Valid(intent.DisplayJSON) {
		return errors.New("invalid description")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	r, ok, err := p.store.Inspect(ctx, b)
	if err != nil {
		return err
	}
	if !ok || r.Binding != b || r.State != OperationCompleted {
		return errors.New("receipt unavailable")
	}
	return replayResult(ctx, call, r.Result, p.codec, p.maxBytes, ReplaySourceOperation, yield)
}

type receiptCounter struct {
	OperationStore

	reads, claims, finishes, resolutions int
	mismatch                             bool
}

func (s *receiptCounter) Inspect(ctx context.Context, b OperationBinding) (OperationRecord, bool, error) {
	s.reads++
	r, ok, err := s.OperationStore.Inspect(ctx, b)
	if s.mismatch {
		r.Binding.Subject = "someone-else"
	}
	return r, ok, err
}
func (s *receiptCounter) Claim(ctx context.Context, c OperationClaim) (ClaimResult, error) {
	s.claims++
	return s.OperationStore.Claim(ctx, c)
}
func (s *receiptCounter) Finish(ctx context.Context, c OperationFinish) error {
	s.finishes++
	return s.OperationStore.Finish(ctx, c)
}
func (s *receiptCounter) Resolve(ctx context.Context, c OperationResolution) error {
	s.resolutions++
	return s.OperationStore.Resolve(ctx, c)
}

func TestReceiptWithoutDispatch(t *testing.T) {
	for _, mode := range []string{"adapter", "prototype"} {
		for _, scenario := range []string{"match", "missing", "revoked", "scope", "subject", "policy", "view", "mime", "content", "dependency", "corrupt", "schema", "delivery", "unknown", "in_progress", "mismatch"} {
			t.Run(mode+"/"+scenario, func(t *testing.T) { testReceipt(t, mode, scenario) })
		}
	}
}

func testReceipt(t *testing.T, mode, scenario string) {
	t.Helper()
	// Arrange: the journal contains an earlier effect. The current caller has read rights only.
	var calls, checks int
	tool, err := NewTypedTool(TypedToolSpec[string, string, struct{}, string, string]{
		Name:        "write",
		Description: "write",
		Options:     []ToolOption{WithRequiresConfirmation()},
		Policy: func(context.Context, TypedPolicyRequest[string, string, struct{}]) Decision {
			checks++
			if scenario == "revoked" {
				return DenyDecision("revoked")
			}
			return AllowDecision()
		},
		Handler: func(context.Context, TypedCallContext[string, string], *RunEnv, ValidatedArgs[struct{}]) (ToolResult[string, string], error) {
			calls++
			return ToolResult[string, string]{}, errors.New("forbidden dispatch")
		},
	})
	require.NoError(t, err)
	base := NewMemoryOperationStore()
	counter := &receiptCounter{OperationStore: base, mismatch: scenario == "mismatch"}
	var store OperationStore = counter
	if mode == "adapter" {
		store = receiptAdapter{store}
	}
	intent := OperationIntent{
		Namespace:         "booking",
		Subject:           "reader",
		Scope:             "tenant",
		OperationID:       "booking-id",
		AttemptID:         "read",
		PolicyFingerprint: "acl",
		CanonicalRules:    "host",
		CanonicalDigest:   "revision-1",
		DisplayJSON:       []byte("{}"),
	}
	profile, err := NewOperationProfile(
		OperationProfileConfig{
			Store:  store,
			Issuer: "host",
			Clock:  time.Now,
			Lease:  time.Minute,
			Codec:  JSONResultCodec[string, string]{},
			Prepare: func(_ context.Context, call PreparedCall) (OperationIntent, error) {
				intent.Scope = call.Context.Scope.(string)
				intent.Subject = call.Context.Subject.(string)
				return intent, nil
			},
		},
	)
	require.NoError(t, err)
	call := ToolCall{
		ToolName: "write",
		Input: ToolInput{
			CallID:      "read",
			ArgsJSON:    []byte("{}"),
			Attachments: []Attachment{{MimeType: "text/plain", Data: []byte("a")}},
		},
		CallContext: NewCallContext("reader", "tenant"),
	}
	binding, err := profile.binding(PreparedCall{Input: call.Input, Manifest: tool.Manifest()}, intent)
	require.NoError(t, err)
	seedReceipt(t, base, binding, scenario)
	before := base.Snapshot()
	var execution ExecutionProfile = profile
	if mode == "prototype" {
		execution = receiptPrototype{profile}
	}
	reg, err := NewRegistryBuilder(WithExecutionProfile(execution)).Add(tool).Build()
	require.NoError(t, err)
	execute := reg.Execute
	switch scenario {
	case "scope":
		call.CallContext = NewCallContext("reader", "other")
	case "subject":
		call.CallContext = NewCallContext("other", "tenant")
	case "policy":
		intent.PolicyFingerprint = "changed"
	case "dependency":
		intent.CanonicalDigest = "revision-2"
	case "mime":
		call.Input.Attachments[0].MimeType = "text/html"
	case "content":
		call.Input.Attachments[0].Data = []byte("b")
	case "view":
		v, e := reg.View(RegistryViewSpec{ToolNames: []string{"write"}})
		require.NoError(t, e)
		execute = v.Execute
	}

	// Act.
	var got []Chunk
	err = execute(t.Context(), call, func(c Chunk) error { got = append(got, c); return nil })

	// Assert.
	require.Equal(t, 1, checks)
	require.Zero(t, calls)
	require.Zero(t, counter.claims+counter.finishes+counter.resolutions)
	require.Equal(t, before, base.Snapshot())
	if scenario == "revoked" {
		require.Zero(t, counter.reads)
	} else {
		require.Equal(t, 1, counter.reads)
	}
	if scenario != "match" {
		require.Error(t, err)
		require.Empty(t, got)
		return
	}
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "receipt", got[0].TypedResult)
	require.Equal(t, AudienceInternal, got[0].ToolEnvelope().Audience)
	require.Equal(t, ReplaySourceOperation, got[0].ToolEnvelope().Metadata[ReplaySourceMetadata])
}

func seedReceipt(t *testing.T, base *MemoryOperationStore, b OperationBinding, scenario string) {
	t.Helper()
	if scenario == "missing" {
		return
	}
	now := time.Now().UTC().Add(-time.Hour)
	require.NoError(
		t,
		base.PutGrant(
			t.Context(),
			ApprovalGrant{ID: "spent", Binding: b, Issuer: "host", IssuedAt: now, ExpiresAt: now.Add(time.Minute)},
		),
	)
	decision, e := base.Claim(
		t.Context(),
		OperationClaim{
			Binding:          b,
			GrantID:          "spent",
			Issuer:           "host",
			RequiresApproval: true,
			AttemptID:        "old",
			Now:              now,
			LeaseUntil:       now.Add(time.Minute),
		},
	)
	require.NoError(t, e)
	require.True(t, decision.Dispatch)
	if scenario == "in_progress" {
		return
	}
	raw := []byte(`"receipt"`)
	receipt := Chunk{
		Event:       EventResult,
		TypedResult: "receipt",
		Data:        raw,
		MimeType:    "application/json",
		Envelope: &ToolEnvelope{
			Kind:     ToolEnvelopeKindResult,
			Result:   "receipt",
			Raw:      raw,
			MimeType: "application/json",
			Audience: AudienceInternal,
		},
	}
	if scenario != "delivery" {
		receipt.Envelope.DeliveryClass = DeliveryClassStructured
	}
	data, e := (JSONResultCodec[string, string]{}).EncodeResult(receipt)
	require.NoError(t, e)
	state := OperationCompleted
	if scenario == "schema" {
		changed := bytes.Replace(data, []byte(`"result":"receipt"`), []byte(`"result":42`), 1)
		require.NotEqual(t, data, changed)
		data = changed
	}
	if scenario == "corrupt" {
		data = []byte("{")
	}
	if scenario == "unknown" {
		state = OperationUnknown
		data = nil
	}
	require.NoError(
		t,
		base.Finish(t.Context(), OperationFinish{Binding: b, AttemptID: "old", State: state, Result: data}),
	)
}

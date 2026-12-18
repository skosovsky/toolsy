package toolsy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type finalUpdate struct {
	Amount     int               `json:"amount"`
	Recipients []string          `json:"recipients,omitempty"`
	Pointer    *[]string         `json:"pointer,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Nested     *struct {
		Recipients []string `json:"recipients,omitempty"`
	} `json:"nested,omitempty"`
}

type amendFinalInput struct {
	Tool

	edit string
}

func (a amendFinalInput) SupportsPreparedExecution() bool { return supportsPreparedExecution(a.Tool) }

func (a amendFinalInput) Execute(ctx context.Context, env *RunEnv, input ToolInput, yield func(Chunk) error) error {
	if input.CallID == "resume" {
		input.ArgsJSON = []byte(a.edit)
	}
	return a.Tool.Execute(ctx, env, input, yield)
}

func finalInputTool(t *testing.T, seen *[]string) Tool {
	t.Helper()
	tool, err := NewTypedTool(TypedToolSpec[NoSubject, NoScope, finalUpdate, string, string]{
		Name:        "update",
		Description: "Update",
		Options:     []ToolOption{WithRequiresConfirmation()},
		Handler: func(_ context.Context, _ TypedCallContext[NoSubject, NoScope], _ *RunEnv, a ValidatedArgs[finalUpdate]) (ToolResult[string, string], error) {
			*seen = append(*seen, string(a.Raw))
			return NewToolResult[string, string](string(a.Raw)), nil
		},
	})
	require.NoError(t, err)
	return tool
}

const originalUpdate = `{"amount":10}`

func updateCases() map[string][2]string {
	return map[string][2]string{
		"amount":    {originalUpdate, `{"amount":20}`},
		"null":      {originalUpdate, `{"amount":10,"recipients":null}`},
		"clear":     {originalUpdate, `{"amount":10,"recipients":[]}`},
		"pointer":   {originalUpdate, `{"amount":10,"pointer":[]}`},
		"map":       {originalUpdate, `{"amount":10,"labels":{}}`},
		"nested":    {`{"amount":10,"nested":{}}`, `{"amount":10,"nested":{"recipients":[]}}`},
		"spaces":    {originalUpdate, `{ "amount":10 }`},
		"escape":    {`{"amount":10,"recipients":["<"]}`, `{"amount":10,"recipients":["\u003c"]}`},
		"unchanged": {originalUpdate, originalUpdate},
	}
}

func TestAuditApproval(t *testing.T) {
	for name, pair := range updateCases() {
		for _, computed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hostDigest=%t", name, computed), func(t *testing.T) {
				// Arrange.
				var seen []string
				tool := updateCaseTool(t, name, &seen)
				run := approvedUpdate(t, tool, pair, computed)
				require.Empty(t, seen)
				// Act.
				err := run("resume")
				// Assert.
				if pair[0] == pair[1] {
					require.NoError(t, err)
					require.Equal(t, []string{pair[0]}, seen)
					return
				}
				var denied *OperationError
				require.ErrorAs(t, err, &denied)
				require.Equal(t, "binding_mismatch", denied.Kind)
				require.Empty(t, seen)
			})
		}
	}
}

func approvedUpdate(t *testing.T, tool Tool, pair [2]string, computed bool) func(string) error {
	t.Helper()
	store := NewMemoryOperationStore()
	now := time.Unix(1000, 0)
	grant := ""
	profile, err := NewOperationProfile(OperationProfileConfig{
		Store:  store,
		Issuer: "host",
		Clock:  func() time.Time { return now },
		Lease:  time.Minute,
		Codec:  JSONResultCodec[string, string]{},
		Prepare: func(_ context.Context, c PreparedCall) (OperationIntent, error) {
			digest := "dependency"
			if computed {
				digest += ":" + string(c.Input.ArgsJSON)
			}
			return OperationIntent{
				Namespace:         "billing",
				Scope:             "tenant",
				Subject:           "operator",
				OperationID:       "one",
				AttemptID:         c.Input.CallID,
				GrantID:           grant,
				PolicyFingerprint: "policy",
				CanonicalDigest:   digest,
				CanonicalRules:    "json",
				DisplayJSON:       c.Input.ArgsJSON,
			}, nil
		},
	})
	require.NoError(t, err)
	reg, err := NewRegistryBuilder(
		WithExecutionProfile(profile),
	).Use(func(next Tool) Tool { return amendFinalInput{Tool: next, edit: pair[1]} }).
		Add(tool).
		Build()
	require.NoError(t, err)
	run := func(id string) error {
		return reg.Execute(
			t.Context(),
			ToolCall{ToolName: "update", Input: ToolInput{CallID: id, ArgsJSON: []byte(pair[0])}},
			func(Chunk) error { return nil },
		)
	}
	var pending *PendingApprovalError
	err = run("initial")
	require.True(t, IsControlError(err))
	require.ErrorAs(t, err, &pending)
	grant = "approved"
	require.NoError(
		t,
		store.PutGrant(
			t.Context(),
			ApprovalGrant{
				ID:        grant,
				Issuer:    "host",
				Binding:   pending.Challenge.Binding,
				IssuedAt:  now,
				ExpiresAt: now.Add(time.Hour),
			},
		),
	)
	return run
}

func TestFinalInputCache(t *testing.T) {
	for name, pair := range updateCases() {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			var seen []string
			tool := updateCaseTool(t, name, &seen)
			cache, err := NewResultCache(
				NewMemoryResultCacheStore(),
				allowTestCacheReuse,
				constantPartition,
				JSONResultCodec[string, string]{},
				0,
			)
			require.NoError(t, err)
			// Act.
			for _, raw := range []string{pair[0], pair[1], pair[0]} {
				err = tool.Execute(
					t.Context(),
					NewRunEnv(nil, WithRunExecutionProfile(cache)),
					ToolInput{ArgsJSON: []byte(raw)},
					func(c Chunk) error {
						var value string
						require.NoError(t, json.Unmarshal(c.Data, &value))
						require.Equal(t, raw, value)
						return nil
					},
				)
				require.NoError(t, err)
			}
			// Assert.
			if pair[0] == pair[1] {
				require.Equal(t, []string{pair[0]}, seen)
			} else {
				require.Equal(t, pair[:], seen)
			}
		})
	}
}

func TestFinalBinderErrors(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		cause     error
	}{
		{"missing", "", nil}, {"mismatch", `{"amount":20}`, nil}, {"empty", `{"amount":10,"recipients":[]}`, nil},
		{"duplicate", `{"amount":10,"\u0061mount":10}`, nil}, {"tail", originalUpdate + " {}", nil},
		{"deadline", "", context.DeadlineExceeded}, {"cancel", "", fmt.Errorf("bind: %w", context.Canceled)}, {"internal", "", NewInternalError(errors.New("offline"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			calls, profiles := 0, 0
			tool, err := NewTypedTool(TypedToolSpec[NoSubject, NoScope, finalUpdate, string, string]{
				Name: "update",
				ArgsBinder: func(context.Context, ArgsBindRequest) (ValidatedArgs[finalUpdate], error) {
					return ValidatedArgs[finalUpdate]{Value: finalUpdate{Amount: 10}, Raw: []byte(tc.raw)}, tc.cause
				},
				Handler: func(context.Context, TypedCallContext[NoSubject, NoScope], *RunEnv, ValidatedArgs[finalUpdate]) (ToolResult[string, string], error) {
					calls++
					return NewToolResult[string, string]("ok"), nil
				},
			})
			require.NoError(t, err)
			profile := executionProfileFunc(
				func(_ context.Context, _ PreparedCall, invoke InvocationHandler, y func(Chunk) error) error {
					profiles++
					return invoke(y)
				},
			)
			// Act.
			err = tool.Execute(
				t.Context(),
				NewRunEnv(nil, WithRunExecutionProfile(profile)),
				ToolInput{ArgsJSON: []byte(originalUpdate)},
				func(Chunk) error { return nil },
			)
			// Assert.
			require.Error(t, err)
			if tc.cause != nil {
				require.ErrorIs(t, err, tc.cause)
				require.False(t, clientCorrectable(err))
			} else {
				require.True(t, clientCorrectable(err))
			}
			require.Zero(t, calls)
			require.Zero(t, profiles)
		})
	}
}

func TestFinalInputCopies(t *testing.T) {
	// Arrange.
	const raw = `{"amount":10,"recipients":["one"]}`
	binds := 0
	var handled ValidatedArgs[finalUpdate]
	tool, err := NewTypedTool(TypedToolSpec[NoSubject, NoScope, finalUpdate, string, string]{
		Name: "copies",
		ArgsBinder: func(context.Context, ArgsBindRequest) (ValidatedArgs[finalUpdate], error) {
			binds++
			return ValidatedArgs[finalUpdate]{
				Raw:   []byte(raw),
				Value: finalUpdate{Amount: 10, Recipients: []string{"one"}},
			}, nil
		},
		ArgValidator: func(v finalUpdate) error { v.Recipients[0] = "validator"; return nil },
		Policy: func(_ context.Context, r TypedPolicyRequest[NoSubject, NoScope, finalUpdate]) Decision {
			requireExactFinalBytes(t, raw, r.Input.ArgsJSON)
			require.Equal(t, "one", r.Args.Recipients[0])
			r.Input.ArgsJSON[0] = 'X'
			r.BoundArgs.Raw[0] = 'Y'
			r.Args.Recipients[0] = "policy"
			r.BoundArgs.Value.Recipients[0] = "policy"
			return AllowDecision()
		},
		Handler: func(_ context.Context, _ TypedCallContext[NoSubject, NoScope], _ *RunEnv, b ValidatedArgs[finalUpdate]) (ToolResult[string, string], error) {
			handled = b
			return NewToolResult[string, string]("ok"), nil
		},
	})
	require.NoError(t, err)
	profile := executionProfileFunc(
		func(_ context.Context, c PreparedCall, invoke InvocationHandler, y func(Chunk) error) error {
			requireExactFinalBytes(t, raw, c.Input.ArgsJSON)
			c.Input.ArgsJSON[0] = 'Z'
			return invoke(y)
		},
	)
	// Act.
	err = tool.Execute(
		t.Context(),
		NewRunEnv(nil, WithRunExecutionProfile(profile)),
		ToolInput{ArgsJSON: []byte(`{}`)},
		func(Chunk) error { return nil },
	)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, 1, binds)
	requireExactFinalBytes(t, raw, handled.Raw)
	require.Equal(t, "one", handled.Value.Recipients[0])
}

type opaqueFinalWrapper struct{ Tool }

func TestFinalCustomBoundary(t *testing.T) {
	// Arrange.
	var seen []string
	var saved InvocationHandler
	profile := executionProfileFunc(
		func(_ context.Context, c PreparedCall, invoke InvocationHandler, _ func(Chunk) error) error {
			saved = invoke
			c.Input.ArgsJSON[0] = 'x'
			return nil
		},
	)
	env := NewRunEnv(nil, WithRunExecutionProfile(profile))
	base := finalInputTool(t, &seen)
	handler := func(in ToolInput, _ func(Chunk) error) error { seen = append(seen, string(in.ArgsJSON)); return nil }
	y := func(Chunk) error { return nil }
	// Act.
	_, unsupported := NewRegistryBuilder(WithExecutionProfile(profile)).Add(opaqueFinalWrapper{base}).Build()
	malformed := ExecutePrepared(
		t.Context(),
		env,
		base.Manifest(),
		ToolInput{ArgsJSON: []byte(`{"n":1,"n":2}`)},
		handler,
		y,
	)
	err := ExecutePrepared(t.Context(), env, base.Manifest(), ToolInput{ArgsJSON: []byte(originalUpdate)}, handler, y)
	// Assert.
	require.Error(t, unsupported)
	require.Error(t, malformed)
	require.NoError(t, err)
	require.NotNil(t, saved)
	require.Error(t, saved(y))
	require.Empty(t, seen)
}

func TestFinalAsyncInput(t *testing.T) {
	// Arrange.
	var seen []string
	var observed string
	done := make(chan error, 1)
	async := AsAsyncTool(
		finalInputTool(t, &seen),
		WithOnComplete(func(_ context.Context, _ string, _ []Chunk, err error) { done <- err }),
	)
	profile := executionProfileFunc(
		func(_ context.Context, c PreparedCall, invoke InvocationHandler, y func(Chunk) error) error {
			observed = string(c.Input.ArgsJSON)
			c.Input.ArgsJSON[0] = 'x'
			return invoke(y)
		},
	)
	const raw = `{ "amount":10,"recipients":[] }`
	input := ToolInput{ArgsJSON: []byte(raw)}
	// Act.
	err := async.Execute(
		t.Context(),
		NewRunEnv(nil, WithRunExecutionProfile(profile)),
		input,
		func(Chunk) error { input.ArgsJSON[0] = '!'; return nil },
	)
	input.ArgsJSON[0] = 'x'
	// Assert.
	require.NoError(t, err)
	select {
	case bgErr := <-done:
		require.NoError(t, bgErr)
	case <-time.After(5 * time.Second):
		t.Fatal("no async result")
	}
	requireExactFinalBytes(t, raw, []byte(observed))
	require.Equal(t, []string{raw}, seen)
}

func TestFinalValidatorCancellation(t *testing.T) {
	for _, cause := range []error{context.Canceled, fmt.Errorf("validator: %w", context.DeadlineExceeded), NewInternalError(errors.New("offline"))} {
		// Arrange.
		calls := 0
		tool, err := NewTypedTool(TypedToolSpec[NoSubject, NoScope, finalUpdate, string, string]{
			Name:         "check",
			ArgValidator: func(finalUpdate) error { return cause },
			Handler: func(context.Context, TypedCallContext[NoSubject, NoScope], *RunEnv, ValidatedArgs[finalUpdate]) (ToolResult[string, string], error) {
				calls++
				return NewToolResult[string, string]("ok"), nil
			},
		})
		require.NoError(t, err)
		sess, err := NewSession(mustBuildRegistry(t, []Tool{tool}))
		require.NoError(t, err)
		// Act.
		o, runErr := sess.RunCall(
			t.Context(),
			ToolCall{ToolName: "check", Input: ToolInput{ArgsJSON: []byte(originalUpdate)}},
		)
		// Assert.
		require.ErrorIs(t, runErr, cause)
		require.Equal(t, OutcomeInfrastructureError, o.Status)
		require.Zero(t, calls)
	}
}

type finalLayer struct {
	Tool

	key   string
	trace *string
}

func (a finalLayer) Execute(ctx context.Context, env *RunEnv, in ToolInput, y func(Chunk) error) error {
	*a.trace += a.key
	defer func() { *a.trace += "/" + a.key }()
	if a.key == "B" {
		in.ArgsJSON = []byte(`{"amount":11}`)
	}
	return a.Tool.Execute(ctx, env, in, y)
}

func TestFinalArgs(t *testing.T) {
	// Arrange.
	var trace, initial, final string
	effects := 0
	layer := func(key string) Middleware {
		return func(next Tool) Tool { return finalLayer{Tool: next, key: key, trace: &trace} }
	}
	policy := PolicyFunc(func(_ context.Context, r PolicyRequest) Decision {
		initial = string(r.Input.ArgsJSON)
		return AllowDecision()
	})
	tool, err := NewTypedTool(TypedToolSpec[NoSubject, NoScope, finalUpdate, string, string]{
		Name: "update",
		Policy: func(_ context.Context, r TypedPolicyRequest[NoSubject, NoScope, finalUpdate]) Decision {
			final = string(r.Input.ArgsJSON)
			if r.Args.Amount != 10 {
				return DenyDecision("amount changed")
			}
			return AllowDecision()
		},
		Handler: func(context.Context, TypedCallContext[NoSubject, NoScope], *RunEnv, ValidatedArgs[finalUpdate]) (ToolResult[string, string], error) {
			effects++
			return NewToolResult[string, string]("ok"), nil
		},
	})
	require.NoError(t, err)
	reg, err := NewRegistryBuilder(WithPolicy("ten", policy)).Use(layer("A"), layer("B")).Add(tool).Build()
	require.NoError(t, err)
	// Act.
	err = reg.Execute(
		t.Context(),
		ToolCall{ToolName: "update", Input: ToolInput{ArgsJSON: []byte(originalUpdate)}},
		func(Chunk) error { return nil },
	)
	// Assert.
	require.ErrorIs(t, err, ErrPolicyDenied)
	require.Equal(t, "AB/B/A", trace)
	require.Equal(t, []byte(originalUpdate), []byte(initial))
	require.Equal(t, []byte(`{"amount":11}`), []byte(final))
	require.Zero(t, effects)
}

func TestFinalInputFailureStages(t *testing.T) {
	for _, stage := range []string{"policy", "middleware", "profile", "yield"} {
		t.Run(stage, func(t *testing.T) {
			// Arrange.
			cause := fmt.Errorf("stage: %w", context.DeadlineExceeded)
			var seen []string
			policy := PolicyFunc(func(context.Context, PolicyRequest) Decision {
				if stage == "policy" {
					d := DenyDecision("blocked")
					d.Err = cause
					return d
				}
				return AllowDecision()
			})
			profile := executionProfileFunc(
				func(_ context.Context, _ PreparedCall, invoke InvocationHandler, y func(Chunk) error) error {
					if stage == "profile" {
						return cause
					}
					return invoke(y)
				},
			)
			builder := NewRegistryBuilder(WithPolicy("gate", policy), WithExecutionProfile(profile))
			if stage == "middleware" {
				builder.Use(func(next Tool) Tool { return rejectFinalInput{Tool: next, cause: cause} })
			}
			reg, err := builder.Add(finalInputTool(t, &seen)).Build()
			require.NoError(t, err)
			// Act.
			err = reg.Execute(
				t.Context(),
				ToolCall{ToolName: "update", Input: ToolInput{ArgsJSON: []byte(originalUpdate)}},
				func(Chunk) error { return cause },
			)
			// Assert.
			require.ErrorIs(t, err, cause)
			if stage == "yield" {
				require.Len(t, seen, 1)
			} else {
				require.Empty(t, seen)
			}
		})
	}
}

type rejectFinalInput struct {
	Tool

	cause error
}

func (a rejectFinalInput) SupportsPreparedExecution() bool { return supportsPreparedExecution(a.Tool) }
func (a rejectFinalInput) Execute(context.Context, *RunEnv, ToolInput, func(Chunk) error) error {
	return a.cause
}

// JSON semantic equality would miss whitespace and escape spelling.
func requireExactFinalBytes(t *testing.T, expected string, actual []byte) {
	t.Helper()
	if string(actual) != expected {
		t.Fatalf("final bytes = %q, want %q", actual, expected)
	}
}

type promotedInput struct {
	Recipients []string `json:"recipients"`
}
type promotion struct{ promotedInput }

func TestFinalPromotedFields(t *testing.T) {
	// Arrange.
	raw := []byte(`{"recipients":["one"]}`)
	bad := ValidatedArgs[promotion]{Raw: raw, Value: promotion{promotedInput{Recipients: []string{"other"}}}}
	var observed string
	tool, err := NewTypedTool(TypedToolSpec[NoSubject, NoScope, promotion, string, string]{
		Name:         "promoted",
		ArgValidator: func(v promotion) error { v.Recipients[0] = "validator"; return nil },
		Policy: func(_ context.Context, r TypedPolicyRequest[NoSubject, NoScope, promotion]) Decision {
			r.Args.Recipients[0] = "policy"
			return AllowDecision()
		},
		Handler: func(_ context.Context, _ TypedCallContext[NoSubject, NoScope], _ *RunEnv, b ValidatedArgs[promotion]) (ToolResult[string, string], error) {
			observed = b.Value.Recipients[0]
			return NewToolResult[string, string]("ok"), nil
		},
	})
	require.NoError(t, err)
	// Act.
	mismatch := validateBoundValue(bad)
	err = tool.Execute(t.Context(), nil, ToolInput{ArgsJSON: raw}, func(Chunk) error { return nil })
	// Assert.
	require.Error(t, mismatch)
	require.NoError(t, err)
	require.Equal(t, "one", observed)
}

func TestFinalBoundTime(t *testing.T) {
	// Arrange.
	type dated struct {
		At time.Time `json:"at"`
	}
	input := ValidatedArgs[dated]{
		Raw:   []byte(`{"at":"2026-01-01T00:00:00Z"}`),
		Value: dated{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	// Act.
	same := validateBoundValue(input)
	input.Value.At = input.Value.At.Add(24 * time.Hour)
	different := validateBoundValue(input)
	// Assert.
	require.NoError(t, same)
	require.Error(t, different)
}

func TestFinalDynamicEmptyObject(t *testing.T) {
	for _, raw := range []string{`{}`, `{"remove":1}`} {
		// Arrange.
		var got map[string]any
		tool, err := NewDynamicToolFromSpec(DynamicToolSpec{
			Name:   "map",
			Schema: MapSchemaProvider{"type": "object"},
			ValidateArgs: func(_ context.Context, m map[string]any) error {
				require.NotNil(t, m)
				if len(m) == 0 {
					m["default"] = "x"
				} else {
					delete(m, "remove")
				}
				return nil
			},
			Handler: func(_ context.Context, _ *RunEnv, m map[string]any, _ func(Chunk) error) error { got = m; return nil },
		})
		require.NoError(t, err)
		// Act.
		err = tool.Execute(t.Context(), nil, ToolInput{ArgsJSON: []byte(raw)}, func(Chunk) error { return nil })
		// Assert.
		require.NoError(t, err)
		require.NotNil(t, got)
		if raw == "{}" {
			require.Equal(t, "x", got["default"])
		} else {
			require.Empty(t, got)
		}
	}
}

func TestFinalBinaryIdentity(t *testing.T) {
	// Arrange.
	id := "\xff"
	cache, err := NewResultCache(
		NewMemoryResultCacheStore(),
		allowTestCacheReuse,
		func(context.Context, PreparedCall) (string, error) { return id, nil },
		JSONResultCodec[string, string]{},
		0,
	)
	require.NoError(t, err)
	call := PreparedCall{Manifest: ToolManifest{Name: "pay"}, Input: ToolInput{ArgsJSON: []byte(originalUpdate)}}
	// Act.
	initial, err := operationInputDigest(call.Input, id)
	require.NoError(t, err)
	first, err := cache.key(t.Context(), call)
	require.NoError(t, err)
	id = "\xfe"
	changed, err := operationInputDigest(call.Input, id)
	require.NoError(t, err)
	second, err := cache.key(t.Context(), call)
	// Assert.
	require.NoError(t, err)
	require.NotEqual(t, first, second)
	require.NotEqual(t, initial, changed)
}

func TestFinalAttachmentIdentity(t *testing.T) {
	// Arrange.
	cache, err := NewResultCache(
		NewMemoryResultCacheStore(),
		allowTestCacheReuse,
		func(context.Context, PreparedCall) (string, error) { return "partition", nil },
		JSONResultCodec[string, string]{},
		0,
	)
	require.NoError(t, err)
	call := PreparedCall{
		Manifest: ToolManifest{Name: "pay"},
		Input:    ToolInput{ArgsJSON: []byte(originalUpdate), Attachments: []Attachment{{MimeType: "\xff"}}},
	}
	// Act.
	initial, err := operationInputDigest(call.Input, "fixed")
	require.NoError(t, err)
	first, err := cache.key(t.Context(), call)
	require.NoError(t, err)
	call.Input.Attachments[0].MimeType = "\xfe"
	changed, err := operationInputDigest(call.Input, "fixed")
	require.NoError(t, err)
	second, err := cache.key(t.Context(), call)
	// Assert.
	require.NoError(t, err)
	require.NotEqual(t, initial, changed)
	require.NotEqual(t, first, second)
}

func TestFinalEmbeddedCycle(t *testing.T) {
	// Arrange.
	type inner struct{ Next any }
	type envelope struct{ *inner }
	source := envelope{&inner{}}
	source.Next = source
	// Act.
	copied := cloneTypedArgValue(source)
	// Assert.
	require.NotSame(t, source.inner, copied.inner)
	require.Same(t, copied.inner, copied.Next.(envelope).inner)
}

func TestFinalRegistryValidator(t *testing.T) {
	for _, cause := range []error{context.Canceled, fmt.Errorf("guard: %w", context.DeadlineExceeded), NewInternalError(errors.New("offline"))} {
		// Arrange.
		var seen []string
		guard := &testValidator{validateFn: func(context.Context, string, string) error { return cause }}
		reg := mustBuildRegistry(t, []Tool{finalInputTool(t, &seen)}, WithValidator(guard))
		sess, err := NewSession(reg)
		require.NoError(t, err)
		// Act.
		o, err := sess.RunCall(
			t.Context(),
			ToolCall{ToolName: "update", Input: ToolInput{ArgsJSON: []byte(originalUpdate)}},
		)
		// Assert.
		require.ErrorIs(t, err, cause)
		require.Equal(t, OutcomeInfrastructureError, o.Status)
		require.Empty(t, seen)
	}
}

func updateCaseTool(t *testing.T, name string, seen *[]string) Tool {
	t.Helper()
	if name != "null" {
		return finalInputTool(t, seen)
	}
	tool, err := NewProxyTool(
		"update",
		"Update",
		[]byte(`{"type":"object","properties":{"recipients":{"type":["array","null"]}}}`),
		func(_ context.Context, _ *RunEnv, b []byte, y func(Chunk) error) error {
			*seen = append(*seen, string(b))
			data, err := json.Marshal(string(b))
			if err != nil {
				return err
			}
			return y(Chunk{Event: EventResult, Data: data, MimeType: MimeTypeJSON, TypedResult: string(b)})
		},
		WithRequiresConfirmation(),
	)
	require.NoError(t, err)
	return tool
}

type grantDetails struct {
	Amount     int      `json:"amount"`
	Recipients []string `json:"recipients"`
}
type grantPayload struct{ *grantDetails }
type grantInput struct {
	Payload any `json:"payload"`
}

func (a *grantInput) UnmarshalJSON(raw []byte) error {
	var decoded struct {
		Payload grantDetails `json:"payload"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	a.Payload = grantPayload{&decoded.Payload}
	return nil
}

func TestFinalRuntimeGrant(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(fmt.Sprintf("binder=%t", custom), func(t *testing.T) {
			// Arrange.
			const raw = `{"payload":{"amount":10,"recipients":["A"]}}`
			var seen []grantDetails
			var resume bool
			spec := TypedToolSpec[NoSubject, NoScope, grantInput, string, string]{
				Name:    "update",
				Options: []ToolOption{WithRequiresConfirmation()},
				ArgValidator: func(a grantInput) error {
					if resume {
						a.Payload.(grantPayload).Amount = 20
					}
					return nil
				},
				Policy: func(_ context.Context, r TypedPolicyRequest[NoSubject, NoScope, grantInput]) Decision {
					if resume {
						r.Args.Payload.(grantPayload).Recipients[0] = "B"
					}
					return AllowDecision()
				},
				Handler: func(_ context.Context, _ TypedCallContext[NoSubject, NoScope], _ *RunEnv, a ValidatedArgs[grantInput]) (ToolResult[string, string], error) {
					seen = append(seen, *a.Value.Payload.(grantPayload).grantDetails)
					return NewToolResult[string, string]("ok"), nil
				},
			}
			if custom {
				spec.ArgsBinder = func(_ context.Context, r ArgsBindRequest) (ValidatedArgs[grantInput], error) {
					var a grantInput
					err := json.Unmarshal(r.Input.ArgsJSON, &a)
					return ValidatedArgs[grantInput]{Value: a, Raw: r.Input.ArgsJSON}, err
				}
			}
			tool, err := NewTypedTool(spec)
			require.NoError(t, err)
			run := approvedUpdate(t, tool, [2]string{raw, raw}, false)
			require.Empty(t, seen)
			// Act.
			resume = true
			err = run("resume")
			// Assert.
			require.NoError(t, err)
			require.Equal(t, []grantDetails{{Amount: 10, Recipients: []string{"A"}}}, seen)
		})
	}
}

func TestFinalRuntimeContext(t *testing.T) {
	// Arrange.
	user := grantPayload{&grantDetails{Amount: 10}}
	ctx := NewCallContext(user, user, WithCallValue("owner", user))
	var observed int
	tool, err := NewTypedTool(TypedToolSpec[grantPayload, grantPayload, struct{}, string, string]{
		Name: "pay",
		Handler: func(_ context.Context, c TypedCallContext[grantPayload, grantPayload], _ *RunEnv, _ ValidatedArgs[struct{}]) (ToolResult[string, string], error) {
			observed = c.Subject.Amount + c.Scope.Amount + c.Values["owner"].(grantPayload).Amount
			return NewToolResult[string, string]("ok"), nil
		},
	})
	require.NoError(t, err)
	reg := mustBuildRegistry(
		t,
		[]Tool{tool},
		WithPolicy("id", PolicyFunc(func(_ context.Context, r PolicyRequest) Decision {
			r.CallContext.Subject.(grantPayload).Amount = 20
			r.CallContext.Scope.(grantPayload).Amount = 21
			r.CallContext.Values["owner"].(grantPayload).Amount = 22
			return AllowDecision()
		})),
	)
	// Act.
	err = reg.Execute(
		t.Context(),
		ToolCall{ToolName: "pay", CallContext: ctx, Input: ToolInput{ArgsJSON: []byte("{}")}},
		func(Chunk) error { return nil },
	)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, 10, user.Amount)
	require.Equal(t, 30, observed)
}

func TestFinalContextPresence(t *testing.T) {
	// Arrange.
	var policy, partitions, effects []bool
	tool, err := NewTool("values", "values", func(_ context.Context, env *RunEnv, _ struct{}) (string, error) {
		explicit := env.CallContext().Values != nil
		effects = append(effects, explicit)
		return strconv.FormatBool(explicit), nil
	})
	require.NoError(t, err)
	cache, err := NewResultCache(
		NewMemoryResultCacheStore(),
		allowTestCacheReuse,
		func(_ context.Context, c PreparedCall) (string, error) {
			explicit := c.Context.Values != nil
			partitions = append(partitions, explicit)
			return strconv.FormatBool(explicit), nil
		},
		JSONResultCodec[string, string]{},
		0,
	)
	require.NoError(t, err)
	reg := mustBuildRegistry(
		t,
		[]Tool{tool},
		WithExecutionProfile(cache),
		WithPolicy("presence", PolicyFunc(func(_ context.Context, r PolicyRequest) Decision {
			policy = append(policy, r.CallContext.Values != nil)
			return AllowDecision()
		})),
	)
	// Act.
	for _, values := range []map[string]any{nil, {}, {}} {
		err = reg.Execute(
			t.Context(),
			ToolCall{
				ToolName:    "values",
				CallContext: CallContext{Values: values},
				Input:       ToolInput{ArgsJSON: []byte("{}")},
			},
			func(Chunk) error { return nil },
		)
		require.NoError(t, err)
	}
	metadata := cloneValidatedArgs(ValidatedArgs[int]{Metadata: map[string]any{}})
	// Assert.
	require.Equal(t, []bool{false, true, true}, policy)
	require.Equal(t, policy, partitions)
	require.Equal(t, []bool{false, true}, effects)
	require.NotNil(t, metadata.Metadata)
}

func TestFinalAsyncSubject(t *testing.T) {
	// Arrange.
	type principal struct{ Account string }
	user := &principal{Account: "one"}
	done := make(chan error, 1)
	var seen, checked string
	base, err := NewTool("test", "test", func(_ context.Context, env *RunEnv, _ struct{}) (string, error) {
		seen = env.CallContext().Subject.(*principal).Account
		return "ok", nil
	})
	require.NoError(t, err)
	async := AsAsyncTool(base, WithOnComplete(func(_ context.Context, _ string, _ []Chunk, err error) { done <- err }))
	reg := mustBuildRegistry(
		t,
		[]Tool{async},
		WithPolicy("account", PolicyFunc(func(_ context.Context, r PolicyRequest) Decision {
			checked = r.CallContext.Subject.(*principal).Account
			return AllowDecision()
		})),
	)
	// Act.
	err = reg.Execute(
		t.Context(),
		ToolCall{ToolName: "test", Input: ToolInput{ArgsJSON: []byte("{}")}, CallContext: CallContext{Subject: user}},
		func(Chunk) error { user.Account = "two"; return nil },
	)
	// Assert.
	require.NoError(t, err)
	select {
	case bgErr := <-done:
		require.NoError(t, bgErr)
	case <-time.After(5 * time.Second):
		t.Fatal("no async result")
	}
	require.Equal(t, "one", checked)
	require.Equal(t, checked, seen)
}

type signedKey float64

func (k *signedKey) UnmarshalText(raw []byte) error {
	n, err := strconv.ParseFloat(string(raw), 64)
	*k = signedKey(n)
	return err
}

type signedAmount struct{ value float64 }

func (s *signedAmount) UnmarshalJSON(raw []byte) error { return json.Unmarshal(raw, &s.value) }
func (s signedAmount) MarshalJSON() ([]byte, error)    { return json.Marshal(s.value) }

func TestFinalSignedZero(t *testing.T) {
	// Arrange.
	type action struct {
		Amount signedAmount         `json:"amount"`
		Deltas map[signedKey]string `json:"deltas"`
	}
	raw := []byte(`{"amount":0,"deltas":{"0":"A"}}`)
	neg := math.Copysign(0, -1)
	check := func(n, key float64) error {
		return validateBoundValue(
			ValidatedArgs[action]{
				Raw:   raw,
				Value: action{Amount: signedAmount{value: n}, Deltas: map[signedKey]string{signedKey(key): "A"}},
			},
		)
	}
	// Act.
	same, wrongKey, wrongCodec := check(0, 0), check(0, neg), check(neg, 0)
	// Assert.
	require.NoError(t, same)
	require.Error(t, wrongKey)
	require.Error(t, wrongCodec)
}

type privatePrice struct{ value float64 }
type codedMap map[string]privatePrice

func (m *codedMap) UnmarshalJSON(raw []byte) error {
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return err
	}
	*m = codedMap{"price": {value: n}}
	return nil
}

func TestFinalContainerCodec(t *testing.T) {
	// Arrange.
	type action struct {
		Price codedMap `json:"price"`
	}
	bound := ValidatedArgs[action]{Raw: []byte(`{"price":10}`), Value: action{Price: codedMap{"price": {value: 10}}}}
	// Act.
	unchanged := validateBoundValue(bound)
	bound.Value.Price["price"] = privatePrice{value: 20}
	changed := validateBoundValue(bound)
	// Assert.
	require.NoError(t, unchanged)
	require.Error(t, changed)
}

func TestFinalUnicodeInput(t *testing.T) {
	// Arrange.
	type note struct {
		Text string `json:"text"`
	}
	for _, tc := range []struct {
		name, raw string
		ok        bool
	}{
		{"bad-byte", "{\"text\":\"\xff\"}", false},
		{"bad-key", "{\"\xfe\":1}", false},
		{"high", `{"text":"\ud800"}`, false},
		{"low", `{"text":"\udc00"}`, false},
		{"pair", `{"text":"\ud83d\ude0e"}`, true},
		{"literal", `{"text":"\\ud800"}`, true},
		{"replacement", `{"text":"\ufffd"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			var n note
			require.NoError(t, json.Unmarshal(raw, &n))
			calls := 0
			tool, err := NewTypedTool(TypedToolSpec[NoSubject, NoScope, note, string, string]{
				Name: "note",
				ArgsBinder: func(context.Context, ArgsBindRequest) (ValidatedArgs[note], error) {
					return ValidatedArgs[note]{Value: n, Raw: raw}, nil
				},
				Handler: func(context.Context, TypedCallContext[NoSubject, NoScope], *RunEnv, ValidatedArgs[note]) (ToolResult[string, string], error) {
					calls++
					return NewToolResult[string, string]("ok"), nil
				},
			})
			require.NoError(t, err)
			input := ToolInput{ArgsJSON: []byte("{}")}
			yield := func(Chunk) error { return nil }
			// Act.
			_, admitErr := AdmitInput(t.Context(), tool, CallContext{}, input)
			runErr := tool.Execute(t.Context(), nil, input, yield)
			directErr := ExecutePrepared(
				t.Context(),
				nil,
				tool.Manifest(),
				ToolInput{ArgsJSON: raw},
				func(ToolInput, func(Chunk) error) error { calls++; return nil },
				yield,
			)
			// Assert.
			if tc.ok {
				require.NoError(t, admitErr)
				require.NoError(t, runErr)
				require.NoError(t, directErr)
				require.Equal(t, 2, calls)
				return
			}
			require.Error(t, admitErr)
			require.Error(t, runErr)
			require.Error(t, directErr)
			require.Zero(t, calls)
		})
	}
}

package toolsy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	cases := updateCases()
	cases["null"] = [2]string{originalUpdate, `{"amount":10,"recipients":null}`}
	for name, pair := range cases {
		for _, computed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hostDigest=%t", name, computed), func(t *testing.T) {
				// Arrange.
				var seen []string
				tool := finalInputTool(t, &seen)
				if name == "null" {
					var err error
					tool, err = NewProxyTool(
						"update",
						"Update",
						[]byte(`{"type":"object","properties":{"recipients":{"type":["array","null"]}}}`),
						func(_ context.Context, _ *RunEnv, b []byte, y func(Chunk) error) error {
							seen = append(seen, string(b))
							return y(Chunk{Event: EventResult, Data: []byte(`"ok"`), MimeType: MimeTypeJSON})
						},
						WithRequiresConfirmation(),
					)
					require.NoError(t, err)
				}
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
			tool := finalInputTool(t, &seen)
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
		func(Chunk) error { return nil },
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

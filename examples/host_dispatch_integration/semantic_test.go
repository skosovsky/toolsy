//go:build integration

package integration_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skosovsky/flowy"
	"github.com/skosovsky/guardy"
	"github.com/skosovsky/prompty"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/examples/host_dispatch/recipe"
	integration "github.com/skosovsky/toolsy/examples/host_dispatch_integration"
)

type subject struct {
	ID      string
	Allowed bool
}
type scope struct{ ID string }
type activity struct{ Identity string }
type args struct {
	ID     int64       `json:"id"`
	Amount json.Number `json:"amount"`
	Label  *string     `json:"label,omitempty"`
}
type request = recipe.Request[subject, scope, activity]
type dispatcher = recipe.Dispatcher[subject, scope, activity]

func setup(
	t *testing.T,
	store toolsy.OperationStore,
	calls *atomic.Int32,
	approval bool,
) (*dispatcher, *toolsy.RegistryView) {
	t.Helper()
	p, err := recipe.Profile[subject, scope, activity](
		store,
		toolsy.JSONResultCodec[args, string]{},
		"host",
		time.Now,
		func(s subject, c scope, a activity) (string, string, string, error) {
			return s.ID, c.ID, a.Identity, nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	schemas := toolsy.NewSchemaRegistry()
	schemas.RegisterType(json.Number(""), "number", "")
	options := []toolsy.ToolOption{
		toolsy.WithSchemaRegistry(schemas),
		toolsy.WithCompletionPolicy(toolsy.CompletionContinue),
	}
	if approval {
		options = append(options, toolsy.WithRequiresConfirmation())
	}
	tool, err := toolsy.NewTypedTool(toolsy.TypedToolSpec[subject, scope, args, args, string]{
		Name:        "write",
		Description: "Exact typed write",
		Options:     options,
		Policy: func(_ context.Context, r toolsy.TypedPolicyRequest[subject, scope, args]) toolsy.Decision {
			if !r.Context.Subject.Allowed {
				return toolsy.DenyDecision("not authorized")
			}
			return toolsy.AllowDecision()
		},
		Handler: func(_ context.Context, _ toolsy.TypedCallContext[subject, scope], _ *toolsy.RunEnv, a toolsy.ValidatedArgs[args]) (toolsy.ToolResult[args, string], error) {
			calls.Add(1)
			return toolsy.NewToolResult[args, string](a.Value), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	reg, err := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(p)).Add(tool).Build()
	if err != nil {
		t.Fatal(err)
	}
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: []string{"write"}, Reason: "consumer", Owner: "host"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := recipe.New[subject, scope, activity](view, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d, view
}

func hostRequest() (request, error) {
	id := rand.Text()
	return request{
		OperationID:           fmt.Sprintf("intent-%s", id),
		AttemptID:             fmt.Sprintf("attempt-%s", id),
		ActivityIdentity:      activity{Identity: fmt.Sprintf("activity-%s", id)},
		Subject:               subject{ID: "user", Allowed: true},
		Scope:                 scope{ID: "tenant"},
		PolicyFingerprint:     "acl",
		DependencyFingerprint: "target",
	}, nil
}

type model struct{ parts []prompty.ContentPart }

func (m model) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	return prompty.NewResponse(m.parts), nil
}
func (model) ExecuteStream(context.Context, *prompty.PromptExecution, prompty.StreamMode) *prompty.Stream {
	panic("not used")
}

//nolint:gocognit // Keep native correlation and exact-number assertions in the same end-to-end fixture.
func TestIntegrationRealNativeCallsSourceSchemaAndExactNumbers(t *testing.T) {
	// Arrange: real prompt schema/scope and typed prepared tools; only provider is offline.
	ctx := context.Background()
	var calls atomic.Int32
	d, _ := setup(t, toolsy.NewMemoryOperationStore(), &calls, false)
	manifests, err := d.Manifests()
	if err != nil {
		t.Fatal(err)
	}
	exec, err := integration.Prompt(manifests)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"id":9007199254740993,"amount":0.12345678901234567890123456789,"label":null}`
	m := model{
		parts: []prompty.ContentPart{
			prompty.ToolCallPart{ID: "native-A", Name: "write", Args: raw},
			prompty.ToolCallPart{ID: "native-B", Name: "write", Args: raw},
		},
	}
	// Act: host is the only tool execution owner.
	if err = prompty.ValidateExecutionToolScope(exec); err != nil {
		t.Fatal(err)
	}
	response, err := m.Execute(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	requests, err := integration.Requests(ctx, exec, response, hostRequest)
	if err != nil {
		t.Fatal(err)
	}
	results, err := d.Dispatch(ctx, requests, false)
	// Assert.
	if err != nil || len(results) != 2 || calls.Load() != 2 {
		t.Fatalf("results=%+v calls=%d err=%v", results, calls.Load(), err)
	}
	source, _ := manifests.Manifest("write")
	sourceJSON, err := json.Marshal(source.Parameters)
	if err != nil {
		t.Fatal(err)
	}
	if string(exec.Tools[0].Parameters) != string(sourceJSON) {
		t.Fatal("schema reinferred")
	}
	for i, result := range results {
		if result.Model == nil {
			t.Fatalf("no model result: %+v", result)
		}
		part, err := integration.ModelPart(result.Model)
		if err != nil {
			t.Fatal(err)
		}
		if part.ToolCallID != requests[i].CallID || part.IsError {
			t.Fatalf("%+v", part)
		}
		var actual args
		if err := json.Unmarshal(result.Model.Value, &actual); err != nil {
			t.Fatal(err)
		}
		if actual.ID != 9007199254740993 || actual.Amount.String() != "0.12345678901234567890123456789" ||
			actual.Label != nil {
			t.Fatalf("%+v", actual)
		}
	}
}
func TestIntegrationRealApprovalBarrierAndResume(t *testing.T) {
	// Arrange.
	ctx := context.Background()
	store := toolsy.NewMemoryOperationStore()
	var calls atomic.Int32
	d, _ := setup(t, store, &calls, true)
	manifests, err := d.Manifests()
	if err != nil {
		t.Fatal(err)
	}
	exec, err := integration.Prompt(manifests)
	if err != nil {
		t.Fatal(err)
	}
	response := prompty.NewResponse(
		[]prompty.ContentPart{
			prompty.ToolCallPart{ID: "first", Name: "write", Args: `{"id":1,"amount":1}`},
			prompty.ToolCallPart{ID: "second", Name: "write", Args: `{"id":1,"amount":1}`},
		},
	)
	requests, err := integration.Requests(ctx, exec, response, hostRequest)
	if err != nil {
		t.Fatal(err)
	}
	// Act.
	results, err := d.Dispatch(ctx, requests, false)
	if err != nil {
		t.Fatal(err)
	}
	var pending *toolsy.PendingApprovalError
	if !errors.As(results[0].Err, &pending) {
		t.Fatal(results)
	}
	if calls.Load() != 0 || len(results) != 1 || pending.Challenge.Binding.OperationID != requests[0].OperationID {
		t.Fatal("approval barrier failed")
	}
	forged := requests[0]
	token, err := json.Marshal(flowy.ResumeToken{ThreadID: "run", SnapshotRevision: 4})
	if err != nil {
		t.Fatal(err)
	}
	forged.GrantID = string(token)
	forged.AttemptID = "unauthenticated-resume"
	denied, e := d.OneShot(ctx, forged)
	if e != nil || denied.Decision == "continue" || denied.Model != nil || calls.Load() != 0 {
		t.Fatalf("untrusted grant: %+v %v", denied, e)
	}
	now := time.Now()
	if err = store.PutGrant(
		ctx,
		toolsy.ApprovalGrant{
			ID:        "authenticated-grant",
			Issuer:    "host",
			Binding:   pending.Challenge.Binding,
			IssuedAt:  now,
			ExpiresAt: now.Add(time.Minute),
		},
	); err != nil {
		t.Fatal(err)
	}
	r := requests[0]
	r.GrantID = "authenticated-grant"

	r.AttemptID = "resume-attempt"
	resumed, err := d.OneShot(ctx, r)
	// Assert.
	if err != nil || len(results) != 1 || results[0].Decision != "approval" || resumed.Decision != "continue" ||
		resumed.Model == nil ||
		resumed.Model.CallID != "first" ||
		calls.Load() != 1 {
		t.Fatalf("results=%+v resumed=%+v err=%v", results, resumed, err)
	}
}

func TestIntegrationRealGuardDecisionsAndNoAutomaticRetry(t *testing.T) {
	// Arrange: canonical decisions preserve separate host paths.
	cases := []struct {
		report *guardy.Report
		want   string
	}{
		{&guardy.Report{Action: guardy.ActionPass}, "continue"},
		{&guardy.Report{Action: guardy.ActionBlock, Reason: "SECRET"}, "deny"},
		{&guardy.Report{Action: guardy.ActionRetry, Retryable: true, Feedback: "SECRET"}, "correction"},
		{&guardy.Report{Action: guardy.ActionPass, Disposition: guardy.DispositionSystemFault}, "fault"},
	}
	for _, tc := range cases {
		// Act.
		actual := integration.GuardDecision(guardy.DecisionFromReport(tc.report))
		// Assert: mapping itself never invokes dispatch or leaks report text.
		if actual != tc.want || strings.Contains(actual, "SECRET") {
			t.Fatalf("%s want %s", actual, tc.want)
		}
	}
}

type state struct {
	CallID, OperationID, ActivityID string
	Result                          []byte
}

func TestIntegrationAdmission(t *testing.T) {
	// Arrange. Use the actual manifest to admit every call before allocating intents.
	var effects, issued atomic.Int32
	d, _ := setup(t, toolsy.NewMemoryOperationStore(), &effects, false)
	manifests, err := d.Manifests()
	if err != nil {
		t.Fatal(err)
	}
	exec, err := integration.Prompt(manifests)
	if err != nil {
		t.Fatal(err)
	}
	first := prompty.ToolCallPart{ID: "first", Name: "write", Args: `{"id":1,"amount":1}`}
	for _, scenario := range []string{"bad", "incomplete", "refusal", "state", "duplicate", "empty", "cancel"} {
		second := prompty.ToolCallPart{ID: "next", Name: first.Name, Args: first.Args}
		ctx, cancel := context.WithCancel(t.Context())
		response := &prompty.Response{Outcome: prompty.OutcomeToolCalls}
		switch scenario {
		case "bad":
			second.Args = `{"id":"bad","amount":1}`
		case "incomplete":
			response.Outcome = prompty.OutcomeIncomplete
		case "refusal":
			response.Outcome = prompty.OutcomeRefusal
		case "state":
			response.ContinuationUnavailable = true
		case "duplicate":
			second.ID = first.ID
		case "empty":
			second.ID = ""
		case "cancel":
			cancel()
		}
		response.Content = []prompty.ContentPart{first, second}
		// Act.
		batch, e := integration.Requests(
			ctx,
			exec,
			response,
			func() (request, error) { issued.Add(1); return hostRequest() },
		)
		cancel()
		// Assert.
		if e == nil || len(batch) != 0 || issued.Load() != 0 || effects.Load() != 0 {
			t.Fatalf("%s: admission err=%v issued=%d effects=%d", scenario, e, issued.Load(), effects.Load())
		}
	}
}

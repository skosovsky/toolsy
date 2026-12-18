//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/skosovsky/prompty"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/adapters/execution/filejournal"
	"github.com/skosovsky/toolsy/examples/host_dispatch/recipe"
	integration "github.com/skosovsky/toolsy/examples/host_dispatch_integration"
)

func TestIntegrationDocument(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	service := &business{}
	d := service.open(t, toolsy.NewMemoryOperationStore(), "directory", "calculate")
	// Act. A missing line cannot authorize a calculation.
	lookup := runTurn(
		t,
		d,
		[]prompty.ContentPart{
			prompty.TextPart{Text: "RAW-MARKER"},
			prompty.ToolCallPart{ID: "directory-id", Name: "directory", Args: `{"key":"vendor"}`},
		},
	)
	wire, e := prompty.MarshalExecution(
		&prompty.PromptExecution{Messages: lookup.history},
		prompty.WirePolicy{State: prompty.StatePreserve},
	)
	if e != nil {
		t.Fatal(e)
	}
	data, e := json.Marshal(wire)
	if e != nil || bytes.Contains(data, []byte("RAW-MARKER")) {
		t.Fatal("unsafe continuation", e)
	}
	invoice := extractInvoice(t, lookup)
	if invoice.Vendor != "directory-42" || invoice.Amount != 22000 || service.reads != 1 || service.calculations != 0 {
		t.Fatal(invoice)
	}
	if _, err := service.calculate(ctx, d); !errors.Is(err, errMissingRow) || service.calculations != 0 {
		t.Fatal(err)
	}
	for _, input := range []clarification{{"2026-09", true}, {"2026-10", false}} {
		if _, err := service.correct(ctx, d, input); err == nil || service.calculations != 0 {
			t.Fatal(input)
		}
	}
	a, err := service.correct(ctx, d, clarification{"2026-10", true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := service.correct(ctx, d, clarification{"2026-10", true})
	// Assert.
	if err != nil || !validReplay(b) || a.Model == nil || string(a.Model.Value) != string(b.Model.Value) ||
		service.calculations != 1 ||
		service.version != "wages:oct:r3" {
		t.Fatal(a, b, err)
	}
	var calculation receipt
	if err = json.Unmarshal(
		b.Model.Value,
		&calculation,
	); err != nil || calculation.Amount != -2000 ||
		calculation.Value != service.version {
		t.Fatal(calculation, err)
	}
	before := service.profit()
	service.scenarioRevenue += 3000
	if before != -2000 || service.profit() != before || service.forecast() != 1000 {
		t.Fatal(service)
	}
}

func TestIntegrationBooking(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "booking.json")
	store, err := filejournal.Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	service := &business{}
	d := service.open(t, store, "find_slot", "apply")
	calls := []prompty.ContentPart{
		prompty.ToolCallPart{ID: "lookup", Name: "find_slot", Args: `{"key":"clinic"}`},
		prompty.ToolCallPart{ID: "consent", Name: "apply", Args: `{"key":"slot-7"}`},
	}
	turn := runTurn(t, d, calls)
	if turn.pending == nil || turn.history != nil || service.applications != 0 || service.notifications != 0 ||
		service.reads != 1 {
		t.Fatal(turn)
	}
	now := time.Now()
	err = store.PutGrant(
		ctx,
		toolsy.ApprovalGrant{
			ID:        "consent-1",
			Issuer:    "host",
			Binding:   turn.pending.Challenge.Binding,
			IssuedAt:  now,
			ExpiresAt: now.Add(time.Minute),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	// Act. Lose the approved response. Reload requests and reopen the journal.
	turn.requests[1].GrantID = "consent-1"
	turn.requests[1].AttemptID = "authorized"
	saved := filepath.Join(filepath.Dir(path), "batch")
	if err = saveJSON(saved, turn.requests); err != nil {
		t.Fatal(err)
	}
	lost, err := d.OneShot(ctx, turn.requests[1])
	if err != nil || lost.Decision != recipe.Continue || lost.Model == nil {
		t.Fatal(lost, err)
	}
	for _, attempt := range []string{"resume-one", "resume-two", "revoked"} {
		service.resume(t, path, saved, attempt)
	}
	// Assert.
	if service.reads != 1 || service.applications != 1 || service.notifications != 1 || service.visits != 0 {
		t.Fatal(service)
	}
}

type turnState struct {
	requests []request
	pending  *toolsy.PendingApprovalError
	history  []prompty.ChatMessage
}

func runTurn(t *testing.T, d *dispatcher, parts []prompty.ContentPart) turnState {
	t.Helper()
	manifests, err := d.Manifests()
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := integration.Prompt(manifests)
	if err != nil {
		t.Fatal(err)
	}
	response := prompty.NewResponse(parts)
	requests, err := integration.Requests(t.Context(), prompt, response, hostRequest)
	if err != nil {
		t.Fatal(err)
	}
	results, err := d.Dispatch(t.Context(), requests, false)
	if err != nil {
		t.Fatal(err)
	}
	return projectTurn(t, requests, results)
}

func projectTurn(t *testing.T, requests []request, results []recipe.Result) turnState {
	t.Helper()
	turn := turnState{requests: requests}
	// This stateless fixture only persists approved call fields. Omit
	// adjacent text and provider metadata. The fixture keys are public.
	safe := make([]prompty.ContentPart, 0, len(requests))
	for _, r := range requests {
		safe = append(safe, prompty.ToolCallPart{ID: r.CallID, Name: r.Tool, Args: string(r.Args)})
	}
	assistant, err := prompty.NewResponse(safe).AssistantMessage()
	if err != nil {
		t.Fatal(err)
	}
	history := []prompty.ChatMessage{assistant}
	for i, r := range results {
		if i >= len(requests) || r.CallID != requests[i].CallID || r.OperationID != requests[i].OperationID {
			t.Fatal("mismatched request")
		}
		if r.Decision == recipe.Approval && errors.As(r.Err, &turn.pending) && i == len(results)-1 {
			return turn
		}
		if r.Err != nil || r.Outcome.ExecutionError != nil || r.Decision != recipe.Continue {
			t.Fatal(r)
		}
		part, e := integration.ModelPart(r.Model)
		if e != nil || part.ToolCallID != r.CallID || part.Name != requests[i].Tool || part.IsError {
			t.Fatal(part, e)
		}
		history = append(history, prompty.ChatMessage{Role: prompty.RoleTool, Content: []prompty.ContentPart{part}})
	}
	if len(results) != len(requests) {
		t.Fatal("incomplete batch")
	}
	if err = prompty.ValidateContinuation(history, prompty.ProfileIdentity{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	turn.history = history
	return turn
}

type business struct {
	reads, calculations, applications, notifications, visits int
	applicationID, notificationID, version                   string
	wages, revenue, scenarioRevenue                          int
	correction                                               request
}

type keyArg struct {
	Key string `json:"key"`
}
type receipt struct {
	Value  string `json:"value"`
	Notice string `json:"notice"`
	Amount int    `json:"amount"`
}

func (b *business) open(t *testing.T, store toolsy.OperationStore, names ...string) *dispatcher {
	t.Helper()
	profile, err := recipe.Profile[subject, scope, activity](
		store,
		toolsy.JSONResultCodec[receipt, string]{},
		"host",
		time.Now,
		func(s subject, c scope, a activity) (string, string, string, error) {
			return s.ID, c.ID, a.Identity, nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	builder := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile))
	for _, name := range names {
		opts := []toolsy.ToolOption{toolsy.WithCompletionPolicy(toolsy.CompletionContinue)}
		if name == "apply" {
			opts = append(opts, toolsy.WithRequiresConfirmation())
		}
		tool, e := toolsy.NewTypedTool(toolsy.TypedToolSpec[subject, scope, keyArg, receipt, string]{
			Name:        name,
			Description: "Synthetic " + name,
			Options:     opts,
			Policy: func(_ context.Context, r toolsy.TypedPolicyRequest[subject, scope, keyArg]) toolsy.Decision {
				if !r.Context.Subject.Allowed {
					return toolsy.DenyDecision("revoked")
				}
				return toolsy.AllowDecision()
			},
			Handler: func(_ context.Context, _ toolsy.TypedCallContext[subject, scope], _ *toolsy.RunEnv, a toolsy.ValidatedArgs[keyArg]) (toolsy.ToolResult[receipt, string], error) {
				value, failure := b.execute(name, a.Value.Key)
				return toolsy.NewToolResult[receipt, string](value), failure
			},
		})
		if e != nil {
			t.Fatal(e)
		}
		builder.Add(tool)
	}
	reg, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: names, Reason: "scenario", Owner: "host"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := recipe.New[subject, scope, activity](view, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (b *business) execute(name, key string) (receipt, error) {
	switch name + ":" + key {
	case "directory:vendor":
		b.reads++
		return receipt{Value: "directory-42"}, nil
	case "calculate:wages:oct:r3":
		if key != b.version {
			return receipt{}, errors.New("wrong revision")
		}
		b.calculations++
		return receipt{Value: key, Amount: b.profit()}, nil
	case "find_slot:clinic":
		b.reads++
		return receipt{Value: "slot-7"}, nil
	case "apply:slot-7":
		b.applications++
		b.applicationID = "application-23"
		b.notifications++
		b.notificationID = "notice-47"
		return receipt{Value: b.applicationID, Notice: b.notificationID}, nil
	default:
		return receipt{}, errors.New("unknown fixture input")
	}
}

type clarification struct {
	period        string
	authenticated bool
}

func (b *business) profit() int   { return b.revenue - b.wages }
func (b *business) forecast() int { return b.scenarioRevenue - b.wages }

func (b *business) correct(ctx context.Context, d *dispatcher, c clarification) (recipe.Result, error) {
	if !c.authenticated || c.period != "2026-10" {
		return recipe.Result{}, errors.New("invalid clarification")
	}
	if b.version == "" {
		b.wages, b.revenue, b.scenarioRevenue, b.version = 22000, 20000, 20000, "wages:oct:r3"
		r, _ := hostRequest()
		r.CallID, r.Tool, r.Args, r.DependencyFingerprint = "clarification", "calculate", []byte(
			`{"key":"wages:oct:r3"}`,
		), b.version
		b.correction = r
	}
	return b.calculate(ctx, d)
}

var errMissingRow = errors.New("missing payroll row")

func (b *business) calculate(ctx context.Context, d *dispatcher) (recipe.Result, error) {
	if b.version == "" {
		return recipe.Result{}, errMissingRow
	}
	next, _ := hostRequest()
	b.correction.AttemptID = next.AttemptID
	return d.OneShot(ctx, b.correction)
}

type invoice struct {
	Vendor string
	Amount int
}

func turnReceipt(t *testing.T, turn turnState, i int, id string) receipt {
	t.Helper()
	part := turn.history[i].Content[0].(prompty.ToolResultPart)
	var out receipt
	if part.ToolCallID != id {
		t.Fatal(part)
	}
	if err := json.Unmarshal([]byte(part.Content[0].(prompty.TextPart).Text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func extractInvoice(t *testing.T, turn turnState) invoice {
	t.Helper()
	directory := turnReceipt(t, turn, 1, "directory-id")
	var doc struct {
		Amount int `json:"amount"`
	}
	if err := json.Unmarshal([]byte(`{"amount":22000}`), &doc); err != nil {
		t.Fatal(err)
	}
	return invoice{Vendor: directory.Value, Amount: doc.Amount}
}

type readOnly struct{ toolsy.OperationStore }

func (s readOnly) Claim(ctx context.Context, c toolsy.OperationClaim) (toolsy.ClaimResult, error) {
	r, ok, err := s.Inspect(ctx, c.Binding)
	if err != nil {
		return toolsy.ClaimResult{}, err
	}
	if !ok || r.Binding != c.Binding || r.State != toolsy.OperationCompleted {
		return toolsy.ClaimResult{}, errors.New("receipt unavailable")
	}
	return toolsy.ClaimResult{Record: r}, nil
}
func (b *business) resume(t *testing.T, path, saved, attempt string) {
	t.Helper()
	store, err := filejournal.Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	d := b.open(t, readOnly{store}, "find_slot", "apply")
	var batch []request
	if err = readJSON(saved, &batch); err != nil {
		t.Fatal(err)
	}
	for i := range batch {
		batch[i].AttemptID = attempt + "-" + batch[i].OperationID
		batch[i].Subject.Allowed = attempt != "revoked" || i == 0
	}
	results, err := d.Dispatch(t.Context(), batch, false)
	if err != nil || len(results) != 2 || !validReplay(results[0]) {
		t.Fatal(results, err)
	}
	if attempt == "revoked" {
		if results[1].Decision != recipe.Deny || results[1].Model != nil {
			t.Fatal(results)
		}
		return
	}
	if !validReplay(results[1]) {
		t.Fatal(results)
	}
	turn := projectTurn(t, batch, results)
	first := turnReceipt(t, turn, 1, "lookup")
	second := turnReceipt(t, turn, 2, "consent")
	if first.Value != "slot-7" || second.Value != b.applicationID || second.Notice != b.notificationID ||
		second.Value == "" ||
		second.Notice == "" {
		t.Fatal(first, second)
	}
}

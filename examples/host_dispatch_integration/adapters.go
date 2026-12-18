// Package integration demonstrates concrete consumer adapters in an optional module.
package integration

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/skosovsky/guardy"
	"github.com/skosovsky/prompty"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/examples/host_dispatch/recipe"
)

// Prompt advertises the exact source schema from the execution view.
func Prompt(manifests toolsy.ManifestSet) (*prompty.PromptExecution, error) {
	exec := prompty.SimplePrompt("Use the permitted tools.")
	scope := prompty.ToolScope{}
	for _, name := range manifests.Names() {
		m, _ := manifests.Manifest(name)
		raw, err := json.Marshal(m.Parameters)
		if err != nil {
			return nil, err
		}
		def := prompty.ToolDefinition{Name: m.Name, Description: m.Description, Parameters: prompty.JSONDocument(raw)}
		if dialect, ok := m.Parameters["$schema"].(string); ok {
			def.Dialect = dialect
		}
		exec.Tools = append(exec.Tools, def)
		scope.Allowed = append(scope.Allowed, prompty.ToolManifestFromDefinition(def))
	}
	return exec.WithToolScope(scope)
}

// Prompty validates each original schema before this pure extension point.
// The recipe checks the host's typed policy after final binding.
type sourceSchemaOnly struct{}

func (sourceSchemaOnly) ValidateToolCall(string, string) error { return nil }

// Requests admits one complete response for this stateless offline provider.
// Call only after checking the transport and stream terminal errors.
// The host allocator receives no untrusted identifier or arguments.
func Requests[S, C any, A comparable](
	ctx context.Context, exec *prompty.PromptExecution, response *prompty.Response,
	host func() (recipe.Request[S, C, A], error),
) ([]recipe.Request[S, C, A], error) {
	if response == nil || exec == nil || host == nil {
		return nil, errors.New("integration: missing admission input")
	}
	calls, err := prompty.AdmitToolCalls(ctx, exec, response, sourceSchemaOnly{})
	if err != nil {
		return nil, err
	}
	assistant, err := response.AssistantMessage()
	if err != nil {
		return nil, err
	}
	history := exec.Clone().Messages
	history = append(history, assistant)
	if err = prompty.ValidateContinuation(history, prompty.ProfileIdentity{}, time.Now()); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(calls))
	for _, call := range calls {
		if call.ID == "" || !utf8.ValidString(call.ID) || seen[call.ID] || call.ArgsChunk != "" {
			return nil, errors.New("integration: incomplete or duplicate native call")
		}
		seen[call.ID] = true
	}
	requests := make([]recipe.Request[S, C, A], 0, len(calls))
	for _, call := range calls {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		r, e := host()
		if e != nil {
			return nil, e
		}
		r.CallID, r.Tool, r.Args = call.ID, call.Name, json.RawMessage(call.Args)
		requests = append(requests, r)
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return requests, nil
}

// ModelPart only accepts the recipe's audience-filtered projection.
func ModelPart(result *recipe.ModelResult) (prompty.ToolResultPart, error) {
	if result == nil {
		return prompty.ToolResultPart{}, errors.New("integration: no model delivery authorized")
	}
	if !json.Valid(result.Value) {
		return prompty.ToolResultPart{}, errors.New("integration: invalid projected JSON")
	}
	return prompty.ToolResultPart{
		ToolCallID: result.CallID,
		Name:       result.Tool,
		IsError:    result.IsError,
		Content:    []prompty.ContentPart{prompty.TextPart{Text: string(result.Value)}},
	}, nil
}

// GuardDecision preserves fault/deny/correction independently of business outcomes.
// No mapping grants authority, invokes a tool or schedules a retry.
func GuardDecision(decision guardy.Decision) string {
	switch {
	case decision.IsSystemFault():
		return "fault"
	case decision.IsTerminal():
		return "deny"
	case decision.IsRetryable():
		return "correction"
	default:
		return "continue"
	}
}

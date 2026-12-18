package toolsy

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// ErrPolicyDenied is the sentinel for fail-closed policy/capability denial.
var ErrPolicyDenied = errors.New("policy denied")

// ErrPolicyConfiguration identifies an explicitly installed invalid policy gate.
var ErrPolicyConfiguration = errors.New("toolsy: invalid policy configuration")

// ErrCapabilityDenied is the sentinel for view/capability denial.
var ErrCapabilityDenied = errors.New("capability denied")

// Decision is a machine-readable allow/deny result from policy/capability checks.
type Decision struct {
	Allow       bool
	Code        ErrorCode
	Reason      string
	SafeMessage string
	FixableArgs []string
	Retryable   bool
	Err         error
}

// AllowDecision explicitly permits a call.
func AllowDecision() Decision {
	return Decision{
		Allow:       true,
		Code:        "",
		Reason:      "",
		SafeMessage: "",
		FixableArgs: nil,
		Retryable:   false,
		Err:         nil,
	}
}

// DenyDecision rejects a call with a structured policy error.
func DenyDecision(reason string, fixableArgs ...string) Decision {
	return Decision{
		Allow:       false,
		Code:        CodePolicyDenied,
		Reason:      reason,
		SafeMessage: "",
		FixableArgs: append([]string(nil), fixableArgs...),
		Retryable:   false,
		Err:         ErrPolicyDenied,
	}
}

// PolicyRequest is the type-erased request evaluated before tool execution.
type PolicyRequest struct {
	Manifest    ToolManifest
	Input       ToolInput
	CallContext CallContext
	View        RegistryViewSnapshot
}

// Policy performs universal fail-closed call authorization.
type Policy interface {
	Decide(ctx context.Context, req PolicyRequest) Decision
}

// PolicyFunc adapts a function to Policy.
type PolicyFunc func(context.Context, PolicyRequest) Decision

// Decide implements Policy.
func (f PolicyFunc) Decide(ctx context.Context, req PolicyRequest) Decision {
	if f == nil {
		return DenyDecision("policy function is nil")
	}
	return f(ctx, req)
}

// NewPolicyDeniedError creates a structured ToolError for policy/capability denial.
func NewPolicyDeniedError(reason string, fixableArgs ...string) *ToolError {
	if reason == "" {
		reason = ErrPolicyDenied.Error()
	}
	return &ToolError{
		Code:        CodePolicyDenied,
		Reason:      reason,
		Retryable:   false,
		FixableArgs: append([]string(nil), fixableArgs...),
		SafeMessage: "",
		Err:         ErrPolicyDenied,
	}
}

// NewPolicyDeniedErrorFrom preserves a lower-level authorization cause while exposing policy denial.
func NewPolicyDeniedErrorFrom(err error) *ToolError {
	if err == nil {
		return NewPolicyDeniedError("")
	}
	return &ToolError{
		Code:        CodePolicyDenied,
		Reason:      err.Error(),
		Retryable:   false,
		FixableArgs: nil,
		SafeMessage: "",
		Err:         fmt.Errorf("%w: %w", ErrPolicyDenied, err),
	}
}

// NewCapabilityDeniedError reports a tool call outside the active capability view.
func NewCapabilityDeniedError(toolName string, view RegistryViewSnapshot) *ToolError {
	reason := "tool is not available in the active capability view"
	if toolName != "" {
		reason = "tool " + toolName + " is not available in the active capability view"
	}
	if view.ID != "" {
		reason += " " + view.ID
	}
	return &ToolError{
		Code:        CodeCapabilityDenied,
		Reason:      reason,
		Retryable:   false,
		FixableArgs: []string{"tool_name"},
		SafeMessage: "",
		Err:         ErrCapabilityDenied,
	}
}

// decisionCauseError preserves the origin of a denial even with a host-defined
// code. Keep the original error reachable for host diagnostics.
type decisionCauseError struct{ cause error }

func (c *decisionCauseError) Error() string { return c.cause.Error() }
func (c *decisionCauseError) Unwrap() error { return c.cause }

func (e *ToolError) deniedAccess() bool {
	return e != nil && (e.Code == CodePolicyDenied || e.Code == CodeCapabilityDenied)
}

func (*decisionCauseError) deniedAccess() bool { return true }

// Inspect each wrapper, including every branch of [errors.Join]. [AsToolError]
// alone would only see the first code, which can be an outer INTERNAL.
func containsAccessDenial(err error) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		if d, ok := err.(interface{ deniedAccess() bool }); ok && d.deniedAccess() {
			return true
		}
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			return slices.ContainsFunc(joined.Unwrap(), containsAccessDenial)
		}
	}
	return false
}

// An authorization failure can wrap a local timeout, cancellation or
// control sentinel for diagnostics. Only the outer decision owns delivery.
func accessDenial(err error) *ToolError {
	te, ok := AsToolError(err)
	if !ok || te == nil {
		return nil
	}
	// Keep the outer code. A wrapper cannot turn diagnostics of a nested
	// rejection into permission to prompt, abort delivery or retry.
	if requiresOutcomeReconciliation(err) {
		return nil
	}
	if !containsAccessDenial(err) && !errors.Is(err, ErrPolicyDenied) && !errors.Is(err, ErrCapabilityDenied) {
		return nil
	}
	return te
}

func decisionError(d Decision) error {
	if d.Allow {
		return nil
	}
	if d.Code == "" {
		d.Code = CodePolicyDenied
	}
	if d.Reason == "" {
		d.Reason = ErrPolicyDenied.Error()
	}
	if d.Err == nil {
		d.Err = ErrPolicyDenied
	}
	return wireSafeToolError(&ToolError{
		Code:        d.Code,
		Reason:      d.Reason,
		Retryable:   d.Retryable,
		FixableArgs: append([]string(nil), d.FixableArgs...),
		SafeMessage: d.SafeMessage,
		Err:         &decisionCauseError{cause: d.Err},
	})
}

func evaluatePolicy(ctx context.Context, p Policy, req PolicyRequest) error {
	if p == nil {
		return nil
	}
	return decisionError(p.Decide(ctx, req))
}

type requirementsPolicyMarker interface {
	enforcesRequirements() bool
}

func policyEnforcesRequirements(p Policy) bool {
	if p == nil {
		return false
	}
	marker, ok := p.(requirementsPolicyMarker)
	return ok && marker.enforcesRequirements()
}

type compositePolicy struct {
	first  Policy
	second Policy
}

func (p compositePolicy) Decide(ctx context.Context, req PolicyRequest) Decision {
	if err := evaluatePolicy(ctx, p.first, clonePolicyRequest(req)); err != nil {
		if te, ok := AsToolError(err); ok {
			return Decision{
				Allow:       false,
				Code:        te.Code,
				Reason:      te.Reason,
				SafeMessage: te.SafeMessage,
				FixableArgs: te.FixableArgs,
				Retryable:   te.Retryable,
				Err:         te.Err,
			}
		}
		return DenyDecision(err.Error())
	}
	return p.second.Decide(ctx, clonePolicyRequest(req))
}

func (p compositePolicy) enforcesRequirements() bool {
	return policyEnforcesRequirements(p.first) || policyEnforcesRequirements(p.second)
}

func composePolicies(first, second Policy) Policy {
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	return compositePolicy{first: first, second: second}
}

// Framework-owned request containers are copied; referenced BYOT values remain
// immutable/synchronized host contracts, not universally deep-copied identities.
func clonePolicyRequest(req PolicyRequest) PolicyRequest {
	return PolicyRequest{Manifest: cloneManifestForPolicy(req.Manifest), Input: req.Input.Clone(),
		CallContext: cloneCallContext(req.CallContext), View: cloneRegistryViewSnapshot(req.View)}
}

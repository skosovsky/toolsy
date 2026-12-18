package toolsy

import (
	"errors"
	"testing"
)

func TestIsStreamAbort(t *testing.T) {
	// Arrange.
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"yield", wrapYieldError(errors.New("consumer")), true},
		{"denial", errors.Join(ErrStreamAborted, &ToolError{Code: CodePolicyDenied}), false},
		{"decision", decisionError(Decision{Code: CodeValidationFailed, Err: ErrStreamAborted}), false},
		{"result", NewInternalError(&ResultContractError{Kind: "postcondition", Cause: ErrStreamAborted}), false},
		{"outcome", &OperationOutcomeError{Cause: ErrStreamAborted, DispatchInvoked: true}, false},
		{"control", errors.Join(ErrPause, ErrStreamAborted), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Act.
			got := IsStreamAbort(tc.err)
			// Assert.
			if got != tc.want {
				t.Fatalf("IsStreamAbort=%t, want %t", got, tc.want)
			}
		})
	}
}

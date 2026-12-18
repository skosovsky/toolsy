package toolsy

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// MimeTypeToolErrorJSON carries a structured [ToolError] envelope in error result chunks.
const MimeTypeToolErrorJSON = "application/vnd.toolsy.tool-error+json"

type toolErrorWire struct {
	Code        ErrorCode `json:"code"`
	Retryable   bool      `json:"retryable"`
	Reason      string    `json:"reason,omitempty"`
	FixableArgs []string  `json:"fixable_args,omitempty"`
	SafeMessage string    `json:"safe_message,omitempty"`
	Message     string    `json:"message,omitempty"`
}

// Canonicalize once before attaching local diagnostics to JSON. Invalid
// UTF-8 otherwise changes public values during serialization.
func wireSafeToolError(te *ToolError) *ToolError {
	out := cloneToolError(te)
	out.Code = ErrorCode(strings.ToValidUTF8(string(te.Code), "\uFFFD"))
	out.Reason = strings.ToValidUTF8(te.Reason, "\uFFFD")
	out.SafeMessage = strings.ToValidUTF8(te.SafeMessage, "\uFFFD")
	for i, arg := range out.FixableArgs {
		out.FixableArgs[i] = strings.ToValidUTF8(arg, "\uFFFD")
	}
	return out
}

func (wire toolErrorWire) matches(te *ToolError) bool {
	return te != nil && wire.Code == te.Code && wire.Retryable == te.Retryable &&
		wire.Reason == te.Reason && wire.SafeMessage == te.SafeMessage &&
		slices.Equal(wire.FixableArgs, te.FixableArgs) && wire.Message == errorChunkLLMMessage(te, te)
}

func marshalToolErrorWire(te *ToolError, llmMessage string) ([]byte, error) {
	if te == nil {
		return nil, errors.New("toolsy: nil ToolError")
	}
	wire := toolErrorWire{
		Code:        te.Code,
		Retryable:   te.Retryable,
		Reason:      te.Reason,
		FixableArgs: append([]string(nil), te.FixableArgs...),
		SafeMessage: te.SafeMessage,
		Message:     llmMessage,
	}
	return json.Marshal(wire)
}

func unmarshalToolErrorWire(data []byte) (*ToolError, error) {
	return decodeToolErrorWire(data, nil)
}

func decodeToolErrorWire(data []byte, local *ToolError) (*ToolError, error) {
	var wire toolErrorWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, err
	}
	if wire.Code == "" {
		return nil, errors.New("toolsy: tool error wire missing code")
	}
	if wire.matches(local) {
		return cloneToolError(local), nil
	}
	te := &ToolError{ //nolint:exhaustruct_v5 // Err restored below when possible
		Code:        wire.Code,
		Retryable:   wire.Retryable,
		Reason:      wire.Reason,
		FixableArgs: append([]string(nil), wire.FixableArgs...),
		SafeMessage: wire.SafeMessage,
	}
	te.Err = sentinelForErrorCode(wire.Code)
	if te.Err == nil {
		switch {
		case wire.Message != "":
			te.Err = errors.New(wire.Message)
		case wire.Reason != "":
			te.Err = errors.New(wire.Reason)
		}
	}
	return te, nil
}

func sentinelForErrorCode(code ErrorCode) error {
	switch code {
	case CodeValidationFailed:
		return ErrValidation
	case CodeToolNotFound:
		return ErrToolNotFound
	case CodeTimeout:
		return ErrTimeout
	case CodeShutdown:
		return ErrShutdown
	case CodeMaxCallsExceeded:
		return ErrMaxCallsExceeded
	case CodeRegistryNotReady:
		return ErrRegistryState
	case CodeBudgetExceeded:
		return ErrBudgetExceeded
	case CodeSchemaInvalid:
		return ErrValidation
	case CodeDependencyMissing, CodeToolsContractMissing:
		return nil
	case CodeInternal, CodeStateCodecMissing, CodePolicyDenied, CodeCapabilityDenied, CodeRemoteExecution:
		return nil
	default:
		return nil
	}
}

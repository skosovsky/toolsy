package toolsy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// sessionConfiguration is immutable after publication. All entry points capture
// one value; callbacks execute after the capture, without a configuration lock.
type sessionConfiguration struct {
	registry *Registry
	binding  SessionBinding
}

func (s *Session) executionConfiguration() sessionConfiguration {
	if configuration := s.configuration.Load(); configuration != nil {
		return *configuration
	}
	return sessionConfiguration{}
}

// SessionBinding describes the registry/view/state schema boundary a session is bound to.
type SessionBinding struct {
	View              RegistryViewSnapshot `json:"view"`
	ToolNames         []string             `json:"tool_names"`
	ManifestDigest    string               `json:"manifest_digest"`
	PolicyDigest      string               `json:"policy_digest,omitempty"`
	StateSchemaDigest string               `json:"state_schema_digest,omitempty"`
}

// MarshalJSON rejects lossy strings before they can mask a changed binding.
// Store bindings in named fields to avoid promoting this method to a host.
func (b SessionBinding) MarshalJSON() ([]byte, error) {
	if !validViewStrings(b.ToolNames) || !utf8.ValidString(b.ManifestDigest) || !utf8.ValidString(b.PolicyDigest) ||
		!utf8.ValidString(b.StateSchemaDigest) {
		return nil, NewValidationError("invalid session binding UTF-8")
	}
	type wire SessionBinding
	return json.Marshal(wire(b))
}

// SessionCheckpoint is a state+binding checkpoint, not a full workflow continuation.
// It excludes RunPolicy, call limits/counts, dependencies and external effects.
// Hosts restore current authority and durable budgets explicitly.
type SessionCheckpoint struct {
	Binding  SessionBinding  `json:"binding"`
	Snapshot SessionSnapshot `json:"snapshot"`
}

// Decode a closed storage object with exact keys. In particular, aliases and
// duplicate lists must not overwrite a malformed list. Payloads stay opaque.
func decodeSnapshotObject(data []byte, fields map[string]any) error {
	if !json.Valid(data) {
		return NewValidationError("invalid snapshot JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return NewValidationError("expected snapshot object")
	}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok || fields[key] == nil {
			return NewValidationError("unknown or duplicate snapshot field")
		}
		if err = dec.Decode(fields[key]); err != nil {
			return err
		}
		delete(fields, key)
	}
	_, err := dec.Token()
	return err
}

// encoding/json silently repairs invalid UTF-8 and lone UTF-16 surrogates.
// Only inspect identity metadata. The payload belongs to the host codec.
func validBindingUnicode(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		if i+1 >= len(data) || data[i+1] != 'u' {
			i++
			continue
		}
		unit := bindingCodeUnit(data[i:])
		if utf16.IsSurrogate(unit) {
			if i+12 > len(data) || utf16.DecodeRune(unit, bindingCodeUnit(data[i+6:])) == utf8.RuneError {
				return false
			}
			i += 6
		}
		i += 5
	}
	return true
}

func bindingCodeUnit(data []byte) rune {
	if len(data) < 6 || data[0] != '\\' || data[1] != 'u' {
		return utf8.RuneError
	}
	code, err := strconv.ParseUint(string(data[2:6]), 16, 16)
	if err != nil {
		return utf8.RuneError
	}
	return rune(code)
}

// Keep the strict decoder local to persisted checkpoints and state snapshots.
type storedBinding SessionBinding

func (b *storedBinding) UnmarshalJSON(data []byte) error {
	if !validBindingUnicode(data) {
		return NewValidationError("invalid binding Unicode")
	}
	var next storedBinding
	if err := decodeSnapshotObject(data, map[string]any{
		"view": &next.View, "tool_names": &next.ToolNames, "manifest_digest": &next.ManifestDigest,
		"policy_digest": &next.PolicyDigest, "state_schema_digest": &next.StateSchemaDigest,
	}); err != nil {
		return err
	}
	*b = next
	return nil
}

// UnmarshalJSON checks both copies before exposing a checkpoint to the caller.
func (c *SessionCheckpoint) UnmarshalJSON(data []byte) error {
	var next SessionCheckpoint
	if err := decodeSnapshotObject(
		data,
		map[string]any{"binding": (*storedBinding)(&next.Binding), "snapshot": &next.Snapshot},
	); err != nil {
		return err
	}
	if next.Snapshot.version <= 0 {
		return NewValidationError("checkpoint snapshot is required")
	}
	if err := validateSessionBindingCompatible(next.Binding, next.Snapshot.binding); err != nil {
		return err
	}
	*c = next
	return nil
}

// Binding returns the current execution binding for this session.
func (s *Session) Binding() SessionBinding {
	if s == nil {
		return SessionBinding{}
	}
	return cloneSessionBinding(s.executionConfiguration().binding)
}

// ExportCheckpoint exports state together with the binding required to resume it safely.
func (s *Session) ExportCheckpoint() (SessionCheckpoint, error) {
	if s == nil {
		return SessionCheckpoint{}, NewValidationError("session is nil")
	}
	snap, err := s.ExportSnapshot()
	if err != nil {
		return SessionCheckpoint{}, err
	}
	return SessionCheckpoint{
		Binding:  snap.Binding(),
		Snapshot: snap,
	}, nil
}

// Rebind atomically moves this session to a compatible registry/view without rebuilding state.
// In-flight calls keep their captured registry; subsequent calls see the published
// configuration. Registry/manifest callbacks run without a configuration lock.
func (s *Session) Rebind(reg *Registry) error {
	if s == nil {
		return NewValidationError("session is nil")
	}
	target, err := newSessionBinding(reg, s.opts)
	if err != nil {
		return err
	}
	replacement := &sessionConfiguration{registry: reg, binding: target}
	for {
		current := s.configuration.Load()
		var binding SessionBinding
		if current != nil {
			binding = current.binding
		}
		if compatibilityErr := validateSessionBindingCompatible(binding, target); compatibilityErr != nil {
			return compatibilityErr
		}
		if s.configuration.CompareAndSwap(current, replacement) {
			return nil
		}
	}
}

// NewSessionFromCheckpoint creates a session and imports a state+binding checkpoint.
// The supplied options define current authority/budget; previous RunPolicy and
// execution counts are not restored. Codec registration is finalized by NewSession
// even if subsequent checkpoint validation/hydration fails.
func NewSessionFromCheckpoint(reg *Registry, checkpoint SessionCheckpoint, opts ...SessionOption) (*Session, error) {
	sess, err := NewSession(reg, opts...)
	if err != nil {
		return nil, err
	}
	if err := validateSessionBindingCompatible(checkpoint.Binding, sess.executionConfiguration().binding); err != nil {
		return nil, err
	}
	if err := sess.ImportSnapshot(checkpoint.Snapshot); err != nil {
		return nil, err
	}
	return sess, nil
}

func newSessionBinding(reg *Registry, opts sessionOptions) (SessionBinding, error) {
	if reg == nil {
		return SessionBinding{
			View: RegistryViewSnapshot{
				ID:                "",
				ToolNames:         nil,
				RequiredToolNames: nil,
				ManifestDigest:    "",
				PolicyDigest:      "",
				Reason:            "",
				Owner:             "",
			},
			ToolNames:         nil,
			ManifestDigest:    "",
			PolicyDigest:      "",
			StateSchemaDigest: stateSchemaDigest(opts.codecRegistry),
		}, nil
	}
	digest, err := registryManifestDigest(reg)
	if err != nil {
		return SessionBinding{}, err
	}
	names := reg.ToolNames()
	slices.Sort(names)
	return SessionBinding{
		View:              cloneRegistryViewSnapshot(reg.opts.view),
		ToolNames:         names,
		ManifestDigest:    digest,
		PolicyDigest:      reg.opts.policyDigest,
		StateSchemaDigest: stateSchemaDigest(opts.codecRegistry),
	}, nil
}

func (b SessionBinding) validateView() error {
	if b.View.isRoot() {
		return nil
	}
	if err := b.View.validateIdentity(); err != nil {
		return err
	}
	if b.ToolNames == nil || !slices.Equal(b.ToolNames, b.View.ToolNames) || b.ManifestDigest != b.View.ManifestDigest {
		return newSessionBindingMismatchError("view catalog mismatch", "view")
	}
	return nil
}

func validateSessionBindingCompatible(want SessionBinding, got SessionBinding) error {
	if err := want.validateView(); err != nil {
		return err
	}
	if err := got.validateView(); err != nil {
		return err
	}
	if want.ManifestDigest != got.ManifestDigest {
		return newSessionBindingMismatchError("manifest digest mismatch", "manifest_digest")
	}
	if want.PolicyDigest != got.PolicyDigest {
		return newSessionBindingMismatchError("policy digest mismatch", "policy_digest")
	}
	if want.StateSchemaDigest != got.StateSchemaDigest {
		return newSessionBindingMismatchError("state schema digest mismatch", "state_schema_digest")
	}
	if want.View.ID != got.View.ID {
		return newSessionBindingMismatchError("view id mismatch", "view.id")
	}
	if !slices.Equal(want.ToolNames, got.ToolNames) {
		return newSessionBindingMismatchError("tool set mismatch", "tool_names")
	}
	return nil
}

func cloneSessionBinding(in SessionBinding) SessionBinding {
	out := in
	out.View = cloneRegistryViewSnapshot(in.View)
	out.ToolNames = slices.Clone(in.ToolNames)
	return out
}

func newSessionBindingMismatchError(reason string, fixableArgs ...string) *ToolError {
	return &ToolError{
		Code:        CodeToolsContractMissing,
		Reason:      "session binding " + reason,
		Retryable:   false,
		FixableArgs: append([]string(nil), fixableArgs...),
		SafeMessage: "",
		Err:         fmt.Errorf("toolsy: session binding %w", errors.New(reason)),
	}
}

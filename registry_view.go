package toolsy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"iter"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// RegistryViewSpec describes a durable capability view over a root registry.
// Omitted, nil and empty ToolNames grant no tools. Use reg.ToolNames() for all.
type RegistryViewSpec struct {
	ToolNames         []string
	RequiredToolNames []string
	Reason            string
	Owner             string
	Policy            Policy
	PolicyID          string
}

// RegistryViewSnapshot is the serializable identity of a registry view.
type RegistryViewSnapshot struct {
	ID                string   `json:"id"`
	ToolNames         []string `json:"tool_names"`
	RequiredToolNames []string `json:"required_tool_names"`
	ManifestDigest    string   `json:"manifest_digest"`
	PolicyDigest      string   `json:"policy_digest,omitempty"`
	Reason            string   `json:"reason"`
	Owner             string   `json:"owner"`
}

// RegistryView is a first-class capability object over a registry subset.
type RegistryView struct {
	reg      *Registry
	snapshot RegistryViewSnapshot
}

// View creates a durable capability view with its own policy layered over the root registry policy.
func (r *Registry) View(spec RegistryViewSpec) (*RegistryView, error) {
	if !utf8.ValidString(spec.PolicyID) {
		return nil, NewValidationError("registry view policy id must be UTF-8")
	}
	if spec.Policy != nil && isNilValue(spec.Policy) {
		return nil, fmt.Errorf("%w: nil view policy", ErrPolicyConfiguration)
	}
	if spec.Policy != nil && spec.PolicyID == "" {
		return nil, NewValidationError("registry view policy id is required")
	}
	if spec.Policy == nil && spec.PolicyID != "" {
		return nil, NewValidationError("registry view policy is required when policy id is set")
	}
	subset, err := r.subsetWithPolicy(nil, spec.ToolNames...)
	if err != nil {
		return nil, err
	}
	if len(spec.RequiredToolNames) > 0 {
		manifestSet, manifestErr := subset.ManifestSet()
		if manifestErr != nil {
			return nil, manifestErr
		}
		if contractErr := ValidateManifestContract(manifestSet, spec.RequiredToolNames); contractErr != nil {
			return nil, contractErr
		}
	}
	snapshot, err := newRegistryViewSnapshot(spec, subset)
	if err != nil {
		return nil, err
	}
	subset.opts.policy = composePolicies(subset.opts.policy, spec.Policy)
	subset.opts.view = snapshot
	return &RegistryView{reg: subset, snapshot: snapshot}, nil
}

// RestoreView recreates a view from a previously saved snapshot.
func (r *Registry) RestoreView(
	snapshot RegistryViewSnapshot,
	policy Policy,
	policyID ...string,
) (*RegistryView, error) {
	if policy != nil && isNilValue(policy) {
		return nil, fmt.Errorf("%w: nil restore policy", ErrPolicyConfiguration)
	}
	if err := snapshot.validateIdentity(); err != nil {
		return nil, err
	}
	restorePolicyID := ""
	if len(policyID) > 0 {
		restorePolicyID = policyID[0]
	}
	if snapshot.PolicyDigest != "" && policy == nil {
		return nil, newRegistryViewSnapshotMismatchError("missing policy", "policy")
	}
	if snapshot.PolicyDigest != "" && restorePolicyID == "" {
		return nil, newRegistryViewSnapshotMismatchError("missing policy id", "policy_id")
	}
	if snapshot.PolicyDigest == "" && policy != nil {
		return nil, newRegistryViewSnapshotMismatchError("unexpected policy", "policy")
	}
	if snapshot.PolicyDigest == "" && restorePolicyID != "" {
		return nil, newRegistryViewSnapshotMismatchError("unexpected policy id", "policy_id")
	}
	view, err := r.View(RegistryViewSpec{
		ToolNames:         snapshot.ToolNames,
		RequiredToolNames: snapshot.RequiredToolNames,
		Reason:            snapshot.Reason,
		Owner:             snapshot.Owner,
		Policy:            policy,
		PolicyID:          restorePolicyID,
	})
	if err != nil {
		return nil, err
	}
	if snapshot.ManifestDigest != view.snapshot.ManifestDigest {
		return nil, newRegistryViewSnapshotMismatchError("manifest digest mismatch", "manifest_digest")
	}
	if snapshot.PolicyDigest != view.snapshot.PolicyDigest {
		return nil, newRegistryViewSnapshotMismatchError("policy digest mismatch", "policy_digest")
	}
	if snapshot.ID != view.snapshot.ID {
		return nil, newRegistryViewSnapshotMismatchError("id mismatch", "id")
	}
	return view, nil
}

// Snapshot returns the durable view identity.
func (v *RegistryView) Snapshot() RegistryViewSnapshot {
	if v == nil {
		return RegistryViewSnapshot{}
	}
	return cloneRegistryViewSnapshot(v.snapshot)
}

// ToolNames returns the tools visible through the view.
func (v *RegistryView) ToolNames() []string {
	if v == nil || v.reg == nil {
		return nil
	}
	return v.reg.ToolNames()
}

// ManifestSet returns the manifest set visible through the view.
func (v *RegistryView) ManifestSet() (ManifestSet, error) {
	if v == nil || v.reg == nil {
		return ManifestSet{}, nil
	}
	return v.reg.ManifestSet()
}

// ValidateManifestContract validates required tools against this view.
func (v *RegistryView) ValidateManifestContract(requiredNames []string) error {
	if len(requiredNames) == 0 {
		requiredNames = v.Snapshot().RequiredToolNames
	}
	ms, err := v.ManifestSet()
	if err != nil {
		return err
	}
	return ValidateManifestContract(ms, requiredNames)
}

// Execute runs a call through the view.
func (v *RegistryView) Execute(ctx context.Context, call ToolCall, yield func(Chunk) error) error {
	if v == nil || v.reg == nil {
		return NewRegistryStateError()
	}
	return v.reg.Execute(ctx, call, yield)
}

// ExecuteIter runs one view-scoped tool call and returns an iterator over chunks.
func (v *RegistryView) ExecuteIter(ctx context.Context, call ToolCall) iter.Seq2[Chunk, error] {
	return func(yield func(Chunk, error) bool) {
		ctxChild, cancel := context.WithCancel(ctx)
		defer cancel()
		var consumerStopped bool

		err := v.Execute(ctxChild, call, func(c Chunk) error {
			if consumerStopped {
				return context.Canceled
			}
			if !yield(c, nil) {
				consumerStopped = true
				cancel()
				return context.Canceled
			}
			return nil
		})

		if !consumerStopped && err != nil && (!isContextInterrupt(err) || requiresOutcomeReconciliation(err)) {
			var chunk Chunk
			yield(chunk, err)
		}
	}
}

// ExecuteBatchStream applies this view's visibility and policy to each parallel call.
// Check Chunk.IsError even on nil return. Use Session.Execute for session limits.
func (v *RegistryView) ExecuteBatchStream(ctx context.Context, calls []ToolCall, yield func(Chunk) error) error {
	if v == nil || v.reg == nil {
		return NewRegistryStateError()
	}
	return v.reg.ExecuteBatchStream(ctx, calls, yield)
}

// NewSession creates a session bound to this view's registry.
func (v *RegistryView) NewSession(opts ...SessionOption) (*Session, error) {
	if v == nil || v.reg == nil {
		return nil, NewRegistryStateError()
	}
	return NewSession(v.reg, opts...)
}

// NewSessionFromCheckpoint restores a session only when this view matches the checkpoint binding.
func (v *RegistryView) NewSessionFromCheckpoint(checkpoint SessionCheckpoint, opts ...SessionOption) (*Session, error) {
	if v == nil || v.reg == nil {
		return nil, NewRegistryStateError()
	}
	return NewSessionFromCheckpoint(v.reg, checkpoint, opts...)
}

// RebindSession moves an existing session to this view after binding compatibility validation.
func (v *RegistryView) RebindSession(s *Session) error {
	if v == nil || v.reg == nil {
		return NewRegistryStateError()
	}
	return s.Rebind(v.reg)
}

// Shutdown delegates lifecycle control to the shared root runtime state.
func (v *RegistryView) Shutdown(ctx context.Context) error {
	if v == nil || v.reg == nil {
		return NewRegistryStateError()
	}
	return v.reg.Shutdown(ctx)
}

func newRegistryViewSnapshot(spec RegistryViewSpec, reg *Registry) (RegistryViewSnapshot, error) {
	names := reg.ToolNames()
	required := append([]string(nil), spec.RequiredToolNames...)
	slices.Sort(required)
	manifestDigest, err := registryManifestDigest(reg)
	if err != nil {
		return RegistryViewSnapshot{}, err
	}
	snapshot := RegistryViewSnapshot{
		ID:                "",
		ToolNames:         names,
		RequiredToolNames: required,
		ManifestDigest:    manifestDigest,
		PolicyDigest:      registryViewPolicyDigest(spec.PolicyID),
		Reason:            spec.Reason,
		Owner:             spec.Owner,
	}
	id, err := registryViewSnapshotID(snapshot)
	if err != nil {
		return RegistryViewSnapshot{}, err
	}
	snapshot.ID = id
	return snapshot, nil
}

func (s RegistryViewSnapshot) isRoot() bool {
	return s.ID == "" && s.ManifestDigest == "" && s.PolicyDigest == "" &&
		s.ToolNames == nil && s.RequiredToolNames == nil && s.Owner == "" && s.Reason == ""
}

func (s RegistryViewSnapshot) validateIdentity() error {
	if s.ID == "" {
		return newRegistryViewSnapshotMismatchError("missing id", "id")
	}
	if s.ManifestDigest == "" {
		return newRegistryViewSnapshotMismatchError("missing manifest digest", "manifest_digest")
	}
	if s.ToolNames == nil || slices.Contains(s.ToolNames, "") || slices.Contains(s.RequiredToolNames, "") {
		return newRegistryViewSnapshotMismatchError("missing tool names", "tool_names")
	}
	id, err := registryViewSnapshotID(s)
	if err != nil {
		return err
	}
	if id != s.ID {
		return newRegistryViewSnapshotMismatchError("id mismatch", "id")
	}
	return nil
}

// UnmarshalJSON preserves the distinction between a root binding and an
// identified view. Decode into fresh storage so omitted fields cannot inherit
// an earlier list or ID from a reused destination.
func (s *RegistryViewSnapshot) UnmarshalJSON(data []byte) error {
	if !validBindingUnicode(data) {
		return newRegistryViewSnapshotMismatchError("invalid Unicode", "view")
	}
	var next RegistryViewSnapshot
	if err := decodeSnapshotObject(data, map[string]any{
		"id": &next.ID, "tool_names": &next.ToolNames, "required_tool_names": &next.RequiredToolNames,
		"manifest_digest": &next.ManifestDigest, "policy_digest": &next.PolicyDigest,
		"reason": &next.Reason, "owner": &next.Owner,
	}); err != nil {
		return err
	}
	if !next.isRoot() {
		if err := next.validateIdentity(); err != nil {
			return err
		}
	}
	*s = next
	return nil
}

func validViewStrings(values []string) bool {
	for _, value := range values {
		if !utf8.ValidString(value) {
			return false
		}
	}
	return true
}

// MarshalJSON rejects lossy identity strings. Store snapshots in named fields.
func (s RegistryViewSnapshot) MarshalJSON() ([]byte, error) {
	// encoding/json replaces malformed bytes with U+FFFD. Reject them before
	// hashing so different byte strings cannot acquire the same identity.
	if !utf8.ValidString(s.ID) || !utf8.ValidString(s.Owner) || !utf8.ValidString(s.Reason) ||
		!utf8.ValidString(s.ManifestDigest) || !utf8.ValidString(s.PolicyDigest) ||
		!validViewStrings(s.ToolNames) || !validViewStrings(s.RequiredToolNames) {
		return nil, newRegistryViewSnapshotMismatchError("invalid UTF-8", "view")
	}
	type wire RegistryViewSnapshot
	return json.Marshal(wire(s))
}

func registryViewSnapshotID(snapshot RegistryViewSnapshot) (string, error) {
	snapshot.ID = ""
	payload, err := snapshot.MarshalJSON()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func registryViewPolicyDigest(policyID string) string {
	if policyID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(policyID))
	return hex.EncodeToString(sum[:])
}

func appendRegistryPolicyDigest(current string, policyID string) string {
	if policyID == "" {
		return ""
	}
	h := sha256.New()
	_, _ = h.Write([]byte(current))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(policyID))
	return hex.EncodeToString(h.Sum(nil))
}

func registryManifestDigest(reg *Registry) (string, error) {
	manifestSet, err := reg.ManifestSet()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, name := range manifestSet.Names() {
		manifest, ok := manifestSet.Manifest(name)
		if !ok {
			continue
		}
		if err := writeManifestDigest(h, manifest); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Only these fields are written without JSON escaping. Their separator
// cannot also appear in a field value.
func validDigestField(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func writeManifestDigest(h hash.Hash, manifest ToolManifest) error {
	for _, value := range []string{manifest.Name, manifest.Description, manifest.Version, string(manifest.CompletionPolicy), string(manifest.Requirements.MemoryAccess)} {
		if !validDigestField(value) {
			return NewValidationError("manifest digest fields must be UTF-8 without NUL")
		}
	}
	_, _ = fmt.Fprintf(h, "%d\x00", manifest.StreamMaxBytes)
	if err := writeDigestJSON(h, manifest.StreamSemantics); err != nil {
		return err
	}
	fmt.Fprintf(
		h,
		"%s\x00%s\x00%s\x00%t\x00%t\x00%t\x00%t\x00%s\x00%t\x00%s\x00",
		manifest.Name,
		manifest.Description,
		manifest.Version,
		manifest.ReadOnly,
		manifest.RequiresConfirmation,
		manifest.Dangerous,
		manifest.Idempotent,
		manifest.CompletionPolicy,
		manifest.Requirements.NeedsSession,
		manifest.Requirements.MemoryAccess,
	)
	if err := writeDigestJSON(h, manifest.Tags); err != nil {
		return err
	}
	if err := writeDigestJSON(h, manifest.Parameters); err != nil {
		return err
	}
	if err := writeDigestJSON(h, manifest.OutputSchema); err != nil {
		return err
	}
	return writeDigestJSON(h, manifest.Requirements.Permissions)
}

// Check the JSON-shaped source, including typed string aliases, map keys
// and lists. Marshaling can already have replaced invalid bytes by U+FFFD.
func validManifestText(v reflect.Value, depth int) bool {
	const maxDepth = 10000 // encoding/json nesting limit
	if depth > maxDepth {
		return false
	}
	switch v.Kind() {
	case reflect.String:
		return utf8.ValidString(v.String())
	case reflect.Interface, reflect.Pointer:
		return v.IsNil() || validManifestText(v.Elem(), depth+1)
	case reflect.Map:
		it := v.MapRange()
		for it.Next() {
			if !validManifestText(it.Key(), depth+1) || !validManifestText(it.Value(), depth+1) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if !validManifestText(v.Index(i), depth+1) {
				return false
			}
		}
	case reflect.Struct:
		return validManifestFields(v, depth)
	case reflect.Invalid, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return true
	}
	return true
}

func validManifestFields(v reflect.Value, depth int) bool {
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if f.IsExported() && f.Tag.Get("json") != "-" && !validManifestText(v.Field(i), depth+1) {
			return false
		}
	}
	return true
}

func writeDigestJSON(h hash.Hash, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if !validBindingUnicode(payload) || !validManifestText(reflect.ValueOf(v), 0) {
		return NewValidationError("manifest digest needs lossless Unicode JSON")
	}
	_, _ = h.Write(payload)
	_, _ = h.Write([]byte{0})
	return nil
}

func cloneRegistryViewSnapshot(snapshot RegistryViewSnapshot) RegistryViewSnapshot {
	out := snapshot
	out.ToolNames = slices.Clone(snapshot.ToolNames)
	out.RequiredToolNames = slices.Clone(snapshot.RequiredToolNames)
	return out
}

func newRegistryViewSnapshotMismatchError(reason string, fixableArgs ...string) *ToolError {
	return &ToolError{
		Code:        CodeToolsContractMissing,
		Reason:      "registry view snapshot " + reason,
		Retryable:   false,
		FixableArgs: append([]string(nil), fixableArgs...),
		SafeMessage: "",
		Err:         errors.New("registry view snapshot " + reason),
	}
}

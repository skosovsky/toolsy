package toolsy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// OperationError is a non-retryable operation decision. Unknown outcomes require
// trusted reconciliation, never an automatic retry of the handler.
type OperationError struct{ Kind string }

func (e *OperationError) Error() string { return "toolsy: operation " + e.Kind }

const operationRetired = "retired"

const journalFormat = "toolsy.journal.v2"

// OperationSnapshot is the complete atomic journal image. Only trusted storage
// adapters may restore it. Neither grants nor snapshots are model input.
type OperationSnapshot struct {
	RetiredSHA256 string                     `json:"retired_sha256"`
	Format        string                     `json:"format"`
	Retired       map[string]string          `json:"retired"`
	Records       map[string]OperationRecord `json:"active_records"`
	Grants        map[string]ApprovalGrant   `json:"active_grants"`
	Consumed      map[string]string          `json:"active_consumed"`
}

// MemoryOperationStore implements the journal transition contract, not durable
// recovery. Hosts needing crash recovery must select a durable adapter.
type MemoryOperationStore struct {
	mu    sync.Mutex
	state OperationSnapshot
}

func NewMemoryOperationStore() *MemoryOperationStore {
	return &MemoryOperationStore{
		mu: sync.Mutex{},
		state: OperationSnapshot{
			Format:        journalFormat,
			RetiredSHA256: retiredChecksum(map[string]string{}),
			Retired:       map[string]string{},
			Records:       map[string]OperationRecord{},
			Grants:        map[string]ApprovalGrant{},
			Consumed:      map[string]string{},
		},
	}
}

// RestoreOperationStore copies a trusted, complete image for atomic adapters.
// It validates structural consistency in both directions, not authenticity or
// external outcome truth. Historical approval expiry does not invalidate an image.
func RestoreOperationStore(snapshot OperationSnapshot) (*MemoryOperationStore, error) {
	// Check identities before encoding/json can substitute U+FFFD.
	if err := validateOperationSnapshot(snapshot); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	s := NewMemoryOperationStore()
	if err = json.Unmarshal(raw, &s.state); err != nil {
		return nil, err
	}
	if err = validateOperationSnapshot(s.state); err != nil {
		return nil, err
	}
	return s, nil
}

func (state OperationSnapshot) retired(key, id string) bool {
	return state.Retired["operation:"+key] != "" || state.Retired["grant:"+id] != ""
}

func validRetiredKey(key string) bool {
	if !utf8.ValidString(key) {
		return false
	}
	if id, ok := strings.CutPrefix(key, "grant:"); ok {
		return id != ""
	}
	tuple, ok := strings.CutPrefix(key, "operation:")
	var parts [3]string
	if !ok || json.Unmarshal([]byte(tuple), &parts) != nil || slices.Contains(parts[:], "") {
		return false
	}
	raw, err := json.Marshal(parts)
	return err == nil && tuple == string(raw)
}

func retiredChecksum(fences map[string]string) string {
	raw, _ := json.Marshal(fences)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validateOperationFormat(state OperationSnapshot) error {
	if state.RetiredSHA256 != retiredChecksum(state.Retired) {
		return &OperationError{Kind: operationCorruptSnapshot}
	}
	if state.Format != journalFormat || state.Retired == nil || state.Records == nil || state.Grants == nil ||
		state.Consumed == nil {
		return errors.New("toolsy: incomplete operation snapshot or unsupported format")
	}
	for key, digest := range state.Retired {
		if _, err := hex.DecodeString(digest); err != nil || len(digest) != 64 || !validRetiredKey(key) {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
	}
	return nil
}

func validateOperationSnapshot(state OperationSnapshot) error {
	if err := validateOperationFormat(state); err != nil {
		return err
	}
	for key, record := range state.Records {
		if state.retired(key, record.GrantID) {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
		if err := validateOperationRecord(key, record); err != nil {
			return err
		}
		if record.GrantID == "" {
			if !record.ApprovalExpiresAt.IsZero() {
				return &OperationError{Kind: operationCorruptSnapshot}
			}
			continue
		}
		grant, hasGrant := state.Grants[record.GrantID]
		reservedKey, reserved := state.Consumed[record.GrantID]
		if !hasGrant || !reserved || reservedKey != key || grant.Binding != record.Binding ||
			!record.ApprovalExpiresAt.Equal(grant.ExpiresAt) {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
	}
	return validateGrantLinks(state)
}

func validateGrantLinks(state OperationSnapshot) error {
	for id, grant := range state.Grants {
		if state.retired(operationKey(grant.Binding), id) || !validOperationText(id, grant.Issuer) || id != grant.ID ||
			id == "" ||
			grant.Issuer == "" ||
			grant.IssuedAt.IsZero() ||
			!grant.ExpiresAt.After(grant.IssuedAt) ||
			validateOperationBinding(grant.Binding) != nil {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
	}
	for id, key := range state.Consumed {
		grant, hasGrant := state.Grants[id]
		record, hasRecord := state.Records[key]
		if !hasGrant || !hasRecord || record.GrantID != id || grant.Binding != record.Binding ||
			!record.ApprovalExpiresAt.Equal(grant.ExpiresAt) {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
	}
	return nil
}

func validateOperationRecord(key string, record OperationRecord) error {
	if validateOperationBinding(record.Binding) != nil || key != operationKey(record.Binding) ||
		!utf8.ValidString(record.ResolutionProofID) || record.AttemptID == "" || record.LeaseUntil.IsZero() {
		return &OperationError{Kind: operationCorruptSnapshot}
	}
	if err := validateOperationAttempts(record); err != nil {
		return err
	}
	switch record.State {
	case OperationCompleted:
		if len(record.Result) == 0 {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
	case OperationRejected, OperationRetryAuthorized:
		if record.ResolutionProofID == "" || record.ResolvedAt.IsZero() || len(record.Result) != 0 {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
	case OperationInProgress, OperationUnknown:
		if len(record.Result) != 0 {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
	default:
		return &OperationError{Kind: operationCorruptSnapshot}
	}
	return nil
}

func validateOperationAttempts(record OperationRecord) error {
	attempts := make(map[string]bool, len(record.Attempts))
	for _, attempt := range record.Attempts {
		if !utf8.ValidString(attempt) || attempt == "" || attempts[attempt] {
			return &OperationError{Kind: operationCorruptSnapshot}
		}
		attempts[attempt] = true
	}
	if !attempts[record.AttemptID] {
		return &OperationError{Kind: operationCorruptSnapshot}
	}
	return nil
}

func (s *MemoryOperationStore) Snapshot() OperationSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := OperationSnapshot{
		Format:        s.state.Format,
		RetiredSHA256: s.state.RetiredSHA256,
		Retired:       maps.Clone(s.state.Retired),
		Records:       map[string]OperationRecord{},
		Grants:        map[string]ApprovalGrant{},
		Consumed:      map[string]string{},
	}
	for k, v := range s.state.Records {
		state.Records[k] = cloneOperationRecord(v)
	}
	maps.Copy(state.Grants, s.state.Grants)
	maps.Copy(state.Consumed, s.state.Consumed)
	return state
}

func operationKey(binding OperationBinding) string {
	raw, _ := json.Marshal([3]string{binding.Namespace, binding.Scope, binding.OperationID})
	return string(raw)
}

func validOperationText(fields ...string) bool {
	for _, field := range fields {
		if !utf8.ValidString(field) {
			return false
		}
	}
	return true
}

func validateOperationBinding(b OperationBinding) error {
	if !validOperationText(
		b.Namespace,
		b.Scope,
		b.Subject,
		b.OperationID,
		b.Tool,
		b.ManifestFingerprint,
		b.ViewFingerprint,
		b.PolicyFingerprint,
		b.CanonicalDigest,
		b.CanonicalRules,
		b.DownstreamKey,
	) {
		return &OperationError{Kind: operationInvalidBinding}
	}
	if b.InputRules != OperationInputRules {
		return &OperationError{Kind: operationInvalidBinding}
	}
	if b.Namespace == "" || b.Scope == "" || b.Subject == "" || b.OperationID == "" || b.Tool == "" ||
		b.ManifestFingerprint == "" || b.PolicyFingerprint == "" ||
		b.CanonicalDigest == "" ||
		b.CanonicalRules == "" {
		return &OperationError{Kind: operationInvalidBinding}
	}
	return nil
}

func cloneOperationRecord(r OperationRecord) OperationRecord {
	r.Result = append([]byte(nil), r.Result...)
	r.Attempts = append([]string(nil), r.Attempts...)
	return r
}

func (s *MemoryOperationStore) Inspect(ctx context.Context, binding OperationBinding) (OperationRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return OperationRecord{}, false, err
	}
	if err := validateOperationBinding(binding); err != nil {
		return OperationRecord{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.retired(operationKey(binding), "") {
		return OperationRecord{}, false, &OperationError{Kind: operationRetired}
	}
	record, exists := s.state.Records[operationKey(binding)]
	if !exists {
		return OperationRecord{}, false, nil
	}
	if record.Binding != binding {
		return OperationRecord{}, false, &OperationError{Kind: operationBindingMismatch}
	}
	return cloneOperationRecord(record), true, nil
}

func (s *MemoryOperationStore) PutGrant(ctx context.Context, grant ApprovalGrant) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateOperationBinding(grant.Binding); err != nil {
		return err
	}
	if !validOperationText(grant.ID, grant.Issuer) || grant.ID == "" || grant.Issuer == "" || grant.IssuedAt.IsZero() ||
		!grant.ExpiresAt.After(grant.IssuedAt) {
		return &OperationError{Kind: "invalid_grant"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.retired(operationKey(grant.Binding), grant.ID) {
		return &OperationError{Kind: operationRetired}
	}
	if old, exists := s.state.Grants[grant.ID]; exists && !sameApprovalGrant(old, grant) {
		return &OperationError{Kind: "grant_conflict"}
	}
	s.state.Grants[grant.ID] = grant
	return nil
}

func sameApprovalGrant(a, b ApprovalGrant) bool {
	return a.ID == b.ID && a.Issuer == b.Issuer && a.Binding == b.Binding && a.IssuedAt.Equal(b.IssuedAt) &&
		a.ExpiresAt.Equal(b.ExpiresAt) && a.Rejected == b.Rejected && a.AllowRecovery == b.AllowRecovery
}

func (s *MemoryOperationStore) Claim(ctx context.Context, claim OperationClaim) (ClaimResult, error) {
	if err := ctx.Err(); err != nil {
		return ClaimResult{}, err
	}
	if err := validateOperationBinding(claim.Binding); err != nil {
		return ClaimResult{}, err
	}
	if err := validateClaimFields(claim); err != nil {
		return ClaimResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := operationKey(claim.Binding)
	if s.state.retired(key, claim.GrantID) {
		return ClaimResult{}, &OperationError{Kind: operationRetired}
	}
	record, exists := s.state.Records[key]
	if exists && record.Binding != claim.Binding {
		return ClaimResult{}, &OperationError{Kind: operationBindingMismatch}
	}
	if exists && record.State != OperationRetryAuthorized {
		if record.State == OperationInProgress && !claim.Now.Before(record.LeaseUntil) {
			record.State = OperationUnknown
			s.state.Records[key] = record
		}
		return ClaimResult{Dispatch: false, Record: cloneOperationRecord(record)}, nil
	}
	if exists && (record.GrantID != "") != claim.RequiresApproval {
		return ClaimResult{}, &OperationError{Kind: operationBindingMismatch}
	}
	if exists && slices.Contains(record.Attempts, claim.AttemptID) {
		return ClaimResult{}, &OperationError{Kind: operationStaleAttempt}
	}
	if claim.RequiresApproval {
		if err := s.checkGrant(claim, key, exists); err != nil {
			return ClaimResult{}, err
		}
	}
	record.Binding = claim.Binding
	record.State = OperationInProgress
	record.AttemptID = claim.AttemptID
	record.LeaseUntil = claim.LeaseUntil
	record.GrantID = claim.GrantID
	record.ApprovalExpiresAt = time.Time{}
	record.Result = nil
	record.Attempts = append(record.Attempts, claim.AttemptID)
	if claim.RequiresApproval {
		record.ApprovalExpiresAt = s.state.Grants[claim.GrantID].ExpiresAt
		s.state.Consumed[claim.GrantID] = key
	}
	s.state.Records[key] = record
	return ClaimResult{Dispatch: true, Record: cloneOperationRecord(record)}, nil
}

func (s *MemoryOperationStore) checkGrant(claim OperationClaim, key string, recovery bool) error {
	grant, exists := s.state.Grants[claim.GrantID]
	if !exists {
		return &OperationError{Kind: operationApprovalRequired}
	}
	if grant.Binding != claim.Binding || grant.Issuer != claim.Issuer {
		return &OperationError{Kind: operationBindingMismatch}
	}
	if claim.Now.Before(grant.IssuedAt) || !claim.Now.Before(grant.ExpiresAt) {
		return &OperationError{Kind: "approval_expired"}
	}
	if grant.Rejected {
		return &OperationError{Kind: "approval_rejected"}
	}
	if consumed, used := s.state.Consumed[claim.GrantID]; used &&
		(consumed != key || !recovery || !grant.AllowRecovery) {
		return &OperationError{Kind: "approval_consumed"}
	}
	if recovery && s.state.Records[key].GrantID != claim.GrantID {
		return &OperationError{Kind: "approval_consumed"}
	}
	return nil
}

func (s *MemoryOperationStore) Finish(ctx context.Context, finish OperationFinish) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if finish.State != OperationCompleted && finish.State != OperationUnknown {
		return &OperationError{Kind: operationInvalidTransition}
	}
	if finish.State == OperationCompleted && len(finish.Result) == 0 {
		return &OperationError{Kind: "missing_result"}
	}
	if finish.State == OperationUnknown && len(finish.Result) != 0 {
		return &OperationError{Kind: operationInvalidTransition}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := operationKey(finish.Binding)
	record, exists := s.state.Records[key]
	if !exists || record.Binding != finish.Binding || record.AttemptID != finish.AttemptID ||
		record.State != OperationInProgress {
		return &OperationError{Kind: operationStaleAttempt}
	}
	record.State = finish.State
	record.Result = append([]byte(nil), finish.Result...)
	s.state.Records[key] = record
	return nil
}

func (s *MemoryOperationStore) Resolve(ctx context.Context, resolution OperationResolution) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !utf8.ValidString(resolution.ProofID) || resolution.ProofID == "" || resolution.Now.IsZero() {
		return &OperationError{Kind: "reconciliation_required"}
	}
	if resolution.State != OperationCompleted && resolution.State != OperationRejected &&
		resolution.State != OperationRetryAuthorized {
		return &OperationError{Kind: operationInvalidTransition}
	}
	if resolution.State == OperationCompleted && len(resolution.Result) == 0 {
		return &OperationError{Kind: "missing_result"}
	}
	if resolution.State != OperationCompleted && len(resolution.Result) != 0 {
		return &OperationError{Kind: operationInvalidTransition}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := operationKey(resolution.Binding)
	record, exists := s.state.Records[key]
	if !exists || record.Binding != resolution.Binding || record.AttemptID != resolution.ExpectedAttemptID {
		return &OperationError{Kind: operationStaleAttempt}
	}
	if record.State == OperationInProgress && !resolution.Now.Before(record.LeaseUntil) {
		record.State = OperationUnknown
	}
	if record.State != OperationUnknown {
		return &OperationError{Kind: operationInvalidTransition}
	}
	record.State = resolution.State
	record.Result = append([]byte(nil), resolution.Result...)
	record.ResolutionProofID = resolution.ProofID
	record.ResolvedAt = resolution.Now
	s.state.Records[key] = record
	return nil
}

func validateClaimFields(claim OperationClaim) error {
	if !validOperationText(claim.AttemptID, claim.GrantID, claim.Issuer) || claim.AttemptID == "" ||
		claim.Now.IsZero() ||
		!claim.LeaseUntil.After(claim.Now) ||
		(!claim.RequiresApproval && claim.GrantID != "") {
		return &OperationError{Kind: "invalid_claim"}
	}
	return nil
}

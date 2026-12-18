package toolsy

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
)

// DepKeyBudget is the dependency map key for [BudgetTracker] used by [WithBudget].
const DepKeyBudget = "toolsy.budget"

// runEnvStore holds shared dependency maps; clones of [RunEnv] share the same store pointer.
type runEnvStore struct {
	mu   sync.RWMutex
	deps map[string]any
}

func newRunEnvStore() *runEnvStore {
	return &runEnvStore{
		mu:   sync.RWMutex{},
		deps: make(map[string]any),
	}
}

// RunEnv is the per-call execution environment: credentials, persisted state store,
// keyed dependencies (deps), and optional binding to a [Session] for in-memory state.
type RunEnv struct {
	executionProfile  ExecutionProfile
	executionManifest *ToolManifest
	preparedChecks    []func(context.Context, PreparedCall, any) error
	preparedDispatch  bool
	Credentials       CredentialsProvider
	StateStore        StateStore

	session     *Session
	store       *runEnvStore
	attachments []Attachment
	callContext CallContext
	view        RegistryViewSnapshot
	async       *registryRuntimeState
}

// RunEnvOption configures [NewRunEnv].
type RunEnvOption func(*RunEnv)

// WithCredentials sets the credentials provider on the environment.
func WithCredentials(p CredentialsProvider) RunEnvOption {
	return func(e *RunEnv) {
		e.Credentials = p
	}
}

// WithStateStore sets the persisted state store on the environment.
func WithStateStore(s StateStore) RunEnvOption {
	return func(e *RunEnv) {
		e.StateStore = s
	}
}

// NewRunEnv creates a run environment. When session is non-nil, [SetState] and [GetState]
// delegate to that session's in-memory state. session may be nil for DI-only usage.
func NewRunEnv(session *Session, opts ...RunEnvOption) *RunEnv {
	env := &RunEnv{ //nolint:exhaustruct_v5 // optional providers set via RunEnvOption
		session: session,
		store:   newRunEnvStore(),
	}
	for _, opt := range opts {
		opt(env)
	}
	return env
}

// Attachments returns runtime attachments for the current call (cloned).
func (e *RunEnv) Attachments() []Attachment {
	if e == nil {
		return nil
	}
	return cloneAttachments(e.attachments)
}

// cloneForExecute returns a shallow copy sharing deps store and session pointer with per-call attachments.
func (e *RunEnv) cloneForExecute(
	attachments []Attachment,
	async *registryRuntimeState,
	callContext ...CallContext,
) *RunEnv {
	bound := CallContext{
		Subject: nil,
		Scope:   nil,
		Metadata: CallMetadata{
			CallID:   "",
			ToolName: "",
			ViewID:   "",
			Tags:     nil,
		},
		Values: nil,
	}
	if len(callContext) > 0 {
		bound = cloneCallContext(callContext[0])
	} else if e != nil {
		bound = cloneCallContext(e.callContext)
	}
	if e == nil {
		return &RunEnv{ //nolint:exhaustruct_v5 // nil env bootstrap
			store:       newRunEnvStore(),
			attachments: cloneAttachments(attachments),
			callContext: bound,
			view: RegistryViewSnapshot{
				ID:                "",
				ToolNames:         nil,
				RequiredToolNames: nil,
				ManifestDigest:    "",
				PolicyDigest:      "",
				Reason:            "",
				Owner:             "",
			},
			async: async,
		}
	}
	return &RunEnv{
		executionProfile:  e.executionProfile,
		executionManifest: e.executionManifest,
		preparedChecks:    append([]func(context.Context, PreparedCall, any) error(nil), e.preparedChecks...),
		preparedDispatch:  e.preparedDispatch,
		session:           e.session,
		Credentials:       e.Credentials,
		StateStore:        e.StateStore,
		store:             e.store,
		attachments:       cloneAttachments(attachments),
		callContext:       bound,
		view:              cloneRegistryViewSnapshot(e.view),
		async:             async,
	}
}

// RegistryViewSnapshot returns the capability view bound to the current execution, if any.
func (e *RunEnv) RegistryViewSnapshot() RegistryViewSnapshot {
	if e == nil {
		return RegistryViewSnapshot{}
	}
	return cloneRegistryViewSnapshot(e.view)
}

// ErrMutationConfiguration identifies an unusable target or key for required mutation.
var ErrMutationConfiguration = errors.New("toolsy: invalid mutation configuration")

// Put stores a dependency in the environment's shared synchronized store.
// A DI-only NewRunEnv(nil) is valid. Nil/zero env or empty key returns INTERNAL
// with ErrMutationConfiguration. Nil values are allowed; Lookup treats them as absent.
// Referenced values remain host-owned, not universally deep-copied.
func Put[T any](env *RunEnv, key string, val T) error {
	if env == nil || env.store == nil {
		return mutationConfigurationError("dependency environment is missing its store")
	}
	if key == "" {
		return mutationConfigurationError("dependency key is empty")
	}
	env.store.mu.Lock()
	defer env.store.mu.Unlock()
	if env.store.deps == nil {
		env.store.deps = make(map[string]any)
	}
	env.store.deps[key] = val
	return nil
}

func mutationConfigurationError(reason string) error {
	return NewInternalError(fmt.Errorf("%w: %s", ErrMutationConfiguration, reason))
}

// Require returns a dependency or a [ToolError] with [CodeDependencyMissing].
func Require[T any](env *RunEnv, key string) (T, error) {
	var zero T
	if env == nil || env.store == nil {
		return zero, NewDependencyMissingError(key)
	}
	env.store.mu.RLock()
	defer env.store.mu.RUnlock()
	v, ok := resolveTyped[T](env.store.deps, key)
	if !ok {
		return zero, NewDependencyMissingError(key)
	}
	return v, nil
}

// Lookup returns a dependency and whether it was present and non-nil.
func Lookup[T any](env *RunEnv, key string) (T, bool) {
	var zero T
	if env == nil || env.store == nil {
		return zero, false
	}
	env.store.mu.RLock()
	defer env.store.mu.RUnlock()
	return resolveTyped[T](env.store.deps, key)
}

// SetState stores mutable data on the bound Session and returns an error if
// env/session is missing or key is empty. A DI-only environment has no state target.
func SetState[T any](env *RunEnv, key string, val T) error {
	if env == nil || env.session == nil {
		return mutationConfigurationError("state session is not bound")
	}
	return SetSessionState(env.session, key, val)
}

// GetState returns session-scoped data from the bound [Session] when present and non-nil.
func GetState[T any](env *RunEnv, key string) (T, bool) {
	if env == nil || env.session == nil {
		var zero T
		return zero, false
	}
	return GetSessionState[T](env.session, key)
}

func resolveTyped[T any](store map[string]any, key string) (T, bool) {
	var zero T
	if store == nil {
		return zero, false
	}
	raw, ok := store[key]
	if !ok {
		return zero, false
	}
	typed, ok := raw.(T)
	if !ok {
		return zero, false
	}
	if isNilValue(typed) {
		return zero, false
	}
	return typed, true
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Interface, reflect.Pointer, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return rv.IsNil()
	case reflect.Invalid,
		reflect.Bool,
		reflect.Int,
		reflect.Int8,
		reflect.Int16,
		reflect.Int32,
		reflect.Int64,
		reflect.Uint,
		reflect.Uint8,
		reflect.Uint16,
		reflect.Uint32,
		reflect.Uint64,
		reflect.Uintptr,
		reflect.Float32,
		reflect.Float64,
		reflect.Complex64,
		reflect.Complex128,
		reflect.Array,
		reflect.String,
		reflect.Struct,
		reflect.UnsafePointer:
		return false
	default:
		return false
	}
}

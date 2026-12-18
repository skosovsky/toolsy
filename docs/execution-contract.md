# Prepared execution boundary

For the v0.20.9 to v0.21.0 cutover, follow the [migration checklist](releases/v0.21.0/NOTICE.md) before sharing state with a rebuilt worker.

Tool builders validate and bind arguments and evaluate their typed policy before calling the execution profile. The profile receives a defensive snapshot and a handler continuation. Cache lookup, approval and operation claim happen at this boundary; no profile may replay data before current authorization. Registry authorizer/policy and Session RunPolicy remain outside and run on every call.

The handler continuation uses the bound arguments captured by the builder, not arguments edited by a profile. Policy wrappers delegate to the innermost prepared boundary. Each binder runs once; wrapper validators and policies evaluate the final handler argument snapshot before the profile, including on replay and without a profile. Where argument types differ, the wrapper validates/decodes final canonical JSON into its own declared type; it does not authorize an earlier intermediate action. Opaque proof fields must be present in the final typed value if a policy needs them. Custom tools without a prepared boundary are rejected when registering a protected profile or constructing a policy wrapper. Profiles do not authenticate domain subjects or implement a scheduler.

A wrapper applies current delivery class and metadata to fresh captured outcomes and stored replay. Replay audience is never broadened: differing stored/current audiences intersect conservatively at internal-only delivery, including model versus user targets. Changing a wrapper cannot make an old internal outcome model-facing.

`toolsy.replay_source` is library-owned replay provenance, not wrapper configuration. Policy constructors reject this key in `EnvelopeMetadata`, regardless of its value. Runtime metadata overlays must also preserve the original replay source: repeated or nested transforms cannot turn a replay into a fresh outcome. Its string value is `result_cache` or `completed_operation`. Host reducers apply effects only on fresh outcomes, never on either replay source. Metadata is provenance from a trusted execution profile, not authorization or authenticity of arbitrary custom tools.

Snapshots preserve host-owned Go types rather than JSON-round-tripping typed values. Exported struct fields, pointer/map/slice/array data and cycles are defensively copied. Opaque private state, channel/function values and pointer-key identity are host-owned: hosts must keep those immutable for the invocation and supply trusted opaque binding for state affecting authorization/action. The copier uses reflection on its own struct copy to replace embedded references, including unexported ones that promote public fields. Codec comparisons include private representation. The host supplies the domain identity. Repeated references/cycles are preserved within one cloned value, not as a universal alias graph across independently cloned components or overlapping subslices of different lengths. Slice capacity is not preserved. Delivery does not promise a deep copy of every borrowed host object; keep opaque/borrowed values immutable while they are consumed. See [result algebra and migration](migration-task41.md).

## Final input and identity in v0.21.0

`WithPolicy` sees the registry input before middleware. For authorization
of the final action use `TypedToolSpec.Policy` or a prepared policy wrapper.
Async execution snapshots the input, attachments and public context before
calling the acceptance callback. A failed acceptance starts no background work.
Argument keys and string values must contain valid UTF-8 and valid Unicode
escapes. Reject isolated surrogates before binding, and check the final
binder output again before admission or execution. An explicit U+FFFD and
a correctly paired surrogate are valid. This rule also covers custom
`ExecutePrepared` calls.
The standard decoder retains the exact validated JSON after the last
middleware. Missing keys, explicit null, zero, empty arrays and empty objects
remain distinct, including nested fields tagged `omitempty`. Schema rules
still decide which are allowed. The JSON boundary accepts one complete
document with unique decoded object names, bounded depth and node count.
Duplicates at any level, trailing data and truncated inputs fail before
dispatch. Preserve numeric tokens including 9007199254740993, 1.0 and 1e0.

Every custom `ArgsBinder` must return `ValidatedArgs.Raw` containing the
final JSON. Bind once. For example a default of ten may map omission and
null to `{"n":10}` while retaining `{"n":0}`. Apply transformations only
when the handler observes that transformed action. The binder owns its
domain validation. The library decodes the result into the declared type
with UseNumber and checks agreement with the supplied public value before
policy or profile callbacks. A missing or ambiguous Raw or a mismatch
fails validation. The handler, typed policy, prepared checks and profile
receive separate copies. Validators are reject-only. Dynamic map sanitizers
return their final map through the same bounded JSON domain.

Promoted public fields participate in the comparison and defensive copies.
Snapshots follow the concrete runtime value, including embedded pointers
behind interfaces. A decoder must initialize unexported embedded pointers
itself if encoding/json cannot allocate them. Map keys retain their identity
and must be immutable. Keep host resources outside mutable argument data.
For types with custom JSON or text codecs, including maps, slices and
arrays, the entire decoded representation
must also match private state (for example the instant in time.Time).
This includes streaming JSON methods (UnmarshalJSONFrom, MarshalJSONTo)
and AppendText. For custom binders NaN in a compared value, including a
complex component, fails validation even for two identical bit patterns.
Use unsigned integer fields for exact IEEE 754 bit patterns and convert
them inside the handler after authorization.
The sign of floating-point zero matters in codec representations and map
keys too. Use a DTO when the decoded representation cannot be compared
unambiguously. Tracing forwards the prepared capability of its wrapped tool.

A host supplying private proof fields must keep them immutable and bind any
action-relevant private state, argument metadata, call metadata, credential
revisions and hidden dependencies into its trusted operation identity and
cache partition. Use deterministic decoders. Do not derive an action from
pointer identity, backing storage or iteration order. Values without a
faithful public JSON representation require an explicit host DTO and mapping.
Use `NewInternalError(err)` for infrastructure failures in binders or validators.
Cancellation and deadlines retain their causes. Invalid inputs are correctable.

Custom tools call `ExecutePrepared(ctx, env, manifest, input, handler, yield)`
with the validated final input. Remove the old Go-value parameter. Advertise
`SupportsPreparedExecution() bool` only if every invocation reaches that
boundary and every wrapper preserves it. Use the private input passed to
the continuation. A profile may invoke it at most once during `ExecutionProfile.ExecutePrepared`.
Finish the invocation before returning. An unused continuation expires on return,
even if the context remains active. An error after an effect
requires reconciliation before retry.

The operation digest uses `toolsy.operation.input.v2` and the cache key uses
`toolsy.cache.input.v2`. Both include the exact final bytes as binary data,
including whitespace, key order and escape spelling. The operation still
binds the host digest and separate CanonicalRules. The cache still binds
the host partition. Both bind attachment order, MIME and contents.
Host dependency digests, partitions and MIME are binary-safe. Persisted
operation identifiers, including CanonicalRules, must be valid UTF-8.
Invalid identifiers fail before approval or storage. CallContext.Values
and argument metadata retain the difference between nil and an empty map. Stop
writers and migrate journal state before changing generations. Discard
old cache entries. There is no lookup under the old rules.

## Result cache

The former idempotency middleware is removed. Result caching requires an explicit host `CacheEligibility` predicate evaluated after current authorization on every attempt. Idempotence or ReadOnly alone does not prove that an old answer is reusable. False bypasses partition, store and codec completely; predicate errors fail closed with INTERNAL. The callback receives a defensive prepared snapshot; host closures/ports must be concurrency-safe. A mandatory host partition callback receives prepared context, view, manifest and canonical input. An empty partition fails closed with INTERNAL. The host owns expiry/eviction and binds data revisions, credentials, principal/scope and all relevant dependency freshness to the partition. Eligibility must prove reuse safe even if simultaneous misses dispatch twice; the cache performs no deduplication. The cache key additionally includes manifest/schema, canonical JSON arguments and attachment contents. Cache hits still bind/authorize and never dispatch the handler.

Storage contains an explicitly encoded complete result chunk. The host codec preserves typed values, effects and controls; unsupported values fail explicitly. Cache replay preserves audience, MIME, delivery class and metadata and marks the replay in envelope metadata so host reducers must not apply replayed effects again. Call correlation is rebound to the current call. Exactly one successful result is buffered until producer completion and persistence. Progress is not cached. Business-error terminals pass through unchanged without Put. Producer/consumer/control/cancellation failures never create successful entries. Missing or multiple terminals, storage/codec/limit/configuration failures are INTERNAL and are never input-correctable. Progress may already be delivered; success persistence precedes delivery.

`JSONResultCodec[R,E]` restores declared concrete JSON field types. JSON numbers in dynamic/interface fields (including result, envelope result, effects and metadata) decode as `json.Number`, preserving their numeric lexeme without implicit float64 rounding. This is a JSON representation contract, not reconstruction of arbitrary runtime types inside interfaces; hosts needing exact dynamic Go types or custom serialization semantics supply their own codec. Stored input must contain exactly one complete JSON document; trailing documents or invalid suffixes fail.

The cache is not an operation journal and does not claim atomic duplicate-dispatch protection or exactly-once remote effects. Those guarantees belong to the operation profile. Cache store/codec failures after execution do not authorize retries.

## Activation

An execution profile can be installed on a registry or on a direct-call environment. Built-in tool builders expose the prepared boundary. Wrappers must preserve that capability; unknown/custom tool chains fail closed for a configured registry profile. Middleware remains instrumentation around execution and must not bypass the prepared boundary or manufacture protected cached results.

Registry/view/Session execution starts a new invocation and clears parent-only preparation checks and envelope decorators while preserving the underlying trusted host profile. Same-attempt wrapper/async preparation retains its checks. Built-in tools clone invocation state before preparation; shared host dependencies/session remain shared. Once protected dispatch starts, direct reuse of the handler's inherited environment fails closed before child binding/handler: it is not a scoped nested executor. For a new direct Tool.Execute call supply a fresh invocation-owned RunEnv. Pass the explicitly supplied Registry/view/Session executor for nested calls so current selection, policy and budgets remain enforced.

`testdata/execution/canonical-inputs.json` declares tested representation choices: raw/proxy JSON preserves numeric tokens and missing versus null; typed int64 preserves large integers exactly; a host binder may explicitly normalize missing/null to a default while retaining explicit zero. These are not universal business default rules. `TestCanonicalInputNormativeFixtures` exercises actual builders with exact byte comparisons. `testdata/execution/provider-completion.json` demonstrates a host-owned completion fence: syntactically valid JSON prefixes do not dispatch, explicit completion then parses/validates the full accumulated call. The core parser does not manufacture provider completion.

## Structured stream result

Every NewStreamTool explicitly chooses independent results or a terminal result. Terminal schema compilation and the output limit are fixed at construction; validation state and buffered candidate belong to one invocation. The normative output fixture is `testdata/execution/terminal-schema.json`, exercised by `TestTerminalStreamContract`.

Terminal transitions are empty → candidate → successful producer completion → successful delivery. A second candidate, invalid schema, exhausted limit, producer failure or consumer interruption terminates with a distinct contract error and no successful terminal. Progress may already have been delivered and handler side effects may already have occurred. Pause is a control outcome. Independent streams promise neither terminal cardinality nor implicit aggregation.

## Approval and operation journal contract

`OperationBinding` contains opaque host identity/scope, logical operation ID, tool/schema/view/policy fingerprints and a canonical digest/rules identifier. The host authenticates issuer and provides identity, stable attempt references, trusted time and redacted description from the prepared argument snapshot. Grant issuance is a host-only port. Grant storage and operation claim share one atomic durable boundary.

The library combines the host's opaque argument/dependency binding with prepared canonical JSON and attachment MIME/bytes. Input changes therefore invalidate a grant even when the host dependency identity stays unchanged. Hosts still bind secret reference freshness and non-input dependencies affecting the action; those cannot be inferred from generic arguments.

Construct the gate with `NewOperationProfile(config)`. OperationProfileConfig names
Store, Prepare, Codec, Issuer, Clock, Lease and MaxBytes; initialize keyed fields
as in the executable example.
Nil/typed-nil Store or Codec, nil callbacks, empty issuer, nonpositive lease and
negative MaxBytes fail construction with ErrOperationProfileConfiguration. Zero
MaxBytes uses 1 MiB for both display JSON and encoded result; positive limits are
inclusive. Configuration fields are copied without calling host ports. Referenced
stores/codecs and captured callback state remain host-owned, concurrent-safe and
valid for the profile lifetime. No port is automatically closed. Issuer is an opaque
nonempty identity; it is not normalized or authenticated by construction. See the
[compiling trusted local host](../examples/approval_journal/main.go).

`OperationStore.Claim` returns either dispatch permission for a new fenced attempt, a previously completed result, an in-progress record or unknown outcome. Expiring an in-progress lease produces uncertainty, never a new dispatch. A changed binding for the same namespace/scope/operation ID is a conflict. Grant expiry, rejection, wrong issuer or mismatch refuses dispatch. Reusing a consumed grant for recovery requires its explicit AllowRecovery policy and a trusted reconciliation/downstream-idempotency decision for the same logical operation.

Recovery for an approval-bound operation requires **the original GrantID**, its
AllowRecovery policy, a still-valid approval and a fenced trusted retry-authorized
resolution. An otherwise valid fresh grant for the same binding cannot replace the
consumed original. Expiry of the original therefore blocks recovery dispatch even
after reconciliation. PutGrant does not refresh or rewrite an immutable grant.
Completed-result replay is different: it does not dispatch the handler and still
passes current policy; an expired approval is not a reason to repeat its effects.

If the original approval expires, the host owns audited reauthorization:

1. Inspect/reconcile the old binding and attempt using authoritative external
   evidence and the original downstream key. Unknown outcome, lease expiry,
   model text and fresh approval are not evidence that another effect is safe.
   Replay an already completed outcome through the current authorized executor.
2. Before creating any new intent, establish verified absence or applicable
   downstream idempotency for the proposed action. If that cannot be established,
   retain uncertainty and require host investigation. Changing an operation ID
   alone never makes duplicate effects safe.
3. Record an authenticated audit link between the old binding/attempt/grant,
   expiry and reconciliation proof and the proposed new intent. Reevaluate current
   identity, scope, policy, canonical arguments, attachments and credential
   freshness; obtain fresh approval bound to that new intent.
4. Use a new logical OperationID only for that explicitly authorized new intent.
   Preserve the original downstream idempotency key when relying on its guarantee;
   the host must verify its external lifetime/semantics. Do not replace the old
   journal record or silently reset its grant, fencing or attempt history.

This is host orchestration and audit storage, not a built-in grant refresh API,
retry scheduler or permission to redispatch an uncertain action.

`Finish` and `Resolve` are compare-and-set operations fenced by binding and attempt. Once handler execution starts, execution/validation/persistence failure without proof of the external result is unknown. Completed bytes contain a full ResultCodec outcome. A later delivery failure does not revert completed execution. Resolution is available only through the trusted host port and requires provenance; proof text supplied by a model is not authority.

Attempt IDs cannot be recycled within a logical operation, even after several reconciled retries: the journal retains all used IDs so a late worker never regains the current fencing identity. The last trusted resolution proof identifier/time remain recorded across the next claim. Infrastructure failures expose `OperationStoreError`, separately from approval/binding decisions and dispatched-handler `OperationOutcomeError`; detailed causes are host diagnostics, not model-facing text.

`Inspect` is a host-only non-mutating read; it never claims/reserves/consumes or advances a lease. Host continuation errors carry a binding/attempt or uncertain record. `ReconcileOperation` reads that binding and calls a trusted host `OperationReconciler` only for unknown or expired-in-progress state. The callback returns evidence, not a target binding: resolution is fenced to the inspected identity/attempt. No handler is dispatched by inspection or reconciliation. Completed outcomes are replayed only through the current authorized execution boundary, not returned as model output by this host port. Callback failure is a distinct `ReconciliationError` and leaves journal state unchanged.

The normative state table is `testdata/execution/operation-transitions.json`. `MemoryOperationStore` implements atomic grant/claim, binding checks, fencing, lease uncertainty and trusted reconciliation. `OperationProfile` buffers one terminal result, persists it before delivery and requests host approval without executing the handler. The host preparation callback must provide a nonempty dependency digest (including secret reference identity) and a redacted description of the same prepared action. A fixed digest suffices for invariant dependencies. The library binds arguments and attachments independently, preserving binary host digests, cache partitions and MIME bytes. Grant issuance and resolution are host-only authority; proof text is provenance, not authentication.

The memory store is not durable. `adapters/execution/filejournal` provides a bounded local durable adapter on Linux/macOS using advisory interprocess locking and file/directory sync. Reopen, concurrent independent handles and subprocess claim tests exercise recovery and claim atomicity. A separate process exits after writing an external-effect receipt but before result persistence; recovery refuses blind dispatch and replays only a trusted reconciled outcome. The state-table fixture is exercised by `TestOperationNormativeTransitions`. `TestOperationTerminalStreamFailureAfterEffectRemainsUnknown` composes the actual terminal builder with the operation profile: invalid/duplicate/aborted terminal after an effect remains unknown and never re-dispatches on repeated delivery. `TestApprovalUsesCanonicalRedactedSnapshotAndSecretFreshness` verifies that redacted UI describes normalized arguments and rotating the host's opaque credential revision invalidates an existing grant. These fixtures demonstrate the supported local claim/recovery contract, not universal remote effect certainty. Current task41 checklist evidence is indexed in [the documentation audit](task41-documentation-checklist.md); whole-candidate acceptance is a separate gate.

## Executable result boundary

Built-in builders compile output schemas at construction and validate successful JSON result bytes before a profile can persist them and before delivery, including replay. Validation failure after an action remains uncertain under the operation profile; it never authorizes redispatch. Independent streams validate each JSON result without promising cardinality. Terminal streams additionally retain their producer-completion/cardinality contract. The [result contract](result-contract.md) defines representations, exceptions and clear-break migration.

## Claimed attempt diagnostics

OperationOutcomeError reports an unknown outcome after claim: dispatch may have
occurred. DispatchInvoked records only whether the local profile called its
continuation, without proving an external effect or authorizing claim rollback.
Even context/lease/approval checks failing before invoke leave the claimed attempt
unknown under the existing fenced recovery contract. Typed post-handler contract
errors retain ResultContractError phase/cause and never authorize input repair.
A completed persisted result remains completed after delivery failure.

## Host dispatch composition

The [host dispatch contract](host-dispatch-contract.md) and
[runnable recipe](../examples/host_dispatch) show one host scheduling owner, native
call correlation, full outcome classification and audience-safe model projection.
The [migration guide](host-dispatch-migration.md) describes caller glue changes;
[optional semantic fixtures](../examples/host_dispatch_integration) exercise actual
consumer APIs without importing them into core.

Fresh built-in result producers now reject `toolsy.replay_source` in envelope
metadata with `ResultContractError.Kind == "reserved_replay_metadata"`. Only the
execution profile replay path may attach this reserved key. Remove it from handler
results; an external effect preceding rejection still requires reconciliation.

## Offline cutover from v0.20.9

The storage generation is `toolsy.journal.v2`. Its JSON object has required
`format`, `active_records`, `active_grants`, `active_consumed`, `retired` and `retired_sha256`
members. Verify the lowercase SHA-256 over Go encoding/json.Marshal of the
retired map even when it is empty. This detects accidental loss of exclusions. A retired operation key is the literal prefix `operation:` plus the
JSON tuple of namespace, scope and logical ID. A retired grant uses `grant:`
plus its original ID. Values are the SHA-256 of the original operations.json bytes in the archive.
Check each archived checkpoint separately against the inventory.
These permanent exclusions prevent both dispatch and result disclosure.
No previous outcome or grant is active in the new generation. Renamed active
maps prevent a v0.20.9 reader from treating a new journal as an empty store.
Missing maps, unknown formats and mismatched links are errors.

Each current binding separately requires `input_rules` equal to
`toolsy.operation.input.v2`. Host CanonicalRules is independent. Never infer
presence, an attachment or permission from an older digest. The cache uses
`toolsy.cache.input.v2` exclusively. Discard old cache data after the rollback
window. A host storage adapter must enforce the same exclusions before both
approval issuance and claim, retain them across all snapshots and transactions,
and preserve the complete original history separately for authenticated audit.

Stop all readers and writers. Reconcile each started action with the old
executor and authoritative downstream evidence. Unknown, in-progress and
retry-authorized records block this cutover. Keep completed and rejected
records, even if their grants have expired. An unused approval never becomes
a new permission. Require verified absence of an effect or proven downstream
idempotency with a stable key. A host may issue a new approval only for a
separately identified intent under current authority. Record the link to the
old operation and grant, evidence reference, current subject and scope, new
OperationID and new grant ID. Preserve the original downstream key when relying
on idempotency. Never change IDs to evade a dispatch exclusion.

For each checkpoint supply an independently authorized current binding from
the host registry and the current budget decision. The converter verifies
both copies of the old binding, recomputes the source view ID, and converts
an identified null list only with the empty manifest digest and no required
tools. The new list is empty, with an ID recomputed over an explicit array.
Reject an already converted empty array in the source. A root binding stays root.
Require the complete serialized binding in both the source and the host plan. An omitted view, ambiguous identity or disagreement
with current authority blocks transfer. Retain the state payload and codec
version. The host must hydrate it with its actual codecs before switching,
re-fetch rights and RunPolicy, and reserve the remaining budget against
durable counters. Refuse zero remaining calls before constructing a session.
`WithMaxCalls(0)` is unlimited. Checkpoints carry neither budgets nor authority.

Follow the [local offline procedure](../adapters/execution/filejournal/README.md).
Rollback before the first new write restores the entire previous generation.
After any new write or uncertain outcome, stop all processes and reconcile the
delta against the systems that performed the effects before deciding recovery.

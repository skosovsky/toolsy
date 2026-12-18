# Host dispatch contract

This recipe is an ordinary host application. Toolsy owns tool preparation and
execution, not model iteration, scheduling, authentication or recovery policy.
The executable reference is `examples/host_dispatch/recipe`; concrete consumer
adapters live in the separate `examples/host_dispatch_integration` module.

## Inputs and ownership

| Input | Owner | Rule |
|---|---|---|
| CallID | Provider | Nonempty original correlation; unique in an admitted batch |
| OperationID | Host | Stable for redelivery of one intent; distinct for new intents, even with identical arguments |
| AttemptID | Host | Nonempty fresh fencing attempt, independent of CallID |
| ActivityIdentity | Host | BYOT comparable type, nonzero; stable within a continuation |
| Subject / Scope | Host | BYOT authenticated values, never extracted from model text |
| GrantID | Trusted issuer | Bound challenge only; never sourced from provider content |
| Tool / raw args / attachments | Provider + host | Bounded by execution policies; exact JSON transferred without floating point conversion |
| Policy / dependency fingerprint | Host | Current trusted identity, recomputed on resume |

The host snapshots request bytes before invocation. The supplied view creates the
Session and supplies the exact source manifests. A capability is visibility, not
an authorization grant. Source schemas remain admission contracts; provider
lowering must not replace them. The recipe's structural preflight does not run the binder. A provider
batch must already conform to its advertised source schemas at admission.
A binder alias outside that contract is unavailable to that provider. Final schema and policy checks
belong to the prepared execution path. A binder is not an effectful activity.

## Admission and transitions

`Dispatch` accepts sequential batches only. It checks all identities, membership
and valid raw JSON before the first handler. Text identifiers must be UTF-8.
Activity values must be comparable, nonzero and equal to themselves. Dependency
fingerprints and mapped activity keys may be binary. Raw JSON must be a single
document within the core depth and node limits, with valid Unicode and unique
object keys. This check does not run the binder or infer a schema. Duplicate call, operation, attempt
or activity identities within a batch are rejected. Redelivery uses a separate
batch. A second concurrent call on the same dispatcher is rejected; independent
hosts rely on the journal's atomic claim, not that local barrier. The host must
not concurrently schedule a second effect outside this dispatcher.

| Priority | Observed state | Host decision | Next dispatch / model result |
|---|---|---|---|
| 1 | Unknown outcome or in-progress journal record | uncertain | Neither; inspect/reconcile using trusted evidence |
| 2 | PendingApproval | approval | Neither; persist challenge and authenticate approver |
| 3 | Halt / Pause / Yield / HostEvent | halt / pause / yield / host_event | Neither; route to trusted host |
| 4 | Infrastructure failure | fault | Neither; diagnostics remain host-only |
| 5 | Policy/capability deny | deny | Stop; fixed error projection only for model audience |
| 6 | Correctable schema/args error | correction | Stop; explicit future correction, no automatic retry |
| 7 | Business error | business_error | Stop; fixed error projection only for model audience |
| 8 | Completion halt / silent_yield | halt / yield | Stop; no automatic model turn |
| 9 | Successful continue | continue | Next sequential call permitted; audience/MIME checked first |

Unrecognized control, status, completion, replay provenance, audience or MIME
fails closed. Empty/noop success is represented explicitly. Host outcome and
infrastructure error remain separate, preserving partial results and progress.
The example's model projection deliberately omits progress, effects, controls,
typed objects and diagnostics. JSON results are not double encoded; text is JSON
quoted; binary requires a separate host renderer and is unsupported here.
Internal/user-only payloads have no model projection, including business errors.

Fresh built-in producers reject the reserved replay metadata key before result
persistence/delivery. Custom tools/profiles must implement that ownership contract;
arbitrary tool metadata is not authentication. Only host-trusted prepared tools
and execution profiles belong in this full-lifecycle profile.

Effects are delivered to a trusted host reducer for fresh outcomes only; trusted
`result_cache` and `completed_operation` provenance suppress repeated effects.
This demo does not promise exactly-once reducer application across crashes. A
production host needs an atomic reducer/outbox boundary for that guarantee.
Reducer failure stops scheduling and does not authorize a repeat tool dispatch.

## Approval and recovery

The operation profile receives the prepared canonical arguments and authenticated
context. Its binding covers subject/scope, tool, manifest/view/policy fingerprints,
args and attachment bytes plus host dependency identity. The host maps
subject, scope and activity to two authenticated UTF-8 identities and a stable
nonempty activity key. Include private fields that distinguish activities.
The recipe encodes this key and DependencyFingerprint as separate binary
strings under `host-dispatch.activity.v2`. Description derives from
the same snapshot. Editing any bound value invalidates the grant. Current policy
is reevaluated before dispatch and before completed replay. Two authorized resume
attempts may cause at most one handler invocation.

After delivery loss: `Inspect` confirms completed state without executing or
revealing a model payload; replay is obtained through the current Session with a
fresh AttemptID and the same OperationID. Keep CallID on continuation. Unknown/in-progress never causes
blind dispatch. Trusted reconciliation requires external evidence; neither a
lease expiry nor a model assertion proves absence of an effect. Local journal
reopen tests demonstrate local durability, not distributed exactly-once effects.

## Supported profiles

| Profile | Supported | Limits |
|---|---|---|
| OneShot single call | Yes | Full outcome returned; caller owns any continuation; no automatic recovery |
| Sequential dispatch with prepared typed tools | Yes | One scheduler; explicit controls and completion |
| Concurrent batch on one dispatcher | No | Admission refusal before dispatch |
| Binary model delivery / unknown protocol fields | No | Explicit host delivery failure |
| Raw convenience ToolInvoker for full lifecycle | No | Does not carry native identity/full outcomes; simple JSON tools only |
| Model-issued approval / implicit retry | No | Host-only authority |

## Evidence index

AC1–AC7: recipe contract/operation tests, including durable reopen and fault
injection. AC8: runnable provider-neutral main and real consumer semantic fixtures.
AC9: module-wide race/lint and both dependency modes.

## Consumer acceptance contract

Prompty owns projection, complete response admission and stop decisions.
Before dispatch require an intact assistant turn and continuation state.
AdmitToolCalls checks all source arguments, even the last, before any
binder or effect. Reject a second numeric id supplied as "bad", a refusal,
an incomplete response or lost required state with zero handlers. Preserve
9007199254740993. Guardy owns cleanup and validation. Keep safe in Value
and Raw, exclude the original secret from metadata and history. Reject
incompatible final schemas before the handler. Preserve cancellation and
both direct and wrapped deadline errors. Toolsy validates prepared arguments
per action. There is no rollback of earlier completions. Check both the Go
error and ToolOutcome.ExecutionError before using a result. Keep a single
ordered assistant turn and matching tool results for continuation.

Flowy owns Activity and durable continuation. The application authenticates,
authorizes, allocates independent business IDs, binds the actual activity
identity to the operation and original call, and owns transaction boundaries,
reconciliation and delivery. A resume token locates state and conveys no
approval. Routery owns the stream permit until Lifetime finishes. A failed
read permits no second opening. Keep twelve concurrent contexts separate.
Cancellation before dispatch yields zero handlers.

| Fixture | Required outcome |
| --- | --- |
| Payroll 2026-10 | Two turns, one read for req-42, wages:oct:r3 actual 22000, impact -2000, profit delta +3000 |
| Wrong tool, period, extra call, early cancellation | One turn, zero reads, no report |
| Missing row | One read, no second turn or report |
| Refusal, incomplete, wrong sign or source, truncated JSON, late cancellation | Two turns, one read, no report |
| first and second pending batch | One approval challenge, zero effects until a verified grant, only the first call may proceed on that grant |
| Lost delivery, same request | One initial effect, two Resume deliveries after restart, one total effect, provider-original retained with host-intent and the original ActivityIdentity, fresh AttemptID on replay |
| Linked new request | Only a trusted link to host-intent allows recovered-provider in the reply. Keep provider-original in the host record |
| Lost receipt | Reconcile the original downstream key. No blind retry or delivery on uncertainty, cancellation or failed checkpoint |
| Document with lookup | Two authenticated deliveries of the same clarification, one recalculation at the new version, no cross-period acceptance or change to actual P&L from scenarios |
| Approval dialogue | After lost delivery and two resumes, one application and one notification with separate receipts, zero visits until the doctor decides. Reading receipts requires current rights and no new action |

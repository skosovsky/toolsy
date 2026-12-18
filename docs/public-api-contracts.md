# Public execution entry-point contracts

This map is the current reference for execution boundaries and their public
entry-point families. Helper options configure these same contracts; they do not
create a separate execution or authority path. Tool manifests expose input/output
schemas and audience/control/effect hints. A hint never grants business authority.
Host-provided implementations must satisfy their declared ports, own credentials,
lifetime and synchronization, and cooperate with context/owned IO interruption.

| Entry-point family | Input and authoritative output | Authority, failure, cancellation and lifecycle reference |
| --- | --- | --- |
| NewTool / NewTypedTool | BYO args/results/effects; reflected or explicit executable schemas; typed original value is distinct from final wire bytes | [Result](result-contract.md), [prepared execution](execution-contract.md); pre-dispatch input repair differs from post-handler failure; schema compiled at construction |
| NewProxyTool / NewDynamicToolFromSpec | Explicit local schema; raw exact JSON or lossless decoded json.Number values | [Prepared/input contract](execution-contract.md), [result representation](result-contract.md); bounded parser, no external schema resolution, no hidden repair retry |
| NewStreamTool / generated stream factories | Explicit independent-results or terminal-result contract; progress is not business result | [Structured stream](execution-contract.md#structured-stream-result), [generator](generator-contract.md#streaming-and-host-async-composition); consumer/producer failure prevents terminal success; cooperative producer cancellation |
| AsAsyncTool | Host background timeout/collection cap/callback; accepted scheduling differs from terminal completion | [README async](../README.md), [generator async](generator-contract.md#streaming-and-host-async-composition); host owns completion/error observation and registry Shutdown; parent cancellation detached by async contract |
| RegistryBuilder.Build / Registry.Execute / views / Session.RunCall | Manifest catalog, input JSON plus trusted typed call context, ToolOutcome/chunks | [Prepared execution](execution-contract.md), [policy gates](policy-gates.md), [result/control](control-contract.md); current policy before dispatch/replay, no scheduler or implicit retry |
| NewPolicyTool / WithPolicy / requirements / budget gates | WithPolicy and registry requirements use pre-middleware input. NewPolicyTool evaluates final bound arguments. Budget gates control admission through host ports. | [Gate contract](policy-gates.md); required nil dependency rejects; callback effects are host owned; current authority on replay |
| NewResultCache / NewOperationProfile / ReconcileOperation | Prepared intent, explicit eligibility/partition, codec, approval/claim/fence and trusted reconciliation | [Execution/cache/journal](execution-contract.md); persistence/replay source not new effects; unknown outcome never grants redispatch; original recovery grant invariant retained |
| NewSession / Rebind / ExportSnapshot / ImportSnapshot / codecs | Atomic immutable invocation configuration; state+binding snapshot, not workflow continuation; BYOT values and borrowed ports | [Session/DI reference](../README.md#session-state-and-runenv-di), [prepared snapshot boundary](execution-contract.md); host values need synchronization; codecs frozen/snapshot callbacks outside state lock; external StateStore not included |
| Put / Require / Lookup / state mutations | Typed dependency or session state boundary; required writes return errors, optional reads explicit | [Session/DI](../README.md#session-state-and-runenv-di), [task41 migration](migration-task41.md); no nil-env/session silent required mutation and no global value deep-copy promise |
| Control constructors / YieldControl / historycodec | Neutral typed Pause/Yield/Halt/host event; explicit audience/delivery/replay transcript | [Control](control-contract.md), [historycodec](../historycodec/README.md); host interprets event, payload has no executable authority; transcript is not a typed cache codec |
| MCP SDK import / export | Owned SDK snapshots; bounded adapter admission; scoped prepared execution | [MCP contract](../mcp/README.md); SDK protocol ownership, documented dependency limitations, generation revocation and borrowed session disposal |
| Remote agents bridge | Supported task/terminal reference and custom SSE/cancel extension | [Remote bridge](remote-bridge-contract.md), [agents](../agents/README.md); accepted task not completion; diagnostics not automatic scheduler/cancel confirmation |
| OpenAPI / GraphQL / gRPC adapters | Bounded supported source schema/discovery → tool manifests; host outputs/credentials/connection | [Schema adapters](../contracts/README.md), module READMEs; unsupported shapes fail closed, causal transport errors, owned HTTP pools vs borrowed gRPC connection |
| Toolkit AsTools / cleanup factories / configured ports | Each toolkit's concrete input/result DTO and final wire/source/item bounds | [Eleven toolkit contracts](../toolkits/README.md) and linked module READMEs; host ports/provider effects owned by host, zero/negative/nil constructor semantics explicit, cleanup owns idle pools only |
| exectool.New / Sandbox.Run / backend constructors | Language/code/env/files → exact RunResult; effect/cleanup failure carries RunOutcomeError | [Exec](../exectool/README.md), [sandbox result](sandbox-result-contract.md), [deadlines](sandbox-deadlines.md); selected capability policy, no generic isolation or hard foreign callback preemption |
| toolsy-gen / release CLI | Bounded manifests → generated files; tracked isolated checkout → exact release artifacts/ref train | [Generator](generator-contract.md), [current installation](README.md#installation-and-module-alignment), [release proof](task41-documentation-checklist.md#7-release-artifacts-and-checkout); generation recovery diagnostics vs completed commit cleanup; publish is explicit host action |

For concrete module paths/install alignment see the [current index](README.md).
A public custom Tool/port can advertise a different schema, but the host must
validate its construction, output and prepared capability before protected use.
This table does not turn arbitrary custom implementations into trusted built-ins.
Schema/source limits and cooperative callback ownership remain part of each
linked module's contract, rather than an unenforceable universal guarantee.

## Input admission before whole-batch dispatch

`AdmitInput(ctx, tool, trustedCallContext, input)` returns a defensive `ToolInput`
with canonical JSON from the same input stage as dispatch. It supports
`NewTypedTool` (default extractor or custom `ArgsBinder`, then `ArgValidator`)
and `NewDynamicToolFromSpec` (decode, schema, object check, then `ValidateArgs`).
Admission returns the same final bytes used at dispatch for the same inputs.
The standard path retains the source bytes. Binders supply matching final
`Raw` and `Value`. The comparison covers promoted public fields and the
internal representation of any type with a JSON or text codec, including named containers. Snapshots isolate
promoted fields even when a decoder creates an embedded pointer behind an interface. Dynamic sanitizers must produce a schema-valid JSON map
with `json.Number` for numbers. See the [execution contract](execution-contract.md).

Known native wrappers forward internally: logging, recovery, budget, truncation,
error formatting, async, and manifest overrides. Their execution behavior is not
run by admission. An override still uses its underlying constructor's binder and
schema, just as dispatch does. The limit is 64 inspected layers including the base tool.
Delegating wrappers such as WithTracing pass the supplied context along
so the entire chain shares this limit. Nil tools,
cycles, excessive chains and unsupported tools return
`ErrInputAdmissionUnsupported`. `NewTool`, `NewStreamTool`, raw/proxy constructors
and `NewPolicyTool` currently have no separate admission stage and return that
error. Custom opaque tools and wrappers must implement `InputAdmitter` explicitly.
`ChainUnwrapper` alone is insufficient: a wrapper that changes input in `Execute`
must apply the same transformation in its admission port or reject admission.

The host can check every slot before starting any handler. It retains the original
inputs for dispatch; the returned canonical snapshot is informational, and feeding
it back to a non-idempotent binder could apply its transformation twice:

```go
// slots contain the resolved tool, its ToolCall, and trusted host context.
for _, slot := range slots {
    if _, err := toolsy.AdmitInput(ctx, slot.Tool, slot.Call.CallContext, slot.Call.Input); err != nil {
        return err
    }
}
for _, slot := range slots {
    if err := registry.Execute(ctx, slot.Call, yield); err != nil {
        return err
    }
}
```

See the executable package-external `ExampleAdmitInput` for an invalid second slot
that prevents the first handler, and a valid batch that runs only in phase two.
This API adds no batch executor and promises no batch transaction or atomicity.
Admission never invokes handlers, operation `Claim`, execution profiles, controls,
budget tracking, typed policy, scope authorization or registry hooks. Success is
not a grant, `PreparedCall`, cached binding, or reusable dispatch continuation.
Normal dispatch repeats binding, validation and current authorization using its
actual arguments and trusted context, even when the `CallID` is unchanged.

Binders, schema/custom validators and custom admission ports may perform I/O or
have effects: the SDK cannot prove callback purity. Hosts must keep these callbacks
repeatable and free of business effects, and retain synchronization responsibility
for host-owned mutable state. Input and context metadata snapshots protect ordinary
JSON/typed mutable values, not arbitrary resources or closures. Canceled contexts
are rejected before callbacks and after successful callbacks; callback validation
errors retain the dispatch input-stage error mapping. Callback panics propagate to
the caller, including through `WithRecovery`; Registry panic recovery belongs to
execution and is not invoked here.

Consumer migration should remove duplicate binder attachment and manual wrapper
walking only for these supported constructor/native wrapper paths after updating
to the verified release recorded in the input-admission task. Custom wrappers need
the explicit port first; raw passthrough is not a validation success. Core adds no
Guardy/Prompty imports and does not own Kosmify's batch orchestration.

## Registry view authority and persistence

`Subset()`, a nil or empty variadic list and a view with omitted, nil or
empty `ToolNames` select zero tools. Duplicate names select a single tool.
An unknown name or a missing `RequiredToolNames` member fails construction.
Use the root directly for full access, or explicitly select `reg.ToolNames()`.
Only the executor selects the catalog. `NewRunEnv(s)` supplies state and
dependencies. It cannot narrow a root call or grant a view any extra tools.

`RegistryView.Execute`, `ExecuteIter` and `ExecuteBatchStream` enforce the
same view and registry policies. A batch can return nil while delivering
one `IsError` chunk per forbidden call. A consumer abort cancels siblings.
The root and its views share shutdown and background work tracking.
Use sequential `Session.Execute` calls for run policy and attempt accounting.
A `RunPolicy` rejection consumes no attempt. A registry or view denial
counts toward the limit because session admission has already succeeded.
An empty `AllowedTools` adds no filter. `CatalogRequiredTools` checks presence
at construction. Neither field revokes the capabilities of a view.

A real view carries a content-derived ID and a sorted list of visible names.
An empty selection serializes as `"tool_names":[]`, including both copies
in a checkpoint. A root binding has a zero view with no ID. An identified view requires
an array for `tool_names`. During an offline write pause, migrate legacy
`tool_names:null` for verified empty views and their binding copies. Keep
the root's zero view unchanged. Preserve `required_tool_names:null` when
there are no required names. Changing that field to `[]` changes the ID.
A changed ID, conflicting bindings or a different manifest digest prevent
restoration. `RestoreView` checks the view policy ID against its digest and
uses the current root. A session checkpoint additionally checks the root
policy digest and registered state schema digest. A digest identifies
content and does not authenticate stored data.
Read permissions and limits from a trusted current source before dispatch.

View snapshots, checkpoints, their stored bindings and session snapshot
envelopes use exact JSON keys. Unknown and duplicate envelope keys fail
decoding. The state payload remains codec-owned. Use named fields such as
`View toolsy.RegistryViewSnapshot` and `Checkpoint toolsy.SessionCheckpoint`
inside host records. Anonymous embedding promotes their `UnmarshalJSON`
methods to the host and can send the whole record to the nested decoder.
Move host fields outside the stored object before upgrading.

The ID covers the sorted, deduplicated visible names. Older snapshots with
repeated selections can have different IDs despite identical visibility.
Migrate references and both bindings together while writers are stopped.
The root and every view share a single admission boundary and drain signal.
A canceled Shutdown stops waiting, keeps admission closed and lets another
caller wait for the same outstanding executions.

View identity strings must be valid UTF-8 before hashing. Stored bindings
and views reject malformed UTF-8 and unpaired surrogate escapes before JSON
decoding can replace them with U+FFFD. A literal U+FFFD remains valid.

Use named fields for stored SessionBinding values as well. JSON marshaling
of a view or binding rejects invalid UTF-8 before encoding. Anonymous Go
embedding promotes MarshalJSON and can silently omit adjacent host fields.
Decode a legacy flat record with a host-owned wire struct, then store each
Toolsy value in its own named field before starting the new writer.

Policy IDs must be valid UTF-8. To keep the digest format unambiguous, raw
NUL separators are forbidden in manifest name, description, version,
completion policy, memory access mode, state slot key and state schema ID.
Tags, schemas and permissions must encode losslessly as Unicode JSON.

A standalone `SessionBinding` uses the same decoder as both bindings inside
a checkpoint. Input and output schema maps are checked when first encoded.
Proxy schema bytes must be valid Unicode JSON before normalization. A host
that implements its own marshaler owns the fidelity of its returned JSON.
The digest covers the emitted manifest. Use the standard Go 1.27.5 build
with `encoding/json/v2` and `encoding/json/jsontext` enabled by default.

Typed input and result generation checks registered types and formats,
property names and descriptions before the schema library marshals them.
Toolsy checks its additional description and enum tags before compilation.
Malformed Unicode fails construction, including in nested generated schemas.

Keep custom tool manifests stable after registration. Catalog construction checks each manifest name against its registration key,
including when two tools swap names. Session creation checks the resulting
digest against the view before freezing codecs. Rebuild the registry and view for a changed contract.
The session does not monitor later mutations of host-owned tools.

StateSchemaDigest compares registered slot identities. With
`RegisterFromPrototype`, a package and type name alone cannot distinguish
local types with the same name, or a layout change under an existing name.
Supply `WithStateSlotSchemaID` for persisted slots and change it on every
incompatible change to the encoding or meaning of a value. Test the old
checkpoint against the new schema before reopening writers.

`Session.Execute`, `Session.ExecuteIter` and `Session.RunCall` share run
policy and attempt accounting. A local failure of the authorizer installed
with `NewAuthorizerPolicy` produces a nonretryable `POLICY_DENIED`. Its
underlying cause remains available through `errors.Is` in Go. The adapter
uses a generic wire reason. With a live caller, a timeout, control sentinel
or stream abort inside that cause cannot suppress the iterator error or
replace a batch denial with a control signal. Caller cancellation and
consumer abort still interrupt delivery. A denied policy decision keeps its
host-supplied code even when propagated by a nested handler. An approval
error inside the authorizer's diagnostic chain cannot initiate an MCP
interaction. Check `IsControlError` before interpreting an approval signal
with `errors.As`. For a nonretryable denial, the wire message and summary
use the decision’s safe message or reason without suggesting a retry.
Only put client-visible information in those fields. Keep diagnostics in
`Decision.Err`. A matching in-process error envelope retains that cause
through `WithErrorFormatter`, `RunCall` and terminal streams. JSON alone
carries the public decision fields without the Go cause. For structured
tool errors, `Chunk.ToolEnvelope()` and `RunCall` use the wire fields if the
typed error disagrees. This comparison uses decoded values including
`message`. Reordering object keys or indenting both copies of the JSON
preserves the local cause. `Envelope.Raw` must still match `Data` byte for
byte. Invalid UTF-8 runs in decision fields become U+FFFD before delivery.
An outer `NewInternalError` keeps its own code and
cannot turn a nested denial into an approval request.

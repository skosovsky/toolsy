# Migrating host glue to full dispatch

For the v0.20.9 to v0.21.0 cutover, follow the [migration checklist](releases/v0.21.0/NOTICE.md) before sharing state with a rebuilt worker.

The `recipe.Profile` identity callback now includes activity. Custom tools must
remove the Go-value parameter from `ExecutePrepared` as described in the
[prepared execution contract](execution-contract.md). Fresh built-in producers reject
`toolsy.replay_source` in envelope metadata: remove that key from handler results.
Only execution profiles may attach replay provenance. `Chunk` now has a private
invocation-local replay snapshot; replace positional `Chunk{...}` literals with
keyed fields such as `Chunk{Event: toolsy.EventResult, Data: payload}`. The private
snapshot is not serialized and is not an approval credential. Forward genuine
child replay chunks unchanged; modifying their payload/effects/envelope invalidates
that provenance.

Do not manufacture replay metadata to
suppress effects. This is a behavior break; a rejected result after an external
effect remains uncertain under the operation profile and needs reconciliation.

Change the code that translates native provider
calls into tool execution and the code that schedules the next effect.

Before, a convenience port often does this:

```go
outcome, err := session.RunCall(ctx, toolsy.ToolCall{
    ToolName: name, Input: toolsy.ToolInput{ArgsJSON: rawArgs},
})
return outcome.Result, err
```

This loses provider identity and business errors returned with nil infrastructure
error. Returning a pause error does not stop a caller's independent batch loop.

After, copy the original native call ID and use a trusted host request:

```go
req := recipe.Request[Subject, Scope, Activity]{
    CallID: providerCall.ID, Tool: providerCall.Name, Args: json.RawMessage(providerCall.Args),
    OperationID: storedIntent.ID, AttemptID: freshAttemptID,
    ActivityIdentity: storedActivity, Subject: authenticatedSubject, Scope: currentScope,
    GrantID: authenticatedGrantID, PolicyFingerprint: currentPolicyFingerprint,
    DependencyFingerprint: currentDependencyFingerprint,
}
results, admissionErr := dispatcher.Dispatch(ctx, []recipe.Request[Subject, Scope, Activity]{req}, false)
```

Use manifests from `dispatcher.Manifests()` for prompt tool declarations. Serialize
the source schema, preserving dialect and exact-number semantics. Do not infer it
again or turn visibility/capabilities into authorization. Install `recipe.Profile`
in the registry before creating the restricted view/Session; see the runnable
example for actual setup. Change the identity callback to accept activity
along with subject and scope and return a third string, the activity key.
Use a stable one-to-one encoding of your activity type, including any private
identity fields. Reconcile outstanding actions before switching rules.

Handle admission failure before any effects. Each Result retains Outcome and Err;
process its Decision before scheduling another tool or asking the model again.
Only continue permits the next sequential invocation. Approval/pause, uncertain,
yield/halt and fault return control to the host. Deny, correction and business
failure are separate outcomes with no implicit retry. Serialize only Result.Model;
a nil projection is intentionally not model-deliverable. Progress, controls,
effects, raw errors and diagnostic causes belong to trusted host consumers.

New intents receive fresh OperationIDs even if name+args are identical. Redelivery
retains the stored OperationID and ActivityIdentity, with the original CallID and a fresh attempt. Only a proven new provider request receives a new CallID.
Approval must come from an authenticated issuer bound to the prepared challenge.
Edited arguments or changed subject/scope, tool/schema/view/policy or dependency
identity require new authorization; an old grant is not reusable authority.

After a delivery failure, Inspect is a read-only host diagnostic. If completed,
obtain replay through the currently authorized Session. Never serialize the raw
journal record to the model. Unknown/in-progress requires trusted reconciliation
against external evidence, not a blind handler retry or replacement grant.
Suppress reducer effects on trusted replay provenance. Add an atomic reducer/outbox
boundary if effects must survive host crashes without duplicate application.

The optional integration module shows actual native call mapping, scoped schema,
guard decisions and durable activity recovery. Keep caller-specific dependencies
there or in your own application; they do not become core dependencies. Existing
one-shot helpers remain usable for their simple JSON contract; switch full lifecycle
callers to one host execution owner.

## Replacing application bridges

Replace the old mapping from provider ID to operation, activity and attempt
in one cutover. Persist their association before the external write. Stop
writers and reconcile unknown effects before migrating journals or checkpoints.
Keep a stable downstream key. Reauthenticate every delivery and require a
fresh trusted grant where needed. A replacement provider request must have
an application-verified link to that stored intent. Never infer this link
from equal arguments. A resume of the original turn retains its original ID.

Replace the ID-less invoker loop with one explicit dispatcher. Check transport
and terminal status, validate continuation and admit the entire batch against
the source schemas before giving it to the recipe. Stop on the first approval,
execution error or other non-continuing decision. Replace unsafe history before
persistence or projection. Use exactly one execution path for each item, through
Activity when durable or through the direct session otherwise. Do not run a
second scheduler or duplicate the operation journal.

In the optional module replace `Requests(response, mapper)` with
`Requests(ctx, exec, response, allocate)`. Pass the same scoped execution
used for the model call. Move business identity allocation to a zero-argument
function returning a trusted request and error. Requests copies native ID,
name and arguments after batch admission. Allocation is provisional. Handle
abandoned reservations when a later allocation or Dispatch preflight fails.
Current authorization still runs per call, including receipt reads.

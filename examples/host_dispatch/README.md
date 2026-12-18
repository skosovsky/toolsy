# Host dispatch recipe

Run `go run ./examples/host_dispatch` from the repository root. The local trusted
operator receives a bound approval challenge, approves that exact action, executes
an exact integer write and redelivers it with a new provider correlation. Only the
fresh execution prints a reducer effect. No provider credentials are required.

`recipe` is host application code: BYOT Request carries provider CallID separately
from OperationID, AttemptID and ActivityIdentity, plus trusted subject/scope and
current policy/dependency fingerprints. Its identity callback supplies the
authenticated subject, scope and a stable activity key. Here the key is the
entire activity identity. For a composite type encode every distinguishing
field, including private ones. The caller supplies a restricted view;
that same view creates the Session and the advertised manifests. `Profile` must
be installed in the registry before constructing the view. Tools requiring
approval must not be invoked without that prepared execution profile. This demo
is not a remote authentication implementation: the local operator is fixed.

The host owns the sequential barrier, model delivery and reducer; Toolsy owns
binding, authorization and atomic operation claim. An outer continuation runtime
may own persistence and recovery; disable any competing dispatch/retry loop.
See [the contract](../../docs/host-dispatch-contract.md),
[migration](../../docs/host-dispatch-migration.md) and the
[optional integration module](../host_dispatch_integration).

`OneShot` returns the complete Result for a single call. It neither resumes nor
retries. A simple JSON-only convenience helper in a caller remains appropriate
only when identity/control/effects/approval/recovery are outside its contract.
Use the full host dispatcher for that lifecycle.

Only sequential batches are supported. The recipe checks the raw JSON and
text identifiers of every request before dispatching the first. It uses the
repository's internal argument decoder. If copying the recipe outside Toolsy,
enforce the [same input limits](../../docs/host-dispatch-contract.md)
before dispatch. Keep normalization and authorization in the tool. Internal/user payloads and diagnostics
never enter ModelResult; progress remains host-only. Binary delivery requires a
separate renderer. A reducer must support a durable outbox/atomic state boundary
before a host can promise exactly-once reducer effects across crashes. The memory
store used here provides no process durability; reopen tests use the bounded local
file journal. Neither store provides distributed exactly-once external effects.

## Recheck access on recovery

Run `go test -race -run TestRefreshAfterRestore ./examples/host_dispatch`.
In [recovery.go](recovery.go) the host validates a trusted checkpoint for a
plain view, then reloads permissions and remaining calls for the authenticated
subject and workspace. An exhausted budget stops dispatch because
`WithMaxCalls(0)` would be unlimited. The host must reserve the budget across
restarts. Publish only the returned view's manifests and call the returned
session sequentially. A valid old checkpoint can still include a revoked
`pay`. Changed permissions start a fresh session without carrying state
across scopes. An unchanged view resumes state under the new limit. This
example keeps the trusted checkpoint's owner, reason and required names.
If a required tool is revoked, construction fails. The example uses no
custom policy or codecs. For a policy-bound
view the host must also supply the current policy and its stable ID.

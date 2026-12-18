# Remote bridge contract

The `agents` and `mcp` modules adapt remote observations to toolsy. The host owns
credentials, authenticated identity, authorization, persistence, continuation
and reconciliation. Neither bridge creates an agent loop or grants authority
from model text or remote metadata.

## Agent delegation

The [agents profile](../agents/README.md) separates the pinned Agent Protocol REST
schema from the toolsy step-stream extension. Only a completed final step is a
successful business result. Remote failure, remote cancellation, malformed data,
EOF without a terminal and uncertain observations have typed outcomes. Progress
or useful partial output does not establish completion.

An error after task creation preserves the task reference where known. Local
cancellation and deadline causes remain inspectable; an uncertain remote action
must not receive permission for blind retry. Core normalization preserves an
adapter's explicit nonretryable timeout and retains observation-error causes.
Stream reconnection resumes observations only. It does not repeat task creation.
Bytes across all connections share one budget; event size, reconnect count,
backoff and timeout follow the selected stream policy.

Background delegation returns an accepted task reference. The host saves that
reference and decides how to retrieve status or continue work. This API does not
provide durable tracking or completion of the delegated business operation.

## MCP trust and authentication

The host owns its SDK session, credentials and transport. Use
[ComposeClient and Install](../mcp/README.md#client-import) before connecting.
Bind each session to its authenticated authority. Rebuild the registry after a
generation change. Remote annotations are untrusted. ImportConfig.Classify
selects execution properties and cannot grant access. Partition any result
cache by authenticated source, permissions and snapshot. Recheck authorization
on dispatch and delivery, even when discovery uses a cached SDK response.

With SDK OAuth enabled, a 401 or 403 can cause discovery, refresh or HTTP
replay. Authenticate before invoking a handler. Treat challenges as untrusted.
Keep original causes out of public messages. See the [OAuth contract](../mcp/README.md#http-oauth-and-identity-composition).
On uncertain delivery reconcile with the original downstream key before
considering another effect. Unsupported results, including Tasks, are
[typed failures](../mcp/README.md#imported-result-contract). The host owns
elicitation and any authorized manual continuation.

## Verification boundary

Pinned schema fixtures, actual local HTTP servers and adversarial cache/policy
integration tests establish the supported contract. They do not establish live
interoperability with an arbitrary remote agent or MCP deployment. Live checks
must be recorded separately against an actual service and configuration.

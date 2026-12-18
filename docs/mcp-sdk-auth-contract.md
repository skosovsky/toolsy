# SDK auth composition contract (PKG-01–PKG-08)

The original v1.8.0 audit is historical. The following boundaries apply to v1.9.1.

| Package | Owner / use | Required executable evidence |
|---|---|---|
| mcp | Adapter uses SDK client/server/session/transports and public hooks | Existing HTTP/STDIO/import/export contracts |
| jsonrpc | SDK structured protocol error/message types retained as BridgeError cause | Actual wire error code/data, safe formatting, errors.As |
| auth | Host OAuthHandler, TokenVerifier, RequireBearerToken and token-context mapping | Synthetic challenge/discovery/refresh/rejection/cancel and bearer scope tests |
| oauthex | Host SDK metadata/discovery/preregistered client configuration | ProtectedResourceMetadataHandler and AuthServerMeta fixtures, SDK discovery counters |

Host creates the transport, HTTPClient and SDK AuthorizationCodeHandler. ComposeClient
only composes client notification options and disables automatic business MRTR;
it does not replace OAuthHandler/HTTPClient. SDK owns challenge parsing, discovery,
PKCE/token exchange and refresh. Host owns credentials, persistence, consent callback,
IdP/network configuration and secure diagnostics. Examples use synthetic opaque
tokens/local servers only; they are not deployable token verification systems.

SDK bearer middleware verifies before MCP dispatch. Host verifier must enforce
issuer/audience/signature or opaque-token trust according to its IdP; middleware
alone does not implement those checks. SDK TokenInfoFromContext is mapped by a
trusted host resolver into subject/tenant scope. Per-principal SDK servers use
immutable scoped catalogs. Access scopes permit access, not confirmation of a
particular operation. Current core policy and exact-argument approval grants still
apply; OAuth consent, _meta/inputResponses and a valid token are never such grants.

A session binding is immutable to a verified principal. On credential/principal
change host closes the importer AND its SDK session and constructs a new client,
OAuth handler/host token partition and binding. Reusing an SDK cache/session with
changed credentials is unsupported: remote cacheScope does not partition authority.

Stock HTTP OAuth can retry the HTTP request after a 401/403 authorization attempt.
Do not promise zero HTTP retries. Synthetic tests count actual business handler
calls: verification before handlers means those authorization requests perform no
business effect. Adapter itself never retries business calls. An unknown/post-effect
outcome does not authorize reconnect/resend. Host must never translate a completed
effect into an authentication challenge in middleware after dispatch.

STDIO uses host/process trust with SDK Command/Stdio/IO transports, no HTTP bearer
or OAuth requirement. The same core authorization/approval boundaries still apply.

Secrets must not enter BridgeError text, MCP results/snapshots or logs. SDK/host
errors may retain sensitive causes for explicit host handling, which must not be
logged wholesale. Synthetic adversarial tests inspect safe adapter formatting and
public SDK error types separately. Any observed SDK diagnostic/cause loss is
characterized and documented rather than repaired using a parser or transport fork.

Acceptance adds PKG-01–08 to the fixed reviewer denominator. Run auth composition
AAA contracts, runnable auth example, external consumer graph and all applicable
module checks, then independent completeness and auth/identity correctness reviews
on one new snapshot. Existing numeric/raw/lifecycle limitations and upgrade steps
remain in the module README; newly observed auth gaps require the same evidence.

The historical v1.8.0 OAuth cancellation loss was rechecked. With v1.9.1,
TestCharacterizationOAuthClosurePreservesCause finds both ErrConnectionClosed
and context.Canceled after cancellation during an established session.
Track the host context separately, including during Connect.

Outbound structured errors require a host-approved ExportConfig.ErrorMapper if
Data must be published. Its SDK public *jsonrpc.Error is copied/bounded and sent
top-level; nil preserves default safe wrapping. Code/outer message survive default
wrapping but SDK v1.9.1 drops wrapped Data (public SDK-only characterization).
Raw private cause Data never becomes public automatically. Import errors preserve
received code/data as inspectable causes, while local causes remain available to
the host mapping before serialization. No separate upstream issue was confirmed.

## SDK v1.9.1 and protocol 2026-07-28

Apply PKG-01 through PKG-08 to imported tools/list, tools/call and
resources/read and to scoped tool export. Verify negotiated capabilities
again after fallback. Validate original arguments and saved answers before
approval. Typed int64 accepts 3.0 and 1e2, metadata and schema numbers may
round. See [numeric boundaries](../mcp/README.md#numeric-boundaries).

TestBearerAttemptAndEffectCounts measures tools/call requests and effects
separately. For either 401 or 403, denial yields one request and zero effects.
Successful authorization yields two requests and one effect. A new Bind
requires fresh verified identity and a separate host cache partition even for
identical tool names and arguments (TestOAuthCachePartitionOnBind).
Leave SDK CheckRedirect unset or enforce an equally restrictive host policy.
The tests use local origins and synthetic credentials. Validate deployment
settings separately for each IdP, server and proxy.

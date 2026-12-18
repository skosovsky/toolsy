# Migrating toolsy/mcp to the official SDK

Published v0.20.9 already uses the official SDK. For the next upgrade see
[the v0.21.0 checklist](releases/v0.21.0/NOTICE.md), including the new
snapshot digest, rounds and result validation. Pin github.com/skosovsky/toolsy
and github.com/skosovsky/toolsy/mcp to the same release. Use GOWORK=off
when testing consumer resolution.

The table below applies to applications still using the earlier custom client.
The SDK adapter does not include that backend or aliases for it.

| Former API family | Replacement |
|---|---|
| Connect, ClientOption/WithX settings | Host sdk.NewClient / sdk.ClientOptions, ComposeClient then Install before Connect |
| custom Transport, Peer, PreparedRequest, HTTP/STDIO constructors | Official SDK transports; host HTTPClient or supervisor + SDK IOTransport |
| Discover/DiscoverTools/ToolDiscovery | Importer.Discover; owned descriptors + proxies, generation and new digest domain |
| MCPTool, content, resource, prompt, result and wire DTOs | SDK types directly; result Chunk.TypedResult retains owned SDK DTO |
| CallTool / explicit round methods | Core registry/view/session execution; NeedsInputError and host WithRound for continuation |
| GetResourceTool | Importer.ResourceTool; core validates URI arguments and applies policy |
| ListResources/Templates, Get/ListPrompts, iterators | SDK ClientSession methods and iterator APIs |
| WithToolPolicyMapper | ImportConfig.Classify returning explicit trusted core options |
| DiscoveryGeneration, Invalidations | Snapshot.Generation and Importer.Updates; stale proxies reject dispatch and replay |
| ComputeSnapshotDigest | ToolSnapshot.Digest in sdk-snapshot/v2 binds source, Bind nonce, routes, generation and SDK-visible descriptors |
| Listen, Subscription handles, ACK/filter retirement | SDK subscription methods and notification options; no equivalent public ACK/filter/error handle in the pinned SDK |
| ExtensionRegistry/Codec | Host-owned domain codecs and SDK-supported extension/metadata APIs; no duplicate wire registry |
| HTTPError/auth decorators | SDK OAuth or host HTTPClient; BridgeError retains causes without printing remote secrets |
| server direction (new) | Export(scopedView, ExportConfig) returns official SDK Server |

Create the host client from ComposeClient's returned options. Install hooks before
the handshake, then Bind a session with authenticated identity. If authority changes,
close that binding and create a new connection/binding; never derive identity from
remote TTL, cacheScope or _meta. If invalidation occurs, rebuild the registry;
rediscovery revokes old proxies and replay, but does not bypass tools/list TTL. Close the
importer and then the host-owned SDK session. Importer.Close alone does not join
SDK's connection-lifetime Wait observer.

Current authorization remains a core policy concern at every invocation, including
cache replay. Classification is not authorization or automatic consent. Bind result
cache partitions to authenticated connection and snapshot generation. MRTR is manual:
handle NeedsInputError, validate host responses and use WithRound for one next attempt.
A partial/intermediate/failed result does not prove rollback and never permits
automatic effect retry. The core operation profile owns claims and uncertainty.

Export an explicit scoped selection with a trusted transport resolver. For HTTP,
select a separate SDK server per immutable tenant boundary. An optional Session
factory must use the same view. Confirmation requires a host Control mapping;
independent streams require an explicit projection before registration. Revalidate
current core grants against exact arguments. RequestState, InputResponses and
remote metadata never confer authority.

Former exact-version-only, strict wire decoding, POST-only HTTP, custom SSE,
no-session/no-fallback and process-tree guarantees now belong to the SDK/host
transport contract. SDK may negotiate fallback and manage HTTP session/listen
streams. Do not assume the former restrictions still apply. Host HTTP clients must
set desired timeout/network/redirect/security budgets; SDK ownership does not imply
httptool SSRF policy. SDK CommandTransport controls its child, not descendants.
A host supervisor may use SDK IOTransport for required tree/stderr/total-byte limits.

See [accepted SDK limitations and upgrade steps](../mcp/README.md#sdk-limitations-and-upgrade-contract).
Default structured content preserves numbers and explicit nulls. Schema and
metadata numbers can round, unknown fields can disappear, progress retirement is after SDK method completion, and subscription ACK
lifecycle has no equivalent public handle. These are dependency constraints, not
permission to weaken core execution boundaries or silently discard SDK-visible data.

Run the import, export and auth examples, the SDK-only fixture and external consumer with
GOWORK=off, then root/nested race tests and lint. Upgrades require reviewing any
changed characterization instead of making it pass by weakening assertions.


## Auth migration

Replace legacy auth decorators with host composition of SDK auth and oauthex.
Use AuthorizationCodeHandler in StreamableClientTransport.OAuthHandler; supply
HTTPClient, preregistration, consent and token storage from the host. Protect HTTP
export with RequireBearerToken and publish ProtectedResourceMetadataHandler.
Resolve identity from TokenInfoFromContext into immutable scoped CallContext,
never from model arguments or _meta. OAuth consent/access scopes are separate from
exact-argument operation approval. On principal changes retire importer AND SDK
session and rebuild token/cache partitions. See [auth contract](mcp-sdk-auth-contract.md)
and the runnable `mcp/examples/auth` example. Auth HTTP retries belong to SDK;
verification before dispatch and core uncertainty handling preserve effect contracts.
Public jsonrpc.Error is retained as inspectable BridgeError cause with code/data;
its message/data can be untrusted secrets and must not be logged automatically.

For outbound protocol Data use the trusted ExportConfig.ErrorMapper to return
a top-level public jsonrpc.Error with safe message/data. Default safe wrapping
retains code but the pinned SDK omits wrapped Data. Raw domain causes are never
published automatically; mapped diagnostics are owned and bounded.

## SDK v1.9.1 and protocol 2026-07-28

Update the adapter, external consumer and SDK fixture together. Remove SDK
replacements. Use tools/list, tools/call and resources/read on import and
scoped tools on export. Check negotiated capabilities on fallback. In
particular, do not infer support for Tasks or Files. Typed integer input
now accepts 3.0 and 1e2. [Raw and structured numbers](../mcp/README.md#numeric-boundaries)
have separate guarantees. On OAuth cancellation distinguish the context
cause from session closure. Inspect wrapped errors locally and log only
safe BridgeError text.

### Saved rounds

1. Stop continuations, keep the original bytes and trusted host records,
   and compare separate copies under the old and new SDK. Rebuild the
   intended answer from the verified source. Never migrate through a
   generic decoded map.
2. Store Round in a named field. Embedding promotes its MarshalJSON and
   UnmarshalJSON methods to the envelope. Decode directly into a fresh Round value.
   Require the closed json.Marshal shape. The check ignores whitespace
   and object order, preserves string escapes and numeric spelling,
   and rejects duplicate names, unknown fields and lossy SDK copies
   with ErrUnsupported.
   Treat every decode error as a stop, even if the destination held
   a valid earlier value. Reject a missing or null envelope field.
3. Confirm identity, server, request state, tool, inputs, current grants
   and a known pending outcome independently. Compare the saved and
   freshly encoded answers before WithRound. Submit one explicit
   continuation only on a match. An empty Round also needs authorization.
4. On rollback quarantine any unverified state. If identity changed,
   data was lost or an effect is uncertain, do not send. Reconcile with
   the external system before taking further action. Retire the old
   importer, session and cache partitions.

## Authenticated identity encoding

In v0.20.9, `ClientHooks.Bind` accepted nonempty strings with malformed
UTF-8. In v0.21.0 binding fails. Keep verified nonempty UTF-8 identities
unchanged if the entire namespace is textual. For opaque IDs, reject empty
input and encode **all** IDs in a new namespace. For example, apply
`"v1:hex:" + hex.EncodeToString(raw)` to every byte sequence, including
old textual IDs. Reserve the namespace separately from old keys. Never
repair invalid bytes with a replacement character. Close old bindings
and sessions, rebuild the catalog and isolate caches. Reconcile pending
operations against authenticated host records before granting access.

## Local names and checkpoint cutover

Use named fields in ImportConfig and ToolSnapshot literals. Set LocalNames
before ComposeClient, then rebuild local indexes from ToolSnapshot.Routes
after each Discover. See the [routing contract](../mcp/README.md#local-routes).
ResourceTool bypasses the SDK URI cache on every read, including ordinary
reads. Account for the extra requests. Direct host reads retain SDK caching.
The mapping does not grant access. Recheck policy on cache hits and separate
partitions by verified authority, snapshot and rights revision.

Even with no renames, a v0.20.9 MCP manifest or a previous Bind cannot
authorize the new route. In the stopped-world checkpoint transfer, compare
the independently rebuilt session binding with the frozen checkpoint.
A changed manifest means the transfer must stop for that session. Archive
the old state, reconcile pending effects with the original server and create
a fresh session under current authority. Do not rewrite the saved digest
or carry over grants, operation keys for a new purpose, or old cache data.
The external consumer fixture uses an echo checkpoint produced by the
published v0.20.9 core and adapter with the same schema and identity.

# MCP integration through the official Go SDK

`github.com/skosovsky/toolsy/mcp` is an optional adapter over the official
`github.com/modelcontextprotocol/go-sdk v1.9.1`, which includes
[the JSON decoding optimization](https://github.com/modelcontextprotocol/go-sdk/pull/1454).
Consumers need no SDK replacement. The core module has no MCP SDK dependency. Client import and server export can be used independently.
This is a breaking migration; it does not promise lossless wire preservation.

## Client import

1. Call `ComposeClient(hostOptions, ImportConfig)` before creating the SDK client.
2. Create `sdk.NewClient` with the returned options and call `hooks.Install(client)`
   before registering host sending middleware and before `Connect`. The host
   creates its SDK transport and owns the connection.
3. Bind the connected SDK session with a host-owned authenticated authority identity.
4. Call `importer.Discover(ctx)` and register `snapshot.Tools` in the ordinary core
   registry/view/session. Call `importer.ResourceTool()` for a resource-reading tool.
5. Consume `Updates()` and rebuild the registry when generation changes. Close the
   importer when disposed; the host must separately close its SDK session.

`ImportConfig.Classify` is a trusted host function returning core tool options.
It receives an owned SDK descriptor, never the SDK cache object. Remote annotations
are hints; they grant no permissions. The host must classify imported tools and
configure current core policy, approval, operation execution profiles and caches.
Classifier options must not weaken schema validation. Resource reads use the
core read-only classification; host authorization still applies to the URI.

Options are copied before composition. Adapter state updates before each original
host callback, which runs once with SDK failure/panic semantics. Callbacks must
return promptly. Installing hooks after Connect is unsupported and Bind rejects
sessions whose initial handshake was not observed. One client can bind multiple
sessions; notification routing uses session identity plus an opaque per-call token.

Each execution performs one SDK call. Automatic MRTR is disabled; an explicitly
automatic host setting is rejected. `NeedsInputError.Result` retains an owned SDK
result with request state/input requests. Only the host chooses continuation using
`WithRound(ctx, Round{RequestState: ..., InputResponses: ...})`. Host values whose serialized representation changes during SDK DTO ownership copying are rejected with ErrUnsupported before dispatch, including nonrepresentable int64/json.Number/raw numeric tokens; this applies to both tool and resource continuation. These values are
not approval grants and do not prove that no effect occurred. Direct prompts,
resources, templates, extensions and subscription operations use the host SDK
session; there is no second client facade.

Schemas received from the SDK enter `NewProxyTool` unchanged. Input validation
precedes dispatch; output validation precedes successful delivery/persistence.
`Chunk.TypedResult` retains the owned SDK result and ordered content blocks,
annotations, metadata, MIME and bytes. Structured content is the JSON business
projection; unstructured results retain the complete SDK wrapper as JSON.
`isError` becomes a core remote-execution error chunk. SDK faults, cancellation,
schema errors and input-required remain distinct; `BridgeError` safely formats
its category while retaining causes through `errors.Is/As`.

Snapshots own mutable SDK DTOs independently of compiled tools and the SDK cache.
Every successful discovery and notification revokes old generations, including
cached replay.

## Local routes

Set `ImportConfig.LocalNames` to a partial map from remote name to local
name before ComposeClient. For example, map `search` to `east_search`
on one client and `west_search` on another. Composition copies the map.
Each discovery requires every configured key in the SDK-visible catalog.
Unmapped names keep their spelling. Final names must be unique and match
`[A-Za-z0-9_.-]{1,128}`. Unknown keys, invalid names and collisions return
a BridgeError with ErrUnsupported, no partial snapshot and no generation
change from the failed discovery. Only the local name is registered.

ToolSnapshot.Routes maps local to remote. Tools and Descriptors correspond
by index. Descriptors and the separate copy given to Classify retain remote
names. Editing the returned table or descriptors cannot retarget a call.
The importer sends the original name on its bound session.

The `toolsy/mcp/sdk-snapshot/v2` digest binds the verified authority identity,
a fresh per-Bind nonce, generation, method, complete SDK-visible descriptors
including schemas, and the route table. The manifest Version carries the
digest and classifier version before prepared dispatch, cache lookup,
approval and replay. A resource reader has a separate method binding.
Binding again on another session changes these identities even when the
authority and generation number match. Close old importers on cutover.
Rebuild all v1 snapshots, indexes and registries through Discover. Refuse
old checkpoints, grants and outstanding operations on changed routes.
Reconcile with the original source before a distinct host decision.

Partition the host cache by verified source, snapshot and current rights
revision. Check current authorization independently on every request,
including replay. Discover can read the SDK TTL cache. Neither freshness
nor a binding proves current permission. On invalidation rebuild selection
and reconcile any in-flight effects without automatically resending them.

Install hooks first. Add host sending middleware afterwards so it wraps the
adapter check. Preserve the context and request and call next at most once.
Immediately before admitting tools/call or resources/read to the SDK, the
adapter checks the bound generation again. A revoked request still waiting
in outer middleware returns ErrStale without a send. Previously installed
inner middleware and the transport run beyond this boundary. Revocation
cannot recall an admitted request. A stale result is withheld even if the
remote handler ran.

Adapter defaults: 128 pages, 10000 tools, 8 MiB serialized SDK descriptors,
32 concurrent calls, 64 progress events per call, 64 invalidation events.
Cursor loops/duplicate names/aggregate limits reject discovery without publication.
Progress overflow cancels only that child; invalidation overflow closes the importer
fail-closed. One serialized yield loop drains accepted progress before terminal.
Consumer failure cancels the child and leaves sibling calls/the SDK session alive.
Remote `_meta`, effects, controls or claimed provenance remain inert data.

## Server export

`Export(scopedView, ExportConfig)` returns an SDK server. An explicit `Names` list,
`Implementation` and trusted `Resolve` function are required. The host resolves
subject/scope from the transport context, not arguments or `_meta`. Use one SDK
server per immutable tenant/catalog boundary; an HTTP handler can select that
server from authenticated request context. Discovery and invocation authenticate
against the same boundary; invocation resolves current authority again.

Raw `Server.AddTool` preserves explicit input/output schemas and raw arguments.
Handlers execute through the scoped RegistryView or a trusted Session factory
built from that view. No handler directly calls a domain tool. Model-controlled
request state/input responses cannot create approval grants. Core owns current
policy, exact-argument approval binding, operation claims, replay and uncertainty.

The default projection accepts one model-audience terminal result: JSON business
value, text/image/audio, an intentional empty result, or a safe soft-error message.
Internal effects/controls/provenance are not serialized. Independent streams need
an explicit `Project`; confirmation tools need a host `Control` mapping before
registration. The mapping must preserve the core challenge/grant workflow; it is
not itself an approval engine. Binary/application attachments and other audiences
need an explicit projection. Collection is bounded (1024 chunks, 8 MiB data by
default). Delivery failure after an effect never causes adapter retry/resend.

### Exact annotations on tools/list

Set `ExportConfig.Annotations` to a partial `map[string]map[string]any` keyed
by selected tool name. Each entry is a nonempty object containing any of
`readOnlyHint`, `destructiveHint`, `openWorldHint`, `idempotentHint` (Go bool)
and `title` (UTF-8 string). A missing key stays absent. Both false and true
are explicit values. Nil or empty outer maps leave the SDK result unchanged.
Export copies the configuration and rejects unknown or unselected names, empty
entries, unknown keys and invalid values with ErrUnsupported before registration.
Hints convey no authority, approval or retry permission.

SDK v1.9.1 adds false values when re-encoding ToolAnnotations. Export instead
projects the filtered page in receiving middleware. With annotations enabled,
outer middleware must handle sdk.Result without asserting *sdk.ListToolsResult.
Compare raw JSON result.tools against [the sample contract](testdata/annotations.json)
and your own catalog on each transport and scope, including Files pagination.
A typed client round trip can hide missing fields. Each application owner should
remove local projection middleware only after verifying an exact match on a
separate server with that middleware disabled.

### Receiving inline files

Set `ExportConfig.MaxInlineFileBytes` to a positive decoded-byte budget per call.
Discovery advertises `io.modelcontextprotocol/files` with `maxInlineBytes` on MCP
2026-07-28 and later. Zero disables the adapter extension. Declare Files with
empty settings when the host lists tools. Inline calls can omit Files from
client capabilities. Clients that omit Files from `tools/list` see the regular
catalog with file tools filtered out. Continue through SDK pagination cursors
even if a page becomes empty.

Start with `mcp.InlineFileInputSchema()` for the marked argument object. Set
its `x-mcp-file` settings to e.g. `{"maxSize":65536,"accept":["application/pdf",".txt"]}`.
Register the resulting schema with the tool. The export publishes the same
schema that core validates. You can also author the draft's explicit
`FileInput` shape directly. Use the marker in properties, array items, and
branches such as `anyOf` and `oneOf` of Draft 2020-12 schemas. Local static
references are supported from those positions. Define any additional business
constraints in the manifest. For example, use `"required": ["digest"]` on a
marked schema alongside the required `id`, `mimeType` and `size` to require a
SHA-256 digest. A supplied digest is checked even
when optional. `accept` is a picker hint. To restrict MIME types, put an
`enum` on `mimeType`. Define the allowed wire properties explicitly if your
schema sets `additionalProperties` to false. Numeric arguments for these tools
are subject to a defensive schema-validation bound of 4096 characters per
number and an absolute exponent of 4096.

Use the SDK's `StreamableHTTPOptions.MaxRequestBodyBytes` to bound the whole
HTTP request before JSON decoding. Allow room for the approximately 4/3 base64
expansion and the rest of the JSON body. Per-file `maxSize` and the decoded
call budget apply independently of the transport limit. The application can
unmarshal the validated argument into its own type whose `data` field is a
`[]byte`. See the [attachment example](export_files_example_test.go) for a
PDF and a text file using the same type and export configuration.

The host chooses the file and authorizes its disclosure to this server. Core
policy and approval still gate the tool call. The application owns processing,
storage, and effects. Keep raw request bodies and tool inputs out of host diagnostics.
The adapter implements the inline-receive subset of the
[draft File Uploads and Downloads Extension](https://github.com/modelcontextprotocol/experimental-ext-file-uploads/blob/8a859b8f268926fe4beb84d78565e7cc6f9fa617/specification/draft/file-uploads.md)
and returns a safe tool error for requests that require out-of-band transfer.
Client import and download workflows are outside this subset.

## SDK limitations and upgrade contract

These are accepted dependency limitations, not claims of upstream fixes:

| Limitation in pinned SDK | Evidence / upstream |
|---|---|
| Schema and metadata numbers round | `TestCharacterizationSchemaActualWire`; [#1310](https://github.com/modelcontextprotocol/go-sdk/issues/1310), [#1311](https://github.com/modelcontextprotocol/go-sdk/pull/1311) |
| Typed integer binding changes token spelling | [Numeric boundaries](#numeric-boundaries) and TestIntegerInputs |
| Unknown result fields disappear; duplicate keys/tags are permissive | DTO and actual HTTP characterization tests; no separately verified issue |
| SDK tools/list TTL cache returns shared pointers, no public per-call bypass | `TestCharacterizationCatalogCacheAliasing`; adapter clones DTOs but Discover is not force-refresh |
| No public pre-Await completion hook | Sending middleware retires after SDK method returns; progress scheduled after wire terminal but before that point can be accepted. No strict wire-terminal guarantee |
| No public subscription ACK/filter/ID/error handle | SDK owns automatic listen/ACK and reconnect behavior; public Subscribe/Unsubscribe manage SDK-owned listening, and unsupported filters may be narrowed without a typed capability error (SDK-only lifecycle characterization); adapter Updates is local revocation, not a subscription handle. Direct public Subscribe/Unsubscribe delegates resource subscriptions. A stream whose subscription handler rejects may still make public Subscribe return nil; the SDK marker remains and the next Subscribe can return nil without reopening; host Unsubscribe clears it (TestCharacterizationSubscriptionFailureIsNotReportedOrRetried). No separate upstream issue confirmed |
| Wrapped JSON-RPC error Data is omitted | `TestCharacterizationWrappedJSONRPCErrorDataLoss` uses SDK public Encode/DecodeMessage only; code/outer safe message survive. Explicit host `ExportConfig.ErrorMapper` returns an owned bounded top-level public jsonrpc.Error with approved data; default raw causes/data remain private. No separate upstream issue confirmed |
| Wait has no cancellable observer variant | One observer per observed connection remains until host session closes, even after importer.Close; host must dispose the session |
| SDK CommandTransport owns child, not a process-tree supervisor | Hosts requiring descendant cleanup/stderr budgets must supply a supervisor through SDK IOTransport; no former tree-cleanup guarantee is claimed |

No adapter marshal can reconstruct numbers or fields lost before the SDK callback.
Do not feed numeric tokens requiring precision beyond the SDK's representation to
these paths. Input rejected before loss can be handled by host/domain validation;
already rounded inbound results cannot be reliably detected or repaired.

The pinned SDK preserves large JSON-RPC IDs written as decimal integers,
structured content numbers and explicit structured-content nulls. It may round
IDs written in exponential notation and rejects error responses with `id: null`.

On upgrade: pin the SDK version in the optional module and test fixtures;
run the characterization suite first, inspect changed observations and upstream
issues, update accepted constraints deliberately, then run all adapter contracts,
GOWORK=off consumers, examples, root/nested tests and lint. A newly passing upstream
case should remove its limitation, not silently leave stale characterization.
Do not add a parser, wrap Connection or install a bypass transport.

## Migration and verification

See [migration guide](../docs/migration-mcp-sdk.md),
[design and coverage matrix](../docs/mcp-sdk-integration-design.md), and
[historical API/test inventory](../docs/mcp-sdk-api-inventory.md).
Runnable independent examples: `GOWORK=off go run ./examples/import` and
`GOWORK=off go run ./examples/export` from this module. Both print `{"n":7}`.
The adapter contract tests interoperate with real SDK in-memory/HTTP/STDIO transports;
no external service or release publication is required.

`make test` and `make lint` from the repository check root and all nested modules,
including the SDK-only characterization fixture and external consumer fixture.


## HTTP OAuth and identity composition

Runnable local synthetic example: `GOWORK=off go run ./examples/auth` prints
`{"n":7}`. It combines stock SDK AuthorizationCodeHandler on the host-owned
StreamableClientTransport, host HTTPClient settings, SDK RequireBearerToken and
ProtectedResourceMetadataHandler, and verified TokenInfoFromContext mapped into
export CallContext subject/tenant. The adapter owns no credentials or token store.
The example starts with a synthetic stored token; sdk_auth_test.go additionally
exercises real SDK challenge/discovery, PKCE/code exchange and refresh.

Host owns token persistence (NewTokenSource/InitialTokenSource), consent callbacks,
issuer/audience/signature verification, IdP registration and network budgets.
Verifier failures must use safe errors: SDK bearer middleware can write the verifier
error to its HTTP response. SDK OAuth errors may retain sensitive response bodies
in inspectable causes; use BridgeError for safe diagnostics and never log causes
wholesale. OAuth consent and access scope do not replace core operation approval.

`ClientHooks.Bind` requires a nonempty UTF-8 identity. Invalid UTF-8 now
fails binding. For binary IDs use a single injective encoding for every
identity in a new namespace, including previously textual values.
See the [migration guide](../docs/migration-mcp-sdk.md).

Bind identity is immutable. On principal/credential change close BOTH importer and
host session, create a new OAuth/token partition and client session, then Bind again.
An SDK cacheScope or model _meta/arguments is never an authority source. Use one
immutable exported server/view per trusted tenant scope. See the
[auth contract](../docs/mcp-sdk-auth-contract.md) for the complete host boundary.

The stock transport may retry a request once after 401/403 and successful Authorize.
Bearer verification must run before business dispatch; do not return an auth challenge
after an effect. Adapter adds no retry, and uncertain effect outcomes must not be
resent. Synthetic tests count business handlers independently of OAuth HTTP rounds.
STDIO composition has host/process trust and requires no HTTP OAuth.


`ExportConfig.ErrorMapper` is an optional trusted host projection for necessary
outbound JSON-RPC diagnostics. It receives the local cause and SDK request and
returns a public `*jsonrpc.Error` with explicitly approved message/code/data.
Returning nil keeps normal safe errors. The adapter copies Data and bounds combined
message/data bytes; invalid JSON or over-budget diagnostics fail safely without
retry. Do not forward raw cause messages/data by default: they may contain secrets.
Inbound protocol errors retain public code/data in BridgeError's inspectable cause.
The SDK drops Data when an error is wrapped; its public top-level Error supports
safe host projection without a transport/parser fork. Local Go causes cannot be
serialized across a wire; hosts can inspect them inside ErrorMapper.

## Imported result contract

The adapter checks the negotiated SDK protocol before projecting tools/call
and resources/read. Only the top-level SDK result selects the outcome.
Fields named resultType, status or taskId inside business data are ordinary data.

| SDK-visible result | Negotiation and decision |
| --- | --- |
| Ordinary result without resultType | Only on SDK legacy revisions through 2025-11-25, without continuation fields. Validate the declared output schema before success. |
| `complete` | On 2026-07-28, without inputRequests or requestState. Apply the same output validation. Missing required structured output fails. |
| `input_required` | On 2026-07-28 with an input request map (even empty) or nonempty request state. No content blocks, structured value or tool error. Return an owned NeedsInputError. |
| Tool `isError` | Only on a negotiated terminal variant. Deliver CodeRemoteExecution without successful output or automatic retry. |
| SDK or protocol failure | BridgeError with the original cause. No success. |
| `task`, unknown type, inconsistent round fields or wrong revision | BridgeError wrapping ErrUnsupported before projection, successful delivery, caching or completion. |

A host must use ComposeClient with its returned options unchanged, install hooks
before connecting and avoid middleware that retries calls or hides failures.
Only the host may continue with WithRound after reauthorization. Never infer
permission or absence of an effect from a continuation or failure. An uncertain
claimed action requires reconciliation. Preserve accepted progress separately.

The pinned SDK exposes NeedsInput but no discriminator accessor. Its public
JSON serialization preserves nonempty resultType while dropping taskId.
Inspect that serialization at the sending middleware and again at the
adapter boundary. No transport
decoder is installed. The contract concerns SDK-visible values. Empty and
null discriminators collapse to absence, empty requestState to no state,
and unknown extension fields can disappear. A missing discriminator therefore
cannot certify a current response. On legacy sessions the SDK cannot distinguish
a malformed empty tag from the ordinary untagged variant. Do not infer support
for a task extension from any other field.

During an imported tools/call the SDK's implicit tools/list refresh on
CodeHeaderMismatch cannot trigger another send. Even if a concurrent host
list populated the SDK cache and bypassed list middleware, the guard blocks
the second send and preserves the original code and data. The host gets
the original protocol error and owns explicit rediscovery and reconciliation.
Direct host SDK requests outside an import attempt are unaffected. Start a
new result-cache partition at upgrade to exclude pre-validation entries.

For an empty inputRequests map without state, explicitly use WithRound
with an empty Round when the host decides to retry. The adapter supplies
a non-nil empty response map to the SDK even after copying. The SDK omits
empty answers on the wire but bypasses both reads and writes of its URI
cache. ResourceTool uses this bypass for ordinary reads as well. A delayed
response could otherwise populate the SDK cache after invalidation and
cross generations. Direct host ReadResource retains its own SDK TTL
semantics. Host sending middleware sees a non-nil response map even on
ordinary adapter reads. Never infer consent or continuation from it.
Host execution profiles must also exclude continuations from ordinary
result caching. No existing grant or operation outcome is overridden.

## SDK v1.9.1 and protocol 2026-07-28

Import tools/list, tools/call and resources/read with explicit continuation,
progress and local invalidation. Export scoped tools. Use the host session
for prompts, subscriptions and resource catalogs. A server limited to
2025-11-25 can negotiate that version. Check capabilities after negotiation
before enabling optional features.

### Numeric boundaries

The fixture requires integer n. Each row shows the exact JSON token in the
object, including a missing member. Raw Server.AddTool delivers all six
objects unchanged. Export uses this entry point and applies the local proxy
schema before dispatch. Round stores a separate elicitation answer without
that schema. Host validation of its meaning remains mandatory.

| n | SDK typed int64 | NewProxyTool and Export | Saved or new Round |
|---|---|---|---|
| 3.0 | 3 | 3.0 | reject conversion to 3 |
| 1e2 | 100 | 1e2 | reject conversion to 100 |
| 3.5 | reject | reject | 3.5 |
| 9007199254740993 | 9007199254740993 | 9007199254740993 | reject rounding |
| null | reject | reject | null |
| absent | reject | reject | absent |

Keep original JSON until validation. A float64 conversion before handing
the value to the adapter can already have destroyed the evidence.
Round.MarshalJSON checks UTF-8 in exported fields, keys and nested answers
before the SDK can replace malformed strings. The adapter rejects cycles
and Go value paths deeper than 1000 steps, counting pointers and interfaces.
Round.UnmarshalJSON compares JSON with the SDK copy. Only whitespace and
object member order may differ. An escaped string that would be rewritten
is refused. Store Round in a named field to avoid promoting these methods.
The host owns custom encoders and any conversions before this boundary.
See [Round migration](../docs/migration-mcp-sdk.md#saved-rounds).

### Transport defaults

The default SDK client redirect policy keeps method and origin, with a
same-host HTTP to HTTPS upgrade exception. Supplying CheckRedirect replaces
this policy. Protect credentials in any override. IO frame and SSE event
limits each default to 16 MiB. Set MaxLineLength and MaxEventSize to host
budgets. StreamKeepAlive can keep a slow response alive through a proxy.
A broken stream can still mean the operation ran. Reconcile before retry.
The direct SDK positive-TTL resource cache holds 512 entries in the fixture. Adding
the 513th evicts the oldest. Zero TTL bypasses storage. Partition host
results by verified identity and retire old caches on upgrade.

# Host dispatch recipe

Run `go run ./examples/host_dispatch` from the repository root. The local trusted
operator receives a bound approval challenge, approves that exact action, executes
an exact integer write and redelivers it with the original provider CallID and a fresh AttemptID. Only the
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

## Optional schema selection experiment

This is application code in the existing recipe. It is off by default. The
host owns step order, prompts and model calls (for example via prompty).
No provider search, model, new runtime loop or generic execution tool is required.

### Protocol fixed before measurement

A fixture is a compact JSON record, for example

```json
{"split":"eval","size":3,"query":"покажи отчёт","targets":["report"],"show":["report","breakdown","documents"],"pins":[],"count":1000,"bytes":393216}
```

`show` lists all names allowed for disclosure within one explicit view.
`targets` is the complete required answer. Empty targets mean no answer.
Use the fixed English and Russian development rows only for tuning. Freeze
weights and run disjoint evaluation rows at 3, 11, 13, 15, 100 and 1000 names.
The first three actions are report, breakdown and documents. Larger sets add
booking, source-qualified names and numbered reports with identical descriptions.
Exercise the mandatory pair find_slot and request_booking separately under
tight count and byte caps. The host first reserves pins, deduplicated in host
order. Reject unavailable pins, projection failures and an impossible mandatory
set with no partial response. A count includes pinned tools. A byte cap covers
the complete compact JSON projection including delimiters, history and any
search descriptor. A pure host function measures that projection. The full
baseline must fit in its entirety. An optional match that does not fit is
skipped and sets a budget flag. No matches means zero hits even with pins.

For tags, descriptions and top-level property keys, lowercase and split on
all but Unicode letters, digits and underscore. For exact names use the
original case and keep periods and hyphens inside tokens. Also compare the
entire trimmed query as a literal for other host naming conventions.
Property keys come from the JSON representation regardless of Go map type.
Count each distinct query term once per field. Local scoring adds 100 for a
whole name token, 8 per matching tag word, 3 per description word and 2 per
top-level parameter name. Tag scoring uses only the tag term. Drop zero scores.
Sort by descending score then ascending case-sensitive local name. Report only
names and a fixed reason for the strongest matching field. Pins are separate
from ranked hits. Request a copy of a schema only inside this disclosure
boundary. Search and tags return at most five hits. Full projects all names
in lexical order without filtering the query.

### Costs and decision

Measure each evaluation row with identical limits per request (1000 tools,
384 KiB). No pins in the main comparison. The separate adoption control uses
five permanent reports and a search descriptor on both search turns. Count
all compact UTF-8 JSON requests plus synthetic replies, including repeated
history. Count schema bytes as the sum of tools arrays sent. Use tiktoken
0.14.0 o200k_base, encode each message envelope independently without special
tokens. For retrieval the first turn asks for search, the next includes the
returned names and reasons. On a miss of any required target retry once with
the full catalog and prior history. The synthetic oracle can identify misses.
On success simulate one call per required target in fixture order, a short
result and a final answer. For no answer send a final abstention. Each model
request counts as one step. Stop at five and record unfinished rows. No
provider latency or billing claims. Time local selection and serialization
with Go's monotonic clock, excluding tokenization and file I/O. Compare cold
input tokens to an optimistic exact-repeat cache that reuses identical request
bytes. Responses always count. No assumed provider prefix savings.

For each size and method, divide complete top-five hits before fallback by
all nonempty evaluation rows, including budget failures. Divide covered
individual targets by all labelled target occurrences on those rows. For
full delivery report coverage of all schemas separately from lexical top five.
Report false positives per no-answer row, budget failures, misses, completed
rows and step counts over all evaluation rows. Totals include no-answer rows
and fallback. Promotion requires at least 95% complete hits for **each** of
100 and 1000, no worse than tags, zero disclosure or execution violations and
lower total schema bytes than full. Keep the report on failure. Extract a
package only after two independent consumers both save code.

The fixture generator below uses the same finite request cap for all methods.
The selection cost reserves 4096 bytes for the synthetic history and request
framing in addition to the tools array. The replay checks actual framing,
history and count on every request. Overflow stops that row. A search reply
contains the names and reasons, never schema text. On a miss the host spends
one additional model step on a fallback request. Time the first selection
including host cost serialization separately from the complete local replay
(including fallback projection). The warm counter replays the same scenario
once with the exact requests already cached. Timing and token counts are
synthetic diagnostics. They do not model the separate 8 MiB MCP import cap.

### Run the examples

Run from the repository root with Go 1.27.5. The Python step is optional
and uses a separate environment. The first tokenizer invocation downloads
the public o200k_base vocabulary. Later runs can use its cached copy.

```sh
go test -race -count=1 ./examples/host_dispatch/...
(cd mcp && go run ./examples/selection && go test -race ./examples/selection)
out=$(mktemp -d)
TOOLSY_CATALOG_DATA="$out/catalog.json" go test -count=1 -v \
  -run 'TestAdoptionBytes|TestCatalogExperiment' ./examples/host_dispatch
python3 -m venv "$out/env"
"$out/env/bin/python3" -m pip install tiktoken==0.14.0
"$out/env/bin/python3" examples/host_dispatch/measure.py "$out/catalog.json"
```

[Local group and restoration](selection_test.go) declares report, breakdown
and documents with ValidateManifestContract. It reserves the group together.
The application supplies all instructions. The original session executes
only after a live step check. An existing Dispatcher can use its Manifests
from that same view. The [MCP example](../../mcp/examples/selection/main.go)
uses two source-qualified routes in its tests and an in-memory SDK server.
The [measurement report](selection.md) explains why search stays optional.

### Trust boundary

Construct one index per authenticated principal and view. Supply a trusted
access callback, with fresh, immutable decisions. The host is the sole
owner of Discover and Updates. Serialize discovery, role changes and calls.
Never reuse a revision after revocation. Change the key for any source,
generation, role, grant version or view ID change. Discard old indexes,
results and sessions. Rebuild before showing anything again. After a restart
reload access independently of the stored checkpoint. A failed check returns
no names or schemas. Only display manifest fields already approved by the
host. A schema can itself contain sensitive text. A pure cost callback sees
candidate schemas, so it must stay inside the same trusted boundary.

**Schema selection does not restrict Execute.** For each step check current
permissions and the step allowlist immediately before executing on the
original view or session. Never expose those objects directly. Recheck
before sending a previously prepared response. No check recalls a response
or effect already admitted. For concurrent revocation use a host dispatch
gate or an authoritative policy at the effect boundary. MCP import still
fetches the whole bounded catalog. SDK cache freshness and the importer’s
last generation check do not replace host authorization.

The initial fixture run used lowercase word tokens for all fields. Review
identified collisions with dotted and hyphenated local names and a Go map
type assumption for schema properties. The literal-name and JSON-key rules
above were fixed before repeating the same rows. Neither the labels nor the
weights changed. The MCP host invalidates its current binding and increments
the grant revision on every role assignment, even when returning to an
earlier role. Use the host setter for all role changes.

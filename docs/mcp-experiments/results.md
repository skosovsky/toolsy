# MCP experiment results

Local darwin/arm64, Go 1.27.5, SDK v1.9.1, GOMAXPROCS=6. See the
[protocol](README.md) for the decision criteria and reproduction command.
Timing is illustrative. The fixtures require no account or live service.

## Catalog size and first result

| Entries | Compact pairs, bytes | SDK pages, bytes | Loopback | Decode |
| ---: | ---: | ---: | ---: | ---: |
| 1000 | 5,535,001 | 5,536,563 | 4.88 ms | 83.31 ms |
| 2000 | 11,070,001 | 11,073,153 | 9.51 ms | 166.59 ms |

The input-only projection took 410,001 bytes for 1000 entries and 2,051 for
five. Selecting five locally still requires fetching the original catalog.
The SDK columns sum JSON re-encodings of ListToolsResult after receipt,
including page metadata and cursors, excluding HTTP and JSON-RPC framing.
The extra 1,562 and 3,152 bytes matter near the limit. TestLabStartup reads
all pages separately through the SDK, 100 entries per page, without publishing.
labPhases transfers these serialized bodies over sequential local HTTP GETs,
drains each response and measures decoding the same bytes in memory separately.
No WAN, TLS or provider latency is modeled.

At 1000, building proxies alone took 1.064 s after route and digest calculation.
The process allocated 955,919,488 bytes during that phase. Live Go heap grew
by about 64,622,280 bytes between forced collections with descriptors and
proxies retained. This noisy delta includes process activity and excludes
subsequent registry construction. The independent phase timings cannot be added
to predict startup. Three fresh HTTP sessions in the warm test process took
1.441, 1.439 and 1.462 s through the first successful registry result, including
fixture server setup, SDK connect, discovery, extra page accounting, registry
construction, policy and call. Median 1.441 s fits the local two-second
reference. Revoking the grant between calls left the remote count at one.

At 2000, all three import attempts stopped on page 16 at 8,858,535 bytes
in 462–488 ms. No proxy construction or first call was possible.
TestLabLimits isolates each default on a simple schema. Four pages totaling
8,388,608 bytes passed and one extra byte failed. The test calibrates padding
against a second SDK session. 128 pages passed, a 129th was refused before
fetch. 10,000 descriptions passed across ten pages, 10,001 across eleven
failed. A duplicate on the second page and a repeated cursor failed. Every
failure returned an empty snapshot and left generation zero.

* **Lazy construction — no.** Proxy cost exceeds the local 500 ms threshold.
  The importing application must supply an agreed startup budget and confirm
  the cost against its own workload before a prototype.
* **Server search and bounded schema lookup — no.** Only the synthetic catalog
  crossed the limit. The consumer and server owners must demonstrate a real
  overflow and agree on a typed call route with current rights at each step.
  Keep all defaults and the current protocol.

## Two document rows

**Use the Go reducer — yes. Program execution — no.** TestLabReduction takes
the already selected rows from toolkits/document TestExtractCSV_Success.
Each path validates the same selection before encoding. Over 10,000 iterations
per path the two independent JSON encodings averaged 842 ns per pair for
39 + 39 = 78 bytes. Summing and encoding one report took 313 ns for 21 bytes
including validation. After timing, both individual results were decoded
separately and checked against the source. Their IDs [1, 3] and exact sum 6
matched the decoded report. Missing, duplicate or
foreign rows failed without a report. The fixture assumes ordered IDs and
nonnegative integral amounts. It excludes extraction, network and model time.
The host owns provenance and must authorize the source before passing rows.
The reducer satisfies this operation. No model permissions or Starlark
registry access are needed.

## Files

**Keep inline — yes. External upload — no.** TestExportInlineFilesHTTP and
TestExportInlineFilesFiltersListByCapabilityHTTP exercise
`io.modelcontextprotocol/files` on 2026-07-28. With Files enabled, two clients
on one server see different first pages. Without the capability the first
page is empty with zero TTL and a usable cursor to plain. Never share a
listing across capabilities. MaxInlineFileBytes zero turns off the extension.
TestExportInlineFilesDiscoveryAndDisabledHTTP shows that ordinary tool schemas
can remain visible. Remove a tool or deny access to prevent invocation.

TestLabFiles uses a direct call without client Files advertisement. Exactly
4 + 2 decoded bytes reached the handler. The same request after revocation
failed authorization. A different MIME type, five bytes in one file and
4 + 3 total all failed before the handler. One handler invocation in five
requests, nine authority resolutions across them. The schema enum enforces
text/plain. The accept hint alone cannot enforce MIME or verify content.

The [November 9 draft](https://github.com/modelcontextprotocol/experimental-ext-file-uploads/blob/8a859b8f268926fe4beb84d78565e7cc6f9fa617/specification/draft/file-uploads.md)
used upload_required with uploads and requestState. The
[December 14 change](https://github.com/modelcontextprotocol/experimental-ext-file-uploads/commit/0608027f22c8e579823c89d942a158b57cf4916f)
uses input_required with upload targets in _meta. Neither upload flow is
implemented. TestLabTarget compares an approved tuple with the proposal and
current authority. Changing target, owner, operation, digest or revision
on either side and explicitly revoking access denied all eleven cases.
One unchanged tuple passed. Zero bytes sent by construction. There is no
transport or file in the mock. The client and transport owners need a stable
contract and a verified interoperable client before proceeding.

## Tasks

**Optional adapter — no.** Neither the Go SDK mcp package nor the production
code in these modules provides a confirmed [Tasks v0.2.3](https://github.com/modelcontextprotocol/ext-tasks/blob/v0.2.3/specification/2026-07-28/tasks.md)
client for this operation. There is no approved long report or host deployment
with durable task state and a restartable worker in the supplied scenarios.
This is an applicability check only.

The older [GetTask and TaskResult split](https://github.com/mark3labs/mcp-go/blob/v1.10.0/client/client.go#L1223-L1246)
does not establish support for inline status-specific results on tasks/get.
The agents package creates tasks and streams steps over its own HTTP/SSE
protocol. ExportConfig.Control maps host approval and pause outcomes.
AsAsyncTool yields acceptance before starting runBackground.
MemoryOperationStore is process-local. A filejournal receipt alone cannot
resume a worker. TestAuditTaskResult rejects work_42 in six combinations
with and without output schema across direct, cache and operation paths.
No cache write or automatic resend occurred. OperationUnknown blocked an
explicit second attempt on the journal path.

Before adding an adapter the host must demonstrate per-call negotiation on
both ends, persist taskId before replying, read immediately, lose the reply
and recover the same ID on restart. Test record availability separately from
worker continuation. Reauthorize tasks/get, tasks/update and tasks/cancel
on every request, deny foreign and revoked owners, and report the actual
terminal outcome when owner cancellation races completion. Exercise TTL and
input_required clarification with zero repeated effects. The host owns storage,
lifetime and execution. Waiting belongs in flowy. No scheduler was added.

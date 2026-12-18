# toolsyotel

`toolsyotel` is an optional OpenTelemetry middleware module for `toolsy`.
It has no Langfuse SDK or exporter dependency.

## Host contract for v0.21.0

Install WithTracing once per tool call. Use the host TracerProvider
and pass the caller context through the registry. A replayed journal receipt
has its own call span with `toolsy.replay_source=completed_operation`.
A cache hit uses `result_cache`. These reflect the delivered result metadata.
Count effects using journal state, never by counting call spans or trusting
telemetry for authorization. Use a separate client
and scope for each host boundary. Supply only safe, bounded names and CallIDs.
The host owns filtering (including HTTP query strings before export), exporters,
queues, bounded export deadlines, error handling, flush and shutdown. Use a
batch processor with a finite queue and a context-aware exporter. A synchronous
or uncooperative exporter can block application code. Do not retry an operation
because its telemetry was lost. Never wrap the same call in a second tool span.

This adapter implements the local execute_tool subset of
`metry.genai.semconv.0.1.0.v1`, pinned GenAI schema
`https://opentelemetry.io/schemas/semconv-genai-dev/0.1.0-dev`.
Use INTERNAL `execute_tool <name>` and Map arguments and
successful result. Read scalar display strings inside `metry.value` after
host redaction and byte capping. Keep the instrumentation scope distinct from
`metry/genai`. The host owns resource schema. No duplicate duration histogram
or token counters are recorded. Keep content capture off for sensitive data
even with Langfuse enabled. The byte cap limits each display value, excluding
attribute keys, Map and OTLP framing.

## Tool execution tracing

Use `WithTracing` in the registry builder to emit one span per tool call.
The default mapping includes `gen_ai.provider.name=unknown` for local execution, `gen_ai.tool.name`,
`gen_ai.operation.name=execute_tool`, and `gen_ai.tool.call.id` when supplied.
Content capture is **off by default**, including error/panic messages, exception
attributes and status descriptions. Status descriptions are fixed. `exception.type` contains a fixed category
(`error` or `panic`). Payload caps apply only to content, never these labels.
Go type strings can contain caller-controlled tags.
Tool names/call IDs are host-provided metadata; do not put secrets in them.

```go
toolsyotel.WithTracing(
    toolsyotel.WithTracerProvider(tp),
    toolsyotel.WithContentCapture(true), // sensitive content: explicit host decision
    toolsyotel.WithMaxPayloadSize(4096), // bytes per field, marker included; default 4096
    toolsyotel.WithContentRedactor(redactor), // host-owned, concurrent-safe
)
```

This adapter uses an explicit subset of the evolving
[OTel GenAI attributes](https://opentelemetry.io/docs/specs/semconv/registry/attributes/gen-ai/).
Framework-specific fields use the `toolsy.tool.*` namespace. With capture enabled:

| Attribute | Meaning |
|---|---|
| `gen_ai.tool.call.arguments` | Map with one string leaf `metry.value` for captured input |
| `toolsy.tool.output` | Concatenated successfully delivered chunks when Execute returns nil |
| `gen_ai.tool.call.result` | Map with the same display string at `metry.value` only when Execute returns nil without a soft error chunk |
| `toolsy.tool.error` | Captured Execute error, including control/stream-abort error text |
| `toolsy.tool.soft_error_text` | Last nonempty captured soft error summary |
| `exception.message` | Captured hard error or panic diagnostic |

`toolsy.tool.soft_error`, `toolsy.tool.control_signal` and
`toolsy.tool.stream_aborted` are content-free flags. Soft/hard errors set error
status; control signals and consumer aborts retain neutral status.
`toolsy.IsStreamAbort` follows registry precedence. A nested abort diagnostic
cannot hide an access denial, failed result contract or uncertain outcome. Panic values are
re-thrown unchanged after the span ends. A panic does not finalize output/result;
input and an opted-in exception message may already have been captured.

Each captured field has a finite byte cap with valid UTF-8 preserved.
The adapter normalizes each redacted fragment and caps the combined stream
once. Later fragments cannot fill gaps after a partial rune or truncation.
This boundary is the chunk **received by WithTracing**. The adapter cannot
recover the bytes originally supplied by the handler. For example,
`NewStreamTool` may already have converted a malformed soft error with an
empty MIME type into valid error JSON containing the original message with
replacement runes. With capture enabled that summary can reach both mappings.
An unsupported binary MIME can instead yield a diagnostic describing the MIME.
Leave capture off for sensitive tools. If collecting other fields, discard the
entire `ContentError` value when such diagnostics must remain private. A host
must also classify the remaining content kinds independently.

The adapter accepts damaged text in `toolsy.MimeTypeText` chunks and omits
non-UTF-8 bytes in other chunk types by ignoring the entire affected chunk.
This check also precedes soft error decoding. Skipping its content preserves
the error status and suppresses the successful result attribute. Invalid
byte sequences (including host redactor output) become U+FFFD before the cap is
applied, so replacement bytes also count toward the budget. Values over
that cap use `... [truncated]` within the cap; tiny caps may omit the marker.
Nonpositive configured limits fall back to 4096. These are observability display
strings, possibly truncated or non-JSON, not executable arguments/results or a
transport read primitive (see [display-tier policy](../../docs/migration-task30.md)).

## Langfuse compatibility is explicit

Add `WithLangfuseCompatibility(true)` to opt into
[Langfuse observation mapping](https://langfuse.com/integrations/native/opentelemetry):

```go
toolsyotel.WithTracing(
    toolsyotel.WithTracerProvider(tp),
    toolsyotel.WithLangfuseCompatibility(true),
    toolsyotel.WithContentCapture(true), // independent opt-in; omit to keep payloads off
    toolsyotel.WithContentRedactor(redactor),
)
```

The flag adds `langfuse.observation.type=tool`. Only when content capture is also
on does it mirror captured arguments into `langfuse.observation.input` and captured
output/error into `langfuse.observation.output`. Both mappings share the same
redacted, capped field value; the vendor flag cannot enable capture or bypass its
policy. On panic there is no observation output. Provider/exporter setup and live
backend compatibility are owned by the host and are not certified here.

## Redaction boundary: split secrets can survive

**Redaction runs per delivered chunk, before concatenation. A secret split across
chunks can survive a whole-secret matcher and reappear in the combined output.**
For example, matching `SECRET_TOKEN` separately against `SECRET_` and `TOKEN`
removes nothing. A size cap does not provide secret sanitation.

`WithContentRedactor` does not enable capture. It runs before truncation, may run
concurrently, and must be safe for every `ContentKind` (input/output/error/panic).
A redactor panic fails closed to bounded `[redaction failed]` content. Rejected
chunks are not captured. Redactor calls and raw input/chunk preparation are not
CPU/memory-bounded by the exported field cap.

Hosts must disable capture for sensitive tools, omit whole sensitive chunks using
a trusted classifier, or sanitize complete content under a separate bounded host
contract before sending it through this middleware. This extension does not
provide a stateful whole-stream sanitizer, universal detector or scheduling layer.
Host authentication and secret classification remain outside it.

## Migration and wrappers

For v0.21.0 replace span filters on `tool.execute.<name>` with
`execute_tool <name>`. Filter on scope `github.com/skosovsky/toolsy/ext/toolsyotel`
(version `semconv-genai-0.1.0+toolsy-v1`). Panels restricted to the metry
scope will not select these spans. Switch both arguments and result queries
from string lookup to OTLP KeyValueList lookup at `metry.value`. Even JSON-looking
display text stays opaque. It may be redacted or incomplete. This corresponds
to encoding a scalar string in the metry profile, not projecting native object
keys. Langfuse fields remain strings. No second copy at the old type is emitted.
See the [executable example](example_test.go).

In a shared host with SDK 1.48 and otelhttp 0.73, verify resource schema
merging and query filtering at every exporter. The local probe passed with
metry aacd959. The earlier db181a8 combination failed both checks.
Toolsy does not import metry or install HTTP filters.

D25 removes default Langfuse attributes. Opt into the vendor flag if dashboards
need that mapping. Update old `gen_ai.tool.call_id` queries to
`gen_ai.tool.call.id`; replace custom `gen_ai.tool.soft_error`,
`gen_ai.tool.soft_error_text`, `gen_ai.tool.control_signal` and
`gen_ai.tool.stream_aborted` with the corresponding `toolsy.tool.*` names.
`gen_ai.tool.call.result` now represents only successful execution; use the
explicit output/error fields for diagnostics. No legacy alias is emitted.
See [task41 migration](../../docs/migration-task41.md).

If wrapping tools manually before `RegistryBuilder.Add`, implement
`toolsy.ChainUnwrapper.UnwrapNext()` so Build can detect invalid nested async
chains. Tracing delegates input admission without a dispatch span. It forwards
`SupportsPreparedExecution` only when the wrapped tool supports the prepared
boundary. Tracing counts toward the same 64-layer admission limit as native
wrappers, including when calling the admission method directly. A protected registry rejects opaque tools even under tracing.
Prefer `Use(WithTracing(...)).Add(...)` for async tools.

## Conversation observability

Conversation compaction and telemetry are owned by the host/contexty.
`RecordSemanticTruncation` was removed with `toolsy/history`.
See [the migration](../../docs/history-compaction-migration.md).

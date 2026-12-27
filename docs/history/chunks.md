# Chunk и пакетное исполнение

Исторический проект из `TD.md`. Версия не указана. Адреса и примеры доступа обезличены.
Сигнатуры и ограничения могли измениться. Для разработки см. [действующую документацию](../execution-contract.md).

~~~~text
# Technical Design: toolsy Chunk API and Batch Behavior

## Unified contract

All tools use a single execution contract:

- **Tool.Execute(ctx, argsJSON, yield func(Chunk) error) error**

Constructors (NewTool, NewStreamTool, NewDynamicTool, NewProxyTool) and Registry work only with the typed `Chunk`. There is no `yield func([]byte) error` anymore.

## Chunk

- **CallID**, **ToolName** — set by Registry when forwarding; tools may leave them empty.
- **Event** — `EventProgress` (intermediate UI status) or `EventResult` (final data or stream chunk). Constants are exported.
- **Data** — payload (JSON, text, or error message when IsError is true).
- **IsError** — true if Data contains an error message.
- **Metadata** — optional (e.g. progress 0–100).

ExecutionSummary counts ChunksDelivered and TotalBytes only for chunks with `!IsError`.

## ExecuteBatchStream

- Runs all calls in parallel; each chunk is tagged with CallID and ToolName.
- **Error isolation**: If a tool’s Execute returns an error, that error is sent once as `Chunk{CallID, ToolName, Event: EventResult, Data: []byte(err.Error()), IsError: true}`. The goroutine then exits. Other tools continue.
- **Return value**: The method returns an error only for **critical** failures: `ctx.Err()` (cancel/timeout) or `ErrShutdown`. Tool errors are not returned; they appear in the stream as IsError chunks.
- Yield calls are serialized with a mutex so the caller’s callback need not be thread-safe.

## NewProxyTool

- **NewProxyTool(name, description string, rawJSONSchema []byte, handler func(ctx, rawArgs []byte, yield func(Chunk) error) error, opts ...ToolOption) (Tool, error)**
- Schema is parsed from raw JSON, optionally strict/strip IDs, then compiled. Parameters() returns the schema (shallow copy).
- Execute: unmarshal args, validate against compiled schema; on validation error return ClientError; otherwise call handler(ctx, argsJSON, yield). Handler errors are handled like NewDynamicTool (ClientError pass-through, yield → ErrStreamAborted, rest → SystemError).
- No reflection on Go types; schema comes only from the provided JSON.

## Schema enrichment from struct tags

- After generating schema from Go types, `enrichSchemaFromStructTags` runs on the root-level properties.
- **description** tag: sets the property’s `"description"` in the schema.
- **enum** tag: comma-separated values (e.g. `enum:"ok,fail"`) become the property’s `"enum"` array in the schema.
- Matching is by `json` tag (first part before comma); fields with `""` or `"-"` are skipped.
~~~~

---
id: 0030
title: "Описание агента и проверка движком"
status: done
priority: medium
created: 2026-06-14
---

## Зачем

Разделить чтение описания агента и проверку спецификации движком.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task30 — Agent spec (read I/O + Engine verify-only)

**Public source of truth for breaking changes:** [docs/migration-task30.md](../../docs/migration-task30.md)
**Architectural IoC (task29 extension):** [docs/migration-task29.md](../../docs/migration-task29.md)

Task30 extends task29 with a **breaking fail-closed read contract**. §1–4 below are **verify-only** (delivered in task29). §78+ is the implementation scope for task30.

---

## §1–4 Engine / IoC / Composability (verify-only)

Do not reimplement — grep-gate against task29 migration:

| Item                       | Verify                                                                                  |
| -------------------------- | --------------------------------------------------------------------------------------- |
| Dual Mode (library + tool) | toolkits expose library primitives + `AsTool(s)`                                        |
| IoC formatters             | `timetool`, `web`, `rag`, `sqltool`, `document` — see migration-task29 § IoC formatters |
| RAG router                 | `Aggregate`, `Dedup`, `Fallback` in `toolkits/rag`                                      |
| SSRF dedup                 | `httptool.SafeDialTransport` shared stack                                               |
| Middleware raw input       | `ToolInput.ArgsJSON` available before typed parse (`builder.go`)                        |

Legacy gates (expect 0 hits): `toolkits/internal`, product-specific tokens/roles, `internal/textutil`.

---

## §78+ Read Operations DoD (implementation)

### Primitives

- [ ] `textprocessor.ErrReadLimitExceeded` sentinel + `IsReadLimitExceeded`
- [ ] `ReadLimitedBytes` — fail-closed: `nil` data on limit error
- [ ] `ReadAndTruncate` — opt-in display tier (explicit truncation suffix)
- [ ] `ReadLimited` removed (grep `ReadLimited(` → 0 in prod)

### Mapping helpers

- [ ] `toolsy.MapReadLimitError` / `MapReadLimitErrorFor` with subjects where applicable
- [ ] `toolsy.MapToolkitReadError` / `MapToolkitCapError` — golden order: `ctx.Err()` → `IsContextInterrupt(err)` → read-limit
- [ ] `MapSandboxReadLimitError` for sandbox-formatted chains only

### Call sites

- [ ] `httptool.ReadBodyLimited` fail-closed
- [ ] Toolkits: web, fstool, document, mail, rag, sqltool, etc. — transport reads via `ReadLimitedBytes`
- [ ] `toolkits/internal` removed

### Transport / adapters

- [ ] MCP: `mapCallReadLimitFor` with subjects; cancel-over-limit golden order in transport + client
- [ ] Agents SSE: `classifySSEScanError` / parse golden order
- [ ] Docker archive reads: ctx interrupt before read-limit
- [ ] `internal/toolsygen`: `finishGeneratorRead` on all read paths including post-read cap

### Library tier

- [ ] `agents/client.CreateTask` — ctx-first before read-limit mapping
- [ ] `contracts/openapi`, `contracts/graphql` spec/introspection — ctx-first

### Docs & gates

- [ ] [docs/migration-task30.md](../../docs/migration-task30.md) complete
- [ ] Toolkit README tiers updated
- [ ] `make test && make lint` pass
- [ ] grep: `ReadLimited(`, `toolkits/internal`, prod `mcp/` `MapReadLimitError(` → 0

---

## Intentionally out of scope / documented exceptions

See migration-task30 § documented exceptions: Stat→Open race, stream partial bytes, builder/middleware generic fallback, web vs mail HTML cancel asymmetry, Starlark guest read-limit → exit 1.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

Разделены ограниченное чтение и отображение с усечением в textprocessor/truncate.go. Проверены MapToolkitReadError в read_helpers.go, classifySSEScanError в agents/sse.go и finishGeneratorRead в internal/toolsygen/generator.go. Правила и исключения зафиксированы в docs/migration-task30.md.

История изменений — [8b3aff4](https://github.com/skosovsky/toolsy/commit/8b3aff4d3f2991cfb31007313656297378c33df5), [dc27102](https://github.com/skosovsky/toolsy/commit/dc27102c297b7767d9aae43a77769a471f542c96).

Источник: `.cursor/docs/task30.md`. Архивный текст, команды автоматически не выполнять.

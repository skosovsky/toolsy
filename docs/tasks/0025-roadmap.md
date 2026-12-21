---
id: 0025
title: "Карта этапов разработки"
status: done
priority: medium
created: 2026-06-05
---

## Зачем

Дать единый ориентир для проверки зависимостей между этапами перехода на типизированный API.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task 25 — toolsy roadmap anchor

This file tracks cross-cutting library milestones. **Task 27** (typed contracts, v1.0 clear break) is documented here for discoverability alongside ADR and migration guides.

## Task 27: Typed contracts (v1.0.0)

### Scope

- `ToolRequirements` replaces `Metadata` / `WithMetadata`.
- `ManifestSet`, `NewManifestSet`, `ValidateManifestContract` for declarative contract checks without `Registry.Build`.
- `NewTypedTool`, `NewDynamicToolFromSpec` (+ `SchemaProvider`); legacy `NewDynamicTool` removed.
- `Session.RunCall` + `ToolOutcome` + `DecodeOutcomeAs` (Error-as-Value for business failures).
- Opaque `SessionSnapshot` via `ExportSnapshot` / `ImportSnapshot`; `StateCodecRegistry` + `WithStateCodecRegistry`.
- Structured error envelope in `WithErrorFormatter` chunks (`MimeTypeToolErrorJSON`) preserving `ToolError.Code`.

### Breaking changes (v0.9 → v1.0)

See [CHANGELOG.md](../CHANGELOG.md) v1.0.0 and [docs/migration-task27.md](../docs/migration-task27.md).

### Architecture

- [docs/adr/adr-task27-typed-contracts.md](../docs/adr/adr-task27-typed-contracts.md)

### In-repo deliverables

- Core API and tests under repository root.
- Example: [examples/run_call/main.go](../examples/run_call/main.go).
- Session/state migration: [docs/migration-task23.md](../docs/migration-task23.md) (updated snapshot section).

### Follow-ups (outside toolsy repo)

- Host orchestrators (e.g. consumer-cff24/flowy): adopt `RunCall`, checkpoint format, and `AsToolError` routing in agent loops.
- External MCP/contract hosts: optional `ValidateManifestContract(NewManifestSet(...))` at startup.

### Review fixes (post-implementation)

Code review items closed in the same release branch:

- `RunCall` preserves partial `Controls`/`Progress` on `IsControlError`.
- `runCallInfraError` matrix includes dependency/contract missing as infrastructure.
- `ManifestSet` defensive copy + duplicate name error.
- State codec merge conflict detection and reflect encode type guard.
- Snapshot tests avoid reading unexported `payload`.
- Docs, migration guides, and test hygiene (`AsToolError` over string matching).
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

Это карта этапа 0027, а не отдельный выпуск v1.0. Реализованы ManifestSet, кодеки снимков и examples/run_call/main.go. Актуальные пояснения в docs/migration-task28.md и docs/adr/adr-task28-hardening.md. Внешние продолжения в исходном тексте вынесены за рамки проекта.

История изменений — [493ee3f](https://github.com/skosovsky/toolsy/commit/493ee3fcb9785b0b5c46f615a71c5b771ca487ef), [1d03d49](https://github.com/skosovsky/toolsy/commit/1d03d49464c9586a14174cb78803f033322980d7).

Источник: `.cursor/docs/task25.md`. Архивный текст, команды автоматически не выполнять.

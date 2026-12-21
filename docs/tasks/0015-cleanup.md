---
id: 0015
title: "Очистка API v2"
status: done
priority: medium
created: 2026-03-26
---

## Зачем

Убрать устаревшие варианты API после перехода потребителей.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# ТЗ: task15 — v2 cleanup для `toolsy` (decision-complete)

**Статус:** in progress
**Тип релиза:** major (v2)
**Назначение:** зафиксировать финальный scope cleanup без открытых продуктовых вопросов.

## 1. Зафиксированные решения релиза

Решения утверждены и не обсуждаются повторно в рамках task15:

1. Hard break допустим: переписываем README, examples, tests и downstream интеграции.
2. `Chunk.RawData` удаляется полностью сейчас.
3. `normalizeChunk(...)` удаляется; контракт валидируется через strict `validateChunk(...)`.
4. `*WithRun` builders удаляются; остаются только базовые имена (`NewTool`, `NewStreamTool`, `NewDynamicTool`, `NewProxyTool`) с обязательным `RunContext`.
5. Runtime `Registry` immutable; mutability только на этапе setup через `RegistryBuilder`.
6. MCP lifecycle: eager connect (`Connect(ctx, transport, ...)`) с handshake в конструкторе.
7. `RequiresConfirmation` и `Sensitivity` удаляются из typed API; оркестраторные флаги живут в `ToolManifest.Metadata` с canonical keys:
   - `requires_confirmation`
   - `sensitivity`
8. Follow-up из старого task23 входит в тот же release train сразу после cleanup фундамента.

## 2. Целевой контракт v2

### 2.1 Core API

1. `Chunk.Event` типизирован как `EventType`.
2. `Chunk` содержит только MIME-aware payload:
   - `Data []byte`
   - `MimeType string`
   - `IsError bool`
   - `Metadata map[string]any`
3. `Tool` публикует:
   - `Manifest() ToolManifest`
   - `Execute(ctx, run, input, yield)`
4. `ToolCall` несет `Input ToolInput` вместо `Args`.
5. `ToolInput` поддерживает:
   - `ArgsJSON []byte`
   - `Attachments []Attachment`

### 2.2 Runtime dependencies

1. `RunContext` содержит runtime-only зависимости:
   - `Credentials`
   - `State`
   - `Services`
2. Attachments доступны через `RunContext.Attachments()` как readonly copy.
3. Attachments должны быть доступны и при `Registry.Execute(...)`, и при direct `Tool.Execute(...)`.

### 2.3 Registry и middleware

1. `RegistryBuilder`:
   - `Add(...)`
   - `Use(...)`
   - `WithOptions(...)`
   - `Build()`
2. `Registry` после `Build()` не поддерживает поздние `Register(...)`/`Use(...)`.
3. Per-tool timeout берется из `ToolManifest.Timeout`.
4. Все yield-пути валидируют chunk через `validateChunk(...)`.

### 2.4 MCP

1. Удален lazy init path (`ensureInitialized` и связанные поля состояния).
2. `Connect(...)` возвращает ready-to-use client или ошибку при старте.
3. README и tests используют только eager lifecycle.

## 3. Обязательная миграция репозитория

### 3.1 Тесты

1. Удалить все утверждения и ожидания, завязанные на `RawData`.
2. Переписать тесты на:
   - `ToolInput{ArgsJSON: ...}`
   - `ToolCall{Input: ...}`
   - `Manifest()` вместо старого metadata-интерфейса.
3. Переписать `chunk_normalize_test.go` на новый `validateChunk` контракт.
4. Обновить toolkit tests, включая memory, под новый `RunContext` и stateful contract.

### 3.2 Документация и примеры

1. Root `README`, `doc.go`, package READMEs и `mcp/README` не должны содержать legacy API.
2. Примеры должны использовать `RegistryBuilder`, `ToolInput`, `Manifest()`.
3. Security/UX policy поля документируются через `ToolManifest.Metadata`.

### 3.3 Follow-up task23 (в этом же release train)

1. Memory toolkit уходит от in-process map к `run.State`.
2. Добавляются тесты на отсутствие `run.State` и на корректную сериализацию состояния.
3. `ToolInput`/attachments/state/services считаются частью текущего major, а не отдельного scope.

## 4. Порядок выполнения

1. Core cleanup и API freeze (event typing, manifest, builders, registry, mcp lifecycle).
2. Миграция root tests + `testutil`.
3. Миграция examples и root docs.
4. Миграция toolkit/adapters tests и package docs.
5. Финальный migration audit по репозиторию и прогон тестов.

## 5. Definition of Done

task15 считается завершенным, когда одновременно выполняются условия:

1. В рабочем Go-коде, tests, examples и исполняемых snippets нет legacy-символов v1/v1.5:
   - `RawData`
   - `normalizeChunk`
   - `*WithRun`
   - `Register(...)` (как runtime API реестра)
   - `ToolCall.Args`
   - `WithRequiresConfirmation`
   - `WithSensitivity`
   - `mcp.NewClient(...)` + `Initialize(...)`
   Упоминания этих символов разрешены только в migration notes, README-объяснениях перехода и task/spec markdown.
2. Все tests/examples/docs компилируются и соответствуют v2 контракту.
3. `mcp.Connect(...)` гарантирует готовность клиента сразу после создания.
4. Runtime-семантика attachments одинакова для registry и direct execute.
5. Follow-up из task23 включен и покрыт тестами в том же release train.
6. Lifecycle MCP client явно документирован и покрыт тестами.
7. `ToolManifest` переведен на согласованную модель metadata/policy fields без противоречий между code и README.
8. Все затронутые tests, examples и docs синхронизированы с выбранными breaking changes.
9. `make test` и `make lint` проходят в developer environment, где установлены `go` и `golangci-lint`.

## 10. Follow-up task после task15 (out of current scope)

Если после task15 команда подтверждает дальнейшее расширение ядра, следующая задача должна отдельно покрыть:

1. dependency-free observability extension (`ext/toolsyotel`);
2. recipe-level документацию по middleware-based rate limiting и budget control.

Эти пункты нужно оформлять как отдельное ТЗ, а не как довесок к cleanup-задаче.
~~~~

</details>

## Критерии готовности

См. раздел «5. Definition of Done» в исходной постановке.

## Заметки

Очистка API ввела ToolInput и готовый MCP Connect. Отдельный коммит перевёл scratchpad на состояние вызова и добавил TestScratchpad_RequiresStateStore. Прямой вызов и реестр проверяются в attachments_test.go. Позже WithRequiresConfirmation появился снова как опция манифеста.

История изменений — [3612254](https://github.com/skosovsky/toolsy/commit/3612254663de3e871005fcf9a4e3a652e983f3d5), [1611a31](https://github.com/skosovsky/toolsy/commit/1611a312b7f70fa810534308b080d5dc39439c6b), [645c164](https://github.com/skosovsky/toolsy/commit/645c1641adea22956c64cfa745b6d98144caf8ce).

Источник: `.cursor/docs/task15.md`. Архивный текст, команды автоматически не выполнять.

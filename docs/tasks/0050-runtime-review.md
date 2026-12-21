---
id: 0050
title: "Исправления Runtime Guard"
status: done
priority: medium
created: 2026-03-13
---

## Зачем

Сохранить совместимость метаданных и однозначно определить подсчёт повторов.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
---
name: task9 review fixes
overview: "Довести реализацию Runtime Guard до полного соответствия ТЗ task9: сохранить backward compatibility API, уточнить контракт loop-counter и выровнять поведение/документацию ошибок валидации."
todos:
  - id: compat-metadata
    content: "Разделить metadata API: вернуть ToolMetadata без breaking change и добавить ToolSecurityMetadata"
    status: pending
  - id: counter-semantics
    content: Синхронизировать семантику execution counter с ТЗ (инкремент всегда при наличии counter, лимит только при MaxSteps>0)
    status: completed
  - id: validator-contract
    content: Нормализовать контракт validator error и обновить тесты
    status: completed
  - id: session-refactor
    content: Перенести session counter code в session.go и выровнять тесты
    status: completed
  - id: docs-and-verification
    content: Обновить README/документацию под финальный совместимый контракт и прогнать полную верификацию
    status: completed
isProject: false
---

---

name: task9 review fixes

overview: "Довести Runtime Guard до соответствия task9 без требований обратной совместимости; выровнять семантику счетчика, формат ошибок валидатора, структурировать session-код и документацию."

todos:

- id: metadata-api
content: "Проверить/доработать все реализации ToolMetadata под расширенный интерфейс (включая тестовые моки, middleware делегирование)."
status: pending
- id: counter-semantics
content: "ExecutionCounter инкрементировать всегда при наличии counter; лимит MaxSteps применять только при MaxSteps>0; обновить тесты."
status: pending
- id: validator-contract
content: "Нормализовать текст ошибки валидатора (например, 'tool execution failed: validation error') и тесты."
status: pending
- id: session-refactor
content: "Перенести ExecutionCounter в session.go и соответствующий тест."
status: pending
- id: docs-and-verification
content: "Обновить README (loop-counter, validator error, новые метаданные) и прогнать go test ./... (опционально -race/make lint)."
status: pending

isProject: false

---

# Task9 Review Fixes

## Findings

- High: `ToolMetadata` расширен (IsReadOnly/RequiresConfirmation/Sensitivity); backward compatibility не требуется, но нужно убедиться, что все внутренние/тестовые реализации покрывают новые методы.
- Medium: `ExecutionCount` сейчас растёт только при `WithMaxSteps>0` — нужно считать при любом `WithExecutionCounter`, лимит применять только если MaxSteps задан.
- Medium: Формат ошибки валидатора отличается от формулировки в ТЗ; выровнять сообщение, сохранив `ClientError` + `ErrValidation`.
- Low: Код счётчика лежит в `validation.go`; стоит вынести в `session.go` для ясности.
- Low: Документация должна отражать финальные контракты (loop-counter, формат ошибок, новые метаданные).

## Plan

1. Metadata API (без BC): убедиться, что все ToolMetadata-реализации (включая моки) имеют новые методы; делегация в middleware/toolbase корректна.
2. Counter semantics: инкремент при любом `WithExecutionCounter`, лимит — только при `MaxSteps>0`; обновить тесты.
3. Validator error: стабилизировать текст ошибки `tool execution failed: validation error: ...`); обновить тесты.
4. Session refactor: вынести ExecutionCounter в `session.go`, тест — в отдельный файл или переименовать.
5. Docs: обновить README (loop-counter, формат ошибки, метаданные); затем `go test ./...` (по возможности `-race` / `make lint`).

## Verification

- `go_diagnostics` на изменённых файлах.
- Таргет-тесты: validator, max steps, metadata.
- `go test ./... -count=1`.
- Опционально `-race` / `make lint`.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

В первой ревизии registry.go увеличивает счётчик до проверки лимита, TestExecutionCount проверяет нулевой лимит, TestOverrideTool_ToolMetadataDelegation — передачу метаданных. Обработка ErrValidation сохранилась при последующей смене текста ошибки. Текущий учёт шагов принадлежит Session. Старые pending в плане не описывают текущее состояние.

История изменений — [4ca2c5a](https://github.com/skosovsky/toolsy/commit/4ca2c5a23cc1cdebaf01b266698cc8ab6f70bd0a), [b515452](https://github.com/skosovsky/toolsy/commit/b5154527c35c90305ac022c5ca710206ee2bb3da), [f5c489b](https://github.com/skosovsky/toolsy/commit/f5c489bb13d73ff9d41328c1c4b49b35b72ad60f).

Источник: `.cursor/plans/task9_review_fixes_1e3ce6e0.plan.md`. Архивный текст, команды автоматически не выполнять.

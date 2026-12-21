---
id: 0013
title: "Рефакторинг ядра"
status: done
priority: medium
created: 2026-03-25
---

## Зачем

Уточнить границы ответственности ядра перед сменой публичных интерфейсов.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task13: clear-break рефактор ядра `toolsy`

## 1. Принятая архитектурная рамка

Для `task13` каноническим считается **clear-break** решение, утверждённое в ходе review, а не старый conservative scope.

Это означает:

- `Registry` остаётся stateless executor.
- Stateful budget-tracking живёт только в `Session` / `SessionTrack`.
- Глобальный schema registry удалён; используется instance-based `SchemaRegistry`.
- Typed builders и `NewExtractor(...)` сохраняют DX: если registry не передан, создаётся локальный изолированный registry.
- Compatibility shims для `WithExecutionCounter`, `WithMaxRetries` и package-level `RegisterType(...)` **не возвращаются**.

## 2. Цель

Снизить архитектурный долг и закрепить новую модель ядра:

- разделить tool config на execution / schema / manifest;
- убрать mutable session-state из `context.Context`;
- убрать global schema registry;
- сохранить zero-boilerplate путь для простых typed tools/extractors;
- закрыть безопасные cleanup-пункты по scanner/truncation/context/naming;
- добить regression tests и docs там, где они обязательны после рефактора.

## 3. Обязательные изменения

### 3.1. Core API

- Добавить и использовать:
  - `ExecutionConfig`
  - `SchemaConfig`
  - `ToolManifest`
  - `ToolConfig`
  - `SchemaRegistry`
  - `Session`
  - `SessionTrack`
- Сохранить публичные `With...` tool options как facade над split-config.
- `WithSchemaRegistry(...)` остаётся optional.
- `NewExtractor(strict bool)` остаётся convenience API.
- `NewExtractorWithConfig(...)` используется для advanced/shared-registry path.

### 3.2. Execution tracking

- `Session` считает execution budget.
- Каждый физический вызов через `Session.Execute(...)` / `Session.ExecuteIter(...)` списывает ровно 1 step.
- Step списывается **до**:
  - lookup tool;
  - shutdown-check;
  - semaphore wait;
  - validator;
  - реального `tool.Execute(...)`.
- Если budget превышен, вызов short-circuit’ится до захода в `Registry`.
- В `Registry` больше нет логики session accounting.

### 3.3. Schema registry

- `SchemaRegistry` instance-based и concurrency-safe.
- Typed builders/extractors используют переданный registry, если он задан.
- Если registry не передан, создаётся локальный изолированный registry только для текущего builder/extractor.
- Никакого hidden shared default registry внутри пакета нет.

### 3.4. Cleanup batch

- SQL scanner получает table-driven suite и фиксированный lexical subset:
  - single-quoted literals с doubled quotes;
  - double-quoted identifiers с doubled quotes;
  - line comments `--`;
  - block comments `/* ... */`;
  - `;` вне literals/comments запрещён;
  - nested block comments explicitly unsupported;
  - unquoted identifiers только ASCII `[A-Z0-9_]`;
  - Unicode identifiers допустимы только в double quotes.
- Truncation helper-ы вынесены в `internal/textutil`.
- Semantics suffix не унифицируются между доменами.
- `defaultScraper` переименован в `htmlScraper`.
- В `mcp` нет unbounded cancel notify через голый `context.Background()`.
- Лишние in-memory helper `ctx` удаляются, а не “лечатся” декоративными `ctx.Err()`.

## 4. Regression expectations

После рефактора обязательно закрываются тестами:

- `Session`:
  - success path;
  - validator failure consumes step;
  - `ErrToolNotFound` consumes step;
  - shutdown-path consumes step;
  - semaphore-timeout consumes step;
  - over-budget short-circuit не доходит до validator/onBefore/tool handler;
  - concurrent use корректно считает global steps.
- `SchemaRegistry`:
  - isolated-by-default behavior;
  - shared registry path через `WithSchemaRegistry(...)`;
  - shared registry path через `NewExtractorWithConfig(...)`;
  - отсутствие cross-test leakage.
- `sqltool`:
  - scanner functions покрыты на 100% statement coverage;
  - edge cases из lexical subset явно зафиксированы тестами.
- `mcp`:
  - есть unit test на bounded cancel notification path.
- `contracts/openapi`, `contracts/graphql`, `contracts/grpc`:
  - есть regression tests на oversized response truncation и сохранение suffix semantics.

## 5. Definition of Done

1. `make test` проходит по всем модулям workspace.
2. `make lint` проходит по всем модулям workspace.
3. `go test -race .` проходит для root module.
4. Scanner functions в `toolkits/sqltool/sqltool.go` имеют `100%` statement coverage:
   - `run`
   - `stepNormal`
   - `appendIdentifierToken`
   - `stepSingleQuote`
   - `stepDoubleQuote`
   - `stepLineComment`
   - `stepBlockComment`
5. В изменённых пакетах есть regression tests на реально изменённые runtime-paths.
6. README и package docs не противоречат новой clear-break модели.

## 6. Явно вне задачи

В этот refactor batch не входят:

1. `MimeType` в `toolsy.Chunk`.
2. `AuthContext` / `CredentialsProvider`.
3. `ErrSuspend` и thread suspension contract.

Это отдельные RFC, а не часть `task13`.
~~~~

</details>

## Критерии готовности

См. раздел «5. Definition of Done» в исходной постановке.

## Заметки

Состояние вызовов вынесено в Session и SessionTrack, регистрация схем — в SchemaRegistry. Действующий код в session.go и schema.go. Учёт попыток проверяет TestSessionTrackCallAttempts.

История изменений — [f5c489b](https://github.com/skosovsky/toolsy/commit/f5c489bb13d73ff9d41328c1c4b49b35b72ad60f).

Источник: `.cursor/docs/task13.md`. Архивный текст, команды автоматически не выполнять.

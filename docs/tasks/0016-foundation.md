---
id: 0016
title: "Vision 2026 Foundation"
status: done
priority: medium
created: 2026-03-26
---

## Зачем

Закрыть пробелы в контрактах обработки вызовов, обнаруженные при сверке с планом развития.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# ТЗ: task16 — закрытие незавершенных пунктов Vision 2026 Foundation

**Статус:** approved
**Источник:** этот документ заменяет старый черновик в `task16.md`, который ссылался на отсутствующие в репозитории `task22/task23` и повторно описывал уже внедренные изменения.
**Цель:** довести до конца только те части Vision 2026, которые реально не закрыты в текущем состоянии `toolsy`, не ломая принцип Dependency-Free Core.

## Контекст после code audit

### Уже реализовано в кодовой базе

1. Ядро уже перешло на мультимодальный вход:
   - `Tool.Execute(ctx, run, input, yield)` принимает `ToolInput`;
   - `ToolInput` содержит `CallID`, `ArgsJSON` и `Attachments`;
   - `Attachment` уже существует как core-тип.
2. `RunContext` уже содержит runtime-зависимости:
   - `Credentials CredentialsProvider`;
   - `State StateStore`;
   - `Services ServiceProvider`;
   - `Attachments()` для доступа к входным вложениям из typed handlers.
3. `builder.go` и `registry.go` уже гидратируют attachments в `RunContext`, причем через defensive copy.
4. Паттерн `toolsy.Middleware` уже существует и позволяет не вызывать `next.Execute(...)`, то есть архитектурно short-circuit возможен.
5. Бюджеты уже вынесены из `Registry`: в репозитории есть `Session` / `SessionTrack`, то есть направление "бюджеты вне ядра registry" уже частично реализовано.
6. `toolkits/memory` уже использует `run.State`, а `toolkits/human` уже работает в suspend-first режиме и не требует глобального mutable state.
7. `README.md` и `doc.go` уже описывают `ToolInput`, `Attachments`, `RunContext.State` и `RunContext.Services`.

### Что реально не закрыто

1. В репозитории нет отдельного модуля `ext/toolsyotel`.
2. В документации нет точного recipe для policy middleware:
   - как прервать выполнение до вызова инструмента;
   - как выглядит propagation ошибки в `Execute`, `ExecuteIter` и `ExecuteBatchStream`.
3. В тестах нет явного доказательства, что middleware может short-circuit chain без вызова inner tool.
4. `run.Services` существует как контракт ядра, но у него нет ни одного in-tree примера использования.
5. Baseline red tests были стабилизированы; текущие изменения должны сохранять green state.

## Baseline-статус

Baseline проблем, блокирующих реализацию, не осталось. Требование на этап реализации: `make test` в корне workspace должен оставаться зелёным после каждого крупного изменения.
`go test ./...` из корня репозитория используется только как smoke-check root module и не покрывает nested modules.

## Executive decisions

1. `toolsyotel` трактует `ErrSuspend` как штатный control-flow: спан не получает error status.
2. `toolsyotel` трактует `ErrStreamAborted` как штатную отмену consumer-ом: спан не получает error status.
3. Для DI выбирается documentation-only путь (`run.Services.Get(...)` recipe), без искусственного demo toolkit.
4. `ext/toolsyotel` обязательно добавляется в `go.work`.
5. `CallID` переносится в `ToolInput.CallID` как single source of truth; `ToolCall.ID` удаляется как hard break.

## Архитектурные границы

1. **OTel не попадает в root module.** В `go.mod` корня не должно появиться `go.opentelemetry.io/*`.
2. **Бюджеты и rate limiting не встраиваются в `Registry`.** `Registry` остается generic executor, а policy живет в middleware или оркестраторе.
3. **Core не хранит state.** Ядро передает только интерфейс `StateStore` через `RunContext`.
4. **Core не знает конкретных сервисов.** Ядро передает только абстракцию `ServiceProvider`.
5. **Не переоткрываем уже закрытый scope.** `Attachment`, `ToolInput`, `RunContext.State`, `RunContext.Services` и `RunContext.Attachments()` не перепроектируются заново без отдельного bug report.

## Актуальный scope task16

### Часть 1. Изолированная observability через `ext/toolsyotel`

**Файлы:** новая директория `ext/toolsyotel/`, собственный `go.mod`, tests, при необходимости `go.work`.

**Что сделать:**

1. Создать отдельный Go-модуль `ext/toolsyotel`.
2. Экспортировать из него middleware для `toolsy`, который оборачивает `Tool.Execute(...)`.
3. Middleware должен:
   - начинать span с именем `tool.execute.{toolName}`;
   - проставлять как минимум `gen_ai.tool.name` и `gen_ai.tool.call_id`, если `CallID` доступен через chunk/error path или опции middleware;
   - записывать ошибку и выставлять error status для реальных execution failures;
   - не тащить payload tool arguments, chunk data или attachments в trace attributes по умолчанию.
4. Корневой модуль `toolsy` не получает прямых зависимостей на OTel.
5. Добавить tests и репозиторную проверку, которые подтверждают:
   - middleware действительно оборачивает вызов инструмента;
   - span создается и завершается;
   - ошибки попадают в trace status;
   - root `go.mod` не получает `go.opentelemetry.io/*`.

**Семантика завершений:**

- `ErrSuspend`: event/attribute в спане, status остается нейтральным.
- `ErrStreamAborted`: event/attribute в спане, status остается нейтральным.

### Часть 2. Policy middleware и документация по error propagation

**Файлы:** `README.md`, `doc.go`, `middleware_test.go`, `registry_test.go`, при необходимости новый example.

**Что сделать:**

1. Добавить тест, который явно подтверждает short-circuit:
   - middleware возвращает ошибку;
   - inner tool не вызывается;
   - ошибка доходит до caller без скрытого fallback-выполнения.
2. Добавить документацию/recipe для Rate Limiter или Budget Control поверх middleware.
3. В этой документации явно зафиксировать различие execution paths:
   - `Registry.Execute(...)` возвращает ошибку вызывающему коду;
   - `Registry.ExecuteIter(...)` завершает итерацию ошибкой;
   - `Registry.ExecuteBatchStream(...)` преобразует обычные tool errors в `Chunk{IsError: true, MimeType: MimeTypeText}`.
4. Не обещать "автоматический error chunk" для single-call execution path, потому что сейчас это неверно.
5. Если нужен AI-facing error chunk в single-call path, документировать это как ответственность оркестратора, а не ядра.

### Часть 3. Решение по `run.Services`

**Проблема:** `ServiceProvider` уже добавлен в core API, но не имеет ни одного живого usage example.

**Нужно принять одно из двух решений:**

1. **Минимальный вариант (рекомендуется):**
   - оставить `ServiceProvider` как generic contract ядра;
   - добавить короткий пример в документацию, как инструмент достает зависимость через `run.Services.Get("db")`;
   - не добавлять искусственный in-tree toolkit только ради демонстрации.
2. **Демонстрационный вариант:**
   - добавить один реальный example или toolkit-level consumer `run.Services`;
   - показать безопасный pattern type assertion / nil-check / graceful degradation.

Без этого решения DoD на тему DI остается размытым.

### Часть 4. Стабилизация baseline tests

**Файлы:** `builder_test.go`, `toolsy_test.go`, `attachments_test.go`, `registry_test.go`, `toolkits/memory/memory_test.go`, возможно смежные tests.

**Что сделать:**

1. Исправить тесты, которые сравнивают MIME strings как JSON.
2. Исправить тесты, которые не соответствуют текущему публичному контракту ошибок.
3. После правок acceptance tests для затронутых пакетов должны быть зелеными.

## Out of scope

1. Повторное внедрение `Attachment`, `ToolInput` и `RunContext.Attachments()` в core.
2. Повторное внедрение `StateStore` и `ServiceProvider` в `RunContext`.
3. Перенос budget/token accounting в `Registry`.
4. Добавление concrete `StateStore` или concrete DI container в ядро.
5. Требование перевести `toolkits/human` на `run.State.Save/Load`: этот toolkit уже корректно работает как suspend-first и не обязан хранить state сам.

## Критерии приемки (DoD)

1. В root `go.mod` по-прежнему нет `go.opentelemetry.io/*`, и это автоматически проверяется в `make test`.
2. В репозитории появляется отдельный модуль `ext/toolsyotel`, который экспортирует middleware для tracing tool execution.
3. Документация точно описывает, где middleware может short-circuit execution и где ошибки превращаются в error chunks, а где нет.
4. Есть тестовое доказательство short-circuit semantics middleware.
5. Реализован documentation-only recipe по `run.Services` в публичной документации.
6. Миграция `ToolCall.ID -> ToolInput.CallID` завершена, и весь workspace собран/протестирован через `make test`.
~~~~

</details>

## Критерии готовности

См. раздел «Критерии приемки (DoD)» в исходной постановке.

## Заметки

Трассировка изолирована в ext/toolsyotel/middleware.go. Корневой go.mod не импортирует OTel. TestMiddlewareShortCircuitSkipsInnerTool в middleware_test.go проверяет остановку цепочки. Связывание зависимостей хоста с тех пор перешло на RunEnv.

История изменений — [32ed79e](https://github.com/skosovsky/toolsy/commit/32ed79ef945dfd9ad5e322c6447ea9f4496fb367).

Источник: `.cursor/docs/task16.md`. Архивный текст, команды автоматически не выполнять.

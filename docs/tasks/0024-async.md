---
id: 0024
title: "Асинхронный конвейер"
status: done
priority: medium
created: 2026-06-05
---

## Зачем

Сохранить требования по теме «Асинхронный конвейер» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Техническое Задание: Structural Async Pipeline (Clear Break)

## 1. Концепция и цели

**Проблема:** Глобальные middleware реестра (`Logging`, `Budget`, `ErrorFormatter`, `Truncation`) применяются поверх `AsAsyncTool`. В результате они отрабатывают в синхронном потоке (замеряя 0ms и 0 байт), а реальная фоновая работа инструмента остается "голой" и неконтролируемой. Дополнительно присутствуют риски data race на `ToolInput` и потеря контроля над `deadline` в фоне из-за `context.WithoutCancel`.

**Цель:** Сделать так, чтобы все глобальные middleware реестра автоматически применялись **внутри** фоновой горутины, оборачивая реальную бизнес-логику инструмента, при этом сохраняя способность инструмента мгновенно отвечать `AsyncAccepted` в синхронном потоке.

---

## 2. Архитектурное решение: Паттерн "Unwrap-Wrap"

Мы не меняем интерфейс `Tool` и не усложняем жизнь авторам инструментов. Решение инкапсулируется внутри `RegistryBuilder.Build()`.

Когда `Builder` собирает реестр, он проверяет, является ли инструмент асинхронным. Если да, он "распаковывает" его, применяет все middleware к базовому (синхронному) инструменту, а затем "запаковывает" получившуюся цепочку обратно в `asyncTool`.

### Этап 1: Инверсия Middleware в `RegistryBuilder`

**Локация:** [`registry.go`](../../registry.go) — `RegistryBuilder.Build()`

**Действия:** цикл unwrap → middleware → re-wrap (см. реализацию в `registry.go`).

**Результат:** `Registry.Execute` вызывает `asyncTool.Execute`, синхронно отдаёт `AsyncAccepted`, в горутине — `Logging → Budget → … → Base Tool`.

### Этап 2: Устранение Data Race для `ToolInput`

**Локация:** `toolsy.go` (`ToolInput.Clone`), `async.go`

1. `Clone()` — глубокая копия `ArgsJSON` и `Attachments`.
2. В `asyncTool.Execute` до `go func`: `clonedInput := input.Clone()`, в фон передаётся `clonedInput`.

### Этап 3: Контроль таймаутов в фоне (Background Deadline)

**Локация:** `async.go`

1. `WithBackgroundTimeout(d time.Duration)`.
2. В горутине: `context.WithoutCancel(parentCtx)` + опционально `context.WithTimeout` + `defer cancel()`.

### Этап 4: Ошибки фона и `collectYield`

**Локация:** `async.go` (горутина после `AsyncAccepted`)

`collectYield` по-прежнему **не пробрасывает** ошибки наружу (клиент уже получил accept), но фоновый итог собирается в `executionErr` для `WithOnComplete`:

| Источник                                                | Попадает в `onComplete.err`           |
| ------------------------------------------------------- | ------------------------------------- |
| `t.next.Execute` вернул error (hard)                    | Да, **приоритет над soft**            |
| panic в фоне                                            | Да (`NewInternalError`)               |
| soft error chunk (`IsError: true`) при `Execute == nil` | Да, через `executionErrFromCollected` |
| невалидный chunk в `collectYield` (`validateChunk`)     | Да, через `backgroundYieldErr`        |

**Реализация (порядок merge после `Execute`):**

```go
executionErr = t.next.Execute(...)
if executionErr == nil {
    executionErr = backgroundYieldErr
}
if executionErr == nil {
    executionErr = executionErrFromCollected(collected)
}
```

`executionErrFromCollected` возвращает `NewToolExecutionFailedError(msg)` — `*ToolError` с кодом `TOOL_EXECUTION_FAILED`, чтобы хост мог `AsToolError` (в т.ч. budget deny → текст reason).

**Тесты:** `TestAsAsyncTool_BudgetSoftErrorInOnComplete`, `TestAsAsyncTool_ErrorFormatterSoftErrorInOnComplete`.

---

## 3. Unsupported / вне контракта

| Паттерн                                                                       | Поведение                                                                                           |
| ----------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- |
| `WithBudget(AsAsyncTool(base))` и др. ручной wrap middleware **вокруг** async | Middleware только на sync accept — **неверно**. См. godoc `AsAsyncTool`.                            |
| `WithIdempotency()(AsAsyncTool(base))` без `RegistryBuilder.Build`            | Idempotency в sync может закэшировать `AsyncAccepted` — **не поддерживается**.                      |
| `AsAsyncTool(AsAsyncTool(base))`                                              | `Build` распаковывает только **верхний** слой; двойной accept/две горутины — **не поддерживается**. |
| `toolsygen` + `AsAsyncTool(proxy)`                                            | OK; хост обязан `RegistryBuilder.Use(...).Add(...).Build()`.                                        |

---

## 4. Batch и shutdown

- **`ExecuteBatchStream` + async:** batch отдаёт sync chunks (обычно `AsyncAccepted`) и завершается; фон продолжается. `Registry.Shutdown` ждёт фоновые job через `asyncRuntime` (см. `TestRegistry_ExecuteBatchStream_AsyncToolsShutdownWaitsBackground`).
- **`WithOnAfterExecute`:** для async срабатывает после accept, не после фона — используйте `WithOnComplete`.

---

## 5. Критерии приемки (Definition of Done)

1. **Middleware inversion:** `TestAsAsyncTool_MiddlewareRunsInBackground` — middleware после accept, длительность ≥ sleep фона.
2. **Data Race Free:** `TestAsAsyncTool_InputCloneRace` + `ToolInput.Clone()`.
3. **Background Timeout:** `TestAsAsyncTool_BackgroundTimeout` (`live_parent`, `canceled_parent_after_accept`).
4. **Soft errors → onComplete:** budget / error formatter в фоне → non-nil `onComplete.err` с `AsToolError`.
5. **Idempotency + async:** кэш финального результата в фоне; sync на повторе — снова `AsyncAccepted`, не payload base.
6. **Clean API:** один публичный `AsAsyncTool`, интерфейс `Tool` без изменений.
7. **Godoc WARNING** на `AsAsyncTool` + README (middleware в фоне, `onAfter` vs `onComplete`).
~~~~

</details>

## Критерии готовности

См. раздел «5. Критерии приемки (Definition of Done)» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/ec27b557cbaf91078981316dcf121a13b7361294). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/docs/task24.md`. Архивный текст, команды автоматически не выполнять.

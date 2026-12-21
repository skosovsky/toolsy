---
id: 0008
title: "Оркестрация инструментов"
status: done
priority: medium
created: 2026-03-12
---

## Зачем

Добавить типы для коллбека и опции настройки асинхронного выполнения:

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Техническое Задание: `toolsy` Advanced Orchestration (v1.x)

**Цель:** Добавить нативную поддержку Event-Driven Architecture (EDA) для асинхронных задач и механизм переопределения метаданных (Prompt Management) для Role-based агентов.
**Ограничения:** Строгое соблюдение границ библиотеки (Separation of Concerns). Логика семантического кэширования остается на совести разработчика Оркестратора. Фичи реализуются в ядре (`core`), не затрагивая сетевой протокол в `agents/`.

## Фаза 1: Поддержка EDA (Событийно-ориентированная архитектура)

**Проблема:** В системах на базе событий (Kafka, RabbitMQ) поллинг статуса задач является антипаттерном. Оркестратору нужен способ узнать о завершении долгой локальной задачи.
**Решение:** Создание нового декоратора `AsAsyncTool` в ядре `toolsy` (не путать с `agents.AsBackgroundTool`). Он перехватывает вызов, мгновенно возвращает агенту статус принятия в работу и выполняет реальный инструмент в соседней горутине с вызовом асинхронного хука (Callback) по завершении.

### 1.1. Новые типы и опции (файл `async.go`)

Добавить типы для коллбека и опции настройки асинхронного выполнения:

```go
package toolsy

import "context"

// AsyncCallback вызывается по завершении асинхронного тула. chunks — все чанки, собранные из yield базового тула; err — ошибка Execute.
type AsyncCallback func(ctx context.Context, taskID string, chunks []Chunk, err error)

// WithOnComplete регистрирует хук, который сработает по завершении задачи.
func WithOnComplete(cb AsyncCallback) AsyncOption { ... }
```

Реализация использует неэкспортируемые `asyncOptions`; опции задаются через `AsyncOption`. Для стримящих тулов все чанки буферизуются в памяти до вызова callback — учитывайте объём данных при длинных стримах.

**Реализованный контракт:** При вызове через `Registry` фоновые задачи отслеживаются (tracked): слот семафора удерживается до завершения фона, `Shutdown` ждёт их. Эффективный таймаут реестра (в т.ч. `WithDefaultTimeout`) применяется до `acquireSemaphore` (очередь входит в бюджет) и передаётся в фон через контекст — фоновый запуск тоже ограничен этим таймаутом. Отменённый входящий `ctx` до выдачи `accepted` приводит к возврату ошибки без запуска горутины.

### 1.2. Создание декоратора `AsAsyncTool`

Реализовать функцию-обертку, которая обеспечивает Fire-and-Forget логику.

```go
// AsAsyncTool оборачивает базовый инструмент. При вызове он мгновенно возвращает
// JSON с task_id, а сам инструмент запускает в отдельной горутине.
func AsAsyncTool(baseTool Tool, opts ...AsyncOption) Tool {
    // ... парсинг опций

    // Возвращаем новую реализацию Tool
    // (Name, Description, Parameters наследуются/проксируются от baseTool)
}

```

**Логика внутри `Execute` обернутого тула:**

1. Сгенерировать уникальный `taskID` (например, UUID).
2. Запустить горутину с выполнением `baseTool.Execute()`.
3. Мгновенно вернуть LLM-агенту `Chunk` с подтверждением (например, `{"status": "accepted", "task_id": "123..."}`).

**Логика внутри горутины:**

```go
go func() {
    var collected []Chunk
    collectYield := func(c Chunk) error { collected = append(collected, c); return nil }
    err := baseTool.Execute(context.Background(), args, collectYield)
    if options.OnComplete != nil {
        options.OnComplete(context.Background(), taskID, collected, err)
    }
}()
```

### 1.3. Тесты (`async_test.go`)

* `TestAsAsyncTool_ReturnsTaskID`: Убедиться, что вызов `Execute` возвращает JSON с `task_id` и не блокирует выполнение.
* `TestAsAsyncTool_OnCompleteHook`: Запустить асинхронный тул, передать `WithOnComplete`, через `sync.WaitGroup` дождаться вызова коллбека и проверить, что `taskID`, `result` и `err` переданы корректно.

---

## Фаза 2: Dynamic Prompt Management (Переопределение метаданных)

**Проблема:** Для разных агентов (например, "Аналитик" и "Junior-разработчик") один и тот же инструмент (скажем, `sql_execute_read`) должен иметь разные описания в промпте, чтобы направить LLM на правильное использование.
**Решение:** Создание легковесной обертки `OverrideTool`, которая подменяет `Name`, `Description` или `Parameters` (JSON Schema) инструмента "на лету", не мутируя оригинальный инстанс (Thread-safe).

### 2.1. Контракт переопределения (файл `override.go`)

Создать опции для переопределения. Реализация использует неэкспортируемый `overrideOptions`; публичный API: `WithNewName`, `WithNewDescription`, `WithNewParameters(map[string]any)`. Схема в `WithNewParameters` сохраняется как defensive deep copy (в т.ч. вложенные `map[string]any`, `[]any`, `[]string`, `map[string]string`, `[]map[string]any`). При переопределении имени все чанки в runtime получают `Chunk.ToolName` равный этому имени (alias consistency).

```go
type OverrideOption func(*overrideOptions)

func WithNewName(name string) OverrideOption { ... }
func WithNewDescription(desc string) OverrideOption { ... }
func WithNewParameters(params map[string]any) OverrideOption { ... }
```

### 2.2. Функция `OverrideTool` и внутренний тип

```go
// OverrideTool берет существующий инструмент и возвращает новый,
// переопределяя его метаданные. Оригинальный инструмент не мутирует.
func OverrideTool(base Tool, opts ...OverrideOption) Tool {
    o := &OverrideOptions{}
    for _, opt := range opts {
        opt(o)
    }
    return &overriddenTool{
        base: base,
        opts: o,
    }
}

type overriddenTool struct {
    base Tool
    opts *OverrideOptions
}

func (t *overriddenTool) Name() string {
    if t.opts.Name != nil {
        return *t.opts.Name
    }
    return t.base.Name()
}

func (t *overriddenTool) Description() string {
    if t.opts.Description != nil {
        return *t.opts.Description
    }
    return t.base.Description()
}

func (t *overriddenTool) Parameters() any {
    if t.opts.Parameters != nil {
        return t.opts.Parameters
    }
    return t.base.Parameters()
}

// Execute делегирует base; при переопределении имени оборачивает yield и выставляет Chunk.ToolName = alias.
func (t *overriddenTool) Execute(ctx context.Context, argsJSON []byte, yield func(Chunk) error) error {
    return t.next.Execute(ctx, argsJSON, yield)
}

```

### 2.3. Тесты (`override_test.go`)

* `TestOverrideTool_ReplacesMetadata`: Проверить, что методы `Name()` и `Description()` возвращают новые значения.
* `TestOverrideTool_ExecutesBase`: Убедиться, что вызов `Execute` корректно пробрасывается в оригинальный тул.
* `TestOverrideTool_ThreadSafety`: Убедиться, что создание нескольких оберток над одним `baseTool` безопасно и не вызывает состояния гонки (Data Race).

---

## Фаза 3: Документация (README)

Добавить в `README.md` две новые секции (в раздел **Advanced Usage**):

1. **Event-Driven Async Tools:** Показать пример интеграции с Kafka/RabbitMQ.

```go
// Example: Sending task completion to an Event Bus
asyncTool := toolsy.AsAsyncTool(heavyReportTool, toolsy.WithOnComplete(
    func(ctx context.Context, taskID string, chunks []toolsy.Chunk, err error) {
        kafkaProducer.Publish("tool_events", map[string]any{
            "task_id": taskID,
            "status":  "completed",
            "error":   err,
        })
    },
))

```

2. **Role-Based Registries (Dynamic Prompts):** Показать пример создания реестра для конкретной роли.

```go
// Reusing the same execution logic but changing the LLM instructions
seniorDBATool := toolsy.OverrideTool(sqlTool,
    toolsy.WithNewDescription("Execute complex JOINs. Only use if strictly necessary."),
)
juniorTool := toolsy.OverrideTool(sqlTool,
    toolsy.WithNewDescription("Fetch data. NEVER use DROP or DELETE."),
)

```

---

### Порядок реализации:

1. Создание `async.go` с опциями, коллбеками и декоратором `AsAsyncTool` (+ тесты).
2. Создание `override.go` с паттерном `OverrideTool` (+ тесты).
3. Обновление документации с примерами Enterprise-интеграций.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

Добавлены AsAsyncTool и OverrideTool. В async_test.go проверяются фоновые вызовы и завершение, в override_test.go — изоляция схемы и переопределение имени. Конкретную очередь выбирает хост.

История изменений — [0e9c6c7](https://github.com/skosovsky/toolsy/commit/0e9c6c7207ad14315e2b4c53938983531cc944f3).

Источник: `.cursor/docs/task8.md`. Архивный текст, команды автоматически не выполнять.

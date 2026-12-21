---
id: 0014
title: "Смена контрактов ядра"
status: done
priority: medium
created: 2026-03-25
---

## Зачем

Согласовать поведение вызовов при отмене, завершении фоновой работы и остановке реестра.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# ТЗ: task14 — ультимативный Clear Break ядра `toolsy`

**Статус:** approved
**Тип релиза:** один мажорный breaking release
**Цель:** за один проход убрать скрытый state из `context.Context`, вычистить оставшийся legacy cleanup и одновременно внедрить обязательные базовые примитивы 2026 года: мультимодальный `Chunk`, stateless runtime auth и suspend-first Human-in-the-Loop контракт.

## Контекст после code audit

Это ТЗ опирается на текущее состояние репозитория, а не на старый черновик:

1. После `task13` ядро уже содержит `Session`, `SessionTrack`, `SchemaRegistry`, split-config и `internal/textutil`.
2. Реальные незакрытые core-проблемы сейчас:
   - скрытая async-оркестрация через `context.WithValue` в `registry.go` и `async.go`;
   - `context.Background()` в `mcp.Client.notifyCancelledRequest`;
   - inline scanner и локальная `truncateCell` в `toolkits/sqltool`.
3. В репозитории нет пакета `prompty`; связанные changes по context caching и token accounting делаются в параллельном PR в соответствующем репозитории и не входят в DoD этого PR.

## Закрытые решения

1. Ничего не откладываем в ADR-only scope. Все изменения ниже обязательны в рамках этого task.
2. Ломаем публичный API один раз и сразу доводим до консистентного состояния.
3. `Chunk.Data + Chunk.MimeType` становятся первичным контрактом ядра.
4. Runtime credentials перестают жить в опциях HTTP/gRPC/agent клиентов для execution path.
5. `toolkits/human` переходит с blocking handler-модели на suspend-first контракт через `toolsy.ErrSuspend`.

## Часть 1. Ликвидация архитектурного долга

### 1.1. Уничтожение скрытой async-оркестрации

**Файлы:** `registry.go`, `async.go`, `async_test.go`, `registry_test.go`, README.

**Что сделать:**

1. Полностью удалить `asyncTrackerCtxKey`, `ctx.Value(asyncTrackerCtxKey{})` и `context.WithValue(...)` из async execution path.
2. Сохранить публичный API `AsAsyncTool(...)`, но переписать внутреннюю механику tracking-а через явные структуры ядра.
3. Реализация должна быть такой:
   - `Registry.Register(...)` распознает async wrapper и передает ему unexported runtime hooks для tracking background jobs;
   - background job делает явный `Add/Done` на registry-owned tracking primitive;
   - удержание concurrency slot до завершения background job остается;
   - `Registry.Shutdown(...)` продолжает ждать завершения background job;
   - прямой вызов `tool.Execute(...)` без `Registry` продолжает работать, но без registry-level tracking semantics.
4. Нельзя возвращать `WaitGroup`, callback hooks или job tracker в публичный API.
5. Нельзя переносить orchestration state в другой `context` key под новым именем.

**Семантика, которую нужно сохранить:**

- `AsAsyncTool` сразу выдает `AsyncAccepted`;
- если `yield` на accepted chunk вернул ошибку, background goroutine не стартует;
- registry timeout продолжает ограничивать async background execution;
- semaphore slot освобождается только после завершения background phase.

### 1.2. Исправление `context.Background()` в MCP

**Файлы:** `mcp/client.go`, `mcp/client_test.go`.

**Что сделать:**

1. Изменить сигнатуру `notifyCancelledRequest`, чтобы она принимала `parentCtx`.
2. Во всех call sites передавать исходный request/execution context, от которого нужно сохранить values и trace metadata.
3. Строить cancel-notify context только так:

```go
ctx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), cancelNotifyTimeout)
defer cancel()
```

4. Удалить использование `context.Background()` из этого path.
5. Тест должен проверять:
   - наличие bounded deadline;
   - отсутствие прямого detached context;
   - сохранение derived semantics от входного контекста.

### 1.3. Изоляция SQL read-only validator

**Файлы:** `toolkits/sqltool/sqltool.go`, новый `internal/sqlutil/readonly.go`, `toolkits/sqltool/sqltool_test.go`, tests нового helper package.

**Что сделать:**

1. Вынести scanner/validator из `toolkits/sqltool/sqltool.go` в отдельный internal helper.
2. В новом helper ввести чистую функцию:
   - `ValidateReadOnlyQuery(query string) error`
3. Перенести туда текущий scanner contract без изменений:
   - разрешены только `SELECT` и `WITH`;
   - `;` вне literals/comments запрещен;
   - nested block comments unsupported;
   - unquoted identifiers только ASCII `[A-Z0-9_]`;
   - doubled single quotes и doubled double quotes работают как сейчас.
4. В `sqltool` оставить только вызов validator-а, без inline scanner implementation.
5. Перенести/адаптировать текущие scanner tests так, чтобы покрытие логики не ухудшилось.

### 1.4. Удаление `truncateCell` и доведение truncation naming до стандарта

**Файлы:** `toolkits/sqltool/sqltool.go`, toolkit/contracts пакеты, README при необходимости.

**Что сделать:**

1. Удалить локальную `truncateCell` из `sqltool`.
2. Перевести cell truncation на `textutil.TruncateStringUTF8(..., "...")`.
3. Зафиксировать как намеренное изменение tiny-limit semantics:
   - новый helper всегда режет по UTF-8 rune boundary;
   - при очень маленьком лимите приоритет у корректного UTF-8 и suffix semantics, а не у raw byte prefix.
4. Привести локальные имена suffix constants/helpers к одному стандарту:
   - для private package-level symbols использовать Go-idiomatic `truncationSuffix`;
   - `TruncationSuffix` использовать только для реально exported API, если такой symbol существует.
5. Не вводить новый exported API только ради переименования.
6. Не унифицировать сами тексты suffix между доменами.

## Часть 2. Обязательный фундамент Vision 2026

## 2.1. Новый мультимодальный `Chunk`

**Файлы:** `toolsy.go`, builders, registry/session, adapters, examples, README, tests.

**Breaking change:**

`Chunk` становится MIME-aware transport envelope.

**Новый контракт `Chunk`:**

```go
type Chunk struct {
    CallID   string
    ToolName string
    Event    string
    Data     []byte
    MimeType string
    RawData  any
    IsError  bool
    Metadata map[string]any
}
```

**Обязательные правила:**

1. `Data` и `MimeType` становятся primary contract для всех result/progress chunks.
2. `RawData` сохраняется только как deprecated compatibility field на этот major release:
   - core и transports не должны зависеть от него;
   - typed builders могут заполнять его дополнительно для local zero-cost ergonomics;
   - README должен пометить его как deprecated compatibility path.
3. Ввести MIME-константы ядра:
   - `MimeTypeText = "text/plain; charset=utf-8"`
   - `MimeTypeJSON = "application/json"`
   - `MimeTypeOctetStream = "application/octet-stream"`
   - `MimeTypePNG = "image/png"`
   - `MimeTypeJPEG = "image/jpeg"`
4. Если chunk содержит JSON payload, `MimeType` обязан быть `MimeTypeJSON`.
5. Error chunks (`IsError == true`) обязаны нести `Data` как UTF-8 text и `MimeTypeText`.
6. `AsyncAccepted` должен выдаваться как JSON chunk с `MimeTypeJSON`.

**Изменения в builders:**

1. `NewTool` / `NewStreamTool` / `NewDynamicTool` / `NewProxyTool` должны выдавать MIME-aware chunks.
2. Typed results сериализуются в JSON bytes и кладутся в `Chunk.Data`.
3. Для typed builders `RawData` может быть продублирован как deprecated convenience field.

**Изменения в adapters/toolkits:**

1. Adapters обязаны прозрачно форвардить `MimeType`, а не угадывать его по payload.
2. Текстовые toolkit/contracts (`web`, `document`, `fstool`, `httptool`, `sqltool`, `openapi`, `graphql`, `grpc`) должны заполнять корректный `MimeType`.
3. `agents` bridge должен сохранять `MimeType` при преобразовании tool outputs в artifacts/step output там, где это применимо.

## 2.2. Явный runtime auth через `CredentialsProvider`

**Файлы:** core API types, builders, registry/session call path, `contracts/openapi`, `contracts/graphql`, `toolkits/httptool`, `agents`, README, tests.

**Новый core contract:**

```go
type CredentialsProvider interface {
    GetAuth(ctx context.Context, toolName string) (string, error)
}

type RunContext struct {
    Credentials CredentialsProvider
}
```

**Breaking change публичного execution API:**

1. Runtime auth не должен передаваться через hidden `context.Value`.
2. `ToolCall` получает явное runtime поле:

```go
type ToolCall struct {
    ID       string
    ToolName string
    Args     json.RawMessage
    Run      RunContext
}
```

3. `Tool.Execute(...)` получает `RunContext` явно.
4. `Registry.Execute`, `Registry.ExecuteIter`, `Session.Execute`, `Session.ExecuteIter` прокидывают `ToolCall.Run` до инструмента без скрытых context keys.

**Builders:**

1. Сохранить удобные конструкторы `NewTool`, `NewStreamTool`, `NewDynamicTool`, `NewProxyTool` для pure tools, которые runtime auth не используют.
2. Добавить runtime-aware variants:
   - `NewToolWithRun`
   - `NewStreamToolWithRun`
   - `NewDynamicToolWithRun`
   - `NewProxyToolWithRun`
3. Старые convenient builders адаптируются поверх новых и просто игнорируют `RunContext`.

**Интеграция по пакетам:**

1. `contracts/openapi`
   - убрать `AuthHeader` из execution path;
   - runtime requests должны брать auth через `RunContext.Credentials.GetAuth(ctx, toolName)`;
   - отсутствие provider-а трактуется как “no auth header”.
2. `contracts/graphql`
   - split текущего `AuthHeader` на два режима;
   - runtime GraphQL execution переводится на `CredentialsProvider`;
   - auth для initial introspection request остается отдельной discovery-time опцией, потому что она не относится к tool execution path.
3. `toolkits/httptool`
   - `WithHeaders(...)` сохраняется только для обычных non-secret headers;
   - `Authorization` и `Proxy-Authorization` через static headers больше не поддерживаются;
   - runtime auth header строится через `CredentialsProvider` для `http_get` / `http_post`.
4. `agents`
   - убрать `BearerToken` и `WithBearerToken`;
   - REST/SSE requests получают auth через provider;
   - использовать логические имена операций:
     - `agents.create_task`
     - `agents.cancel_task`
     - `agents.stream_steps`

**Error policy:**

- если provider вернул ошибку, execution path возвращает system-level error;
- если provider отсутствует, запрос идет без Authorization header;
- core не кэширует и не хранит выданные credentials.

## 2.3. `ErrSuspend` и новый suspend-first HITL контракт

**Файлы:** `errors.go`, `toolkits/human`, README/docs/tests.

**Новое sentinel значение:**

```go
var ErrSuspend = errors.New("execution suspended: waiting for external input")
```

**Обязательный core contract:**

1. `errors.Is(err, toolsy.ErrSuspend)` означает:
   - инструмент намеренно приостановил исполнение;
   - это не failure;
   - orchestrator обязан перевести run в paused/waiting state и сохранить checkpoint вне `toolsy`.
2. `ErrSuspend` не должен автоматически заворачиваться в `SystemError`.
3. `Registry` и `Session` должны пропускать `ErrSuspend` наружу как есть.

**Новый контракт `toolkits/human`:**

1. Удалить blocking `EscalationHandler`-модель из публичного API `toolkits/human`.
2. `request_approval` и `ask_human_clarification` становятся suspend-producing tools.
3. Каждое выполнение human tool делает ровно одно:
   - yield one JSON chunk с `MimeTypeJSON`;
   - затем возвращает `ErrSuspend`.
4. Payload chunk-ов фиксируется так:

```json
{"kind":"approval","action":"...","reason":"..."}
```

```json
{"kind":"clarification","question":"..."}
```

5. README и package docs должны прямо говорить, что human tools больше не блокируют goroutine и не ждут синхронного ответа от UI.
6. Resume mechanics не реализуются внутри `toolsy`; это ответственность оркестратора.

## Часть 3. Параллельный внешний трек

### 3.1. `prompty` / token usage / context caching

Это не откладывается концептуально, но физически не реализуется в этом PR, потому что кода `prompty` нет в данном репозитории.

**Обязательное действие:**

1. В сопутствующем task/PR для репозитория `prompty` реализовать:
   - `cache_control` / context caching;
   - enriched `TokenUsage`;
   - provider adapter parsing для cached/reasoning token fields.
2. В `task14` для `toolsy` это упоминается только как координационная зависимость, а не как DoD текущего PR.

## Public API summary

После `task14` публичный surface меняется так:

1. `Chunk` получает обязательный `MimeType`, а `Data` становится первичным payload.
2. `ErrSuspend` добавляется в core sentinel set.
3. `ToolCall` получает `Run RunContext`.
4. `Tool.Execute(...)` становится runtime-aware.
5. Появляются runtime-aware builder variants.
6. `toolkits/human` теряет blocking `EscalationHandler` API и переходит на suspend-first flow.
7. `contracts/openapi.Options.AuthHeader`, `contracts/graphql` runtime `AuthHeader`, `agents.WithBearerToken` удаляются или split-ятся по новой модели.

## README / docs / examples

Обязательно обновить:

1. core README под новый `Chunk`, `RunContext`, `CredentialsProvider`, `ErrSuspend`;
2. examples под MIME-aware outputs и новый execution contract;
3. `toolkits/human` README — полностью переписать под suspend-first semantics;
4. `contracts/openapi`, `contracts/graphql`, `agents` docs — переписать auth story под runtime provider;
5. migration notes для major release:
   - `RawData` deprecated;
   - static runtime auth fields removed;
   - human toolkit API replaced.

## Definition of Done

`task14` считается завершенным, когда:

1. `grep -R "context.WithValue" .` не находит async tracking внутри core `toolsy`.
2. `mcp.notifyCancelledRequest` использует `context.WithoutCancel(parentCtx)` + timeout.
3. `Chunk` содержит `Data []byte` и `MimeType string`, а все result/error chunks заполняют их консистентно.
4. `ErrSuspend` добавлен, пробрасывается как отдельный control-flow signal и покрыт тестами.
5. `toolkits/human` больше не блокирует на handler-е и возвращает suspend payload + `ErrSuspend`.
6. Runtime auth для execution path идет через `CredentialsProvider`, а static auth storage удален из:
   - `contracts/openapi` execution path;
   - `contracts/graphql` execution path;
   - `toolkits/httptool` Authorization path;
   - `agents` REST/SSE client.
7. `sqltool` больше не содержит inline scanner и локальную `truncateCell`.
8. README, package docs и examples синхронизированы с новым API.
9. `make test` и `make lint` проходят после переписывания тестов и моков под новый `Chunk` и новый execution contract.
~~~~

</details>

## Критерии готовности

См. раздел «Definition of Done» в исходной постановке.

## Заметки

Рефакторинг разделил учёт вызовов, данные Chunk, runtime credentials и проверку SQL. Последующие изменения заменили ErrSuspend новой моделью управления. См. internal/sqlutil/select_subset.go, toolkits/human/human_test.go и control.go.

История изменений — [f5c489b](https://github.com/skosovsky/toolsy/commit/f5c489bb13d73ff9d41328c1c4b49b35b72ad60f), [3612254](https://github.com/skosovsky/toolsy/commit/3612254663de3e871005fcf9a4e3a652e983f3d5), [645c164](https://github.com/skosovsky/toolsy/commit/645c1641adea22956c64cfa745b6d98144caf8ce).

Источник: `.cursor/docs/task14.md`. Архивный текст, команды автоматически не выполнять.

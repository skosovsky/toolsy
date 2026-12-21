---
id: 0033
title: "Клиент MCP 2025-11-25"
status: done
priority: medium
created: 2026-08-04
---

## Зачем

Реализовать согласование возможностей и жизненный цикл клиента указанной ревизии MCP.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task33 — MCP 2025-11-25 client: clean-break migration

## 0. Decision record

Целевая спецификация: Model Context Protocol revision `2025-11-25`.

Официальные контракты:

- lifecycle: `https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle`;
- transports: `https://modelcontextprotocol.io/specification/2025-11-25/basic/transports`;
- progress: `https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/progress`;
- tools: `https://modelcontextprotocol.io/specification/2025-11-25/server/tools`;
- resources: `https://modelcontextprotocol.io/specification/2025-11-25/server/resources`;
- prompts: `https://modelcontextprotocol.io/specification/2025-11-25/server/prompts`;
- roots: `https://modelcontextprotocol.io/specification/2025-11-25/client/roots`;
- schema: `https://modelcontextprotocol.io/specification/2025-11-25/schema`.

Это clear break:

- поддерживается только protocol version `2025-11-25`;
- negotiation завершается ошибкой, если сервер выбрал другую версию;
- deprecated HTTP+SSE transport revision `2024-11-05` удаляется;
- автоматический fallback на старые transports и protocol revisions не реализуется;
- старые публичные DTO и options можно удалять или несовместимо менять;
- draft-ревизия MCP не входит в контракт этой задачи.

Документ `.cursor/docs/mcp.md` после реализации должен быть обновлен или заменен: его описание `SSETransport`, top-level roots и progress token больше не является актуальным контрактом.

## 1. Цель

Перевести модуль `github.com/skosovsky/toolsy/mcp` на строгий клиентский контракт MCP `2025-11-25`, чтобы он мог:

- подключаться к современным stdio и Streamable HTTP серверам;
- корректно согласовывать lifecycle и capabilities;
- принимать server-to-client JSON-RPC requests;
- lossless декодировать актуальные tool/resource/prompt payloads;
- транслировать tools и их результаты в `toolsy` без неявного shape sniffing;
- корректно поддерживать progress, cancellation и list invalidation;
- fail closed при нарушении negotiated contract.

Модуль остается protocol bridge и не получает зависимостей от конкретного LLM provider, UI, OAuth vendor или agent graph.

## 2. Scope и non-goals

### 2.1. В scope

- stdio transport по MCP `2025-11-25`;
- Streamable HTTP transport по MCP `2025-11-25`;
- двунаправленный JSON-RPC 2.0 request/response/notification dispatcher;
- strict lifecycle и capability enforcement;
- tools, resources, prompts и roots;
- logging/progress/cancellation/list-changed notifications на уровне wire contract;
- JSON Schema 2020-12 как default dialect для MCP schemas;
- pluggable HTTP authentication/request decoration без встроенного OAuth orchestration;
- deterministic contract fixtures и integration tests.

### 2.2. Не в scope

- compatibility с `2024-11-05`, `2025-03-26` и `2025-06-18`;
- legacy `GET /sse` + dynamic `POST /message` transport;
- MCP Tasks: в `2025-11-25` они experimental;
- sampling и tool-enabled sampling;
- form/URL elicitation;
- полноценный OAuth 2.1 login, discovery, consent и token storage;
- MCP server implementation;
- MCP Apps и другие extensions;
- реализация текущего draft MCP.

Не поддерживаемые client capabilities не должны объявляться во время initialize. Не поддерживаемые входящие методы должны получать JSON-RPC `-32601 Method not found`, а не зависать или трактоваться как notification.

## 3. Public protocol contract

### 3.1. Protocol version

Ввести единственную экспортируемую константу текущего контракта:

```go
const ProtocolVersion = "2025-11-25"
```

Клиент отправляет ее в `initialize`. После ответа:

- `InitializeResult.ProtocolVersion` обязан точно совпадать с `ProtocolVersion`;
- mismatch возвращает отдельную typed error до `notifications/initialized`;
- Streamable HTTP использует negotiated version в `MCP-Protocol-Version` на всех последующих запросах;
- operation methods нельзя вызывать до завершения initialize;
- вызовы capability, не объявленной сервером, завершаются локальной contract error без отправки RPC.

### 3.2. JSON-RPC peer, а не notification-only transport

Текущий `Transport` различает только исходящий `Call`, исходящий `Notify` и входящий notification. Этого недостаточно для `roots/list` и будущих server-to-client methods.

Новый transport contract должен различать:

- request: присутствуют `id` и `method`, требуется response;
- notification: присутствует `method`, отсутствует `id`;
- success response: присутствуют `id` и `result`;
- error response: присутствуют `id` и `error`.

Transport обязан:

- маршрутизировать входящие requests в зарегистрированный request handler;
- отправлять result/error с тем же JSON-RPC id;
- возвращать `-32601` для неизвестного метода;
- не классифицировать request как notification;
- никогда не отправлять response для notification-shaped сообщения без `id`, включая malformed notification;
- коррелировать concurrent requests независимо от типа JSON-RPC id;
- принимать request id только как string или математически целый JSON number (`1.0`/`1e0` допустимы, `1.5` нет);
- сохранять request id сразу после отправки, а не только после получения response;
- позволять отправить `notifications/cancelled` для реально активного request id при context cancellation или abort из `yield`;
- гарантированно разблокировать pending calls при transport shutdown/crash.

Конкретная форма Go-интерфейса может быть выбрана при реализации, но request id должен быть доступен вызывающему коду до ожидания результата. Интерфейс вида `Call(...) (..., requestID, error)`, возвращающий id только вместе с финальным результатом, больше не является допустимым основным контрактом.

### 3.3. `_meta`

Ввести общий DTO request metadata:

```go
type RequestMeta struct {
	ProgressToken stringOrNumber `json:"progressToken,omitempty"`
}
```

Все request params, которым разрешен progress, передают token только как `params._meta.progressToken`. Нестандартное поле `params.progressToken` удаляется.

DTO должны принимать additive `_meta` fields без падения декодирования. Неизвестные metadata должны сохраняться как `json.RawMessage` или эквивалентный lossless representation там, где результат экспортируется вызывающему коду.
Ключи `_meta` валидируются по MCP prefix/name grammar на decode и encode, включая extension keys в `RequestMeta`.

Все экспортируемые MCP wire DTO используют один и тот же строгий контракт на decode и encode: programmatically constructed значения с отсутствующими required-полями, `null` вместо required array/token/object, запрещенными cross-variant полями или невалидными вложенными annotations/icons/resources не должны попадать в транспорт.

Строгость следует исполняемому JSON Schema, а не эвристикам: required string требует присутствия, но остается пустой при отсутствии `minLength`; enum, absolute URI/file-root, MCP tool-name grammar и base64 binary payload валидируются отдельными общими правилами. `inputSchema`/`outputSchema` требуют root `type: object` и полностью компилируются как JSON Schema 2020-12 без внешних refs уже на DTO boundary. JSON-RPC envelope DTO запрещают поля других вариантов, а capability/result/meta extensions не могут подменять reserved fields.

Нормативные prose MUST применяются поверх schema там, где стандарт задает security policy: `Icon.src` допускает только лексически корректный HTTPS URL с hostname и портом 0..65535 либо корректный RFC 2397 image data URI на direct и nested decode/encode. URI grammar проверяется по raw-компонентам независимо от runtime parser flags: unbracketed IPv6 запрещен, bracketed IPv6/IPvFuture и RFC 6874 scoped IPv6 разрешены, RFC 2397 payload следует `urlchar`, а US-ASCII media type/parameters разбираются до percent-decoding структурных delimiters; остальные символы требуют percent-encoding. Каждый элемент `Icon.sizes` обязан быть string. Progress и total принимают любые finite JSON numbers, включая отрицательные; отбрасываются только non-finite и немонотонные progress updates.

Normal operation state публикуется только после успешной доставки `notifications/initialized`; входящий operation request во время заблокированной доставки notification отклоняется lifecycle gate.

### 3.4. Capabilities и implementation metadata

Актуализировать DTO:

- `ClientCapabilities`: roots и только реально реализованные capabilities;
- `ServerCapabilities`: tools, resources, prompts, logging, completions и tasks/experimental по форме schema; неизвестные additive capabilities сохраняются lossless как произвольные JSON values, а не только objects;
- `Implementation`: `name`, `title`, `version`, `description`, `icons`, `websiteUrl`;
- primitive metadata: `title`, `icons`, annotations и `_meta`, где они предусмотрены schema.

Клиент не должен молча вызывать tools/resources/prompts, если соответствующая server capability отсутствует.

## 4. Transport implementations

### 4.1. Stdio

Сохранить stdio как основной локальный transport, но перевести его на новый JSON-RPC peer contract.

Требования:

- один JSON-RPC message на строку, UTF-8;
- stdout содержит только protocol messages;
- stderr передается в `slog.Logger` и не считается признаком ошибки сам по себе;
- stderr читается потоково с bounded per-line logging; длинные строки и общий объем stderr не завершают transport;
- concurrent outgoing calls и incoming requests безопасны;
- shutdown отменяет context и дожидается завершения уже запущенных incoming request handlers;
- malformed messages логируются безопасно и не ломают correlation state;
- process exit закрывает peer и разблокирует все pending calls;
- context cancellation не оставляет goroutine/process leaks;
- на Windows процесс помещается в kill-on-close Job Object до начала исполнения пользовательского кода;
- существующие stream/read limits сохраняются fail closed.

### 4.2. Streamable HTTP

Удалить `SSETransport` и реализовать `StreamableHTTPTransport` с одним MCP endpoint URL.

Обязательный контракт:

- JSON-RPC messages отправляются `POST` на единый endpoint;
- `Accept` содержит `application/json` и `text/event-stream`;
- transport принимает как `application/json`, так и SSE response;
- notification/response POST с пустым ответом корректно обрабатывает `202 Accepted`;
- optional `GET` stream используется для server-to-client messages;
- server-initiated SSE disconnect считается polling boundary, а не безусловным fatal error;
- поддерживаются SSE event ids и resume через `Last-Event-ID`;
- `MCP-Protocol-Version` добавляется после initialize;
- полученный при initialize `MCP-Session-Id` сохраняется и передается в последующих HTTP requests;
- `404` для активной session возвращает typed session-expired error; автоматическая скрытая reinitialize не выполняется;
- `Close` закрывает GET stream и, если session id был выдан, best-effort отправляет `DELETE`;
- redirect, SSRF, body/stream limits и response body draining остаются fail closed;
- custom `http.Client` и request decorator/token provider поддерживаются явно, без ослабления safe defaults.
- request decorator может менять только headers; method, URL, Host и transport-owned body contract остаются неизменяемыми.

Legacy endpoint discovery через первый SSE event `event: endpoint` полностью удаляется.

## 5. Client features

### 5.1. Roots

`WithClientRoots` должен принимать typed roots либо нормализовать filesystem paths в canonical `file://` URI до initialize.
Typed roots и их `_meta` deep-clone'ятся при передаче клиенту; immutable snapshot не alias'ит caller-owned maps/bytes.

Если roots capability объявлена, клиент обязан:

- отвечать на `roots/list` актуальным snapshot roots;
- возвращать `uri` и optional `name`;
- валидировать, что URI использует `file://`;
- отправлять `notifications/roots/list_changed` только при реально поддерживаемом mutable roots provider;
- объявлять `listChanged: false`, если roots immutable.

Нестандартное top-level поле `roots` в initialize удаляется.

### 5.2. Tools

`MCPTool` должен поддерживать:

- `name`, `title`, `description`;
- `inputSchema`;
- optional `outputSchema`;
- `annotations`;
- `icons`;
- `execution.taskSupport` как parsed metadata, без реализации Tasks;
- `_meta`.

При создании `toolsy` proxy:

- `inputSchema` маппится в `ToolManifest.Parameters`;
- `outputSchema` маппится в `ToolManifest.OutputSchema`;
- tool annotations продолжают маппиться в policy flags без ослабления fail-closed semantics;
- отсутствие или `null` вместо обязательного `inputSchema` является contract error;
- tool names проверяются по ограничениям MCP `2025-11-25`;
- серверный tool с `taskSupport: required` не экспортируется как исполнимый proxy, поскольку Tasks вне scope; возвращается deterministic unsupported-feature error.

Клиент обрабатывает `notifications/tools/list_changed`. Нужен явный invalidation/reload contract; существующий registry не должен молча считаться актуальным после notification.

### 5.3. Tool result

`CallToolResult` должен lossless поддерживать:

- `content`;
- `structuredContent`;
- `isError`;
- `_meta`.

Content является tagged union:

- text: `type`, `text`, annotations, `_meta`;
- image: `type`, `data`, `mimeType`, annotations, `_meta`;
- audio: `type`, `data`, `mimeType`, annotations, `_meta`;
- resource link: `type`, `uri`, `name`, `title`, `description`, `mimeType`, integer `size` (lossless JSON number), icons, annotations, `_meta`;
- embedded resource: `type`, `resource`, annotations, `_meta`.

Поля `base64` и `mediaType` удаляются: wire names спецификации — `data` и `mimeType`.

Mapping результата в `toolsy.Chunk`:

- при наличии `structuredContent` final chunk использует `MimeTypeJSON`, сохраняет canonical JSON в `Data` и typed/lossless result в `TypedResult`/envelope;
- `outputSchema`, если объявлена, применяется как output contract до выдачи success result;
- unstructured content форматируется детерминированно для LLM, но исходный typed content result остается доступен без повторного JSON shape sniffing;
- binary content не теряется: data и MIME остаются доступны в typed result, даже если textual projection использует data URI или placeholder;
- `isError: true` маппится в structured tool execution error, а не protocol error;
- input validation errors сервера ожидаются как tool execution errors и не переименовываются во внутренние transport failures.

### 5.4. Resources

Разделить tool content DTO и resource contents DTO. `resources/read` должен поддерживать:

- text resource: `uri`, optional `mimeType`, `text`, `_meta`;
- binary resource: `uri`, optional `mimeType`, `blob`, `_meta`.

Нельзя декодировать `resources/read.contents` через DTO, рассчитанный только на tool `ContentBlock`.

`GetResourceTool` сохраняется как bridge для LLM, но результат должен иметь deterministic typed envelope и корректный MIME. При отсутствии server resources capability метод возвращает contract error.

В scope также входит обработка `notifications/resources/list_changed` и `notifications/resources/updated`, если сервер объявил соответствующие flags и клиент подписался.
`resources/subscribe` принимает только object-shaped `EmptyResult`; malformed success payload не меняет локальный subscription state.

### 5.5. Prompts

Актуализировать prompt DTO до `2025-11-25`:

- prompt metadata: title, icons, arguments, `_meta`;
- prompt message roles и content blocks используют актуальный tagged union;
- pagination остается cursor-based;
- `notifications/prompts/list_changed` инвалидирует cached/discovered prompt snapshot;
- вызов prompt methods без prompts capability завершается локальной contract error.

## 6. Progress, cancellation и errors

### 6.1. Progress

- progress token: string или number, включая fractional/exponent forms, уникальный среди active requests;
- token передается только через `_meta.progressToken`;
- notification fields: `progressToken`, `progress`, optional `total`, optional `message`;
- `progress` и `total` поддерживают floating point;
- progress обязан монотонно возрастать для одного token; regression логируется/отбрасывается как protocol violation;
- после terminal response callback удаляется, дальнейшие notifications игнорируются;
- преобразование в `toolsy.ProgressInfo` не должно молча терять дробные значения: при необходимости core contract `ProgressInfo` расширяется clear-break изменением.

### 6.2. Cancellation

- context cancellation, timeout или ошибка `yield` отправляют `notifications/cancelled` с исходным JSON-RPC request id;
- optional reason передается, если он безопасен для wire/logging;
- cancellation является best effort и не задерживает возврат дольше bounded timeout;
- исходный execution result остается `context.Canceled`, `context.DeadlineExceeded` или `toolsy.ErrStreamAborted` согласно причине;
- гонка, при которой request id становится известен только после завершения RPC, должна быть устранена contract-тестом.

### 6.3. Typed errors

Добавить различимые error classes:

- unsupported protocol version;
- capability not negotiated;
- unsupported MCP feature;
- invalid/malformed MCP payload;
- JSON-RPC protocol error;
- HTTP/session/auth transport error;
- transport closed/crashed;
- remote tool execution error.

Ошибки не должны включать access tokens, Authorization headers, полный binary payload или неограниченный server response.
`error.code` обязан быть математически целым JSON number; точные формы вроде `1.0` и `1e0` допустимы, `1.5` — protocol violation.

`Client.Close` идемпотентен, дожидается остановки transport dispatch и закрывает каналы invalidation/log events, чтобы документированный `range` завершался.

## 7. Contract-first test plan

Сначала добавить golden wire fixtures по официальной schema `2025-11-25`, затем менять реализацию.

Обязательные test groups:

### 7.1. Lifecycle

- exact `2025-11-25` negotiation success;
- mismatch fail before initialized;
- operation before initialize rejected;
- missing capability rejected locally;
- only implemented client capabilities advertised.

### 7.2. JSON-RPC peer

- request и notification с одинаковым method различаются по наличию id;
- incoming `roots/list` получает response с исходным numeric или string id;
- unknown incoming method получает `-32601`;
- concurrent bidirectional calls не путают correlation;
- crash/close unblocks every pending request.

### 7.3. Streamable HTTP

- JSON response to POST;
- SSE response to POST;
- `202 Accepted` notification;
- GET server stream;
- session/header propagation;
- version header propagation;
- SSE disconnect/reconnect with `Last-Event-ID`;
- `404` session expiration;
- bounded bodies, SSRF rejection, redirect and cancellation cases;
- no legacy endpoint-event fallback.

### 7.4. Wire DTO

- structured tool output and output schema;
- text/image/audio/resource-link/embedded-resource blocks;
- exact `data`/`mimeType` field names;
- binary and text resource contents;
- icons, annotations and unknown `_meta` round-trip;
- JSON Schema 2020-12 keywords accepted;
- `taskSupport: required` rejected deterministically.

### 7.5. Progress/cancellation

- `_meta.progressToken` exact request shape;
- string and number tokens, including fractional and exponent forms;
- fractional progress/total and `message`;
- monotonicity;
- cancellation before response still sends the active request id;
- yield abort sends cancellation exactly once.

Все тесты пишутся в AAA-стиле с явно отделенными Arrange, Act, Assert. Adversarial fixtures обязательны для malformed ids, duplicate responses, unknown content types, oversized SSE events, forged session ids и notifications после завершения request.

## 8. Documentation and migration

Обновить:

- `mcp/README.md`;
- package comments в `mcp/protocol.go` и transport files;
- `.cursor/docs/mcp.md`;
- root `CHANGELOG.md`;
- examples для stdio и Streamable HTTP.

Migration notes должны прямо сказать:

- `NewSSETransport`, `SSETransportOption` и legacy SSE options удалены;
- новый remote entry point — `NewStreamableHTTPTransport`;
- поддерживается только MCP `2025-11-25`;
- roots передаются/возвращаются как `file://` URI через `roots/list`;
- progress перемещен в `_meta`;
- старые content fields `base64`/`mediaType` удалены;
- старые callers должны перейти на актуальные typed content/results DTO;
- compatibility shim и deprecated aliases отсутствуют.

## 9. Definition of Done

- [ ] Клиент объявляет и принимает только MCP `2025-11-25`.
- [ ] Любой protocol version mismatch завершается fail closed до operation phase.
- [ ] Legacy HTTP+SSE implementation и публичный API удалены.
- [ ] Stdio и Streamable HTTP реализуют bidirectional JSON-RPC peer contract.
- [ ] Streamable HTTP соблюдает POST/GET, Accept, version, session и resume contracts.
- [ ] Roots реализованы через `roots/list`; нестандартные initialize roots удалены.
- [ ] Progress использует `_meta.progressToken`, fractional values и `message`.
- [ ] Cancellation всегда имеет доступ к active request id.
- [ ] Tools поддерживают `outputSchema`, `structuredContent`, icons и актуальные annotations.
- [ ] Все актуальные content/resource variants декодируются без потери wire data.
- [ ] Capability checks выполняются до RPC fail closed.
- [ ] List-changed notifications имеют явный invalidation contract.
- [ ] Tasks, sampling и elicitation не объявляются и не вызываются.
- [ ] README, examples, migration notes и `.cursor/docs/mcp.md` синхронизированы с реализацией.
- [ ] Новые тесты следуют AAA и включают adversarial contexts.
- [ ] `make test` проходит.
- [ ] `make lint` проходит.

## 10. Release gate

Использовать `make release-break`.

Причины:

- удаляется `SSETransport` и связанный публичный API;
- меняется `Transport` contract;
- меняются exported MCP DTO;
- удаляется поддержка старой protocol revision;
- меняются roots, progress, content и error semantics.

Patch/minor release для этой задачи недопустим: compatibility layer явно не требуется.
~~~~

</details>

## Критерии готовности

См. раздел «9. Definition of Done» в исходной постановке.

## Заметки

В 7b5cf0b реализован клиент для версии протокола 2025-11-25. Затем заменён протоколом 2026-07-28 и официальным SDK. Это закрытый исторический этап, а не обещание поддержки старого клиента в текущем mcp.

История изменений — [7b5cf0b](https://github.com/skosovsky/toolsy/commit/7b5cf0bcf56fdb87e2fe7c13a80112ffe1fae1ec), [5993227](https://github.com/skosovsky/toolsy/commit/5993227f01e6551d0d6c8f77aaa2855c7d03a7ea), [817f3d6](https://github.com/skosovsky/toolsy/commit/817f3d65809fc363159a93dbea5f134ac5ea1540).

Источник: `.cursor/docs/task33.md`. Архивный текст, команды автоматически не выполнять.

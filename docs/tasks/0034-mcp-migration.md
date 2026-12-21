---
id: 0034
title: "Миграция клиента MCP 2026-07-28"
status: done
priority: medium
created: 2026-08-06
---

## Зачем

Добавить актуальные DTO `DiscoverParams`/`DiscoverResult` по официальной schema.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task34 — MCP 2026-07-28 client: strict clear-break migration

## 0. Decision record

Целевая спецификация: Model Context Protocol revision `2026-07-28`.

Официальные источники контракта:

- specification: `https://modelcontextprotocol.io/specification/2026-07-28`;
- changelog: `https://modelcontextprotocol.io/specification/2026-07-28/changelog`;
- versioning: `https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning`;
- transports: `https://modelcontextprotocol.io/specification/2026-07-28/basic/transports`;
- server discovery: `https://modelcontextprotocol.io/specification/2026-07-28/server/discovery`;
- tools: `https://modelcontextprotocol.io/specification/2026-07-28/server/tools`;
- resources: `https://modelcontextprotocol.io/specification/2026-07-28/server/resources`;
- prompts: `https://modelcontextprotocol.io/specification/2026-07-28/server/prompts`;
- schema: `https://modelcontextprotocol.io/specification/2026-07-28/schema`.

Перед реализацией ссылки и wire schema необходимо зафиксировать в contract fixtures. Prose и schema вместе являются исполняемым контрактом; SDK implementation не является источником истины.

Это намеренный clear break:

- поддерживается ровно одна protocol revision: `2026-07-28`;
- `2025-11-25` и более старые ревизии полностью удаляются;
- `initialize` и `notifications/initialized` не отправляются и не принимаются;
- fallback с `server/discover` на legacy `initialize` запрещен;
- protocol negotiation down не реализуется;
- stateful MCP sessions, `Mcp-Session-Id`, standalone HTTP GET и SSE resume удаляются;
- compatibility aliases, deprecated options, dual-era DTO и runtime feature flags запрещены;
- несовместимые публичные API можно удалить или заменить без deprecated shim;
- модуль остается MCP client/bridge; MCP server implementation не добавляется.

`task33` остается историческим материалом по `2025-11-25` и не может использоваться как актуальный protocol contract. Актуальный module contract находится в `.cursor/docs/mcp.md`.

## 1. Цель

Перевести `github.com/skosovsky/toolsy/mcp` на stateless MCP `2026-07-28`, сохранив строгую, typed и fail-closed границу между MCP wire protocol и `toolsy`.

Результат должен:

- подключаться только к серверам, явно поддерживающим `2026-07-28`;
- использовать `server/discover` вместо session-era handshake;
- делать каждый request self-describing через reserved MCP `_meta`;
- реализовывать stateless stdio и Streamable HTTP без скрытого connection state;
- поддерживать актуальные tools, resources и prompts DTO;
- валидировать обязательный `resultType` и актуальные cache metadata;
- получать opt-in server notifications через `subscriptions/listen`;
- не сохранять legacy lifecycle, session, GET polling или resume код;
- транслировать MCP tools/results в `toolsy` без JSON shape sniffing;
- сохранять bounded I/O, SSRF protection, typed errors и adversarial fail-closed semantics.

## 2. Scope и non-goals

### 2.1. В scope

- единственная константа `ProtocolVersion = "2026-07-28"`;
- `server/discover` как обязательный bootstrap в публичном `Connect` flow;
- strict exact-version selection без downgrade;
- per-request MCP metadata и per-result server metadata;
- stdio transport;
- stateless single-endpoint Streamable HTTP POST transport;
- обязательные `MCP-Protocol-Version`, `Mcp-Method` и method-specific `Mcp-Name` headers;
- `consumer-4b8c3-header` validation и `Mcp-Param-*` mirroring для HTTP `tools/call`;
- tools, resources, resource templates и prompts;
- `resultType: "complete"` и typed detection of `resultType: "input_required"`;
- `ttlMs` и `cacheScope` для cacheable results;
- `subscriptions/listen` для поддерживаемых list/resource notifications;
- progress, request-scoped logging notifications и cancellation в разрешенной `2026-07-28` форме;
- JSON Schema 2020-12 validation, включая local `$ref` resolution и bounded composition;
- typed errors для новых MCP-reserved JSON-RPC codes;
- contract fixtures, migration notes, examples и adversarial tests.

### 2.2. Явно не в scope

- MCP `2025-11-25`, `2025-06-18` и более старые revisions;
- fallback на `initialize` при `Method not found`, timeout или malformed discovery;
- stateful HTTP transport и sticky sessions;
- legacy HTTP+SSE transport;
- standalone Streamable HTTP GET;
- `Last-Event-ID`, SSE event-id resume и message redelivery;
- MCP server implementation;
- встроенная OAuth login/discovery/consent/token-storage orchestration;
- MCP Apps, Enterprise-Managed Authorization и Tasks extension;
- provider-specific sampling implementation;
- UI для elicitation;
- автоматическое повторение side-effecting tool call после обрыва response stream.

Не реализованные capabilities и extensions не объявляются. Получение `input_required` для capability, которую клиент не объявлял, завершается typed unsupported-feature/contract error и не запускает скрытый retry.

### 2.3. Удаляемые deprecated features

В рамках clear break удалить из публичного и внутреннего контракта:

- Roots API и `WithClientRoots`;
- `roots/list` request handler;
- `notifications/roots/list_changed`;
- `logging/setLevel` и отдельный negotiated logging capability;
- session-era resource subscribe/unsubscribe RPC;
- base-protocol `ping`, удаленный в `2026-07-28`.

Roots, Sampling и Logging формально находятся в deprecation window спецификации, но новая реализация `toolsy/mcp` их не принимает: задача намеренно сокращает surface до недепрекейтнутого клиентского ядра.

## 3. Public protocol contract

### 3.1. Protocol version и bootstrap

Единственный version constant:

```go
const ProtocolVersion = "2026-07-28"
```

Новый `Connect` flow:

1. Запустить transport.
2. Отправить `server/discover` в форме `2026-07-28`.
3. Проверить schema и reserved `_meta` ответа.
4. Убедиться, что wire-поле `supportedVersions` содержит точное значение `2026-07-28`.
5. Зафиксировать immutable snapshot server capabilities/identity.
6. Перейти в operation-ready state без `initialize` и `notifications/initialized`.
7. При любой ошибке discovery закрыть transport и вернуть typed error.

Запрещено:

- принимать `2025-11-25`, даже если сервер объявляет только ее;
- выбирать «максимальную общую» старую версию;
- трактовать `-32601`, timeout или EOF discovery как приглашение к legacy handshake;
- отправлять operation request до успешной проверки discovery;
- использовать ранее сохраненные capabilities после reconnect без нового discovery.

### 3.2. Self-describing requests

Каждый исходящий operation request должен содержать в `params._meta`:

- `io.modelcontextprotocol/protocolVersion = "2026-07-28"`;
- `io.modelcontextprotocol/clientCapabilities` — immutable snapshot реально поддерживаемых capabilities;
- `io.modelcontextprotocol/clientInfo` — metadata реализации клиента.

Transport и method-specific код не собирают эти поля независимо. Нужен один typed envelope builder, который:

- добавляет reserved metadata ко всем requests;
- запрещает caller extensions подменять reserved keys;
- deep-clone'ит caller-owned extension data;
- валидирует результат перед encode;
- не добавляет session-derived state.

Каждый result может содержать `io.modelcontextprotocol/serverInfo` в `_meta`. Well-formed значение сохраняется как display/debug metadata; malformed трактуется как отсутствующее, а не как authorization signal и не как повод менять поведение клиента.

### 3.3. Discovery и capabilities

Добавить актуальные DTO `DiscoverParams`/`DiscoverResult` по официальной schema.

Требования:

- `supportedVersions` валидируется как непустой уникальный список; alias `supportedProtocolVersions` не принимается;
- exact `2026-07-28` membership обязателен;
- server capabilities и extensions сохраняются lossless; official capability extension IDs в `io.modelcontextprotocol/*` допустимы;
- клиент объявляет только реально реализованные core capabilities;
- capability checks выполняются локально до отправки RPC;
- discovery result не смешивается с operation result DTO;
- duplicate keys завершаются fail closed; capability extension declarations, включая official MCP IDs, остаются inert до явной регистрации codec;
- server identity читается из актуального `_meta`, а не из удаленного legacy поля DTO.
- discovery result сохраняет те же обязательные cache hints (`ttlMs`, `cacheScope`), что и остальные cacheable results.

### 3.4. Result union

Все result DTO должны реализовать актуальный tagged union:

- `resultType: "complete"` — terminal success result;
- `resultType: "input_required"` — промежуточный MRTR result.

Для принятой версии отсутствие `resultType`, `null`, неизвестное значение или поля чужого variant являются protocol violation. Правило совместимости «missing means complete» для старых серверов здесь не применяется, потому что старые protocol revisions не принимаются.

В рамках этой задачи:

- complete results декодируются в method-specific typed DTO;
- input-required results декодируются lossless в typed `InputRequiredResult`;
- `input_required` разрешен только для `tools/call`, `resources/read` и `prompts/get`; для discovery/list/subscribe и прочих methods это protocol violation;
- interim variant содержит `inputRequests` и/или `requestState` по schema; пустой `input_required` без ни одного interim поля отклоняется;
- при host-driven повторе `inputResponses` передают ответы только текущего round, а opaque `requestState` возвращается byte-exact; core не доверяет ему и не накапливает ответы между rounds;
- автоматический MRTR retry не выполняется;
- если соответствующая client capability не объявлена, возвращается typed unsupported-feature error;
- API не должен выдавать `input_required` за обычный tool success.

### 3.5. Extensions и BYO types

Core не должен зависеть от конкретных extension DTO. Использовать Bring Your Own Types:

- core хранит capability extension declarations и additive metadata как validated `json.RawMessage`/lossless equivalent;
- host может зарегистрировать typed codec/handler для vendor и official `io.modelcontextprotocol/*` capability extension ID отдельным API;
- отсутствие codec не делает неизвестное объявленное extension содержимое core feature;
- регистрация codec не рекламирует и не активирует capability автоматически;
- caller-owned `Meta.Extra` не может создавать reserved MetaObject key: reserved считается namespace, у которого второй DNS label равен `mcp` или `modelcontextprotocol`;
- capability advertisements `logging`, `completions`, `experimental` сохраняются как inert raw declarations, но не восстанавливают legacy runtime API.
- Tasks/MCP Apps не получают встроенную реализацию в этой задаче.

## 4. Transport contract

### 4.1. Общий request/response peer

Transport остается request-oriented JSON-RPC peer, но session-era bidirectional request channel удаляется.

Обязательные свойства:

- outgoing request ID доступен до ожидания result;
- request, response и request-scoped notification коррелируются точно;
- numeric IDs сохраняются lossless и обязаны быть математически целыми;
- duplicate/unknown terminal response fail closed закрывает peer;
- context cancellation завершает локальный pending request ровно один раз;
- transport crash разблокирует все waiters;
- bounded queues не превращаются в unbounded memory retention;
- shutdown идемпотентен и не оставляет goroutine/process leaks;
- старый incoming server-request dispatcher удаляется вместе с roots/sampling/elicitation session-era flow.

### 4.2. Stdio

Stdio остается одним JSON-RPC message на строку.

Требования:

- клиент первым отправляет `server/discover`;
- stdout содержит только protocol frames;
- stderr логируется bounded и не считается protocol error;
- один serialized writer исключает interleaved JSON;
- pre-cancelled request не получает ID и не попадает в writer queue;
- process exit/crash завершает все requests typed transport error;
- close завершает полное дерево дочернего процесса;
- Windows Job Object и Unix process-group guarantees сохраняются;
- read/write limits и cancellation precedence сохраняются fail closed;
- unsolicited legacy `initialize`/server request не переводит lifecycle в другой режим.

### 4.3. Stateless Streamable HTTP

Оставить единый MCP endpoint и только HTTP POST.

Каждый request:

- содержит `MCP-Protocol-Version: 2026-07-28`;
- содержит точный `Mcp-Method`;
- содержит `Mcp-Name` ровно для `tools/call` (`params.name`), `prompts/get` (`params.name`) и `resources/read` (`params.uri`); для остальных methods header отсутствует;
- использует `Accept: application/json, text/event-stream`;
- содержит self-describing `_meta` в JSON-RPC params;
- не содержит `Mcp-Session-Id`;
- не зависит от cookies или transport session для protocol correctness.

Response:

- может быть terminal JSON или request-scoped SSE stream;
- progress/logging notifications разрешены только в stream исходного request;
- broken stream завершает in-flight request; automatic resume запрещен;
- retry создает новый request ID и выполняется только явным решением host;
- библиотека не ретраит tool calls автоматически, независимо от annotations/idempotency hints;
- `202 Accepted` обрабатывается только там, где это разрешено method contract;
- invalid `Mcp-Method`/`Mcp-Name` correspondence и новые reserved header errors возвращаются typed errors.

`consumer-4b8c3-header` и `Mcp-Param-*` — часть обязательного HTTP contract:

- annotation читается только из статических top-level `inputSchema.properties`; nested/dynamic properties не зеркалируются;
- annotation разрешена только для `string`, `integer` и `boolean`; `number`, union, array, object и null запрещены, integer argument обязан быть в JSON safe-integer range `[-(2^53-1), 2^53-1]`;
- suffix непуст, состоит только из RFC 9110 `tchar` и уникален без учета регистра;
- invalid annotation исключает только malformed tool из discovery result, не роняет весь `tools/list`;
- present non-null argument зеркалируется в `Mcp-Param-{suffix}`; missing и `null` header не создают;
- safe visible ASCII передается как есть; non-ASCII, control bytes, leading/trailing whitespace и literal, сам похожий на sentinel, кодируют UTF-8 standard Base64 и оборачивают в exact sentinel `=?base64?{value}?=`;
- caller/request decorator не может подменить `Mcp-*`, `Mcp-Param-*` и body-derived routing values;
- HTTP `400` с коррелированной JSON-RPC ошибкой `HeaderMismatch` (`-32020`) декодируется как protocol error, а не как generic `HTTPError`.

Полностью удалить:

- `MCP-Session-Id` storage/validation;
- session-expired `404` semantics;
- DELETE-on-close;
- standalone GET polling loop;
- `Last-Event-ID`;
- per-POST resume cursor/retry state;
- SSE redelivery/deduplication, существующие только для старой revision.

SSRF-safe dialer, redirect policy, header-only request decoration, response limits, body draining и secret-safe diagnostics сохраняются.

### 4.4. `subscriptions/listen`

List/resource invalidation переносится на отдельный long-lived POST response stream:

- клиент явно выбирает поддерживаемые notification types;
- первое SSE message — acknowledgment; до него notifications запрещены;
- acknowledgment фиксирует effective filter (server может сузить requested filter), а `io.modelcontextprotocol/subscriptionId` в `_meta` валидируется и сохраняется;
- notification принимается только для активной subscription и выбранного type;
- every notification требует exact active `io.modelcontextprotocol/subscriptionId` и должна соответствовать effective, а не исходно requested, filter;
- request-scoped progress/log notifications не принимаются из subscription stream;
- reconnect/resubscribe является явной host policy, без скрытого бесконечного retry;
- close корректно завершает stream и consumer channels;
- stale discovery generations остаются authoritative даже при overflow consumer channel.

Старые `resources/subscribe`, `resources/unsubscribe` и GET notification stream удаляются.

## 5. Client features

### 5.1. Tools

Актуализировать `tools/list` и `tools/call` DTO.

Требования:

- tool schema следует MCP `2026-07-28`;
- `inputSchema`/`outputSchema` принимают JSON Schema 2020-12, включая разрешенные `$ref`;
- при отсутствии `$schema` диалект по умолчанию — 2020-12; явно указанный поддерживаемый draft не переписывается на 2020-12; unknown dialect fail closed;
- `$ref` resolution bounded и не выполняет произвольный network fetch;
- numeric constraints сохраняются lossless;
- list result требует `resultType`, `ttlMs` и `cacheScope`;
- tool order сохраняется как получен; host snapshot имеет deterministic digest;
- `Mcp-Name` точно соответствует wire `name` для `tools/call`;
- `structuredContent` может быть любым JSON value, а не только object;
- output validation применяется симметрично к decoded и programmatically constructed values;
- annotations остаются hints, а не authorization policy;
- `isError: true` остается remote tool execution error, не JSON-RPC error.

### 5.2. Resources и prompts

Актуализировать:

- `resources/list`;
- `resources/templates/list`;
- `resources/read`;
- `prompts/list`;
- `prompts/get`.

Для cacheable results обязательны `resultType`, `ttlMs`, `cacheScope`. URI, content tagged unions, annotations, icons и `_meta` проходят symmetric encode/decode validation.

List/read snapshots должны сохранять cache metadata публично или через typed snapshot API. Библиотека не должна незаметно возвращать stale данные после TTL; caching policy остается ответственностью host, если отдельный cache не реализован явно.

### 5.3. Cache contract

Добавить typed:

```go
type CacheScope string

const (
    CacheScopePublic  CacheScope = "public"
    CacheScopePrivate CacheScope = "private"
)

type CacheInfo struct {
    TTLMillis  JSONNumber
    CacheScope CacheScope
}
```

Точная Go-форма может отличаться, но контракт обязан:

- не терять integer precision;
- отклонять negative/fractional/out-of-range TTL согласно schema;
- различать missing, `null` и zero;
- запрещать неизвестный cache scope;
- включать cache metadata в discovery/snapshot digest, где она влияет на reuse;
- не превращать protocol freshness hint в скрытый background refresh.

## 6. Progress, cancellation, errors и security

### 6.1. Progress и request-scoped logging

- progress token и notification shape обновляются по schema `2026-07-28`;
- notification принимается только из response stream соответствующего active request;
- token сравнивается lossless;
- progress остается finite и monotonic по действующему контракту;
- log level задается per request через актуальный reserved `_meta` key;
- клиент не отправляет `logging/setLevel`;
- unsolicited logging notification без request opt-in игнорируется/отклоняется по spec и не попадает в общий session channel.

### 6.2. Cancellation и retry boundary

- local context cancellation отменяет request-scoped HTTP/stdio operation;
- Streamable HTTP cancellation закрывает/отменяет конкретный POST/SSE request context и не отправляет `notifications/cancelled`;
- stdio не имеет per-request stream, поэтому после wire-delivery отправляет `notifications/cancelled` с exact original raw request ID; pre-delivery cancel notification не создает;
- cancellation выигрывает у read-limit/transport mapping согласно общей error precedence;
- response после terminal cancellation не может завершить другой request;
- library-level automatic retry отсутствует;
- новый host retry всегда получает новый request ID;
- destructive и non-idempotent tool calls никогда не повторяются скрыто;
- abort/close bounded и не оставляет active writer/reader goroutines.

### 6.3. Typed errors

Добавить/актуализировать различимые errors:

- `UnsupportedProtocolVersion` (`-32022`);
- `MissingRequiredClientCapability` (`-32021`);
- `HeaderMismatch` (`-32020`);
- discovery/version selection error;
- invalid/malformed MCP payload;
- unsupported result/extension/MRTR feature;
- JSON-RPC error;
- HTTP/stdio transport error;
- remote tool execution error;
- stale discovery/subscription snapshot.

Удалить session-specific error surface, включая `ErrSessionExpired`, если он больше нигде не используется.

Diagnostics не содержат Authorization/cookie headers, access tokens, полный binary content, unbounded response body или неограниченные extension payloads.

## 7. Implementation slices

Реализовывать последовательно, каждый slice оставляет module tests зеленым либо находится в отдельном явно незавершенном commit:

1. Зафиксировать byte-exact official schema/golden fixtures `2026-07-28` и negative fixtures. Schema artifact должен иметь immutable upstream commit/path, SHA-256 manifest и executable preflight verification.
2. Заменить protocol constants и wire DTO/result unions.
3. Реализовать request/result `_meta` envelope и reserved-key validation.
4. Заменить lifecycle на strict `server/discover` flow.
5. Удалить legacy initialize/session/roots/logging/ping APIs и errors.
6. Перевести stdio на stateless request flow.
7. Переписать Streamable HTTP: POST-only, routing headers, no session/resume.
8. Реализовать `subscriptions/listen` и invalidation generations.
9. Актуализировать tools/resources/prompts и cacheable results.
10. Обновить `toolsy` proxy mapping, examples, migration docs и release gates.
11. Выполнить adversarial/race/leak verification всего модуля.

Legacy code удаляется в том же slice, где появляется его замена. Параллельные old/new implementations и временные runtime switches не допускаются.

## 8. Contract-first test plan

Все тесты следуют AAA: Arrange, Act, Assert явно отделены. Сначала создаются wire fixtures и failing tests, затем implementation.

### 8.1. Version и lifecycle

- exact `2026-07-28` discovery success;
- discovery без target version fail closed;
- сервер с единственной `2025-11-25` отклоняется;
- `server/discover` `-32601`, timeout, malformed response и EOF не запускают fallback;
- ни один test request не содержит `initialize`/`notifications/initialized`;
- operation before discovery completion rejected;
- reconnect требует новый discovery snapshot.

### 8.2. Request/result metadata

- каждый request содержит exact protocol/capabilities/client-info metadata;
- reserved-key injection rejected on encode;
- caller-owned maps/bytes не alias'ятся;
- protocol-owned reserved `_meta` keys не могут быть заданы caller `Meta.Extra`; MetaObject namespace reserved, когда второй DNS label равен `mcp` или `modelcontextprotocol`. Valid non-reserved caller metadata сохраняется lossless; optional `clientInfo` остается protocol-owned;
- official `io.modelcontextprotocol/*` capability extension IDs принимаются lossless и могут иметь explicit codec; без codec они inert. `logging`/`completions`/`experimental` advertisements не создают legacy API;
- server info читается из result `_meta`;
- missing/unknown/null `resultType` rejected;
- duplicate JSON object keys, включая known/reserved fields, fail closed до DTO mapping;
- `input_required` не маппится в complete result.

### 8.3. Streamable HTTP

- exact routing/version headers;
- valid/invalid/case-colliding `consumer-4b8c3-header` annotations;
- exact `Mcp-Param-*` primitive formatting и Base64 sentinel `=?base64?...?=` edge cases;
- JSON response;
- request-scoped SSE response;
- отсутствие session header, GET, DELETE и Last-Event-ID;
- broken SSE не возобновляется;
- no automatic retry after transport failure;
- `HeaderMismatch`, missing capability и unsupported version errors typed;
- SSRF, redirect, body limit, malformed media type и cancellation adversarial cases.

### 8.4. Stdio и JSON-RPC

- discovery is first request;
- serialized concurrent writes;
- numeric/string ID exact correlation;
- malformed/duplicate/unknown terminal response fail closed;
- process crash unblocks all pending requests;
- close/cancel has no goroutine or child-process leak;
- stdio cancellation после delivery отправляет `notifications/cancelled`, HTTP cancellation его не отправляет;
- legacy incoming requests не активируют удаленный bidirectional handler.

### 8.5. Subscriptions

- `subscriptions/listen` POST and acknowledgment;
- acknowledgment является первым message, фиксирует effective filter и active subscription ID;
- exact subscription ID correlation;
- only opted-in notifications delivered;
- request-scoped events rejected from subscription stream;
- stream failure closes subscription without hidden retry;
- stale generation invalidates previously created proxies;
- bounded consumer overflow does not hide generation advancement.

### 8.6. Tools/resources/prompts/cache

- required `ttlMs`/`cacheScope` accepted and preserved;
- missing/null/fractional/negative TTL rejected where prohibited;
- arbitrary JSON `structuredContent` round-trips lossless;
- local `$ref` works; remote/unbounded refs fail closed;
- schema composition has explicit resource limits;
- content/resource unions validate symmetrically;
- tool `isError` remains remote execution error;
- old `2025-11-25` fixtures fail deterministically.

### 8.7. Negative compatibility gates

Добавить grep/compile/runtime gates, доказывающие отсутствие:

- `2025-11-25` в production `mcp/*.go`;
- initialize DTO/method handlers;
- `MCP-Session-Id` storage, emission и response parsing; literal в decorator reserved-header denylist допустим как security gate;
- `ErrSessionExpired`;
- standalone GET/DELETE transport methods;
- `Last-Event-ID` emission/parsing и resume cursors; literal в decorator reserved-header denylist допустим как security gate;
- `WithClientRoots` и roots handlers;
- `logging/setLevel`;
- version fallback/compatibility flags.

Упоминания старой revision допустимы только в migration docs и explicit negative test fixtures.

## 9. Documentation and migration

Обновить:

- `mcp/README.md`;
- `mcp/protocol.go` package comment;
- `.cursor/docs/mcp.md` как актуальный module contract;
- root `README.md` MCP section;
- `CHANGELOG.md`;
- stdio и Streamable HTTP examples;
- создать `docs/migration-task34.md`.

Migration guide обязан явно перечислить:

- единственная версия — `2026-07-28`;
- `Connect` больше не выполняет initialize handshake;
- сервер обязан поддерживать `server/discover` и exact target revision;
- downgrade/fallback отсутствует;
- sessions и `Mcp-Session-Id` удалены;
- HTTP transport больше не делает GET, resume и DELETE-on-close;
- routing headers обязательны;
- roots и session logging API удалены;
- results требуют `resultType`;
- list/read results требуют cache metadata;
- invalidations переходят на `subscriptions/listen`;
- automatic tool-call retry отсутствует;
- какие exported DTO/options/errors удалены или заменены.

## 10. Definition of Done

- [ ] `ProtocolVersion` равен только `2026-07-28`.
- [ ] `Connect` использует `server/discover` и не содержит legacy fallback.
- [ ] Сервер без exact `2026-07-28` отклоняется до operation phase.
- [ ] `initialize`/`notifications/initialized` удалены из production implementation.
- [ ] Каждый operation request self-describing и проходит reserved `_meta` validation.
- [ ] Все results требуют актуальный `resultType`.
- [ ] Stdio соответствует stateless request contract.
- [ ] Streamable HTTP использует только POST и обязательные routing/version headers.
- [ ] Session ID, GET polling, DELETE-on-close и SSE resume полностью удалены.
- [ ] `subscriptions/listen` заменяет старые notification/subscription paths.
- [ ] Tools/resources/prompts используют актуальные schema и cache metadata.
- [ ] Arbitrary JSON structured output сохраняется lossless.
- [ ] Deprecated Roots/Logging APIs удалены без aliases.
- [ ] Новые MCP-reserved error codes представлены typed errors.
- [ ] Capability checks выполняются до RPC.
- [ ] Нет automatic retry side-effecting requests.
- [ ] Нет compatibility flags, shims и dual-era DTO.
- [ ] Wire fixtures основаны на byte-exact official `2026-07-28` schema; pinned source commit/path и SHA-256 проверяются preflight'ом.
- [ ] Тесты написаны в AAA и включают adversarial contexts.
- [ ] Race/leak/process-tree tests проходят.
- [ ] README, examples, changelog, migration guide и `.cursor/docs/mcp.md` синхронизированы.
- [ ] `go test -race ./...` в модуле `mcp` проходит.
- [ ] `make test` проходит для workspace.
- [ ] `make lint` проходит для workspace.
- [ ] `make task34-preflight` проходит без изменения git state.
- [ ] После отдельного явного подтверждения destructive `make release-break` проходит.

## 11. Release gate

Сначала использовать безопасный read-only gate: `make task34-preflight`. Actual major/clear-break release выполняется отдельно через `make release-break`; этот target создает release commit/tag и push'ит tags, поэтому не является review-командой.

Причины:

- полностью меняется lifecycle;
- удаляется protocol-level session model;
- меняется HTTP transport contract;
- удаляется часть публичных options, DTO и errors;
- меняется result union и cache contract;
- удаляется единственная ранее поддерживаемая protocol revision;
- compatibility layer намеренно запрещен.

Patch/minor release недопустим. Завершение задачи означает, что production-код модуля не умеет говорить на MCP `2025-11-25` даже при явной конфигурации.
~~~~

</details>

## Критерии готовности

См. раздел «10. Definition of Done» в исходной постановке.

## Заметки

Переход на 2026-07-28 включал клиент, транспорт и протокольные тесты. В docs/migration-task34.md контракт явно отмечен как исторический. Текущую реализацию описывают docs/migration-mcp-sdk.md и mcp/README.md.

История изменений — [5993227](https://github.com/skosovsky/toolsy/commit/5993227f01e6551d0d6c8f77aaa2855c7d03a7ea), [817f3d6](https://github.com/skosovsky/toolsy/commit/817f3d65809fc363159a93dbea5f134ac5ea1540).

Источник: `.cursor/docs/task34.md`. Архивный текст, команды автоматически не выполнять.

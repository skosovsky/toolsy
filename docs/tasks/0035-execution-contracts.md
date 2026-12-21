---
id: 0035
title: "Контракты исполнения и адаптеры"
status: done
priority: medium
created: 2026-10-03
---

## Зачем

Устранить расхождения между контрактом исполнения, доступной областью и поведением адаптеров.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task35 — Контракты исполнения, scoped adapters и критические ошибки

Источник: https://github.com/skosovsky/toolsy/issues/3.

## 1. Цель и архитектурные границы

Toolsy остаётся универсальной независимой библиотекой каталога инструментов, типизированных вызовов и контроля исполнения. Контракты должны работать из обычного приложения, CLI и API без agent loop. Доработать недостающие гарантии поверх существующих mechanisms; schemas, envelopes, views и invalidation повторно не проектировать.

Применить clear break: обратную совместимость не сохранять. При замене контракта удалить obsolete API, deprecated aliases, legacy fallback и shim; обновить внутренние потребители и примеры. Это заменяет требования issue об additive compatibility, но не расширяет функциональный scope. Рабочие API вне изменяемого контракта не удалять без причины. Optional profile означает явный выбор capability, а не сохранение старого поведения.

Границы ответственности:

- Core: typed args/results/effects, catalog/view identity, dispatch, policy hooks, bounded outcomes и общие execution ports.
- Optional modules/adapters: protocol mapping, programmatic calls, workspace lifecycle, search index, authorization/elicitation/remote task integration. Зависимости направлены от adapters к core; core не импортирует конкретный backend или протокольный стек.
- Host: authenticated subject/tenant/scope, approver authentication, бизнес-права, credentials, UI/consent, durable continuation, ожидание и scheduling, resource quotas, deployment и infrastructure control plane. Доменные типы передаются по Bring Your Own Types.
- File/backend adapters: normalized paths, conditional writes, expected-content conflicts, multi-file partial outcomes, process handles, output cursors и cleanup. Atomic apply обещать только при поддержке backend. Эти обязанности не добавлять в generic registry.
- Agent planning/iteration, Ask/Plan/Action, принятие планов, обязательный recorder, evaluation, долговременная память, общий Agent type, общий secret store и собственный sandbox runtime не входят в задачу.
- A2A и remote agent lifecycle не входят в MCP profiles. Существующий `agents/` bridge не удалять на основании этой задачи и не переносить в core.

Каждый adapter получает явно переданный ограниченный executor. Если host передал Session, nested call сохраняет её RunPolicy и budget. Нельзя самостоятельно находить root registry или обходить executor через raw handler. Authenticated context приходит от host; model text, remote metadata и найденная tool reference не создают полномочий.

## 2. Проверенная база кода

Перед составлением ТЗ прочитан checkout на commit `5993227f01e6551d0d6c8f77aaa2855c7d03a7ea`. Перед реализацией повторно проверить diff от базы. В рабочем дереве есть пользовательские untracked MCP-файлы, включая прежний SSE transport и tests; их наличие не доказывает актуальность контракта. Не перезаписывать пользовательские изменения; противоречия разрешать адресно.

| Код / символ | Уже реализовано | Требуемая дельта |
|---|---|---|
| `registry.go: runToolWithValidationAndExecute` | Requirements, authorizer, registry policy, runtime requirements и validation до `Tool.Execute` | Композиция с prepared invocation, approval/operation boundary |
| `session.go: Session.Execute`, `runpolicy.go` | RunPolicy только в Session, budget, Env/session binding | Scoped executor в adapters; Registry не объявлять эквивалентом Session |
| `typed_tool.go: prepareTypedToolCall`, `bindTypedArgs` | Binder, typed validation и policy перед handler; result/effects/postconditions validators | Gate и cache replay после актуального binding/authorization |
| `options.go: WithRequiresConfirmation`, `toolkits/human/human.go: AsTools` | Manifest flag и pause с action/reason | Bound durable grant, consume/claim, повторная авторизация |
| `middleware_idempotency.go` | Get → Execute → Put; key из имени/raw args; только последние result bytes | Scoped operations и исправление двух P1 из раздела 13 |
| `registry_view.go: View`, `RestoreView`, `ManifestSet` | Subset, composed policy, snapshot ID, manifest/policy digests | Search/resolve поверх существующей identity |
| `exectool/tool.go: newExecHandler`, `exectool/sandbox.go` | Один Run(language/code/env/files), stdout/stderr/exit/duration | Optional callable bridge и persistent lifecycle |
| `adapters/sandbox/starlark/starlark.go: Run`, `buildPredeclared` | Cancel, bounded output, env и read-only fs | Namespace tools, converters, pending control |
| `adapters/sandbox/host/host.go: Run`, `adapters/sandbox/docker/docker.go` | Одноразовые workspace/container; host non-isolated | Descriptor реальных capabilities и один persistent adapter |
| `mcp/client.go: clientCapabilities`, round methods | Optional capabilities не объявляются; input requests отвергаются; requestState rounds существуют | Независимые capability profiles |
| `mcp/client.go: toolToProxyAtGeneration`, `compileOutputSchema` | Stale checks, raw input и structured output validation | Переиспользовать текущую protocol boundary |
| `mcp/extensions.go: ExtensionRegistry` | Явная регистрация BYOT codecs и lossless payloads | Codec не равен capability implementation |
| `mcp/transport_http.go` | Request decorator, controlled headers, safe transport | Authorization profile поверх transport |
| `builder.go: NewStreamTool`, `chunk_normalize.go: prepareChunk` | Event/MIME/control validation; output schema как описание | Runtime terminal validation и cardinality |
| `callparser.go: ExtractExactlyOne` | Сборка fragments по ID и JSON validation | End marker остаётся ответственностью provider adapter |
| `async.go: AsAsyncTool` | Local goroutine, callback, collection limit и shutdown tracking | Не использовать как remote durable tasks |

Чтение кода не подтверждает опубликованный релиз или прохождение всей test suite. Численные protocol/release identifiers в ТЗ не задаются. Перед реализацией normative schema/prose и extension artifacts закрепить в исполняемых fixtures; утверждения issue о статусе внешних стандартов повторно проверить по первичным источникам. Provider-specific ограничения не переносить в универсальное ядро.

## 3. Покрытие issue и порядок работ

| Карточка | Раздел | Приоритет и условие запуска | Минимальная поставка |
|---|---|---|---|
| TLS-001 | 5 | P1: действия требуют подтверждения | Один trusted issuer и durable store |
| TLS-002 | 6 | P1: repeat delivery, concurrency, recovery side effects | Atomic claim, synchronous terminal, reconciliation |
| TLS-003 | 7 | P2: код комбинирует tools | Bridge для языка Starlark, JSON-compatible marshalling |
| TLS-004 | 8 | P2: файлы/процессы нужны между шагами | Один существующий backend с lifecycle |
| TLS-005 | 9 | P2: подтверждён внешний MCP consumer | Server adapter с фиксированным protocol scope |
| TLS-006 | 10 | P2: измерен большой каталог | Keyword/filter search и lazy resolve |
| TLS-007 | 11 | P2: consumer требует remote capability | Один authorization profile; остальные независимо |
| TLS-008 | 12 | P1 для structured streams | Terminal-result wrapper/validator |

Начать с подтверждённых ошибок раздела 13 и TLS-001/002 на одном пишущем reference tool с crash/replay cases. TLS-008 включать при требовании structured terminal. Остальные карточки активируются по указанным условиям. Весь каталог не является одним release gate.

Для каждой карточки в отчёте фиксировать `implemented`, `deferred` или `rejected`, обоснование, evidence и следующий шаг. Нет подтверждённого consumer — оформить defer, а не молча пропустить пункт. Прежние закрытые аудиты не переоткрывать. При декомпозиции связать дочерние issues с tracking issue.

## 4. Contract-First и общий execution boundary

До реализации каждой активной карточки зафиксировать Go contracts, input/result schemas, state transitions, typed errors, invariants, limits, migration и AAA fixtures. Названия новых API ниже описывают поведение; окончательные сигнатуры вывести из существующих типов до кода. Не вводить универсальный нетипизированный state engine.

Порядок гарантий: scoped selection и registry/session checks → bind/normalize и typed authorization → immutable prepared invocation → approval и atomic operation claim → handler → validation result/effects → terminal outcome → delivery. Cached/recovered result проходит актуальную authorization до раскрытия данных. Прямой, protocol и nested вызовы используют один защищённый путь.

Сейчас registry policy получает raw input раньше typed binder. Внешний middleware с digest raw JSON недостаточен: binder может менять смысл аргументов. Выделить минимальный prepared-invocation seam: binder выполняется один раз на attempt, canonical args immutable, handler получает именно разрешённые значения. Для raw/proxy tools определить эквивалентную boundary. Tool без необходимого seam не рекламирует защищённый profile: отказ до side effect.

Binding включает subject/scope, tool identity, schema/manifest/view/policy fingerprints, canonical args digest и identifier правил canonicalization. Host задаёт доменную identity и trusted policy fingerprints. UI description строится из той же immutable args snapshot. Изменение binding инвалидирует разрешение.

До фиксации API решить и покрыть fixtures: stable operation ID; canonicalization чисел/defaults/null/attachments и secret references; atomic approve-and-claim; recovery после consume; scope delegation; fencing stale attempt; различение execution outcome и delivery failure. Выбранный port предоставляет общий atomic boundary либо доказанный fail-closed recovery protocol. Независимые Consume/Claim без crash contract неприемлемы; транзакция между произвольными stores не обещается.

## 5. TLS-001 — Подтверждение конкретного вызова

### Контракт

Вход: authenticated host subject/scope, immutable prepared invocation, stable operation ID, trusted issuer/approver identity, решение, trusted clock и replay policy. Durable challenge/grant содержит issuer, issued-at, expiry, binding и consume/reservation state. Свободный `request_approval` payload или текст модели не являются разрешением.

Результаты: approved dispatch, pending challenge, rejected, expired, invalid binding. Pending — control outcome с нулём handler calls, не retryable validation failure. Ошибки: `approval_required`, `approval_rejected`, `approval_expired`, `binding_mismatch`, `grant_store_unavailable`, concurrent claim conflict.

### Инварианты

- Gate включается явно и проверяет каждый требующий подтверждения dispatch независимо от entry point. Незащищённый путь нельзя объявлять защищённым по одному manifest flag.
- На resume повторно проверить актуальные права и binding. Grant не обходит ACL.
- Изменение args, subject, tenant/scope, tool/schema/manifest/view/policy fingerprints требует нового разрешения.
- Повтор доставки не создаёт grant или новую logical operation. Concurrent resume допускает максимум один dispatch.
- Recovery использует прежний operation ID и policy TLS-002. Потерянный ответ/consumed grant не разрешают автоматически выпустить новое разрешение и повторить эффект.
- Signed token не заменяет серверную проверку replay/expiry. Store failure закрывает gate.
- Секреты не выводятся в UI, digest preimage diagnostics и logs. Для secret references использовать trusted opaque binding; изменение секрета, влияющее на действие, инвалидирует binding. Хеш redacted display string недостаточен.
- Host аутентифицирует approver и сохраняет continuation; toolsy определяет grant/claim/outcome semantics.

### AAA и миграция

1. Действующий grant → менять каждое binding field → zero handler calls, binding mismatch.
2. Один grant, два workers → concurrent resume → максимум один dispatch, conflict/in-progress у второго.
3. Expired grant, revoked ACL или unavailable store → resume → отказ до side effect.
4. Consume/claim и crash → restore → recovery прежней операции без автоматического нового grant.

MVP: один trusted issuer и durable store adapter. Quorum, UI и корпоративный каталог ролей исключены. Потребитель инвентаризирует flags, заменяет свободный approval payload на bound challenge/grant, подключает store/clock и обновляет custom policies без compatibility aliases.

## 6. TLS-002 — Operation scope и unknown outcome

### Контракт и состояние

Вход: host-generated stable operation ID, namespace, domain scope, request digest, tool/schema identity, attempt ID, явно выбранная downstream idempotency semantics/key и reconciliation port. Host определяет включение subject в scope. Новое намеренное действие с теми же args имеет новый operation ID; repeat delivery сохраняет прежний.

Durable port хранит intent/reservation, active attempt/fencing identity, execution outcome и terminal result. Atomic claim запрещает два локальных dispatch одной операции. Состояния: ready, claimed/in-progress, completed, rejected, unknown. Таблицу переходов и recovery permissions закрепить fixtures.

Outcomes: completed value, `in_progress`, rejected, `unknown_outcome`, digest conflict. Store failure, reconciliation failure и business error различимы. Завершённая операция возвращает полный сохранённый outcome после актуальной authorization. Другой digest под тем же operation ID — conflict.

### Инварианты

- Shared keys включают namespace и host scope. Имя, raw args или transport request ID недостаточны.
- Timeout/crash после начала внешнего запроса может означать unknown outcome. Lease expiry, отсутствие ответа или cancel не доказывают отсутствие эффекта.
- Retry допустим только по явной downstream idempotency либо после reconciliation с проверяемым решением. Downstream key сохраняется между attempts.
- Cancel не откатывает action. Local claim/journal не обещают exactly-once внешний эффект.
- Разделять внешний эффект, invalid output, delivery failure и незаписанный result; они не становятся обычной retryable handler error.
- Stream не записывается completed по последнему случайному chunk; нужен terminal contract TLS-008.
- Approval reservation согласуется с claim; stale worker не завершает чужой attempt. Неизвестные crash windows остаются unknown.

### AAA и миграция

1. Два scopes с одинаковыми args → оба вызова → изолированные results/claims.
2. Remote commit и crash до persistence → restore → unknown/reconciliation, zero blind retries.
3. Один operation ID с другим digest → repeat → conflict до handler.
4. Downstream idempotency → повтор с прежним key → один внешний эффект.
5. Concurrent claims и stale completion → гонка → один dispatch, stale completion denied.
6. Одинаковые args, два намеренных IDs → вызовы → независимые операции.

MVP: synchronous terminal results, host reconciliation callback, fault injection. Scheduler и общие cross-service transactions исключены.

Clear break: удалить двусмысленный `WithIdempotency` contract. Если result cache востребован, предоставить отдельное cache API с безопасным partition и полным outcome contract; compatibility alias не оставлять. Старые записи не читать как operations, использовать отдельный namespace. Host предоставляет identity/store/reconciliation и меняет retry policy.

## 7. TLS-003 — Programmatic registry calls

Вход: immutable view binding, scoped executor и host call context, code, converters, wall-time/tool-call/output limits. Результаты: typed tool outcome либо bounded script value, отдельные diagnostics и pending control. Состояние содержит stable nested operation identities, parent trace и cancellation linkage.

Backend явно объявляет host-tool-calls capability; отсутствие даёт unsupported при construction до запуска. Namespace содержит только tools view. Каждый nested call проходит общий execution boundary; raw handler, root registry, credentials и произвольный RunEnv коду не выдаются.

MVP: adapter для языка Starlark, JSON-compatible marshalling. Зафиксировать supported scalars/collections/null, number precision, depth/size limits и unsupported-value errors. Не обещать произвольные recursive schemas, multimodal conversion, imports или provider-specific strict combinations. Trust/audience/delivery/effect metadata сохраняется при конвертации.

Все nested calls расходуют budget. Schema/policy/approval/timeout failures различимы, diagnostics redacted. Pending прекращает последующие script actions; exception handling не превращает pause в разрешение продолжать side effects.

Interpreter continuation не сериализуется в MVP. Host получает pending invocation и explicit continuation recipe. До реализации определить pause/restart semantics: автоматического restart всего script нет; при разрешённом restart nested IDs и TLS-002 защищают уже исполненные операции.

AAA: read-only view + write call → deny; limit три + четыре попытки → четвёртая не исполняется; pending → zero subsequent actions; conversion → trust/audience сохранены; unsupported backend/type → error до запуска.

Миграция: host передаёт executor/context/converters/limits, сохраняет nested IDs и pending recipe. Planning/code generation остаются у caller; integration adapter переносит trace/context. Remote bridge для другого языка и interpreter snapshots отложены.

## 8. TLS-004 — Workspace lifecycle и capabilities

Optional port: `Create`, `Attach`, `Execute`, `ListArtifacts`, `Close`; `Resume`/`Snapshot` только при backend capability.

Вход: owner/tenant scope, workspace ID, generation/fingerprint handle, required profile, mount/secret refs, expiry и limits. Выход: scoped handle, actual capabilities, bounded execution outcome, portable artifact refs с media type/size/digest. External state: ownership, lease, expiry, cleanup status.

Descriptor перечисляет filesystem/network/process isolation, lifetime, persistence и limits. Required profile проверяется до запуска; молча ослаблять его запрещено. Host backend всегда non-isolated. Quotas, resource allocation policy и credentials остаются у host.

Ошибки: `unsupported_capability`, `ownership_mismatch`, `stale_handle`, `expired_workspace`, `cleanup_incomplete`. Attach/execute/artifact access проверяют scope/freshness. Абсолютные host paths не раскрываются. Failed cleanup не маскируется успешным Close.

MVP: один существующий backend по подтверждённому сценарию, supported isolation profile и conformance suite. One-shot Run допустим как отдельный актуальный use case, без compatibility wrappers. Общий runtime, VM orchestration, бессрочные процессы и автоматические portable snapshots исключены.

AAA: required deny-network на неподдерживающем backend → отказ до запуска; чужой tenant → Attach denied; worker lost → Attach с прежними artifacts в пределах заявленной persistence; stale/expired handle → отказ; cleanup timeout → incomplete status.

Миграция: host хранит portable refs/leases, задаёт expiry и cleanup policy; адаптирует callers к explicit capabilities. File/process semantics реализуются только в соответствующем adapter.

## 9. TLS-005 — Optional MCP server adapter

Server публикует discovery/call/results ограниченного registry. Вход: authenticated host principal/scope, выбранный protocol contract, request identity и scoped executor. Выход: protocol responses/errors/events.

Discovery показывает только разрешённые tools; call повторно проверяет текущую policy. Remote metadata не становится ACL. Transport сохраняет approval/operation references TLS-001/002. Correlation ID не заменяет operation ID; повтор delivery не создаёт новый logical call. Cancellation не обещает rollback.

MVP: фиксированный protocol scope и conformance fixtures. Transport выбрать по известному consumer; обязательная одновременная реализация stdio и HTTP не требуется. Unsupported contract отклоняется на bootstrap/discovery без fallback. Старый handshake не восстанавливать ради примера из issue.

AAA: два principals/views → чужой tool не виден и не исполняется; duplicate side-effect request → прежний operation ID и recovery; unsupported contract → явный отказ; revoked policy после discovery → denied. Payloads bounded, errors redacted, shutdown без workers leaks.

Миграция: host настраивает authentication/executor/operation mapping/transport. MCP client не переписывать ради server. Scheduler, A2A tasks/artifacts и deployment исключены.

## 10. TLS-006 — Scoped search/resolve и lazy schemas

Вход: view snapshot, authenticated identity/scope, query/filters, limit/cursor и catalog fingerprint. Search возвращает bounded tool refs с name/description, schema/manifest digest и snapshot binding. Resolve возвращает полный manifest того же snapshot либо `stale_reference`.

Index принадлежит catalog adapter; canonical manifests/policy — registry/host. MVP: deterministic keyword/filter search из immutable snapshot. Semantic ranking — optional port без обязательной зависимости core. Перед P2 реализацией измерить catalog size, response bytes и стоимость schema loading.

Инварианты:

- Search/resolve не раскрывают имена/descriptions/schemas чужого scope; empty results и pagination не раскрывают hidden catalog.
- Cache/cursor привязаны к identity/scope/catalog fingerprint. Чужой cursor запрещён.
- Search не даёт полномочий; Execute повторно проверяет policy, включая revoke после поиска.
- Schema/manifest mismatch даёт stale без dispatch; обновление tool под старой reference запрещено, нужен явный rediscovery.
- Переиспользовать ManifestDigest/RestoreView и MCP generation/digest. Вторую систему identity не создавать.
- Consumer не загружает full catalog/schemas ради поиска. Уменьшение payload внешнего provider API не обещается.
- Provider-specific deferred-loading DTO принадлежат provider adapter и не входят в core.

Ошибки: `forbidden`, `invalid_query`, `stale_reference`, `limit_exceeded`. AAA: одинаковый query двух tenants → изоляция; reference до manifest change → stale resolve/execute без dispatch; большой каталог + limit → bounded response/lazy loading; revoke после search → deny; чужой cursor → отказ.

Миграция: caller передаёт snapshot/identity, сохраняет binding, обрабатывает stale через rediscovery. Existing ManifestSet/views переиспользуются; новые сигнатуры не снабжаются aliases.

## 11. TLS-007 — Независимые MCP client profiles

Profiles включаются независимо и рекламируют только реализованные capabilities. Codec registration, metadata и статус base protocol не доказывают runtime extensions. Переиспользовать decorator/round APIs при достаточности композиции; параллельный protocol engine не создавать.

### Authorization

Вход: endpoint, host credential/consent ports и supported profile. Adapter выполняет metadata discovery, resource/audience/issuer binding, PKCE/state checks, refresh/step-up по профилю. Token storage, consent и secret-entry UI принадлежат host.

Token не переходит к другому endpoint/redirect и не попадает в args/logs. Сохранять SSRF/redirect controls transport. Другой issuer/state в callback отклоняется до token exchange. Различать `auth_required`, `consent_required`, `invalid_issuer`, `unavailable`. Refresh не разрешает replay отправленного side-effect request; повтор согласуется с TLS-002.

### Elicitation

Объявлять только поддерживаемые form/URL capabilities. Request → typed pending для host. Ответ/decline/cancel привязаны к endpoint, round, request identity и tenant/scope. Opaque requestState сохраняется без интерпретации; чужой/stale round отклоняется. Remote form не является local approval grant и не расширяет authority.

### Remote tasks

Хранить scoped remote handle, endpoint binding, poll hints, TTL и terminal result/errors. Host управляет ожиданием/persistence. После reconnect get использует прежний handle без нового tools/call. Cancel — запрос отмены, не rollback. Unsupported extension/contract даёт explicit failure без downgrade. Local AsAsyncTool не является этим runtime; scheduler не добавлять.

### AAA и миграция

1. Token server A → B/redirect → token не отправлен.
2. Другой issuer/state → callback → отказ до token exchange.
3. Input чужого round/tenant → resume → отказ.
4. Remote task после reconnect → get → прежний result без нового tools/call.
5. Disabled profile → server требует capability → typed unsupported без fallback.
6. Refresh после unknown outcome → repeat → только разрешённая recovery, без blind replay.

MVP: один нужный authorization profile. Elicitation/tasks выпускаются независимо при подтверждённом consumer, каждый со своей conformance suite. Перед реализацией закрепить normative wire schema и extension artifacts/digests в fixtures. Sampling, Skills/Apps, A2A и remote agent lifecycle отложены.

Миграция: host явно выбирает profiles, подключает credential/consent/pending ports, хранит scoped handles и обрабатывает typed outcomes. Ручная композиция допустима при соблюдении контракта; optional profiles не становятся обязательными для всех клиентов.

## 12. TLS-008 — Проверяемый terminal stream result

Вход: явно выбранная stream semantics, final schema/validator, size limits и yield. Validator state локально invocation.

`terminal-result` отделяет progress/delta от ровно одного terminal value. Проверять schema до success delivery. Ошибки `schema_mismatch`, `duplicate_terminal`, `missing_terminal`, `output_limit`, `aborted` различимы и не являются completed. Для строгого success держать bounded terminal candidate до успешного завершения producer: duplicate или ошибка после candidate не оставляют consumer с объявленным final success.

Aggregate/NDJSON и multiple-independent-results — отдельные явные semantics с собственными aggregation/validation rules, не выводимые из MIME. Clear break: удалить неявный legacy mode и обновить stream declarations. Несколько independent results остаются допустимым самостоятельным контрактом. Human pause — control outcome, не missing-terminal success.

Output validation не откатывает handler. TLS-002 получает отдельно execution outcome и delivery/validation failure. Abort/persistence failure после side effect не разрешают автоматический retry.

MVP: terminal wrapper/validator, без обязательного изменения общего Chunk и без нового streaming runtime. Валидация относится к tool result. Provider adapter собирает input deltas до явного end marker, делает JSON/schema checks и передаёт готовый ToolCall executor. Valid JSON prefix не доказывает окончания input. Incremental input требует отдельного будущего контракта, speculative writes запрещены.

AAA: progress + invalid terminal → нет invalid success; valid candidate + второй terminal → duplicate без final success; обрыв после progress → incomplete/aborted; error после candidate → failure; explicit independent results → допустимы без terminal обещания; concurrent streams → independent validation state; invalid output после side effect → no automatic retry.

Миграция: все stream tools/consumers выбирают semantics, terminal consumers задают validator/limits и отличают control/incomplete. Reference example — streaming export/API tool без agent loop.

## 13. Подтверждённые критические ошибки независимого аудита

Отдельный субагент прочитал execution/cache, async и MCP peer/HTTP код и воспроизвёл два P1 на публичном API через внешний Go program. Исходники repository не менялись. Отсутствующие roadmap capabilities сами по себе не объявляются bugs. Ниже точные условия, evidence и требования к regression; это не исчерпывающий security audit всей библиотеки.

### BUG-001 / P1 — Cache hit обходит typed policy и раскрывает данные другого scope

Code anchors: `middleware_idempotency.go:51` (cache lookup/replay), `middleware_idempotency.go:78` (default key); пропущенный typed boundary — `typed_tool.go:192`, `typed_tool.go:206`; аналогичный путь `policy_tool.go:86`.

Причина: middleware оборачивает Tool снаружи и на hit не вызывает `next.Execute`. Typed subject/scope binding, ArgValidator и typed policy находятся внутри пропущенного вызова. Default key — только name + raw args. Callback `keyFn(ToolManifest, ToolInput)` не получает RunEnv/CallContext. Registry-level policy продолжает выполняться; ошибка относится к per-tool typed boundary.

Воспроизведение: зарегистрировать idempotent typed tool через RegistryBuilder.Use(WithIdempotency(..., nil)); policy разрешает только Alice; handler возвращает данные текущего subject/scope. Вызов Alice с `{}` заполняет store. Bob из другого scope с `{}` получает данные Alice и nil error; счётчик typed policy остаётся равным одному. Даже с partitioned key отзыв прав того же principal не проверяется на replay.

Исправление: актуальные binding и authorization до чтения/replay результата. Handler при разрешённом replay не повторяется. Host-defined opaque partition использует проверенные subject/scope/view и canonical arguments; отсутствие обязательного partition — fail closed. Не добавлять библиотечные business identity types. Добавить subject в hash недостаточно: revoke bypass остаётся. Исправление согласовать с clear-break заменой cache API в TLS-002.

AAA regression:

- Arrange: cached Alice result и запрещённый Bob другого scope; Act: Bob с теми же args; Assert: denial, zero chunks с Alice data, handler count без изменений.
- Arrange: cache fill и затем policy revoke; Act: replay тем же principal; Assert: policy reevaluated, denial.
- Arrange: допустимый replay; Act: повтор; Assert: binding/policy проходят, handler был исполнен только один раз.
- Повторить для NewTypedTool, NewPolicyTool и поддерживаемой sync/async registry composition.

### BUG-002 / P1 — Cache replay повышает audience и теряет envelope

Code anchors: `middleware_idempotency.go:55` (новый chunk с JSON MIME), `middleware_idempotency.go:64` (сохраняется только Data), `toolsy.go:157` (fallback envelope), `envelope.go:62` (default AudienceModel).

Причина: cache хранит bytes без envelope. Replay создаёт result без audience/metadata с принудительным JSON MIME; normalization восстанавливает default audience=model. Результат, явно адресованный internal, становится доступным model consumer. Это отдельная ошибка даже для повторного вызова тем же разрешённым principal.

Наблюдаемый вывод воспроизведения двух P1:

```text
subject=alice data="secret-for-alice-tenant-alice" audience=internal metadata=map[sensitive:true]
subject=alice err=<nil> policyCalls=1
subject=alice data="secret-for-alice-tenant-alice" audience=model metadata=map[]
subject=alice err=<nil> policyCalls=1
subject=bob data="secret-for-alice-tenant-alice" audience=model metadata=map[]
subject=bob err=<nil> policyCalls=1
```

Исправление: хранить/восстанавливать полный разрешённый terminal outcome: audience, delivery class, MIME, metadata, typed payload и определённую semantics effects/control. Replay никогда не расширяет audience. Host-owned values сериализуются через explicit codec; unsupported value не теряется молча. Если codec не поддерживает outcome, вернуть typed failure или явно обойти result caching по выбранному контракту; mandatory operation journal при этом fail closed. Current call correlation отделить от исходной effect/delivery identity, чтобы replay не применял effects повторно.

AAA regression: internal envelope с metadata → повтор того же principal → audience=internal, согласованные поля эквивалентны, handler не повторён. Отдельные cases: AudienceUser, non-JSON payload, typed effects/control, unsupported codec и повторная delivery без повторного применения эффекта.

Дополнительно воспроизведены два concurrent dispatch при одном cache key. Это известный Get/Put gap, покрываемый TLS-002 atomic claim, а не третий самостоятельный P1. В просмотренных tracked MCP/async участках самостоятельных P0/P1 не подтверждено; пользовательские untracked MCP-файлы не использовались как доказательство bugs tracked implementation.

Проверка при подготовке ТЗ: основной агент повторно запустил воспроизведение обоих P1, включая replay тем же principal; вывод совпал. Затем отдельный субагент сверил обновлённый документ с полным issue: все восемь карточек, условия активации, границы и findings покрыты. Полная test/lint suite при редактировании документа не запускалась; ошибки в этом задании зафиксированы, а не исправлены.

### MCP regression при clear-break миграции

Подтверждённый P2 в сопоставлении URI подписок: пустой fragment delimiter теряется при parsing, и exact-only subscription может получить уведомление о дочернем URI. Сохранить наличие delimiter отдельно от разобранного fragment; URI с query или fragment, включая пустые delimiters, не расширять до subtree. Это правило маршрутизации уведомлений, не ACL и не библиотечная модель полномочий.

AAA regression: подписка с пустым fragment и дочерний URI → уведомление → отказ без изменения generation/event; обычная подписка и дочерний URI с пустым fragment → отказ; точное совпадение delimiter → допустимо; percent-encoded символ fragment в path не становится delimiter. Сохранить исходные проверки origin, userinfo, ports, encoded separators/dot segments и повторных slashes. Исправление не восстанавливает legacy handshake, global logging или server-request handlers.

## 14. Приёмка независимости, миграция и закрытие issue

Подтверждённые при миграции клиентских проверок P2 также входят в приёмку затронутых MCP-путей:

- Частичное открытие ресурсов в `Transport.Start` с последующей ошибкой не освобождалось. После попытки Start клиент отвечает за cleanup: вызвать Close один раз и вернуть исходную причину ошибки. Ошибки validation до Start не передают владение transport клиенту. AAA: custom transport открывает ресурс и возвращает ошибку → Connect → nil client, прежний error cause, ресурс закрыт.
- Три list API возвращали raw read-limit failure вместо typed validation boundary. Использовать общий mapper с фактическим byte cap и точным operation subject; сохранённый diagnostic cause не должен попадать в публичный bounded reason. Cancellation/deadline/timeout имеют приоритет перед validation mapping. AAA: default/custom limit во всех трёх list API → typed validation с cap/subject и сохранённым cause; joined cancellation + limit → исходный interrupt, без превращения в validation.
- Длинная строка SSE скрывала исчерпание byte budget ошибкой scanner и обходила typed validation mapping клиента. Обеспечить headroom scanner без увеличения доступного stream budget; bounded reader остаётся владельцем лимита. AAA: исходный payload 256 bytes при cap 32 → transport сохраняет read-limit cause, Connect возвращает typed validation с фактическим cap; незавершённая строка ниже cap → framing failure, на cap → fail-closed budget failure; cancellation имеет приоритет. Не менять общий контракт reader и не добавлять retry или GET recovery.
- Custom pending с обязательным Completion, но без optional local cancellation оставлял Await активным после consumer abort. Proxy invocation владеет child context для prepare/Await и отменяет его на каждом выходе, не закрывая весь transport. Один proxy loop владеет cancellation notification; Await worker не отправляет дубликат, completed wire request не отменяется повторно. AAA: background caller, progress и consumer abort → сохранены marker/cause, bounded Await/completion cleanup и удаление route, zero global Close, не более одной отмены с actual request ID; late progress не доходит, следующий вызов успешен.

- Два обычных consumer с разными domain types/policy вызывают один tool через registry/session без agent loop; deny/stale approval дают zero handler calls. Nested bridge повторяет checks.
- Core собирается и тестируется без optional backend/protocol modules. Metadata/codec registration не включает capability автоматически.
- Для каждой активной карточки проверены baseline delta, contracts, limits и перечисленные AAA cases; concurrency/recovery проходят race detector и deterministic fault injection.
- Подтверждённые P1 исправлены и закрыты regression tests. Fixtures, public docs, examples и migration instructions синхронизированы с реализацией.
- `make test` и `make lint` проходят по всем модулям. Baseline failures не скрываются и не считаются успешной проверкой.
- Clear break выполнен: заменённые contracts, aliases, obsolete code/tests удалены адресно, несвязанные пользовательские изменения сохранены. Compatibility fallback и protocol downgrade не добавлены.
- После реализации выбранного объёма и успешной приёмки закрыть issue #3, когда каждая TLS-карточка имеет verified implementation либо explicit defer/reject с причиной. Для вынесенных работ добавить ссылки на дочерние issues. Наличие ТЗ или частичной реализации не является основанием закрытия.
- Авторам issue в closing report указать конкретные изменения интеграций: stable operation IDs и retry/reconciliation; bound approvals/store; scoped executor для nested calls; workspace handles/cleanup; search refs/rediscovery; capability ports/remote handles; explicit stream profiles; замена небезопасного cache API и codecs полного outcome. Для deferred пунктов явно указать, что изменений пока нет. Обновить checklist и usage guidance по фактически поставленному API.
- Изменения существенные: после release gates использовать `make release-break`. Подготовка ТЗ не запускает release и не закрывает issue.
~~~~

</details>

## Критерии готовности

См. раздел «14. Приёмка независимости, миграция и закрытие issue» в исходной постановке.

## Заметки

В docs/task35-audit-completeness.md учтено 121 требование. Приняты 67 пунктов активного объёма, из них 66 реализованы и одно отклонение согласовано. Ещё 54 отложены. Итоговый вердикт в docs/task35-audit-correctness.md — PASS. См. prepared_execution.go и operation_store.go.

История изменений — [a5f5d41](https://github.com/skosovsky/toolsy/commit/a5f5d41639f3d03b68209af6d1db6c1eb6ca8964).

Источник: `.cursor/docs/task35.md`. Архивный текст, команды автоматически не выполнять.

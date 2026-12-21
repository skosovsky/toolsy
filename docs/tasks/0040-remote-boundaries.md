---
id: 0040
title: "Состояния и границы доверия удалённых вызовов"
status: done
priority: medium
created: 2026-10-06
---

## Зачем

Сохранить требования по теме «Состояния и границы доверия удалённых вызовов» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task40 Состояния и границы доверия удалённых вызовов

Приоритет: P2. Статус: complete — commit `5808500`. Общие правила: [README](README.md).

## Цель

Существующие `agents` и `mcp` bridges должны передавать достоверные terminal states, bounded observations и provenance удалённых подсказок. Хост получает достаточно информации для своей policy/continuation, но библиотека не принимает за него решение о consent, retries или remote workflow.

## Основания в коде

- `agents/delegate.go:AsTool`: `step.IsLast` превращается в result независимо от status; окончание stream без terminal может вернуть nil.
- `agents/sse.go:streamStepsOnce`: на каждом reconnect создаётся reader с полным byte budget; README называет его total stream budget.
- `agents/delegate.go:AsBackgroundTool`: возвращается task ID; это start acknowledgement, не завершение remote работы.
- `mcp/policy.go:mcpToolPolicyOptions`: remote readOnly/destructive/idempotent hints превращаются в обычные manifest flags без отдельной trust provenance.
- `mcp/transport_http.go`: 401/403 превращаются в HTTPError без authentication challenge.
- `mcp/client.go:clientCapabilities`, `inputRequestsRequireCapability`: optional capabilities не объявляются и inputRequests отвергаются. Это текущая корректная граница, а не обязательство добавить elicitation.
- `mcp/extensions.go`: registry codecs не является реализацией extension runtime.
- `docs/task35-activation.md`: OAuth, elicitation, tasks и другие новые profiles активируются по конкретному consumer.

## Контракт и объём изменений

1. Зафиксировать поддерживаемый Agent Protocol profile и terminal-state table по нормативным fixtures. Не переносить состояния A2A в другой протокол по сходству названий. Success, remote failure, cancellation, incomplete stream, malformed status и local interruption различимы. Полезный partial output не маркируется как completed success.
2. AsTool выдаёт успешный terminal только при подтверждённом remote success. EOF без terminal — typed incomplete/unknown remote outcome согласно фазе; это не разрешение CreateTask повторно. Consumer abort и cancellation сохраняют свою семантику.
3. SSE limits относятся к одному логическому stream, включая reconnect: суммарные bytes, bounded event size и host-controlled reconnect/deadline policy. Resume относится к чтению событий, не к повтору remote action. Определить duplicate event/Last-Event-ID semantics, termination и cancellation; backoff не сбрасывает бюджет.
4. AsBackgroundTool явно возвращает accepted task reference. Не фабриковать result и не обещать durable task tracking. Обновить пример: host сохраняет reference и сам решает status retrieval/continuation. Новый remote task manager в эту задачу не входит.
5. MCP: отделить remote annotations от host-trusted execution properties. Минимальный typed mapper/override получает descriptor и host context; по умолчанию remote hint не повышает доверие и не включает cache/idempotency permission автоматически. Сохранить source hints для отображения/диагностики. Не создавать общую policy engine или remote metadata identity в core.
6. Проверить эту границу с optional ResultCache и host policy. В текущем core не обнаружен безусловный approval bypass по Dangerous; не закреплять ложное предположение тестами. Grant/authority остаются host-owned.
7. HTTP auth failure сохраняет bounded безопасные challenge/status данные для host handler. Не копировать все headers или bearer tokens в error text/telemetry. Передача challenge не запускает автоматический OAuth discovery, fetch произвольного URL, token refresh или retry effectful request.
8. Документировать реальные capabilities Client и ExtensionRegistry. Unsupported elicitation/extension остаётся typed отказом без hidden retries. Поддерживать текущий pinned MCP contract; не возвращать старые handshake/session/resume paths для совместимости.

## Приёмка и AAA сценарии

- [x] Remote terminal success/failure/cancelled/unknown + invocation → outcome → только success даёт успешный result; status не теряется.
- [x] Stream EOF без terminal после CreateTask → completion → явный incomplete outcome и один CreateTask, без hidden retry.
- [x] Несколько reconnect, каждый ниже per-connection limit, суммарно выше budget → StreamSteps → bounded error; idle/reconnect/cancel завершаются согласно host limits без leaks.
- [x] Повторённые SSE event IDs + resume → delivery → поведение соответствует pinned profile, без повторных external actions.
- [x] Background start → result → accepted reference, а не ложный completed business outcome.
- [x] Untrusted server объявляет read-only/idempotent → mapping/cache/policy → trusted execution properties появляются только после explicit host decision; default не включает protected replay по remote hint.
- [x] 401/403 с challenge и secret marker → host error/trace → challenge доступен в bounded representation, secret не экспортирован; никаких автоматических requests к challenge URL.
- [x] Необъявленная capability/inputRequests → Client → typed unsupported error, zero hidden continuation; current MCP fixtures остаются валидными.
- [x] Current policy deny после discovery/cache → invocation → handler/replay не доставлены; generation checks и authorization boundary сохранены.

## Clear break и границы

Можно заменить bridge outcome DTO, options, annotation mapping и typed errors без aliases. Обновить examples/README и тесты, которые считали failed last step успехом. Credentials и authenticated subject/scope передаёт host; model text и metadata удалённого сервера не создают права.

Новые A2A, OAuth lifecycle, elicitation UI, MCP server, Tasks runtime и persistent remote scheduler не входят в эту поставку. Если появляется реальный consumer, это отдельная активация Task35 с собственным контрактом, а не скрытый scope creep.

Tests/lint/race: `agents`, `mcp`, affected root cache/policy integration и examples. Mock/fixture conformance обязательно; live interoperability фиксируется отдельно и не подменяется количеством unit tests.

## Приёмка

Полнота: 100% (20/20). Корректность: принята, незакрытых ошибок нет. Affected root/agents/mcp/examples race+lint PASS; protocol fixtures и локальные HTTP/SSE adversarial tests PASS. Live remote interoperability не заявляется. Отчёты: `reviews/task40/`.
~~~~

</details>

## Критерии готовности

См. раздел «Приёмка и AAA сценарии» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/58085005dc7e4a0747b2a57af2ef2f62ba2c3750). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/task/task40.md`. Архивный текст, команды автоматически не выполнять.

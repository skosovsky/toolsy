---
id: 0036
title: "Исполняемый контракт результата и сохранение его семантики"
status: done
priority: high
created: 2026-10-06
---

## Зачем

Сохранить требования по теме «Исполняемый контракт результата и сохранение его семантики» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task36 Исполняемый контракт результата и сохранение его семантики

Приоритет: P1. Статус: accepted (100% completeness; correctness accepted; commit `0b844fb`). Общие правила clear break, BYOT и приёмки: [README](README.md).

## Цель

Сделать результат инструмента достоверным на всём пути handler → validation → delivery → persistence/replay → telemetry. Объявленная output schema должна проверять фактически выдаваемое представление; размер ответа не должен разрушать JSON; сохранение и tracing не должны незаметно расширять аудиторию данных.

## Основания в коде

| Файл и символ | Текущее поведение |
|---|---|
| `typed_tool.go`, `NewTypedTool`, `emitTypedToolResult` | OutputSchema генерируется, но emit проверяет только optional callbacks |
| `builder.go`, `WireJSONResult`, `marshalToolResult` | Pre-marshaled bytes допускаются без JSON validation; комментарий явно разрешает truncated invalid JSON |
| `internal/format/format.go`, `ApplyWithEnvelope`, `CapWireJSON` | Validator вызывается до текстовой обрезки serialized JSON |
| `historycodec/codec.go`, `wireToolResult`, `UnmarshalToolResult` | Теряются envelope/audience/replay metadata; восстановленный Chunk получает default delivery semantics |
| `result_cache.go`, `ResultCodec`; `state_codec.go` | Уже есть contract полного outcome и BYO codec; не создавать конкурирующий механизм |
| `ext/toolsyotel/middleware.go`, `applySpanStatusFromExec` | Soft-error text и обычные error messages экспортируются независимо от content capture |
| `history/semantic_truncation.go` | Повторная сборка/токенизация суффиксов может дорого стоить на длинной истории |

Аудит воспроизвёл: `minimum:1` допускает typed result `-1`; RAG wire cap даёт невалидный JSON; historycodec roundtrip теряет internal audience и replay marker. Встроенные terminal stream и operation contracts уже решают часть гарантий — переиспользовать их.

## Контракт и объём изменений

1. Зафиксировать единый contract output validation для typed, generic, dynamic/proxy и stream builders. Schema компилируется при construction, validation выполняется до успешной delivery и completed persistence. Явно определить, что является schema instance при typed value + raw output, formatter, envelope, empty/noop, business error и control outcome. Не требовать JSON от text/binary output и не проверять control как бизнес-result.
2. Проверять фактически выдаваемое JSON-представление; исключить bypass через `WireJSONResult`, wrappers и форматтеры. Сохранить host-owned typed value без JSON roundtrip. Невалидная schema отвергается при construction, не после handler side effect.
3. Заменить `CapWireJSON` и пути text slicing JSON на контракт, который сохраняет валидность и exact byte cap. Самый простой fallback — typed limit error. Shape-aware truncation выполняется до marshal только там, где DTO явно описывает truncated/continuation. Не выдумывать универсальное безопасное усечение произвольного JSON и не превращать слишком маленький бюджет в invalid error JSON.
4. Определить узкую роль `historycodec`: безопасный transcript codec, не второй operation store. Заменить текущий lossy format. Delivery/audience, replay provenance и другие поддержанные поля сохраняются; значения, которые формат не может безопасно восстановить, отвергаются явно. Для полного typed replay использовать существующий `ResultCodec`. Не сериализовать host credentials/authenticated context ради универсального replay.
5. Старый формат historycodec не читать по умолчанию и не подменять отсутствующие security-relevant поля permissive defaults. Зафиксировать версию, strict decoding и supported representations. Attachments, effects, controls, typed values либо поддержаны явно, либо encode возвращает ошибку; никакой тихой потери.
6. В OTel content policy распространяется на payload всех error paths, включая soft errors, RecordError/status и panic diagnostics. По умолчанию — bounded codes/types/status без сырого содержимого. Opt-in capture и host redactor не зависят от конкретного tracing vendor. Redaction выполняется до export, размер ограничивается после redaction.
7. Для `history` добавить benchmark длинной истории; устранить повторную работу, если измерение подтверждает проблему, без изменения границ tool-call/result групп. Не добавлять summarizer backend или tokenizer в core.

Output failure после внешнего эффекта остаётся unknown в operation profile; это не разрешение повторить handler. Авторизация перед replay, fencing, audience intersection и запрет повторного применения effects сохраняются.

## Приёмка и AAA сценарии

- [ ] Schema с constraint + несовместимый result → invocation → typed contract error, zero successful terminal/completed-cache entry; корректный соседний пример проходит.
- [ ] Все JSON-producing builders/formatters + escaping, multibyte, вложенные values и tiny budgets → execution → ровно один valid JSON в лимите либо явная ошибка. Нет invalid `application/json`.
- [ ] Raw/typed/empty/noop/control/error fixtures → execution → documented schema semantics, без ложной проверки binary output.
- [ ] Internal/user/model result + codec roundtrip → restore → аудитория не расширена; replay marker сохранён; unsupported fields/version не теряются молча.
- [ ] Side effect + invalid output/persistence/delivery failure → повтор операции → отсутствие blind redispatch; состояние соответствует существующему journal contract.
- [ ] Secret marker в args/result/soft error/hard error/panic + capture off → spans → marker отсутствует во всех attributes/events/status. Opt-in/redactor и byte bounds проверены отдельно.
- [ ] Длинная history + truncation → сохранены call/result groups; benchmark фиксирует объём работы до/после без произвольного SLA.

## Clear break и границы

Удалить permissive raw-JSON обход, старый codec path и tests, закрепляющие повреждённый JSON или capture без opt-in. Обновить consumers во всех modules, но семантические DTO toolkits принадлежат Task38. Не вводить общий transcript database, telemetry backend или provider-specific output schema в core.

Проверки: root tests, `history`, `historycodec`, `internal/format`, `ext/toolsyotel`, affected toolkits/contracts/MCP; race для shared tracing/stream/replay. Обновить execution contract и примеры сохранения результата.


# Задачи по результатам аудита toolsy

Пять крупных задач закрывают расхождения между текущими контрактами и реализацией. База: commit `a5f5d41`, проверка исходников 2026-10-06. Перед реализацией повторно сверить указанные символы с текущим checkout. Исторические постановки находятся в `../docs/task34.md` и `../docs/task35.md`; новые задачи не требуют повторно реализовывать уже работающие prepared execution, operation journal и MCP transport.

| Задача | Результат | Приоритет | Зависимости |
|---|---|---|---|
| [Task36](task36.md) | Исполняемые контракты результата, безопасная сериализация и наблюдаемость | P1 | Нет |
| [Task37](task37.md) | Корректное преобразование API-спецификаций в инструменты | P1 | Использует result boundary Task36; schema/discovery можно делать независимо |
| [Task38](task38.md) | Безопасные действия и ограниченные полезные ответы всех toolkits | P1 | Использует форматирование Task36; filesystem/mail исправляются независимо |
| [Task39](task39.md) | Честные гарантии изоляции, отмены и результата sandbox-адаптеров | P1 | Нет; регрессия совместно с Task36 |
| [Task40](task40.md) | Достоверные состояния и границы доверия remote bridges | P2 | Использует result boundary Task36; основная работа независима |

В принятом goal задачи выполняются строго Task36 → Task37 → Task38 → Task39 → Task40. Каждая принимается двумя независимыми субагентами (полнота100% и корректность), затем получает отдельный коммит. Этот порядок заменяет прежнее разрешение параллельной реализации соседних задач; параллельные работы внутри одной задачи допустимы.

## Общие обязательные решения

- **Clear break.** Можно заменить публичные API и wire formats. Удалить obsolete API, compatibility aliases, deprecated shims, legacy fallback и тесты старого поведения. Обновить все внутренние потребители, примеры и документацию. Старые serialized данные не принимать эвристически; возвращать явную unsupported-version ошибку. Автоматическую миграцию данных не добавлять.
- **Spec-First.** До реализации зафиксировать поддерживаемый контракт, ошибки, limits и side effects в документации и нормативных fixtures. Документация и код поставляются вместе. Не молча ослаблять внешний стандарт или локальную schema.
- **Универсальность.** Core содержит общие contracts/ports, а не доменные роли, tenant-модель, provider SDK или инфраструктуру. Subject/scope, credentials, permissions и host DTO остаются Bring Your Own Types. Toolkit/protocol DTO допустимы на своей границе; mapping не должен требовать внедрения их во всю модель приложения.
- **Host boundary.** Хост отвечает за аутентификацию, бизнес-права, UI/consent, scheduling, retries, deployment, внешние quota и хранение credentials. Библиотека отвечает за правдивое применение заявленных локальных ограничений и передачу достоверного результата.
- **Не расширять scope по названию проблемы.** Human pause не становится approval authority, SQL lexer — SQL authorization, HTML extraction — защитой от prompt injection, host process — изолированным sandbox. Manifest flags сами не аутентифицируют действие.
- **Тесты AAA.** Проверять наблюдаемые инварианты и отрицательные сценарии, а не копировать ветки реализации. Использовать реальный parser/validator протокола там, где mock body не доказывает соответствие. Не заменять детерминированные gates вызовом LLM.
- **Проверки.** Запускать tests и lint всех изменённых модулей и затронутых consumers; `go test ./...` из корня не покрывает вложенные модули. Race — для concurrency, cancellation, shared state и transport. Live backend checks отделять от mocks; недоступность live окружения фиксировать явно.
- **Definition of done.** Все AC задачи подтверждены проверками; обновлены affected examples/README; удалены заменённые пути; нет новой зависимости core от adapter; отчёт перечисляет breaking changes и ограничения. Не объявлять успех только по зелёным прежним tests.

## Что сознательно не активируется

Tool search/lazy catalogs, programmatic tool composition, persistent sandbox lifecycle, MCP server, OAuth login/token lifecycle, elicitation/Tasks runtime и A2A остаются условными направлениями Task35. Условия — в `../../docs/task35-activation.md`. Данный backlog не делает их обязательными и не создаёт agent framework, planner, общий secret store, распределённую memory или evaluation platform.

Модельные evals уместны у хоста на его сценариях, моделях и данных. Здесь обязательны контрактные fixtures и adversarial integration tests; provider-neutral примеры могут служить входом в внешний eval runner.

Каталог `.cursor/` игнорируется текущим `.gitignore`: эти задачи локальные. Изменение ignore rules или force-add в Git не входит в создание задач.
~~~~

</details>

## Критерии готовности

См. раздел «Приёмка и AAA сценарии» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/0b844fbab150897a1c1a4deee7fe2b233db69787). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/task/task36.md`. Архивный текст, команды автоматически не выполнять.

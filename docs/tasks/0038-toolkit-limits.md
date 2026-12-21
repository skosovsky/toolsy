---
id: 0038
title: "Безопасные действия и полезные ограниченные ответы toolkits"
status: done
priority: high
created: 2026-10-06
---

## Зачем

Сохранить требования по теме «Безопасные действия и полезные ограниченные ответы toolkits» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task38 Безопасные действия и полезные ограниченные ответы toolkits

Приоритет: P1. Статус: accepted (100% completeness; correctness accepted; commit `2daf0b7`). Общие правила: [README](README.md). Generic JSON/result machinery — [Task36](task36.md).

## Цель

Довести все 11 toolkit-модулей до одинаковых базовых гарантий: действие соответствует проверенным аргументам, локальные границы доступа исполняются до side effects, ответы ограничены и сохраняют полезные данные и источники. Сохранить injection host providers и независимость доменных моделей.

## Основания в коде и требуемая дельта

| Модуль / символ | Наблюдаемая проблема | Требуемый результат |
|---|---|---|
| `fstool/fstool.go:doWrite` | MkdirAll перед symlink containment; check/open race | Операции относительно root handle; отказ без изменений снаружи root |
| `fstool:doRead/doList`, `options.go:WithMaxBytes` | Fixed overhead не учитывает JSON escaping; list без bounds | Реальный wire cap и bounded list/read contract |
| `mail/mail.go:doSend` | Тело молча обрезается перед Send, возвращается sent | Oversize отклоняется до Send; approved body не изменяется скрыто |
| `mail:doSearch` | Переданный byte budget игнорируется | Ограничения на реальный provider result и wire output |
| `rag/router.go:documentDedupKey`, `FormatDocumentsMarkdown` | Один URI схлопывает разные chunks; source исчезает при наличии content | Отдельная identity chunk и сохранённая provenance |
| `timetool/timetool.go:doCalculate` | Используется static location вместо LocationProvider; unchecked duration multiplication | Одинаковая host timezone semantics и checked arithmetic |
| `memory/options.go`, scratchpad implementation | Default без лимита facts/bytes; mutex ограничен instance | Явные bounded defaults и точная concurrency/store responsibility |
| `prompts/prompts.go:AsTool` | Nil provider не проверяется при construction | Early config error; явная граница trusted prompt provider |
| `document`, `web`, `sqltool` | Общая JSON truncation, неоднородные total bounds/provenance | Миграция на Task36 и правдивые module-specific output contracts |
| `httptool` | Credentials привязаны к tool name, запросы могут идти разным allowed destinations | Явная host-controlled destination binding без расширения credential scope |
| `human` | Строковый action/reason + pause | Документирован UX primitive; authority остаётся operation profile/host |

В аудите filesystem escape воспроизведён публичным API; `fstool.WithMaxBytes(100)` давал 254 bytes JSON на 40 символах `<`; mail truncation закреплена существующим test. Эти случаи обязательны как regression fixtures.

## Контракт и объём изменений

1. `fstool`: использовать `os.Root` либо эквивалентную проверяемую root-relative модель для read/write/mkdir/list. Проверять symlinks/traversal на фактическом доступе. Root выбирает host; model input не меняет его. Любые обязательные проверки до side effect. Не обещать атомарность нескольких файлов.
2. Пишущие инструменты не применяют display truncation к аргументам действия. Oversize mail/body → validation error до provider call. Если нужна нормализация, выполнять её до prepared binding/approval, чтобы handler, policy и preview видели один canonical action. Confirmation flag не заменяет grant.
3. Определить budgets отдельно для source read, count, item и final wire bytes; finite defaults, host override и точная семантика zero/negative. Проверять результат недоверенного/ошибочного provider, а не только переданный ему limit. Ограничения JSON после escaping соответствуют Task36.
4. Для bounded collections/large reads добавить минимальный способ продолжить только там, где backend это поддерживает: range, offset или opaque cursor. Не обещать stable pagination при изменяемом backend без snapshot. Где continuation невозможна — explicit truncation/limit error, без выдуманного token. Не вводить универсальный artifact store.
5. RAG: оставить явный путь host DTO → retrieval unit → formatter; identity можно задавать host callback/typed adapter. Default dedup не удаляет разные chunks одного источника. SourceURI и доступные identifiers сохраняются при content и truncation. Missing provenance обозначается честно, не сочиняется. Не добавлять vector database или retrieval framework.
6. `document/web`: разграничить извлечение данных и доступ. Local document source должен иметь явный host-selected access boundary/provider; не выдавать arbitrary host path access за sandbox. Сохранять source reference в output. Проверить bounded parsing, в том числе compressed/PDF промежуточные allocations; неподдерживаемую guarantee явно ограничить. HTML не объявлять безопасными инструкциями.
7. `sqltool`: сохранить host `database/sql` connection. Bounds охватывают rows/cells/columns и final bytes; cancellation передаётся драйверу. SELECT lexer не становится security boundary; права обеспечиваются DB role. AllowedTables не объявлять execute ACL, если он относится к inspect.
8. `memory`: ограничить количество/размер values и итоговый output; не обрезать сохраняемые факты молча. Instance mutex не объявлять distributed atomicity. Если гарантируется несколько writers — использовать host atomic update/CAS port; иначе явно ограничить contract single-writer session. Не добавлять свою distributed DB.
9. `httptool`: подтвердить origin/redirect binding credentials и предоставить минимальный host seam при необходимости; model URL не вправе автоматически переносить credential на другой origin. Сохранить SSRF/DNS pinning. Целевые deadlines/permissions выбирает host.
10. `timetool`: единый resolveLocation для current/calculate, documented RFC3339 offset vs calendar zone semantics; корректные DST и overflow errors. `prompts`: early configuration checks; version/provenance допускаются от provider без встроенного prompt repository. `human`: обновить пример композиции с bound approval, не превращать payload в доказательство разрешения.

## Приёмка и AAA сценарии

- [ ] Root/link → outside + write `link/new/file` → отказ → ни каталога, ни файла вне root. Проверить также существующий symlink и adversarial replacement; тест не ограничивается string sanitize.
- [ ] Oversize mail + sender spy → execution → ноль Send; допустимое письмо доходит byte-for-byte. Approval preview/dispatch согласованы для нормализованных args.
- [ ] 11 toolkits + large/escaped/multibyte/provider-overlimit fixtures → output → valid bounded contract, явная truncation/limit semantics, без silent mutation.
- [ ] Два разных chunk одного URI и точный duplicate → dedup/format → два различных результата со source, duplicate удалён по выбранному identity contract.
- [ ] Dynamic timezone + DST boundary → current/calculate → одна host zone semantics; overflow/nil location возвращают ошибку, не panic/wraparound.
- [ ] Memory limits/concurrent use → store → нет silent loss в заявленной concurrency model; unsupported concurrency честно описана.
- [ ] Redirect/multiple allowed destinations + credential spy → request → credential не выходит за host-authorized destination scope.
- [ ] Human pause → host grant flow → действие происходит только через существующий authorized prepared execution.

## Clear break и границы

Заменять toolkit DTO/options/defaults можно без aliases и legacy modes. Не навязывать host business types, tenant IDs, SQL dialect policies, почтовый backend или единую memory модель. Generic ports добавлять только при необходимости нескольких реальных consumers; локальная DTO остаётся в своём модуле.

Обновить README каждого затронутого toolkit: limits, access boundary, effect semantics, continuation и required host configuration. Tests/lint всех 11 modules; cross-tests с Task36 и operation profiles. Filejournal и core approval заново не реализовывать.
~~~~

</details>

## Критерии готовности

См. раздел «Приёмка и AAA сценарии» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/2daf0b7be05d40c5156efebc92d995f859b3fd65). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/task/task38.md`. Архивный текст, команды автоматически не выполнять.

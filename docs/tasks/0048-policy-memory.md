---
id: 0048
title: "Снизить стоимость policy cloning и проверить retained memory toolsy"
status: done
priority: medium
created: 2026-10-12
---

## Зачем

Сохранить требования по теме «Снизить стоимость policy cloning и проверить retained memory toolsy» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Снизить стоимость policy cloning и проверить retained memory toolsy

Статус: DONE. Дата: 2026-10-12.
Scope: только toolsy и его optional-модули. Продолжение `toolsy-performance-cloning-execution.md` после официального v0.20.1; завершённую задачу не переоткрывать и её результаты не переписывать.

## Основание

v0.20.1 существенно улучшил cloning, но consumer consumer-93571 всё ещё превышает исходные allocation gates. Новое парное исследование подтвердило дополнительную стоимость по байтам и живой памяти:

| Сценарий | Старый B/op | С v0.20.1 B/op | Рост | Исходный allocations gate: факт / предел |
| --- | ---: | ---: | ---: | ---: |
| read | 427793 | 525883 | 22.9% | 1597 / 1041 |
| search | 461367 | 578048 | 25.3% | 2140 / 1373 |
| context | 452186 | 570008 | 26.1% | 2067 / 1279 |

B/op и allocation gates в таблице получены **разными протоколами**, их не выдавать за один запуск. Новая диагностика: 12 процессов, 7200 вызовов без ошибок, ABBA, две независимые реплики на сценарий/версию, 50 warmup + 3×200 calls, pacing 110 ms, concurrency=1 на сервер. Три сценария работали параллельно в отдельных процессах; это не конкуренция внутри одного сервера. Go 1.27.1 darwin/arm64, GOMAXPROCS=2, GOGC=100, GOMEMLIMIT=off; реальный SDK in-memory client/server и SQLite, exporters выключены. B/op включает клиентскую обработку ответа.

- HeapAlloc после forced GC: 4.79–4.83 → 7.17–7.21 MB, около +50%. Candidate epoch1→epoch3: −7304…+9392 B. Видно короткое плато, не доказательство отсутствия долгой утечки.
- GC CPU estimate на 1000 вызовов вырос на 25–41%; включает idle marking. Число сборок уменьшилось при большем live heap; это не критерий улучшения. STW между репликами нестабилен.
- Диагностический p95: old 1.6–2.5 ms, new 4.0–5.7 ms. Прежний отдельный latency gate PASS здесь не воспроизведён; причину не считать установленной и регрессию не скрывать.
- Это полный fixture-процесс, не server-only heap и не production RSS. Весь heap delta нельзя приписать toolsy.

Evidence: `../ai-libs/reviews/zl-memory-2026-10-12/REPORT.md`, `summary.json`, `methodology-review.md`, `measurement-methodology.md`, raw JSON, manifests и скрипты. Source/pprof выводы: `toolsy-analysis.md`, `toolsy-clone-alloc-space-lines.txt`, `toolsy-historical-inuse-space.txt`. Исходный профиль: `../../mcp/consumer-93571/docs/mcp-migration/evidence/T09/allocation-profile-v0.20.1.pprof`. Проверить доступность источников; недостающие измерения восстановить, не выдавать старые числа за новые.

## Порядок работы и границы

1. Зафиксировать HEAD/status, версии Go/модулей, hashes fixture и candidate. HEAD при постановке: `2b6f6ac928da1d1f5af26f43503e3f7f541a6a87`, tree чистый. Baseline — официальный `github.com/skosovsky/toolsy@v0.20.1`, origin `2b4c9419792bc843ff92c0cf64b35f83330a389d`; проверить metadata перед работой. Не затереть последующие изменения.
2. Contract-first: до оптимизации описать ownership и lifetime memo/output, перечислить invariants и добавить различающие AAA-тесты. Перенести необходимые обезличенные schema-rich fixtures в toolsy: обязательные library tests должны быть самодостаточными.
3. Реализовать и измерить совместимую оптимизацию ниже. Затем проверить другие доказанные затраты. Не заменять исполнение задачи одним предложением pool и не обещать экономию по профилю без benchmark.
4. Не менять consumer source/pins, соседние библиотеки, module versions, validation semantics и публичные signatures. Не публиковать релиз. Диагностический запуск полного consumer разрешён только в изолированной временной копии с явно записанным candidate override; это не adoption, не официальный immutable pin и не закрытие consumer gate.
5. Не ослаблять действующие performance gates. Ранее согласованное исключение cold `ManifestSet.Manifest` распространяется только на прежний fixture/baseline; не переносить его на hot path или новый рост. Не повторять уже сделанные в v0.20.1 оптимизации decoder/fresh delivery как новую работу.

## W1. Внутренняя memo-таблица клонирования — первый приоритет

Исторический профиль 250 SDK read calls: `cloneManifestForPolicy` 70928 B/read, из них около 31912 B/read приходится на рост `c.seen`. Это временная служебная память; detached output maps/slices всё равно нужны. Профиль показывает область затрат, не гарантированный размер экономии.

Исследовать компактное представление memo или ограниченное переиспользование scratch. Выбор определяется B/op, CPU и retained memory вместе. Обязательные условия:

- Отдельный владелец scratch на каждую одновременную/вложенную операцию. Никакого совместного mutable memo между traversal.
- Очистка всех ссылок на оригинальный/клонированный граф при завершении и panic unwinding; не менять наблюдаемую panic/error семантику.
- Сохранить insertion-before-recursion, identity keys, циклы и aliases в пределах исходной clone operation, включая mixed JSON/BYOT fallback. Не расширять контракт общих ссылок между отдельными clone operations.
- Сохранить named/dynamic types, typed nil, nil/empty различия, pointer/array/struct handling, существующие ограничения private fields/map keys/opaque values; slice identity `(type,pointer,len)` и независимость overlapping slices разных длин.
- Выходные maps/slices, доступные policy/caller, не pooling: callback может хранить и менять snapshot после возврата.
- До реализации записать конкретные bounds количества и ёмкости **удерживаемого после операций** scratch, oversized-drop policy и расчёт верхней границы. Пиковая память одновременно активных операций учитывается отдельно. Один `sync.Pool` не доказывает жёсткого bound; очистка map не освобождает её backing capacity.
- Не вводить глобальный cache по адресам mutable schema и не убирать memo ради alloc benchmark.

## W2. Retained heap и оставшийся execution path

- Снять сопоставимые baseline/candidate `inuse_space` после одинакового warmup/GC при живом registry. Отделить startup schema/validators, bounded scratch и per-call удержание. Исторический профиль содержит около 1.97 MB в subtree `NewProxyTool`, в основном `compileResultContract` (~1.81 MB); cumulative значения не складывать и не приравнивать к новому consumer delta +2.4 MB.
- Проверить многократные создание/освобождение registry, удерживаемые policy snapshots, большие→малые схемы и churn уникальных графов. Освобождённый registry не должен оставаться достижим через scratch.
- Исследовать `wrapYieldWithCallMeta`/повторный `prepareChunk` (~3480 B/read в историческом профиле). Менять только при измеренном выигрыше и доказанной неизменности private result path. Сохранить проверки custom Tool, middleware, profile/replay, codec, malformed envelopes, sticky rejection, cancellation и accounting. Публичный флаг `alreadyValidated` запрещён.
- Для каждой найденной области записать disposition: изменение с before/after либо обоснованный отказ. Не требовать рискованного переписывания validator ради завершения задачи.
- Metadata-only policy — отдельная возможная API-задача. Здесь можно описать контракт и ожидаемую область экономии; вводить новый API или молча убирать schemas из прежнего PolicyRequest без отдельного согласования нельзя.

## W3. Проверки и performance acceptance

До изменений зафиксировать benchmarks и команды, затем сравнивать один и тот же fixture/нагрузку/toolchain. Не подбирать облегчённый fixture после результата.

**Обязательные library критерии:**

- Schema-rich policy-clone benchmark: median B/op candidate ≤80% v0.20.1 baseline. Это выбранная цель сокращения расходов минимум на 20%, а не уже доказанный выигрыш. Обязательно отдельно измерить полный library execution path: уменьшение изолированного clone не должно исчезать или превращаться в регрессию на полном вызове.
- Все прежние применимые hot execution/validation gates остаются PASS. В новых парных benchmarks нет необъяснённого ухудшения ns/op, B/op, allocs/op или retained footprint. Если критерий не достигнут — INCOMPLETE с evidence; не уменьшать цель задним числом.
- Не менее пяти независимых повторов для library benchmarks; raw ns/op, B/op, allocs/op, median и разброс. Warm и cold разделены; setup/fixture construction исключены из hot attribution. Показать marginal и cumulative эффект изменений.
- Scratch retention не превышает заранее описанный bound; большие графы и высокая конкурентность не повышают его навсегда. После освобождения владельцев нет сохраняемых scratch-ссылок на исходные/выходные графы. Проверять не только принудительный GC, способный очистить pool, но и работу между GC.
- Для retained/GC: одинаковые GOMAXPROCS/GOGC/GOMEMLIMIT, baseline и candidate, фиксированная и concurrent/churn нагрузка. Forced GC вне natural measurement windows, живые registry на retained checkpoints. Различать HeapAlloc после GC, sampled peak, RSS, natural GC count, STW и GC assist. Не объявлять runtime total GC CPU долей OS CPU. Длительность/нагрузку и пределы вывода явно записать.
- Contract/race tests: mutation и retention policy snapshots, cycles/aliases/BYOT, последовательные/параллельные/вложенные операции, panic cleanup, oversized scratch, registry release и mixed large/small churn. Тесты проверяют observable isolation/ownership, а не повторяют внутренний алгоритм.
- Пройти штатные `make lint`, `make test`, `make test-integration`, `make test-e2e` в предусмотренном репозиторием объёме; root и затронутые optional modules проверить с race. Сохранить PASS/FAIL/NOT RUN, не считать отсутствующие проверки пройденными. Live checks, если требуют внешних credentials, учитывать отдельно.

**Consumer ориентир, отдельно от library DONE:** B/op ≤1.20× old implementation на read/search/context. В диагностическом протоколе это примерно 513351 / 553640 / 542623 B/op; требуется убрать около 13 / 24 / 27 KB относительно v0.20.1. Это дополнительная цель по байтам, не замена исходных allocation gates. Не повышать предел до 1.30× ради PASS.

Повторить доступный изолированный consumer diagnostic с тем же протоколом и записать влияние candidate; если стенд недоступен, явно NOT RUN и library-only вывод. Исходный полный consumer gate и adoption не входят в library DONE и не могут быть объявлены закрытыми по microbenchmarks. Даже при library DONE показать оставшийся consumer gap и расхождение latency; не заявлять, что проблема consumer-93571 полностью решена. Production heap/GC limits требуют отдельного deployment budget и не выводятся из этого малого fixture.

## Независимая приёмка и handoff

Перед review зафиксировать checklist всех обязательных пунктов и идентичность final candidate. Два независимых субагента проверяют один candidate:

- **A — полнота:** item → evidence → PASS/FAIL/NOT RUN, процент выполненных обязательных пунктов с явным знаменателем. DONE требует 100% и APPROVE. Consumer ориентир отмечается отдельно и не исчезает из отчёта при недостижении.
- **B — ошибки:** независимые adversarial проверки ownership, races, panic paths, retention bounds, validation и совместимости; воспроизведения findings, severity и ограничения проверки. DONE требует APPROVE и отсутствия найденных неисправленных ошибок, не обещания математического отсутствия ошибок.

После исправлений оба reviewer перепроверяют затронутые выводы на одном финальном candidate. В handoff: hashes/commit, изменения, raw before/after, B/op и retained/GC tradeoffs, результаты штатных checks, A completeness, B findings/verdict, consumer gap, ограничения. Сохранить воспроизводимые fixtures/команды и evidence в репозитории; внешние исходные профили не должны быть единственным доказательством новых результатов.

## Goal

```text
Выполни .cursor/tasks/toolsy-performance-memory-followup.md: снизь стоимость policy cloning без потери изоляции и роста неограниченно удерживаемой памяти. Приёмка двумя независимыми субагентами: полнота 100%, отсутствие найденных неисправленных ошибок.
```


## Handoff — 2026-10-12

- Реализация: inline memo на 8 ссылок, фиксированная таблица 512 slots/384 entries, локальный overflow, не более 4 очищенных idle tables; outputs не pooling. Консервативный retained bound 129 KiB, активная память учитывается отдельно.
- Candidate: HEAD `2b6f6ac928da1d1f5af26f43503e3f7f541a6a87`, изменения не закоммичены; final inventory `c6747b79cc3f0d3565b791c528d4d34a656a89a91e6bd7eeb9284fe1b77e2e88` (543 файла). Измеренный inventory `9b0cd39f97838a8636f88086768c8fe9d259b5e98b5c45fcd4792dfbd44713bf` отличается только эквивалентной записью append в тесте; production/benchmarks/fixtures идентичны, проверено обоими reviewers.
- Пять независимых процессов/версию: rich policy 70 928 → 39 016 B/op (−45,0%); полный вызов 170 213 → 138 292 B/op (−18,75%). Tiny path 336 B/2 allocs без роста. Retained после concurrency выше на ограниченные ~128 KiB, без роста idle capacity на больших графах; пик активных операций и GC tradeoffs приведены отдельно.
- B нашёл две предсуществовавшие P1 ошибки: потеря named-pointer type с generic alias fallback и общий backing пустого Permissions. Обе исправлены, baseline negative/candidate positive проверки сохранены.
- Consumer diagnostic: 18 процессов, 10 800 calls, 0 ошибок; read/search/context bytes ≤1.20×old PASS. Исходные allocation/latency gates этим другим протоколом не закрыты; общий consumer heap ~7.2 MB остаётся выше old ~4.8 MB.
- Обязательные make lint/test/test-integration/test-e2e на финальном candidate: PASS (27 модулей каждый); B APPROVE, найдено 2/исправлено 2/неисправленных 0; A APPROVE, 53/53 (100%), FAIL 0 / mandatory NOT RUN 0; authoritative results в `docs/performance-memory/check-results.json` и reviewer reports.
- Полный отчёт, контракт, 53-item checklist, hashes, fixtures, commands, raw before/after и ограничения: `docs/performance-memory/REPORT.md`. Без изменений consumer/pins/module versions/public API, без релиза.
~~~~

</details>

## Критерии готовности

См. раздел «W3. Проверки и performance acceptance» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/d8e1c41760d0f62a63b51e0eefefed3aee53bd9d). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/tasks/toolsy-performance-memory-followup.md`. Архивный текст, команды автоматически не выполнять.

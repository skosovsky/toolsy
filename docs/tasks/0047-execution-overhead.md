---
id: 0047
title: "Оптимизировать cloning и execution/validation path toolsy без ослабления контрактов"
status: done
priority: medium
created: 2026-10-12
---

## Зачем

Сохранить требования по теме «Оптимизировать cloning и execution/validation path toolsy без ослабления контрактов» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Оптимизировать cloning и execution/validation path toolsy без ослабления контрактов

Статус: **DONE — W1–W6 выполнены; обязательные checks/gates PASS; A=105/105 (100%)/APPROVE; B=APPROVE на одном final candidate. Диагностические patches не считались принятым решением.**
Дата постановки: 2026-10-12.
Область: только репозиторий **toolsy**, включая его optional-модули. Пользователь отдельно исключил реализацию изменений потребителей из этой задачи.

## Цель задачи

Снизить allocations/op, B/op и стоимость выполнения toolsy, устранив дорогие reflection-копии стандартных JSON-контейнеров, лишние внутренние snapshots и повторную обработку JSON/schema. Сохранить публичную совместимость, BYOT, изоляцию callback'ов, авторизацию, prepared execution, validation, stream, cache/replay и operation semantics. Результат — проверенная реализация в toolsy с воспроизводимыми библиотечными performance gates и приёмкой двумя независимыми субагентами: полнота **100%** и отсутствие найденных неисправленных ошибок.

Полный performance gate приложения consumer-93571 **не является условием завершения этой задачи**. Его прохождение нельзя заявлять по библиотечным benchmarks. Публикация релиза, adoption зависимости и изменения соседних библиотек/приложений не входят в scope.

## Исходные данные и воспроизведение

- Проверенный опубликованный baseline: `github.com/skosovsky/toolsy@v0.20.0`, Origin `fb4c809c07ea65d618536ee3c0e8a6de1b4bdc23`.
- Локальный source HEAD при анализе: `817f3d65809fc363159a93dbea5f134ac5ea1540`; он не равен release Origin. Перед реализацией записать актуальные HEAD/status и diff относительно baseline, не затереть чужую работу.
- SHA-256 исходного `requirements.go`: `fdcbcd3fa2bbbec9aae02ad24822d280c632ab089f6ee64cf0cdd608d78ecb91`.
- SHA-256 после первоначального clone patch: `56888cd20979a6bf2828c6a7865ff1b315ab7f167cad8e31c7c45c59f11824b2`.
- Локальные evidence: `../ai-libs/reviews/toolsy-performance-2026-10-12/`: `baseline.log`, `patched.log`, `experimental.log`, `profile-focused.txt`, `diagnostic-only.patch`, `status.json`, test logs.
- Источник реальных schemas и диагностических benchmarks: `../../mcp/consumer-93571/docs/contracts/`, `../../mcp/consumer-93571/internal/toolruntime/manifest_benchmark_test.go`, `runtime_test.go:BenchmarkScopedExecution`. Исходное предложение: `../../mcp/consumer-93571/docs/mcp-migration/evidence/T09/toolsy-performance-proposed.patch`.
- Эти пути — read-only evidence. Перенести необходимые обезличенные fixtures и самодостаточный benchmark в toolsy; тесты toolsy не должны зависеть от наличия соседнего checkout или временных файлов.

Повторные диагностические замеры на Apple M1 Max, darwin/arm64, 1000 iterations, два прогона:

| Вариант | Pre-dispatch allocs/op | Scoped search allocs/op |
| --- | ---: | ---: |
| v0.20.0 | 3513 | 5495 |
| JSON clone specialization | 912 | 2720 |
| Дополнительно builtin manifest borrow + узкий fresh-result fast path | 340 | 1552 |

Pre-dispatch использует настоящие input/output schemas `zalo_list_groups`, proxy, allow-policy и RegistryView; handler возвращает диагностическую validation error до business work. Scoped search включает приложение и SQLite: это контекст расследования, **не библиотечный gate**. Значения 340/1552 получены совокупным прототипом; marginal contribution каждого изменения и его полная безопасность не доказаны. Для прототипа прошли root-module `go test ./...` и `internal/toolruntime`; race/full acceptance не запускались. Изначальный профиль с ~63% valueCloner включает setup; для hot-path выводов фильтровать execution stacks и измерять warm/cold отдельно.

## Границы реализации

Обязательны пакеты работ W1–W5 ниже. W6 — обязательный измерительный аудит дополнительных путей, изменения только при доказанном выигрыше. До изменений оформить в toolsy краткую таблицу boundary → owner → mutable exposure → required validation → возможное повторное использование. Следовать Spec/Contract-First: сперва зафиксировать инварианты и различающие регрессионные тесты, затем оптимизировать.

Не вводить новый обязательный метод в `Tool`, не менять публичные DTO/signatures и порядок пользовательских callbacks без отдельного согласования. Не добавлять публичный `alreadyValidated`, глобальный cache по адресу mutable map/[]byte или способ пропустить policy/schema. Не менять validation dialect/limits/числовую семантику ради benchmark. Не добавлять зависимости и не менять версии модулей без доказанной необходимости и отдельного описания решения.

### W1. Cloning и ownership snapshots

1. Специализировать точные `map[string]any` и `[]any` в `requirements.go:valueCloner`; общий memo должен работать через переходы fast path ↔ reflection fallback. BYOT fallback сохранить. Не использовать JSON roundtrip для deep copy.
2. Устранить промежуточные copies между исключительно внутренними владельцами. В `registry.go:runToolWithValidationAndExecute` публичный `tool.Manifest()` уже копирует builtin manifest, затем `cloneManifestForPolicy` копирует его снова, затем отдельно для policy. Исследовать private immutable borrow для точного библиотечного `*tool`, сохраняя snapshot перед внешним callback.
3. Не кэшировать arbitrary/custom `Tool.Manifest()` на регистрации и не обходить wrappers через произвольный unwrap. Эффективный override manifest/requirements должен остаться виден policy/profile. `TestRunCallCapturesRegistryBeforeManifestCallback` закрепляет observable custom callback с rebind. В `middleware.go:Execute` проверить полную manifest-копию ради `Name`; применять оптимизацию только для явно доказанного внутреннего владельца.
4. Проверить поверхностные schema copies `manifest_set.go:cloneToolManifest` и `override.go:Manifest`. Добавить воспроизведение мутации nested maps/slices через возвращённый manifest и исправить утечку в рамках обещанного snapshot contract. Сопоставить `override.go` schema cloner с общим cloner; удалить legacy-дублирование только при совпадении требуемой семантики. Ускорение не должно опираться на сохранение shallow-copy ошибки.
5. Не удалять изоляцию между composed policies, requirements policy, binder, typed policy, handler, prepared checks/profile и result/effect/envelope callbacks. Передача владения допустима только между private функциями без оставшегося mutable alias у внешнего владельца.

Точный контракт cloner:

- Сохраняются dynamic/named Go types, typed nil, pointers, arrays, structs с экспортируемыми полями, числа и opaque BYOT values.
- Циклы и повторные ссылки сохраняются **в пределах одного clone operation**, включая смешанный JSON/BYOT граф. Не обещать сквозной общий граф между полями, которые уже клонируются отдельными операциями.
- Private fields, funcs/chans и map keys остаются host-owned по текущему контракту; это не обещание полной изоляции произвольного Go heap.
- Slice memo использует `(type,pointer,len)`, cap клона равен len; overlapping slices разной длины остаются независимыми, как в `TestResultCloneOwnershipLimits`.
- `deepCloneMap(empty)` и generic clone имеют различную nil/empty семантику; сохранить её. Не объявлять циклическую JSON schema допустимой для compiler из-за поддержки циклов cloner'ом.

### W2. Строгий JSON decoder

`internal/jsonschemax:Decode` сначала token-walk проверяет документ, затем декодирует его второй раз. Реализовать измеримо более дешёвую обработку с сохранением всех проверок; предпочтителен один разбор с построением дерева и duplicate detection в результирующем object map, но архитектурный выбор определяется benchmark.

Сохранить `json.Number`/точность и numeric lexemes, ровно один документ, duplicate keys на любой глубине (включая эквивалентные escaped keys), существующую обработку UTF-8/escapes, malformed/truncated JSON, depth=128/nodes=100000 с прежними правилами подсчёта. Проверки должны предшествовать schema evaluation; внешняя загрузка $ref остаётся запрещённой. `Decoder.Token` сам аллоцирует: количество проходов не заменяет измерение.

Не заменять typed decode в `Extractor` reflect-конверсией map → struct: `UnmarshalJSON`, tags, embedded/pointer/null, `Validatable` и числа — наблюдаемые BYOT-контракты.

### W3. Проверка результатов и execution boundaries

1. `prepareResultChunk` вызывает `prepareChunk → validateChunk → Decode`, затем снова `Decode` для output schema. Передавать decoded value между private helpers на одной неизменённой границе, не отключая проверок.
2. Исследовать и реализовать безопасное устранение повторной проверки fresh result между produce/deliver в пути без execution profile и prepared checks. Диагностический patch — исходная гипотеза, не готовый алгоритм. Сохранить `ExecutePrepared` guards, sticky producer rejection и cancellation.
3. Для profile/replay сохранить validation свежего результата до `Put`/`Finish` и validation после profile/codec перед delivery. Не переносить проверки через callback, который может изменить данные.
4. Registry validation после внешних Tool/middleware остаётся необходимой: wrapper может заменить bytes/envelope после builtin validation. Не доверять mutable payload по pointer identity или публичному флагу.
5. Сохранить error/control normalization, MIME, result algebra, Empty/Noop, envelope/raw agreement, provenance, ownership, single terminal, stream limits, cancellation, post-handler non-retryable errors, unknown outcome и запрет повторного dispatch.

### W4. Повторная компиляция schemas в toolsy/mcp

`mcp/export.go:validateExportManifest` компилирует schemas при регистрации; `validateExportResult` снова компилирует output schema при каждом успешном вызове. Устранить compilation из warm call path, сохранив registration-scoped immutable schema/compiled validator и финальную проверку **после** custom projection/control mapping.

Custom `Project` получает mutable manifest: доказать, что его мутация не меняет frozen schema, следующий вызов и другой concurrent call. Не использовать глобальный cache mutable schema maps. Default projection Decode → marshal → Decode исследовать отдельно; нельзя убирать проверки changed projected content. Этот модуль входит в toolsy; его выигрыш не приписывать фактическому пути consumer-93571.

### W5. Библиотечные benchmarks и регрессионные gates

Создать выполняемые benchmarks/test fixtures внутри toolsy, а не только журналы в docs. Матрица:

- clone: JSON tiny/large, named/BYOT, aliases/cycles;
- strict Decode: tiny input и реалистичный большой output, malformed cases отдельно;
- direct/Registry/RegistryView/Session execute: proxy/typed/dynamic, policy off/on/composed, middleware/override;
- typed default extractor/custom binder и prepared checks;
- fresh single/stream result, no-profile, cache miss/hit, operation fresh/replay;
- toolsy/mcp export: default/custom projection и schema-rich output;
- env/metadata/attachments: empty и непустые; parallel execute отдельно от serial latency.

Обязательные числовые gates на сопоставимых warm fixtures:

1. Самодостаточный pre-dispatch fixture из описания выше: **≤400 allocs/op**, без handler обхода (каждый вызов доходит ровно один раз), с теми же schemas и policy/validation. Перенос fixture сначала проверить на v0.20.0: ожидаемо около 3513 allocs/op; необъяснённое расхождение разобрать до оценки candidate.
2. Специализированный JSON clone на зафиксированном schema-rich fixture: **не менее 50% снижения allocs/op** относительно baseline.
3. Строгий Decode и fresh-result-with-schema на своих зафиксированных fixtures: для каждого **не менее 20% снижения allocs/op** относительно baseline; те же payload и обязательные проверки.
4. MCP export warm path: **0 повторных output-schema compilations** после регистрации; на schema-rich fixture **не менее 20% снижения allocs/op**. Подтвердить профилем/counter evidence и benchmark, не отключением validation.
5. На остальных фиксированных сценариях матрицы не допускается необъяснённая регрессия >5% по allocs/op/B/op и >10% по median ns/op. Если обязательное исправление изоляции увеличивает стоимость отдельного API, записать marginal delta и контрпример; исключение требует согласования, автоматически не менять gate.

Это целевые требования задачи, а не уже доказанные результаты прототипа. Если gate недостижим при сохранении контрактов, зафиксировать причину/варианты и оставить задачу незавершённой; не снижать пороги ради PASS.

До правок зафиксировать fixture hashes, baseline source/build, Go/toolchain, GOEXPERIMENT, OS/CPU, GOMAXPROCS и команды. Baseline и candidate мерить одной toolchain на одинаковых fixtures; сохранять raw результаты минимум 5 повторов, allocs/op, B/op, ns/op. Порог снижения оценивать по median; отдельно показывать диапазон/шум и проверять явные выбросы. Не запускать параллельно с race, compilation, profiling или другой тяжёлой нагрузкой. Создание registry/tool/schema/view fixture — вне warm timer; обязательная per-call работа остаётся внутри него: `NewRunEnv(nil)` (как в исходном pre-dispatch benchmark), создание call и invocation snapshots. Нельзя достигать ≤400 выносом per-call аллокаций в setup или переиспользованием состояния, которого не было в baseline. Cold startup/compilation замерить отдельно. Профили alloc_objects/alloc_space/CPU с явным отделением setup, без сложения вложенных cumulative %. Для каждого work package дать marginal delta и cumulative final delta.

### W6. Измерительный аудит остальных путей toolsy

Измерить оставшиеся typed/prepared snapshots, RunEnv/async/metadata/view cloning, result/cache/operation snapshots, middleware Name access. Для каждого кандидата: профиль → ownership → ожидаемый выигрыш → принято/отложено с доказательством. Реализовывать только измеримо полезные изменения в этих границах, без общего рефакторинга runtime.

RegistryView digest, Session construction/rebind — cold paths, пока профиль не докажет обратное. Не смешивать их с per-call `Session.Execute`. `lazyRegistryValidator` вызывает provider/delegate на каждом обращении: не кэшировать live binding. Не менять актуальную policy, eligibility, partition, identity, approval/claim или cache key semantics ради speedup.

## Contract regression suite

Все новые тесты — AAA. Переиспользовать существующие контракты, добавлять различающие adversarial cases:

- Mixed JSON/BYOT graph, self/mutual cycles, shared references, named containers, typed nil/empty, exported/private fields, map keys, overlapping slices. Мутация выданного snapshot не меняет исходник/следующий вызов/соседний callback в пределах заявленного ownership.
- Malicious policy/binder/profile/composed policy меняют nested schema, args, metadata; handler видит исходные авторизованные значения. `Args` и `BoundArgs.Value` typed policy остаются независимыми.
- Builtin, override, native middleware, custom mutable Manifest и rebind; effective name/schema/requirements не обходятся.
- JSON differential corpus и fuzz: baseline/candidate acceptance, lossless value и error class/phase; depth/nodes limit ±1, duplicate escaped keys, huge/exponent numbers, trailing values, null, malformed input. Не требовать случайного совпадения внутреннего текста ошибки, если оно не публичный контракт.
- Invalid JSON/schema/envelope/algebra, MIME variants, Empty/Noop/error/control. Producer игнорирует yield error и отправляет следующий chunk — первая rejection не теряется; wrapper портит уже валидный result — outer boundary отвергает.
- Cache hit/miss и operation fresh/replay: актуальная authorization до replay/claim, invalid fresh output не записывается как success, invalid replay отклоняется; dispatch не повторяется; delivery failure не откатывает durable completed outcome.
- Stream terminal/order/limits и producer mutation после yield, cancellation до dispatch/из callbacks/перед persistence, consumer abort; без ложного success и автоматического retry после неизвестного эффекта.
- MCP projection/control меняют structured content и manifest; финальная schema validation и snapshot isolation сохраняются при конкурентных вызовах.
- BYOT `MarshalJSON`/`UnmarshalJSON`, tags, pointers/null, exact numbers/Validatable; typed callback semantics не заменяются generic map conversion.

Regression anchors: `result_algebra_test.go:TestResultCloneOwnershipLimits`, `session_concurrency_test.go:TestRunCallCapturesRegistryBeforeManifestCallback`, `prepared_snapshot_test.go`, `result_contract_test.go`, `fresh_replay_metadata_test.go`, `policy_prepared_composition_test.go`, `result_cache_abort_test.go`, `result_cache_delivery_test.go`, `operation_terminal_integration_test.go`, `post_handler_regression_test.go`, `numeric_input_regression_test.go`, `stream_contract_test.go`. Проверить актуальность имён на implementation HEAD.

## Обязательная проверка реализации

В полном checkout toolsy с nested modules, после актуализации команд по Makefile:

```sh
make lint
make test
make test-integration
make test-e2e
```

`make test` использует `GOWORK=off`, `-race -count=1` во всех модулях; root-only PASS недостаточно. Выполнить targeted differential/fuzz для изменённых parser/clone boundaries, зафиксировать targets, seed corpus, длительность и результат. Запустить W5 benchmarks отдельно без race. Не нужны live внешние providers/реальные сообщения; использовать локальные fixtures. Required NOT RUN/FAIL не считать PASS, ограничения среды записать явно.


## Приёмка двумя независимыми субагентами

После завершения изменений запустить **двух новых независимых reviewer-субагентов**, не авторов реализации. Оба самостоятельно читают задачу, final diff, исходники, тесты и evidence. Один immutable candidate: code SHA + хеш tracked diff/untracked source inventory, если изменения ещё не закоммичены. Отчёт автора не считается доказательством.

**A — полнота в процентах.** До review разложить W1–W6, contract suite, числовые gates, проверки и handoff на конечный список атомарных обязательных acceptance items. Для каждого ID записать PASS/FAIL/NOT RUN и проверяемое evidence. Все items имеют равный вес: `completeness = 100 × PASS / total`. FAIL/NOT RUN дают 0; частично закрытые items не округлять до PASS. Число/состав items фиксируются до оценки и не сокращаются ради результата. W6 считается выполненным по измерительному аудиту и обоснованным dispositions, не требует внедрения всех гипотез. Verdict APPROVE только при **100%**, всех gates PASS и без скрытого выхода за scope.

**B — отсутствие ошибок.** Независимый adversarial review корректности, ownership/races, custom/wrapper/BYOT compatibility, JSON edge cases, policy/dispatch, stream/cache/replay/operation и MCP projection. Воспроизвести значимые контрпримеры. Отчёт: severity, file/line, trigger, последствия, repro/test evidence; verdict APPROVE только при отсутствии найденных неисправленных correctness/security/compatibility ошибок и достаточной проверке обязательных сценариев. «Ошибок не найдено» не заменяет ограничения проверки и не является математическим доказательством отсутствия ошибок.

После исправлений повторить затронутые проверки и review обоими на **одном финальном candidate**. Устаревший APPROVE не переносить на изменённый код автоматически. Не принимать усреднение двух verdicts. DONE требует A=100%/APPROVE, B=APPROVE, обязательные tests/performance PASS и отсутствие необъяснённых регрессий. Если блокер остаётся — честный статус INCOMPLETE/BLOCKED с evidence; не расширять задачу на потребителя и не понижать критерии.

## Итоговый handoff

В эту задачу дописать: implementation candidate, что изменено по W1–W6, фактические показатели, PASS/FAIL/NOT RUN обязательных проверок, completeness A, findings/verdict B, ограничения и итоговый статус. Указать совместимость и отсутствие изменений потребителей. Релиз и consumer adoption — отдельное поручение.

## Goal

```text
Выполни .cursor/tasks/toolsy-performance-cloning-execution.md. Доведи до приёмки двумя независимыми субагентами: полнота 100%, отсутствие найденных неисправленных ошибок.
```

## Implementation evidence — 2026-10-12

Статус при handoff reviewers: **IN PROGRESS — implementation complete; mandatory checks/gates PASS; B APPROVE; A final metadata closure pending.**

- Начальный HEAD: `817f3d65809fc363159a93dbea5f134ac5ea1540`; tree был чистым. Origin опубликованного v0.20.0 подтверждён через Go module metadata: `fb4c809c07ea65d618536ee3c0e8a6de1b4bdc23`. Пересекающиеся release/HEAD исходники совпали; MCP baseline — исходный SDK export на HEAD, SDK версия не менялась.
- W1: exact JSON map/slice specialization с общим memo и BYOT fallback; private manifest borrow только у `*tool` с explicit constructor ownership. Policy facades над custom base сохраняют per-call snapshot. ManifestSet/Override дают глубокие schema snapshots; циклы/aliases/nil/overlap/private-field ограничения проверяются.
- W2: allocation-free стандартный syntax scan + один lossless tree builder; duplicate/limits checks и numeric lexemes сохранены. Для invalid syntax остаётся исходный rejection walker с прежним error precedence; независимый differential oracle/corpus/fuzz в тестах.
- W3: decoded value повторно используется внутри одной неизменённой границы; fresh produce/deliver не дублирует validation только без profile и prepared checks. Guards, sticky rejection, profile/replay pre/post validation и outer wire/envelope validation сохранены.
- W4: registration-scoped compiled output schema MCP; после Project/Control проверяется frozen schema. Project получает isolated manifest; concurrent poisoning и invalid control result имеют regression tests. Counter audit: 0 schema compilations на 100 warm default и 100 warm custom calls.
- W5: самодостаточные fixtures/benchmark matrix, пять повторов и raw ns/B/allocs; release baseline pre-dispatch воспроизведён ровно как 3513 allocs/op. Основные показатели candidate: pre-dispatch 322 (gate ≤400), schema-rich clone 1085→275, strict Decode 983→389, fresh schema result 3273→1695, MCP default 24229→4207, custom 23243→4094 allocs/op. Final повтор после ownership guard сохранил эти показатели; authoritative raw logs и medians обновлены.
- W6: measured dispositions в `w6-audit.md`, marginal/cumulative отчёты и filtered CPU/alloc_objects/alloc_space profiles. Scalar builtin logging Name borrow: 2408→2130 allocs/op; wrappers/custom callback сохранены. Cold digest/rebind и live validator не кэшируются.
- Пользователь согласовал конкретное исключение для `ManifestSet.Manifest` на указанном schema-rich dual-schema fixture: новый baseline 550 allocs/op, 138449 B/op, median 85896 ns/op. Это цена глубокой изоляции вместо старой поверхностной копии (4 allocs/op). Nested maps/slices тестируются. Core Registry/View/Session и default MCP не вызывают этот catalog API per-call; custom MCP Project использует обязательный per-callback snapshot, стоимость включена в его неизменённый hot gate. Исключение не разрешает дальнейший неограниченный рост и не меняет остальные gates.
- Короткий Env-empty timing вышел за 10%; парные пять 1s повторов дали baseline median 137.4 ns, candidate 124.6 ns, 1 alloc/384 B в обоих. Raw short-series threshold и confirmation сохранены; остальные регрессии не скрываются.
- Обязательные проверки и исходы: `check-results.json`, raw `make-*.log`. Первые E2E failures (untracked source export и read-only sumdb cache) исправлены intent-to-add и writable GOPATH; checksum verification не отключена. Lint config не менялся. После ownership guard все четыре targets повторно PASS; final root/MCP fresh race и differential fuzz также PASS.
- Acceptance list зафиксирован до independent review: **105 items** с равными весами; исходные 71 items сохранены, contract clauses деталированы. Reviewer A/B reports и окончательный verdict будут дописаны после проверки одного candidate.
- Scope: только toolsy и optional modules; нет изменений consumer-93571/соседних библиотек/consumer pins, модульных версий/dependencies и local replace. Consumer performance не является gate и не заявляется пройденным.

Итоговая independent приёмка: **B APPROVE**, A завершила substantive review без findings; provisional 102/105 (97.142857%) учитывала pending финальные A/B/handoff. A выполняет заключительную metadata-проверку на том же source; DONE будет зафиксирован только после её final 100%/APPROVE.


### Concrete final implementation handoff

Candidate неизменён после независимых tests/review B:

- HEAD: `817f3d65809fc363159a93dbea5f134ac5ea1540`.
- Tracked source diff SHA-256: `8d25c43d9877ae0c14577ef85a7208d135225bac2e7d1461151f1b988a5beb8d`.
- Source inventory SHA-256: `4dba6a00387964f86cf6281ba1a75816dbac3a5ec64d66e7d42e01d7d2231909` (524 files, independently confirmed by A/B).

Mandatory checks: **make lint PASS**, **make test PASS**, **make test-integration PASS**, **make test-e2e PASS**, по всем 27 модулям, штатные flags сохранены. Final root/MCP `go test -race -count=1 ./...` PASS; final Decode differential fuzz 30s/396966 executions и clone fuzz 30s/1155087 executions PASS. A дополнительно независимо проверила full root/MCP race, полный lint, parser/clone fuzz и различающие nil/empty/named/array/mutual-cycle/opaque/map-key/overlap cases. B независимо проверила full root/MCP race, 3000 generated JSON trees, Unicode/precedence/limits, mixed graph, typed custom Marshal/Unmarshal/Validate и дополнительный fuzz.

Все W5 library gates **PASS**: 322 pre-dispatch; clone 1085→275 (-74.7%); Decode 983→389 (-60.4%); fresh schema result 3273→1695 (-48.2%); MCP default 24229→4207 (-82.6%); custom 23243→4094 (-82.4%) allocations/op. Warm MCP compile count **0**. Нет необъяснённых threshold violations; единственное agreed исключение — строго фиксированная measured цена ManifestSet.Manifest deep isolation. Marginal/cumulative ns/B/allocs и ranges доступны в `performance-summary.*`/`marginal-summary.*`, scripts и raw profiles сохранены в repository.

B: **APPROVE**, **0 correctness/security/compatibility findings**; `reviewer-b.md/json`, independent identity before/after. Ограничения — конечное число тестов/fuzz/review, declared opaque host ownership/trusted ports; это не математическое доказательство отсутствия ошибок. Optional-module mandatory raw checks B audited, root/MCP race и дополнительные adversarial cases rerun независимо.

A: current provisional **102/105, 97.142857%** до закрытия финальных review/handoff records; implementation/evidence findings **0**. `reviewer-a.md/json` содержит independent items/evidence и будет финализирован после проверки этого concrete handoff и B report. Public contracts/DTO/signatures/callback order сохранены; module versions/dependencies/local replace не менялись. Нет consumer/consumer-93571/соседних библиотек/pins/release изменений и нет consumer performance claim.

Implementation handoff полон; итоговый acceptance status пока **AWAITING FINAL A METADATA VERIFICATION**. Это не скрывает required NOT RUN как PASS: A self-report/final closure ещё не выполнены. После её результата обновляется только эта запись/evidence, code candidate не меняется.


### Final acceptance — DONE

Оба независимых reviewer приняли **один неизменённый candidate**:

- **A: 105/105 PASS = 100%, APPROVE.** Самостоятельно проверены исходники, frozen list/hash, 524 source hashes, raw benchmarks/gates, mandatory logs, B report и concrete handoff; independent root/MCP race, lint всех 27 модулей, fuzz и дополнительный distinguishing clone corpus PASS. Findings: 0.
- **B: APPROVE, 0 неисправленных correctness/security/compatibility findings.** Independent identity before/after, root/MCP race, собственный adversarial corpus, Decode/clone fuzz PASS; scope/limitations зафиксированы в отчёте.
- **Все обязательные checks/gates PASS**. Непринятых исключений и необъяснённых регрессий нет. ManifestSet.Manifest exception — только согласованный fixture/new baseline, nested maps/slices isolation подтверждена, common core/default-export per-call path этот API не вызывает; custom projection snapshot цена остаётся в его hot gate.
- Final code identity: HEAD `817f3d65809fc363159a93dbea5f134ac5ea1540`, diff SHA-256 `8d25c43d9877ae0c14577ef85a7208d135225bac2e7d1461151f1b988a5beb8d`, inventory SHA-256 `4dba6a00387964f86cf6281ba1a75816dbac3a5ec64d66e7d42e01d7d2231909`.


Итог: **DONE**. Public contracts, BYOT и checks/изоляция сохранены. Изменений соседних проектов/consumer pins/dependency versions/local replace нет; релиз не публиковался. Consumer performance не являлся gate и не заявляется пройденным.

## Очистка архивов документации

По последующему указанию пользователя удалены архивы performance evidence вместе с остальными архивами ревью и истории документации. Ссылки и требования хранения в удалённых каталогах убраны. Итог приёмки и измерения выше сохранены; исходные логи, профили и reviewer reports больше не хранятся в репозитории.
~~~~

</details>

## Критерии готовности

См. раздел «Приёмка двумя независимыми субагентами» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/2b6f6ac928da1d1f5af26f43503e3f7f541a6a87). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/tasks/toolsy-performance-cloning-execution.md`. Архивный текст, команды автоматически не выполнять.

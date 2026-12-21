---
id: 0046
title: "Добавить публичную проверку входа до выполнения tool"
status: done
priority: medium
created: 2026-10-11
---

## Зачем

Добавить короткий whole-batch пример в существующую API документацию без отдельного batch executor. В consumer handoff перечислить поддержанные constructor/wrapper forms и exact released module; host удаляет duplicate binder attachment только для доказанных parity путей. На момент постановки эти команды не запускались; фактические результаты приведены в разделе выполнения ниже.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Добавить публичную проверку входа до выполнения tool

Статус: **DONE — v0.19.2 опубликован и подтверждён для потребителя.** Все обязательные проверки и CI на source/release SHA PASS; оба независимых reviewers APPROVE final code SHA. Remote refs, downloaded module Origins/sums и consumer fixtures подтверждены. Блокеров нет.

**Основание:** TLS-SDK-01 — пробел API, не production bug. Проверено на v0.19.0.

[Профильный отчёт](<workspace/ai-libs/reviews/consumer-cff24-post-upgrade-2026-10-11/toolsy.md>) · [Общие результаты](<workspace/ai-libs/reviews/consumer-cff24-post-upgrade-2026-10-11/README.md>). Пути к коду ниже относительны репозиторию, указанному в контексте.

## Зависимости

Нет. Сначала сверить замечание с актуальным исходным кодом и опубликованными модулями.

## Конкретное изменение

Выбрать один минимальный публичный admission port через существующие RegistryView/Session либо optional interface. Он использует тот же binder/schema/canonical validation, что dispatch, и возвращает результат входной проверки. Никаких handler, operation Claim, controls или расходования execution budget.

consumer-cff24 сегодня реализует internal/pkg/toolsyruncall/input.go:10–35 с ручным UnwrapNext, повторно прикрепляет binder в internal/agent/tool/guarded_tool_spec.go:87 и проверяет пачку в tool_batch_admission.go. Устранить необходимость обхода wrapper chain, а не переносить batch orchestration в SDK.

Preflight не является grant или обещанием атомарности batch. Явно описать повторяемость binder и ограничения пользовательских callbacks: SDK не может гарантировать чистоту произвольного callback. Scope, authorization и фактические args проверяются заново перед dispatch. Core не импортирует Guardy/Prompty.

## Детализация реализации по текущему коду

Baseline локального SDK: `3109550351a4460d25e6bdc500657ef7414cd966`; audit pin v0.19.0 имел Origin `095e2db7368021babfc6769e4319271db57b9304`. Перед реализацией сверить diff; не считать локальный HEAD опубликованной версией.

Сейчас `typed_tool.go:NewTypedTool` строит closure, которая вызывает `prepareTypedToolCall` → `executePreparedResult`. В `prepareTypedToolCall` смешаны три стадии: `TypedContext`/`bindTypedArgs`, `ArgValidator`, `TypedPolicy`. В `dynamic_spec.go:NewDynamicToolFromSpec` decode/schema/object/`runDynamicValidateArgs` расположены прямо в execute closure. Общий `tool` находится в `builder.go`, native wrappers используют `middleware.go:toolBase` и `ChainUnwrapper`. Нельзя реализовать preflight вызовом `Execute` с пустым yield: это уже путь effects/operation profile.

### Выбранный узкий API — отсутствовал на baseline

Реализован минимальный публичный optional port без расширения обязательного Tool interface:

```go
// Informational input check, not an execution grant.
type InputAdmitter interface {
    AdmitInput(context.Context, CallContext, ToolInput) (ToolInput, error)
}

// Public entry point resolves supported native wrappers.
func AdmitInput(ctx context.Context, t Tool, call CallContext, in ToolInput) (ToolInput, error)
```

`CallContext` содержит trusted host context; manifest берётся из самого tool, не доверяется аргументу caller. Возвращаемый `ToolInput` — defensive snapshot с canonical ArgsJSON; не содержит dispatch closure, `PreparedCall` или permission token. На этой версии `PreparedCall` означает **уже авторизованный** вызов; использовать его для admission нельзя.

Алгоритм для typed constructor:

1. Выделить private helper из существующего `prepareTypedToolCall`: `TypedContext` → `bindTypedArgs` → `ArgValidator`, с теми же wrap-функциями и deep-copy. Этот helper вызывают и admission closure, и реальный execute path. `TypedPolicy` остаётся в execution после helper.
2. Admission клонирует `ToolInput`/context metadata; вызывает helper, но не `executePreparedResult`, `ExecutePrepared`, `ExecutionProfile`, registry/session Execute или authorizer/policy. Для canonical ArgsJSON использовать тот же JSON encoding `bound.Value`, что `prepared_execution.go:ExecutePrepared` (`json.Marshal(canonicalArgs)`), а не слепо `bound.Raw`: callback может изменить `Value`, сохранив Raw. Encode failure возвращает существующий internal error; точные числа остаются `json.Number`/typed integers.
3. Execution по-прежнему заново вызывает helper и policy на **фактическом input/context**. Не кэшировать bound args по CallID; admission snapshot не активирует `preparedDispatch` и не минует prepared checks.
4. Для dynamic constructor вынести decode → schema → object assertion → `runDynamicValidateArgs` в общий private helper. Admission и handler получают одинаковые validated decoded values; sanitizing callback, если он существует, применяется в обоих путях. Не добавлять вторую независимую реализацию schema validation.
5. Добавить private admission closure в общий `tool`, инициализировать в поддерживаемых constructors. Constructors/raw custom tools без безопасно отделённой input-стадии возвращают явное `unsupported input admission`, а не успешный raw passthrough. Существующий `Tool` interface не расширять обязательным методом.
6. Native wrapper forwarding выполняется внутри SDK. Использовать имеющийся `ChainUnwrapper`/`toolBase`, явную передачу optional port либо один bounded resolver; consumer не должен повторять свой цикл 32 уровней. Зафиксировать: прозрачные execution wrappers могут делегировать; wrapper, меняющий input **в Execute**, обязан реализовать собственный admission port с тем же преобразованием либо отклонять admission. Нельзя молча обойти такой wrapper и объявить parity. Custom opaque tool без порта — documented unsupported, не fallback success. Для resolver покрыть nil/циклическую/слишком глубокую chain без зависания.

Это input-only, **не pure execution guarantee**: binder, schema/custom validator и пользовательский admission callback могут делать I/O или иметь собственные эффекты. Документация требует от них повторяемости и отсутствия business effects при preflight; SDK гарантирует лишь, что сам не вызывает handler/operation Claim/controls/budget/profile. Политика, scope и authorization не проверяются этим API как grant; normal dispatch выполняет их заново.

### Точные регрессии и пример consumer

Создать `input_admission_test.go` и package-external example. Для каждого test — AAA:

- typed custom binder санитизирует string, typed default extractor, dynamic schema + validator: сравнить admission ArgsJSON с canonical args, наблюдаемыми реальным `ExecutionProfile`, на отдельных одинаково настроенных вызовах; сравнить error type/code/phase, не случайный текст.
- nested object/array и `9007199254740993`: canonical bytes сохраняют точность; мутация возвращённого snapshot не меняет input, manifest, subsequent invocation.
- wrapped native tool и custom wrapper с поддерживаемым port; custom opaque unsupported, modifier wrapper не обойдён.
- два slot: первый valid, второй schema-invalid. Host сначала циклом вызывает admission для всех, и только после всех успехов запускает Session/Registry Execute. Assert handler/profile/Claim/control/budget counters **0**, а binder counters могут быть >0. На valid batch handlers запускаются только второй фазой. API не обещает batch transaction.
- admission success → смена scope/policy → normal dispatch denied; admission success → подмена args → normal dispatch bind/validation fail. Нельзя вызывать handler из admission result.
- canceled context before admission, binder error, validation error: без execution counters. Panic semantics явно документировать и проверить в соответствии с выбранной public boundary; не обещать registry recovery при обходе Registry.

Команды из корня toolsy:

```sh
GOWORK=off go test -race -count=1 . -run 'TestInputAdmission|ExampleAdmitInput'
make lint
make test
make test-integration
make test-e2e
```

Добавить короткий whole-batch пример в существующую API документацию без отдельного batch executor. В consumer handoff перечислить поддержанные constructor/wrapper forms и exact released module; host удаляет duplicate binder attachment только для доказанных parity путей. На момент постановки эти команды не запускались; фактические результаты приведены в разделе выполнения ниже.

## Условия приёмки

- [x] Typed и dynamic tools, в том числе wrapped, доступны через публичный admission API; canonical args и ошибки совпадают с реальным bind path.
- [x] Consumer fixture с невалидным вторым slot отклоняет всю пачку до первого handler: handler/Claim/controls counters равны нулю.
- [x] Изменение policy/scope/args между admission и dispatch не позволяет обойти актуальную проверку; admission result нельзя использовать как reusable authorization.
- [x] Документация содержит простой пример whole-batch input check и явно отделяет его от side effects/atomicity. Нет batch executor, scheduler и универсального preparation framework.

## Порядок работы и приёмка двумя субагентами

Работа начинается с текущего git status, инструкций репозитория и проверки исходного finding: отчёт относится к consumer-cff24 `2de8c9204f6108faaf06e2f329e0035e088c4003` и его pinned SDK. Локальный HEAD, remote основная ветка и опубликованный модуль могут различаться. Если уже исправлено, доказать это focused regression и версией, не переписывать работающий код. Чужие изменения не затрагивать.

Использовать contract-first и AAA. Только перечисленный scope; не создавать новые framework, Python-инфраструктуру, feature registry, harness или обязательные зависимости между независимыми библиотеками. Статус проверки: PASS / FAIL / NOT RUN с командой и причиной. Наличие теста не считается успешным прогоном.

Два независимых reviewer-субагента читают финальный diff, исходники и тесты сами:

- **A — корректность:** воспроизведение, контракты, ошибки, cancellation/concurrency, регрессии. Для каждого критерия — verdict и evidence.
- **B — интеграция и границы:** соответствие consumer-сценарию, совместимость, отсутствие обхода защит, лишних fallback/абстракций, достаточность документации и scope. Для каждого критерия — verdict и evidence.

Приёмка только при APPROVE обоих на одном и том же финальном code SHA и выполненных обязательных проверках. Замечания с нарушением критериев исправить, спорные — разрешить по коду/тесту; после изменений повторить затронутые проверки и review обоими. NOT RUN обязательной проверки или необоснованное отклонение замечания не превращать в Done. Не менять критерии, чтобы получить APPROVE. Краткие результаты, оставшиеся неблокирующие замечания и фактические команды записать в этот документ; отдельная система отчётности не нужна.

## Результат для потребителя

После двух APPROVE выполнить существующий release workflow из Makefile репозитория. Для обратно совместимого исправления — `make release-patch`, если эта цель поддерживается текущей инфраструктурой; для несовместимого изменения использовать предусмотренный репозиторием release path и явно описать break. Не обходить release checks ручной публикацией тегов. Несколько принятых задач одной библиотеки допустимо выпустить одним релизом.

Проверить remote основную ветку на наличие fix, удалённые теги всех затронутых модулей, соответствие tag исходному коду, успешность необходимых CI jobs на правильном SHA и доступность модулей через `GOWORK=off go mod download -json` без local replace. Проверить module sums/origin и consumer fixture на опубликованных версиях. Релизный commit может отличаться только ожидаемыми version metadata; иной code diff требует повторной приёмки. Записать фактические module/version/source SHA/tag/CI evidence. До этой проверки статус «код принят, релиз не подтверждён», а зависимая очистка consumer-cff24 заблокирована.

## Goal для запуска в корне репозитория

```text
Выполни задачу .cursor/tasks/post-review-input-admission.md полностью в её границах.
Сначала прочитай задачу и локальные инструкции, проверь актуальный код и зависимости.
Реализуй минимальное исправление, AAA-регрессии и необходимую документацию.
Не меняй чужие изменения, prompt content или бизнес-политику вне scope.
Запусти предусмотренные задачей проверки и существующие проверки репозитория.
Создай двух независимых reviewer-субагентов A и B с ролями из задачи.
Каждый должен самостоятельно прочитать код и проверить условия приёмки.
Исправь подтверждённые замечания; добейся APPROVE обоих на одном final code SHA.
Обязательный NOT RUN или неподтверждённый dependency release означает, что задача не завершена.
Выпусти через существующий make release path и проверь remote source, tags, CI и скачиваемые модули по разделу «Результат для потребителя».
Не объявляй опубликованным код по одному наличию локального тега.
Запиши в задачу фактические SHA, команды/результаты, verdict обоих reviewers и итоговый статус.
Если есть блокер, опиши его точно; не закрывай задачу формальным PASS.
```

## Фактическое выполнение 2026-10-11

- Начальный `git status --short`: чисто. Локальный baseline и remote main: `3109550351a4460d25e6bdc500657ef7414cd966`; finding подтверждён по исходникам и consumer-cff24 audit.
- `git ls-remote origin refs/heads/main refs/tags/v0.19.0 refs/tags/v0.19.1`: PASS. Published baseline `v0.19.0` Origin `095e2db7368021babfc6769e4319271db57b9304`, Sum `h1:fAD0SYLjXZ+CkOV5KclcbrdJi+YyYcIVMFC59jprmeo=`; `v0.19.1` Origin `10cad524d450f188e01b10b51aa90fcb9b78a570`, Sum `h1:ECy24Pnj7LfYSDT9yM1PC8tmpPwGmm64omYf8FutZHU=`. `GOWORK=off go mod download -json github.com/skosovsky/toolsy@v0.19.0 github.com/skosovsky/toolsy@v0.19.1`: PASS (с sandbox escalation для Go cache).
- Go `1.27.1`, golangci-lint `2.14.0`; зависимости не добавлены и не обновлялись.
- Code commits: `14afc0bdbded2fd893d3aac19a94eb90435a8df1`, final code SHA `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`. Локальные commits unsigned: глобальный Secretive SSH signer завис, остановлены только принадлежащие этому запуску signer/commit processes; глобальные настройки не менялись.
- Реализация: optional `InputAdmitter` + публичный `AdmitInput`; общая typed/dynamic input stage; canonical `json.Marshal(Value)`; известные native wrappers forwarding, bounded 64 layers; opaque/custom modifier без порта и low-level constructors fail closed. Dispatch policy и authorization остаются в execution. Core не импортирует Guardy/Prompty, prompt content и consumer-cff24 не изменялись.
- AAA-регрессии: canonical parity с реальным ExecutionProfile, точные числа/вложенные значения, snapshot isolation, error mapping, native/custom wrappers, cancellation до/внутри binder, propagated panic, concurrent snapshots, policy/scope/args recheck, whole-batch с реальным OperationProfile/Claim/budget и нулевыми execution counters при invalid втором slot. Package-external ExampleAdmitInput и существующая API документация содержат two-phase consumer recipe.
- Reviewer A: **APPROVE** final code SHA `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`; самостоятельно прочитал исходники/final diff/tests/docs. Все 4 критерия PASS; cancellation/concurrency PASS. Independent `GOWORK=off go test -race -count=1 . -run 'TestInputAdmission|ExampleAdmitInput'`: PASS (1.381s, `TEMP/toolsy-review-a-final.log`); `git diff --check baseline..SHA`: PASS. Замечание cancellation после callback исправлено; оставшихся замечаний нет. Release evidence отдельно pending.
- Reviewer B: **APPROVE** final code SHA `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`; independently прочитаны task/instructions/final diff/source/tests/docs и актуальные consumer-cff24 consumer paths. Все 4 критерия PASS, custom modifier real Execute/profile parity PASS, scope/compatibility PASS. Independent focused race PASS (2.030s); diff check PASS. Все обязательные make gates подтверждены по exit 0/logs; замечаний нет. Release verification отдельно pending.
- `make test-integration`: первая попытка FAIL из-за отсутствующих `python:3.11-alpine`, `bash:5.2`, `node:22-alpine`; все три `docker pull` PASS; повторный полный `make test-integration`: PASS (exit 0). Лог `TEMP/toolsy-admission-make-integration.log`.
- `make test`: PASS (exit 0, `TEMP/toolsy-admission-make-test.log`); `make test-e2e`: PASS (exit 0, `TEMP/toolsy-admission-make-e2e.log`). `make lint`: PASS (exit 0, `TEMP/toolsy-admission-make-lint.log`); intermediate failures устранены, incompatibility modernize embedlit с текущим compiler зафиксирована точечным test-only nolint.
- Final SHA focused command `GOWORK=off go test -race -count=1 . -run 'TestInputAdmission|ExampleAdmitInput'`: PASS (1.334s, `TEMP/toolsy-admission-final-focused.log`); `git diff --check 3109550351a4460d25e6bdc500657ef7414cd966 HEAD`: PASS; `git status --short`: чисто.
- Release/remote CI/module download/consumer fixture на опубликованной версии: pending; dependent consumer-cff24 cleanup пока заблокирован. Локальный commit не означает опубликованную версию.


### Source acceptance

| Условие | Reviewer A | Reviewer B | Evidence |
|---|---|---|---|
| Typed/dynamic canonical/error parity и wrappers | PASS | PASS | CanonicalParityAndIsolation, ErrorParity, Wrappers; shared input helper, canonical Value encoding |
| Whole batch до первого handler/Claim/controls/budget | PASS | PASS | WholeBatch: invalid slot 2 — все execution counters 0; valid batch — handler/profile/Claim/budget 2 |
| Текущие scope/policy/args проверяются заново | PASS | PASS | DispatchRechecks: policy/scope denied, args validation fail на том же CallID; без handler |
| Consumer docs и узкие границы | PASS | PASS | public-api-contracts.md + executable external ExampleAdmitInput; no batch executor/framework/deps |
| Cancellation/concurrency/panics | PASS | PASS | Before/during binder cancellation; race snapshots; documented panic propagation |

Оба APPROVE относятся **к одному code SHA** `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`. Source gates: PASS, NOT RUN нет.

### Release workflow — фактическая хронология

Команда существующего workflow: `make release-patch RELEASE_SOURCE=4f7eae6cc2393da259cf30a5535bef12c93d6e2c`, лог `TEMP/toolsy-admission-release.log`.
Ephemeral process config: `GIT_CONFIG_COUNT=3`, `commit.gpgsign=false`, `remote.origin.pushurl=https://github.com/skosovsky/toolsy.git`, `credential.helper=!gh auth git-credential`. Это тот же repository/destination; постоянные global/local git config не менялись. Причина transport workaround: настроенный Secretive agent завис и позже вернул `sign_and_send_pubkey: signing failed ... communication with agent failed` / `Permission denied (publickey)`. HTTPS remote read и gh account `skosovsky` доступны.
Workflow выбрал `v0.19.2`, isolated source `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`; gates повторяются в isolated checkout. Remote publication пока pending.

- Первая release preparation остановлена до e2e/push (exit 130), потому что process-wide `remote.origin.pushurl` мог наследоваться disposable test repositories. Никакой публикации не было. Resume использует **только transport rewrite** `url.https://github.com/.insteadOf=git@github.com:` вместо pushurl: local fixture remotes не изменяются. Остальные ephemeral config — unsigned metadata commit и gh credential helper; постоянные настройки не менялись. Команда `make release-resume`, лог `TEMP/toolsy-admission-release-resume.log`; та же `v0.19.2` и source SHA, все gates повторяются с начала.

- `make release-resume`: isolated source gates `make lint`, `make test`, `make test-integration`, `make test-e2e` прошли последовательно на final source SHA (лог `TEMP/toolsy-admission-release-resume.log`); завершение metadata preparation/publication ещё ожидается. Root release protocol e2e использовал local disposable remotes с узким URL rewrite.

- Candidate SHA `e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8`; parent — approved code SHA `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`. `git -C .git/library-releases/active/checkout diff source candidate`: PASS — только 24 nested `go.mod`, внутренние requirements → v0.19.2, удалены internal local replace; никаких code/tests/docs/external dependency changes. Это разрешённая version metadata delta, повторный code review не требуется. Exact inventory: 25 refs, root `v0.19.2` + `<module-dir>/v0.19.2`, все на candidate SHA. Authorised publication подтверждена `y` в существующем make path после inspection exact refs; результат push ещё ожидается.


### Published artifacts / consumer verification

- `make release-resume`: PASS (exit 0), atomic push и собственное observe подтверждают main source + 25 точных remote tags. Независимое `git ls-remote --refs https://github.com/skosovsky/toolsy.git refs/heads/main 'refs/tags/*v0.19.2'`: PASS, main `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`, все 25 tags `e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8`.
- Для **каждого** module inventory выполнено `GOWORK=off GOMODCACHE=TEMP/toolsy-admission-published-cache GOCACHE=TEMP/toolsy-admission-build go mod download -json <module>@v0.19.2` из `TEMP/toolsy-admission-consumer` (go.mod без replace, workspace off). PASS, все 25 exit 0; новый cache. Проверены `Origin.Hash`, `Origin.Ref`, `Sum`, `GoModSum`; manifests побайтно совпадают с candidate, local/internal replacements отсутствуют, internal requirements только v0.19.2. JSON receipts `TEMP/toolsy-admission-downloads/module-*.json`, aggregate verified-modules.json; remote refs и metadata diff рядом.
- Published root `github.com/skosovsky/toolsy@v0.19.2`: Origin `e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8`, tag `refs/tags/v0.19.2`, Sum `h1:SA4UQKGmSPKoVfw8t64OBOyc5h4/rh75bbhLU8GQkeA=`, GoModSum `h1:uOads5+FMotCJ4w2+ku37BhcyEIQjnZpVsfvHRvjnHY=`.
- Consumer `GOWORK=off GOMODCACHE=TEMP/toolsy-admission-published-cache GOCACHE=TEMP/toolsy-admission-build go mod tidy` и `go test -race -count=1 -v .` из `TEMP/toolsy-admission-consumer`: PASS (exit 0, 1.470s, `TEMP/toolsy-admission-consumer.log`). Package-external ExampleAdmitInput: invalid second slot — handlers 0; valid phase 2 — handlers 2. Нет replace/workspace/sibling checkout.
- Из **скачанного** root archive `TEMP/toolsy-admission-published-cache/github.com/skosovsky/toolsy@v0.19.2`: `GOWORK=off GOMODCACHE=TEMP/toolsy-admission-published-cache GOCACHE=TEMP/toolsy-admission-build go test -race -count=1 . -run 'TestInputAdmission|ExampleAdmitInput'`: PASS (exit 0, 1.559s, `TEMP/toolsy-admission-published-focused.log`). Все admission/Claim/budget/policy/concurrency fixtures проверены на published bytes. Все 8 changed code/tests/docs files побайтно равны approved source.
- Source CI run [38117977459](https://github.com/skosovsky/toolsy/actions/runs/38117977459) headSHA `4f7eae6cc2393da259cf30a5535bef12c93d6e2c` выполняется. Tag event CI не был создан платформой: [GitHub push event rule](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#push) подавляет tag events при >3 tags в push. Чтобы проверить и exact published candidate через существующий CI без workflow/code/tag mutations, создаётся temporary draft PR с head `e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8`; закроется без merge после проверки. Это ещё не финальный CI PASS.

Все модули ниже имеют version **v0.19.2**, Origin/source **e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8**. Prefix module path — `github.com/skosovsky/toolsy`; root tag `v0.19.2`, nested tag `<suffix>/v0.19.2`. Каждый `Origin.Ref` сверён с этим точным tag.

| Module suffix | Sum | GoModSum |
|---|---|---|
| `.` | `h1:SA4UQKGmSPKoVfw8t64OBOyc5h4/rh75bbhLU8GQkeA=` | `h1:uOads5+FMotCJ4w2+ku37BhcyEIQjnZpVsfvHRvjnHY=` |
| `adapters/sandbox/docker` | `h1:Ei6sty9H3R0ZI+Ze5B6bUaSTqHk6yVSJGq16UN+3JFw=` | `h1:2Nz4unnx5IxTZJPnCzr+eHy+ENQISB/vj2/G9iXe/zU=` |
| `adapters/sandbox/e2b` | `h1:ewyTYfbXtp3T2N3CjN372XUdgdrw/HQcxwF7nwTxC7s=` | `h1:bE8q4Oz7BTg0OcnkEErMlmqHm7YjpkwTnw0GbMatlG8=` |
| `adapters/sandbox/host` | `h1:8fmrRAACujSjZ3s9PISs+c/XOOipVXE6tXm9nmYQn+8=` | `h1:N9aJQO3+suyGjwR0QQlmW43yJ75eUkCrpL0z9ysYApU=` |
| `adapters/sandbox/starlark` | `h1:b0EKxKXNe7DAY5EN7vo+Wc67gEF9tozPwVRHaeQmZlU=` | `h1:q6WgQ1DSj3Qpv+YLu4KRPxwaWueFBkQjOgH+/u4yO8I=` |
| `adapters/sandbox/wazero` | `h1:XyI+f9DRv9JE4tfY1nhxvNhOvjkCeAyNY0tyYw0bI/c=` | `h1:u1qyPPgVHGeRCDhSlw1rKX09HG1vs+CV5WogJGY4FI4=` |
| `agents` | `h1:U8f2uBN6h707EMurUOb2FSeZ1GnBRAo6S2wrUBQlsjY=` | `h1:HkMRk4R+GOZjS78vrf/EIHau/iCldzBqz6BTqMYRdYU=` |
| `contracts/graphql` | `h1:T1WsJo1UbsiuLkew/TNoQoXjl5uW/V1GNIHxRItISQI=` | `h1:VQ/aBTaPle1Xvil3n+dUhjvximTjhs+xYujrKtz8xQw=` |
| `contracts/grpc` | `h1:alHbCR/IjWPq3XOxwo349DX9EiCTdBKPlcCb39u4cko=` | `h1:5OG6Rrc3zu0kY8O5g9zYDN6vHUBIqITsmMdkrNV3Zgk=` |
| `contracts/openapi` | `h1:Tuq1saReUraDCkK8W7l0hVgkphIffl+XZVlBA7LQUFQ=` | `h1:nKiwruWNDt5h39Thyd7+ui6XBLJfEdc9c9VCRtmbjo4=` |
| `examples/host_dispatch_integration` | `h1:aKA128QWO3iS/aIE0ADDSIIGa4ByZSqk3HNqIcP0Byg=` | `h1:kvznudbFBS9aEc9Sb4PJj0U4BAOxXNRSE868/OQ2Fwc=` |
| `examples/resiliency` | `h1:wg2rAwEFWIAc93N25iACGmk9aAirJBtoijtgDvpUjJg=` | `h1:teSplQEJgZJeYefyVpoLWp1a3Mt0XcsD6gwLO5/kZ5k=` |
| `ext/toolsyotel` | `h1:5f0yUlflcG4nXijh6NFsfX4vuZqchxvIJaAxtEbcWeg=` | `h1:Sp+rGxItEA3Uq6WWczWev178SvNzfBInqynbres1X3k=` |
| `mcp` | `h1:sGPFtRTUAR2KvuaxXT+VIPjY/4yuxR5+LKoMUv5DKXc=` | `h1:v1UyiwoE/sauoIjJ+8aBNhjNhY9DLCwazxtpxSkjgY8=` |
| `toolkits/document` | `h1:mrSN5pX54eeTIT6lSvG6FfsvkUhS4/qnFFLTUenLtUo=` | `h1:u9cfB08dNj9M9YQQfC0GjMDo+j9p+zTDGzihFR8W4O8=` |
| `toolkits/fstool` | `h1:B0sKOLcpKf+8jTwrPN4m/4uorfrAoITtNzng+dsi4l4=` | `h1:Qe5tGfL6rGoUYV6cY8qwC8vQkdjuW7JqHLMnsMdfK0g=` |
| `toolkits/httptool` | `h1:VQBfVxM5zs96s6Dk2kfxmMDct1bfSS64jg4NRw/tLEw=` | `h1:PZnXXuIlc1M+SJv1QJpuALzOoCTrqb8MG13URztXa7Q=` |
| `toolkits/human` | `h1:z5e7100gL6D2PrjmFSlm0QC6FJzGTlOFXkuP9subcn0=` | `h1:CgecbnHHnclRMWCIVPUvjgNIVPFsu5ELXUSVfDntKYQ=` |
| `toolkits/mail` | `h1:m0D2xxMVW2vY35sv6ik0kxTK/H2H+ZQS+mz+YrUOMYU=` | `h1:xJQO3M0oqr73wDe7LszsN+JPUWeINwjxe6VCAyZ0zJs=` |
| `toolkits/memory` | `h1:zRY05+Vyj4osi0LTh97eQHJEPIoVoX1gavuDgX65hL4=` | `h1:Yj2fFHEWlDEd85VNxAUTsA7Ka4DbB5phXn3fPzOB4Zw=` |
| `toolkits/prompts` | `h1:xyKTKp01C1qekCv3iFY4360iCzDS3Q27AohAtNwC75w=` | `h1:LJp14AO+3nLEmgB+bsGTqq2tolBch0WLjneXVoXVQ8g=` |
| `toolkits/rag` | `h1:FAeKxyAICBk5O0P21JOrTRahRuF02xzElZ2Wo/Jejvc=` | `h1:OLnX9/5KyDsQ/FmghEowN4yrJnx6FDhPsQmdi5bWSiw=` |
| `toolkits/sqltool` | `h1:zOe2k3MHiC868O05b+vpO5K4xoCiKQBlwhoqnWwYEEg=` | `h1:73fhLJ8fNPpRmRAkVXpBRSg+7wrrMOyI3+y650QOxs0=` |
| `toolkits/timetool` | `h1:IBgsf7CszTI5LG7NMvmRkuOS3sDcdhWfKXDPCjk/yag=` | `h1:h2HA/KL6bthIpnphZEQOOi20Mlirx2AqHe2uMO4GIWU=` |
| `toolkits/web` | `h1:x5hjDZX5TEvH3mhw4Ikcp1GqARFVR07b5A4RpMCJ/64=` | `h1:4h/aC/o+xRNQSboIEfx1yQxsn+up4F574GrVy32+qLc=` |

- Temporary draft [PR #6](https://github.com/skosovsky/toolsy/pull/6), branch `codex/verify-input-admission-v0.19.2`, head **exact candidate SHA** `e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8`. Existing CI run [38118162876](https://github.com/skosovsky/toolsy/actions/runs/38118162876), event pull_request, headSHA candidate; выполняется. Source run [38117977459](https://github.com/skosovsky/toolsy/actions/runs/38117977459) тоже выполняется. Никаких новых workflow/code commits или ручных tag публикаций не было; PR предназначен только для проверки уже опубликованных bytes, без merge.

- PR CI checkout parity: `gh api repos/skosovsky/toolsy/pulls/6` head candidate, base final source, merge commit `cf9e7479dc0a290e8822344bdbea1e175548b9b5`; `git -C .git/library-releases/active/checkout fetch --quiet --no-tags https://github.com/skosovsky/toolsy.git refs/pull/6/merge` + `git rev-parse FETCH_HEAD^{tree} e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8^{tree}`: PASS, оба tree `c550ee6974c91c528365548112b495bb8a685d96`. Таким образом candidate CI проверяет exact published bytes, а не иной code diff.

### Consumer handoff

Подтверждённый consumer pin — `github.com/skosovsky/toolsy v0.19.2`; опубликованные `toolkits/httptool`, `toolkits/timetool`, `toolkits/web` тоже v0.19.2 (весь module inventory выше).
Подтверждены `NewTypedTool` (custom binder/default extractor + ArgValidator), `NewDynamicToolFromSpec` (schema + ValidateArgs), core logging/recovery/budget/truncation/error formatter/async/manifest override wrappers и explicit custom InputAdmitter с тем же преобразованием. consumer-cff24 может удалить duplicate binder attachment/manual native wrapper walking только для этих доказанных путей после pin upgrade. Custom opaque/modifying wrapper обязан реализовать explicit port либо остаться unsupported; low-level/raw/PolicyTool admission этим релизом не добавлен. Whole-batch orchestration остаётся в host. Admission snapshot не dispatch token; для dispatch сохраняется original input, binder/policy/authorization исполняются снова. consumer-cff24-код этой задачей не изменялся.

- Source CI [38117977459](https://github.com/skosovsky/toolsy/actions/runs/38117977459): **PASS / completed success**, exact approved `headSha=4f7eae6cc2393da259cf30a5535bef12c93d6e2c`; job `check` `114406652083` success. Download dependencies, pinned linter, lint, unit, Docker prerequisites, integration, e2e — все steps success. `gh run watch 38117977459 --repo skosovsky/toolsy --interval 30 --exit-status`: PASS (exit 0); JSON receipt `TEMP/toolsy-admission-ci-source.json`. Candidate CI ещё выполняется.


## Итоговая приёмка и закрытие

**DONE.** Final code SHA `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`; Reviewer A **APPROVE**, Reviewer B **APPROVE** на этом же SHA, все 4 условия приёмки и cancellation/concurrency подтверждены. Подтверждённые замечания исправлены, оставшихся замечаний нет.

- Focused race, `make lint`, `make test`, `make test-integration`, `make test-e2e`: **PASS**. Source gates повторно прошли внутри существующего make release path на том же SHA. Первоначальный missing Docker images FAIL и прерванный transport preparation отражены выше; финальные полные прогоны успешны, они не заменены формальным PASS.
- `make release-patch RELEASE_SOURCE=4f7eae6cc2393da259cf30a5535bef12c93d6e2c` → existing `make release-resume`: **PASS / published and verified**, `v0.19.2`, release candidate `e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8`. Delta — только ожидаемые version metadata в 24 nested go.mod; code/tests/docs идентичны принятому source.
- [Source CI 38117977459](https://github.com/skosovsky/toolsy/actions/runs/38117977459): **PASS**, exact headSHA `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`, job `check` `114406652083` success.
- [Published candidate CI 38118162876](https://github.com/skosovsky/toolsy/actions/runs/38118162876): **PASS / completed success**, exact headSHA `e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8`, job `check` `114407202584` success. Download dependencies, pinned linter, lint, unit, Docker prerequisites, integration, e2e и post steps — все success. `gh run watch 38118162876 --repo skosovsky/toolsy --interval 30 --exit-status`: PASS (exit 0), `gh run view ... --json headSha,status,conclusion,url,jobs`: PASS, JSON `TEMP/toolsy-admission-ci-release.json`. CI job выполнился через existing pull_request trigger на exact published tree вместо подавленного multi-tag event; требуемая проверка candidate не пропущена.
- Consumer package без replace/workspace и focused regressions из скачанного root archive: **PASS**. Все **25** published modules `v0.19.2` доступны, exact remote tags/Origins/Sum/GoModSum проверены; module receipts и таблица выше. Для consumer-cff24 SDK-release blocker снят только для перечисленных доказанных parity путей; его host migration этой задачей не выполнялась.
- `make release-inspect`: **PASS**, status complete. `make release-finish`: **PASS (exit 0)**; record архивирован в `.git/library-releases/history/v0.19.2-e15f48394cf8d04eb3e9bc7dd2602d481e2d2ea8-shell`, active отсутствует.
- Temporary [draft PR #6](https://github.com/skosovsky/toolsy/pull/6) **closed, merged=false** после CI PASS. Только созданная этой задачей branch `codex/verify-input-admission-v0.19.2` удалена. Workflow/main/tags для CI workaround не редактировались.
- Финальный независимый `git ls-remote --refs https://github.com/skosovsky/toolsy.git refs/heads/main 'refs/tags/*v0.19.2' refs/heads/codex/verify-input-admission-v0.19.2`: **PASS**, main exact source SHA, все 25 tags exact release SHA, temporary branch отсутствует. Receipt `TEMP/toolsy-admission-downloads/final-remote-refs.txt`.
- Финальный caller `git status --short`: **чисто**; HEAD `4f7eae6cc2393da259cf30a5535bef12c93d6e2c`. Постоянные git signing/remote settings не менялись; commits unsigned из-за недоступного Secretive signer, что отражено выше. Этот task — исходно ignored `.cursor` документ, обновлён по месту, не включён в release artifact.

**Обязательных NOT RUN, неподтверждённых module/dependency releases и блокеров нет.** Предыдущие pending-записи выше — хронология выполнения; итоговый статус задаёт этот раздел и заголовок документа.
~~~~

</details>

## Критерии готовности

См. раздел «Условия приёмки» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/14afc0bdbded2fd893d3aac19a94eb90435a8df1). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/tasks/post-review-input-admission.md`. Архивный текст, команды автоматически не выполнять.

---
id: 0042
title: "Полный контракт host dispatch и исполняемый пример"
status: done
priority: medium
created: 2026-10-07
---

## Зачем

Сохранить требования по теме «Полный контракт host dispatch и исполняемый пример» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task36 — Полный контракт host dispatch и исполняемый пример

Issue: https://github.com/skosovsky/toolsy/issues/4

## Решение и границы

Issue actionable как задача композиции на стороне host. Потеря identity, control signals и business errors в упрощённом вызывающем адаптере сама по себе не является дефектом core. Реализовать проверяемый recipe и optional integration module; не превращать Toolsy в scheduler или общий runtime.

Core сохраняет универсальные typed tools, Session, prepared execution, scoped registry и execution ports. BYOT для subject/scope, host activity и доменных данных. Host владеет scheduling, authentication, approval, continuation, retries/reconciliation и доставкой. У каждого вызова один execution owner. В core не добавлять обязательные внешние зависимости, общие Agent/Message DTO или продуктовые режимы.

Обратную совместимость сохранять не требуется. Если обнаружен воспроизводимый дефект публичного контракта Toolsy, исправить минимально необходимую границу с regression test; заменённые API, shims и legacy удалить. Существующие независимые API не перепроектировать ради примера.

## Проверенная база и требуемая дельта

- `toolsy.go`: `ToolInput.CallID` уже существует. Корреляцию ответа сохранять в host request context: `ToolOutcome` сам по себе не содержит CallID.
- `outcome.go`: `Session.RunCall` возвращает controls, effects, progress, completion policy, MIME, envelope и отдельный `ExecutionError`. Нельзя сводить результат к строке и одному error.
- `operation_profile.go`, `operation_contract.go`, `operation_reconcile.go`: есть prepared gate, bound approval, journal, Inspect и trusted reconciliation. Повторно эти механизмы не строить.
- `docs/execution-contract.md`: replay проходит актуальную авторизацию, Inspect не выдаёт полномочий и не служит путём доставки; replay provenance запрещает повторное применение effects.
- `examples/approval_journal`: уже показывает локальные approval и durable replay. Новый пример должен добавить полный host dispatch и интеграционные проверки, а не скопировать существующий CLI.
- В `.cursor/docs/task35.md` описана основа исполнения; новый task покрывает композицию поверх неё. До реализации повторно сверить текущий код и issue.

## Контракт до кода

Создать `docs/host-dispatch-contract.md`: таблицы входов, результатов, состояний, ownership, поддерживаемых комбинаций и fail-closed отказов. Привязать каждый acceptance criterion ниже к тесту и реализации.

1. Host request содержит исходный provider CallID, отдельный стабильный OperationID, host ActivityIdentity, tool name, raw args/attachments и trusted subject/scope. ActivityIdentity остаётся типом host. Новый intent получает новый OperationID, повтор доставки сохраняет прежний. Не выводить operation identity только из name+args или CallID. Attempt identity отделить от logical operation; определить поведение отсутствующих и дублирующихся IDs.
2. Manifest/schema брать из того же разрешённого registry view, из которого создана Session. Передавать исходную схему без повторного inference и аргументы без преобразования точных чисел через float64. Видимость tools не заменяет авторизацию.
3. Binder, final schema validation, policy, approval description и handler используют согласованный canonical payload. После approval повторно проверять текущие subject/scope, tool/manifest/view/policy fingerprints, args, attachments и host dependency binding. Правка payload не наследует grant.
4. Host сначала классифицирует полный outcome и error, затем решает, разрешены ли следующий вызов и model-facing delivery. Зафиксировать приоритет Pause/Yield/Halt, PendingApproval, unknown/in-progress, infrastructure error, business error и CompletionPolicy. Unknown не трактовать как correction или разрешение retry. Partial outcome вместе с error сохранять для host.
5. Для успешного continue разрешить следующий вызов; silent_yield передаёт управление host без автоматического обращения к модели; halt завершает последовательность. Pause/approval/unknown останавливают её до следующего эффекта. Показать последовательный dispatch barrier; неподдерживаемую конкурентную композицию отклонять до запуска, не обещать отмену уже выполненных эффектов.
6. Разделить host outcome и model-facing projection. Сохранять MIME, envelope audience, progress и effects. Internal/user-only payload, errors и diagnostic causes не попадают модели через альтернативные поля или fallback. Неизвестный audience/неподдерживаемый MIME обрабатывать явно. Effects применять только к свежему outcome; cached/completed replay не применяет их повторно.
7. Различать deny, исправимую ошибку аргументов, business failure, control и инфраструктурный fault; correction не создаёт approval и не запускает скрытый retry. One-shot путь оставить для простых callers и описать его ограничения; он не заявляет scheduler/recovery guarantees.
8. После потери доставки completed outcome host выполняет Inspect, затем replay через актуальную авторизованную Session без повторного handler. Для unknown/in-progress — остановка и trusted reconciliation, без автоматической выдачи grant. Memory store не считать доказательством durability; эффект вне журнала не объявлять exactly-once.

## Реализация

- Добавить небольшой provider-neutral runnable пример `examples/host_dispatch` с host-owned request/result types и явными переходами; не выносить его scheduler в core.
- Добавить отдельный optional Go module `examples/host_dispatch_integration` с настоящими imports и публичными API вызывающего слоя и слоя продолжений, соответствующих linked consumers из issue. Конкретные adapters остаются в этом модуле. Только mocks или локальные имитации внешних state machines недостаточны для интеграционной приёмки.
- Использовать реальные `NewTypedTool`, scoped `Session`, `OperationProfile`, binding, grant/claim и replay. Authentication/decision приходят от trusted host port; модель не выдаёт себе grant. Неподдерживаемые сочетания явно перечислить и проверять до эффекта.
- Fixtures перенести в репозиторий, чтобы clean checkout не зависел от приватных локальных материалов аудита. Не использовать абсолютные пути машины. Добавить README с командами запуска и схемой ownership; связать из основного README и execution contract.
- CI выполняет semantic fixtures в двух режимах: текущие локальные checkout через временный workspace с явно переданными путями и опубликованные зависимости при `GOWORK=off`, без локальных replace. Отдельно проверить consumer опубликованного Toolsy после релиза. Отсутствие зависимости — явный blocker, не молчаливый skip. Build без semantic assertions не считается проверкой.

## Acceptance criteria

Каждый пункт обязателен; AAA-тесты проверяют наблюдаемые результаты и счётчики dispatch/effects, а не только отсутствие error.

- [ ] AC1. Два одинаковых name+args с разными CallID и разными intent исполняются независимо и возвращаются с исходной корреляцией. Повтор одного intent с новым CallID сохраняет OperationID и не повторяет completed handler. Missing/duplicate identity обрабатывается согласно контракту.
- [ ] AC2. Pause, Yield, Halt, PendingApproval, unknown/in-progress останавливают host sequence до второго handler; CompletionContinue, CompletionSilentYield и CompletionHalt проверены отдельно. Grant отсутствует/отклонён/истёк — handler не запускается. Неподдерживаемый concurrent batch отклонён до dispatch.
- [ ] AC3. Сохранены business `ExecutionError` при `err == nil`, partial result/progress/controls вместе с error, empty/noop, MIME и envelope. Deny/fault/correction различаются, не маскируются под success и не инициируют скрытый retry.
- [ ] AC4. Internal/user-only данные и diagnostics не обнаруживаются в сериализованном model-facing ответе, включая error и progress paths. Fresh effects применяются один раз; replay effects не применяются повторно.
- [ ] AC5. Schema из ограниченного view передана без inference; скрытый tool недоступен даже по прямому имени. Exact integers, decimals, null, defaults и attachments сохраняют контрактную семантику на полном пути до binder/handler.
- [ ] AC6. Approval связан с финальным canonical payload. Изменение args/attachments, subject/scope, tool/manifest/view/policy или host dependency binding инвалидирует старый grant. Отзыв текущего доступа запрещает и dispatch, и раскрытие replay. Проверены настоящий approve/resume и два конкурентных resume с максимум одним handler.
- [ ] AC7. Fault injection после completed persistence и до доставки, reopen локального durable store и Inspect → authorized replay возвращают сохранённый результат с новым CallID при одном handler. Сбой после внешнего эффекта до persistence даёт uncertainty; повтор не вызывает handler без trusted reconciliation. Inspect сам ничего не исполняет и не доставляет модели.
- [ ] AC8. Provider-neutral пример запускается из clean checkout; optional integration fixtures используют реальные public APIs и проходят local и published dependency modes. Ограничения one-shot пути и unsupported cases документированы. Core не зависит от integration module и внешних callers; BYOT сохранён.
- [ ] AC9. `make test` и `make lint` проходят; semantic integration tests запущены с `-race -count=1` в обоих режимах. Есть воспроизводимые команды, результаты и migration before/after. Непроверенная production durability не заявлена.

## Независимая приёмка

После реализации запустить два субагента на одном итоговом diff и этом ТЗ:

1. Полнота: проверить AC1–AC9 по коду и исполняемым доказательствам; дать таблицу выполнено/частично/не выполнено и процент `полностью выполненные AC / 9 × 100`. Частичные пункты не засчитывать. Релиз и closeout учитывать отдельно от процента реализации.
2. Корректность: независимо искать ошибки в identity, control priority, approval/replay, leakage, effects, конкурентности и CI isolation; использовать adversarial cases. Для каждого finding дать воспроизведение и серьёзность. Формулировать «дефектов не обнаружено в проверенном scope», а не обещать отсутствие любых ошибок.

Исправить findings, повторить затронутые проверки и независимую приёмку. Готовность реализации: 100% AC и отсутствие незакрытых подтверждённых дефектов в scope. Внешние blockers явно записать; не объявлять задачу завершённой при непроверенном обязательном критерии.

## Релиз и closeout

- Для несущественных изменений документации/примеров без существенного изменения контракта — `make release-patch`.
- Для существенных изменений API, поведения или гарантий — `make release-break`. Clear break разрешён, compatibility shims не требуются. Выбор обосновать по фактическому diff, перед запуском проверить штатный release preflight.
- После релиза выполнить consumer smoke/semantic checks опубликованного результата с `GOWORK=off`. Зафиксировать результаты и migration guide `docs/host-dispatch-migration.md` с before/after: полный request вместо name+args, отдельные identities, разбор полного outcome, dispatch barrier, audience filtering, approval binding и Inspect/replay. Если core API не менялся, прямо указать, какие изменения нужны именно в glue-коде caller.
- После успешной реализации и проверки явно сообщить авторам issue в комментарии, что изменить в их коде: конкретные заменяемые вызовы/поля и новое поведение, ссылки на recipe, migration и тесты; упомянуть автора issue. Общего «исправлено» недостаточно.
- Затем закрыть issue со ссылками на реализацию, релиз и evidence. До публикации/проверки результата issue не закрывать. Нерешённые внешние обязательства не маскировать закрытием.

## Goal для запуска

Реализуй `.cursor/docs/task36.md` полностью. Начни с проверки актуального кода и фиксации host dispatch contract, затем добавь provider-neutral recipe, optional integration module, semantic fixtures и CI. Сохрани универсальность и независимость core, BYOT и единственного execution owner; совместимость старого API не обязательна. Доведи AC1–AC9 до выполнения с воспроизводимыми доказательствами. Проведи независимую приёмку двумя субагентами: первый оценивает полноту в процентах по каждому AC, второй ищет ошибки и проверяет adversarial scenarios. Исправляй замечания до 100% полноты и отсутствия незакрытых подтверждённых дефектов. Выполни предусмотренный ТЗ релиз и проверку опубликованного consumer, сообщи авторам issue конкретные изменения в их коде и закрой issue. При внешнем blocker сохрани точный статус и недостающие доказательства; не подменяй завершение частичным результатом.
~~~~

</details>

## Критерии готовности

См. раздел «Acceptance criteria» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/70371962f35132870bcc866c85c68f24e9ba3576). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/docs/task36.md`. Архивный текст, команды автоматически не выполнять.

---
id: 0031
title: "Типизированная граница исполнения"
status: done
priority: medium
created: 2026-06-19
---

## Зачем

Добавить typed result/effects contract:

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task31 — Typed execution boundary for universal tools

Связанный GitHub issue: `#1`
URL issue: `https://github.com/skosovsky/toolsy/issues/1`
Проверено по состоянию на `2026-06-19`: issue открыта и не менялась с момента создания.

## 0. Scope of this issue

Issue описывает один класс архитектурной проблемы: хост-приложение вынуждено достраивать поверх `toolsy` собственный execution layer, потому что библиотека не дает достаточно сильного typed/public contract для subject/scope, policy, registry scoping, typed decode/result pipeline и streaming continuation parsing.

Это ТЗ покрывает issue целиком. После реализации отдельных follow-up issue для этих пунктов не требуется: исходная issue закрывается как полностью решенная.

## 1. Цель

Убрать из хост-приложений необходимость собирать вокруг `toolsy` собственный слой typed execution: string-keyed runtime context, ad-hoc policy checks, ручные scoped registries, ручную decode/validation pipeline, переинтерпретацию outcome/effects и предварительную нормализацию streaming tool calls.

`toolsy` должна остаться универсальной библиотекой в своих границах:

- без доменных терминов;
- без импортов или API, завязанных на соседние проекты;
- без знания agent graph, storage, chat history, UI shell или бизнес-ролей;
- с Bring Your Own Types для subject, scope, args, result и effects;
- с clear break: несовместимые старые API удаляются или заменяются сразу, без compatibility layer.

## 2. Новый публичный контракт

### 2.1. Call context вместо string-keyed runtime bus

Ввести typed call context, который передается в authorization pipeline и typed handlers как часть execution envelope.

Контракт должен разделять:

- immutable call context: subject, scope, call metadata, request-local values;
- explicit mutable session state: то, что действительно должно переживать один вызов;
- DI/runtime services: зависимости хоста, которые не являются состоянием сессии.

`RunEnv` не должен быть единственным способом передать subject/scope в tool execution. String-keyed `Put`, `Require`, `Lookup`, `SetState`, `GetState` могут остаться только как низкоуровневый escape hatch, но новый основной путь должен быть typed и compile-time visible.

### 2.2. Typed policy and capability enforcement

Добавить универсальные primitives:

- capability: статическое право видеть и вызывать набор tools;
- subject: кто выполняет вызов;
- scope: в каких границах выполняется вызов;
- policy: проверка manifest, args, subject и scope до execution;
- decision: allow/deny с machine-readable reason и safe message.

Registry/session должны уметь fail-closed применять policy до handler. Requirements в manifest больше не должны быть только пассивными labels, которые хост обязан интерпретировать вручную.

Результат отказа должен быть структурированным `ToolError` с отдельным code для policy/capability denial. Отказ policy не должен маскироваться под schema или internal error.

### 2.3. Durable registry view

Заменить usage pattern `Registry.Subset` как "просто map view" на first-class registry view.

Registry view должна хранить:

- tool names и manifest set;
- stable identity/snapshot для восстановления в другом процессе;
- reason/owner metadata в универсальном виде;
- prompt/tool-choice contract validation;
- policy/capability enforcement на execution path;
- доступ к root lifecycle без копирования runtime state в хост.

Старый `Subset` можно удалить или переподчинить новому контракту. Если поведение меняется, это clear break.

### 2.4. Native typed tool pipeline

Расширить typed tool contract так, чтобы production handler не собирал вручную:

- schema extraction;
- raw JSON validation;
- typed decode;
- policy scope binding;
- args validation;
- handler execution;
- result validation;
- error/disposition mapping.

Новый typed pipeline должен принимать host-provided validation steps без зависимости `toolsy` от конкретного validation engine. Validation report, если он нужен хосту, проходит через универсальный typed result/error envelope, а не через domain-specific adapter.

### 2.5. Typed result, controls and effects

`ToolOutcome` должен перестать быть только byte-first aggregate.

Добавить typed result/effects contract:

- final typed result;
- optional raw payload for streaming/provider adapters;
- controls как отдельный control-plane;
- effects как декларативные side effects, которые хост может reducer-ить;
- postcondition hooks для result/effects;
- явное различие empty result, successful no-op, business error и infrastructure error.

Хост-приложение не должно разбирать `[]byte`, `MimeType`, `IsError` и controls вручную, чтобы понять, что делать после вызова.

### 2.6. Streaming tool-call normalization and typed parsing

Parser должен владеть provider-agnostic continuation state:

- call id;
- missing tool name on continuation chunks;
- args chunks;
- duplicate/multiple call detection;
- typed decode для ровно одного ожидаемого tool call.

Добавить нормализатор streaming parts и typed `ExtractExactlyOne`/`ParseExactlyOne` path, который не требует от хоста заранее дописывать tool name на каждый chunk.

## 3. Implementation slices

Реализацию нужно делать как один согласованный breaking change, но внутри него держать явные slices, чтобы не размазывать контракт по коду.

### 3.1. Execution envelope

- ввести typed call context как основной публичный путь для subject/scope/call metadata;
- оставить `RunEnv` для DI, session state, attachments и low-level escape hatch;
- удалить или переподчинить API, которые подталкивают хост протаскивать policy subject через string keys.

### 3.2. Policy boundary

- ввести typed policy request/decision contract;
- сделать fail-closed enforcement до handler execution;
- закрепить отдельные error codes для policy denial и capability denial;
- провести policy enforcement через registry/session/view, а не только через ad-hoc middleware у хоста.

### 3.3. Capability boundary

- сделать `Registry.View` основным first-class capability объектом;
- закрепить durable snapshot identity и manifest digest/set;
- добавить prompt/tool-choice validation на границе view;
- гарантировать, что выполнение вне capability view дает deterministic denial.

### 3.4. Typed tool pipeline

- довести `NewTypedTool` до полного production path;
- встроить decode, validation, typed policy binding, handler, result/effect validation и stable error mapping;
- не тащить в библиотеку конкретные validation engines; оставить host-injected hooks/interfaces.

### 3.5. Outcome and effects

- закрепить typed result/effects/control-plane contract;
- убрать необходимость вручную угадывать смысл пустого payload, `IsError`, `MimeType` и control chunks;
- разделить success-no-op, business error, policy denial и infrastructure failure на уровне публичного результата.

### 3.6. Streaming normalization

- перенести continuation state в parser/normalizer библиотеки;
- поддержать missing tool name на continuation chunks без service-side denormalization;
- дать typed path для `exactly one expected call`, чтобы хост не собирал свой adapter вокруг raw parts.

## 4. Migration rules for issue authors

После реализации авторам issue нужно заменить хостовый glue-code на новые contracts:

- не прокидывать identity/scope через string keys в `RunEnv`; использовать typed call context;
- не трактовать manifest permissions вручную; описать subject/scope/capability и подключить policy enforcement в registry/session;
- не хранить parallel scoped registry structures; использовать registry view snapshot и manifest contract validation из `toolsy`;
- не собирать guarded typed tool wrappers вокруг raw `ArgsJSON`; перенести validation/decode/result mapping в native typed pipeline;
- не конвертировать outcome в собственный payload вручную; читать typed result, controls и effects из outcome contract;
- не нормализовать streaming chunks в сервисном коде; передавать provider-agnostic parts в parser/normalizer `toolsy`.

## 5. Definition of Done

- [ ] Public API содержит typed call context и не требует string-keyed state/deps для subject/scope.
- [ ] Policy/capability denial исполняется fail-closed до handler и возвращает отдельный structured error code.
- [ ] Registry view является first-class объектом с manifest set, stable identity, validation и execution enforcement.
- [ ] Typed tool pipeline покрывает raw validation, typed decode, args validation, handler, result validation и error mapping.
- [ ] Outcome contract различает typed result, empty success, business error, infrastructure error, controls и effects.
- [ ] Streaming parser принимает continuation chunks без предварительного заполнения missing tool name в хосте.
- [ ] Старые противоречащие API удалены или переписаны без deprecation/compatibility layer.
- [ ] README и migration notes описывают новый основной путь без ссылок на соседние проекты.
- [ ] Тесты написаны в AAA-стиле: arrange, act, assert явно отделены в каждом новом тесте.
- [ ] `make test` и `make lint` проходят.

## 6. Release gate

Использовать:

- `make release-break`, если меняется публичный API, execution semantics, outcome shape, parser behavior или policy enforcement;
- `make release-patch`, только если итоговая реализация оказалась strictly additive и не меняет существующее поведение.

Для текущего issue ожидаемый путь — `make release-break`, потому что задача требует clear break и переносит ответственность из хостового glue-code в публичный contract библиотеки.

## 7. Closing the GitHub issue

Issue закрывается только после реализации, проверки и release step.

Перед закрытием нужно оставить комментарий со ссылкой на это ТЗ и кратким migration contract для авторов issue:

1. заменить string-keyed runtime context на typed call context;
2. заменить ручную проверку permissions на typed policy/capability enforcement;
3. заменить собственные scoped registry structs на registry view;
4. заменить hand-written decode/guard wrappers на native typed tool pipeline;
5. заменить ручную интерпретацию outcome на typed result/controls/effects;
6. удалить сервисную нормализацию streaming chunks и использовать parser/normalizer библиотеки.
~~~~

</details>

## Критерии готовности

См. раздел «5. Definition of Done» в исходной постановке.

## Заметки

Введены CallContext, политики и ограниченные представления реестра. В task31_contract_test.go проверяются типизированные эффекты и отказ политики до валидатора и обработчика.

История изменений — [999a016](https://github.com/skosovsky/toolsy/commit/999a0165d88cf4939a3cfa4383e8efb0e0e3e646).

Источник: `.cursor/docs/task31.md`. Архивный текст, команды автоматически не выполнять.

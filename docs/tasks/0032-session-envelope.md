---
id: 0032
title: "Связывание, сессия и конверт результата"
status: done
priority: medium
created: 2026-06-22
---

## Зачем

Сохранить типы при связывании аргументов, работе сессии и передаче результата.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task32 — Typed bind/session/envelope contracts without host workarounds

Связанная GitHub issue: `#2`
URL issue: `https://github.com/skosovsky/toolsy/issues/2`
Проверено по состоянию на `2026-06-22`: issue открыта и находится в исходном состоянии без комментариев и правок.

## 0. Scope of this issue

Issue описывает один класс архитектурных разрывов: хост-приложение вынуждено достраивать вокруг `toolsy` собственные обходные механизмы, чтобы сохранить sanitized args, перевязывать сессию к capability view, валидировать snapshot wire-format, отличать служебные tool payloads от пользовательских текстов и навешивать policy-aware wrappers поверх generic tools.

Это ТЗ покрывает issue целиком. После реализации исходная issue закрывается без дополнительных follow-up issue по этим пунктам.

## 1. Цель

Сделать так, чтобы `toolsy` сама владела критическими execution contracts:

- typed bind boundary между raw args и handler;
- session binding/rebind contract для capability-scoped execution;
- schema-enforced snapshot import boundary;
- typed tool result/error envelope для downstream delivery;
- policy-aware toolkit/tool constructors без локальных execution wrappers.

Библиотека должна остаться в своих границах:

- без доменных сущностей хоста;
- без знания application state machine, UI, storage или бизнес-ролей;
- с Bring Your Own Types для subject, scope, args, state, result и effects;
- с clear break: несовместимые старые API удаляются или заменяются сразу, без compatibility layer.

## 2. Новый публичный контракт

### 2.1. Args binder вместо validate-only raw hook

Validation на raw boundary не должна ограничиваться только `error`.

Нужен typed binder contract, который:

- принимает raw input и execution context;
- валидирует и нормализует payload;
- возвращает typed args для handler;
- возвращает canonical sanitized raw representation, если она нужна ниже по pipeline;
- может нести policy-related metadata, вычисленную на bind stage.

Handler должен получать результат этого bind шага напрямую, без чтения значений из side-channel state внутри call context.

### 2.2. Session binding и rebind как first-class API

Session должна уметь явно владеть привязкой к registry/view/policy boundary.

Нужен контракт, который покрывает:

- identity capability view или эквивалентный stable execution scope;
- export/import checkpoint без внешнего bookkeeping по pointer/view id;
- rebind в другой compatible execution scope;
- fail-closed validation несовместимого state schema или scope mismatch;
- сохранение typed session state без ручной пересборки сессии у хоста.

Хост не должен хранить параллельные поля вида "какой registry/view сейчас соответствует session", чтобы безопасно продолжать выполнение.

### 2.3. Snapshot import со schema-driven null policy

Import snapshot не должен молча трактовать `null` как удаление key, если для этого slot зарегистрирован более строгий контракт.

State schema/codec registry должна уметь задавать:

- required slot;
- nullable/non-nullable slot;
- поведение при explicit `null`;
- decode/validation semantics на import boundary.

Если slot требует non-null value, snapshot import должен завершаться structured error до изменения state.

### 2.4. Typed envelope для result/error delivery

Downstream код не должен распознавать служебные tool payloads по JSON shape sniffing.

Нужен typed envelope contract, который различает:

- success result;
- structured tool error;
- delivery class;
- intended audience;
- optional raw transport payload;
- metadata для safe downstream rendering/filtering.

Строка без envelope semantics должна оставаться обычной строкой. Tool-generated structured payload должен быть machine-readable без эвристик.

### 2.5. Policy-aware constructors для toolkit/generic tools

Generic tool constructors должны уметь собирать production-ready tool без локального wrapper слоя у хоста.

Публичный контракт должен позволять передавать:

- requirements/capabilities;
- args binder;
- policy hooks;
- scope/context hooks;
- execution guardrails;
- result/envelope configuration.

Путь "сначала создать bare tool, потом отдельно оборачивать его policy/sanitization wrapper-ом" не должен оставаться обязательным default для реального agent execution.

## 3. Implementation slices

### 3.1. Bind pipeline

- заменить validate-only raw boundary на typed bind result;
- довести typed bind result до handler без side-channel lookup;
- сохранить возможность host-defined normalization/validation hooks;
- зафиксировать structured error mapping для bind failures.

### 3.2. Session checkpointing

- ввести first-class session binding/checkpoint contract;
- добавить safe rebind API;
- перенести ownership view identity и compatibility checks в библиотеку;
- убрать необходимость rebuild/import dance в host glue-code.

### 3.3. Snapshot schema enforcement

- расширить state schema registry правилами required/non-null/import policy;
- применить эти правила на snapshot import boundary;
- возвращать deterministic structured errors для invalid wire state;
- исключить silent key removal там, где schema этого не допускает.

### 3.4. Delivery envelope

- ввести typed result/error envelope с delivery metadata;
- дать API для downstream inspection без JSON sniffing;
- сохранить transport-agnostic contract;
- отделить human-facing текст от structured tool payload.

### 3.5. Constructor hardening

- расширить toolkit/generic constructors policy-aware параметрами;
- сделать production path доступным без дополнительного wrapper слоя;
- определить, какие старые constructor paths удаляются или переводятся в low-level mode;
- зафиксировать clear-break migration path для existing tool definitions.

## 4. Migration rules for issue authors

После реализации авторам issue нужно обновить свой код следующим образом:

- убрать side-channel передачу sanitized args через call/session state и перейти на typed bind result;
- перестать хранить внешнее bookkeeping соответствия session и capability scope; использовать session binding/rebind contract библиотеки;
- удалить собственный preflight, который вручную проверяет snapshot JSON на недопустимые `null`; полагаться на schema-driven import validation;
- перестать распознавать structured tool payloads по JSON shape; читать typed envelope библиотеки;
- убрать локальные policy/sanitization wrappers вокруг generic tools и собирать инструменты через новые policy-aware constructors.

## 5. Definition of Done

- [ ] Public API содержит typed bind contract, который передает handler canonical validated args без side-channel lookup.
- [ ] Session поддерживает explicit binding/checkpoint/rebind contract с fail-closed compatibility validation.
- [ ] Snapshot import применяет schema-driven required/non-null rules и возвращает structured errors для invalid state.
- [ ] Result/error delivery использует typed envelope вместо JSON shape sniffing.
- [ ] Generic/toolkit constructors поддерживают policy-aware production path без обязательного host wrapper layer.
- [ ] Противоречащие старые API удалены, упрощены или переведены в low-level mode без compatibility shim.
- [ ] README и migration notes описывают новый основной путь в терминах `toolsy`, без внешних library names.
- [ ] Тесты написаны в AAA-стиле: arrange, act, assert явно отделены в каждом новом тесте.
- [ ] `make test` и `make lint` проходят.

## 6. Release gate

Для этого issue использовать `make release-break`.

Причина: меняются публичные execution contracts для bind/session/snapshot/envelope/constructors, и задача прямо разрешает clear break вместо сохранения обратной совместимости.

`make release-patch` здесь не подходит, если только реализация внезапно не окажется строго внутренней и без изменения публичного поведения, что для данного scope противоречит сути issue.

## 7. Closing the GitHub issue

Issue закрывается только после реализации, проверки и release step.

При закрытии нужно явно зафиксировать:

1. что это ТЗ реализовано полностью;
2. что исходная issue закрывается без дополнительных follow-up по этим пунктам;
3. какие migration changes должны внести авторы issue:
   - перейти на typed bind result;
   - перейти на session binding/rebind contract;
   - удалить локальный snapshot null preflight;
   - перейти на typed result/error envelope;
   - удалить локальные policy wrappers вокруг generic tools.
~~~~

</details>

## Критерии готовности

См. раздел «5. Definition of Done» в исходной постановке.

## Заметки

Добавлены привязка аргументов, совместимость сессии и конверт ответа. См. typed_tool.go, session_binding.go, envelope.go и проверки Rebind, null и обязательных полей в task32_contract_test.go.

История изменений — [040dc10](https://github.com/skosovsky/toolsy/commit/040dc10f4763e17a0b0493591d3773f0ba09bb9b).

Источник: `.cursor/docs/task32.md`. Архивный текст, команды автоматически не выполнять.

---
id: 0039
title: "Достоверные гарантии исполнения sandbox адаптеров"
status: done
priority: high
created: 2026-10-06
---

## Зачем

Сохранить требования по теме «Достоверные гарантии исполнения sandbox адаптеров» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task39 Достоверные гарантии исполнения sandbox адаптеров

Приоритет: P1. Статус: complete — commit `43089fb`. Общие правила: [README](README.md).

## Цель

У каждого существующего sandbox backend должны быть точные и проверяемые гарантии отмены, resource policy, filesystem access, cleanup и результата. Ошибка инфраструктуры не может выглядеть как успешное исполнение. Сохранить небольшой one-shot Sandbox contract и backend-specific configuration.

## Основания в коде

- `adapters/sandbox/docker/docker.go`: default network enabled/memory unlimited; `Run` передаёт `collectContainerLogs` error в `FinalizeOrInterrupt` с `exitOK=true`.
- `internal/sandboxfs/run_result.go:FinishRun`: при `exitOK` обычный runErr игнорируется, поскольку ожидается process exit, а не collection failure.
- `adapters/sandbox/wazero/wazero.go`: `WithCloseOnContextDone(true)` применяется только при nil RuntimeConfig; пользовательский config заменяет его полностью.
- `adapters/sandbox/starlark/starlark.go`: context cancellation и capped stdout есть, instruction/memory budgets не заданы.
- `adapters/sandbox/e2b/e2b.go`: fast path при уже нормализованном script name обходит часть проверки Runtime.Command.
- `adapters/sandbox/host/host.go`: нет изоляции, наследуется process environment; это documented capability, не автоматически defect.
- `textprocessor/reader.go:ReaderWithContext`: проверяет ctx между Read, но комментарий обещает mid-read cancellation.
- `internal/sandboxfs/finalize_test.go`: timeout test полагается на Sleep(2ms) для timeout 1ms; flake воспроизведён повторными запусками.
- `adapters/execution/filejournal`: уже реализованы local durability/fencing; сохранить, не заменять новым sandbox journal.

## Контракт и объём изменений

1. Явно разделить process exit, transport/setup failure, output collection failure, output limit и context interruption. Заменить неоднозначные bool-параметры helpers, если это проще корректного применения. Nonzero guest exit остаётся обычным RunResult по contract; потеря логов — явная infrastructure/incomplete-result ошибка.
2. Docker: определить backend-specific безопасный профиль для недоверенного кода: network policy, memory/CPU/PID bounds, privileges/user и workspace/output limits, которые backend реально исполняет. Host выбирает конкретные значения; default/mandatory config не должен молча выдавать unrestricted режим за ограниченный. Если backend не поддерживает выбранную обязательную guarantee — construction/run отказывает. Учитывать работу поддерживаемых runtime images; не обещать hard disk quota без механизма enforcement.
3. Wazero: cancellation сохраняется при custom RuntimeConfig. Memory budget явный и проверяемый. Host config не выключает базовый инвариант незаметно. Compilation cache допустим только с доказанной пользой benchmark, не как отдельный lifecycle framework.
4. Starlark: bounded execution steps и context cancellation; явно документировать отсутствие hard memory isolation in-process. Не обещать memory cap, если runtime не предоставляет enforceable механизм. Для недоверенного кода с hard memory requirement host выбирает другой backend.
5. E2B: единая validation Runtime.Command для всех constructor paths, включая нормализованный script name. Проверять соответствие entrypoint и правила wrappers согласно выбранному contract. Client остаётся BYO; adapter не гарантирует свойства remote infrastructure без подтверждённой capability.
6. Host: явно доверенный non-isolated режим. Environment inheritance должно быть явным host решением; поддержать ограниченный env без секретов родительского процесса. Не пытаться изобразить container isolation проверками путей.
7. Shared helpers: сохранить traversal/collision/reserved-path checks и bounded stdout/stderr. ReaderWithContext честно описывает cooperative cancellation; transport adapters закрывают owned bodies/процессы или ставят deadlines. Не запускать goroutine на каждый blocked Read, которая не может завершиться.
8. Cleanup выполняется bounded context и не исчезает при cancellation caller. Не сообщать successful cleanup, если backend его не подтвердил; не подменять primary outcome вторичной cleanup error. Форму диагностик определить в контракте.

## Приёмка и AAA сценарии

- [x] Container completed + failing ContainerLogs/malformed demux/log timeout → Run → явная collection failure, не success с пустым stdout.
- [x] Guest nonzero exit + корректные logs → Run → documented exit result; distinction от infra error сохраняется.
- [x] Custom Wazero memory config + бесконечный guest loop → cancel → bounded termination. Тест subprocess/deadline не оставляет зависший suite.
- [x] Docker policy → create request и live conformance, если backend доступен → фактические restrictions соответствуют advertised guarantees; mock assertions не объявляются доказательством isolation.
- [x] Starlark infinite computation → step/context limit → bounded failure; memory limitation явно указана в capability documentation.
- [x] E2B normalized/non-normalized entrypoint + invalid command → construction → одинаковый early rejection; valid command positive control проходит.
- [x] Host restricted env + secret в parent env → guest → secret отсутствует; explicit inheritance работает только при выбранной host option.
- [x] Blocking owned reader + cancel → transport → body закрыт/операция завершена без goroutine leak; generic reader не обещает неподдерживаемого.
- [x] Timeout-over-overflow test ждёт фактическую отмену; многократный запуск и race стабильны без Sleep как барьера.
- [x] Failure after effect + operation profile/filejournal → retry → unknown/reconciliation, не blind dispatch.

## Clear break и границы

Можно заменить helpers, options и defaults, удалить legacy permissive config. Не добавлять общий infrastructure control plane, container scheduler, persistent workspace, language runtime, credential store или agent loop. Backend-specific knobs остаются в adapters; core получает только минимальную общую семантику результата/ошибки.

Tests/lint: `exectool`, `internal/sandboxfs`, `textprocessor`, все пять adapters, affected filejournal integration. Отчёт явно разделяет unit/mock, local runtime и live Docker/E2B проверки. README содержит capability matrix без неподтверждённых isolation claims.

## Приёмка

Полнота: 100% (21/21). Корректность: принята, незакрытых ошибок нет. Все24 модуля tests/race/lint PASS; live Docker и реальные WASI fixtures PASS. Отчёты: `reviews/task39/`.
~~~~

</details>

## Критерии готовности

См. раздел «Приёмка и AAA сценарии» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/43089fb3687fbbf174023308fb1a730ef3fdc12f). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/task/task39.md`. Архивный текст, команды автоматически не выполнять.

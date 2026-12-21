# Toolsy — карта проекта

- [Быстрый старт](../README.md), [команды](../AGENTS.md), [архитектура](architecture.md), [профили проверок](verification.md).
- [Решения](decisions/0001-module-checks.md), [ранний ADR Task28](adr/adr-task28-hardening.md). Следующий ADR оформляйте в `docs/decisions/NNNN-name.md` с контекстом, решением и последствиями.
- [Задачи](tasks/), [аудит окружения](ai-native-audit.md), [порядок выпуска](release/runbook.md), [изменения v0.22.1](releases/v0.22.1/NOTICE.md), [изменения v0.22.0](releases/v0.22.0/NOTICE.md).

## Как вести задачу

Создайте один файл `docs/tasks/NNNN-short-name.md`. Проверьте свободный номер в ветке, используйте латинские буквы, цифры и дефис. Пример начала файла:

```markdown
---
id: 0069
title: Проверка примера калькулятора
status: todo
priority: medium
created: 2026-12-21
---

## Зачем
Какую проблему наблюдает пользователь.

## Что сделать
Границы изменения и затронутые контракты.

## Критерии готовности
Команды и ожидаемые результаты.

## Заметки
Доказательства, препятствия и ссылка на коммит.
```

Допустимые статусы — `todo`, `in-progress`, `blocked`, `done`. Приоритеты — `high`, `medium`, `low`. Перед началом смените статус на in-progress. При блокировке укажите недостающее решение или ресурс. После проверки укажите done и ссылку на коммит реализации.

## Исторические материалы

- 0001–0035 — ранние постановки. 0036–0040 — аудит адаптеров. Другой Task36 про host dispatch получил номер 0042. 0041 и 0043–0051 охватывают последующие исправления, MCP и производительность. 0052 объединяет план v0.21.0 и карту покрытия, 0053–0068 соответствуют этапам 00–15.
- Это архив постановок. Команды внутри раскрываемых блоков относятся к прежним версиям. До возобновления задачи сверяйте требования с текущим контрактом. Актуальный статус указан в YAML. Чек-листы и статусы внутри исходной постановки отражают момент её написания. Для 67 задач со статусом `done` указаны коммиты реализации. Часть этих API с тех пор изменилась. В работе остаётся [0043](tasks/0043-issue-seven.md) (`todo`) — проверка опубликованной версии MCP у внешнего потребителя. Дата взята из метаданных локального файла, приоритет по умолчанию medium.
- Архивные пути workspace и TEMP, а также псевдонимы внешних потребителей сохранены для контекста. Они не нужны для сборки. Сырые локальные журналы в репозиторий не переносились.
- Материалы task35, task41 и migration-* описывают переходы. Ранние описания собственного MCP-клиента заменены [интеграцией Go SDK](migration-mcp-sdk.md). [Эксперименты MCP](mcp-experiments/README.md) и [замеры памяти](performance-memory/) включают дубли входных данных для сравнения ревизий. Не используйте их как текущую инструкцию.

## Current API and integration reference

Use the contracts below and the [v0.21.0 migration notice](releases/v0.21.0/NOTICE.md).
[Task41 migration](migration-task41.md) records an earlier transition.

| Area | Current reference |
| --- | --- |
| Execution, prepared dispatch, cache, operation recovery | [Execution contract](execution-contract.md) |
| Successful output, effects, controls, delivery, failure phase | [Result contract](result-contract.md), [control contract](control-contract.md) |
| Required host policy/budget gates | [Policy gates](policy-gates.md) |
| Generator types, presence, flat subset, rollback, stream/async | [Generator contract](generator-contract.md) |
| Public execution entry-point boundaries | [API contract map](public-api-contracts.md) |
| Source task41 documentation checklist | [Seven-item evidence audit](task41-documentation-checklist.md) |
| Sandbox deadlines and host policy | [Deadline/capability reference](sandbox-deadlines.md) |
| Sandbox outcomes, cleanup and capability limits | [Result/cleanup contract](sandbox-result-contract.md), [backend matrix](../adapters/sandbox/README.md) |
| Remote bridge extension and task references | [Remote bridge contract](remote-bridge-contract.md), [agents module](../agents/README.md) |
| MCP SDK import/export and ownership | [MCP module](../mcp/README.md), [migration](migration-mcp-sdk.md), [coverage](mcp-sdk-integration-design.md) |
| Schema adapters | [Contracts modules](../contracts/README.md) |
| Toolkit input/output limits and ownership | [Toolkit index](../toolkits/README.md) |
| Host recipes | [Runnable examples](../examples/README.md) |
| Upgrade from v0.20.9 | [v0.21.0 migration checklist](releases/v0.21.0/NOTICE.md) |

## Installation and module alignment

The checkout requires Go 1.27.5 or later. Rebuild applications, workers
and `toolsy-gen` together. Read the [v0.21.0 migration checklist](releases/v0.21.0/NOTICE.md)
before enabling the new binaries.

Core does not import optional adapters/toolkits or
harness packages. Add only modules used by the host. For a chosen published release,
replace every `vX.Y.Z` placeholder with that same verified release version:

```sh
go get github.com/skosovsky/toolsy@vX.Y.Z
go get github.com/skosovsky/toolsy/toolkits/httptool@vX.Y.Z
go install github.com/skosovsky/toolsy/cmd/toolsy-gen@vX.Y.Z
```

Do not interpret `v0.0.0` plus local replaces in source manifests as a published
installation version. The checkout has 27 modules. The root `go.work` connects
25 modules, including both host examples. The independent MCP consumer
and SDK characterization fixtures under `mcp/testdata` stay outside it. Consumers should verify their module graph with
`GOWORK=off go list -m all` and tests so a workspace cannot conceal an incompatible
installed graph. Root `go test ./...` does not include nested modules; `make test`
and `make lint` visit every module.

Release tooling selects aligned module versions and verifies the rewritten
artifact/consumer graph with GOWORK=off before any explicit-ref publication. This
task verifies disposable repositories/local remotes only and publishes nothing.
The source checkout contains no assertion that the task41 APIs have been published.

## Source module map

Core and optional source modules are listed below. Choose the version-aligned
module paths in your consumer; README installation commands without a version do
not define a compatible release train. The two examples and two MCP fixtures exercise
consumer builds. Applications do not need to install them.

| Checkout path | Module path | Reference |
| --- | --- | --- |
| `.` | `github.com/skosovsky/toolsy` | [Reference](../README.md) |
| `./adapters/sandbox/docker` | `github.com/skosovsky/toolsy/adapters/sandbox/docker` | [Reference](../adapters/sandbox/docker/README.md) |
| `./adapters/sandbox/e2b` | `github.com/skosovsky/toolsy/adapters/sandbox/e2b` | [Reference](../adapters/sandbox/e2b/README.md) |
| `./adapters/sandbox/host` | `github.com/skosovsky/toolsy/adapters/sandbox/host` | [Reference](../adapters/sandbox/host/README.md) |
| `./adapters/sandbox/starlark` | `github.com/skosovsky/toolsy/adapters/sandbox/starlark` | [Reference](../adapters/sandbox/starlark/README.md) |
| `./adapters/sandbox/wazero` | `github.com/skosovsky/toolsy/adapters/sandbox/wazero` | [Reference](../adapters/sandbox/wazero/README.md) |
| `./agents` | `github.com/skosovsky/toolsy/agents` | [Reference](../agents/README.md) |
| `./contracts/graphql` | `github.com/skosovsky/toolsy/contracts/graphql` | [Reference](../contracts/graphql/README.md) |
| `./contracts/grpc` | `github.com/skosovsky/toolsy/contracts/grpc` | [Reference](../contracts/grpc/README.md) |
| `./contracts/openapi` | `github.com/skosovsky/toolsy/contracts/openapi` | [Reference](../contracts/openapi/README.md) |
| `./examples/host_dispatch_integration` | `github.com/skosovsky/toolsy/examples/host_dispatch_integration` | [Reference](../examples/host_dispatch_integration/README.md) |
| `./examples/resiliency` | `github.com/skosovsky/toolsy/examples/resiliency` | [Reference](../examples/resiliency/go.mod) |
| `./ext/toolsyotel` | `github.com/skosovsky/toolsy/ext/toolsyotel` | [Reference](../ext/toolsyotel/README.md) |
| `./mcp` | `github.com/skosovsky/toolsy/mcp` | [Reference](../mcp/README.md) |
| `./mcp/testdata/consumer` | `github.com/skosovsky/toolsy/mcp/testdata/consumer` | [Reference](../mcp/testdata/consumer/go.mod) |
| `./mcp/testdata/sdkcheck` | `github.com/skosovsky/toolsy/mcp/testdata/sdkcheck` | [Reference](../mcp/testdata/sdkcheck/go.mod) |
| `./toolkits/document` | `github.com/skosovsky/toolsy/toolkits/document` | [Reference](../toolkits/document/README.md) |
| `./toolkits/fstool` | `github.com/skosovsky/toolsy/toolkits/fstool` | [Reference](../toolkits/fstool/README.md) |
| `./toolkits/httptool` | `github.com/skosovsky/toolsy/toolkits/httptool` | [Reference](../toolkits/httptool/README.md) |
| `./toolkits/human` | `github.com/skosovsky/toolsy/toolkits/human` | [Reference](../toolkits/human/README.md) |
| `./toolkits/mail` | `github.com/skosovsky/toolsy/toolkits/mail` | [Reference](../toolkits/mail/README.md) |
| `./toolkits/memory` | `github.com/skosovsky/toolsy/toolkits/memory` | [Reference](../toolkits/memory/README.md) |
| `./toolkits/prompts` | `github.com/skosovsky/toolsy/toolkits/prompts` | [Reference](../toolkits/prompts/README.md) |
| `./toolkits/rag` | `github.com/skosovsky/toolsy/toolkits/rag` | [Reference](../toolkits/rag/README.md) |
| `./toolkits/sqltool` | `github.com/skosovsky/toolsy/toolkits/sqltool` | [Reference](../toolkits/sqltool/README.md) |
| `./toolkits/timetool` | `github.com/skosovsky/toolsy/toolkits/timetool` | [Reference](../toolkits/timetool/README.md) |
| `./toolkits/web` | `github.com/skosovsky/toolsy/toolkits/web` | [Reference](../toolkits/web/README.md) |

Repository operations: [verification](verification.md), [release runbook](release/runbook.md).

- [MCP SDK auth composition contract](mcp-sdk-auth-contract.md) — SDK OAuth/bearer owners, identity lifecycle and PKG-01–PKG-08.

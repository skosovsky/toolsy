# История проектирования Toolsy

Актуальные контракты собраны в [карте документации](../README.md). Здесь сохранены ранние предложения и результаты проверок на конкретных ревизиях. Примеры из черновиков могут не собираться с текущей версией.

## Как найти исходную задачу

В [каталоге задач](../tasks/) откройте раздел «Исходная постановка и порядок работы». Пути с префиксом `.cursor/` внутри архивного текста указывают на прежнее расположение файлов. Для запуска проверок используйте [актуальные команды](../verification.md).

| Материалы | Где искать |
| --- | --- |
| Задачи 1–35 | [0001](../tasks/0001-registry.md)–[0035](../tasks/0035-execution-contracts.md) |
| Аудит v0.17.0 и последующие исправления | [0036](../tasks/0036-result-semantics.md)–[0041](../tasks/0041-review-remediation.md) |
| Второй файл с именем `task36.md` из каталога `docs` | [0042. Host dispatch](../tasks/0042-host-dispatch.md) |
| MCP, проверка входа и производительность | [0043](../tasks/0043-issue-seven.md)–[0048](../tasks/0048-policy-memory.md) |
| Планы исправлений | [0049](../tasks/0049-grpc-lint.md)–[0051](../tasks/0051-review-corrections.md) |
| Переход на v0.21.0 | [0052. Цель и покрытие](../tasks/0052-release-021.md), этапы [0053](../tasks/0053-release-contract.md)–[0068](../tasks/0068-notice-and-acceptance.md) |

## Ранние проекты

- [Протокол агентов](agents.md) описывает делегирование и обмен событиями.
- [Трансляторы](contracts.md) показывают, как подключать внешние контракты.
- [Наборы инструментов](toolkits.md) содержат исходные требования к модулям.
- [Chunk и пакетное исполнение](chunks.md) описывает вариант потоковой выдачи.

Заметка по MCP относилась к официальному Go SDK v1.8.0. Решения и ограничения сохранены в [плане миграции](../migration-mcp-sdk.md) и [описании интеграции](../mcp-sdk-integration-design.md). Для новой разработки используйте [руководство модуля](../../mcp/README.md).

## Проверки к v0.17.0

Для каждой из пяти задач один рецензент подтвердил выполнение всех обязательных требований, второй закрыл проверку корректности без открытых замечаний.

| Задача | Реализация |
| --- | --- |
| [0036. Результаты](../tasks/0036-result-semantics.md) | [0b844fb](https://github.com/skosovsky/toolsy/commit/0b844fb) |
| [0037. Адаптеры](../tasks/0037-api-contracts.md) | [9994082](https://github.com/skosovsky/toolsy/commit/9994082) |
| [0038. Ограничения инструментов](../tasks/0038-toolkit-limits.md) | [2daf0b7](https://github.com/skosovsky/toolsy/commit/2daf0b7) |
| [0039. Изоляция](../tasks/0039-sandbox-guarantees.md) | [43089fb](https://github.com/skosovsky/toolsy/commit/43089fb) |
| [0040. Удалённые вызовы](../tasks/0040-remote-boundaries.md) | [5808500](https://github.com/skosovsky/toolsy/commit/5808500) |

После 0040 все 24 модуля прошли линтер и `go test -race -count=1 ./...` (48 успешных запусков).
Проверяли три образа Docker, ограничения вывода, WASI, Host и Starlark. Для E2B использовали имитацию клиента, для агентов и MCP — локальный HTTP и фикстуры. Совместимость с удалёнными сервисами этот прогон не подтверждает.
Все 24 тега [v0.17.0](https://github.com/skosovsky/toolsy/tree/v0.17.0) указывают на `08175ee`.

## Приёмка v0.21.0

[Отчёт](../releases/v0.21.0/acceptance.md) связывает задачи 0053–0068 с проверенными коммитами, результатами ревью, зависимостями и замерами.

Часть разовых проверок теперь можно повторить в дереве исходников.

- В [тестах области видимости](../../registry_scope_test.go) см. TestDecisionWireValues и TestDenialByCodeUnderWrapper.
- В [тестах диспетчера](../../examples/host_dispatch/recipe/dispatch_test.go) TestAC1FinalInput проверяет итоговый JSON перед вызовом.

## Отложенные изменения IDE

Основная часть патча GoLand уже вошла в [e0d9f2c](https://github.com/skosovsky/toolsy/commit/e0d9f2c).
Запрет ссылок верхнего уровня проверяет [TestGenerateSchema_NoTopLevelRefOrDefs](../../schema_test.go).
Проверка пустой ошибки восстановлена в [0070](../tasks/0070-history.md) и закреплена в [TestWrapJSONParseErrorPreservesNil](../../errors_test.go).

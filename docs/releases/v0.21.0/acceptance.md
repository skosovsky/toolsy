# Приёмка v0.21.0 · 19 декабря 2026

Выпуск [v0.21.0](https://github.com/skosovsky/toolsy/tree/v0.21.0) собран из `7c4bdb0`.
Все 27 тегов указывают на `8980c53`. [Инструкция перехода](NOTICE.md) описывает действия потребителя.

Здесь собраны результаты исходной приёмки. Номера итераций позволяют отличить окончательные
решения от промежуточных. Указаны доли принятых требований у двух независимых рецензентов.
Во всех итоговых парах отчётов осталось ноль открытых ошибок. Шаги 05 и 07 приняли на одной ревизии.

| Задача | Этап | Итерация | Проверенный коммит | A | B |
| --- | --- | ---: | --- | ---: | ---: |
| [0053](../../tasks/0053-release-contract.md) | release-contract | 11 | [`8fefc102`](https://github.com/skosovsky/toolsy/commit/8fefc102db0315d0ea1f718e64e10ab86cc7ff86) | 10/10 | 10/10 |
| [0054](../../tasks/0054-module-graph.md) | module-graph | 4 | [`4186d9d8`](https://github.com/skosovsky/toolsy/commit/4186d9d89ff95ee6fa633313de321acc46708e85) | 10/10 | 10/10 |
| [0055](../../tasks/0055-scope.md) | scope | 15 | [`2aa9227e`](https://github.com/skosovsky/toolsy/commit/2aa9227e5ef8222231e24641959fe1758b107402) | 7/7 | 7/7 |
| [0056](../../tasks/0056-prepared-input.md) | prepared-input | 10 | [`b6054b30`](https://github.com/skosovsky/toolsy/commit/b6054b3059c3601aadc57ea751bc84841a465fb2) | 8/8 | 8/8 |
| [0057](../../tasks/0057-state-transition.md) | state-transition | 2 | [`d2cf119c`](https://github.com/skosovsky/toolsy/commit/d2cf119c3e63068ee149465e2ec47662786ec0e8) | 10/10 | 10/10 |
| [0058](../../tasks/0058-mcp-outcomes.md) | mcp-outcomes | 8 | [`79d8e7aa`](https://github.com/skosovsky/toolsy/commit/79d8e7aa1419ec23d655784eb8b290c38a35a205) | 6/6 | 6/6 |
| [0059](../../tasks/0059-mcp-sdk.md) | mcp-sdk | 2 | [`957040d8`](https://github.com/skosovsky/toolsy/commit/957040d8c77f1980c2f7ea69fdd4eefa03de81df) | 8/8 | 8/8 |
| [0060](../../tasks/0060-mcp-routing.md) | mcp-routing | 3 | [`79d8e7aa`](https://github.com/skosovsky/toolsy/commit/79d8e7aa1419ec23d655784eb8b290c38a35a205) | 6/6 | 6/6 |
| [0061](../../tasks/0061-mcp-annotations.md) | mcp-annotations | 1 | [`d8060f49`](https://github.com/skosovsky/toolsy/commit/d8060f4958eb9b21650b717671501516285e6a8e) | 6/6 | 6/6 |
| [0062](../../tasks/0062-contracts-toolkits.md) | contracts-toolkits | 11 | [`dbee86eb`](https://github.com/skosovsky/toolsy/commit/dbee86ebdd8c0424ef30cda9f5505092bc9dc9de) | 10/10 | 10/10 |
| [0063](../../tasks/0063-sandboxes.md) | sandboxes | 9 | [`f3938a3a`](https://github.com/skosovsky/toolsy/commit/f3938a3a4e014f9d4a723e08a3b4ebaf08e4a035) | 7/7 | 7/7 |
| [0064](../../tasks/0064-observability.md) | observability | 5 | [`2b090ea7`](https://github.com/skosovsky/toolsy/commit/2b090ea731144f0710888e21a4033dc18bf89936) | 7/7 | 7/7 |
| [0065](../../tasks/0065-catalog-selection.md) | catalog-selection | 4 | [`4c52b8de`](https://github.com/skosovsky/toolsy/commit/4c52b8def5870d754fd731299994e2fa06ed2e3f) | 8/8 | 8/8 |
| [0066](../../tasks/0066-adapter-experiments.md) | adapter-experiments | 2 | [`3481203f`](https://github.com/skosovsky/toolsy/commit/3481203fdc92079fabdc1cafef689fda14e4e825) | 7/7 | 7/7 |
| [0067](../../tasks/0067-integration-evidence.md) | integration-evidence | 4 | [`2fbe2bac`](https://github.com/skosovsky/toolsy/commit/2fbe2bac5e670f67a9c3a15e107ba9f4322c5dbc) | 9/9 | 9/9 |
| [0068](../../tasks/0068-notice-and-acceptance.md) | notice-and-acceptance | 6 | [`7c4bdb09`](https://github.com/skosovsky/toolsy/commit/7c4bdb09277131b6a3af92c2922742613c6bdd41) | 7/7 | 7/7 |

## Проверки исходников и упаковки

На каждом снимке прошли все десять целей Make для 27 модулей с Go 1.27.5 и GOWORK=off.
В обычном прогоне выполнилось 1 729 тестов, в интеграционном 13, в E2E 28.
При измерении покрытия повторились те же 1 729 тестов. Три пропуска относятся к диагностике
памяти и двум точкам входа дочерних процессов журнала. В профиле live не было тестов.
Прошли три цели фаззинга и 19 бенчмарков.

При подготовке один раз упал TestE2EReleaseUnknownRequiresSuccessfulInspection с сообщением
`no active shell release`. Три повтора и обе итоговые проверки прошли. Причину не установили.

[Реестр зависимостей](ledger.tsv) содержит 792 пары с учётом добавлений и удалений.
Поля owner и test — номера этапов и обозначения исторических проверок.
[Сверка следующих major-путей](major.tsv) содержит 163 результата на дату аудита.
Для выбора версий сегодня повторите проверку. В восьми комбинациях будущих версий
совместимость на момент выпуска оставалась неподтверждённой.

## Стоимость исполнения

Медианы BenchmarkPerformanceProfiles для v0.20.9 → исходники этапа 14 на Apple M1 Max,
darwin/arm64, Go 1.27.5. Три прогона с `-cpu=2 -benchtime=200ms -benchmem`.
Для empty использовали пустую структуру и `{}`, для value — поле Value типа int и
`{"value":42}` через Go overlay. Проценты отражают разброс между двумя медианами.
По трём прогонам нельзя судить о статистической значимости разницы.

| Вход | Путь | нс/операцию | Б/операцию | Аллокаций/операцию |
| --- | --- | ---: | ---: | ---: |
| empty | cache-miss | 11194 → 11609 (+3.7%) | 10247 → 11116 (+8.5%) | 140 → 145 (+3.6%) |
| empty | cache-hit | 20729 → 14116 (-31.9%) | 12178 → 13160 (+8.1%) | 142 → 148 (+4.2%) |
| empty | operation-fresh | 12421 → 13622 (+9.7%) | 10132 → 11035 (+8.9%) | 149 → 155 (+4.0%) |
| empty | operation-replay | 13735 → 13331 (-2.9%) | 11716 → 12726 (+8.6%) | 148 → 155 (+4.7%) |
| value | cache-miss | 15377 → 15275 (-0.7%) | 13281 → 14135 (+6.4%) | 179 → 185 (+3.4%) |
| value | cache-hit | 17112 → 17558 (+2.6%) | 15166 → 16147 (+6.5%) | 181 → 188 (+3.9%) |
| value | operation-fresh | 15069 → 17678 (+17.3%) | 12428 → 13317 (+7.2%) | 182 → 189 (+3.8%) |
| value | operation-replay | 15853 → 17192 (+8.4%) | 13973 → 15017 (+7.5%) | 181 → 189 (+4.4%) |

## Покрытие исходного аудита

Номера строк относятся к исходному COVERAGE.md в [постановке 0052](../../tasks/0052-release-021.md).
В таблице есть проверки из внешних стендов. Их имена оставлены для сопоставления с результатами
аудита. Наличие сценария в таблице не гарантирует наличие одноимённого теста в текущем модуле.

| Строка | Задачи | Проверка | Наблюдение в v0.21.0 |
| ---: | --- | --- | --- |
| 7 | [0054](../../tasks/0054-module-graph.md), [0068](../../tasks/0068-notice-and-acceptance.md) | cmp, git ls-remote, make modules | 224+19 Go-файлов, статус и 98 посторонних файлов учтены отдельно, SDK и CHANGELOG согласованы |
| 8 | [0055](../../tasks/0055-scope.md) | TestExplicitViewScope | Ноль доступных действий при пустом выборе |
| 9 | [0055](../../tasks/0055-scope.md), [0057](../../tasks/0057-state-transition.md) | TestEmptyViewCheckpoint, TestFrozenTransfer | Пустой набор восстановлен, старый null только при подтверждённом переносе |
| 10 | [0055](../../tasks/0055-scope.md) | TestViewAuthorityAndSessionBudget | Проверены отдельные ограничения полномочий и бюджета |
| 11 | [0056](../../tasks/0056-prepared-input.md) | TestFinalArgs, TestFinalCustomBoundary, TestFinalInputFailureStages | Проверка после middleware, изменение и неподтверждённые обёртки отвергнуты |
| 12 | [0054](../../tasks/0054-module-graph.md), [0056](../../tasks/0056-prepared-input.md) | TestTwoOrdinaryBYOTConsumersShareOneTool, readme | Две модели, точный int64, 22.5, схема и минимальный граф проверены |
| 13 | [0056](../../tasks/0056-prepared-input.md), [0057](../../tasks/0057-state-transition.md) | TestAuditApproval, TestFinalInputCache | Подмена суммы, пропуск и очистка не взаимозаменяемы, ноль новых эффектов |
| 14 | [0055](../../tasks/0055-scope.md), [0056](../../tasks/0056-prepared-input.md), [0057](../../tasks/0057-state-transition.md) | TestConcurrentApprovedResumesDispatchOnce, TestApprovalCannotDelegateAcrossSubjectScopeOrView, TestFinalAsyncInput | Один эффект при гонке, повторная проверка прав и входа, отказы записи учтены |
| 15 | [0057](../../tasks/0057-state-transition.md) | TestJournalRemoteCommitCrashRecovery | После падения без доказательства повтор не разрешён, только локальный журнал |
| 16 | [0056](../../tasks/0056-prepared-input.md) | TestFinalArgs, TestFinalBinderErrors, TestFinalSignedZero | Неполный или недопустимый ввод отвергнут, числа проверены точно |
| 17 | [0064](../../tasks/0064-observability.md), [0067](../../tasks/0067-integration-evidence.md) | TestExporterFailureIsolation, BenchmarkPerformanceProfiles | Экспорт не меняет исход, непустой fresh +17,3% времени, +7,2% байт |
| 18 | [0058](../../tasks/0058-mcp-outcomes.md) | TestAuditTaskResult, TestAuditResourceCacheRejectsUnsupported | work_42 и неизвестный исход отвергнуты, нет кешированного успеха или повторной отправки |
| 19 | [0066](../../tasks/0066-adapter-experiments.md) | TestLabTarget, docs/mcp-experiments/results.md | Нет согласованного продукта, клиента и полного профиля восстановления. Не поставлять Tasks до появления всех условий |
| 20 | [0057](../../tasks/0057-state-transition.md), [0058](../../tasks/0058-mcp-outcomes.md), [0059](../../tasks/0059-mcp-sdk.md), [0066](../../tasks/0066-adapter-experiments.md), [0067](../../tasks/0067-integration-evidence.md) | TestAuditHostRound, TestHostContinueVerifiedRound, TestIntegrationCompletedRevocation | Право перепроверено, ожидание у Flowy, применение Tasks в продукте не подтверждено |
| 21 | [0058](../../tasks/0058-mcp-outcomes.md), [0059](../../tasks/0059-mcp-sdk.md) | TestSDKOAuthChallengeDiscoveryAndRefresh, TestSavedRoundUpgrade, TestSDKMRTRManualRoundAndParamsOwnership | SDK v1.9.1, стенды и ручной режим, автоматического продолжения нет |
| 22 | [0061](../../tasks/0061-mcp-annotations.md), [0066](../../tasks/0066-adapter-experiments.md) | TestLabFiles, TestExportInlineFilesFiltersListByCapabilityHTTP | Только inline, два черновика не дают подтверждённого внешнего протокола, пересмотр с реальным клиентом |
| 23 | [0062](../../tasks/0062-contracts-toolkits.md) | TestUnsupportedContractsFailBeforePublication | Только локальные JSON 3.0.x, 3.2.1 требует входа и проверяемой семантики |
| 24 | [0063](../../tasks/0063-sandboxes.md) | TestIntegrationDockerLifecycle, TestPolicyRecipeStepsAreNotCallerTimeout | Moby принят, локальные ограничения проверены, E2B только тестовый порт |
| 32 | [0055](../../tasks/0055-scope.md), [0056](../../tasks/0056-prepared-input.md), [0057](../../tasks/0057-state-transition.md), [0058](../../tasks/0058-mcp-outcomes.md) | TestAuditApproval, TestExplicitViewScope, TestAuditTaskResult | Ноль запрещённых эффектов и ложных успехов в проверенных сценариях |
| 33 | [0054](../../tasks/0054-module-graph.md), [0067](../../tasks/0067-integration-evidence.md), [0068](../../tasks/0068-notice-and-acceptance.md) | traces.tsv, make vuln | Контроль 22 → 8 → 0, финальный скан 27 модулей, ноль обнаруженных уязвимостей |
| 34 | [0054](../../tasks/0054-module-graph.md), [0067](../../tasks/0067-integration-evidence.md), [0068](../../tasks/0068-notice-and-acceptance.md) | ledger.tsv, matrix/status.tsv | 751 исходная строка, 792 итоговых пары с добавлениями и удалениями, 27 модулей |
| 35 | [0059](../../tasks/0059-mcp-sdk.md), [0062](../../tasks/0062-contracts-toolkits.md) | TestSavedRoundUpgrade, TestUnsupportedContractsFailBeforePublication, ledger.tsv | Эталоны 13/13, пять копий БД, MVS проверены |
| 36 | [0063](../../tasks/0063-sandboxes.md), [0064](../../tasks/0064-observability.md) | TestIntegrationDockerProfile, TestExporterFailureIsolation | Реальные импорты в реестре зависимостей, транзитивы через владельца |
| 37 | [0064](../../tasks/0064-observability.md) | TestExporterFailureIsolation, metry probe | Resource и очистка query проверены локально, приложение отвечает за установку профиля |
| 38 | [0067](../../tasks/0067-integration-evidence.md), [0068](../../tasks/0068-notice-and-acceptance.md) | TestReport | По 4×12 на старых версиях и с собственным кандидатом, без заявлений о реальных сервисах |
| 39 | [0055](../../tasks/0055-scope.md), [0067](../../tasks/0067-integration-evidence.md), [0068](../../tasks/0068-notice-and-acceptance.md) | TestEmptyGrantsRejectWrite, TestBatchValidationAndCancellation | Ноль write, ноль binder и эффектов для неверного пакета |
| 40 | [0057](../../tasks/0057-state-transition.md), [0067](../../tasks/0067-integration-evidence.md) | TestExplicitDispatcherStopsOnPending, TestIntegrationRestart | Второй удержан, две доставки, один эффект |
| 41 | [0056](../../tasks/0056-prepared-input.md), [0067](../../tasks/0067-integration-evidence.md) | TestCanonicalGuardToToolsy, TestFlowRouterPromptyToolsyConcurrentRuns, TestHostAwaitedStreamCleanupRetainsRouterPermit | Очистка, DeadlineExceeded, 12 разных контекстов, один поток и удержание разрешения |
| 42 | [0067](../../tasks/0067-integration-evidence.md), [0068](../../tasks/0068-notice-and-acceptance.md) | TestSecondTurnExecutionPersistence, 44 contracts | Диагностики не равны исправлениям. Владельцы ролей и истории contexty, Score memy, финала prompty, бюджета metry/evaly |
| 43 | [0057](../../tasks/0057-state-transition.md), [0067](../../tasks/0067-integration-evidence.md) | TestReceiptWithoutDispatch, TestIntegrationBooking | 16+16, 11 против 30 строк, оставить адаптер до нового независимого потребителя и сокращения сложности |
| 44 | [0065](../../tasks/0065-catalog-selection.md), [0067](../../tasks/0067-integration-evidence.md) | TestIntegrationDocument, TestIntegrationBooking | 108 → 54 строки, 6 → 6 стадий, 1 → 1 вызов, одна заявка и уведомление, 0 визитов, один пересчёт |
| 52 | [0065](../../tasks/0065-catalog-selection.md) | TestCatalogExperiment | 20/27 на обоих каталогах ниже 95%, выключено, пересмотр после улучшения качества и повторного контроля доступа |
| 53 | [0060](../../tasks/0060-mcp-routing.md) | TestRouteLocalNames, TestRouteRebind | Локальное имя отдельно от провода и смены поколения |
| 54 | [0065](../../tasks/0065-catalog-selection.md) | TestLocalReportGroup | Контракт набора целиком, управление у хоста |
| 55 | [0065](../../tasks/0065-catalog-selection.md), [0066](../../tasks/0066-adapter-experiments.md) | TestLabLimits, TestLabStartup | 1,441 с на 1000, 2000 отказ на лимите без части каталога. Нет согласованного бюджета и реального каталога сверх лимита, не включать поиск или lazy |
| 56 | [0066](../../tasks/0066-adapter-experiments.md) | TestLabReduction | 78 → 21 байт, достаточно Go, пересмотр при доказанном сценарии программирования и изоляции |
| 57 | [0065](../../tasks/0065-catalog-selection.md) | TestAdoptionBytes, TestCatalogExperiment | 2566 против 2877 байт, замер ходов и промахов в examples/host_dispatch/selection.md, отдельного пакета нет до второго потребителя |
| 58 | [0061](../../tasks/0061-mcp-annotations.md) | TestAnnotationWire, TestConsumerAnnotations | Отсутствие и false различены, неизвестное отвергнуто, внешний клиент не проверен |
| 59 | [0058](../../tasks/0058-mcp-outcomes.md), [0066](../../tasks/0066-adapter-experiments.md) | TestAuditTaskResult, TestLabTarget | Отказ независимо от потребности, протокольный адаптер не поставлен |

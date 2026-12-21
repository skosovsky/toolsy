---
id: 0041
title: "Toolsy: исправить дефекты исполнения, transport и контрактов"
status: done
priority: medium
created: 2026-10-06
---

## Зачем

Закрыть расхождения между заявленными гарантиями и поведением, выявленным ревью.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task 41. Toolsy: исправить дефекты исполнения, transport и контрактов

Статус: **к реализации**. Дата независимого ревью: 2026-10-06. Проверенный commit: `58085005dc7e4a0747b2a57af2ef2f62ba2c3750` (`task40`). Разрешены clear break, удаление legacy и реорганизация. Production-код в ходе ревью не менялся.

## Цель и вывод

Устранить подтверждённые ошибки, сохранить точность данных и границы доверия, сделать concurrency/lifecycle предсказуемыми. Упростить API там, где оно скрывает ошибки или смешивает разные ответственности. Toolsy остаётся независимой библиотекой исполнения инструментов и optional adapters, без обязательного harness и domain DTO соседних библиотек.

Ревью выполнено восемью основными субагентами и двумя дополнительными специалистами по toolkits. Области: core/results/cache; durable execution/approval/state; MCP; remote/schema/OTel adapters; sandbox; toolkits; архитектура; docs/generator/release. Подтверждено **23 замечания**, включая два небольших документационных. Спорные решения выделены отдельно и не представлены как доказанные уязвимости.

Архитектурная основа сильная: BYOT args/result/effects, prepared boundary, host authorization до replay, atomic approval+operation claim, fenced reconciliation, честное unknown outcome, optional modules, bounded collectors. В проверенных supported-path сценариях не найдено нарушения запрета слепого повторного dispatch через journal. При этом есть конкретные ошибки credentials/host policy, точности аргументов, post-effect classification, session binding, cache, transport lifecycle и release tooling. Их нельзя закрыть ссылкой на прежнюю приёмку «100%».

## Проверки и пределы доказательств

| Проверка | Результат |
|---|---|
| `GOCACHE=TEMP/toolsy-review-gocache make test` | PASS: 24 модуля, `go test -v -race ./...` |
| Линтер v2.14.0, закреплённый в Makefile | PASS: 24 модуля, 0 issues; итоговый запуск через установленный binary той же версии с `--allow-serial-runners` |
| Root без go.work, отдельный module cache | PASS: `go test ./...` |
| Независимые public API / external overlay regression probes | Подтверждают дефекты ниже; часть тестов **намеренно падает** на текущей реализации |
| Release repro | Только temporary Git repository + local bare remote, без публикации в origin |
| Sandbox probes | Local host/Starlark; дочерний процесс после repro остановлен |

Первые попытки проверок ограничивали права Go module cache; один lint прервался из-за конкурирующего процесса. Эти ограничения устранены повторным запуском, не включены в дефекты продукта. `TestDockerLiveProfile` пропущен; реальные Docker/E2B, Windows, произвольные remote MCP implementations и статистическое качество detectors не сертифицировались. Fuzz/benchmark campaign и verify будущего опубликованного release graph не выполнялись. Обычные workspace tests не доказывают корректность переписанных release manifests. Первый release-repro субагента завершился успешно; повторная оснастка ведущего ревьюера превысила 90s timeout. Read-only проверка успешного fixture подтверждает опубликованные fake note/посторонний tag и отсутствие note в его исходном checkout; повторный fixture не дошёл до создания release tag и не считается успешной проверкой. Дочерних процессов этой проверки не осталось; timeout оснастки не приписывается release-коду.

[Полные отчёты и логи](<workspace/ai-libs/reviews/toolsy-2026-10-06/evidence>), [repro-программы и Go overlays](<workspace/ai-libs/reviews/toolsy-2026-10-06/repro>), [public API outputs](<workspace/ai-libs/reviews/toolsy-2026-10-06/evidence/reproductions.log>). В memory fixture исправлен только повторный close readiness-channel: окончательное подтверждение в [memory-repro-final.log](<workspace/ai-libs/reviews/toolsy-2026-10-06/evidence/memory-repro-final.log>); первоначальный panic тестовой оснастки не приписывается библиотеке. Overlay не меняет production source. Repro `.go` запускать **по одному** из корня toolsy с go.work и `GOCACHE=TEMP/toolsy-review-gocache go run /absolute/path/to/file.go`; external execution module использует GOWORK=off. Команды overlay приведены в отдельных regression logs.

## Обязательные исправления

P1 — до следующего release; P2 — в рамках этой задачи; P3 — документация. Это рабочая приоритизация, не универсальная оценка exploitability.

### TLS-R01 · P1 — credentials уходят на другой origin через redirect

**Код:** [toolkits/httptool/client.go:82](<workspace/toolsy/toolkits/httptool/client.go:82>); consumers agents/openapi/graphql. `CheckRedirectRemote` не делает origin-based stripping, в отличие от `CheckRedirectAllowed`. Два local HTTP origins на одном hostname с разными ports: `CancelTask` с Authorization и 307 передаёт target `Bearer origin-secret`, возвращая nil. Private-IP opt-in нужен только fixture; проблема независима от DNS/IP safety.

**Исправить:** credentials привязать к scheme/host/port. На изменении origin/downgrade — убрать чувствительные headers либо запретить redirect согласно явному RPC contract. Выбрать безопасную обработку effectful redirects и их request body, не полагаться на Go hostname rule.

**AAA:** public agents/OpenAPI/GraphQL calls, same-origin positive control, changed port, subdomain, downgrade; чужой origin не получает credentials. Caller явно управляет допустимым rerouting, без hidden effect replay.

### TLS-R02 · P1 — пересекающиеся allow/block patterns разрешают запрещённый host

**Код:** [toolkits/httptool/transport.go:90](<workspace/toolsy/toolkits/httptool/transport.go:90>), [toolkits/httptool/transport.go:116](<workspace/toolsy/toolkits/httptool/transport.go:116>).

`conflictDeny` хранит configured entries, runtime ищет exact hostname. При одинаковых AllowedHosts/BlockedHosts `example.com` либо `.example.com` поддомен `api.example.com` проходит, несмотря на fail-closed overlap promise. Узкий blocked subdomain под широким allow тоже требует исправления.

**Исправить:** единая runtime matching semantics с deny precedence либо раннее отклонение противоречивой policy. Удалить некорректную precomputed exact-map оптимизацию.

**AAA:** apex/suffix identical, broad allow+narrow deny, разрешённый sibling, normalization; отказ до DNS/dial. Согласовать exact/suffix semantics отдельно в D17.

### TLS-R03 · P1 — dynamic args округляются до handler и canonical identity

**Код:** [dynamic_spec.go:79](<workspace/toolsy/dynamic_spec.go:79>), [dynamic_spec.go:100](<workspace/toolsy/dynamic_spec.go:100>).

`json.Unmarshal` в any превращает integer `9007199254740993` в float64 `9007199254740992`; handler успешно получает неверный ID. Та же decoded map используется prepared path: из кода следует риск одинаковой canonical identity для разных точных чисел; отдельного cache-collision воспроизведения не заявляем.

**Исправить:** один lossless input parser и совместимый exact-number schema validator. Clear break dynamic handlers на json.Number допустим. Одной замены decoder недостаточно, если validator продолжит принимать только float64. Проверить typed Extractor validation layer на ту же границу чисел.

**AAA:** 2^53±1, max int64, integer minimum/maximum/enum; distinct исходные значения остаются различимы у handler, prepared snapshot и cache key. Duplicate-key/depth policy определить явно, не менять случайно.

### TLS-R04 · P1 — post-handler failure ошибочно разрешает «исправить аргументы»

**Код:** [typed_tool.go:389](<workspace/toolsy/typed_tool.go:389>), [errors.go:371](<workspace/toolsy/errors.go:371>).

ResultValidator/EffectValidator/Postcondition errors становятся VALIDATION_FAILED с `ClientCorrectable=true` **после** выполнения handler. Repro сначала фиксирует side effect, затем correctable error. Это не доказывает, что библиотека сама повторяет handler; она выдаёт неверный сигнал host repair flow. ResultContractError в другой ветке уже не обещает безопасный redispatch.

**Исправить:** result/effect/postcondition contract failure с фазой и cause, без input-repair authorization. Не позволять произвольному ToolError из postvalidator переопределить известную фазу эффекта. Pre-handler аргументные ошибки по-прежнему могут быть correctable.

**AAA:** handler effect counter + каждый postvalidator failure; ClientCorrectable false, cause сохранён, результата нет; пример orchestration не повторяет действие как argument correction. Journal сохраняет правильное completed/unknown outcome согласно фактам, а не маскирует ошибку.

### TLS-R05 · P1 — release публикует untracked-файл и удаляет рабочую копию

**Код:** [scripts/release.sh:31](<workspace/toolsy/scripts/release.sh:31>), [scripts/release.sh:91](<workspace/toolsy/scripts/release.sh:91>), [scripts/release.sh:114](<workspace/toolsy/scripts/release.sh:114>).

Tracked-only clean check пропускает untracked note; `git add .` включает его в detached release commit. После push и возврата исходной ветки файл исчезает из рабочего дерева. Полный путь воспроизведён на fake marker в temporary repo/local bare remote. Реальных опубликованных секретов не обнаружено и не заявляется.

**Исправить:** isolated release checkout с явным tracked input set, stage только ожидаемые manifests. Успех/ошибка/отмена сохраняют исходный branch/index/files. Непредусмотренные untracked files отклонять или оставлять вне release без изменения.

**AAA:** fake note отсутствует в release tree и byte-identical в исходном checkout; failure/cancel ничего не теряют. Не запускать production publish для проверки.

### TLS-R06 · P2 — release отправляет посторонние локальные tags

**Код:** [scripts/release.sh:112](<workspace/toolsy/scripts/release.sh:112>). `git push origin --tags` в том же fixture публикует `private-experiment` вместе с release. Это отдельный путь публикации посторонних commits.

**Исправить/AAA:** explicit refspec list только созданных этой операцией tags, atomic train где поддержан; заранее проверить collisions. Local bare remote содержит только ожидаемые refs; rollback не удаляет pre-existing tags, отказ одного tag не создаёт частичный train.

### TLS-R07 · P2 — HTTP pools создаются на каждый запрос и остаются жить

**Код:** [agents/client.go:96](<workspace/toolsy/agents/client.go:96>), [contracts/openapi/options.go:24](<workspace/toolsy/contracts/openapi/options.go:24>), [contracts/graphql/options.go:30](<workspace/toolsy/contracts/graphql/options.go:30>), [toolkits/httptool/transport.go:59](<workspace/toolsy/toolkits/httptool/transport.go:59>).

20 последовательных public calls одним Client дали 20 connections, closed=0, live=20. Каждый запрос создаёт новый Transport с нулевым IdleConnTimeout; bodies закрыты корректно, но pool не переиспользуется и не закрывается. При долгоживущем upstream это накопление sockets/goroutines.

**Исправить:** reusable safe client/transport на configuration lifetime, bounded idle policy и ясное владение lifecycle. Не закрывать caller-owned resources. Один IdleConnTimeout лишь уменьшает retention, не устраняет churn.

**AAA:** keep-alive fixture, много calls одним client/tool; bounded connection count, reuse, корректное закрытие owned idle resources; agents/OpenAPI/GraphQL проверяются отдельно.

### TLS-R08 · P2 — Session.Rebind нарушает заявленную concurrency safety

**Код:** [session_binding.go:48](<workspace/toolsy/session_binding.go:48>), [session_binding.go:29](<workspace/toolsy/session_binding.go:29>), [session.go:98](<workspace/toolsy/session.go:98>).

Внешний `-race` test с Rebind к **тому же** совместимому registry и concurrent Execute/Binding обнаруживает гонки s.reg/s.binding и содержащихся slices. Caller config не мутируется.

**Исправить:** coherent immutable registry+binding snapshot через отдельный lock/atomic pointer. Compatibility check+replacement атомарны; callbacks выполняются без удержания конфигурационного/state lock. ExportCheckpoint получает согласованные outer/inner binding.

**AAA:** Rebind/Execute/Binding/ExportCheckpoint concurrent → race clean, каждый call видит один snapshot; несовместимый rebind ничего не меняет.

### TLS-R09 · P2 — успешный checkpoint сразу невозможно восстановить

**Код:** [session.go:72](<workspace/toolsy/session.go:72>), [options.go:214](<workspace/toolsy/options.go:214>), [state_api.go:49](<workspace/toolsy/state_api.go:49>), [state_codec.go:128](<workspace/toolsy/state_codec.go:128>).

Session кеширует codec schema digest, но сохраняет live mutable registry. RegisterJSONCodec после NewSession успешен, ExportCheckpoint успешен; restore с теми же registry/codecs падает state schema digest mismatch. Freeze precondition API не задаёт.

**Исправить:** immutable codec entries snapshot вместе с его digest на Session construction либо явный freeze/build contract. Пересчитывать только digest на export недостаточно: concurrent mutation смешает schema lifetime.

**AAA:** late optional/required slot registration, export/restore и concurrent registration имеют выбранное явное поведение; старый session стабилен или mutation явно отвергается, успешный checkpoint self-consistent.

### TLS-R10 · P2 — RunPolicy сохраняет backing slices caller

**Код:** [options.go:235](<workspace/toolsy/options.go:235>), [session.go:79](<workspace/toolsy/session.go:79>). Изменение исходного AllowedTools с read на write после NewSession меняет допуски готовой session без validation/update API. Это config ownership drift, не обход отдельного Registry.View ACL злонамеренной моделью.

**Исправить/AAA:** clone AllowedTools/RequiredTools при capture option и materialization session; mutation после обоих этапов не влияет на существующие sessions; reused option даёт независимые snapshots, race с исходным slice отсутствует. Dynamic updates только отдельным проверяемым API, если реально нужны.

### TLS-R11 · P2 — Empty typed result теряет delivery metadata

**Код:** [typed_tool.go:347](<workspace/toolsy/typed_tool.go:347>). Early return res.Empty обходит NewResultEnvelope: internal/text result с metadata становится model/structured без metadata. Empty payload может сохранять effects/controls, поэтому это не безвредный пропуск.

**Исправить/AAA:** пропустить сериализацию value, но всегда строить envelope. Audience/delivery class/metadata сохраняются direct/registry/cache, fake JSON body не появляется. Отдельно определить Empty/Noop/Raw combinations.

### TLS-R12 · P2 — ResultCache меняет business-error delivery

**Код:** [result_cache.go:137](<workspace/toolsy/result_cache.go:137>). Idempotent tool с BUDGET_EXCEEDED error chunk без cache выдаёт один error chunk и nil; с cache — ноль chunks и `ErrStreamAborted: VALIDATION_FAILED: unsuccessful result is not cacheable`.

**Исправить:** unsuccessful terminal передавать неизменённо без successful-result persistence. Не смешивать failure result с отсутствием terminal. Cache infrastructure failures не являются model-fixable input failures.

**AAA:** cache miss/ineligible/normal success; business error не Put, сохраняет Code/outcome/RunCall classification и доставляется как без cache; abort/cancel/control identity остаётся прежней.

### TLS-R13 · P2 — отмена MCP-подписки A отменяет независимую B

**Код:** [mcp/client.go:1800](<workspace/toolsy/mcp/client.go:1800>), [mcp/client.go:1871](<workspace/toolsy/mcp/client.go:1871>), [mcp/client.go:1937](<workspace/toolsy/mcp/client.go:1937>).

После Close/Done A удаляется из map. Позднее законно находившееся в pipe notification для A попадает в unknown-ID branch и failAllSubscriptions завершает B. Public Connect/Listen/Close overlay воспроизводит функциональный отказ также с `-race`.

**Исправить:** различать retired-by-local-cancel и truly unknown IDs с bounded correlation lifetime. Late A не доставлять, не менять generation и не срывать B. Не игнорировать все malformed/unknown notifications и не заводить бесконечный tombstone map.

**AAA:** A/B → cancel A → late ack/notification A → B остаётся работоспособной; unknown/malformed cases сохраняют выбранную строгую isolation policy; cleanup bounded.

### TLS-R14 · P2 — host sandbox оставляет дочерний процесс после success

**Код:** [adapters/sandbox/host/host.go:111](<workspace/toolsy/adapters/sandbox/host/host.go:111>), [adapters/sandbox/host/host.go:154](<workspace/toolsy/adapters/sandbox/host/host.go:154>), [adapters/sandbox/host/process_unix.go:16](<workspace/toolsy/adapters/sandbox/host/process_unix.go:16>).

Обычный shell запускает background sleep с redirected stdio и возвращает exit0; Run заканчивается, дочерний процесс в owned group остаётся жив, workspace уже удаляется. Никакого escape из process group не использовано; fixture явно убивает child. Host mode честно non-isolated — дефект именно lifetime владения.

**Исправить:** stop owned descendants на всех completion paths до workspace deletion, bounded cleanup; продумать group lifetime/PID reuse, платформенные ограничения не скрывать.

**AAA:** parent exit0/7, redirected и inherited pipes, cancellation/WaitDelay; child остановлен до cleanup, fixture всегда прибирается, primary outcome не подменяется cleanup success.

### TLS-R15 · P2 — Starlark меняет stdout только при success

**Код:** [adapters/sandbox/starlark/starlark.go:139](<workspace/toolsy/adapters/sandbox/starlark/starlark.go:139>), [internal/sandboxfs/finalize.go:33](<workspace/toolsy/internal/sandboxfs/finalize.go:33>). `print("hello")` → `hello`; тот же print перед fail → `hello\n`. Контракт RunResult обещает полный output.

**Исправить/AAA:** сохранять точные байты независимо от exit code; убрать success-only newline trim и ненужный internal flag. Проверить trailing blank lines/no output. Presentation — consumer responsibility.

### TLS-R16 · P2 — HTTP toolkit молча повреждает non-UTF-8 body

**Код:** [toolkits/httptool/httptool.go:130](<workspace/toolsy/toolkits/httptool/httptool.go:130>), [internal/format/format.go:63](<workspace/toolsy/internal/format/format.go:63>). Byte ff превращается в successful JSON body efbfbd, хотя README обещает unchanged body либо failure. GET/POST конвертируют bytes→string, encoding/json заменяет invalid UTF-8.

**Исправить/AAA:** явный UTF-8-only contract с rejection либо explicit binary/encoding representation. Никакого угадывания charset. UTF-8/binary/invalid bytes и границы limits через публичные GET/POST; rejected response не выдаётся как success. POST side effect при output failure не объявлять отменённым.

### TLS-R17 · P2 — mail угадывает HTML и удаляет plaintext

**Код:** [toolkits/mail/mail.go:257](<workspace/toolsy/toolkits/mail/mail.go:257>). `Contact <support@example.com> for details.` превращается в `Contact for details.`; `<branch>` и XML tags тоже исчезают, error=nil. MessageBody не несёт media type.

**Исправить/AAA:** explicit representation/media type, plaintext по умолчанию сохраняется; нормализуется только declared HTML, MIME parsing владеет host adapter. Сценарии email/placeholders/XML сохраняют данные, HTML корректно преобразуется, bounds контролируют raw/final output, conversion failure не скрывает смену representation.

### TLS-R18 · P2 — scratchpad lock wait игнорирует cancellation

**Код:** [toolkits/memory/memory.go:95](<workspace/toolsy/toolkits/memory/memory.go:95>), [toolkits/memory/memory.go:117](<workspace/toolsy/toolkits/memory/memory.go:117>), [toolkits/memory/memory.go:154](<workspace/toolsy/toolkits/memory/memory.go:154>).

Mutex удерживается на внешнем Load/Save. Первый запрос с live context ждёт в корректном provider; второй с deadline20ms остаётся заблокирован через150ms, потому что не дошёл до своего ctx-aware provider.

**Исправить:** context-aware acquisition либо узкий host atomic update port, без goroutine leak и бесконечного per-session lock cache. Проверять ctx после acquisition до I/O.

**AAA:** latch первого Load, второй отменяется до release первого и не вызывает store; concurrent updates по поддерживаемому one-instance контракту не теряются. Distributed CAS не обещать.

### TLS-R19 · P2 — ScrapePage теряет обещанный Markdown-limit sentinel

**Код:** [toolkits/web/web.go:185](<workspace/toolsy/toolkits/web/web.go:185>), [read_helpers.go:45](<workspace/toolsy/read_helpers.go:45>). `MapToolkitCapError` создаёт validation error без ErrMarkdownExceedsLimit cause; документированный `web.IsMarkdownExceedsLimit` на public ScrapePage возвращает false при реальном Markdown overflow.

**Исправить/AAA:** сохранить semantic cause и безопасный code/message; default/custom scraper expansion overflow распознаётся sentinel, source HTML overflow отличается, cancellation остаётся errors.Is-compatible. Либо явно удалить discriminator clear break, но не оставлять обещанный helper неработающим.

### TLS-R20 · P2 — DOCX теряет tab/soft-break и склеивает слова

**Код:** [toolkits/document/parser_docx.go:164](<workspace/toolsy/toolkits/document/parser_docx.go:164>). `w:t first`, `w:tab`, `w:t second`, `w:br`, `w:t third` → successful `firstsecondthird`.

**Исправить/AAA:** w:tab/w:br/w:cr отображать в bounded whitespace; page/column break semantics описать. Inserted separators учитываются в ParsedBytes. Несколько styled runs одного слова по-прежнему конкатенируются без искусственных пробелов. Проверять public document tool, не только XML helper.

### TLS-R21 · P2 — generator оставляет частично обновлённые файлы

**Код:** [internal/toolsygen/generator.go:1353](<workspace/toolsy/internal/toolsygen/generator.go:1353>). После commit первого output backup preparation второго может fail; ветка возвращает error без rollbackCommitted. Read-only overlay с inject old b→backup rename failure оставляет a=new, b=old.

**Исправить:** единый rollback для всех finalize errors, aggregate rollback failures и сохранение recovery backups. Не обещать crash-atomic multi-file filesystem transaction.

**AAA:** failure reserve backup/old→backup/temp→target/cancel/restore после первого committed file; old files сохранены либо явно указан recovery state, temporary files прибраны без уничтожения единственной копии.

### TLS-R22 · P3 — generator DTO mapping в README неполон и неверен

**Код:** [README.md:267](<workspace/toolsy/README.md:267>), [internal/toolsygen/generator.go:662](<workspace/toolsy/internal/toolsygen/generator.go:662>), [internal/toolsygen/generator.go:701](<workspace/toolsy/internal/toolsygen/generator.go:701>). Таблица обещает string→string и array→[]T, но optional top-level string — *string, required top-level array — *[]T.

**Исправить/приёмка:** одна normative таблица required/optional/nullable/root/items; generated fixtures компилируются и показывают presence semantics. README ссылается на неё, не дублирует неточные сокращения.

### TLS-R23 · P3 — generic exectool docs неверно описывают deadlines

**Код:** [exectool/README.md:13](<workspace/toolsy/exectool/README.md:13>), [adapters/sandbox/docker/docker.go:407](<workspace/toolsy/adapters/sandbox/docker/docker.go:407>). README говорит «только caller context», Docker log collection использует отдельный LogTimeout, default5s. Starlark дополнительно имеет step budget — это вычислительное, а не временное ограничение.

**Исправить/приёмка:** различить caller deadline и backend-owned bounds, дать capability links. Не убирать реальные safety limits ради соответствия устаревшему тексту; examples показывают настройку backend policy.

## Отдельный реестр решений: границы, naming, сложность и fallback

Каждый D получает реализованное решение либо конкретное обоснование сохранения. Здесь нет утверждения, что любой необычный API — баг. Подробные evidence всех 10 subreviews сохранены рядом; дубли объединены.

| ID | Что вызывает вопрос | Решение / граница |
|---|---|---|
| D01 | `history/semantic_truncation.go` реализует chat-history compaction | Перенести generic history policy в contexty или optional adapter после сверки возможностей. Tool-result transcripts/codecs остаются в toolsy; core не импортирует contexty. Удалить дублирование clear break. |
| D02 | `control.go` sealed UIActionSignal и agent-track wording | UI-specific action вынести в shell/harness adapter; общие Pause/Yield/Halt оставить с точной областью эффекта. Нужный host-event contract нейтрален, не бесконтрольный `any` execution. |
| D03 | `toolkits/human` request_approval не равен bound operation grant | Назвать request_human_review/confirmation_intent и явно описать отсутствие authority. Сохранить useful thin adapter; authenticated grant issuer остаётся host. |
| D04 | Authorizer/WithAuthorization/WithAuthorizer/Policy + legacy aliases | Один primary Policy/Decision contract и узкий simple-authorizer adapter. Исправить обещание WithAuthorization читать RunEnv, если реально auth captured. Typed argument policy имеет своё место после binding. |
| D05 | Nil authorizer pass-through, nil AuthorizerFunc deny; WithBudget без dependency silent pass | Явно установленный обязательный gate должен fail при misconfiguration. Optional mode назвать optional и задавать сознательно. Budget ledger/price rules не переносить в toolsy. |
| D06 | RequiredTools означает альтернативный whitelist; MaxSteps считает calls, не agent steps | Разделить catalog-required и call-allowed; убрать redundant whitelist semantics либо точнее назвать. MaxCalls/CallAttempts и точный admission accounting; не вести agent iteration state machine. |
| D07 | Checkpoint не сохраняет RunPolicy/maxSteps/consumed count | Назвать/описать state+binding checkpoint. Host восстанавливает current authority и durable budget; не считать state snapshot полноценной workflow continuation. При обещании full continuation сначала определить binding/constraints contract. |
| D08 | State map защищена, BYOT values алиасны; codecs вызываются под RLock | Описать caller value synchronization; snapshot map под lock, encoding вне lock только при ясном value ownership, либо pure non-reentrant codec contract. Не universal deep copy. |
| D09 | Put/SetState при nil env/session silent noop | Required mutation API с error либо explicit optional helper; retain optional Get/Lookup vs Require separation. Constructor nil-handler consistency исправить до request-time panic. |
| D10 | OperationProfile — 7 positional parameters | Named config + validation. Сам atomic approval/claim/fence/reconciliation port оставить в toolsy: это dispatch boundary, не harness scheduler. |
| D11 | Recovery требует исходный grant даже после expiry | Текущий documented safety invariant сохранить. Описать audited reauthorization/новый intent после reconciliation; нельзя просто разрешить retry по любому fresh grant. |
| D12 | Pre-dispatch check failure записывается unknown «after dispatch» | Честное «after claim / dispatch may have occurred» и точная диагностика. Proven-not-started transition только при доказуемом fenced contract; не rollback claim на обычном timeout. |
| D13 | Durable operation replay маркируется CacheReplayMetadata | Общий codec полезен; provenance должен различать cache reuse и already-completed operation. Нейтральное replay source поле вместо дублирования codecs. |
| D14 | Filejournal O(total size), quota без retention API; restore validation one-way | Оставить bounded local reference adapter; описать maintenance и complexity. Если Restore обещает полную consistency — проверить reverse consumed/grant links. Не обещать integrity plain JSON и не evict idempotency records автоматически. |
| D15 | Idempotent автоматически служит cache eligibility | Отдельный explicit eligibility/profile predicate или строгий freshness contract. Idempotence ≠ reuse старого ответа; ReadOnly тоже не достаточен. Cache partition/codec host-owned. |
| D16 | Empty/Noop и Raw/Effects допускают неоднозначные сочетания; RawMessage schema принудительно object | Определить result algebra и override precedence. Audit exact output schema fixtures до изменения; не JSON-roundtrip arbitrary BYOT. Ограничения reflective cloning opaque fields/alias graphs описать, не строить universal serializer. |
| D17 | Bare hostname назван exact, реализация также разрешает descendants | Выбрать явную syntax: exact отдельно, suffix отдельно, apex+descendants при нужде отдельно. Security-relevant migration; R02 deny precedence исправить независимо. |
| D18 | WithHTTPClient принимает Do, но игнорирует почти всё кроме Timeout concrete client | Заменить на реальные timeout/safe-transport options либо explicit trusted port. Не accept-and-ignore custom mTLS/proxy/roots/tracing; при расширении сохранить SSRF policy. HTTP pool ownership — R07. |
| D19 | DNS проверяет все адреса, dial только первый; stream reader exact cap не отличает EOF | Bounded попытки по уже проверенным IP без re-resolve; cap contract inclusive/stop-after-budget описать отдельно. Не объявлять availability tradeoff новым SSRF. |
| D20 | MCP stdio/SSE lifetime cap16MiB и GetTools до1000 полных pages | Разделить per-frame/queue/optional lifetime budgets; добавить aggregate discovery items/bytes до append/compile. Сохранить atomic snapshot authority. OOM не воспроизводился, оценка source-based. |
| D21 | Manual ListTools pages не публикуют HTTP authority, GetTools публикует | Один typed full-discovery path с validation/publication, shared proxy builder, либо явно описанная asymmetry. Не вводить unrestricted public authority setter. |
| D22 | MCP interface facets многочисленны; WithLogger/GetTools naming, negative limits default | Facets отражают разные transport capabilities, не объединять силой в giant interface. Документировать minimal custom transport; WithStdioLogger и ListToolsPage/Discover naming. Negative config отклонять либо явно оговорить; stale bad-frame comment исправить. |
| D23 | gRPC filters Services после загрузки всех descriptors; aggregate reflection bounds отсутствуют | Filter names до fetch, сохраняя dependencies selected services. Добавить fixture excluded service error; budgets services/files/bytes при untrusted discovery. Пока это source-confirmed design path, не воспроизведённый outage. |
| D24 | Agent Protocol bridge имеет custom SSE/cancel profile; best-effort cancel теряет failures | Точно назвать remote adapter/custom extension, optional diagnostics cancellation. Отличать parent cancellation, stream timeout и callback stop. Не добавлять remote task scheduler в toolsy. |
| D25 | OTel adapter всегда пишет Langfuse attrs; redaction независима по chunks | Portable OTel mapping + explicit vendor compatibility. Content capture default-off сохранить; split-secret limitation заметно документировать. Bounded full-content sanitation — отдельный host contract. |
| D26 | Generated stream:true всегда AsAsyncTool(proxy), без callback/timeout options | Генерировать обычный stream tool; async отдельно явно configurable host composition. Accepted не выдавать за terminal и не обещать caller ошибку фоновой валидации. Проверить terminal/error/cancel и optional completion callback. |
| D27 | E2B содержит большой shell parser и два источника output | Command/Args/argv с одной serialization boundary; удалить неиспользуемые CommandResult.Stdout/Stderr, **не** добавлять fallback к ним в обход capped writers. E2B seam не доказывает реальные cloud guarantees. |
| D28 | exectool suppresses completed result на cleanup error; locator cleanup resource потерян | Typed outcome может сохранить известный exit/output плюс cleanup diagnostic, не выдавая success и не разрешая blind retry. Optional opaque backend ID/hook для host reconciliation, без общего infrastructure controller. |
| D29 | Docker unreachable default fallbacks, WithClient private interface, Starlark fs cap — guest error | Убрать defaults, противоречащие constructor invariant; документировать/export focused client port. Guest fs error vs infrastructure output overflow — допустимое различие, описать, не выравнивать все ошибки механически. |
| D30 | RAG toolkit содержит Aggregate/Dedup/Fallback strategy; error+nil fallback → nil,nil | Thin retriever tool оставить; strategy перенести в ragy/routery/host. Если оставить: nonnil endpoints, terminal cancellation, predicate и causal errors. Не повторять retrieval на любую ошибку незаметно. |
| D31 | Scratchpad key=value newline presentation неоднозначна; одно-instance lock | Structured facts/escaping, честный session scratchpad naming. Long-term semantic memory в memy; atomic multi-process StateStore не выдумывать. R18 отдельно исправляет wait cancellation. |
| D32 | Toolkit nil options/negative limits неодинаковы; web blockedDomains slice borrowed | Unified constructor validation без config framework, negatives не превращать незаметно в defaults. Snapshot security config slices; host port mutability явно определена. |
| D33 | Mail conversion error возвращает original HTML; docs говорят orchestrator | Explicit representation/error contract как R17; host terminology. Не расширять в MIME client/provider SDK, parsing принадлежит adapter. |
| D34 | SQL ValidateReadOnlyQuery — lexical SELECT subset | Честное имя и dialect limitations; DB role — authorization boundary. Не заявлять read-only proof и не строить SQL parser/security engine здесь. |
| D35 | Document XML namespace substring, scraper ctx checks только до/после conversion | Явные supported namespaces при необходимости; bounded cooperative parse без обещания hard CPU cancellation. No goroutine-per-read для неподконтрольного callback. |
| D36 | rag capDocumentsForWire больше не cap; timetool WithLocation влияет и на calculate; stale run.State | Rename validate/check, убрать бессмысленное duplicate encode/clone где доказано; docs StateStore и location/DST day vs duration hour уточнить. Arithmetic defect не найден. |
| D37 | Release in-place detach/no trap/BSD sed; tests до переписывания manifests | Isolated prepare→verify→publish, portable manifest edits, exact release-artifact graph smoke с GOWORK=off. Никакого production publish в tests. Можно использовать опыт уже сделанного guardy tooling, без обязательной новой библиотеки. |
| D38 | Public docs перемешаны с task28..35 audits; install/module alignment и examples index неполны | Текущие contracts + release/API migration index, historical evidence отдельно. Minimal complete generator manifest/CLI/handler пример; optional modules versions aligned. |
| D39 | Generator nested-object workaround предлагает JSON inside string | Честный bounded subset оставить; nested executable schemas направлять в typed/dynamic constructors. Не ослаблять contract-first ради обхода ограничений и не расширять generator без use case. |
| D40 | Fstool hardlinks/mounts/nonatomic writes, Starlark memory, host unrestricted mode | Документированные ограничения сохранить. Не продавать path checks как isolation, mocks как live backend proof, и не строить новый scheduler/storage lifecycle. Snapshot pagination/atomic FS replacement — host requirements. |

## Что сохранить и что вынести

**В toolsy уместны:** typed tool adaptation и schema contracts, manifest/view validation, prepared single-dispatch gate, bound approval claim, result replay и reconciliation ports, небольшой session state/DI, thin remote/MCP/schema/sandbox/toolkit adapters. Registry обеспечивает local execution contract, а не agent policy engine.

**В соседние библиотеки/host:** generic history compaction → contexty; retrieval strategy → ragy/routery/host; semantic memory → memy; UI actions и Ask/Plan/Action → shell/harness; durable workflow continuation/retry scheduling → harness/flowy; pricing/quotas/identity/approval UI → сервисы. Toolsy не должно обязательно импортировать эти библиотеки. Наличие optional rag/memory tool само по себе не является нарушением границ.

**Сохранить оправданные отказы:** unsupported schema/protocol shapes fail closed, host-trusted flags отдельно от remote hints, mandatory sandbox limits не downgrade, unknown effect outcome не разрешает retry. Не возвращать legacy handshake/session или permissive schema fallback ради совместимости. Описанные nil authorization/budget и generator forced async требуют явного решения, а не blanket «все fallbacks вредны».

## Документация и исполняемая приёмка

- [ ] У каждого public entry point ясно: input/result schema, authoritative output, audience/control/effect semantics, errors/correction/retry permissions, cancellation и lifecycle ownership.
- [ ] Session state/checkpoint/config snapshots, Rebind concurrency, codec ownership и shallow BYOT references описаны единообразно.
- [ ] HTTP origin/DNS/allow-deny/charset/client customization и resource lifetime отражены в реальных regression fixtures.
- [ ] MCP late cancellation, discovery authority и aggregate limits имеют bounded lifecycle tests; не заявлять live conformance только по mock corpus.
- [ ] Sandbox matrix различает guest exit, transport/collection, output limit, context interrupt и cleanup error; точные bytes и descendant lifecycle проверены. Live Docker/E2B отмечены отдельно.
- [ ] Generator ordinary failure rollback, DTO mapping и streaming vs async доступны в runnable consumer examples; task-history не заменяет справочник.
- [ ] Release проверяет конечные artifacts и consumer graph, сохраняет исходный checkout, публикует только explicit refs. Испытания — disposable repos/local bare remotes.

## Порядок исполнения и Definition of Done

1. Закрыть P1 R01–R05; regression tests обязаны падать на исходном commit. Исправления credentials/host matching не должны отключить SSRF protection, numeric fix — ослабить schema, postcondition fix — разрешить blind effect replay.
2. R06–R13: release scope, HTTP resource reuse, immutable/coherent session configuration, envelope/cache/MCP lifecycle. R14–R21: sandbox/toolkit/data/generator fidelity. Номер пункта не запрещает независимую параллельную работу.
3. По D01–D40 зафиксировать принятое решение и выполнить выбранные изменения. Условные улучшения не превращать в новые платформы; аргументированное сохранение допустимо, молчаливый перенос «на потом» — нет. Clear break сопровождать migration, удалять legacy и dead paths.
4. Закрыть R22/R23 и docs checklist. Согласовать public contracts/README/examples с результатом, не подменять исправление ошибки изменением обещаний задним числом.
5. Повторить tests/race/lint всех 24 modules и targeted adversarial regressions. Benchmark нужен для затронутого hot path/lock/stream lifecycle; отдельный release candidate verify обязателен при изменении module graph или packaging. Реальный publish не входит в эту задачу.

**Готово, когда:** все 23 R закрыты проверяемой приёмкой; все D имеют решение; выдача/ошибка сохраняет точные данные и фазу effects; denied hosts/foreign origins не получают запрещённое; cancellation/lifecycle не оставляют неконтролируемых owned resources; документы и новые API едины; core остаётся независимым. Зелёный старый test suite и исторические проценты приёмки не заменяют новые доказательства.
~~~~

</details>

## Критерии готовности

См. раздел «Документация и исполняемая приёмка» в исходной постановке.

## Заметки

Итоговый отчёт docs/reviews/task41-final.md доступен в коммите 82e5131. Он подтверждает приёмку строки 40 и содержит привязки предыдущих строк к исправлениям и двум ревью. В текущем дереве остались docs/migration-task41.md и docs/task41-documentation-checklist.md. Один чек-лист не подтверждал бы закрытие.

История изменений — [4dec511](https://github.com/skosovsky/toolsy/commit/4dec5112a0365dd88ec6ced740a33b3719c05cd3), [82e5131](https://github.com/skosovsky/toolsy/commit/82e51316c272de6241cae429d70a33ecbfad5220).

Источник: `.cursor/tasks/task41-toolsy-review-remediation.md`. Архивный текст, команды автоматически не выполнять.

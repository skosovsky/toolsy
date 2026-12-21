---
id: 0019
title: "Выделение механизмов устойчивости"
status: done
priority: medium
created: 2026-04-01
---

## Зачем

Отделить правила повторных попыток и устойчивости от логики обработчика.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Техническое Задание: Архитектурный рефакторинг `toolsy` (Resiliency Extraction)

## 1. Цели рефакторинга
Очистить кодовую базу `toolsy` от любой инфраструктурной логики (повторные попытки, таймауты, лимиты конкурентности), делегировав эту ответственность внешним `Executor`-ам (в первую очередь `routery`). Сделать все `toolkits` и `adapters` строго зависящими от инжектируемых (DI) стандартных интерфейсов Go.

**Область «zero-resiliency»:** ядро `toolsy`, `toolkits/*`, `contracts/*`, адаптеры песочниц. Клиентский слой `agents/*` (например, переподключение SSE с backoff) вынесен за рамки этого ТЗ и может сохранять собственную устойчивость транспорта.

---

## 2. Фаза 1: Удаление инфраструктурного слоя (Hard Deletions)

Следующие файлы содержат логику, дублирующую `routery`, и должны быть **полностью удалены**:

1. **`toolsy/middleware_retry.go`**
2. **`toolsy/middleware_retry_test.go`**

**Связанные изменения в ядре:**
* Из `toolsy/options.go` и `toolsy/builder.go` удалить все методы вида `WithRetry(...)`, `WithBackoff(...)`, `WithMaxAttempts(...)`.
* Из `toolsy/middleware.go` удалить любые упоминания `RetryMiddleware`.
* Обновить `toolsy_test.go` и `toolsy/example_test.go`, удалив вызовы удаленного middleware.

---

## 3. Фаза 2: Рефакторинг ядра (Core & Async)

### 3.1. Очистка `toolsy/async.go`
В текущем виде файл управляет асинхронным выполнением.
* **Требование:** Удалить из `async.go` (и `async_test.go`) любые механизмы ограничения конкурентности (семафоры `chan struct{}`) и встроенные таймауты (`select { case <-time.After(...) }`).
* **Что оставить:** Только абстракции `Future`/`Promise` и обертки над `errgroup` или базовыми горутинами для параллельного запуска. Если LLM просит запустить 10 тулзов — `toolsy` честно запускает 10 горутин. Ограничение их количества (Bulkhead) теперь делает пользователь снаружи.

### 3.2. Стандартизация `toolsy/exectool/tool.go`
* **Требование:** Публичный контракт — `toolsy.Tool`: `Execute(ctx, run, input, yield)` (потоковая модель `toolsy`), без обязательного внутреннего `context.WithTimeout` вокруг `sandbox.Run`.
* **Цель:** Приведение к `routery.Executor` выполняется тонким адаптером снаружи (см. `examples/resiliency/main.go`: `execReq` + сбор чанков / JSON). Опционально `RunRequest.Timeout` для адаптеров песочницы; лимиты времени — через `context` и внешние executors.

---

## 4. Фаза 3: Внедрение строгих контрактов в Toolkits и Contracts

Пакеты внутри `toolkits/*` и `contracts/*` делают сетевые вызовы. Они должны быть переписаны для поддержки Dependency Injection, чтобы пользователь мог передавать в них клиенты, обернутые в `routery/ext/*`.

### 4.1. HTTP-ориентированные тулкиты и контракты (`httptool`, `web`, `document`, `openapi`, `graphql`)
**Затрагиваемые файлы:**
* `toolsy/toolkits/httptool/options.go` и `httptool.go`
* `toolsy/toolkits/web/options.go` и `web.go` (scraper)
* `toolsy/toolkits/document/options.go` и связанные файлы загрузки по URL
* `toolsy/contracts/openapi/options.go` и `executor.go`
* `toolsy/contracts/graphql/options.go` и `introspection.go`

**Требования:**
1. Ввести единый интерфейс (если его нет) или использовать стандартный:
   `type HTTPClient interface { Do(req *http.Request) (*http.Response, error) }`
2. В файлах `options.go` каждого из этих пакетов добавить метод `WithHTTPClient(client HTTPClient) Option`.
3. Убрать внутреннее создание `&http.Client{Timeout: ...}`. Если пользователь не передал клиент, использовать `http.DefaultClient`, но **не настраивать** ему кастомные таймауты или транспорты с ретраями внутри `toolsy`.

### 4.2. Базы данных и gRPC (`sqltool`, `grpc`)
**Затрагиваемые файлы:**
* `toolsy/toolkits/sqltool/options.go` и `sqltool.go`
* `toolsy/contracts/grpc/options.go` и `dynamic_call.go`

**Требования:**
1. **`sqltool`:** Конструктор должен принимать строго `*sql.DB` (или интерфейс `Queryer/Execer`). Пользователь сам обернет этот `*sql.DB` через `routery/ext/sql` перед передачей в `sqltool`.
2. **`grpc`:** Метод `dynamic_call.go` должен использовать переданный через DI `grpc.ClientConnInterface`. Никаких `grpc.Dial` с зашитыми `grpc.WithUnaryInterceptor(retry...)` внутри `toolsy` быть не должно.

### 4.3. Адаптеры песочниц (`adapters/sandbox/*`)
**Затрагиваемые файлы:** `docker.go`, `e2b.go`, `host.go`, `starlark.go`, `wazero.go`.
* **Требование:** Убрать любые встроенные `time.Sleep` или циклы ожидания готовности контейнера (например, в `docker.go` или `e2b.go`). Если контейнер не отвечает — мгновенно возвращать ошибку. Пользователь обернет вызов тулза в `routery.RetryIf(..., backoff, ...)` на уровне агента.

---

## 5. Фаза 4: Семантические Middleware (Сохранить и адаптировать)

Оставить в `toolsy/middleware_*.go` только то, что связано с логикой LLM и агентов.

**Сохраняемые файлы (не трогать их суть, только обновить тесты, если они сломались из-за удаления Retry):**
* `toolsy/middleware_budget.go` (биллинг токенов)
* `toolsy/middleware_truncation.go` (защита окна контекста)
* `toolsy/middleware_error_formatter.go` (превращение системных ошибок в промпты для LLM: "Fix your JSON...")
* Модуль `toolsy/ext/toolsyotel/*` (семантические трейсы вызовов именно тулзов LLM).

---

## 6. Фаза 5: Документация (Изменение Developer Experience)

Поскольку мы ломаем обратную совместимость (убираем `WithRetry`), мы обязаны показать пользователям, как теперь жить.

**Изменения в `toolsy/README.md` и `toolsy/example_test.go`:**
1. Добавить новый файл `toolsy/examples/resiliency/main.go`.
2. В этом примере явно импортировать `github.com/skosovsky/routery` и `github.com/skosovsky/toolsy`.
3. Написать код, демонстрирующий новый паттерн:
   * Создание базового инструмента (`httptool.AsTools(...)`).
   * Мост `toolsy.Tool.Execute` ↔ `routery.Executor` (например запрос `execReq` с `RunContext` + `map` аргументов).
   * Оборачивание в `routery.Apply(..., routery.Timeout, routery.RetryIf, routery.Bulkhead)`.
   * Сборка обёртки обратно в `toolsy` через `NewDynamicTool` / `NewTool` с тем же JSON Schema.

---

## 7. Критерии приемки (DoD)

1. **Инфраструктурные ретраи в ядре отсутствуют:** нет файлов `middleware_retry*`, нет циклов повторов вызова инструментов с `time.Sleep`/backoff внутри `toolsy` (семантические поля вроде `ClientError.Retryable` и тексты для LLM — допустимы).
2. `grep -rni "time.After" toolsy/async.go` выдает **0 результатов**.
3. В `registry.go` / `async.go` нет `context.WithTimeout` и семафоров для лимита конкурентности выполнения тулов.
4. Пакеты `httptool`, `web`, `document`, `openapi`, `contracts/graphql` принимают `HTTPClient` через `options.go` (или поле `Options.HTTPClient`); `contracts/grpc` не выполняет dial — только DI `grpc.ClientConnInterface`.
5. `exectool` не создаёт обязательный внутренний deadline вокруг `sandbox.Run` (опционально только `RunRequest.Timeout` для адаптера); лимиты времени — через `context` / внешние executors.
6. Команда `make test` проходит на 100%.
7. Написан и собирается пример `toolsy/examples/resiliency/main.go` (запуск: `go run ./examples/resiliency`).
~~~~

</details>

## Критерии готовности

См. раздел «7. Критерии приемки (DoD)» в исходной постановке.

## Заметки

Удалены middleware_retry.go и его тесты, изменены async.go и exectool/tool.go. Пример в examples/resiliency/main.go показывает, как хост подключает Routery.

История изменений — [1ea1080](https://github.com/skosovsky/toolsy/commit/1ea108064edc946f185d76298e31dacd7472a836).

Источник: `.cursor/docs/task19.md`. Архивный текст, команды автоматически не выполнять.

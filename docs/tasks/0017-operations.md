---
id: 0017
title: "Эксплуатация библиотеки"
status: done
priority: medium
created: 2026-03-27
---

## Зачем

Дать приложению средства для управления инструментами после развёртывания.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# ТЗ: Enterprise-расширения для toolsy (Epic: Day 2 Operations)

**Статус:** Approved for Implementation
**Тип:** Epic / Feature Roadmap
**Контекст:** Фундамент ядра `toolsy` (включая строгий контракт `ToolInput.CallID` из task16) стабилизирован. Расширение продуктовой логики производится исключительно через реализацию `toolsy.Middleware`.

## 🚀 Приоритеты реализации (Порядок работы)

Рекомендуется внедрять миддлвари в следующем порядке (от самых простых и критичных к более сложным):

1. **Truncation Middleware** (Критично для защиты от OOM и перерасхода токенов).
2. **Error Formatter Middleware** (Улучшает UX агента и самокоррекцию; не требует внешних сервисов).
3. **Idempotent Retry Middleware** (Повышает стабильность, требует чтения `Metadata`).
4. **Budget Middleware** (Требует внедрения внешнего `BudgetTracker` через DI `ServiceProvider`).

---

## 🛠 Спецификации компонентов (Одобренные предложения)

### 1. Truncation Middleware (Защита контекстного окна)
* **Цель:** Предотвратить падение LLM по ошибке превышения токенов (Context Window Overflow) при больших ответах (например, скрейпинг страниц).
* **Архитектурный контракт:**
  * Перехватывает результат `next.Execute()`.
  * **MIME-Aware:** Применяется строго к текстовым форматам (`text/plain`, `text/markdown`). `application/json` допускается только как opt-in режим middleware, так как обрезка JSON может сделать payload невалидным. Бинарные данные (картинки, PDF, аудио) пропускаются без изменений.
  * **LLM Hint:** При срабатывании лимита (например, > 8000 символов) текст безопасно обрезается по границе руны, и в конец добавляется системный маркер: `\n... [Output truncated. If you need more details, refine your query or use a specialized search tool.]`.

### 2. Error Formatter Middleware (Error-to-Prompt)
* **Цель:** Перевод технических ошибок Go на человекопонятный язык для LLM (Self-Correction).
* **Архитектурный контракт:**
  * Перехватывает `error`, возвращаемый из `next.Execute()`.
  * Скрывает от LLM нерелевантные стек-трейсы Go.
  * Трансформирует ошибку в `toolsy.Chunk` (текстовый) с четким указанием проблемы и подсказкой.
  * *Пример:* `Error executing tool: database connection failed. Hint: Check if the connection string is correct or wait and try again.`

### 3. Idempotent Retry Middleware (Resilience)
* **Цель:** Сглаживание транзитных сетевых ошибок (5xx, timeouts) без риска повредить данные пользователя.
* **Архитектурный контракт:**
  * **Защита от мутаций:** Перед вызовом проверяет манифест инструмента. Ретрай разрешен **только** при наличии флага безопасности `Metadata["read_only"] == true`.
  * Для мутирующих инструментов (отправка писем, `INSERT` в БД) первая же ошибка пробрасывается наверх.
  * Алгоритм: Exponential Backoff, максимум 3 попытки. Перехватываются только ошибки выполнения (не `ErrSuspend`).

### 4. Budget Middleware (FinOps и Rate Limiting)
* **Цель:** Контроль финансовых затрат или лимитов токенов на уровне каждого вызова инструмента.
* **Архитектурный контракт:**
  * Реализует паттерн Dependency Injection. Миддлварь запрашивает сервис биллинга через runtime DI: `budgetService, ok := run.Services.Get("budget")`.
  * Если сервис найден, запрашивает разрешение на выполнение: `budgetService.Allow()`.
  * Если лимит исчерпан, цепочка прерывается (Short-circuit) *до* вызова `next.Execute()`, возвращая оркестратору/LLM текстовый error-chunk с сообщением об исчерпании бюджета.
  * Ядро `toolsy` остается Dependency-Free и ничего не знает про деньги/токены.

---

## 🔎 Уточнения по текущему коду `toolsy`

Ниже зафиксированы обязательные уточнения, вытекающие из текущей реализации ядра. Они являются частью задачи и должны учитываться при разработке.

### 1. Middleware-контракт уже зафиксирован
* Расширение реализуется строго через `type Middleware func(Tool) Tool`.
* Middleware оборачивает весь `toolsy.Tool`, а не только handler.
* В `RegistryBuilder.Use(...)` **первый** middleware является **внешним** слоем обертки.
* Следствие: порядок подключения влияет на то, кто видит исходную ошибку, а кто видит уже преобразованный `Chunk`.

### 2. Runtime DI использует поле `RunContext.Services`, а не метод
* В текущем коде используется поле `run.Services ServiceProvider`.
* Корректная форма доступа к сервису: `svc, ok := run.Services.Get("budget")`.
* Запись `run.Services().Get(...)` из исходного ТЗ считать устаревшей формулировкой и **не переносить буквально в код**.

### 3. Защита от мутаций уже частично есть в manifest metadata
* В ядре уже существует `WithReadOnly()`, который пишет `Manifest.Metadata["read_only"] = true`.
* Для `Idempotent Retry Middleware` безопасным флагом считать именно `Metadata["read_only"] == true`.
* Новые ключи metadata вводить только при реальной необходимости; дублировать `read_only` отдельным флагом не требуется.

### 4. В ядре нет готового helper `toolsy.ErrorChunk(...)`
* Сейчас error-chunk создается обычным `Chunk{...}`.
* Error-chunk обязан соответствовать текущему контракту `validateChunk(...)`:
  * `IsError == true`
  * `MimeType == "text/plain; charset=utf-8"`
  * `Data` содержит валидный UTF-8 текст
* Если в ходе реализации будет нужен helper `ErrorChunk(...)`, он должен быть добавлен как отдельное небольшое API-улучшение, а не предполагаться существующим.

### 5. `Chunk`-модель стриминговая, поэтому часть middleware должна работать через `yield`-wrapper
* `Truncation Middleware` должен перехватывать и модифицировать исходящие чанки через обертку над `yield`.
* `Idempotent Retry Middleware` должен отслеживать, были ли уже отправлены чанки. Повтор допустим только до первого успешно переданного chunk.
* Простого перехвата финального `error` недостаточно для корректной реализации этих двух middleware.

---

## 🧩 Детализация реализации по компонентам

### 1. Truncation Middleware

#### Кодовое поведение
* Реализуется как `yield`-wrapper вокруг `next.Execute(...)`.
* Проверяет каждый chunk независимо.
* Применяется только к текстовым MIME-типам.
* Обрезка выполняется по границе руны, чтобы не ломать UTF-8.
* После обрезки сохраняются исходные `Event`, `CallID`, `ToolName`, `Metadata`, `IsError`.

#### MIME-правила
* Поддерживаемые текстовые типы:
  * `text/plain`
  * `text/markdown`
  * `application/json` только если это явно подтверждено реализацией через опцию
* Для сравнения MIME использовать нормализацию media type, а не точное строковое совпадение по всему значению с параметрами.
* Бинарные MIME-типы, а также неизвестные нетекстовые типы пропускать без изменений.

#### Важное ограничение текущего ядра
* Typed tools по умолчанию возвращают `application/json`.
* Жесткая обрезка JSON по символам делает payload невалидным JSON и может ломать существующих consumers.
* Поэтому базовый безопасный режим:
  * по умолчанию обрезать `text/plain` и `text/markdown`
  * `application/json` включать только через явную опцию middleware

#### Опции middleware
* `MaxBytes` или `MaxRunes`
* `Suffix string`
* `IncludeJSON bool`
* Возможность задать собственный predicate для MIME при необходимости

#### Acceptance Criteria
* Текст длиннее лимита обрезается детерминированно и остается валидным UTF-8.
* Короткий текст проходит без изменений.
* Бинарный chunk проходит без изменений.
* Обрезанный chunk не теряет служебные поля.
* Поведение покрыто тестами для `text/plain`, `text/markdown`, `application/json`, бинарного payload и Unicode-границ.

### 2. Error Formatter Middleware

#### Кодовое поведение
* Перехватывает `error`, возвращаемый из `next.Execute(...)`.
* Преобразует ошибку в `Chunk{Event: EventResult, IsError: true, MimeType: text/plain}`.
* После успешного `yield(errorChunk)` возвращает `nil`, чтобы ошибка не дублировалась на верхних слоях.
* Если `yield` error-chunk не удался, наружу возвращается ошибка `yield`.

#### Правила форматирования
* `ClientError`:
  * использовать `Reason`
  * формулировать как исправимую пользователем/LLM проблему
* `ErrTimeout`:
  * выдавать понятное сообщение о таймауте и подсказку сузить запрос/повторить позже
* `SystemError`:
  * не раскрывать внутренний `Err`
  * выдавать безопасное обобщенное сообщение и hint
* Прочие ошибки:
  * нормализовать в безопасный текст без стека и технического шума

#### Исключения: ошибки, которые нельзя форматировать в error-chunk
* `ErrSuspend`
* `ErrStreamAborted`
* `context.Canceled`
* При необходимости: `context.DeadlineExceeded`, если оно уже будет преобразовано внешним слоем в `ErrTimeout`

#### Acceptance Criteria
* `ClientError` превращается в понятный текстовый error-chunk.
* `SystemError` не раскрывает внутренний текст из `Unwrap()`.
* `ErrSuspend` и `ErrStreamAborted` проходят наверх без преобразования.
* При использовании через `Registry.ExecuteBatchStream(...)` ошибка не дублируется вторым error-chunk от registry.

### 3. Idempotent Retry Middleware

#### Кодовое поведение
* Перед вызовом `next.Execute(...)` читает `next.Manifest().Metadata`.
* Ретрай разрешен только если `Metadata["read_only"] == true`.
* Для инструментов без `read_only` первая ошибка возвращается немедленно.
* Используется exponential backoff с ограничением числа попыток.

#### Критическое ограничение стриминга
* Если inner tool уже успел передать хотя бы один chunk, повторный запуск может задублировать частичный результат.
* Поэтому middleware обязан отслеживать факт успешной отправки chunk через внутренний `yieldWrapped`.
* Если хотя бы один chunk уже был доставлен, дальнейший retry запрещен, и текущая ошибка пробрасывается наружу.

#### Что считать retryable
* `ErrTimeout`
* `context.DeadlineExceeded`
* временные сетевые ошибки
* `ClientError` только если `Retryable == true`
* `ErrSuspend` **никогда** не retryable
* `ErrStreamAborted` **никогда** не retryable

#### Настройки
* `MaxAttempts`
* `BaseDelay`
* `MaxDelay`
* `ShouldRetry func(error) bool`
* `Sleep func(context.Context, time.Duration) error` для детерминированных тестов

#### Acceptance Criteria
* `read_only` инструмент при transient error ретраится до лимита.
* Не-`read_only` инструмент не ретраится.
* После первого успешно доставленного chunk retry не выполняется.
* Backoff уважает `context.Context`.
* `ErrSuspend` не ретраится.

### 4. Budget Middleware

#### Кодовое поведение
* Выполняет short-circuit до вызова `next.Execute(...)`.
* Если `run.Services == nil`, middleware просто пропускает вызов дальше.
* Если сервис `"budget"` не найден, middleware просто пропускает вызов дальше.
* Если сервис найден, выполняется type assertion к внутреннему интерфейсу бюджетного сервиса.

#### Рекомендуемый минимальный интерфейс
```go
type BudgetTracker interface {
    Allow(ctx context.Context, manifest toolsy.ToolManifest, input toolsy.ToolInput) (allowed bool, reason string, err error)
}
```

#### Поведение при отказе
* При `allowed == false` middleware:
  * не вызывает `next.Execute(...)`
  * возвращает error-chunk с человекочитаемым сообщением о превышении бюджета
  * после успешного `yield` возвращает `nil`
* При `err != nil` ошибка пробрасывается наружу как системная/внутренняя ошибка вызывающего слоя

#### Acceptance Criteria
* При отсутствии `Services` или budget-сервиса выполнение не ломается.
* При отказе бюджета inner tool не вызывается.
* Сообщение об исчерпании бюджета приходит как корректный error-chunk.
* Ядро не получает compile-time зависимости на billing/token SDK.

---

## 🗂 Рекомендуемая декомпозиция по файлам

### Новые runtime-файлы
* `middleware_truncation.go`
* `middleware_error_formatter.go`
* `middleware_retry.go`
* `middleware_budget.go`

### Новые тесты
* `middleware_truncation_test.go`
* `middleware_error_formatter_test.go`
* `middleware_retry_test.go`
* `middleware_budget_test.go`

### Допустимые точечные доработки ядра
* Небольшой helper для создания error-chunk, если он действительно сокращает дублирование.
* Небольшие внутренние helper-функции для:
  * извлечения `read_only`
  * проверки retryable-ошибок
  * нормализации MIME

---

## ✅ Definition of Done

Задача считается выполненной, если:

1. Все четыре middleware реализованы как независимые composable-обертки `toolsy.Middleware`.
2. Реализация не требует изменений публичного контракта `Tool`, `ToolInput`, `RunContext`, `Chunk`.
3. `Idempotent Retry Middleware` использует существующий `Manifest.Metadata["read_only"]`.
4. `Budget Middleware` работает через `run.Services.Get("budget")`.
5. `Error Formatter Middleware` не раскрывает внутренности `SystemError`.
6. `Truncation Middleware` не ломает UTF-8 и не трогает бинарные payload’ы.
7. Поведение покрыто unit-тестами как минимум для:
   * direct `Tool.Execute(...)`
   * `Registry.Execute(...)`
   * `Registry.ExecuteBatchStream(...)` для сценариев с error-chunk
8. В документации/GoDoc явно описаны ограничения:
   * retry только для `read_only`
   * retry запрещен после первого доставленного chunk
   * JSON truncation по умолчанию отключен или явно помечен как opt-in

---

## 📌 Рекомендуемый порядок подключения middleware

Для production-конфигурации порядок должен быть явно задокументирован, так как в `toolsy` первый middleware является внешним:

1. `WithTruncation(...)`
2. `WithErrorFormatter(...)`
3. `WithIdempotentRetry(...)`
4. `WithBudget(...)`

### Обоснование порядка
* `Budget` должен находиться внутри `Retry`, чтобы проверка/списание происходили перед каждой физической попыткой.
* `Retry` должен видеть исходную ошибку inner tool/budget слоя, а не уже отформатированный error-chunk.
* `Error Formatter` должен преобразовывать только итоговую (терминальную) ошибку в понятный текст.
* `Truncation` как внешний слой применится к любому текстовому output, включая сгенерированный ниже error-chunk.
~~~~

</details>

## Критерии готовности

См. раздел «Acceptance Criteria» в исходной постановке.

## Заметки

Изначально добавлены четыре middleware. Бюджет, форматирование ошибок и усечение остались в middleware_budget.go, middleware_error_formatter.go и middleware_truncation.go. Повторы осознанно вынесены в задаче 0019.

История изменений — [a6304e8](https://github.com/skosovsky/toolsy/commit/a6304e8054be5b6b878a9a58f4183c69f56c3cd9), [1ea1080](https://github.com/skosovsky/toolsy/commit/1ea108064edc946f185d76298e31dacd7472a836).

Источник: `.cursor/docs/task17.md`. Архивный текст, команды автоматически не выполнять.

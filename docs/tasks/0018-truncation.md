---
id: 0018
title: "Семантическое сокращение контекста"
status: done
priority: medium
created: 2026-03-29
---

## Зачем

Сохранить требования по теме «Семантическое сокращение контекста» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Epic: Умное управление контекстом (Semantic Truncation) в `toolsy`

**Статус:** Approved for Implementation after scope correction
**Тип:** Feature / Orchestrator Contract
**Цель:** добавить dependency-free механизм семантического сжатия истории диалога для оркестраторов, построенных вокруг `toolsy`, не ломая текущие границы ядра и не подменяя уже существующую output-truncation middleware.

## 0. Уточнения по текущему коду `toolsy`

Ниже перечислены факты о репозитории, которые являются частью задачи и меняют исходную формулировку.

1. В текущем root package `toolsy` **нет** стандартного типа истории диалога:
   - нет `toolsy.Message`, `ChatMessage`, `Tokenizer` или встроенного LLM runtime pipeline;
   - `Session`/`SessionTrack` учитывают только число шагов (`ToolCall`), но не хранят chat history.
2. Текущий `toolsy.Middleware` имеет контракт `func(Tool) Tool` и оборачивает только `Tool.Execute(...)`.
   - Такой middleware видит `RunContext`, `ToolInput` и выходные `Chunk`;
   - он **не имеет доступа** к массиву диалоговых сообщений, поэтому исходная идея реализовать feature как обычный root-level `toolsy.Middleware` в лоб некорректна.
3. В корне уже существует `WithTruncation(maxRunes, ...TruncationOption)`.
   - Эта middleware режет **выходной payload tool chunks** (`Chunk.Data`) по rune count;
   - она не имеет отношения к chat history и не должна менять семантику;
   - новый feature не должен переиспользовать это имя, текущий `TruncationOption` или ломать существующие тесты `middleware_truncation_test.go`.
4. В root module нет OpenTelemetry-зависимостей.
   - Tracing уже вынесен в отдельный модуль `ext/toolsyotel`;
   - следовательно, требование про OTel-спан для semantic truncation нельзя реализовывать через прямой импорт `go.opentelemetry.io/*` в корневой `go.mod`.
5. В кодовой базе нет существующего token counter abstraction.
   - Подсчет токенов должен приходить через Inversion of Control, так же как budget/retry/credentials и другие runtime policy pieces.

## 1. Executive Decisions

1. Данный feature реализуется **не как существующий `toolsy.Middleware`**, а как отдельный dependency-free helper/contract для работы с history slice перед запросом к LLM.
2. Название `WithSemanticTruncation(...)` в текущем состоянии репозитория вводит в заблуждение, потому что у `toolsy` уже есть middleware с другой семантикой.
   - Рекомендуемая форма API: `ApplySemanticTruncation(...)`, `CompressHistory(...)` или аналогичный helper;
   - если все же нужен middleware-style API, он должен быть частью **нового chat-context pipeline**, а не существующего `Tool` middleware.
3. Для semantic truncation нужен отдельный набор опций (`SemanticTruncationOption` или аналог), а не переиспользование текущего `TruncationOption`.
4. Если задача вводит concrete message type, он обязан быть dependency-free и содержать достаточно метаданных для защиты границ tool turns.
5. Observability должна быть split by layers:
   - core/helper слой считает токены, делает summary и возвращает report;
   - `ext/toolsyotel` или внешний orchestrator открывает span и пишет trace attributes по данным этого report.
6. Поскольку в репозитории нет built-in agent builder, deliverable этой задачи должен включать не "магическую интеграцию в несуществующий pipeline", а:
   - точный core contract;
   - helper implementation;
   - тесты;
   - recipe/documentation для внешнего orchestrator integration.

## 2. Архитектурный контракт (Dependency-Free Core)

### 2.1. Обязательные абстракции

Минимально задача должна ввести два IoC-контракта:

```go
type TokenCounter[T any] interface {
    Count(ctx context.Context, history []T) (int, error)
}

type ContextSummarizer[T any] interface {
    Summarize(ctx context.Context, history []T) ([]T, error)
}
```

Если generic API окажется слишком тяжелым для публичного контракта, допустим concrete dependency-free message type, но тогда он становится частью задачи.

### 2.2. Если вводится concrete message type

Concrete message type обязан содержать минимум:

```go
type ContextMessage struct {
    Role       string         // system, user, assistant, tool
    Kind       string         // regular, summary, tool_call, tool_result
    Content    string
    ToolCallID string         // корреляция tool_call <-> tool_result
    Metadata   map[string]any // опционально
}
```

Без `Role` и корреляции `ToolCallID` требование "не разрывать ToolCall -> ToolResult" невыполнимо.

### 2.3. Рекомендуемая форма API

Базовый helper должен быть ближе к pure function, чем к runtime middleware:

```go
func ApplySemanticTruncation[T any](
    ctx context.Context,
    history []T,
    maxTokens int,
    counter TokenCounter[T],
    summarizer ContextSummarizer[T],
    opts ...SemanticTruncationOption[T],
) (out []T, report SemanticTruncationReport, err error)
```

### 2.4. Report для observability и fallback semantics

Core/helper слой должен возвращать structured report, не таща в root OTel:

```go
type SemanticTruncationReport struct {
    Applied                 bool
    FallbackUsed            bool
    SummarizerFailed        bool
    TokensBefore            int
    TokensAfter             int
    MessagesCompressedCount int
}
```

Это обязательная часть задачи, потому что без report внешний tracing layer не сможет корректно зафиксировать "summary failed, mechanical fallback succeeded".

## 3. Алгоритм работы

1. Helper считает размер всей истории через `TokenCounter`.
2. Если `currentTokens <= maxTokens`, история возвращается без изменений.
3. Из истории определяется compressible prefix:
   - базовый системный промпт, если он есть, не сжимается;
   - свежий tail остается нетронутым;
   - граница сжатия выбирается только по полным logical turns.
4. Старая часть истории передается в `summarizer.Summarize(ctx, oldHistory)`.
5. Summary-вставка происходит:
   - сразу после первого системного сообщения, если оно есть;
   - иначе в начало history.
6. Untouched свежие сообщения сохраняют исходный порядок и исходные metadata.
7. Если `summarizer` вернул ошибку, helper **не должен ронять весь flow**, если после этого возможен безопасный fallback:
   - фиксируется `report.FallbackUsed = true`;
   - фиксируется `report.SummarizerFailed = true`;
   - применяется boundary-safe mechanical truncation по logical turns.
8. Если summary успешно построен, но итоговая история все еще превышает `maxTokens`, helper обязан сделать второй pass boundary-safe mechanical truncation.
9. Input slice не должен мутироваться in-place.
   - функция должна возвращать новый slice или defensive copy для изменяемых участков.

## 4. Observability и OTel

### 4.1. Ограничение по слою

Прямой OTel-код не должен попадать в root module `toolsy`.

### 4.2. Правильная интеграция

Если observability обязательна в рамках epic, то она реализуется в одном из двух допустимых вариантов:

1. В `ext/toolsyotel` добавляется wrapper/helper, который вызывает core `ApplySemanticTruncation(...)`, создает span `toolsy.semantic_truncation` и записывает атрибуты из `SemanticTruncationReport`.
2. Либо tracing остается обязанностью внешнего orchestrator, но core report обязан содержать все данные для такого трейсинга.

### 4.3. Span semantics

Спан `toolsy.semantic_truncation` должен содержать как минимум:

- `toolsy.truncation.tokens_before`
- `toolsy.truncation.tokens_after`
- `toolsy.truncation.messages_compressed_count`
- `toolsy.truncation.fallback_used`

Если summarizer упал, но mechanical fallback спас запрос:

- span помечается статусом `Error`;
- основной execution flow не должен падать только из-за недоступности summarizer;
- caller получает успешный результат helper-а и report с `FallbackUsed=true`.

## 5. Edge Cases и обязательные правила

1. **Не разрезать tool turns.**
   - Нельзя оставлять `tool_call` без соответствующего `tool_result`;
   - если current message contract не позволяет это определить, задача считается неполной и должна сначала добавить корреляционные поля.
2. **Не ломать provider-specific order жестким хардкодом в core.**
   - `toolsy` должен оставаться provider-agnostic;
   - если нужна валидация финальной последовательности под Anthropic/Gemini, она должна делаться через injected policy/validator либо на стороне orchestrator.
3. **Пустой или бесполезный summary** не считается успешным.
   - если summarizer вернул пустой slice, helper обязан перейти на mechanical fallback.
4. **Double overflow** обязателен к покрытию тестом.
   - summary может оказаться слишком длинным; helper все равно обязан уложить результат под лимит.
5. **Некорректная конфигурация** (`maxTokens <= 0`, `counter == nil`, `summarizer == nil`) должна давать предсказуемую hard error.
6. **Нет compressible prefix**:
   - если вся история уже состоит из защищенного system prompt и свежего tail, helper возвращает history как есть и не вызывает summarizer.

## 6. Out of Scope

1. Изменение текущей семантики `WithTruncation(...)`.
2. Ретрофит `Session` в chat-history storage.
3. Добавление provider SDK (`openai`, `anthropic`, `genai`) в root module.
4. Добавление OTel-зависимостей в корневой `go.mod`.
5. Реализация полноценного agent runner внутри `toolsy` только ради этой задачи.

## Definition of Done (Критерии приемки)

1. Существующая middleware `WithTruncation(...)` и ее тесты остаются без регрессий.
2. Появляется dependency-free contract/helper для semantic history compression, совместимый с текущими границами репозитория.
3. Написаны unit-тесты, доказывающие:
   - нормальный path с успешным summary;
   - fallback path при ошибке summarizer;
   - double overflow path;
   - сохранение порядка свежих сообщений;
   - запрет разрыва `tool_call -> tool_result`;
   - отсутствие in-place мутации входного slice.
4. Если вводится concrete message type, он документирован и содержит поля, достаточные для boundary-safe truncation.
5. Если observability остается в scope, она реализована вне root module (`ext/toolsyotel` или orchestrator wrapper) и покрыта отдельными тестами.
6. В документации явно описано, что `toolsy` сам не хранит историю диалога и не имеет встроенного agent pipeline; интеграция semantic truncation выполняется на стороне orchestrator-а.
7. `make test` из корня workspace остается зеленым.
~~~~

</details>

## Критерии готовности

См. раздел «Definition of Done (Критерии приемки)» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/7e16cbc98b93c80792c5167819f658c9ca087006). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/docs/task18.md`. Архивный текст, команды автоматически не выполнять.

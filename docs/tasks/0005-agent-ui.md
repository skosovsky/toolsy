---
id: 0005
title: "Agentic UI и устойчивость"
status: done
priority: medium
created: 2026-02-28
---

## Зачем

Проблема сейчас: Используется errgroup.WithContext(ctx), который отменяет ctx для всех горутин, если хотя бы одна вернула error.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
[TZ] Toolsy v2: Agentic UI, Resiliency & MCP Readiness
🎯 Цели релиза
Изоляция ошибок (Resiliency): Падение одного инструмента в батче не должно "убивать" контекст выполнения остальных. LLM должна получить текст ошибки и результаты успешных тулов.

Agentic UI (Observability): Поддержка промежуточных событий (progress) для трансляции статуса пользователю ("ищу...", "считаю...").

LLM Accuracy: Улучшенная генерация JSON Schema через рефлексию Go-тегов (description, enum), чтобы LLM реже ошибалась в аргументах.

MCP Proxy: Нативная поддержка инструментов с поздним связыванием (Late-bound), схемы которых приходят извне (от MCP-серверов).

🛠 Этап 1: Богатый Chunk и Progress Events (Обновление модели)
Файл: toolsy.go (или где определен Chunk)

Действия:
Обновить структуру Chunk, добавив типизацию событий и флаг ошибки.

Go
const (
    EventProgress = "progress" // Промежуточный статус для UI
    EventResult   = "result"   // Финальные данные (или чанк стрима)
)

type Chunk struct {
    CallID   string
    ToolName string
    Event    string         // EventProgress или EventResult
    Data     []byte         // Полезная нагрузка (текст, JSON, статус)
    IsError  bool           // true, если Data содержит текст ошибки
    Metadata map[string]any // Опционально: прогресс 0-100, скрытые ID и т.д.
}
(Breaking Change: все текущие адаптеры и тесты нужно будет обновить под новую структуру Chunk).

🛠 Этап 2: Изоляция ошибок в ExecuteBatchStream
Файл: registry.go (или где лежит ExecuteBatchStream)

Проблема сейчас: Используется errgroup.WithContext(ctx), который отменяет ctx для всех горутин, если хотя бы одна вернула error.

Действия:

Оставить errgroup (или использовать sync.WaitGroup), но не отменять общий контекст при ошибке отдельного инструмента.

Внутри горутины, выполняющей инструмент:

Вызвать тул.

Если тул вернул err != nil, не возвращать ошибку из горутины в errgroup.

Вместо этого — сгенерировать Chunk с ошибкой:

Go
if err != nil {
    yield(Chunk{
        CallID:   call.ID,
        ToolName: call.ToolName,
        Event:    EventResult,
        Data:     []byte(err.Error()),
        IsError:  true,
    })
}
Метод ExecuteBatchStream теперь возвращает error только в случае критических сбоев (например, контекст отменен снаружи), а локальные ошибки тулов уходят в поток (stream).

🛠 Этап 3: Генерация схем из тегов (schema.go)
Файл: schema.go

Действия:
В функции генерации схемы (там, где идет проход по reflect.StructField) добавить чтение новых тегов:

description:

Go
if desc := field.Tag.Get("description"); desc != "" {
    property["description"] = desc
}
enum:

Go
if enumStr := field.Tag.Get("enum"); enumStr != "" {
    // Разбиваем по запятой и добавляем массив в property["enum"]
    property["enum"] = strings.Split(enumStr, ",")
}
required: Оставить текущую логику (или если ее нет — по умолчанию делать все поля required, кроме тех, где есть omitempty в json теге).

🛠 Этап 4: Поддержка MCP Proxies (builder.go)
Файл: builder.go (или создать proxy.go)

Действия:
Реализовать функцию NewProxyTool для создания инструментов без статических Go-структур.

Go
// Handler принимает сырой JSON аргументов и yield func(Chunk) error (как в остальной библиотеке).
func NewProxyTool(name, description string, rawJSONSchema []byte, handler func(ctx context.Context, rawArgs []byte, yield func(Chunk) error) error, opts ...ToolOption) (Tool, error) {
    // ... парсит схему, компилирует через compileRawSchema; Parameters() возвращает shallow copy схемы (map[string]any)
}
В реализации Tool.Parameters() этот тул возвращает распарсенную rawJSONSchema как map[string]any (shallow copy), без генерации схемы через рефлексию.

✅ Definition of Done (Критерии приемки)
Модель: Chunk содержит поля Event, IsError и Metadata. Константы событий (progress, result) экспортированы.

Изоляция: В тестах написан кейс: запускаются 2 тула параллельно. Один сразу возвращает error, второй работает 100мс и возвращает успех. Тест проверяет, что ExecuteBatchStream не прервал второй тул, а в канал (или yield) пришел чанк с IsError: true для первого и успешный чанк для второго.

Схемы: В schema_test.go добавлен тест структуры с тегами `json:"status" enum:"ok,fail" description:"System status"`. Проверяется, что сгенерированная JSON Schema содержит ключи enum (с массивом) и description.

MCP Proxy: В тестах builder_test.go успешно создается NewProxyTool со статичной JSON-схемой, и при его вызове хэндлер получает сырые байты аргументов.

Совместимость: Зависимости не добавлены (zero-dependency). Все внутренние тесты и примеры обновлены под новую сигнатуру Chunk.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/64aae9a61287f4b1f559d63ae7494b9a8f906645). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/docs/task5.md`. Архивный текст, команды автоматически не выполнять.

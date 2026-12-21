---
id: 0004
title: "Потоковая выдача"
status: done
priority: medium
created: 2026-02-28
---

## Зачем

Добавить новый конструктор в builder.go для инструментов, которые хотят писать в поток, но сохраняют Layer-1 и Layer-2 валидацию аргументов (Extractor).

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
[Feature] Универсальный стриминг (Streaming) для инструментов
🎯 Мотивация
Синхронное выполнение Execute блокирует весь пайплайн до полного завершения работы инструмента. Для тяжелых задач (поиск в RAG, выполнение кода, генерация отчетов) это приводит к плохому UX: пользователь и LLM не видят прогресса.
Нам нужна возможность отправлять промежуточные результаты (chunks, progress events) в реальном времени.

Поскольку мы не связаны легаси, мы меняем базовый контракт Tool. Вместо возврата готового массива байт, инструмент будет "пушить" данные через callback-функцию yield. Это делает библиотеку 100% универсальной: простые инструменты будут вызывать yield один раз, а стриминговые — многократно.

🏗 Архитектура (Всё есть поток)
Мы обновляем главный интерфейс библиотеки:

Go
// Было:
// Execute(ctx context.Context, argsJSON []byte) ([]byte, error)

// Стало:
type Tool interface {
	Name() string
	Description() string
	Schema() map[string]any

	// Execute выполняет инструмент и передает результаты через функцию yield.
	// Инструмент может вызывать yield один раз (для простых ответов)
	// или многократно (для стриминга чанков/событий).
	Execute(ctx context.Context, argsJSON []byte, yield func(chunk []byte) error) error
}
📝 Техническое задание (Шаги реализации)
Шаг 1. Обновление базового интерфейса и Registry

В файле tool.go (или где лежит интерфейс Tool) изменить сигнатуру метода Execute.

В registry.go обновить метод Execute у реестра. Теперь реестр тоже должен принимать yield от вызывающего кода (раннера) и прокидывать его в инструмент:

Go
func (r *Registry) Execute(ctx context.Context, name string, argsJSON []byte, yield func([]byte) error) error
Шаг 2. Адаптация статического NewTool (Адаптер 1-к-1)

Текущие пользователи NewTool[T, R] не должны переписывать свои простые функции func(ctx, args) (res, err). Мы просто меняем внутреннюю обертку execute в builder.go.

Внутри NewTool после получения результата бизнес-логики (fn), мы маршалим его и вызываем yield ровно один раз.

Go
// Внутри NewTool:
execute := func(ctx context.Context, argsJSON []byte, yield func([]byte) error) error {
    // ... валидация ...
    res, err := fn(ctx, parsedArgs)
    if err != nil { return classifyError(err) }

    b, err := json.Marshal(res)
    if err != nil { return &SystemError{Err: err} }

    return yield(b) // Отдаем единственный чанк
}
Шаг 3. Создание NewStreamTool (Типизированный стриминг)

Добавить новый конструктор в builder.go для инструментов, которые хотят писать в поток, но сохраняют Layer-1 и Layer-2 валидацию аргументов (Extractor).

Go
// NewStreamTool создает строго типизированный инструмент со стримингом ответа.
func NewStreamTool[T any](
	name, description string,
	fn func(ctx context.Context, args T, yield func(chunk []byte) error) error,
	opts ...ToolOption,
) (Tool, error) {
    // Логика идентична NewTool, но бизнес-функция напрямую получает yield.
    // Если функция возвращает ошибку, она оборачивается (System/Client Error).
}
Шаг 4. Обновление NewDynamicTool (Динамический стриминг)

В файле dynamic.go изменить сигнатуру бизнес-функции, которую передает пользователь, чтобы она тоже поддерживала yield. Это даст максимальную гибкость для рантайм-интеграций (например, стриминг ответа от стороннего API).

Go
func NewDynamicTool(
	name, description string,
	schemaMap map[string]any,
	fn func(ctx context.Context, argsJSON []byte, yield func([]byte) error) error,
	opts ...ToolOption,
) (Tool, error)
Шаг 5. Документация и Тесты

Добавить stream_test.go (или расширить builder_test.go):

TestNewStreamTool_Success: Убедиться, что инструмент может вызвать yield 3 раза, и вызывающая сторона (раннер) получит все 3 чанка.

TestNewStreamTool_YieldError: Если yield возвращает ошибку (например, клиент закрыл соединение), инструмент должен корректно прерваться и вернуть ошибку наверх.

В README.md полностью переписать примеры вызова Tool.Execute и добавить раздел "Streaming Responses" с примером использования NewStreamTool.

✅ Definition of Done
Базовый интерфейс Tool изменен: Execute больше не возвращает []byte, а использует паттерн yield.

Конструктор NewTool адаптирован под новый интерфейс (работает без изменений сигнатуры пользовательской функции).

Добавлен NewStreamTool для нативного стриминга.

NewDynamicTool обновлен для поддержки стриминга сырых байт.

Линтер зеленый, тесты проходят.

Контракт обработки ошибок (Client/System Error) сохранен для всех сценариев.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/f68520e4b0aeeaa9a71b836dc5dedaa9c8c5ac19). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/docs/task4.md`. Архивный текст, команды автоматически не выполнять.

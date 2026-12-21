---
id: 0002
title: "Динамические инструменты"
status: done
priority: medium
created: 2026-02-28
---

## Зачем

Позволить приложению регистрировать инструмент по схеме, известной только во время выполнения.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
[Feature] Реализация Dynamic Tools (Инструменты в рантайме)
🎯 Мотивация
Текущий API toolsy.NewTool[T, R] требует знания типов аргументов и ответов на этапе компиляции. Для сложных Enterprise-сценариев (например, когда ИИ-агент читает OpenAPI спецификацию Swagger и "на лету" учится вызывать API клиники) нужны Динамические Инструменты.

В таких сценариях у нас нет Go-структур. Есть только сырая JSON-схема (полученная из сети/БД) и универсальная функция-обработчик (например, делающая HTTP-запрос).

Мы создаем NewDynamicTool, который позволит регистрировать такие инструменты, при этом сохраняя главную фичу toolsy — автоматическую валидацию аргументов перед вызовом бизнес-логики.

🏗 Архитектура (DRY & Zero Legacy)
Поскольку мы можем менять внутренности, мы не будем плодить сущности (StaticTool, DynamicTool). В toolsy уже есть неэкспортируемая структура tool (в builder.go). Мы сделаем её универсальным носителем.

Оба конструктора (NewTool и NewDynamicTool) будут возвращать один и тот же интерфейс Tool и использовать одну и ту же внутреннюю структуру tool.

Контракты:

NewTool[T, R] — работает через Extractor[T], делает Layer 1 + Layer 2 валидацию, парсит в T, возвращает R.

NewDynamicTool — принимает готовую map[string]any, компилирует её, делает только Layer 1 валидацию (проверку по JSON Schema), передает в бизнес-логику сырые []byte.

📝 Техническое задание (Шаги реализации)
Шаг 1. Экспорт функции компиляции схемы

В файле schema.go у нас уже есть логика компиляции схем (через jsonschema.Compiler). Чтобы не дублировать код компиляции в NewDynamicTool, нужно вынести компиляцию сырой map[string]any в отдельную внутреннюю функцию:

Go
// В schema.go (или validation.go)
func compileRawSchema(schemaMap map[string]any) (*jsonschema.Schema, error) {
    b, err := json.Marshal(schemaMap)
    if err != nil {
        return nil, err
    }
    c := jsonschema.NewCompiler()
    c.Draft = jsonschema.Draft202012
    if err := c.AddResource("schema.json", bytes.NewReader(b)); err != nil {
        return nil, err
    }
    return c.Compile("schema.json")
}
(Убедиться, что Extractor под капотом использует этот же хелпер).

Шаг 2. Реализация NewDynamicTool

В файле builder.go (или новом dynamic.go) создать конструктор для рантайм-тулзов. Он должен обязательно компилировать переданную схему, чтобы защитить функцию пользователя от кривых JSON-ов от LLM.

Go
// NewDynamicTool создает инструмент "на лету" из сырой JSON-схемы.
// Полезно для интеграции сторонних API по спецификациям (например, OpenAPI).
func NewDynamicTool(
	name, description string,
	schemaMap map[string]any,
	fn func(ctx context.Context, argsJSON []byte) ([]byte, error),
) (Tool, error) {
    // 1. Компилируем переданную схему для рантайм-валидации
	compiled, err := compileRawSchema(schemaMap)
	if err != nil {
		return nil, fmt.Errorf("failed to compile dynamic schema: %w", err)
	}

    // 2. Формируем безопасный пайплайн выполнения
	execute := func(ctx context.Context, argsJSON []byte) ([]byte, error) {
		var v any
		if err := json.Unmarshal(argsJSON, &v); err != nil {
			return nil, &ClientError{Reason: "json parse error: " + err.Error()}
		}

		// Обязательная Layer 1 валидация
		if err := validateAgainstSchema(compiled, v); err != nil {
			return nil, err // Возвращает ClientError
		}

		// Вызов рантайм-логики
		return fn(ctx, argsJSON)
	}

    // 3. Возвращаем переиспользуемую внутреннюю структуру
	return &tool{
		name:        name,
		description: description,
		schema:      maps.Clone(schemaMap), // Защита от мутаций
		execute:     execute,
	}, nil
}
Шаг 3. Документация и Тесты

Добавить dynamic_test.go:

TestNewDynamicTool_Success: Передать валидную схему, вызвать Execute с валидным JSON (должно пройти).

TestNewDynamicTool_ValidationError: Вызвать Execute с JSON, где не хватает required поля (должен вернуть ClientError).

TestNewDynamicTool_InvalidSchema: Передать в конструктор кривую мапу (должен вернуть ошибку на этапе создания NewDynamicTool).

В README.md добавить раздел Dynamic Tools (Runtime API Integration) с примером регистрации инструмента из Swagger.

✅ Definition of Done
Реализован NewDynamicTool, не ломающий и не дублирующий интерфейс Tool.

Динамические инструменты автоматически валидируют входящий JSON от LLM по переданной схеме, возвращая стандартный toolsy.ClientError при нарушениях (соблюден DRY по обработке ошибок).

Тесты успешно проходят, линтер зеленый.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/4a9fc823ad0834e4b62b6bbc1691c11af242dc96). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/docs/task2.md`. Архивный текст, команды автоматически не выполнять.

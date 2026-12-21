---
id: 0001
title: "Реестр пользовательских типов"
status: done
priority: medium
created: 2026-02-28
---

## Зачем

Реализовать функцию, которая позволяет зарегистрировать маппинг. Функция принимает пустой инстанс типа (для захвата reflect.Type), целевой JSON-тип (обычно "string" или "number") и опциональный формат.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
[Feature] Inversion of Control: Глобальный реестр кастомных типов для генератора JSON Schema
🎯 Зачем мы это делаем (Мотивация)
Генерация JSON Schema на основе Go-структур работает через рефлексию. По умолчанию библиотека рефлексии строго следует базовым типам Go. Это приводит к критической проблеме (CRITICAL-1 в ревью): тип uuid.UUID под капотом является массивом [16]byte, и в JSON Schema он экспортируется как массив чисел. LLM не умеют генерировать такие массивы — им нужна обычная строка с форматом uuid. Аналогичная проблема возникает с типами для денег (например, shopspring/decimal), IP-адресами или кастомными типами даты.

Почему нельзя просто захардкодить проверку на uuid внутри toolsy?
Если мы пропишем if t.PkgPath() == "github.com/google/uuid" прямо в ядре библиотеки, мы нарушим принцип Open/Closed. Библиотека toolsy станет "знать" о сторонних пакетах. Завтра нам понадобится поддержка Decimal, послезавтра — net.IP. Разработчикам придется каждый раз выпускать новую версию toolsy, играя в "ударь крота" с новыми типами.

Архитектурное решение (Inversion of Control):
Мы делаем библиотеку toolsy абсолютно слепой и агностичной к домену. Вместо хардкода мы предоставляем публичный API (RegisterType), с помощью которого приложение-потребитель (consumer-cff24) само "учит" библиотеку тому, как мапить его специфичные бизнес-типы в простые JSON-примитивы. Это делает toolsy универсальной и готовой к любым типам данных без изменения исходного кода ядра.

📝 Техническое задание (Шаги реализации)
Все изменения производятся в репозитории toolsy, преимущественно в файле schema.go.

Шаг 1. Создание потокобезопасного реестра

В файле schema.go (или в новом файле registry_types.go) добавить глобальную мапу для хранения маппингов типов и мьютекс для защиты от состояний гонки.

Go
var (
	customTypesMu sync.RWMutex
	customTypes   = make(map[reflect.Type]*invopop.Schema)
)
Шаг 2. Публичный API RegisterType

Реализовать функцию, которая позволяет зарегистрировать маппинг. Функция принимает пустой инстанс типа (для захвата reflect.Type), целевой JSON-тип (обычно "string" или "number") и опциональный формат.

Go
// RegisterType registers a custom JSON Schema mapping for a specific Go type.
// It allows consumers to override how complex types (like UUIDs or Decimals)
// are presented to the LLM. Must be called during application initialization.
func RegisterType(emptyInstance any, jsonType, format string) {
	customTypesMu.Lock()
	defer customTypesMu.Unlock()

	customTypes[reflect.TypeOf(emptyInstance)] = &invopop.Schema{
		Type:   jsonType,
		Format: format,
	}
}
Шаг 3. Подключение реестра к рефлектору и фикс $ref

В функции generateSchema[T] (файл schema.go) необходимо:

Выключить генерацию ссылок $ref (решение проблемы CRITICAL-2 из код-ревью), чтобы все структуры инлайнились — это требование LLM-провайдеров.

Настроить r.Mapper на чтение из нашего нового глобального реестра.

Go
func generateSchema[T any](strict bool) (map[string]any, *jsonschema.Schema, error) {
	r := &invopop.Reflector{
		DoNotReference: true, // CRITICAL-2 Fix: Запрещаем $ref и $defs
	}

	// CRITICAL-1 Fix: Читаем переопределения из глобального реестра
	r.Mapper = func(t reflect.Type) *invopop.Schema {
		customTypesMu.RLock()
		defer customTypesMu.RUnlock()

		if s, ok := customTypes[t]; ok {
			// Возвращаем копию, чтобы избежать мутации в invopop
			return &invopop.Schema{
				Type:   s.Type,
				Format: s.Format,
			}
		}
		return nil
	}

	// ... остальной код (r.Reflect) ...
}
Шаг 4. Документация и Тесты

Добавить unit-тест TestRegisterType в schema_test.go.

Создать кастомный тип (например, type MyMoney struct{ amount int }).

Вызвать RegisterType(MyMoney{}, "number", "decimal").

Сгенерировать схему для структуры, содержащей MyMoney.

Проверить, что в схеме сгенерировалось { "type": "number", "format": "decimal" }, а не объект или массив.

Добавить пример использования RegisterType в README.md библиотеки toolsy в раздел "Custom Type Mappings".

✅ Definition of Done (Критерии приемки)
В toolsy отсутствует жесткая привязка к пакету github.com/google/uuid.

В сгенерированной схеме (Extractor.Schema()) больше не появляются конструкции $ref и $defs (все типы разворачиваются inline).

Добавленный TestRegisterType успешно проходит.

Разработчик приложения может успешно вызвать toolsy.RegisterType(uuid.UUID{}, "string", "uuid") на этапе инициализации (в main.go или init()).
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/6bbcc7de9dc27b8ede80365c5d3c1f7a84bd293a). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/docs/task1.md`. Архивный текст, команды автоматически не выполнять.

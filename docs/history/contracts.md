# Трансляторы контрактов

Исторический проект из `contracts.md`. Версия не указана. Адреса и примеры доступа обезличены.
Сигнатуры и ограничения могли измениться. Для разработки см. [действующую документацию](../public-api-contracts.md).

~~~~text
Техническое Задание (ТЗ): Трансляторы Интерфейсов (contracts/)
1. Архитектурное позиционирование
Расположение: Изолированные модули внутри github.com/skosovsky/toolsy/contracts/....

Изоляция зависимостей (Crucial): Каждый транслятор обязан иметь свой собственный go.mod. Пользователь, которому нужен только Swagger, не должен скачивать мегабайты зависимостей gRPC или парсеров GraphQL.

Принцип работы: Чтение схемы → Маппинг типов (Protobuf/GraphQL/OpenAPI → JSON Schema) → Генерация toolsy.Tool → Исполнение запроса (HTTP/gRPC) в рантайме.

2. Структура директории
Plaintext
contracts/
├── openapi/
│   ├── go.mod               // Зависит от toolsy и легковесного парсера (напр. kin-openapi)
│   ├── parser.go            // Преобразование OpenAPI 3.x в []toolsy.Tool
│   ├── executor.go          // Выполнение HTTP-запросов
│   └── filter.go            // Логика фильтрации (allowlist/denylist)
├── graphql/
│   ├── go.mod               // Зависит от toolsy
│   ├── introspection.go     // Выполнение Introspection Query
│   └── mapper.go            // GraphQL Types -> JSON Schema
└── grpc/
    ├── go.mod               // Зависит от toolsy, grpc-go и protobuf
    ├── reflection.go        // Клиент gRPC Server Reflection
    └── dynamic_call.go      // Динамический вызов методов (grpcdynamic)
3. Детализация модулей
3.1. Модуль contracts/openapi (Swagger / REST)

Самый востребованный транслятор. Берет swagger.json или openapi.yaml и превращает эндпоинты в тулы.

Ключевые требования:

Маппинг схем: Транслятор должен брать parameters (query, path) и requestBody из спецификации и сливать их в единую InputSchema для LLM.

Безопасность (Filtering): Нельзя отдавать LLM весь API. Нужна фильтрация по HTTP-методам (только GET) или по тегам (например, разрешить только тег ai-safe).

Авторизация: Инъекция токенов/заголовков в рантайме.

API Фасада (openapi/parser.go):

Go
package openapi

import "github.com/skosovsky/toolsy"

type Options struct {
    HTTPClient    *http.Client
    BaseURL       string
    AuthHeader    string // например, "Bearer <token>"
    AllowedTags   []string // Разрешить эндпоинты только с этими тегами
    AllowedMethods []string // например, []string{"GET", "POST"}
}

// ParseURL скачивает спеку, парсит её и возвращает готовые инструменты.
func ParseURL(ctx context.Context, specURL string, opts Options) ([]toolsy.Tool, error) {
    // 1. Скачать и распарсить OpenAPI 3.x
    // 2. Отфильтровать эндпоинты по Options
    // 3. Для каждого эндпоинта вызвать toolsy.NewProxyTool (или NewDynamicTool)
    // 4. Внутри замыкания execute:
    //    - Собрать URL (подставить path parameters)
    //    - Сделать http.Do()
    //    - Вернуть JSON ответ через yield(EventResult)
}
3.2. Модуль contracts/graphql

GraphQL имеет встроенный механизм Introspection — сервер сам может рассказать о своих типах и мутациях.

Ключевые требования:

Динамическое исследование: Транслятор отправляет стандартизированный Introspection Query на эндпоинт и получает схему.

Архитектура инструментов: Создавать один гигантский тул execute_graphql — плохая практика (LLM часто путается в синтаксисе GraphQL). Правильный подход 2026 года: транслятор должен создать отдельный toolsy.Tool для каждого корневого Query и Mutation.

Пример: Мутация createUser(name: String!, age: Int!) превращается в тул graphql_createUser со схемой {"name": "string", "age": "integer"}.

API Фасада (graphql/introspection.go):

Go
package graphql

type Options struct {
    AuthHeader string
    Operations []string // "query", "mutation" (запретить мутации для read-only агентов)
}

// Introspect подключается к GraphQL API, читает схему и генерирует тулы.
func Introspect(ctx context.Context, endpoint string, opts Options) ([]toolsy.Tool, error) {
    // 1. Отправляем Introspection запрос.
    // 2. Проходим по `__schema.types`.
    // 3. Для каждого Query/Mutation генерируем toolsy.NewProxyTool.
    // 4. Внутри execute:
    //    - Собираем валидный GraphQL-запрос (AST) из JSON-аргументов от LLM.
    //    - Отправляем POST на endpoint.
}
3.3. Модуль contracts/grpc

Для внутренних микросервисных архитектур (High-Performance Enterprise).

Ключевые требования:

gRPC Reflection: Использование пакета google.golang.org/grpc/reflection/grpc_reflection_v1alpha. Агенту нужен только адрес сервера (без .proto файлов).

Динамический маппинг: LLM не умеет говорить на бинарном Protobuf. Транслятор должен:

Превратить Protobuf Message (входной) в JSON Schema.

Во время вызова: десериализовать JSON от LLM → динамически создать Protobuf Message → отправить по gRPC → получить ответ → конвертировать обратно в JSON для LLM.

API Фасада (grpc/reflection.go):

Go
package grpc

type Options struct {
    DialOptions []grpc.DialOption
    Services    []string // Ограничить список сервисов для безопасности
}

// ConnectAndReflect подключается к gRPC серверу с включенным Reflection.
func ConnectAndReflect(ctx context.Context, target string, opts Options) ([]toolsy.Tool, error) {
    // 1. Устанавливаем grpc.Dial.
    // 2. Вызываем ServerReflectionInfo.
    // 3. Получаем FileDescriptorProtos.
    // 4. Для каждого rpc метода создаем toolsy.NewProxyTool.
    // 5. Внутри execute используем grpcdynamic.Stub для вызова метода без кодогенерации!
}
4. Общие требования к слою contracts/ (Отказоустойчивость и UX)
Санитизация имен: LLM-провайдеры (OpenAI, Anthropic) жестко ограничивают имена инструментов (обычно ^[a-zA-Z0-9_-]{1,64}$). Трансляторы должны автоматически "причесывать" имена.

OpenAPI: GET /api/v1/users/{id}/profile → get_api_v1_users_id_profile.

Усечение контента (Content Truncation): Если REST API возвращает массив из 10 000 пользователей, это взорвет контекст LLM (Out of Tokens). Трансляторы HTTP/gRPC-ответов должны иметь защиту: если ответ больше N байт, обрезать его и добавлять предупреждение [Truncated. Use pagination or filters.].

Проброс контекста (context.Context): Отмена выполнения инструмента в ядре toolsy должна мгновенно обрывать исходящие HTTP/gRPC запросы внутри транслятора.

5. Developer Experience (DX) — Как это выглядит для пользователя
Этот пример для README.md в корне репозитория показывает, почему архитектура toolsy гениальна. Пользователь собирает Агента, который ходит во внутренние и внешние API, за 20 строк кода:

Go
package main

import (
	"context"
	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/contracts/openapi"
	grpcc "github.com/skosovsky/toolsy/contracts/grpc"
)

func main() {
	ctx := context.Background()
	reg := toolsy.NewRegistry()

	// 1. Интеграция с внешней CRM по Swagger (разрешаем только чтение!)
	crmTools, _ := openapi.ParseURL(ctx, "https://crm.example.org/swagger.json", openapi.Options{
		AuthHeader:     "Bearer " + getSecret(),
		AllowedMethods: []string{"GET"}, // Безопасность из коробки
	})

	// 2. Интеграция с внутренним микросервисом (через gRPC Reflection)
	billingTools, _ := grpcc.ConnectAndReflect(ctx, "billing.example.org:50051", grpcc.Options{
		Services: []string{"Billing.ReadAPI"}, // Только API чтения баланса
	})

	// 3. Загружаем всё в ядро
	for _, t := range crmTools { reg.Register(t) }
	for _, t := range billingTools { reg.Register(t) }

	// Агент готов к работе с корпоративной инфраструктурой без кодогенерации!
}
~~~~

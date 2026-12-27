# Взаимодействие агентов

Исторический проект из `agents.md`. Версия не указана. Адреса и примеры доступа обезличены.
Сигнатуры и ограничения могли измениться. Для разработки см. [действующую документацию](../../agents/README.md).

~~~~text
Техническое Задание (ТЗ): Модуль мульти-агентного взаимодействия (Agent Protocol)
1. Архитектурное позиционирование и принципы
Расположение: Отдельный Go-модуль github.com/skosovsky/toolsy/agents.

Зависимости: Только стандартная библиотека Go (вкл. iter из Go 1.26+) и ядро github.com/skosovsky/toolsy.

Принцип "Agent-as-a-Tool": Ядро toolsy ничего не знает про агентов. Модуль agents выступает как фасад (Protocol Bridge), который транслирует REST/SSE-протокол удаленного субагента в стандартный интерфейс toolsy.Tool с использованием toolsy.NewProxyTool.

Стандарт: Реализация строго базируется на спецификации Agent Protocol (REST API + Server-Sent Events).

2. Структура пакета (agents/)
Plaintext
agents/
├── go.mod               // Зависит от ../ (toolsy core)
├── client.go            // REST HTTP-клиент, управление авторизацией
├── sse.go               // Парсер SSE с поддержкой Last-Event-ID (авто-реконнект)
├── protocol.go          // DTO структуры (Task, Step, Artifact)
└── delegate.go          // Логика конвертации (AsTool, AsBackgroundTool)
3. Протокол и DTO (protocol.go)
Структуры данных расширены для поддержки мультимодальных ответов (файлы, изображения).

Go
package agents

import "encoding/json"

// Task представляет задачу, назначенную агенту.
type Task struct {
	TaskID string          `json:"task_id"`
	Input  json.RawMessage `json:"input"` // Динамический JSON от Главного Агента
	Status string          `json:"status"` // "created", "running", "completed", "failed"
}

// Artifact представляет файл или данные, сгенерированные агентом.
type Artifact struct {
	ArtifactID string `json:"artifact_id"`
	FileName   string `json:"file_name"`
	MimeType   string `json:"mime_type,omitempty"` // например, "image/png"
	Data       string `json:"data,omitempty"`      // Base64 (если сервер отдает данные в ответе)
}

// Step представляет один шаг "внутреннего монолога" агента.
type Step struct {
	StepID    string     `json:"step_id"`
	TaskID    string     `json:"task_id"`
	Name      string     `json:"name"`
	Status    string     `json:"status"` // "running", "completed", "failed"
	IsLast    bool       `json:"is_last"`
	Output    string     `json:"output,omitempty"`
	Artifacts []Artifact `json:"artifacts,omitempty"` // Мультимодальный результат
}
4. Клиентский слой и Безопасность (client.go и sse.go)
Клиент должен поддерживать авторизацию и итераторы Go 1.24.

Go
type ClientOptions struct {
	BearerToken string
	HTTPClient  *http.Client
}

type Client struct {
	baseURL string
	opts    ClientOptions
}

// NewClient инициализирует клиента с поддержкой Functional Options (например, WithBearerToken).
func NewClient(baseURL string, opts ...func(*ClientOptions)) *Client { ... }

// CreateTask отправляет POST /ap/v1/agent/tasks
func (c *Client) CreateTask(ctx context.Context, input json.RawMessage) (*Task, error) { ... }

// CancelTask отправляет POST /ap/v1/agent/tasks/{task_id}/cancel
func (c *Client) CancelTask(ctx context.Context, taskID string) error { ... }

// StreamSteps подключается к GET /ap/v1/agent/tasks/{task_id}/steps?stream=true
// ТРЕБОВАНИЕ: Должен читать Last-Event-ID и делать авто-реконнект при обрыве TCP-соединения.
func (c *Client) StreamSteps(ctx context.Context, taskID string) iter.Seq2[Step, error] { ... }
5. Трансляция в Инструменты (delegate.go)
Метод делегирования больше не хардкодит схему, а принимает её извне, позволяя Оркестратору вызывать субагентов со сложными, многосоставными аргументами.

5.1. Синхронное делегирование со стримингом (AsTool)

Go
// AsTool создает инструмент для делегирования задачи.
// inputSchema — это JSON Schema, которая описывает, какие параметры Оркестратор должен передать субагенту.
func AsTool(name, description string, inputSchema []byte, client *Client) (toolsy.Tool, error) {
	return toolsy.NewProxyTool(name, description, inputSchema,
		func(ctx context.Context, args []byte, yield func(toolsy.Chunk) error) error {
			// args уже провалидирован ядром toolsy согласно inputSchema.
            // Передаем его субагенту напрямую как Task Input.
			task, err := client.CreateTask(ctx, args)
			if err != nil {
				return fmt.Errorf("agents: create task: %w", err)
			}

			// Гарантированное предотвращение "зомби-процессов"
			defer func() {
				if ctx.Err() != nil {
					_ = client.CancelTask(context.Background(), task.TaskID)
				}
			}()

			// Итерация по шагам (Go 1.24)
			for step, err := range client.StreamSteps(ctx, task.TaskID) {
				if err != nil {
					return fmt.Errorf("agents: stream error: %w", err)
				}

				if step.IsLast {
					// Парсим артефакты и склеиваем в Markdown (по аналогии с mcp/content.go)
					finalData := formatStepOutput(step.Output, step.Artifacts)
					return yield(toolsy.Chunk{
						Event: toolsy.EventResult,
						Data:  []byte(finalData),
					})
				}

				// Пробрасываем внутренний монолог субагента в UI
				err = yield(toolsy.Chunk{
					Event: toolsy.EventProgress,
					Metadata: map[string]any{
						"sub_agent_step": step.Name,
						"status":         step.Status,
					},
				})
				if err != nil {
					return err // Например, ErrStreamAborted
				}
			}

			return nil
		},
	)
}

// Вспомогательная функция для сборки текста + артефактов
func formatStepOutput(text string, artifacts []Artifact) string {
    // ... логика склейки (добавление Markdown для изображений data:image/png;base64,...)
}
5.2. Фоновое делегирование (AsBackgroundTool)

Go
// AsBackgroundTool запускает задачу и возвращает Оркестратору её TaskID,
// не дожидаясь завершения. Оркестратор может проверить статус другим тулом.
func AsBackgroundTool(name, desc string, schema []byte, client *Client) (toolsy.Tool, error) {
    // ... логика вызова CreateTask и мгновенный возврат ID
}
6. Требования к отказоустойчивости (Resilience)
Context Cancellation (Защита GPU): Если Главный Агент прерывает выполнение, срабатывает defer client.CancelTask(...). Субагент немедленно прекращает тратить ресурсы.

SSE Auto-Reconnect: Стриминг StreamSteps должен перехватывать ошибки io.EOF или разрывы сети. Если в последнем полученном событии был установлен id: ..., клиент обязан сделать новый HTTP-запрос с заголовком Last-Event-ID: <id>, чтобы продолжить чтение шагов с места обрыва (спецификация SSE).

Безопасная маршрутизация ошибок: Ошибки сети, ошибки парсинга и обрывы стриминга (например toolsy.ErrStreamAborted) перехватываются ядром toolsy и корректно оборачиваются (через механизм Chunk{IsError: true} или SystemError), чтобы LLM Главного Агента не упала в панику, а могла прочитать ошибку и принять решение.

7. Developer Experience (DX) — Пример использования
Go
package main

import (
	"context"
	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/agents"
)

func main() {
	reg := toolsy.NewRegistry()

	// 1. Инициализация клиента с токеном авторизации
	coderClient := agents.NewClient("https://agents.example.org/coder",
		agents.WithBearerToken("example-token"),
	)

	// 2. Схема с несколькими полями (не просто "input")
	schema := []byte(`{
		"type": "object",
		"properties": {
			"repository": {"type": "string", "description": "URL репозитория"},
			"bug_description": {"type": "string"}
		},
		"required": ["repository", "bug_description"]
	}`)

	// 3. Создание инструмента
	coderTool, _ := agents.AsTool(
		"delegate_to_coder",
		"Вызывает агента-разработчика для исправления багов в коде.",
		schema,
		coderClient,
	)

	reg.Register(coderTool)
	// toolsy готов маршрутизировать запросы, стримить прогресс и обрабатывать артефакты!
}
~~~~

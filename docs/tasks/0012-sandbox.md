---
id: 0012
title: "Исполнение кода и адаптеры песочниц"
status: done
priority: medium
created: 2026-03-21
---

## Зачем

Отделить запуск кода от выбора среды исполнения и ограничений ресурсов.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# 📄 Техническое Задание: `toolsy/exectool` и Sandbox Adapters

> **Note (RFC):** Этот документ описывает **начальный дизайн**. Актуальное поведение — в коде репозитория и в `godoc` пакетов (имена адаптеров короткие: `host`, `docker`, `e2b`, `starlark`, `wazero`, а не длинные префиксы из ранних набросков). Побуквенная синхронизация с кодом не является целью.

## 1. Ядро (Core Contracts)
**Путь:** `toolsy/exectool/sandbox.go` (и `toolsy/exectool/tool.go`)
**Зависимости:** Минимальный контракт в `sandbox.go` — стандартная библиотека Go (`context`, `errors`, `time`). Инструмент `New` в `tool.go` дополнительно использует `encoding/json` и пакет `toolsy`.

### 1.1. Базовые структуры
```go
package exectool

import (
	"context"
	"errors"
	"time"
)

var (
	ErrTimeout             = errors.New("execution timed out")
	ErrUnsupportedLanguage = errors.New("unsupported language for this sandbox")
	ErrSandboxFailure      = errors.New("sandbox internal failure")
)

// RunRequest описывает задачу на выполнение кода.
type RunRequest struct {
	Language string            // Язык программирования/скриптинга ("python", "bash", "starlark" и т.д.)
	Code     string            // Исходный код для выполнения
	Env      map[string]string // Переменные окружения (опционально)

	// Файлы, которые должны быть доступны скрипту (ключ - относительный путь, значение - байты)
	// Например: map[string][]byte{"data.csv": {...}}
	Files    map[string][]byte

	// Жесткий лимит на выполнение. Адаптер ОБЯЗАН прервать работу, если время вышло.
	Timeout  time.Duration
}

// RunResult содержит результаты выполнения кода.
type RunResult struct {
	Stdout   string
	Stderr   string
	ExitCode int           // 0 означает успех
	Duration time.Duration // Реальное время выполнения
}

// Sandbox — единый интерфейс для всех сред выполнения.
type Sandbox interface {
	// SupportedLanguages возвращает список языков, которые поддерживает данный адаптер.
	// Это нужно для автоматической генерации JSON Schema инструмента для LLM.
	SupportedLanguages() []string

	// Run выполняет код в изолированной (или нет) среде.
	Run(ctx context.Context, req RunRequest) (RunResult, error)
}
```

### 1.2. Интеграция с `toolsy`
Ядро должно предоставлять готовый инструмент, который принимает `Sandbox` и реализует интерфейс `toolsy.Tool`.

```go
// New создает стандартный инструмент для агента.
// Он сам генерирует JSON Schema, используя sandbox.SupportedLanguages() для поля "language".
// Timeout задается только через opts и не попадает в JSON Schema.
func New(sandbox Sandbox, opts ...Option) (toolsy.Tool, error) {
    // ...
}
```

---

## 2. Адаптеры (Sandboxes)

Каждый адаптер лежит в `toolsy/adapters/sandbox/<name>` и содержит свой `go.mod`.

### 🪓 2.1. Host Adapter (Локальное выполнение)
* **Путь:** `toolsy/adapters/sandbox/host`
* **Назначение:** CLI-утилиты, локальные помощники программиста.
* **Зависимости:** Помимо `os/exec` — контракт `exectool`, общий слой материализации файлов (`internal/sandboxfs`), стандартная библиотека (`os`, `bytes`, …).
* **Поддерживаемые языки:** Определяются конфигурацией (например, `bash`, `python`, `node`), адаптер просто вызывает бинарники с хоста.
* **Механика `Run`:**
  1. Создает временную директорию `os.MkdirTemp`.
  2. Записывает `req.Files` на диск во временную папку.
  3. Создает файл с кодом (например, `script.py`).
  4. Запускает `exec.CommandContext(ctx, "python3", "script.py")`.
  5. Перехватывает `Stdout` и `Stderr` через `bytes.Buffer`.
  6. После выполнения делает `os.RemoveAll` для временной директории.
* **Важно:** В документации к модулю должна быть огромная красная плашка **"DANGER: NO ISOLATION. USE ONLY WITH HUMAN-IN-THE-LOOP"**.
* **Платформы:** На Unix при таймауте завершается группа процессов; на Windows и других non-Unix средах полное убийство дерева процессов **намеренно best-effort** (ограничения `os/exec`); для продакшена LLM-кода предпочтительны `docker`, `wazero` или `e2b`.

### 🐍 2.2. Starlark Adapter (Встроенный скриптинг)
* **Путь:** `toolsy/adapters/sandbox/starlark`
* **Назначение:** Безопасные вычисления, фильтрация JSON, математика, трансформация данных.
* **Зависимости:** `go.starlark.net/starlark`
* **Поддерживаемые языки:** `["starlark"]`
* **Механика `Run`:**
  1. Инициализирует нить выполнения `starlark.Thread`.
  2. Перехватывает функцию `print` (перенаправляет в `RunResult.Stdout`).
  3. **Изоляция File System:** Не дает доступа к реальному диску. Вместо этого предоставляет встроенный модуль (например, `fs.read("data.csv")`), который читает данные строго из `req.Files` (из оперативной памяти).
  4. Если `req.Timeout` истек, использует механизм отмены внутри `starlark.Thread.Cancel`.
* **Важно:** `python` больше не публикуется как alias. Если нужен Python, его должен предоставлять отдельный runtime (`host`, `docker`, `e2b`).
* **Плюсы:** Старт за 1 миллисекунду, нулевой риск сломать хост-систему, не требует Docker.

### 📦 2.3. Wazero Adapter (WASM Изоляция)
* **Путь:** `toolsy/adapters/sandbox/wazero`
* **Назначение:** Быстрый запуск бинарных утилит (WASI) или парсеров в полной песочнице без Docker.
* **Зависимости:** `github.com/tetratelabs/wazero`
* **Поддерживаемые языки:** Задаются при создании адаптера, например `["jq"]` или `["rego"]`
* **Механика `Run`:**
  1. Адаптер принимает заранее подготовленный WASI guest interpreter и публикует его как один текстовый язык для LLM.
  2. `req.Code` записывается в `/workspace/main.code`.
  3. `req.Files` материализуются во временный workspace и монтируются в guest как `/workspace`.
  4. `wazero.Runtime` и guest execution используют один и тот же ограниченный `context`.
  5. Guest interpreter читает `/workspace/main.code`, пишет в `Stdout/Stderr`, а адаптер вызывает `_start()`.
* **Важно:** raw `wasm` не публикуется в generic `exec_code`, чтобы LLM не пыталась генерировать бинарник.

### 🐳 2.4. Docker Adapter (Тяжелая изоляция)
* **Путь:** `toolsy/adapters/sandbox/docker`
* **Назначение:** Выполнение кода со сложными зависимостями (например, Python с `numpy` или Node.js).
* **Зависимости:** `github.com/docker/docker/client`
* **Поддерживаемые языки:** Конфигурируется (по умолчанию `["python", "bash", "node"]`).
* **Конфигурация (Options):** `WithImageMapping(map[string]string{"python": "python:3.11-alpine"})`, `WithNetworkDisabled()`, `WithMemoryLimit(bytes)`.
* **Механика `Run`:**
  1. Создает эфемерный контейнер (без сети, если настроено).
  2. Имитирует файловую систему: упаковывает `req.Files` и `req.Code` в tar-архив и загружает в контейнер через `CopyToContainer`.
  3. Запускает контейнер (`ContainerStart`).
  4. Ждет завершения или отмены по `ctx.Done()` (в случае таймаута делает `ContainerKill`).
  5. Читает логи через `ContainerLogs` (мультиплексируя `stdout` и `stderr`).
  6. В defer гарантированно делает `ContainerRemove(force=true)` с bounded cleanup timeout.

### ☁️ 2.5. E2B Adapter (Cloud Sandbox API)
* **Путь:** `toolsy/adapters/sandbox/e2b`
* **Назначение:** Enterprise SaaS (где нельзя крутить Docker-in-Docker или рисковать серверами).
* **Зависимости:** transport-specific клиент внедряется через небольшой Go interface
* **Поддерживаемые языки:** `["python", "bash", "js", "go"]`
* **Механика `Run`:**
  1. Создает удаленную sandbox session через injected client.
  2. Загружает файлы: итерируется по `req.Files` и пишет их в `/workspace`.
  3. Вызывает выполнение: `session.StartAndWait(ctx, command, req.Env)`.
  4. Собирает `Stdout/Stderr` и закрывает песочницу `session.Kill()` с bounded cleanup timeout.
* **Важно:** `Runtime.Command` в v1 поддерживает только простой POSIX-style command line, где путь к script file присутствует ровно один раз как top-level argument. Wrapper forms вроде `sh -c 'python /workspace/main.py'` намеренно не поддерживаются.

---

## 3. Критические требования к реализации (DoD)

1. **Гарантия завершения (Leak Prevention):**
   Любой адаптер (особенно Docker и Host) ОБЯЗАН корректно обрабатывать `ctx.Done()`. Если LLM написала бесконечный цикл (`while True: pass`), и сработал `Timeout`, адаптер должен убить процесс (SIGKILL), удалить временные файлы/контейнеры и вернуть `ErrTimeout`.
2. **Безопасность типов:** Ядро не использует `interface{}`. Все данные гоняются в строках или байтах.
3. **Разделение Stdout / Stderr:**
   LLM-агент должен получать и то, и другое. Если `ExitCode != 0`, оркестратор (`flowy`) может автоматически сгенерировать промпт-ретрай для агента: *"Твой код упал с ошибкой в Stderr: <текст>. Исправь код"*.
4. **Конфигурация через дженерики/опции:**
   Адаптеры инициализируются через Functional Options, чтобы скрыть внутренности (пример для пакета `adapters/sandbox/docker` при импорте как `docker`):
   ```go
   dockerSandbox, err := docker.New(
       docker.WithMemoryLimit(256 * 1024 * 1024), // 256 MB
       docker.WithNetworkDisabled(),
   )
   ```

### Итог
Такая архитектура делает `toolsy/exectool` самым мощным и гибким инструментом для агентов в экосистеме Go. Пользователь сможет начать с дешевого локального `starlark`, а при масштабировании в продакшен просто подменить одну строчку инициализации на `e2b` или `docker`, не меняя ни байта бизнес-логики самого AI-агента.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

Введены exectool и пять реализаций в adapters/sandbox. В host, starlark, wazero, docker и e2b есть отдельные go.mod и тесты. Условия запуска Docker описаны в docs/verification.md. Работа с реальным аккаунтом E2B этой сверкой не проверялась.

История изменений — [c76ecb9](https://github.com/skosovsky/toolsy/commit/c76ecb9c6b089fd1a1ed7fd077dac5192c96c17b).

Источник: `.cursor/docs/task12.md`. Архивный текст, команды автоматически не выполнять.

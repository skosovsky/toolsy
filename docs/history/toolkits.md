# Наборы инструментов

Исторический проект из `toolskit.md`. Версия не указана. Адреса и примеры доступа обезличены.
Сигнатуры и ограничения могли измениться. Для разработки см. [действующую документацию](../architecture.md).

~~~~text
Архитектурное ТЗ: Директория toolkits/ (Umbrella Spec)
Это свод строгих правил, по которым будут создаваться все 12 тулкитов в нашей библиотеке.

1. Изоляция зависимостей
Правило: Каждый тулкит обязан иметь собственный go.mod.

Почему: Пользователь toolsy, которому нужен только toolkits/memory, не должен скачивать мегабайты зависимостей ragy, kin-openapi или драйверов для баз данных.

Структура:

Plaintext
toolkits/
├── memory/go.mod  (require: toolsy)
├── rag/go.mod     (require: toolsy, ragy)
└── prompts/go.mod (require: toolsy, prompty)
2. Единый паттерн API (Developer Experience)
Каждый тулкит предоставляет конструкторы с префиксом AsTool (возвращает 1 инструмент) или AsTools (возвращает массив).

Конструктор принимает бизнес-зависимость (интерфейс) и паттерн Functional Options для настройки.

Пример сигнатуры:

Go
func AsSearchTool(retriever ragy.Retriever, opts ...Option) (toolsy.Tool, error)
3. Отказоустойчивость и безопасность
Context: Все тулы принимают context.Context из ядра toolsy и обязаны пробрасывать его во все сетевые или дисковые вызовы.

Ошибки: Все ошибки оборачиваются с префиксом тулкита (например, fmt.Errorf("toolkit/rag: retrieve failed: %w", err)).

Усечение (Truncation): Если инструмент возвращает текст, который может быть бесконечным (скрапинг, большие документы из RAG), он обязан поддерживать опцию WithMaxBytes(n int).

Детальное ТЗ: Батч 1 (Ядро знаний и ролей)
Этот батч делает агента умным: дает ему долгосрочную память (RAG), возможность менять роли на лету (Prompts) и вести краткосрочные записи сессии (Memory).

Тулкит 1: toolkits/rag (Долгосрочная память)
Цель: Мост между LLM и библиотекой github.com/skosovsky/ragy.
Зависимости в go.mod: toolsy, ragy.

Инструменты (Tools):

search_knowledge_base

Описание: Ищет релевантную информацию в векторной базе данных (протоколы, документы, историю).

Схема входа (JSON Schema): {"query": "string"} (поисковый запрос).

Схема выхода: Markdown-текст со сниппетами и указанием источников (Source URI / Score).

Архитектура фасада (toolkits/rag/rag.go):

Go
package rag

import (
    "context"
    "github.com/skosovsky/toolsy"
    "github.com/skosovsky/ragy" // Используем интерфейсы твоего движка
)

// Retriever — минимальный интерфейс, который мы ожидаем от ragy
type Retriever interface {
    Retrieve(ctx context.Context, query string) ([]ragy.Document, error)
}

func AsSearchTool(name, description string, r Retriever, opts ...Option) (toolsy.Tool, error) {
    // 1. Создаем JSON Schema для аргумента "query"
    // 2. Внутри toolsy.NewProxyTool вызываем r.Retrieve(ctx, query)
    // 3. Форматируем массив ragy.Document в единый Markdown-текст с ссылками на источники.
    // 4. Возвращаем через yield(EventResult).
}
Тулкит 2: toolkits/prompts (Динамические роли)
Цель: Мост между Оркестратором и библиотекой github.com/skosovsky/prompty.
Зависимости в go.mod: toolsy, prompty.

Инструменты (Tools):

get_agent_instructions

Описание: Запрашивает системный промпт (инструкцию) для определенной роли или ситуации.

Схема входа: {"role_id": "string", "variables": "object"} (id роли и опциональные параметры, например {"patient_name": "Иван"}).

Схема выхода: Отрендеренный текст промпта.

Архитектура фасада (toolkits/prompts/prompts.go):

Go
package prompts

import (
    "context"
    "github.com/skosovsky/toolsy"
    "github.com/skosovsky/prompty" // Интеграция с твоим движком
)

// Registry — абстракция реестра (Git, File, Embed) из prompty
type Registry interface {
    Get(ctx context.Context, id string) (*prompty.Manifest, error)
}

func AsTool(name, description string, reg Registry, opts ...Option) (toolsy.Tool, error) {
    // 1. Принимаем JSON с "role_id".
    // 2. Вызываем reg.Get(ctx, roleID).
    // 3. Рендерим шаблон (если есть переменные) через prompty.
    // 4. Возвращаем итоговый текст инструкций.
}
Тулкит 3: toolkits/memory (Рабочий контекст / Scratchpad)
Цель: Дать агенту "блокнот" для ведения записей в рамках одной сессии (без тяжелых БД).
Зависимости в go.mod: только toolsy (используем стандартную библиотеку Go).

Механика:

В отличие от RAG и Prompts, этот тулкит имеет состояние (Stateful). Нам нужен объект Scratchpad, который будет хранить данные в памяти сервера, пока живет сессия Оркестратора.

Инструменты (Tools):

Тулкит возвращает сразу массив инструментов (CRUD для памяти):

memory_pin_fact: {"key": "string", "value": "string"} — сохранить важный факт.

memory_read_all: {} (без параметров) — прочитать все сохраненные факты.

memory_unpin_fact: {"key": "string"} — удалить факт (если он больше не актуален).

Архитектура (toolkits/memory/memory.go):

Go
package memory

import (
    "sync"
    "github.com/skosovsky/toolsy"
)

// Scratchpad — потокобезопасное хранилище KV для текущей сессии
type Scratchpad struct {
    mu    sync.RWMutex
    facts map[string]string
}

func NewScratchpad() *Scratchpad {
    return &Scratchpad{facts: make(map[string]string)}
}

// AsTools генерирует сразу 3 инструмента, которые замкнуты на этот Scratchpad
func (s *Scratchpad) AsTools() []toolsy.Tool {
    return []toolsy.Tool{
        s.buildPinTool(),   // toolsy.NewProxyTool("memory_pin_fact", ...)
        s.buildReadTool(),  // toolsy.NewProxyTool("memory_read_all", ...)
        s.buildUnpinTool(), // toolsy.NewProxyTool("memory_unpin_fact", ...)
    }
}
Почему Батч 1 так важен?

С этими тремя тулкитами разработчик может написать код:

Go
// 1. Инициализируем сессию
sessionMemory := memory.NewScratchpad()
reg.Register(sessionMemory.AsTools()...)

// 2. Подключаем базу знаний
search, _ := rag.AsSearchTool("medical_search", "Искать мед. справочник", myRagyRetriever)
reg.Register(search)

// 3. Подключаем реестр ролей
roles, _ := prompts.AsTool("get_role", "Запросить инструкцию для врача", myPromptyGitRegistry)
reg.Register(roles)
И всё! LLM-агент сможет сам менять свои роли, искать информацию в векторной базе и записывать аллергии пациента себе в блокнот.

Детальное ТЗ: Батч 2 (Эскалация и внешняя связь)
Тулкит 4: toolkits/human (Human-in-the-Loop / HITL)
Цель: Позволить агенту приостанавливать свою работу, запрашивать разрешение на опасные действия или задавать уточняющие вопросы живому человеку (пользователю, менеджеру, врачу).
Зависимости в go.mod: только github.com/skosovsky/toolsy.

Механика (Как это работает):

Инструмент должен блокировать горутину агента (Suspend), пока человек не ответит. Чтобы интегрировать это с любым UI (консоль, Telegram-бот, React-фронтенд), мы вводим интерфейс EscalationHandler. Тулкит вызывает этот хендлер, а разработчик уже сам решает, как доставить вопрос юзеру и дождаться ответа.

Инструменты (Tools):

request_approval

Описание: Запросить у человека разрешение на выполнение действия (например: "Отправить письмо?", "Удалить запись?").

Схема входа: {"action_description": "string", "reason": "string"}.

Схема выхода: Строка "APPROVED" или "REJECTED".

ask_human_clarification

Описание: Задать человеку вопрос со свободным ответом, если агенту не хватает контекста.

Схема входа: {"question": "string"}.

Схема выхода: Строка с ответом человека.

Архитектура фасада (toolkits/human/human.go):

Go
package human

import (
    "context"
    "github.com/skosovsky/toolsy"
)

// EscalationHandler реализуется разработчиком на стороне Оркестратора.
type EscalationHandler interface {
    // Вызывается для request_approval (должен вернуть true/false)
    ApproveAction(ctx context.Context, action, reason string) (bool, error)

    // Вызывается для ask_human_clarification (должен вернуть текст)
    ProvideClarification(ctx context.Context, question string) (string, error)
}

// AsTools генерирует инструменты для эскалации
func AsTools(handler EscalationHandler) []toolsy.Tool {
    return []toolsy.Tool{
        buildApprovalTool(handler),
        buildClarificationTool(handler),
    }
}
Тулкит 5: toolkits/http (Универсальные сетевые запросы)
Цель: Дать агенту возможность взаимодействовать с любыми REST API и Webhook'ами без хардкода интеграций (Slack, Jira, кастомные CRM).
Зависимости в go.mod: только github.com/skosovsky/toolsy.

Безопасность (SSRF Защита - КРИТИЧНО!):

Агент не должен иметь возможности делать запросы на localhost, 127.0.0.1 или во внутреннюю подсеть AWS (169.254.169.254), если ему это явно не разрешили. В Options тулкита обязательно передается AllowedDomains (белый список доменов). Если список пуст — запросы запрещены.

Инструменты (Tools):

http_get

Описание: Выполнить GET-запрос по указанному URL.

Схема входа: {"url": "string"}.

Схема выхода: Тело ответа (с усечением, если оно огромное).

http_post

Описание: Выполнить POST-запрос с JSON-телом (полезно для отправки вебхуков или сообщений).

Схема входа: {"url": "string", "json_body": "object"}.

Схема выхода: Тело ответа и HTTP-статус.

Архитектура фасада (toolkits/http/http.go):

Go
package http

import (
    "context"
    "net/http"
    "github.com/skosovsky/toolsy"
)

type Options struct {
    HTTPClient      *http.Client
    AllowedDomains  []string            // Белый список (например: ["api.slack.com", "hooks.zapier.com"])
    Headers         map[string]string   // Заголовки, которые подмешиваются ко всем запросам (например: Authorization)
    MaxResponseBody int                 // Лимит усечения ответа (по умолчанию 512 KB)
}

// AsTools генерирует безопасные HTTP-инструменты
func AsTools(opts Options) []toolsy.Tool {
    // 1. Внутри каждого инструмента:
    // 2. Парсим URL от LLM.
    // 3. Проверяем url.Hostname() против opts.AllowedDomains (если домена нет -> возвращаем ошибку "Security Violation").
    // 4. Выполняем запрос через opts.HTTPClient.
    // 5. Дренируем и усекаем тело ответа (защита от Out of Memory).
    // 6. Возвращаем результат LLM.
}

Детальное ТЗ: Батч 3 (Аналитика и файлы)
Тулкит 6: toolkits/fs (Файловая система с песочницей)
Цель: Безопасное чтение и запись файлов на диске.
Зависимости в go.mod: только github.com/skosovsky/toolsy (используем стандартные os и path/filepath).

Безопасность (Path Traversal Protection - КРИТИЧНО!):

Тулкит обязан инициализироваться с параметром BaseDir (корневая папка).
Каждый путь, переданный агентом (например, ../../etc/passwd), должен обрабатываться через filepath.Clean() и проверяться: если итоговый путь не начинается с BaseDir, инструмент мгновенно возвращает ошибку Access Denied. Опционально тулкит можно запустить в режиме ReadOnly: true.

Инструменты (Tools):

fs_list_dir

Описание: Получить список файлов и папок в директории.

Схема входа: {"path": "string"} (относительно BaseDir).

Схема выхода: Список файлов с указанием типа (файл/папка) и размера.

fs_read_file

Описание: Прочитать содержимое текстового файла.

Схема входа: {"path": "string"}.

Схема выхода: Текст файла (с автоматическим усечением длинных файлов по MaxBytes).

fs_write_file (если ReadOnly == false)

Описание: Записать контент в файл (создать новый или перезаписать).

Схема входа: {"path": "string", "content": "string"}.

Схема выхода: Статус "Success".

Архитектура фасада (toolkits/fs/fs.go):

Go
package fs

import (
    "github.com/skosovsky/toolsy"
)

type Options struct {
    BaseDir  string // Корневая директория (обязательно)
    ReadOnly bool   // Если true, fs_write_file не генерируется
    MaxBytes int    // Лимит на чтение (по умолчанию 1 МБ)
}

func AsTools(opts Options) ([]toolsy.Tool, error) {
    // 1. Проверяем, что BaseDir существует.
    // 2. Генерируем инструменты.
    // 3. Внутри каждого обработчика первым делом вызываем функцию sanitizePath(opts.BaseDir, inputPath).
    // 4. Если всё ок — используем os.ReadDir, os.ReadFile, os.WriteFile.
}
Тулкит 7: toolkits/sql (Text-to-SQL и Аналитика)
Цель: Позволить агенту-аналитику писать SQL-запросы к базам данных (PostgreSQL, MySQL, SQLite) и получать результаты для анализа.
Зависимости в go.mod: toolsy, database/sql.

Безопасность (OOM Protection):

Агент может написать SELECT * FROM users в базе с 10 млн записей. Это убьет и Go-сервис (Out of Memory), и контекст LLM. Тулкит обязан принудительно оборачивать результаты или накладывать жесткий лимит на количество возвращаемых строк (MaxRows). Разработчик оркестратора ОБЯЗАН передавать в тулкит соединение *sql.DB, настроенное на read-only пользователя БД.

Инструменты (Tools):

sql_inspect_schema

Описание: Получить DDL (схему) разрешенных таблиц, чтобы агент понял, какие колонки существуют.

Схема входа: {} или {"table_names": ["string"]}.

Схема выхода: Схема таблиц (вида CREATE TABLE... или список колонок с типами).

sql_execute_read

Описание: Выполнить SELECT-запрос к базе данных.

Схема входа: {"query": "string"}.

Схема выхода: Результат в формате CSV или Markdown-таблицы (лучше всего понимается LLM).

Архитектура фасада (toolkits/sql/sql.go):

Go
package sql

import (
    "database/sql"
    "github.com/skosovsky/toolsy"
)

type Options struct {
    MaxRows       int      // Лимит возвращаемых строк (например, 100)
    AllowedTables []string // Если задано, inspect_schema вернет данные только по этим таблицам
}

func AsTools(db *sql.DB, driverName string, opts Options) []toolsy.Tool {
    // 1. Создаем sql_inspect_schema (логика зависит от driverName: postgres/mysql/sqlite).
    // 2. Создаем sql_execute_read.
    // 3. В execute_read: выполняем db.QueryContext(ctx, query).
    // 4. Итерируемся по rows.Next(), конвертируем значения в строки.
    // 5. Формируем CSV. Прерываемся, если достигнут opts.MaxRows, добавляя пометку "[Truncated: MaxRows reached]".
}
Тулкит 8: toolkits/document (Парсинг документов)
Цель: Извлекать чистый текст из бинарных офисных форматов, так как LLM "из коробки" понимает только текст.
Зависимости в go.mod: toolsy, легковесные Go-пакеты для парсинга (например, github.com/ledongthuc/pdf для PDF, стандартный encoding/csv для таблиц).

Механика:

Агент может найти файл через toolkits/fs или получить URL из toolkits/http. Ему нужно передать этот путь/URL в document, чтобы "прочитать" его.

Инструменты (Tools):

document_extract_text

Описание: Извлекает текст из документов (.pdf, .csv, .docx).

Схема входа: {"file_path": "string"} (интеграция с fs) ИЛИ {"url": "string"}.

Схема выхода: Markdown-текст содержимого.

Архитектура фасада (toolkits/document/document.go):

Go
package document

import (
    "github.com/skosovsky/toolsy"
)

type Options struct {
    MaxBytes    int // Максимальный размер файла для обработки
    AllowRemote bool // Разрешить ли скачивание по URL
}

func AsTool(opts Options) toolsy.Tool {
    // 1. Получаем путь или URL.
    // 2. Определяем mime-type или расширение (.pdf, .csv).
    // 3. Прогоняем через соответствующий парсер.
    // 4. Возвращаем текст с усечением, если документ слишком длинный.
}

Детальное ТЗ: Батч 4 (Утилиты и вычисления)

Реализованный API (canonical): интерфейсы для провайдеров, Functional Options, структурированный JSON-вывод где уместно.

Тулкит 9: toolkits/web (Поиск и скрапинг)
Цель: Дать агенту доступ к свежей информации из интернета.
Зависимости в go.mod: toolsy, github.com/JohannesKaufmann/html-to-markdown/v2.

Безопасность: SSRF (блокировка private/loopback/unspecified 0.0.0.0/::/multicast, blockedDomains включая поддомены), DNS rebinding protection (pin к разрешённому IP в DialContext), лимит размера страницы (WithMaxPageBytes). Редиректы проверяются с тем же blockedDomains.

Инструменты: web_search (вход query), web_scrape (вход url). Выход: search — Markdown-список; scrape — JSON с полем markdown (очищенный контент: вырезаются script, style, nav, header, footer, aside, затем html-to-markdown).

Архитектура: AsTools(provider SearchProvider, opts ...Option). SearchProvider.Search(ctx, query) возвращает []SearchResult. WithBlockedDomains, WithAllowPrivateIPs (для тестов), WithScraper (кастомный HTML→Markdown).

Тулкит 10: toolkits/exectool (Безопасное выполнение кода)
Цель: Выполнение кода в изолированной песочнице (Python/Bash).
Зависимости в go.mod: только toolsy.

Безопасность: Код не выполняется на хосте. Тулкит принимает интерфейс Sandbox с единым методом Run(ctx, language, code) (*Result, error). Реализация — за разработчиком (Docker, Lambda, E2B).

Инструменты: exec_python и/или exec_bash (вход code). Выход: форматированная строка "Exit Code: N", Stdout/Stderr (пустые блоки опускаются), усечение по WithMaxOutputBytes. Лимит строгий: при малых значениях суффикс "[Truncated]" не добавляется, если не влезает — длина вывода не превышает maxOutputBytes.

Архитектура: AsTools(sandbox Sandbox, opts ...Option). Sandbox.Run(ctx, "python"|"bash", code). WithPython(), WithBash(), WithMaxOutputBytes(n).

Тулкит 11: toolkits/timetool (Темпоральная логика)
Цель: Точное время и DST-safe арифметика дат.
Зависимости в go.mod: toolsy.

Инструменты: time_current (вход пустой), time_calculate (base_date RFC3339, add_days, add_hours). Выход: JSON — time_current: utc, local, weekday, unix; time_calculate: result (RFC3339), weekday. По умолчанию local = системная таймзона (time.Local), опция WithLocation для переопределения. Арифметика time_calculate выполняется в зоне WithLocation (base_date переводится в эту зону, затем AddDate/Add), поэтому DST учитывается.

Архитектура: AsTools(opts ...Option). WithLocation(loc) задаёт зону для local и для арифметики time_calculate.

Тулкит 12: toolkits/mail (Электронная почта)
Цель: Отправка и чтение почты через абстракции, без привязки к SMTP/IMAP.
Зависимости в go.mod: toolsy, html-to-markdown для нормализации тела писем.

Инструменты: mail_send (to, subject, body), mail_search_inbox (query обязателен — пустой/пробельный query возвращает ClientError), mail_read_message (message_id, после TrimSpace пустой — ClientError). Выход: send — status; search — Markdown-таблица; read — текст письма. Тело письма в read конвертируется в Markdown только если выглядит как HTML (наличие тего-подобных конструкций); plain text с символами < не обрабатывается как HTML.

Архитектура: AsTools(sender MailSender, reader MailReader, opts ...Option). Хотя бы один из sender/reader обязателен. WithReadOnly(true) отключает mail_send. Пустой/пробельный query или message_id — ClientError.
Эпилог: DX полного Оркестратора (Все 12 Тулкитов)

Если собрать все 4 батча воедино, настройка самого умного и безопасного enterprise-агента в мире займет у разработчика ровно один экран кода:

Go
reg := toolsy.NewRegistry()

// Батч 1: Мозг и Память
reg.Register(rag.AsSearchTool(myRagyInstance)...)
reg.Register(prompts.AsTool(myPromptyInstance)...)
reg.Register(memory.NewScratchpad().AsTools()...)

// Батч 2: Связь и Эскалация
reg.Register(human.AsTools(myTelegramBot)...)
reg.Register(http.AsTools(http.Options{AllowedDomains: []string{"api.stripe.com"}})...)

// Батч 3: Данные
reg.Register(fs.AsTools(fs.Options{BaseDir: "/app/safe_workspace"})...)
reg.Register(sql.AsTools(roDB, "postgres", sql.Options{MaxRows: 50})...)
reg.Register(document.AsTool(document.Options{})...)

// Батч 4: Утилиты
webTools, _ := web.AsTools(tavilyProvider)
reg.Register(webTools...)
exectools, _ := exectool.AsTools(mySandbox, exectool.WithPython(), exectool.WithBash())
reg.Register(exectools...)
timeTools, _ := timetool.AsTools()
reg.Register(timeTools...)
mailTools, _ := mail.AsTools(myMailSender, myMailReader)
reg.Register(mailTools...)

// ГОТОВО. Агент вооружен до зубов.

Требования к README.md тулкитов (Documentation Standard)
Каждый файл README.md внутри директории toolkits/<name>/ должен строго следовать единой структуре из 5 разделов.

1. Заголовок и Суть (Header & Abstract)

Короткое и емкое описание того, какую "суперсилу" этот тулкит дает агенту.

Пример: # Toolsy: File System Toolkit (fs).

Описание: Позволяет агенту безопасно читать и писать файлы на диске.

2. Установка и Зависимости (Installation)

Так как каждый тулкит изолирован, нужно явно показать команду установки и честно написать, тянет ли он за собой сторонние зависимости.

Пример кода: go get github.com/skosovsky/toolsy/toolkits/fs

Зависимости: Указать, используется ли только стандартная библиотека (stdlib-only) или внешние движки (например, requires github.com/skosovsky/ragy).

3. Экспортируемые инструменты (Available Tools)

Обязательная таблица или список с точными именами инструментов, которые "увидит" LLM, и кратким описанием их параметров. Это нужно для того, чтобы разработчик понимал, какие права он выдает агенту.

Пример формата:

fs_read_file: Читает текстовый файл. Вход: {"path": "string"}

fs_list_dir: Возвращает список файлов в папке. Вход: {"path": "string"}

4. Настройки и Безопасность (Configuration & Security)

Самый важный раздел. Если тулкит имеет доступ к сети, диску или БД, здесь должны быть красным цветом (в блоках > **Warning**) расписаны механизмы защиты и лимиты.

Обязательно описывать структуру Options.

Пример: Описание того, как работает BaseDir (защита от выхода за пределы папки), что делает флаг ReadOnly: true, и как работает усечение огромных файлов (MaxBytes).

5. Пример использования (Quick Start Example)

Готовый, компилируемый кусок Go-кода, который разработчик может скопировать и вставить в свой проект. Код должен включать инициализацию опций и регистрацию в toolsy.Registry.

Шаблон идеального примера:

Go
package main

import (
    "github.com/skosovsky/toolsy"
    "github.com/skosovsky/toolsy/toolkits/fs"
)

func main() {
    reg := toolsy.NewRegistry()

    // 1. Инициализируем тулкит с жесткими лимитами
    tools, err := fs.AsTools(fs.Options{
        BaseDir:  "TEMP/agent_workspace",
        ReadOnly: true,
    })
    if err != nil {
        panic(err)
    }

    // 2. Регистрируем инструменты в ядре
    reg.Register(tools...)
}
~~~~

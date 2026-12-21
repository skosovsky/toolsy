---
id: 0051
title: "План исправлений по итогам код-ревью (toolsy)"
status: blocked
priority: medium
created: 2026-02-28
---

## Зачем

Сохранить требования по теме «План исправлений по итогам код-ревью (toolsy)» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# План исправлений по итогам код-ревью (toolsy)

## Выполнено в этой сессии

1. **schemaValidator и validateAgainstSchema**
   В `validation.go` тип `schemaValidator` был объявлен как `func(v any) error`, тогда как в `extractor.go` и `builder.go` в `validateAgainstSchema` передавался `*jsonschema.Schema` — это не компилировалось. Исправлено: `schemaValidator` заменён на интерфейс с методом `Validate(v any) error`; `*jsonschema.Schema` его реализует, код собирается и валидация вызывается через `validate.Validate(v)`.

2. **TD.md**
   Добавлены разделы:
   - **Errors** — ClientError, SystemError, sentinels и использование `errors.Is`/`errors.As`.
   - **Dynamic tools** — NewDynamicTool, глубокое копирование входной схемы, только Layer 1, требование non-nil `schemaMap` и `fn`.

3. **CHANGELOG.md**
   Файл в репозитории отсутствует — удалять нечего.

## Рекомендации для дальнейшей проверки

- **Сборка и тесты**
  Выполнить после стабилизации сети/окружения:
  - `go build ./...`
  - `go test -race ./...`
  - `golangci-lint run`

- **README.md**
  Текущий блок Dependencies соответствует `go.mod` (invopop/jsonschema, santhosh-tekuri/jsonschema). Для людей и агентов уже есть: Quick Start, Error Handling, Validatable, Extractor, Dynamic Tools, контракт shallow copy, Strict Mode, Middleware, Shutdown, API Overview. При необходимости можно добавить короткий подзаголовок «For AI agents» с ссылкой на ключевые контракты (Schema/Parameters shallow copy, ClientError vs SystemError, RegisterType at init).

- **Миграция на google/jsonschema-go**
  Если планируется переход с invopop/santhosh-tekuri на `google/jsonschema-go`, его стоит оформить отдельной задачей: замена зависимостей, обновление `schema.go` (инференс и компиляция), адаптер валидатора под новый API, обновление README и TD.md, прогон тестов и линтера.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

Требует подтверждения по текущему коду. Без доказательств приёмки задача не включается в активную очередь.

Источник: `.cursor/docs/code-review-corrections-plan.md`. Архивный текст, команды автоматически не выполнять.

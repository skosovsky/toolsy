---
id: 0020
title: "Область полномочий"
status: done
priority: medium
created: 2026-05-17
---

## Зачем

Показывать вызывающей стороне только доступные ей операции.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# ТЗ: Contract & Capability Scoping в библиотеке `toolsy`

**Статус:** к реализации
**Репозиторий:** `toolsy`
**Цель:** Добавить в реестр инструментов (Registry) возможности интроспекции, создания изолированных "видов" (Views/Subsets) и строгую валидацию контрактов (Fail-Fast) до начала работы LLM.

## 1. Интроспекция и фильтрация реестра (Registry Scoping)

Вместо того чтобы передавать в LLM глобальный реестр всех тулов компании и резать доступы мидлварью, `toolsy` должен уметь на лету создавать легковесные "срезы" (Subsets) реестра. Если тула нет в Subset, LLM даже не получит его JSON-схему (экономия токенов и защита от галлюцинаций).

**Файлы к изменению:**

* `toolsy/registry.go`

**Спецификация:**
Расширить интерфейс `Registry` (или добавить хелперы, если интерфейс заморожен) новыми методами.

```go
// Возвращает список всех зарегистрированных имен инструментов (нужно для передачи в prompty)
func (r *Registry) ToolNames() []string { ... }

// Subset создает новый (виртуальный) реестр, содержащий только указанные инструменты.
// Если запрошенного инструмента нет в родительском реестре, метод может вернуть ошибку
// или просто проигнорировать его (лучше возвращать error для strict-режима).
func (r *Registry) Subset(allowedNames ...string) (*Registry, error) {
    // ...
}

```

## 2. Строгая валидация контракта (Contract Validator)

`toolsy` должен уметь проверять, может ли данный реестр удовлетворить требования промпта.

**Файлы к изменению:**

* `toolsy/validation.go` (или `toolsy/errors.go`)

**Спецификация:**
Добавить функцию проверки зависимостей и специальный тип ошибки.

```go
// MissingToolsError - специфичная ошибка, чтобы вызывающий код мог ее обработать программно
type MissingToolsError struct {
    Required []string
    Missing  []string
}

func (e *MissingToolsError) Error() string {
    return fmt.Sprintf("toolsy: missing required tools: %v", e.Missing)
}

// ValidateContract проверяет, что все инструменты из requiredNames существуют в реестре.
// Вызывается перед запуском агента.
func ValidateContract(reg *Registry, requiredNames []string) error {
    var missing []string
    for _, req := range requiredNames {
        if !reg.Has(req) { // предполагаем, что метод Has(name) есть или будет добавлен
            missing = append(missing, req)
        }
    }

    if len(missing) > 0 {
        return &MissingToolsError{
            Required: requiredNames,
            Missing:  missing,
        }
    }
    return nil
}

```

## 3. Разделение Middleware (Capability vs Runtime Authorization)

Это концептуальное изменение для документации `toolsy`.

Библиотека `toolsy` должна четко разделять:

1. **Capability (Доступность):** Разрешен ли тул `yield_control` для этого профиля в принципе? (Решается через `registry.Subset`).
2. **Runtime Authorization (Права на данные):** Может ли врач X получить финансовый отчет по клинике Y через тул `doctor_get_financial_report`? (Решается через `authorization_middleware`).

Мидлвари в `toolsy` должны применяться **только** для проверок, зависящих от контекста вызова и аргументов (payload). Все статические проверки прав должны уйти в `Subset`.

---


### Критерии приемки для `toolsy`:

1. Добавлен метод создания изолированных реестров (`Subset` или `Filter`).
2. Добавлена функция `ValidateContract` с возвратом кастомной ошибки `MissingToolsError`.
3. Добавлен метод для получения среза имен инструментов (`ToolNames`).
4. Написаны unit-тесты, подтверждающие, что вызов неизвестного инструмента через `Subset`-реестр падает корректно и безопасно на уровне ядра библиотеки.
~~~~

</details>

## Критерии готовности

См. раздел «Критерии приемки для `toolsy`:» в исходной постановке.

## Заметки

Введены ограничение реестра и проверка обязательных инструментов. Сейчас используются Registry.Subset в registry.go, RegistryView в registry_view.go и ValidateManifestContract в manifest_set.go. Пустая выборка не открывает весь каталог.

История изменений — [483f0a9](https://github.com/skosovsky/toolsy/commit/483f0a99ffcacd42e5ae7d75a537c0791ed44f44), [493ee3f](https://github.com/skosovsky/toolsy/commit/493ee3fcb9785b0b5c46f615a71c5b771ca487ef), [28bc6f5](https://github.com/skosovsky/toolsy/commit/28bc6f556b5935d684890631cc2f0cf2462c58b1).

Источник: `.cursor/docs/task20.md`. Архивный текст, команды автоматически не выполнять.

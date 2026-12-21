---
id: 0023
title: "Владение состоянием и сериализация"
status: done
priority: medium
created: 2026-06-05
---

## Зачем

Сохранить требования по теме «Владение состоянием и сериализация» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Техническое Задание: Мажорное архитектурное обновление `toolsy` (State Authority & Serialization)

## 1. Концепция и принципы

Данное техническое задание описывает мажорное архитектурное обновление библиотеки `toolsy`.
**Главная цель:** Перенос ответственности за хранение мутабельного стейта (State Authority) из короткоживущего окружения выполнения (`RunEnv`) в долгоживущий объект сессии (`Session`).

**Принципы релиза (Clear Break):**

1. **Zero Backward Compatibility:** Допускаются ломающие изменения в структурах `Session` и `RunEnv`. Старые методы работы со стейтом удаляются без deprecation-периода.
2. **Universal State:** Библиотека ничего не знает о бизнес-смысле стейта (ExecutionContext, References). Она предоставляет только надежный generic-контейнер и механизм его безопасной сериализации.
3. **Immutability of Dependencies:** Зависимости (DI) остаются несериализуемыми и инжектятся на лету. Стейт (State) сериализуем на 100%.

---

## 2. Архитектурные изменения в ядре библиотеки

### 2.1. Миграция State-контейнера (`session.go` и `runenv.go`)

**Было:** мутабельный in-memory стейт (`map[string]any` + mutex) жил в `RunEnv`; каждый `NewRunEnv()` без общей привязки давал пустой стейт и ломал сквозную сессию.

**Стало (v0.9.0):**

* Словарь `state` и `stateMu` перенесены в `Session`.
* `RunEnv` хранит только DI (`deps`), credentials, `StateStore`, attachments.
* `NewRunEnv(session *Session, opts ...)` — первый аргумент привязывает env к сессии для `SetState`/`GetState`. `session == nil` допустим только для DI-only вызовов (тесты, middleware без in-memory state); мутации стейта в этом случае — no-op.
* **Результат:** `RunEnv` — фасад вызова; общий стейт живёт на `Session` и сериализуется через `Export`/`Import`.

### 2.2. Изменение API доступа к State (`state_api.go` или эквивалент)

**Было:** публичные `GetState`/`SetState` работали только через `RunEnv` без привязки к долгоживущей сессии; хост не мог читать overlay до/после вызова инструмента без фиктивного env.

**Стало (v0.9.0):**

* Host API на `*Session` (отдельные имена из‑за ограничений Go на generic-перегрузку): `GetSessionState[T]`, `SetSessionState[T]`.
* Для handlers — `GetState[T](env *RunEnv, ...)` / `SetState[T](env *RunEnv, ...)` делегируют в привязанный `Session`; при `env == nil` или `env.session == nil` — no-op / false.
* **Результат:** хост читает и пишет стейт напрямую в `Session` (идемпотентность, роутинг) без фиктивного `RunEnv`.

### 2.3. Механизм Сериализации (Export / Import)

**Было:** не было контракта для извлечения in-memory стейта в чекпоинт (БД / JSON между перезапусками).

**Стало (v0.9.0):**

* `Session.Export() map[string]any` — под `RLock` создаётся новая map (`maps.Copy`): ключи независимы, **значения — shallow copy** (общие ссылки до `json.Marshal`). Не включает `deps`, attachments, `StateStore`.
* `Session.Import(data map[string]any) error` — атомарно заменяет `state`; `Import(nil)` очищает все ключи; на nil `*Session` — validation error.
* **Результат:** хост сохраняет/восстанавливает сессии между перезапусками; перед сериализацией не мутировать export in-place (см. migration-task23).

### 2.4. Безопасность типов при десериализации (StateTypeRegistry)

**Было:** после `Export → JSON → Import` struct-ключи становились `map[string]any`, `GetSessionState[MyStruct]` давал false.

**Стало (v0.9.0):**

* Изолированный `StateTypeRegistry` (без package-level registry в toolsy): `types := toolsy.NewStateTypeRegistry(); types.Register("my_key", MyStruct{})`.
* Реестр в сессию: `toolsy.NewSession(reg, toolsy.WithStateTypeRegistry(types))`; глобальность — решение хоста (consumer-cff24).
* При `Import` для зарегистрированных ключей — `json.Marshal`/`json.Unmarshal` в конкретный тип; при ошибке — `error`, старый state не меняется.
* **Результат:** `GetSessionState[T]` / `GetState[T](env, ...)` работают после `Export → JSON → Import`.

---

## 3. Жизненный цикл сессии (Контракт для потребителя)

Библиотека поддерживает следующий контракт жизненного цикла:

1. **Инициализация:** `session := toolsy.NewSession(registry, policy)` (опционально `WithStateTypeRegistry`).
2. **Модификация извне (Overlay):** `toolsy.SetSessionState(session, "key", data)` до запуска инструментов.
3. **Связывание (Late Binding):** `env := toolsy.NewRunEnv(session)` и `toolsy.Put(env, "db", dbClient)`.
4. **Выполнение:** для stateful-треков — `session.Execute(..., ToolCall{Env: env}, ...)` (проверяет, что `env` привязан к этой сессии). Прямой `Registry.Execute` не валидирует привязку; при необходимости — `ValidateRunEnvSession` перед вызовом. Инструменты мутируют общий стейт через `SetState`/`GetState` на `env`.
5. **Извлечение:** `dump := session.Export()` → JSON / БД.
6. **Восстановление:** `newSession.Import(dump)` в новом процессе, новый `NewRunEnv(newSession)` и свежие `Put` для DI.

---

## 4. Критерии приемки (Definition of Done)

1. **State Ownership:** В структуре `RunEnv` физически отсутствуют поля, отвечающие за хранение долгоживущего мутабельного стейта (нет `map[string]any`, не связанного с DI).
2. **Session API:** В пакете присутствуют и покрыты тестами `SetSessionState` / `GetSessionState` с первым аргументом `*Session`.
3. **Serialization Roundtrip:** Написаны тесты: `SetSessionState(ComplexStruct) -> Export() -> JSON -> Import() -> GetSessionState[ComplexStruct]` (и `GetState` через `RunEnv`) без ошибок приведения типов.
4. **Type Isolation:** Методы `Export` и `Import` оперируют исключительно мутабельным стейтом (`state`). Зависимости (`deps`) и эфемерные вложения (`attachments`), которые могут содержать несериализуемые типы (каналы, соединения), никогда не попадают в результат `Export()`.
~~~~

</details>

## Критерии готовности

См. раздел «4. Критерии приемки (Definition of Done)» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/ab09d18ca0276d17534108312bcb9332158e31c1). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/docs/task23.md`. Архивный текст, команды автоматически не выполнять.

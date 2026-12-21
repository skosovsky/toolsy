---
id: 0026
title: "Усиление гарантий библиотеки"
status: done
priority: medium
created: 2026-06-05
---

## Зачем

Сделать отказоустойчивость и границы ответственности библиотеки проверяемыми.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Техническое Задание: Library Hardening & Safety (Clear Break)

## 1. Концепция и цели

Данное ТЗ описывает набор жестких ограничений и защитных механизмов (Guards) для библиотеки. Цель — устранить потенциальные векторы злоупотребления (misuse) API, предотвратить утечки памяти при стриминге и гарантировать предсказуемое поведение пайплайна без опоры на "документацию, которую никто не читает".

**Принципы:**

1. **Fail-Fast на старте:** Любая невалидная конфигурация пайплайна должна возвращать ошибку на этапе сборки реестра, а не в процессе выполнения.
2. **Resource Bounding:** Библиотека не должна допускать неограниченного роста структур данных в памяти (Unbounded Slices).
3. **Explicit API:** Отказ от мягких переходов (deprecation).

---

## 2. Архитектурные решения по пунктам

### 2.1. Nested `AsAsyncTool` (Fail-Fast в `RegistryBuilder`)

**Проблема:** Механизм `Unwrap-Wrap` в `RegistryBuilder.Build()` снимает только один слой асинхронной обертки. При передаче `AsAsyncTool(AsAsyncTool(base))` внутренний слой обрабатывается как обычный синхронный инструмент, что ломает семантику выполнения (двойной accept, неправильное применение middleware). Оставлять это на уровне Godoc-предупреждений — небезопасно.

**Решение (Строгий Fail-Fast):**
Изменить логику в `registry.go` (`RegistryBuilder.Build`). При обнаружении более одного слоя `AsAsyncTool` **в любой позиции цепочки** `toolBase` (в т.ч. `middleware(AsAsyncTool(AsAsyncTool(base)))`) сборка должна немедленно прерываться с ошибкой.

**Действия:**

1. В цикле обхода инструментов в `Build()` перед unwrap проверить `countAsyncLayers(t) > 1` (обход через exported [ChainUnwrapper]; сторонние middleware до Add обязаны его реализовать):
```go
if n := countAsyncLayers(t); n > 1 {
    return nil, fmt.Errorf("toolsy: tool %q is wrapped in multiple AsAsyncTool layers, which is invalid", t.Manifest().Name)
}
if aw, ok := t.(*asyncTool); ok {
    asyncOpts = &aw.opts
    t = aw.next
}
// ... применение middleware

```


2. **Тесты:** `TestRegistryBuilder_NestedAsyncTool_FailsBuild`, `_WithManualMiddleware`, `_WithUse`, `_WithIdempotency`; `ext/toolsyotel`: `TestWithTracing_NestedAsyncTool_FailsRegistryBuild`.

### 2.2. Защита от OOM: Ограничение (Cap) на `collected` в `onComplete`

**Проблема:** Асинхронные инструменты накапливают возвращаемые чанки (`Chunk`) в слайс `collected []Chunk`, который передается в `onComplete`. Для инструментов, генерирующих тысячи чанков (например, LLM token streaming), это создает неограниченный рост памяти в горутине, что может привести к OOM (Out Of Memory) на хост-машине.

**Решение (Жесткий лимит):**
Ввести защитный механизм ограничения размера слайса. Поскольку `toolsy` — универсальная библиотека, мы даем хосту возможность задать этот лимит, но устанавливаем безопасный лимит по умолчанию.

**Действия:**

1. В опциях асинхронного инструмента (например, `AsyncOption`) добавить:
`WithMaxCollectedChunks(n int) AsyncOption`
2. В структуре `asyncOptions` установить дефолтное значение (например, `defaultMaxCollectedChunks = 1000`, или `0` если мы хотим требовать явного указания, но дефолт безопаснее).
3. В `async.go` (внутри фоновой горутины, в функции `collectYield`):
```go
collectYield := func(c Chunk) error {
    // Если достигли лимита, прекращаем аллокации
    if len(collected) >= t.opts.maxCollectedChunks {
        // Опционально: можно заменить последний чанк на специальный маркер усечения
        // или просто игнорировать новые чанки для onComplete.
        // Самый простой и строгий путь:
        err := fmt.Errorf("%w (%d)", ErrAsyncCollectedLimitExceeded, t.opts.maxCollectedChunks)
        if backgroundYieldErr == nil {
            backgroundYieldErr = err
        }
        return err
    }
    // validateChunk: return err + backgroundYieldErr (invalid chunks are not appended)
}

```


*Примечание:* Ошибку лимита нужно записать в `backgroundYieldErr`, если base tool игнорирует ошибку yield. Возврат ошибки прервет стриминг. Это жестко, но спасает сервер. Если хосту нужны миллионы чанков, он должен перехватывать их через синхронный стриминг, а не полагаться на `onComplete`.
4. **Тесты:** `TestAsAsyncTool_MaxCollectedChunks_Exceeded`, `TestAsAsyncTool_MaxCollectedChunks_DefaultCap`, `TestAsAsyncTool_InvalidChunk_StopsBackgroundCollect`.

### 2.3. Кодогенерация (`toolsygen` или аналоги)

**Проблема:** Генераторы могут генерировать код, который по-новому взаимодействует с API (например, старые вызовы `NewRunEnv()`).
**Решение:**
Так как мы не делаем Deprecation-периодов (Clear Break), компиляция сгенерированного кода со старыми сигнатурами упадет. Это **ожидаемое и правильное поведение**.

1. Найти шаблоны кодогенерации (в директории `internal/toolsygen` или аналогах).
2. `generator.go` не эмитит `NewRunEnv`; stream-tools — `AsAsyncTool(proxy)`. В тестах кодогена все вызовы `NewRunEnv()` → `NewRunEnv(nil)`.
3. `go test ./internal/toolsygen/...` — сгенерированный код компилируется с новым API.

### 2.4. Политика Deprecation (Zero Backward Compatibility)

**Концепт:** Мы явно отказываемся от механизма "мягкого устаревания" (soft deprecation).
**Действия:**

1. Никаких комментариев `// Deprecated:` для старых функций (например, `NewRunEnv(opts...)`). Функция физически удаляется/переписывается с новой сигнатурой `NewRunEnv(session, opts...)`.
2. В файлах документации (например, `CHANGELOG.md` или секции `Migration`) явно указать в блоке **BREAKING CHANGES**:
> Сигнатура `NewRunEnv` изменена. Мягкий переход не предоставляется. При обновлении библиотеки компилятор укажет все места, где требуется передать указатель на `Session` (или `nil`).


---

## 3. Критерии приемки (Definition of Done)

1. **Safety Build:** Вызов `builder.Use(...).Add(AsAsyncTool(AsAsyncTool(base))).Build()` гарантированно возвращает не-nil `error`. Написан unit-тест.
2. **OOM Protection:** Стриминг более `N` чанков в асинхронном инструменте прерывается с ошибкой превышения лимита (если достигнут предел `WithMaxCollectedChunks`). Память не утекает. Написан unit-тест.
3. **Clean Generation:** Все тесты внутреннего кодогенератора проходят успешно. Шаблоны генерируют код, совместимый с новыми сигнатурами (в частности, `NewRunEnv`).
4. **Zero Legacy:** В кодовой базе `toolsy` отсутствует старая сигнатура `NewRunEnv(opts...)` и нет `Deprecated` на legacy `NewRunEnv` (прочие `Deprecated` в других пакетах — вне scope). Компилятор хост-приложения при обновлении сразу указывает на ошибки типов.

**Статус:** [x] §2.1 — [x] §2.2 — [x] §2.3 — [x] §2.4
~~~~

</details>

## Критерии готовности

См. раздел «3. Критерии приемки (Definition of Done)» в исходной постановке.

## Заметки

Запрет вложенных AsAsyncTool при сборке проверяет TestRegistryBuilder_NestedAsyncTool_FailsBuild_WithUse. Лимит выдачи проверяет TestAsAsyncTool_MaxCollectedChunks_Exceeded. В runenv.go конструктор принимает сессию, тесты генерации находятся в internal/toolsygen.

История изменений — [95491fd](https://github.com/skosovsky/toolsy/commit/95491fd4bdb85d7ecb0808874512e2a25f0d4124).

Источник: `.cursor/docs/task26.md`. Архивный текст, команды автоматически не выполнять.

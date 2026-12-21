---
id: 0049
title: "Линтер contracts/grpc"
status: done
priority: medium
created: 2026-03-23
---

## Зачем

Цель: сама `ConnectAndReflect` остаётся короткой «оркестратором», gocognit &lt; 20.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
---
name: lint contracts/grpc
overview: "Устранить 14 замечаний golangci-lint в подмодуле [contracts/grpc](contracts/grpc): механические правки (exhaustruct, golines, perfsprint, protogetter, mnd), рефакторинг `ConnectAndReflect` под gocognit, и согласованное с репозиторием правило для `replace` в `go.mod`."
todos:
  - id: grpc-exhaustruct-golines
    content: "reflection.go: Host, FileDescriptorProto/var, multiline NewProxyTool; dynamic_call.go multiline invokeRPC"
    status: pending
  - id: grpc-refactor-gocognit
    content: "ConnectAndReflect: вынести dial/stream и построение tools в хелперы"
    status: pending
  - id: grpc-style-mod
    content: "names.go: const 64 + strconv.Itoa; reflection: errors.New + protogetter; .golangci.yml exclude gomoddirectives for contracts/go.mod"
    status: pending
  - id: grpc-verify
    content: golangci-lint в contracts/grpc; make lint
    status: pending
isProject: false
---

# План: golangci-lint для `contracts/grpc`

Источник: вывод `make lint` по [contracts/grpc](contracts/grpc). Отдельного `.golangci.yml` в подмодуле нет — используется корневой [.golangci.yml](.golangci.yml).

---

## 1. `exhaustruct` (3)

**Файл:** [contracts/grpc/reflection.go](contracts/grpc/reflection.go)

- **`ServerReflectionRequest` (строки ~99 и ~142):** добавить в литералы поле **`Host`** с пустой строкой `""` (типичное значение для клиента reflection, когда хост не задаётся явно). Если линтер всё ещё требует другие поля — дополнить нулями по сообщению линтера или точечный `//nolint:exhaustruct` с комментарием «proto oneof MessageRequest».

- **`FileDescriptorProto{}` (строка ~162):** пустой литерал перед `proto.Unmarshal` — нормальный паттерн. Практичнее **`var fd descriptorpb.FileDescriptorProto`** и `proto.Unmarshal(fdBytes, &fd)` вместо указателя на новый пустой struct — часто снимает exhaustruct без `nolint`. Если нет — одна строка `//nolint:exhaustruct // empty proto before Unmarshal`.

---

## 2. `gocognit` — `ConnectAndReflect` (1)

**Файл:** [contracts/grpc/reflection.go](contracts/grpc/reflection.go)

Сложность из-за длинного потока: dial → stream → список сервисов → фильтр → цикл по методам и `NewProxyTool`.

**Вынести без смены поведения:**

- `dialAndReflectStream(ctx, target, opts)` → `(cc *grpc.ClientConn, stream reflectionpb.ServerReflection_ServerReflectionInfoClient, err error)` (закрытие `cc` при ошибках оставить в вызывающем или внутри хелпера с явным контрактом).
- `buildToolsFromDescriptors(ctx, cc, svcNames, files, opts, usedNames)` — тело двойного цикла (сервисы × методы), возвращает `([]toolsy.Tool, error)` и отвечает за `cc.Close()` при фатальных ошибках как сейчас.

Цель: сама `ConnectAndReflect` остаётся короткой «оркестратором», gocognit &lt; 20.

---

## 3. `golines` (2)

- [contracts/grpc/dynamic_call.go](contracts/grpc/dynamic_call.go) — разбить сигнатуру **`invokeRPC`** на несколько строк (параметры по одному/два в строке).
- [contracts/grpc/reflection.go](contracts/grpc/reflection.go) — разбить длинную строку с **`toolsy.NewProxyTool(..., func(ctx ...`** (многострочный closure + golines).

---

## 4. `gomoddirectives` — `replace` в [contracts/grpc/go.mod](contracts/grpc/go.mod)

Линтер запрещает локальный `replace` (как в логе). В корневом конфиге уже есть исключение для `adapters/**/go.mod` (см. [.golangci.yml](.golangci.yml) около строк 493–495).

**Рекомендация:** добавить **правило `issues.rules`**: `path: '^contracts/.*/go\.mod$'` (или `^contracts/grpc/go\.mod$`), `linters: [ gomoddirectives ]` — по смыслу «workspace-модули с локальной привязкой к корню», без удаления `replace` (иначе ломается сценарий без `go.work`).

Альтернатива: убрать `replace` и полагаться только на [go.work](go.work) — тогда нужно убедиться, что CI всегда использует workspace.

---

## 5. `mnd` — [contracts/grpc/names.go](contracts/grpc/names.go)

- Ввести именованную константу, например **`maxSanitizedToolNameLen = 64`**, и заменить `64` в условии `len(s) > 64` и в срезе `s[:64]`.

---

## 6. `perfsprint` (3)

**Файл:** [contracts/grpc/names.go](contracts/grpc/names.go)

- `fmt.Sprintf("%d", i)` → **`strconv.Itoa(i)`** (добавить импорт `strconv`).

**Файл:** [contracts/grpc/reflection.go](contracts/grpc/reflection.go)

- Статические сообщения без `%w`: `fmt.Errorf("grpc: reflection: unexpected response type")` → **`errors.New("...")`** (добавить `"errors"` в import).

---

## 7. `protogetter` (3)

**Файл:** [contracts/grpc/reflection.go](contracts/grpc/reflection.go)

- Вместо `s.Name` и проверки на пустоту — **`s.GetName()`** (и при необходимости `s != nil` оставить).
- Цикл `for _, fdBytes := range fdResp.FileDescriptorProto` → **`range fdResp.GetFileDescriptorProto()`** (или эквивалент сгенерированного геттера, если сигнатура иная — сверить с protobuf API).

---

## Проверка

Из корня репозитория:

```bash
(cd contracts/grpc && golangci-lint run ./...)
```

и при необходимости полный **`make lint`**.

Ожидание: **0 issues** в `contracts/grpc`.
~~~~

</details>

## Критерии готовности

Сверить требования и перечисленные проверки из исходной постановки с результатами на целевом коммите.

## Заметки

Изменены contracts/grpc/reflection.go, names.go и dynamic_call.go. Сегодня Reflect делегирует сборку buildToolsFromRegistry. Тесты фильтрации и лимитов находятся в reflection_limits_test.go. Критерий нулевого числа замечаний проверен на текущем модуле.

История изменений — [c76ecb9](https://github.com/skosovsky/toolsy/commit/c76ecb9c6b089fd1a1ed7fd077dac5192c96c17b).

Источник: `.cursor/plans/lint_contracts_grpc_cd01a285.plan.md`. Архивный текст, команды автоматически не выполнять.

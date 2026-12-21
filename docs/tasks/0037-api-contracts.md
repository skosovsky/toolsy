---
id: 0037
title: "Корректное преобразование API контрактов в инструменты"
status: done
priority: high
created: 2026-10-06
---

## Зачем

Сохранить требования по теме «Корректное преобразование API контрактов в инструменты» для сверки с текущими контрактами.

## Что сделать

<details>
<summary>Исходная постановка и порядок работы</summary>

~~~~text
# Task37 Корректное преобразование API контрактов в инструменты

Приоритет: P1. Статус: accepted (100% completeness; correctness accepted; commit `9994082`). Общие правила: [README](README.md). Result boundary и safe JSON — [Task36](task36.md).

## Цель

`contracts/openapi`, `contracts/graphql`, `contracts/grpc` и `toolsy-gen` должны сохранять смысл поддерживаемого исходного контракта. Неподдерживаемые конструкции отвергаются до публикации инструмента с понятной причиной. Задача не требует реализовать все возможности всех протоколов.

## Основания в коде

- `contracts/graphql/introspection.go:introspectionQuery`: лишняя закрывающая скобка и циклический spread `TypeRef`; `introField` не хранит output type.
- `contracts/graphql/mapper.go:buildStaticQuery`: всегда добавляет `{ __typename }`; unknown named input type превращается в string.
- `contracts/openapi/schema.go:schemaToJSONSchemaMap`: копирует небольшой набор keywords и теряет constraints/composition; рекурсивно раскрывает properties без cycle handling.
- `contracts/openapi/schema.go:operationToJSONSchema`: параметры и body объединяются в плоскую map; разные locations могут конфликтовать. Объявление header/cookie не гарантирует их transport encoding.
- `contracts/openapi/parser.go`: map traversal и collision suffix могут делать naming нестабильным.
- `contracts/grpc/reflection.go:buildMessageSchema/fieldToJSONSchema`: recursive messages раскрываются без visited set; streaming methods публикуются наряду с unary.
- `contracts/grpc/dynamic_call.go`: выполнение через unary Invoke; output text truncation может повредить JSON.
- `internal/toolsygen/generator.go`: generated Validate запрещает пустую required string/array без соответствующих min constraints.
- `internal/jsonschemax`: уже есть schema validation, bounded evaluation и защита числовой точности; использовать существующий механизм.

## Контракт и объём изменений

1. Для каждого adapter опубликовать поддерживаемый subset: dialect/version, schema constructs, operation types, parameter locations/encoding, output и ограничения. До кода закрепить валидные/невалидные fixtures из нормативного контракта. Не использовать mocked success response как доказательство валидности исходящего запроса.
2. GraphQL: валидный конечный introspection query без cyclic fragments; input objects/enums/nullability/defaults; явный selection contract для outputs. Scalar вызывается без selection; object возвращает выбранные полезные поля. Selection задаёт host через ограниченный adapter contract, а не произвольную concatenation model input. Unsupported shape/type отвергается при discovery.
3. OpenAPI: сохранить поддержанные constraints, refs и composition без silent weakening. Неподдержанное обнаруживать рекурсивно. Сохранить location и identity параметров; body не обязан быть object. Для поддержанных locations/style/explode сериализация соответствует spec; неподдержанные header/cookie/body/style конструкции не рекламируются как рабочие. Учесть nullable и различия dialect. Naming детерминирован независимо от map iteration.
4. gRPC: cycle-safe schema projection через definitions/references либо явный supported-subset rejection. Проверять protobuf JSON mapping, включая maps/enums/oneof/int64/well-known types; не обещать то, что mapper не сохраняет. В рамках задачи поддерживать unary; streaming methods явно исключать с диагностикой или отклонять выбор, не выполнять их через Invoke. Генерировать/проверять output contract поддержанных методов.
5. Все schema translators ограничивают глубину/объём обхода и корректно различают legal recursion, repeated references и invalid cycles. Не вводить сетевое разрешение arbitrary refs. Лимиты должны приводить к ошибке construction, а не process stack overflow.
6. Generator: source schema — источник истины. Required проверяет presence; пустые values допустимы без `minLength/minItems`. Различать omitted/null/zero там, где это выражено schema. Неподдержанные типы/keywords явно отвергать; расширять subset только для конкретных fixtures задачи. Не создавать второй независимый validator со своей семантикой.
7. Auth/credentials и service connections остаются host inputs. Преобразование endpoint в tool не выдаёт бизнес-права; descriptions/schema не заменяют policy. Не добавлять SDK провайдеров или API gateway в core.

## Приёмка и AAA сценарии

- [ ] GraphQL introspection проходит настоящий parser и schema validation; server fixture проверяет входящий query, scalar/object/enum/input-object cases дают полезные корректные results.
- [ ] Recursive protobuf/OpenAPI schema → discovery → bounded completion с корректными refs либо typed unsupported error; тест выполняется с контролем времени в subprocess и не валит test runner.
- [ ] Minimum/pattern/additionalProperties/composition/nullable fixtures → mapping → одинаковые accept/reject решения исходного и опубликованного поддержанного контракта.
- [ ] Path/query/header/cookie и body collision/array cases → invocation → сервер получает точные значения по правильным locations либо инструмент заранее отвергнут как unsupported.
- [ ] Повторный discovery с разным порядком map → manifests → стабильные names/schema; collisions не переименовывают одну операцию в другую.
- [ ] Streaming gRPC method → discovery/selection → не появляется рабочий unary tool с ложным контрактом.
- [ ] Required `""`, `[]`, `0`, `false`, omitted/null + generated code → execution → результат соответствует source schema; добавить соседние min constraints как negative controls.
- [ ] Большой response → Task36 boundary → valid bounded output либо limit error; нет raw JSON slicing.

## Clear break и поставка

Можно заменить плоские argument DTO, selection API и naming rules; удалить старые mapping paths и compatibility behavior. Обновить `cmd/toolsy-gen`, generated fixtures, все consumers и `contracts/README.md`. Не сохранять потерю schema ради прежних тестов.

Tests/lint: все три `contracts` modules, generator/CLI, `internal/jsonschemax`, affected examples. Protocol conformance — обязательная часть этой задачи. Поддержка новых протоколов и превращение адаптеров в полноценные API clients вне scope.
~~~~

</details>

## Критерии готовности

См. раздел «Приёмка и AAA сценарии» в исходной постановке.

## Заметки

[Коммит по задаче](https://github.com/skosovsky/toolsy/commit/9994082571ce1e3a5a81695f16b40c5f5398b09a). Историческая отметка относится к реализации, а не к повторной проверке всех старых критериев.

Источник: `.cursor/task/task37.md`. Архивный текст, команды автоматически не выполнять.

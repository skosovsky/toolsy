# adapters/sandbox/wazero

Сохраняй testdata/interpreter.wasm, его встраивает go:embed. Проверяй лимиты памяти и доступ к рабочему каталогу.

Из этого каталога запусти `GOWORK=off go test -race ./...`. Общие проверки и задачи описаны в [корневой инструкции](../../../AGENTS.md).

# Toolsy v0.22.1

This patch changes developer tooling and documentation. The public Go API, module dependencies and release commands are unchanged.

- On Debian 12, run `bash scripts/bootstrap-linux.sh`. With system prerequisites installed, use `make setup`.
- Run `make help` for the command list and `make check` for the same build, vet, lint and race tests used by CI. Docker integration and release E2E checks remain separate.
- Start with [AGENTS.md](../../../AGENTS.md) and the [documentation map](../../README.md). The task archive records earlier requirements, including superseded contracts.

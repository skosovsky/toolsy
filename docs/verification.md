# Repository verification

Make uses Go, golangci-lint and Python 3.10+ for test discovery and JSON reporting. Modules are discovered
from go.mod files, excluding hidden directories and vendor. All commands use
GOWORK=off. The release matrix is documented in the [runbook](release/runbook.md).

| Command | Scope |
|---|---|
| `make modules` | List all discovered development modules. |
| `make test` | Fresh ordinary race tests across all modules. |
| `make test-integration` | Files with integration build tag; execute TestIntegration… functions only. |
| `make test-e2e` | Files with e2e build tag; execute TestE2E… functions only. |
| `make test-live` | Files with live build tag; execute TestLive… functions only, including paid calls. |
| `make vuln` | Check govulncheck v1.8.0 and its database timestamp, then scan all modules. |
| `make lint` | Formatting diff and lint without rewriting files. |
| `make fix` | Go fix, formatting and lint fixes; modifies files. |
| `make fuzz` | Every discovered fuzz function separately, 30 seconds per function. |
| `make bench` / `make cover` | Benchmarks / per-module coverage. |

Build tags alone do not exclude ordinary test files. Profile targets combine the tag
with a matching test-name prefix so a module without such tests executes none.
The prefixes TestLive, TestIntegration and TestE2E are reserved. A test
with one of these names must require its matching tag and be discoverable
with that tag alone on each applicable platform. Make checks this before
running test bodies, including ordinary tests and coverage. It then compares
Go test discovery against declarations in the selected source files. An unsupported verification tag combination such as
`integration && !race` fails discovery on platforms where the test applies.
Discovery also checks that benchmarks, fuzz functions and ordinary tests
are reachable in their respective profiles. For example, a benchmark that
requires the race detector blocks `make bench` until it can run in that profile.
A failed or partial module scan stops Make. Candidate checks compare each
invocation with the release module list.
Use the same convention for new tests; each profile runs directly through Go too:

```sh
GOWORK=off go test -race -tags=integration -run '^TestIntegration' ./...
GOWORK=off go test -race -tags=e2e -run '^TestE2E' ./...
```

Recipes use tools from PATH and explicitly propagate command failures.
CI runs lint, fresh unit tests, integration and e2e sequentially.
Make checks the scanner version and database timestamp. Make checks the number of top-level starts and completions against the
inventory, including same-named tests in separate packages. Any failure event
fails the target even if TestMain exits successfully. The report keeps the
process exit code, skip reasons, unexpected executions and missing tests.
Successful benchmarks have a start event without a final pass in Go JSON.
Do not set GOFLAGS that change selection or repeat tests, including -cpu.
Tagged suites must run every selected test. A skip in integration, e2e or live fails the gate.

## Toolsy prerequisites and modules

Every discovered module is tested and published, including both example modules.
Nested module paths must equal the root module path plus their repository directory.
`go.work` remains an optional development convenience; Make and release ignore it.

The host dispatch example has its own go.mod and pinned prompty/flowy/guardy
versions. Its local root replacement checks the current Toolsy implementation.
Semantic fixtures use integration / TestIntegration; no sibling checkout or
copied recipe is required.

Docker integration requires a local Linux Docker daemon with mandatory cgroup
controls, access to the test workspace, and these adapter runtime images:
`bash:5.2`, `node:22-alpine`, `python:3.11-alpine`. Pull them before running the
integration profile. Missing prerequisites fail the selected tests. These images
provide sandbox interpreters; the sandbox itself needs no host Python/PDF installation.

MCP revision and legacy-fallback guards, schema provenance, and protocol fixtures
are ordinary Go tests. There is no separate preflight runner.

Make/release contract tests reside in the root module's test-only internal/release
package. Release e2e tests use disposable source and bare repositories; artifact
tests resolve all modules through a temporary file proxy without development
replacements. They never publish to the production remote.

CI pins Go 1.27.2 and golangci-lint 2.14.0. Local commands use tools from PATH.
The full release matrix also runs live tests, vulnerability checks, coverage,
fuzz campaigns and benchmarks. Account for any costs on each distinct tree.
Historical reports retain their original commands and receipts.

Infrastructure reference: ragy commit `7baab34bdde64f1f6b1b99e89ab66d0b072fc6c5`.

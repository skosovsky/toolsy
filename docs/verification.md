# Repository verification

Make uses Go, golangci-lint and Python 3.10+ for test discovery and JSON reporting. Modules are discovered
from go.mod files, excluding hidden directories and vendor. All commands use
GOWORK=off. The release matrix is documented in the [runbook](release/runbook.md).

| Command | Scope |
|---|---|
| `make help` | List supported commands. |
| `make setup` | Install pinned tools and download dependencies for all modules. |
| `make build`, `make vet` | Build without retaining binaries, then run static checks. |
| `make fmt` | Format sources using Go and the configured formatters. |
| `make check` | Run build, vet, lint and test. Integration and e2e are separate CI steps. |
| `make modules` | List all discovered development modules. |
| `make test` | Fresh ordinary race tests across all modules. |
| `make test-integration` | Files with integration build tag; execute TestIntegration… functions only. |
| `make test-e2e` | Files with e2e build tag; execute TestE2E… functions only. |
| `make test-live` | Files with live build tag; execute TestLive… functions only, including paid calls. |
| `make vuln` | Check govulncheck v1.11.0 and its database timestamp, then scan all modules. |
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
CI runs make setup, make check, integration and e2e sequentially.
Make checks the scanner version and database timestamp. Make checks the number of top-level starts and completions against the
inventory, including same-named tests in separate packages. Any failure event
fails the target even if TestMain exits successfully. The report keeps the
process exit code, skip reasons, unexpected executions and missing tests.
Successful benchmarks have a start event without a final pass in Go JSON.
Do not set GOFLAGS that change selection or repeat tests, including -cpu.
Tagged suites must run every selected test. A skip in integration, e2e or live fails the gate.

## Reproducible graph checks

The 2026-12-18 baseline compares the published v0.20.9 tree (8fa7328,
versioned Toolsy dependencies) with development main (533fb2d, local
replacements confined to this repository). Both use Go 1.27.1 and
golangci-lint 2.14.0. The target uses Go 1.27.5, golangci-lint 2.16.0
and govulncheck 1.11.0. Record the scanner database timestamp on every run.
CI uses actions/checkout v7.0.1 and actions/setup-go v7.1.0.
Check the linter configuration with `golangci-lint config verify`.
The 2.16 configuration calls the exhaustive map check `mapliteral`.
Keep it enabled alongside switch checks. Use the repository version of
`cmd/toolsy-gen` so generated files match the library being tested.

The local verification toolchain used Git 2.56.1, GNU Make 4.4.1,
Bash 5.3.20, Python 3.15.3 and Docker CLI 29.10.2 with a local
29.9.2 daemon. These versions describe the test environment. The
Docker daemon is managed by the host. Sandbox interpreter images
are part of the adapter contract and versioned separately.

Keep the baseline immutable. On v0.20.9 missing internal module
checksums prevent some readonly checks. Record those failures first.
In a separate copy run `go mod download` for the versioned Toolsy
requirements of each module, confirm only go.sum files changed and
repeat the checks. Keep the two sets of results separate.

| Scope | Tracked module directories |
|---|---|
| Workspace | `.`, `adapters/sandbox/docker`, `adapters/sandbox/e2b`, `adapters/sandbox/host`, `adapters/sandbox/starlark`, `adapters/sandbox/wazero` |
| Workspace | `agents`, `contracts/graphql`, `contracts/grpc`, `contracts/openapi`, `examples/host_dispatch_integration`, `examples/resiliency`, `ext/toolsyotel`, `mcp` |
| Outside go.work | `mcp/testdata/consumer`, `mcp/testdata/sdkcheck` |
| Workspace | `toolkits/document`, `toolkits/fstool`, `toolkits/httptool`, `toolkits/human`, `toolkits/mail`, `toolkits/memory` |
| Workspace | `toolkits/prompts`, `toolkits/rag`, `toolkits/sqltool`, `toolkits/timetool`, `toolkits/web` |

Compare `make modules` with tracked go.mod directories and update this
inventory whenever a module is added. Run these commands in each of the
27 directories on the baseline and after each dependency update group.

```sh
export GOWORK=off
go mod tidy -diff
go mod verify
go list -m all
go list -deps -test ./...
go test -mod=readonly -count=1 -race ./...
go vet ./...
golangci-lint run --allow-serial-runners ./...
govulncheck ./...
```

Run the Make integration and e2e profiles separately on isolated resources.
On the original 25-module workspace compare the Go 1.27.1 scan with Go
1.27.5, then with x/net v0.64.0 in a disposable workspace only. The actual
module graphs target x/net v0.65.0, mimetype v1.4.17, validator v10.30.6,
google/jsonschema-go v0.4.4, santhosh-tekuri/jsonschema/v6 v6.0.3,
x/mod v0.44.0, x/text v0.45.0, x/crypto v0.62.0, x/sync v0.25.0,
x/sys v0.51.0, x/term v0.49.0, x/time v0.16.0, x/tools v0.54.0,
go.yaml.in/yaml/v4 v4.0.0 for manifest loading and the agents schema test.
Dependencies still importing go.yaml.in/yaml/v3 or gopkg.in/yaml.v3
use their respective v3.0.6 and v3.0.1 paths. Never redirect those
imports across major versions. Dependencies with no packages in
the test build can select lower versions through their importers.
Avoid adding artificial requirements that tidy removes.
Use `go list -m all` to check selected versions after minimal version selection.

A fresh external module must resolve the versioned archives without a workspace
or replacements. Import only the core, construct a registry offline, run
`toolsy-gen` twice and compare the outputs. Inspect the compiled dependency
list for both schema engines and x/text. The core must not pull in the MCP
SDK, telemetry SDKs or database drivers. Missing versions and unexpected
replacements fail verification.

## Toolsy prerequisites and modules

Every discovered module is tested and published, including both example modules.
Nested module paths must equal the root module path plus their repository directory.
`go.work` remains an optional development convenience; Make and release ignore it.

`examples/host_dispatch_integration` has its own go.mod and pinned prompty/flowy/guardy
versions. Its local root replacement checks the current Toolsy implementation.
Semantic fixtures use integration / TestIntegration; no sibling checkout or
copied recipe is required.

Docker integration requires a local Linux Docker daemon with mandatory cgroup
controls, access to the test workspace, and six runtime images. Run the digest-pinned
Docker pulls in [the shared image script](../scripts/docker-images.sh) before selecting integration.
The profile checks both the current defaults and the previous Bash, Node and
Python lines via explicit image mappings. Missing prerequisites fail the selected tests. These images
provide sandbox interpreters; the sandbox itself needs no host Python/PDF installation.

MCP revision and legacy-fallback guards, schema provenance, and protocol fixtures
are ordinary Go tests. There is no separate preflight runner.

Make/release contract tests reside in the root module's test-only internal/release
package. Release e2e tests use disposable source and bare repositories; artifact
tests resolve all modules through a temporary file proxy without development
replacements. They never publish to the production remote.

CI uses Go 1.27.5. The setup script pins golangci-lint 2.16.0 and govulncheck 1.11.0. Make searches .tools/bin and .tools/go/bin before PATH.
The full release matrix also runs live tests, vulnerability checks, coverage,
fuzz campaigns and benchmarks. Account for any costs on each distinct tree.
Historical reports retain their original commands and receipts.

Infrastructure reference: ragy commit `7baab34bdde64f1f6b1b99e89ab66d0b072fc6c5`.

## Local CI for committed HEAD

Use a clean main checkout with Docker (Linux containers), act 0.2.97, Bash,
Python 3.10+ and Go 1.27.5. Run `bash scripts/install.sh` from a trusted checkout,
then `make ci-local`. See [installation and readiness](installation.md).
The installer runs a separate compile-only warmup workflow. For the working
tree use `make check-local` on the native self-hosted act runner.
The target clones HEAD without ignored files and uses an empty home and empty
env, secret and variable files. It runs only .github/workflows/ci.yml with
catthehacker/ubuntu:act-latest on native linux/arm64 or linux/amd64. The installer pulls a missing runner image and prints its ID. The runner needs network access for
actions, public modules and six sandbox images, plus a local Docker socket.
The runner uses Docker --init to reap orphaned guest processes during host tests.
Use a disposable Docker host with no production credentials.
Require three completed check jobs (PR targeting main, push to main, push to
v0.0.0-local). There is no matrix. Verify step output even on exit zero.
No tag is created. Keep GitHub workflow 252220638 disabled.

Run `make check-published` separately to exercise six temporary Go modules
outside the workspace. Each uses published Toolsy v0.22.2, including httptool
where applicable. The minimum peer pins live in scripts/check-published.py.
The current pins come from each module manifest. The script rejects MVS
drift and replacements. Development and release candidate checks continue
to use the module discovery and archive preparation described in the runbook.

For trusted fixtures on a disposable development host with no cgroup driver,
run `TOOLSY_DEV_NO_CGROUPS=1 make ci-local`. On such a host the Docker tests
first verify strict refusal, then run both image sets and lifecycle checks
without the four cgroup assertions. All other restrictions remain mandatory.
The flag only affects test fixtures. A development run cannot certify resource
limits. For the optional local release procedure, see the
[release runbook](release/runbook.md#local-docker-without-cgroups).

Run one local CI invocation per daemon. Concurrent act jobs can share a
container name. The runner mounts a new integration temp directory at the
same absolute path on both sides of the Docker socket. Ensure Docker Desktop
can share the system temp directory. For each sandbox image the workflow
pulls its pinned digest for the cached architecture, or the native platform
on first use. All six pulls and the execution tests remain mandatory.

# Releasing toolsy

For the v0.20.9 to v0.21.0 transition, check the [release notice](../releases/v0.21.0/NOTICE.md) against the selected tag and the prepared module graph before confirming publication.

Use Bash, Git with `show-ref --exists`, Python 3.10+, GNU Make, Go, golangci-lint and govulncheck v1.11.0.
Start on clean main. Preserve untracked work in the original repository and
use a separate clone. Export GIT_ALLOW_PROTOCOL=https:file and append false
values for commit.gpgSign, tag.gpgSign and push.gpgSign to the existing
GIT_CONFIG_COUNT pairs. Commits, lightweight tags and pushes are unsigned.
A single origin for github.com/skosovsky/toolsy is required. The canonical
SSH spelling maps to HTTPS in memory. Local bare paths are for tests only.
The URL must not double as a configured remote name in either checkout.
Rewrites, multiple destinations and changes during recovery block delivery.

## Local Docker without cgroups

Strict verification is the default. On a disposable Linux development host
with Docker reporting `CgroupDriver=none`, a maintainer may explicitly export
`TOOLSY_DEV_NO_CGROUPS=1` for trusted fixtures before source acceptance.
Use the same value for candidate verification, retries, resume and finish.
The verification receipt records `docker-profile: allow-no-cgroups` in this
mode. Changing the setting invalidates reuse of that receipt.

Run the complete test inventory through act. For a local runner, execute the
acceptance commands below inside a self-hosted act job. The release script
requires an interactive terminal to publish. After a verified noninteractive
run stops at that prompt, review the logs and use `make release-resume`
interactively with the same environment.

Both image sets, lifecycle, strict refusal and the other isolation assertions
remain mandatory. Record in the release evidence that memory, swap, CPU and
PID enforcement were not measured on a driverless daemon. Production callers
still require all bounds by default. Never use this mode with untrusted code.

## Source acceptance

Store logs outside the checkout. Run the following commands in order on the
same commit. Provide an authorized test environment and budget for live tests
on both source and any distinct candidate. Stop on errors, missing suites,
unexplained skips or unknown results. Docker prerequisites are in
[verification](../verification.md). CI covers lint through e2e.

```sh
set -e
source_sha=$(git -c commit.gpgSign=false -c tag.gpgSign=false -c push.gpgSign=false rev-parse --verify HEAD)
make modules
make lint
make test
make test-integration
make test-e2e
make test-live
make vuln
make cover
make fuzz
make bench
test "$source_sha" = "$(git -c commit.gpgSign=false -c tag.gpgSign=false -c push.gpgSign=false rev-parse --verify HEAD)"
make release RELEASE_SOURCE="${source_sha:?}"
```

Use make release-patch RELEASE_SOURCE="$source_sha" separately for a patch.
An explicit commit must belong to main and allow fast-forward from remote
main. The highest remote root tag determines the next patch or pre-v1 minor.
A break requires a regular tracked docs/releases/<version>/NOTICE.md in
that commit. Major import path migrations require separate preparation.

The script prepares a private checkout and validates directory-derived
module names, manifest file types, Git export contents and tag availability
before activating a transaction. A Git export filter that removes or alters
tracked files blocks the release. Only
go.mod and go.sum may change. The Go helper builds archives from staged trees and the final commit through
`x/mod/zip.CreateFromVCS`. A private file proxy and fresh module cache
serve internal archives with workspace and replacements disabled. Public
dependencies retain checksum database verification. A consumer resolves
the exact versions. The complete sequence above through bench runs on the
prepared commit. The receipt binds the candidate and module inventory.
Check the displayed source, candidate, version, destination and every ref.
Only confirm after reviewing the logs. One atomic push advances main to
source and creates each root and nested tag directly at candidate.
A refusal retains the candidate. Never force or retry with a new bump.

## Recovery

Format 4 records are under library-releases/active in the Git common directory.
After a crash verify the process has exited before removing a stale lock.
Use make release-inspect to refresh remote observations. An incomplete
inventory cannot establish delivery. Each module path must match its directory
and the root module declared in the selected source, including during recovery. Recheck it against the original source. Resolve unknown
outcomes, partial delivery and collisions before proceeding. Never edit the
records. Use make release-resume for the same transaction. A missing gate
requires a fresh check and budget. A matching receipt avoids repeating live
tests. A mismatched receipt or a stale version blocks publication.
Use make release-abandon only for unsubmitted preparation. This checks
unchanged remote main and absence of every proposed tag, then archives the
attempt. Correct the source and start again. A push attempt disables abandon.
After complete delivery, make release-finish verifies every ref and source
ancestry again before archiving. Older records require their original tooling.

Before source acceptance run [local CI](../verification.md#local-ci-for-committed-head) on the same commit. Require all three check jobs including make check-published. GitHub CI stays disabled. Record workflow state before and after delivery. Retain all source and candidate gates above.

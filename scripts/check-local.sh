#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/env.sh
# act's Git library may reject cloud worktreeConfig. Use a clean launcher
# directory and explicitly run the check against the actual working tree.
root="$PWD"
export GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)"
export GOLANGCI_LINT_CACHE="${GOLANGCI_LINT_CACHE:-$HOME/.cache/toolsy/lint}"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/toolsy-check.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
git clone -q --local --no-checkout "$root" "$tmp/launcher"
cd "$tmp/launcher"
mkdir "$tmp/home"
HOME="$tmp/home" "$root/.tools/bin/act" push -W "$root/scripts/check-local.yml" \
  -P self-hosted=-self-hosted --env "TOOLSY_CHECKOUT=$root" \
  --env-file /dev/null --secret-file /dev/null --var-file /dev/null

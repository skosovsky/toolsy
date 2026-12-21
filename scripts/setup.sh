#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(awk '$1 == "go" { print $2; exit }' go.mod)
tools="$PWD/.tools"
export GOWORK=off GOTOOLCHAIN=local GOBIN="$tools/bin"
export PATH="$GOBIN:$tools/go/bin:$PATH"
mkdir -p "$GOBIN"
tmp=$(mktemp -d "$tools/setup.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

if [[ $(go env GOVERSION 2>/dev/null || true) != "go$version" ]]; then
  case "$version-$(uname -s)-$(uname -m)" in
    1.27.5-Linux-x86_64) arch=amd64; sha=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;;
    1.27.5-Linux-aarch64) arch=arm64; sha=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;;
    *) echo "Install Go $version and rerun setup" >&2; exit 1 ;;
  esac
  curl -fsSL --retry 3 "https://go.dev/dl/go$version.linux-$arch.tar.gz" -o "$tmp/go.tgz"
  echo "$sha  $tmp/go.tgz" | sha256sum -c -
  tar -xzf "$tmp/go.tgz" -C "$tmp"
  if [[ -e "$tools/go" ]]; then
    echo "Move the existing .tools/go aside before installing Go $version" >&2
    exit 1
  fi
  mv "$tmp/go" "$tools/go"
fi
go version
python3 -c 'import sys; assert sys.version_info >= (3, 10), "Python 3.10+ required"'
install_tool() {
  local path=$1 module=$2 pin=$3
  if ! go version -m "$GOBIN/${path##*/}" 2>/dev/null | awk -v m="$module" -v v="$pin" '$1=="mod" && $2==m && $3==v {ok=1} END {exit !ok}'; then
    go install "$path@$pin"
  fi
}
install_tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint github.com/golangci/golangci-lint/v2 v2.16.0
install_tool golang.org/x/vuln/cmd/govulncheck golang.org/x/vuln v1.11.0
make --no-print-directory -s modules | while IFS= read -r module; do
  printf '[setup] %s\n' "$module"
  # Generator tests run tidy in isolated consumers. Preload their indirect
  # test dependencies without expanding the repository's go.sum files.
  (
    cd "$module"
    cp go.mod "$tmp/check.mod"
    cp go.sum "$tmp/check.sum"
    go mod download -modfile="$tmp/check.mod" all
  )
done

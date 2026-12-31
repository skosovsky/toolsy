#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(awk '$1 == "go" { print $2; exit }' go.mod)
tools="$PWD/.tools"
mode=${1:-setup}
export GOWORK=off GOTOOLCHAIN=local GOBIN="$tools/bin"
export PATH="$GOBIN:$tools/go/bin:$PATH"
mkdir -p "$GOBIN"
tmp=$(mktemp -d "$tools/setup.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

if [[ $(go env GOVERSION 2>/dev/null || true) != "go$version" ]]; then
  [[ "$mode" != --check ]] || { echo "Need Go $version" >&2; exit 1; }
  machine=$(uname -m)
  [[ "$machine" != aarch64 ]] || machine=arm64
  case "$version-$(uname -s)-$machine" in
    1.27.5-Linux-x86_64) arch=linux-amd64; sha=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;;
    1.27.5-Linux-arm64) arch=linux-arm64; sha=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;;
    1.27.5-Darwin-x86_64) arch=darwin-amd64; sha=830cfc7aa9cac957f03908131bee2a0e0e5d5b22f1596e2b5dcdd8740e1ee597 ;;
    1.27.5-Darwin-arm64) arch=darwin-arm64; sha=fc3e42ad253316ca380b8c79650e5949a2070035240bcba14020400eef19d2b0 ;;
    *) echo "Install Go $version and rerun setup" >&2; exit 1 ;;
  esac
  curl -fsSL --retry 3 "https://go.dev/dl/go$version.$arch.tar.gz" -o "$tmp/go.tgz"
  python3 - "$tmp/go.tgz" "$sha" <<'PYTHON'
import hashlib, sys
from pathlib import Path
if hashlib.sha256(Path(sys.argv[1]).read_bytes()).hexdigest() != sys.argv[2]:
    sys.exit("Go archive checksum mismatch")
PYTHON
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
    [[ "$mode" != --check ]] || { echo "Need $path@$pin" >&2; exit 1; }
    go install "$path@$pin"
  fi
}
install_tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint github.com/golangci/golangci-lint/v2 v2.16.0
install_tool golang.org/x/vuln/cmd/govulncheck golang.org/x/vuln v1.11.0
if [[ "$mode" == --check ]]; then exit 0; fi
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

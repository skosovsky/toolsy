# Source from the Toolsy root in Bash or zsh. No global shell or Go settings.
export PATH="$PWD/.tools/bin:$PWD/.tools/go/bin:$PATH"
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=1
if [ -n "${CODEX_PROXY_CERT:-}" ] && [ -w /workspace ]; then
  export GOPATH="${GOPATH:-/workspace/.go-path}"
  export GOCACHE="${GOCACHE:-/workspace/.go-cache}"
  export GOLANGCI_LINT_CACHE="${GOLANGCI_LINT_CACHE:-/workspace/.lint-cache}"
elif [ ! -w "$HOME" ]; then
  export GOPATH="${GOPATH:-$PWD/.cache/go}"
  export GOCACHE="${GOCACHE:-$PWD/.cache/go-build}"
  export GOLANGCI_LINT_CACHE="${GOLANGCI_LINT_CACHE:-$PWD/.cache/lint}"
fi

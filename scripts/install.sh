#!/usr/bin/env bash
# Repeatable setup for developer machines. CI jobs call make setup, never this script.
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/env.sh
mode=${1:---full}
case "$mode" in
  --full|--host-only|--check) ;;
  *) echo 'Usage: bash scripts/install.sh [--full|--host-only|--check]' >&2; exit 2 ;;
esac

has_python() { python3 -c 'import sys; sys.exit(sys.version_info < (3, 10))' 2>/dev/null; }
has_git() { git show-ref --exists HEAD >/dev/null 2>&1 || [[ $? == 2 ]]; }
host_prerequisites() {
  command -v make >/dev/null && command -v curl >/dev/null && has_git && has_python &&
    printf '#include <stdlib.h>\n' | cc -x c -fsyntax-only - >/dev/null 2>&1 &&
    { [[ $(uname -s) != Linux ]] || command -v tini >/dev/null; }
}

if [[ "$mode" != --check ]]; then
  mkdir -p .tools/bin
  case "$(uname -s)" in
    Linux)
      if ! command -v tini >/dev/null && docker-init --version 2>/dev/null | grep -q '^tini version'; then
        ln -s "$(command -v docker-init)" .tools/bin/tini
        hash -r
      fi
      if ! host_prerequisites; then bash scripts/bootstrap-linux.sh --packages-only; fi
      ;;
    Darwin)
      xcode-select -p >/dev/null 2>&1 || { echo 'Install Command Line Tools with xcode-select --install' >&2; exit 1; }
      if ! has_python || ! has_git; then
        command -v brew >/dev/null || { echo 'Install Homebrew or Python 3.10+ and Git 2.46+' >&2; exit 1; }
        if ! has_python; then brew install python; fi
        if ! has_git; then brew install git; fi
        hash -r
      fi
      ;;
    *) echo 'Expected Linux or macOS' >&2; exit 1 ;;
  esac
fi
host_prerequisites || { echo 'Need Git with show-ref --exists, Make, curl, Python 3.10+, C compiler and Linux tini' >&2; exit 1; }

if [[ "$mode" != --check ]]; then
  make setup
  python3 scripts/act_env.py install
  bash scripts/warm-go.sh
else
  bash scripts/setup.sh --check
  go run -mod=readonly ./examples/calculator
fi
if [[ "$mode" == --host-only ]]; then
  echo 'Host ready. Run bash scripts/install.sh with a running local Docker daemon before CI.'
  exit 0
fi
if ! docker info >/dev/null 2>&1; then
  echo 'Start a local Docker Engine or Docker Desktop with Linux containers, then rerun bash scripts/install.sh.' >&2
  exit 1
fi
if [[ "$mode" == --full ]]; then
  python3 scripts/act_env.py runner
  bash scripts/docker-images.sh warm
  bash scripts/local-ci.sh --warm
  stamp=$(python3 scripts/act_env.py fingerprint)
  printf '%s\n' "$stamp" >.tools/install.sha256
fi
python3 scripts/act_env.py check
bash scripts/docker-images.sh check
if [[ ! -f .tools/install.sha256 || $(cat .tools/install.sha256) != "$(python3 scripts/act_env.py fingerprint)" ]]; then
  echo 'Installation inputs changed. Run bash scripts/install.sh' >&2
  exit 1
fi
echo 'Toolsy host and local CI prerequisites ready.'

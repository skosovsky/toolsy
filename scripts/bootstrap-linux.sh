#!/usr/bin/env bash
# Debian 12 / Ubuntu 24.04, root or non-interactive sudo.
set -euo pipefail
cd "$(dirname "$0")/.."
admin=()
if (( EUID != 0 )); then admin=(sudo -n); fi
"${admin[@]}" apt-get update
"${admin[@]}" env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-remove --no-install-recommends \
  ca-certificates curl git make gcc libc6-dev python3 tini
if [[ ${1:-} != --packages-only ]]; then make setup; fi

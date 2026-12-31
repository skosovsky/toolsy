#!/usr/bin/env bash
set -euo pipefail
mode=${1:-pull}
case "$mode" in pull|warm|check) ;; *) exit 2 ;; esac
pull_once() {
  # Docker cannot store two platforms under the same pinned digest.
  if arch=$(docker image inspect --format '{{.Architecture}}' "$1" 2>/dev/null); then
    docker pull --platform "linux/$arch" "$1"
  else
    docker pull "$1"
  fi
}
pull_runtime() {
  if [[ "$mode" != pull ]]; then
    if docker image inspect "$1" >/dev/null 2>&1; then return 0; fi
    if [[ "$mode" == check ]]; then echo "Missing Docker image $1" >&2; return 1; fi
  fi
  for delay in 2 5 10; do
    pull_once "$1" && return 0
    sleep "$delay"
  done
  pull_once "$1"
}
pull_runtime bash@sha256:49b882089531d6457c176fd8b0268c732b45a9312a76fe0a28901867edfceee0 # bash:5.2
pull_runtime node@sha256:83d923b3c7447fd998cbada9d918d67f64efc7375a104f4ce681f0e8cd496400 # node:22-alpine
pull_runtime python@sha256:66efe2080936ef8bc36355278e0df15159d1287a020af34176d0079e9b8d4586 # python:3.11-alpine
pull_runtime bash@sha256:86e6fc84d9b6aee1501da6eeaf3b5c89b7c3dc2b57de12fa4c642d02f8b66fd1 # bash:5.3.20
pull_runtime node@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 # node:26.15.1-alpine
pull_runtime python@sha256:13776e2caf0d34b5e76aedb7cec8682d4912b694e2cfda15ec7391124c1d211b # python:3.15.3-alpine

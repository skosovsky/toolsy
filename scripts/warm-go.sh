#!/usr/bin/env bash
# Compile only. Never execute tests, including paid live profiles, during install.
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/env.sh
make --no-print-directory -s modules | while IFS= read -r module; do
  printf '[warm] %s\n' "$module"
  (
    cd "$module"
    go build -mod=readonly -o /dev/null ./...
    go test -mod=readonly -race -c -o /dev/null ./...
  )
done
go run -mod=readonly ./examples/calculator

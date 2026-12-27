# Resilient HTTP GET

From this directory, run `GOWORK=off go run .` for a loopback request or
`GOWORK=off go test -race -count=1 ./...` for route, timeout and cancellation
checks. Routery v0.8.1 wraps a read-only GET. A timeout can leave writes in an
unknown state. Do not apply this retry policy to writes without deduplication.
Run `make check-published` from the root to repeat with published Toolsy and
httptool, including the v0.7.3 Routery baseline.

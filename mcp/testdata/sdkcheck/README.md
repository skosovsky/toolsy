# SDK-only characterization fixture

Run GOWORK=off go test -race -count=1 ./... here. The [module manifest](go.mod) pins the SDK and OAuth dependency. This fixture
has no Toolsy dependency and no replacement directives.

Assertions intentionally describe known SDK limitations, not the desired upstream
contract. See ../../README.md for numeric/raw/unknown-field/cache/lifecycle
constraints and issues. ProgressAfterSDKTerminalBeforeMiddlewareReturns is a
public-middleware reproduction of the missing pre-Await retirement boundary.
Subscription ACK/filter/error handles and cancellable Wait are absent from the
public SDK API; inspect the pinned source/client.go on upgrade. Do not add a
private API access or transport wrapper to turn that absence into fake parity.

Before upgrading, review assertion changes and upstream issues, then remove fixed
limitations from the module contract and run the adapter/core/consumer suites.

## SDK v1.9.1 and protocol 2026-07-28

Historical v1.8.0 observations in the design are superseded here.
Run GOWORK=off go test -mod=readonly -count=1 -race ./... separately.
The public API probes cover tools/list, tools/call, resources/read,
subscription lifecycle and negotiation down to 2025-11-25. They establish
no optional extension support. TestIntegerInputs distinguishes mathematical
integers (3.0 and 1e2) from 3.5 and checks original raw arguments. Default
structured numbers and explicit nulls survive. Schema and metadata can
still round. The closure test requires typed cancellation as well as
ErrConnectionClosed. Wrapped JSON-RPC Data is still lost.

TestFrameBoundary splits a stream at different read sizes.
TestBoundedResourceCache checks positive TTL, zero TTL and eviction.
TestCrossOriginRefusal uses the SDK OAuth hook on two local origins.
The adapter tests exercise a local streaming proxy and saved Round
migration separately. See [adapter boundaries](../../README.md#numeric-boundaries).

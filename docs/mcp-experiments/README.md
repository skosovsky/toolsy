# MCP applicability lab

These four isolated examples use synthetic inputs. Run them outside normal
package builds. They require no API, migration or default limit change. Check
applicability before implementing any optional protocol.

## 1. Is eager discovery the startup bottleneck?

Use the two public testdata/performance/zalo_list_groups schemas. Serialize
list_%04d pairs for 1000 and 2000 entries, then omit outputSchema for 1000
and five. Compare compact arrays with sums of real SDK ListToolsResult page
bytes as charged by fetchCatalog. Independently time loopback HTTP transfer
of the same page bodies, JSON parsing, proxy construction and a new SDK
client through its first completed registry call. Measure allocations and
live heap. Reject any partial snapshot on failure. Test exact and one beyond
128 pages, 10000 descriptors and 8 MiB across pages. Also reject duplicate
names, cursor cycles and stale authorization between steps.

For the local example host only, compare the median of three warm-process,
new-session runs at 1000 with a two-second first-result reference. Consider
proxy cost material at 25% of that budget. A lazy prototype additionally
requires an agreed consumer budget with a material measured construction cost.
Server search and bounded schema lookup separately require a real consumer
exceeding import limits and an agreed typed call route. Synthetic excess alone
cannot authorize either. The importing host owns both decisions.

## 2. Does document aggregation require a program runner?

Use only the existing TestExtractCSV_Success fixture from toolkits/document,
data.csv with a,b and rows (1,2) and (3,4). The host selects the source and
expected row IDs before reduction. Compare two independent wire results with
one deterministic Go reduction for count, ordered IDs and exact integer
sum of b. Measure compact payload bytes and time including validation and
encoding. Require two rows, IDs 1 and 3, sum 6 and rejection of missing,
duplicate and foreign data. Prefer the reducer if sufficient regardless of
timing. Only a specific missing operation and an independently isolated
executor would justify a runner. The application owns the reduction.

## 3. Should a client upload out of band?

Test the 2026-07-28 inline Files contract on the SDK HTTP fixture. Require
per-request authorization, capability-specific pagination, decoded byte and
MIME checks, and zero handler calls on denial. Compare the November and
December proposals separately. Use an inert local target, owner, operation,
right revision and digest. Require zero bytes transmitted even on the positive
dry run. Reject any substitution or revocation before handoff. Do not ship
external upload before both a stable contract and a verified host client exist.
The client and transport owners must demonstrate interoperability.

## 4. Is a durable Tasks adapter justified?

Look for a compatible per-call Tasks v0.2.3 client, a confirmed long report
and durable host storage plus a restartable executor. Absence of any prerequisite
ends this experiment with a negative applicability decision. Verify rejection
of the work_42 task fixture without automatic retry. Only once the prerequisites
exist should the host demonstrate both sides on an approved operation, durable
identity before acknowledgement, immediate reads, lost response recovery,
continued execution after restart, ownership checks, cancellation races, expiry
and clarification with one effect. The host owns execution, storage and TTL.
Flowy may own waiting.

## Reproduction and decisions

From the repository root with Go 1.27.5 and Python 3 run
`GOWORK=off GOMAXPROCS=6 python3 docs/mcp-experiments/run.py`.
Append `-race` for a separate correctness run. The script mounts the text fixtures
as tests in mcp via a temporary Go overlay and uses loopback only after
dependencies are available. It also runs the existing Files, discovery and
unsupported-result controls. See [results](results.md) for the measurements.

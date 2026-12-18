# Choosing schemas inside a view

**Keep local search off by default.** At both 100 and 1000 tools it covered
all targets in 20/27 answerable queries (74.07%), below the 95% gate.
Tags covered 7/27 (25.92%, truncated). Individual coverage was 26/33
(78.78%) versus 10/33 (30.30%). Schema traffic fell from 1,051,706 to
267,454 bytes at 100 and from 10,593,506 to 2,422,054 at 1000. The seven
misses per size were Russian branch-number requests. For example, in
`покажи сводку филиала 0019` the number is a separate term, while
`report_0019` is a whole name token. The tag `сводка` does not match the inflected
`сводку`, and the shared English descriptions match no terms. All scores
were zero, producing seven empty results per size before sorting. No post-evaluation retuning was performed.

Both source and local denial tests observed zero unauthorized disclosures
and executions, including guessed names, role change, restoration, SDK
invalidation and replacement generations. This covers the fixtures only.
These are two examples from one project. No independent pair of consumers
or measured reduction in their code supports extracting a library package.

## Reproduction

Follow the [fixed protocol and commands](README.md#optional-schema-selection-experiment).
Go 1.27.5, darwin/arm64, Python 3.15.3, tiktoken 0.14.0, o200k_base.
The test builds explicit views over MockTool fixtures. It verifies that
reversing registration and authorization order leaves each selection unchanged.
Each size has two development queries excluded from the evaluation. All methods
use the same 1000-name and 393216-byte per-request cap. The exact-fit and
one-byte-short tests use smaller host budgets and count the full wrapper.

The independent adoption control produced the following compact UTF-8 byte
counts for `report_%04d`. Only this table assumes an immediate hit without
history. Each report adds 171 bytes including its separator.

| Tools | Full | First search | Second search | Both |
|---:|---:|---:|---:|---:|
| 15 | 2566 | 1011 | 1866 | 2877 |
| 100 | 17101 | 1011 | 1866 | 2877 |
| 1000 | 171001 | 1011 | 1866 | 2877 |

## Retrieval and five-step completion

Complete and individual hits use the first five names before fallback.
Full is shown in lexical order for that column only. All full projections
contained all targets. Misses count queries missing at least one required action
from the actual projection before fallback. For example, tags at size 3
missed three actions across two queries, so the table shows two misses. Each size also has two
unanswerable queries. Both retrieval methods returned zero false positives
on those rows. Full has no no-match decision. No measured request overflowed
the byte or count limit. The separate pin test rejects both insufficient
count and insufficient bytes. No-match and budget denial are distinct.

| Size | Mode | Complete | Individual | Misses | Finished / rows | Steps total | Max |
|---:|---|---:|---:|---:|---:|---:|---:|
| 3 | full | 5/5 | 8/8 | 0 | 7/7 | 15 | 4 |
| 3 | tags | 3/5 | 5/8 | 2 | 6/7 | 23 | 5 |
| 3 | local | 5/5 | 8/8 | 0 | 7/7 | 22 | 5 |
| 11 | full | 4/12 | 9/17 | 0 | 14/14 | 31 | 4 |
| 11 | tags | 7/12 | 10/17 | 5 | 13/14 | 49 | 5 |
| 11 | local | 12/12 | 17/17 | 0 | 14/14 | 45 | 5 |
| 13 | full | 4/12 | 9/17 | 0 | 14/14 | 31 | 4 |
| 13 | tags | 7/12 | 10/17 | 5 | 13/14 | 49 | 5 |
| 13 | local | 12/12 | 17/17 | 0 | 14/14 | 45 | 5 |
| 15 | full | 4/12 | 9/17 | 0 | 14/14 | 31 | 4 |
| 15 | tags | 7/12 | 10/17 | 5 | 13/14 | 49 | 5 |
| 15 | local | 12/12 | 17/17 | 0 | 14/14 | 45 | 5 |
| 100 | full | 4/27 | 9/33 | 0 | 29/29 | 62 | 4 |
| 100 | tags | 7/27 | 10/33 | 20 | 28/29 | 110 | 5 |
| 100 | local | 20/27 | 26/33 | 7 | 29/29 | 98 | 5 |
| 1000 | full | 4/27 | 9/33 | 0 | 29/29 | 62 | 4 |
| 1000 | tags | 7/27 | 10/33 | 20 | 28/29 | 110 | 5 |
| 1000 | local | 20/27 | 26/33 | 7 | 29/29 | 98 | 5 |

Full and local finished all small profiles. Local used all five steps for
the three-action request. Tags missed that group and exhausted the limit
before its final answer at every size. Its totals include that partial run.
At size 3, local used 2430 tokens versus 2204 for full. The 11–15 action
fixtures saved tokens with local search but required another step. These
synthetic labels do not establish a benefit on real five-step workflows.

## Whole conversation totals

Schema bytes include every transmitted tools array. Wire bytes and cold
tokens include all requests and responses with repeated history, returned
hits and misses. The warm column counts tokens left after replaying the
identical requests with a hypothetical perfect input cache. This saves
exactly cold minus warm tokens under that assumption and no wire bytes.
It is an upper bound on reuse. No live model, provider cache, network
latency, billing or user traffic was measured.

Milliseconds are totals from one local run and vary. Select covers Go
ranking and cost serialization. Replay covers Python assembly and JSON
encoding of all steps including fallback, excluding tokenization, file I/O,
Go selection, live tools and model generation. The oracle supplies the target
calls or abstains and detects misses without a model. Tool results are fixed.
For example only, `tool_search` is a synthetic descriptor in the replay.

| Size | Mode | Schema B | Wire B | Cold tokens | Warm tokens | Select ms | Replay ms |
|---:|---|---:|---:|---:|---:|---:|---:|
| 3 | full | 7170 | 9654 | 2204 | 148 | 0.049 | 0.283 |
| 3 | tags | 5237 | 10398 | 2416 | 249 | 0.027 | 0.239 |
| 3 | local | 4907 | 10365 | 2430 | 244 | 0.040 | 0.200 |
| 11 | full | 54064 | 59111 | 12871 | 318 | 0.322 | 0.856 |
| 11 | tags | 27206 | 38409 | 8565 | 528 | 0.105 | 0.620 |
| 11 | local | 10725 | 22143 | 5109 | 508 | 0.123 | 0.538 |
| 13 | full | 64666 | 69713 | 15413 | 318 | 0.363 | 0.884 |
| 13 | tags | 31652 | 43159 | 9719 | 528 | 0.086 | 0.653 |
| 13 | local | 13461 | 25551 | 5941 | 508 | 0.155 | 0.433 |
| 15 | full | 75268 | 80315 | 17955 | 318 | 0.418 | 0.986 |
| 15 | tags | 36098 | 47909 | 10873 | 528 | 0.102 | 0.723 |
| 15 | local | 14829 | 27287 | 6357 | 508 | 0.199 | 0.461 |
| 100 | full | 1051706 | 1061289 | 252072 | 697 | 7.303 | 11.553 |
| 100 | tags | 738741 | 763400 | 181391 | 1238 | 0.465 | 8.300 |
| 100 | local | 267454 | 294296 | 70111 | 1178 | 1.375 | 3.725 |
| 1000 | full | 10593506 | 10603089 | 2539872 | 697 | 63.231 | 101.912 |
| 1000 | tags | 7356441 | 7381100 | 1768091 | 1238 | 4.246 | 70.885 |
| 1000 | local | 2422054 | 2448896 | 586711 | 1178 | 6.201 | 24.644 |

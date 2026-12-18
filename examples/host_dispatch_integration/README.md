# Optional host integration module

Real imports of the prompt caller, continuation runtime and guard decisions are
confined to this Go module. Toolsy core has no dependency on them. The offline
provider returns real native call parts; all tool, approval, continuation and
recovery state machines are real public APIs, not imitations.

From the repository root:

```sh
make test-integration
```

Or directly from this module:

```sh
GOWORK=off go test -race -count=1 -tags=integration -run '^TestIntegration' ./...
```

The module uses pinned prompty/flowy/guardy dependencies and a local root Toolsy
replacement. Standard release preparation removes that replacement and aligns
internal requirements. Ordinary tests compile the example; the integration
profile executes its semantic fixtures. Dependency failures fail the profile.

`Prompt` serializes source schemas from the same restricted view; it does not infer
or translate tags into authorization. `Requests` copies provider identity and raw
JSON into a host-issued intent; host policy/subject/scope never comes from model
text. `ModelPart` receives only the filtered model projection. `GuardDecision`
preserves canonical fault/deny/correction without scheduling retries.

Use prompty v0.17.3, flowy v0.14.3 and guardy v0.14.3 here. The separate
resiliency example uses routery v0.7.3. No published integration/toolsy
module was available for these three libraries at the time of testing.
These are local contract fixtures. Prompty owns projection, whole-batch
admission and stopping, Flowy owns Activity, and Guardy owns sanitization
and validation. The application owns each grant and business transaction.

Call Requests only after checking the provider and stream terminal errors.
Pass the actual scoped prompt, complete response and a host allocator with
no model inputs. This example uses a stateless destination. Replace it with
the actual destination identity for provider-bound continuation state.
Requests allocates no intents on response, source-schema, continuation
or native ID rejection. Allow abandoned reservations on cancellation,
allocator failure or later rejection by Dispatch. For example, duplicate
argument keys can pass source admission and fail structural preflight.
Apply current authorization before each action and receipt delivery. Approval stops dispatch.
Neither the original call ID nor a serialized ResumeToken grants consent.

## Recovery fixtures

TestIntegrationRestart starts a child process, commits a tool result in
filejournal and loses delivery. A single writer saves sealed Flowy checkpoint
revisions by rename. The parent restores the test store from those revisions
without running nodes and delivers the same Resume twice. The original call
and Activity link survive a verified provider change. The Activity outcome stores
only the operation reference. Neither workflow state nor completed Activity
contains a model response. Every delivery after Resume, including recovery
from an already completed checkpoint with a current token, must pass the
current session policy and read-only journal lookup. The stale token conflicts
once the workflow advances, even if delivery was denied. Denied
recovery returns no payload. This tests process exit, with no durability
claim for power loss, concurrent file writers or a distributed database.
TestIntegrationLostReceipt models an external system retaining the encoded
completion by key when Finish fails. Resolution uses that key before replay.

## Recipe handoff

For evaly, carry the following offline inputs, assertions and counters into
the recipe suite. Product owners supply the authenticated identities,
transactional outbox, real receipts and domain-specific acceptance tests.

* Document and finance owners can replay TestIntegrationDocument. The offline
  second turn maps a directory result and a sample amount into an invoice.
  An absent payroll row blocks calculation. Deliver an authenticated October
  correction twice, reject another period and an unauthenticated correction.
  Require one calculation at wages:oct:r3. A scenario increase of 3000 changes
  projected profit from -2000 to 1000 while actual profit stays at -2000.
* Booking owners can replay TestIntegrationBooking. Stop after the slot lookup
  and pending application, authorize once and lose delivery. On each of two
  resumptions reopen the journal and rebuild the original ordered turn from
  receipts only. Match the application and notification IDs against separate
  fixture counters. Expect one of each and zero visits before medical approval.
  Revoke access and require no application payload. This case reloads files
  in-process. The separate Flowy test exercises a real process restart.

For each fixture we ran a control with its own copy of runTurn and projectTurn
and then the shared version. This measures duplication at the consumer boundary,
not changes to runtime work. The control used 54 nonblank body lines per pair
(excluding signatures, outer braces and t.Helper). Sharing leaves one 54-line
pair and one initial call per consumer. Both versions perform the same six logical steps, subject to early stop. These are view
export, prompt projection, batch admission and allocation, dispatch, correlated
stop or result handling, and ordered continuation validation. Each consumer
requests one turn in both versions. The shared implementation removes
54 duplicate body lines across these two consumers. Approval and subsequent receipt delivery remain host
decisions. Keep this adapter test-local pending real consumer integrations.
The stateless fixture reconstructs assistant calls from trusted correlations
and fixture-approved public arguments, dropping unrelated provider text.
For private inputs supply a domain-specific safe projection. Preserve any
required opaque provider state under its actual continuation policy.

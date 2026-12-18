# Local operation journal

The host selects this optional adapter for a trusted local directory on Linux or macOS. Core does not depend on filesystem or process locking. Other platforms return unsupported during construction.

Grant reservation and operation claim are one journal transaction under an interprocess advisory lock. Writes use a private temporary file, file sync, rename and directory sync. Dispatch is authorized only after the transaction is durable. Failure during persistence never returns dispatch permission; if rename happened before the failure, the recorded claim may survive and recovery must treat it as uncertain, not run the handler again.

Keep the persistent `.lock` file: deleting/replacing it while workers run breaks mutual exclusion. All writers must use this adapter. The host must secure the entire path against untrusted access, provide encryption where required, and manage quotas/retention. Network filesystems, distributed atomicity and remote exactly-once effects are not supported. The journal has a bounded total size; exhaustion fails closed. A lease expiration requires reconciliation; no automatic recovery dispatch occurs.

Open the same journal path after restart, restore host operation identities and current policies, and resume through `OperationProfile`. Grant issuance and `Resolve` remain authenticated host-only actions. Journal records contain opaque argument bindings and encoded outcomes, not raw approval UI arguments; result confidentiality is the host's responsibility.

## Complexity and quota

This is a bounded local reference adapter. Every `Inspect` reads, decodes, copies
and validates the complete image under the journal lock. Every successful mutation
also snapshots/encodes the full image, writes a temporary file and syncs file and
directory. CPU/memory scale with total image size and record/attempt count; disk I/O
is O(total encoded bytes), not O(one operation). Concurrent handles/processes
serialize behind the persistent lock. No incremental index, pruning or background
maintenance is provided. It is unsuitable for an indefinitely growing history.

`Open(path, 0)` selects an 8MiB encoded-image cap; positive caps are inclusive.
Exceeding the cap fails closed before dispatch permission. Temporary serialization
and decoded maps require additional memory beyond that file cap. Quota failure
never permits clearing history or treating an old intent as new. Unknown outcomes
and consumed approvals continue to require authenticated host reconciliation.

## Host maintenance

Monitor file size and transaction latency, leave storage headroom for replacement
and backups, and provision a larger finite cap before exhaustion when appropriate.
For backup/restore/migration, quiesce **all** writers and readers, keep the `.lock`
file/inode stable, secure backups like the original results, and validate the full
image before reopening. Preserve records, consumed reservations and grants together,
including unknown outcomes, expired approvals, attempt fences and completed results.
A host needing scale should migrate the complete logical image to its own durable
store implementing the same atomic contract; there is no retention API here.

Deleting records, rotating to an empty file or evicting expired approvals can erase
replay/idempotency protection. Any host retention decision requires external proof
that old intents cannot return and downstream duplicate protection remains valid;
a lease or approval expiry is insufficient. No automatic eviction occurs.

Restore checks structural links in both directions: every grant-bearing record has
its matching grant and consumed reservation, with identical binding/approval expiry;
every consumed reservation points back to that record. Grantless records have zero
approval expiry. Unconsumed grants are valid. Expired historical grants remain valid
snapshot data; current dispatch eligibility is checked separately. These checks do
not authenticate plain JSON or detect a coherently forged image. Trusted storage,
backup provenance, access control and any integrity protection remain host duties.

Unapproved claims must have an empty `GrantID`; inconsistent claims now fail with
`invalid_claim` before dispatch/mutation. Clear irrelevant grant IDs in host inputs.
Recovery cannot change the original approval mode for the same operation binding;
a downgrade/upgrade fails with `binding_mismatch`, preserving the old reservation.

## Offline migration from v0.20.9

Use the [cutover contract](../../../docs/execution-contract.md#offline-cutover-from-v0209).
The active file is the complete `toolsy.journal.v2` snapshot. All active
bindings require `toolsy.operation.input.v2`. Older layouts and unknown
versions fail closed. Do not run the old and new applications together.
The live adapter never runs the converter.

1. Stop **all** readers and writers. Fence their restart outside the library.
   Resolve unfinished work with the old executor and trusted receipts. Secure
   the source, work area and output parent on one trusted local filesystem.
   Keep the existing regular lock file and inode. Never copy just the records.
2. Build the dedicated v0.20.9 reader and the current migration command before
   entering the maintenance window. Run the read-only inventory. Check the
   source SHA-256, state and link counts, attempts, results and checkpoints
   against the host inventory. Do not put secrets, bodies or credentials in
   progress logs. The host authenticates evidence and the independent authority
   decisions. Hashes detect changes and do not authenticate plain storage.
3. Apply the verified plan to an absent destination. Preserve the unmodified
   source and a protected archive, including every record, grant, consumed
   reservation, downstream key and attempt. Reopen and verify the complete
   output and archive before switching. Only the new active file is executable.
   Any error, including sync after rename, means no cutover. Quarantine partial
   output, compare it with the original and never reuse a populated destination.
4. Revalidate session state with the host and recheck the evidence and budget.
   Switch all processes together. Before the first new write, roll back only
   as a complete set. Afterwards stop and reconcile every new or uncertain
   effect before recovery. Restoring the old file alone can repeat an action.

### Commands and plan

Use an absolute private build directory outside both data trees. Build from a
reviewed checkout. The reader is a separate program with its own pinned module
and sums. Check its provenance and secure both executables. The dependency
check in the converter cannot authenticate an executable.

```sh
set -eu
umask 077
work=$(mktemp -d)
legacy=cmd/toolsy-migrate/testdata/v0209
cp "$legacy/main.go" "$work/main.go"
cp "$legacy/go.mod.txt" "$work/go.mod"
cp "$legacy/go.sum.txt" "$work/go.sum"
(cd "$work" && GOWORK=off go build -mod=readonly -o reader main.go)
go build -o "$work/migrate" ./cmd/toolsy-migrate

# After fencing the old service. Supply absolute host-owned paths.
"$work/migrate" -source "$source" -reader "$work/reader" > "$work/inventory"
# Prepare and authenticate the host plan outside the source and destination.
"$work/migrate" -source "$source" -reader "$work/reader" -plan "$plan" > "$work/preview"
"$work/migrate" -source "$source" -reader "$work/reader" -plan "$plan" \
  -apply -target "$target" > "$work/report"
cmp "$work/preview" "$work/report"
```

The source directory must contain the exact v0.20.9 files `operations.json`,
`operations.json.lock` and **all** relevant `*.checkpoint.json` files at top
level, using non-sensitive filenames. Inventory other host data independently.
Other names and nested files are outside this command. Use a separate sibling
target. No symlinks or concurrent modification. Supply the original regular
lock, even for inventory. The command takes it exclusively without creating it.
Limits are 8 MiB per file, 1024 source data files and 64 MiB total source data.
Use a separately verified host migration for other layouts or larger images.

The first dry run validates the old snapshot with v0.20.9 RestoreOperationStore
and checks checkpoint identities. Its JSON includes `files` (basename to
lowercase SHA-256), sizes in bytes, record, grant and reservation counts,
`links` keyed by SHA-256 of the operation tuple string, and `unused` mapping
unspent grant ID hashes to operation hashes. Links include state, grant hash
when applicable, attempt count, result length and SHA-256 of decoded result
bytes. Protect this inventory. The first report alone never authorizes cutover.

The host writes a closed JSON plan with all three maps present, using `{}` for empty maps.
Serialize complete bindings with Go encoding/json, including the full root view. See the
[synthetic plan](../../../cmd/toolsy-migrate/testdata/v0209/plan.json) and
[host test](../../../cmd/toolsy-migrate/migration_test.go) for a complete example.

* `files` must match inventory exactly. Compare with independent backups first.
* `sessions` maps every checkpoint basename to its independently derived
  current `binding` (marshal the host's Session.Binding()), a nonempty
  `decision` reference for the host's current ACL and RunPolicy, and integer
  `limit` and `used` from durable counters, with 0 ≤ used < limit.
  Never populate authority by copying the input. Before serving, hydrate
  with the current registry or view, codecs, WithRunPolicy and a positive
  WithMaxCalls(limit − used) backed by durable host accounting.
* `proofs` contains exactly one object per operation and per unused grant.
  Prefix the corresponding inventory hash with `operation:` or `grant:`.
  Each object supplies `reference` (authenticated host evidence ID) and
  `outcome`. For records require `completed` or `rejected` matching the old
  executor and external receipt. For unused grants require `absent` or
  `idempotent`. In the second case verify the original nonempty downstream key
  and keep using that key. The tool checks references and structure only.
  The host verifies evidence, receipt content and freshness.

With a plan, preview and apply also report `plan_sha256` and `output` hashes.
Only a successful apply and matching reviewed report allow host verification.
Archive the original bytes, plan and report under `target/archive` with
access controls and independent tamper protection. The command creates them
with private permissions. Keep the original frozen. The active set under
`target/current` shares the **same lock inode** by hard link and retains
permanent exclusions, including unused grants. Protect both names. Never
point the runtime at the archive, staging directory or an empty directory.
The converter neither starts workers nor creates new grants.

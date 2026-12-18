# Trusted local approval and durable replay

This ordinary CLI host uses its own subject/scope types, a restricted Session,
bound approval and the local durable adapter. There is no agent loop. It appends
one JSON receipt as the example external effect and stores the complete outcome.

Run from the repository root with an existing absolute directory owned only by
the host, on a supported local filesystem:

```sh
go run ./examples/approval_journal -directory /absolute/trusted-directory -operation first-intent
go run ./examples/approval_journal -directory /absolute/trusted-directory -operation first-intent -approve
go run ./examples/approval_journal -directory /absolute/trusted-directory -operation first-intent
```

The first call reports a pending challenge without writing a receipt. The second
is an explicit trusted local operator approval of that bound challenge. The last
replays the stored result without another receipt, even after a process restart.
Reuse the operation ID only for repeated delivery; use a new ID for a genuinely
new action. Changing the note under the old ID conflicts rather than silently
performing a second action.

`-approve` is not a remote authentication protocol. A production host must
authenticate subject and approver, bind the UI response to the immutable
challenge, manage issuer identity, current ACL, secret/dependency freshness and
continuation storage. Never derive approval from model input or free-text pause.
The demonstration identity is deliberately fixed; do not copy it as authentication.

If the process dies after receipt append but before outcome persistence, the
journal reports unknown/in-progress and refuses a new grant or blind retry. The
host must inspect/reconcile against authoritative external evidence using
`ReconcileOperation`, then replay through the current Session. This example does
not automatically infer proof from a file or issue retry permission. Filesystem
append is not a distributed exactly-once contract.

Protect the directory from other writers and symlinks; own access controls,
encryption, bounded growth, retention and lock-file lifecycle. Do not delete or
replace a live journal to force a retry. The sample is not a secure sandbox.


The host installs `OperationProfileConfig` with named Store/Prepare/Codec/Issuer/
Clock/Lease/MaxBytes fields. Store and callbacks are host-owned; constructor
validation does not authenticate them. Same-operation recovery retains its original
grant and requires AllowRecovery, unexpired approval and trusted reconciliation.
A fresh approval cannot replace an expired original. Audited reauthorization/new
intent belongs to the host; see the [operation contract](../../docs/execution-contract.md#approval-and-operation-journal-contract).

## Switching journals

The challenge prints the required input rules. Approve only the current
`toolsy.operation.input.v2` binding. For pre-upgrade directories follow the
[offline migration](../../adapters/execution/filejournal/README.md#offline-migration-from-v0209)
before starting this example. Preserve the old effects.jsonl as independent
receipt evidence and reconcile it with the journal. The converter does not
move this external log. New receipts start a separate log in the verified
`-directory /absolute/target/current`. Its path participates in the new
binding. A retired ID remains blocked there even with `-approve`. Never start
against an empty directory to bypass a conflict or reuse a different ID for
the same action.

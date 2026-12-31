# Exec Tool

`github.com/skosovsky/toolsy/exectool` provides a single generic tool,
`exec_code`, backed by a pluggable sandbox adapter.

The LLM-facing schema includes:

- `language`
- `code`
- optional `env`
- optional UTF-8 text `files`

The caller supplies execution cancellation/deadlines through `context.Context`
passed to `Sandbox.Run` (for example `context.WithTimeout` or an external host
wrapper). `RunRequest` and the model-facing schema have no timeout field.
Backends also enforce their own collection, cleanup and resource bounds; these
are distinct from the caller's execution deadline. See
[deadline and capability policy](../docs/sandbox-deadlines.md) and the
[runnable host policy example](../adapters/sandbox/starlark/examples/policy/main.go).

## Manifest policy

`exec_code` is marked `Dangerous` by default in `ToolManifest`. For
human-in-the-loop sandboxes (for example `adapters/sandbox/host`), add
confirmation via `WithToolOptions`:

```go
tool, err := exectool.New(
    sb,
    exectool.WithToolOptions(
        toolsy.WithRequiresConfirmation(),
    ),
)
```

Policy flags are manifest fields (`ReadOnly`, `Dangerous`, `RequiresConfirmation`, …), not `Metadata` keys.

## Example

```go
sb, err := starlarksandbox.New(starlarksandbox.DefaultConfig())
if err != nil {
    panic(err)
}

tool, err := exectool.New(
    sb,
    exectool.WithAllowedLanguages("starlark"),
)
if err != nil {
    panic(err)
}
```

Low-level adapters exchange `exectool.RunRequest` and `exectool.RunResult`,
which makes it possible to swap `starlark`, `host`, `wazero`, `docker`, or
`e2b` sandboxes without changing agent business logic.

Backend quotas and isolation differ: see the [capability matrix](../adapters/sandbox/README.md).
Execution, collection and cleanup follow the [result contract](../docs/sandbox-result-contract.md).
The host owns approval, durable operation recording and reconciliation of unknown effects;
`journal_integration_test.go` exercises a collection failure after an external effect with the file journal.

## Sharing a budget across sandboxes

Create one budget per process or tenant and pass only its wrapped sandboxes to
`exectool.New`. A call reserves one slot and the full host-selected cost of the
backend until Run returns, including synchronous cleanup. The example assumes
`sb` is a configured Docker sandbox and admits at most four default containers.

```go
budget, err := exectool.NewBudget(4, exectool.Resources{
    MemoryBytes: 1 << 30,
    CPUQuota:    400000,
    PIDs:        256,
})
if err != nil { return err }
limited, err := budget.Wrap(sb, sb.Reservation())
if err != nil { return err }
tool, err := exectool.New(limited)
```

All costs and limits must be positive. CPU quota is measured in microseconds
per 100 ms. If any dimension is full, Run returns `ErrBudgetExceeded` immediately
without dispatch. For other backends, supply the reservation explicitly.
Callers sharing a budget must use the same units and account for any runtime
overhead. The budget does not measure consumption, replace cgroups, coordinate
replicas or track leaked resources after Run returns. Reconcile cleanup failures
before admitting more work on an affected host.

# Docker sandbox

This backend runs one request in an ephemeral **local Linux Docker** container.
It requires a Unix daemon connection and a host workspace path visible at the
same path to that daemon. `WithWorkspaceRoot` selects a shared directory (for
example `/private/tmp` on Docker Desktop). Remote daemons are outside this
backend's filesystem contract. Injected clients must preserve that contract.
Images must already exist; image acquisition and image trust belong to the host.

## Runtime selection and diagnostics

The host can select a registered OCI runtime by Docker name. To request gVisor,
install and register runsc on the daemon first. A missing runtime fails before
workspace creation. A failed start never triggers a retry with runc.

```go
sb, err := docker.New(docker.WithOCIRuntime("runsc"))
if err != nil { return err }
caps, err := sb.Capabilities(ctx)
if err != nil { return err }
if !caps.Ready { return fmt.Errorf("Docker requirements missing %v", caps.Missing) }
```

Without an explicit option, Toolsy uses the daemon's reported default runtime.
Injected clients must report the default and registered names. The diagnostic
query uses Docker Info only. It lists runtime names, cgroup version, driver,
support for resource controls, any active development exception and unmet
requirements. It cannot attest to the runtime binary, image or actual enforcement.
Every Run repeats the check. The host must control daemon configuration and
verify the selected runtime on its deployment target.

## Default production profile

`DefaultPolicy()` selects 256 MiB memory without swap, one CPU (100000 microseconds
per 100ms), 64 PIDs, 32 MiB `/tmp`, 32 MiB shared memory, 64 MiB input bytes (including filenames), at most 256 input files, and
8 MiB output bytes **per stream**. `WithPolicy` overrides positive bounds;
unrestricted zero bounds are rejected. At each run the daemon must report
Linux, cgroup v2 with a driver, exactly one built-in seccomp profile (`name=seccomp,profile=builtin`), memory, swap, CPU-period/quota and PID enforcement support or the run refuses.

| Capability | Enforced mechanism |
| --- | --- |
| Network | `NetworkMode=none`; guest has loopback only |
| Memory/CPU/PIDs | Mandatory Linux cgroup bounds, no swap |
| Privileges | UID/GID 65534, all capabilities dropped, no-new-privileges; Docker default seccomp |
| Root/workspace | Readonly root filesystem and readonly local bind of prepared input |
| Writable scratch | `/tmp` tmpfs with size/noexec/nosuid/nodev, separately bounded `/dev/shm` |
| Output | Live stdout/stderr follow with independent caps; malformed/truncated framing rejects; overflow cancels/kills execution |
| Time | Caller cancellation/deadline plus a host-selected log stream deadline (default five seconds), including execution |
| Cleanup | Fresh five-second contexts for kill/removal. Both failures are typed secondary cleanup errors |

Python, Bash and Node default images execute with this profile. Their entrypoint
is explicitly replaced by the configured runtime command. Workspace directories
are traversable and files readable by UID 65534; guest writes belong in `/tmp`.
The adapter does not offer root privileges, configurable outbound networking,
persistent workspaces, a scheduler or hard host disk quota. Docker virtual device
mounts retain their normal semantics; `/tmp` is not the only writable virtual
mount. Daemon log storage is unrotated to avoid silent transcript loss; live output
caps terminate offending guests, but this is **not a hard daemon log disk quota**.
The host owns daemon provisioning, image safety and disk capacity.

## Trusted local development

On a disposable Linux host where Docker explicitly reports `CgroupDriver=none`,
use `docker.New(docker.WithDevelopmentCgroupFallback())` only for trusted code.
The guest can exhaust host memory, CPU and process slots. Memory and swap
limits, including `WithMemoryLimit`, CPU quota and PID limits are omitted on
that daemon. All other checks and cleanup still apply. A capable daemon keeps
the full profile. A partially configured cgroup driver still fails closed.

The option applies to one sandbox. The library never reads an environment
variable to select it. Keep `docker.New()` in production and for generated
or untrusted code.

## Result and cleanup contract

A nonzero guest exit with complete logs is an ordinary `RunResult`. Setup, wait,
log transport, framing, log deadline and output collection failures return errors;
an incomplete transcript is never reported as successful execution. Cancellation
closes the owned log body and terminates the container. Cleanup is independent
of the caller's cancelled context. `exectool.CleanupError` is joined to the primary
error, preserving its identity. If execution completed but removal failed, the
completed `RunResult` is retained together with the cleanup error; cleanup is
never advertised as confirmed when the daemon refused removal.

## Verification

`go test -race ./...` covers unit/client-mock contracts, strict log framing,
unsupported guarantees, output failures, owned reader cancellation and cleanup.
`GOWORK=off go test -race -count=1 -tags=integration -run '^TestIntegration' -v .` runs both sets of
images plus Linux cgroup, UID/capability, readonly filesystem, disabled
network, bounded scratch and output checks against an actual local daemon.
The restrictions test targets Linux cgroup v2. Missing daemon capabilities or
runtime images fail the selected integration profile. Use the six digest-pinned pulls in
[CI](../../../.github/workflows/ci.yml) before running it. Defaults in
[options.go](options.go) are Bash 5.3.20, Node 26.15.1 Alpine and Python
3.15.3 Alpine. The integration fixture also checks Bash 5.2, Node 22 Alpine
and Python 3.11 Alpine through WithImageMapping. A moving tag alone does not
guarantee the digest is present locally.

## SDK migration

Replace docker/docker v28.5.2 with github.com/moby/moby/client v0.6.4 and
github.com/moby/moby/api v1.57.1. The default constructor reads DOCKER_HOST
and negotiates the API automatically. It ignores DOCKER_API_VERSION. To select
a fixed API, supply a configured local Moby client via WithClient. Use a local Unix socket. Rebuild custom
clients with the options and result types in [Client](docker.go). ContainerWait
must send one terminal status or error even on cancellation. Closing one channel does not indicate whether the
other delivered a message. The adapter drains a pending wait concurrently
with kill within its independent budget. During execution, closed channels
without a terminal message or a nil error on the error channel indicate
ErrSandboxFailure. During cleanup after interruption, failure to receive
the terminal message is a CleanupError. Failed log close and failed kill
also yield CleanupError even when removal succeeds. Close must return
promptly. The first execution
failure interrupts the other operation before waiting for kill or log close.
A deadline reached during cleanup cannot replace the original execution error.
Caller cancellation and caller deadlines still take precedence.

Return a nonempty ID from ContainerCreate only for a container owned by that
request. That ID transfers cleanup responsibility even alongside an error.
A failed or cancelled create never proceeds to start. Without an ID the adapter
cannot confirm removal and reports CleanupError for host reconciliation.
ContainerLogs transfers an owned stream only on success. A transport error
delivered with the last byte of a complete frame still fails the run.
An interrupted log transport with an active caller is an infrastructure
failure, including when a read times out. This does not authorize a retry.
When the final read and output cap both fail, errors.Is still matches the
limit and independent transport causes, including those joined with a
transport cancellation. This includes a read that unblocks only when the
log deadline closes the stream. The transport interruption itself stays internal.

Omit WithClient to use the default client. New rejects a nil option, a nil
client interface or a typed nil client pointer before contacting the daemon.
WithClient accepts the exported focused Client interface. It contains only daemon
capability discovery and owned container lifecycle/log methods; the Moby SDK client
satisfies it directly. Custom ports must report capabilities truthfully, respect
contexts and return owned log readers whose Close unblocks reads. The local workspace must be
visible at the same path to the daemon. Policy fields validated by New are the sole
runtime bounds; there are no zero-value output/log-timeout fallback defaults.

## One-shot execution outcomes

| Backend | Guest exit | Infrastructure | Timeout and limits | Cleanup |
| --- | --- | --- | --- | --- |
| docker | Nonzero with complete logs is a result | Daemon policy, setup, wait and malformed frames fail the run | Per-stream caps and log deadline apply during execution | Use fresh deadlines for kill and forced removal. Report failed cleanup alongside the primary error. |

Caller cancellation takes precedence over collection errors. A caller deadline
maps to ErrTimeout. Incomplete or oversized output never establishes success.
A CleanupError records unconfirmed cleanup and preserves the primary outcome.

## Client selection for v0.21.0

Both clients ran the same 26 tests in separate source trees against a temporary
Linux arm64 Docker 29.10.2 daemon with cgroup v2 and default seccomp. A second
run used Docker Desktop Engine 29.9.2. Only fixed test workloads were executed.

| Check | docker/docker v28.5.2 | Moby client v0.6.4 + api v1.57.1 |
| --- | --- | --- |
| Negotiated API on 29.10.2 / 29.9.2 | 1.51 / 1.51 | 1.57 / 1.56 |
| Read-only input, one start, exit 17 | stdout `out\n`, stderr `err\n` | Same bytes and status |
| Both image sets, network disabled, UID 65534, seccomp, cgroup bounds | Pass | Pass |
| Missing mandatory capabilities (client fixture) | Zero starts | Zero starts |
| Cancellation, cut log header, overflow | No success, bounded kill and removal | Same |
| Lost removal confirmation after truncated frame | Both errors visible | Both errors visible |
| Remaining test containers and workspace directories | 0 / 0 | 0 / 0 |

The adapter uses only the split Moby modules. Additional regression tests
cover errors on kill and log close, missing terminal messages, closed channels,
slow kill during an unbuffered send and refusal of an unconfined profile. go-connections
v0.8.2 and go-winio v0.6.4 are selected. The latter was cross-built for Windows.
The same suite passed with gRPC v1.86.0 and typeurl/v2 v2.3.0 selected in a
separate module file. Neither package is built by this adapter. After tidy,
containerd/errdefs/pkg v0.3.0 supplies their graph-only requirements.

## Shared capacity

Use [exectool.NewBudget](../../../exectool/README.md#sharing-a-budget-across-sandboxes)
to share capacity across instances. Pass `sb.Reservation()` to `budget.Wrap` to
use the final configured memory, CPU quota and PID limits for each reservation.
Choose additional headroom for the daemon, runtime and other host workloads.

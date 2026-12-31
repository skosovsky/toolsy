# Firecracker as a separate sandbox backend

Decision for [task 0076](../tasks/0076-firecracker-assessment.md), 2026-12-31.

Keep the existing Sandbox interface. Defer a direct Firecracker adapter until a
KVM host and a guest execution service are available for integration testing.
The development host has no /dev/kvm. No microVM execution was tested.

## Choosing a boundary

| Workload | Boundary | Host responsibilities |
| --- | --- | --- |
| Local tools with a compatible Linux runtime | Docker with runc | Enforce cgroup v2, seccomp and filesystem restrictions. The guest shares the host kernel. |
| Linux applications needing additional syscall isolation | Docker with registered runsc | Validate application compatibility, performance and limits on the target daemon. gVisor handles many guest syscalls in userspace. |
| Independent tenants requiring separate guest kernels | Firecracker microVM per request | Operate KVM, a jailed VMM, verified guest kernels and root filesystems, guest communication and cleanup. |

A runtime name in Docker cannot provision a guest kernel, an agent or a private
root disk. For hosts that already operate a remote service, first evaluate
the existing [E2B client adapter](../../adapters/sandbox/e2b/README.md)
against that service's contract.

## Conditions for a prototype

Use a separate Go module behind exectool.Sandbox. The host owns image provenance,
KVM access, jailer configuration, per-VM cgroups, admission capacity and
reconciliation. Give each request fresh storage, disabled networking by default
and a bounded guest channel. Keep VM control sockets and credentials outside
the guest. Configure budgets for guest memory plus VMM overhead.

Before production use, exercise boot failures, cancellation during startup and
execution, stdout and stderr limits, concurrent tenant separation, resource
limits and cleanup after client loss on real KVM. Verify that guest exit status
and secondary cleanup errors survive the adapter boundary. Compare cold-start
latency and peak host memory with runsc for the same workload.

See [Firecracker design](https://github.com/firecracker-microvm/firecracker/blob/main/docs/design.md)
and the [gVisor security model](https://gvisor.dev/docs/architecture_guide/security/).

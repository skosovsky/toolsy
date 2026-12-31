package exectool

import (
	"context"
	"errors"
	"sync"
)

// ErrBudgetExceeded indicates that a reservation cannot be admitted.
// No guest has been launched by the rejected call.
var ErrBudgetExceeded = errors.New("sandbox resource budget exceeded")

// Resources describes host-selected reservations for active calls.
// CPUQuota is measured in microseconds per 100 ms (100000 is one CPU).
type Resources struct {
	MemoryBytes int64
	CPUQuota    int64
	PIDs        int64
}

func (r Resources) valid() bool {
	return r.MemoryBytes > 0 && r.CPUQuota > 0 && r.PIDs > 0
}

func (r Resources) fits(available Resources) bool {
	return r.MemoryBytes <= available.MemoryBytes && r.CPUQuota <= available.CPUQuota && r.PIDs <= available.PIDs
}

// Budget shares process-local admission limits across wrapped sandboxes.
// Reservations account for configured costs. The backend enforces guest limits.
type Budget struct {
	state *budgetState
}

type budgetState struct {
	mu        sync.Mutex
	capacity  Resources
	available Resources
	slots     int
}

// NewBudget creates a budget with positive concurrency and resource limits.
func NewBudget(maxConcurrent int, capacity Resources) (*Budget, error) {
	if maxConcurrent <= 0 || !capacity.valid() {
		return nil, errors.New("exectool: budget limits must be positive")
	}
	return &Budget{
		state: &budgetState{mu: sync.Mutex{}, capacity: capacity, available: capacity, slots: maxConcurrent},
	}, nil
}

// Wrap reserves cost and one slot per Run until the backend returns, including
// cleanup. It rejects excess calls immediately without queuing or retrying.
// Hosts must reconcile any surviving resources reported by cleanup errors.
func (b *Budget) Wrap(sb Sandbox, cost Resources) (Sandbox, error) {
	if b == nil || b.state == nil || sb == nil || !cost.valid() {
		return nil, errors.New("exectool: initialized budget, sandbox and positive reservation required")
	}
	if !cost.fits(b.state.capacity) {
		return nil, ErrBudgetExceeded
	}
	return &budgetedSandbox{Sandbox: sb, state: b.state, cost: cost}, nil
}

type budgetedSandbox struct {
	Sandbox

	state *budgetState
	cost  Resources
}

func (s *budgetedSandbox) Run(ctx context.Context, req RunRequest) (RunResult, error) {
	if err := ctx.Err(); err != nil {
		return RunResult{}, err
	}
	if !s.state.acquire(s.cost) {
		return RunResult{}, ErrBudgetExceeded
	}
	defer s.state.release(s.cost)
	if err := ctx.Err(); err != nil {
		return RunResult{}, err
	}
	return s.Sandbox.Run(ctx, req)
}

func (b *budgetState) acquire(cost Resources) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.slots == 0 || !cost.fits(b.available) {
		return false
	}
	b.slots--
	b.available.MemoryBytes -= cost.MemoryBytes
	b.available.CPUQuota -= cost.CPUQuota
	b.available.PIDs -= cost.PIDs
	return true
}

func (b *budgetState) release(cost Resources) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.slots++
	b.available.MemoryBytes += cost.MemoryBytes
	b.available.CPUQuota += cost.CPUQuota
	b.available.PIDs += cost.PIDs
}

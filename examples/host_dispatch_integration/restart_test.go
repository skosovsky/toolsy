//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skosovsky/flowy"
	"github.com/skosovsky/flowy/checkpoint"
	"github.com/skosovsky/flowy/testutil"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/adapters/execution/filejournal"
	"github.com/skosovsky/toolsy/examples/host_dispatch/recipe"
)

func TestIntegrationRestart(t *testing.T) {
	// Arrange. The first process exits before this process reads any state.
	if os.Getenv("TOOLSY_RESTART_PHASE") == "start" {
		dir, e := os.Getwd()
		if e != nil {
			t.Fatal(e)
		}
		startLost(t, dir)
		return
	}
	for _, mode := range []string{"continue", "linked", "unlinked", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			child := exec.CommandContext(t.Context(), binary, "-test.run=^TestIntegrationRestart$", "-test.timeout=30s")
			child.Dir = dir
			child.Env = append(os.Environ(), "TOOLSY_RESTART_PHASE=start")
			if output, e := child.CombinedOutput(); e != nil {
				t.Fatalf("start: %v %s", e, output)
			}
			// Act. Deliver the original token twice.
			checkRecovery(t, dir, mode)
		})
	}
}

func TestIntegrationCheckpointFailures(t *testing.T) {
	for _, mode := range []string{"cancel", "save"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange.
			f := newFixture(t, t.TempDir(), "continue")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := errCheckpoint
			if mode == "cancel" {
				cancel()
				want = context.Canceled
			} else {
				if e := os.Mkdir(f.store.path+".tmp", 0700); e != nil {
					t.Fatal(e)
				}
			}
			// Act.
			result, err := f.runner.Start(ctx, "run", original())
			// Assert.
			assertNoCheckpoint(t, f.store)
			if !errors.Is(err, want) || f.calls.Load() != 0 || result != nil && result.State.ActivityID != "" {
				t.Fatalf("result=%+v err=%v calls=%d", result, err, f.calls.Load())
			}
		})
	}
}

var (
	errCheckpoint = errors.New("fixture checkpoint unavailable")
	errLost       = errors.New("fixture lost delivery")
	errNoLink     = errors.New("unverified provider correlation")
	errRevoked    = errors.New("delivery revoked")
)

// One writer at a time. Rebuild the Flowy test store from sealed committed
// checkpoints after process exit. No flow nodes are executed by restoration.
type diskCheckpoints struct {
	*testutil.MemoryExecutionStore

	path string
	rows []flowy.ExecutionEnvelope
}

func saveJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func openCheckpoints(ctx context.Context, path string) (*diskCheckpoints, error) {
	d := &diskCheckpoints{MemoryExecutionStore: testutil.NewMemoryExecutionStore(nil), path: path}
	if err := readJSON(path, &d.rows); errors.Is(err, os.ErrNotExist) {
		return d, nil
	} else if err != nil {
		return nil, err
	}
	return d.restore(ctx)
}

func (d *diskCheckpoints) restore(ctx context.Context) (*diskCheckpoints, error) {
	lease, err := d.AcquireExecution(ctx, "run", "restore", time.Minute)
	if err != nil {
		return nil, err
	}
	for i, row := range d.rows {
		if e := flowy.ValidateExecutionIntegrity(row, "run", uint64(i+1)); e != nil {
			return nil, e
		}
		stored, e := d.MemoryExecutionStore.CommitExecution(ctx, uint64(i), lease, row)
		if e != nil {
			return nil, e
		}
		if stored.Digest != row.Digest {
			return nil, errCheckpoint
		}
	}
	return d, d.ReleaseExecution(ctx, lease)
}

func (d *diskCheckpoints) CommitExecution(
	ctx context.Context,
	rev uint64,
	lease flowy.ExecutionLease,
	row flowy.ExecutionEnvelope,
) (flowy.ExecutionEnvelope, error) {
	stored, err := d.MemoryExecutionStore.CommitExecution(ctx, rev, lease, row)
	if err != nil {
		return flowy.ExecutionEnvelope{}, err
	}
	next := append(slices.Clone(d.rows), flowy.CloneExecutionEnvelope(stored))
	if err = saveJSON(d.path, next); err != nil {
		// The single writer abandons the failed lease and restores the last
		// committed view before returning the storage failure to the runner.
		d.MemoryExecutionStore = testutil.NewMemoryExecutionStore(nil)
		_, restoreErr := d.restore(context.WithoutCancel(ctx))
		return flowy.ExecutionEnvelope{}, errors.Join(errCheckpoint, err, restoreErr)
	}
	d.rows = next
	return stored, nil
}

type correlation struct {
	Original, Operation, Activity, Attempt string
	Binding                                toolsy.OperationBinding
}
type captureLink struct {
	toolsy.OperationStore

	path string
	link correlation
}

func (s *captureLink) Claim(ctx context.Context, c toolsy.OperationClaim) (toolsy.ClaimResult, error) {
	s.link.Binding = c.Binding
	s.link.Attempt = c.AttemptID
	if err := saveJSON(s.path, s.link); err != nil {
		return toolsy.ClaimResult{}, err
	}
	return s.OperationStore.Claim(ctx, c)
}

type state struct{ CallID, OperationID, ActivityID string }
type delivery struct {
	State state
	Model *recipe.ModelResult
}

type fixture struct {
	calls         atomic.Int32
	store         *diskCheckpoints
	runner        *flowy.DurableRunner[state, flowy.NoEffect]
	ops           toolsy.OperationStore
	dispatcher    *dispatcher
	link          *captureLink
	mode          string
	replayAttempt string
}

func original() state { return state{CallID: "provider-original", OperationID: "host-intent"} }

const activityInput = `{"id":9007199254740993,"amount":1.25}`

func newFixture(t *testing.T, dir, mode string) *fixture {
	t.Helper()
	ops, err := filejournal.Open(filepath.Join(dir, "ops.json"), 0)
	if err != nil {
		t.Fatal(err)
	}
	store, err := openCheckpoints(t.Context(), filepath.Join(dir, "checkpoint"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{mode: mode, ops: ops, store: store}
	var target toolsy.OperationStore = readOnly{ops}
	if mode == "start" {
		f.link = &captureLink{OperationStore: ops, path: filepath.Join(dir, "correlation")}
		target = f.link
	} else if len(store.rows) > 0 {
		f.link = &captureLink{OperationStore: ops, path: filepath.Join(dir, "correlation")}
		if err = readJSON(f.link.path, &f.link.link); err != nil {
			t.Fatal(err)
		}
	}
	f.dispatcher, _ = setup(t, target, &f.calls, false)
	b := flowy.NewGraph[state, flowy.NoEffect](func(_, update state) state { return update })
	b.AddNode("dispatch", f.step).AllowNoOutgoingRoute("dispatch").SetEntryPoint("dispatch")
	graph, err := b.Compile()
	if err != nil {
		t.Fatal(err)
	}
	f.runner, err = flowy.NewDurableRunner(graph, store, flowy.ExecutionDescriptor{
		GraphID:           "host-recipe",
		GraphRevision:     "recipe",
		StateCodec:        "json",
		EffectsCodec:      "json",
		ExecutionContract: "sync",
		ReplayPolicy:      flowy.StepReplayPolicy{Label: "host-activities", Mode: flowy.StepReplaySafe},
	}, checkpoint.JSONSerializer[state]{}, checkpoint.JSONSerializer[[]flowy.NoEffect]{}, flowy.DurableOptions{Owner: "host", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) step(ctx context.Context, s state) (state, flowy.Directive, error) {
	out, err := flowy.CallActivity(ctx, flowy.ActivityRequest{
		Key: "host-activity", Implementation: "typed-host-dispatch", Input: []byte(activityInput),
		Dispatch: func(ctx context.Context, inv flowy.ActivityInvocation) ([]byte, error) {
			if f.mode != "start" {
				return nil, errors.New("unexpected redispatch")
			}
			f.link.link = correlation{Original: s.CallID, Operation: s.OperationID, Activity: inv.Identity}
			r, _ := hostRequest()
			r.CallID, r.OperationID, r.ActivityIdentity, r.AttemptID = s.CallID, s.OperationID, activity{
				inv.Identity,
			}, "first-attempt"
			r.Tool, r.Args = "write", inv.Input
			result, e := f.dispatcher.OneShot(ctx, r)
			if e != nil {
				return nil, e
			}
			if result.Decision != "continue" || result.Model == nil {
				return nil, flowy.ErrActivityUnknown
			}
			return nil, errLost
		},
		Reconcile: func(ctx context.Context, record flowy.ActivityRecord) ([]byte, error) {
			return f.reference(ctx, s, record.Identity)
		},
	})
	if err != nil {
		return s, flowy.Fail("host-dispatch"), err
	}
	if string(out.Payload) != s.OperationID {
		return s, flowy.Fail("wrong-operation"), errNoLink
	}
	s.ActivityID = out.Identity
	return s, flowy.End(), nil
}

func (f *fixture) reference(ctx context.Context, s state, identity string) ([]byte, error) {
	if f.link == nil || identity == "" {
		return nil, errNoLink
	}
	link := f.link.link
	if link.Activity != identity || link.Original != s.CallID || link.Operation != s.OperationID ||
		link.Binding.OperationID != s.OperationID {
		return nil, errNoLink
	}
	item, ok, err := f.ops.Inspect(ctx, link.Binding)
	if err != nil {
		return nil, err
	}
	if !ok || item.State != toolsy.OperationCompleted || item.AttemptID != link.Attempt {
		return nil, flowy.ErrActivityUnknown
	}
	return []byte(s.OperationID), nil
}

// Never persist a model projection. Even terminal Resume results must pass
// current policy and a read-only receipt lookup before leaving the host.
func (f *fixture) resume(ctx context.Context, token flowy.ResumeToken) (*delivery, error) {
	completed, err := f.runner.Resume(ctx, token)
	if err != nil {
		return nil, err
	}
	if completed == nil || completed.Status != flowy.RunStatusCompleted {
		return nil, flowy.ErrActivityUnknown
	}
	s := completed.State
	if _, err = f.reference(ctx, s, s.ActivityID); err != nil {
		return nil, err
	}
	link := f.link.link
	identity := s.ActivityID
	r, _ := hostRequest()
	r.Tool, r.Args = "write", []byte(activityInput)
	r.CallID, r.OperationID, r.ActivityIdentity = s.CallID, s.OperationID, activity{identity}
	if f.mode == "linked" || f.mode == "unlinked" {
		// Simulated host mapping for the new authenticated turn.
		trusted := map[string]string{"recovered-provider": "host-intent"}
		if f.mode == "unlinked" {
			delete(trusted, "recovered-provider")
		}
		if trusted["recovered-provider"] != link.Operation {
			return nil, errNoLink
		}
		r.CallID = "recovered-provider"
	}
	r.Subject.Allowed = f.mode != "revoked"
	r.AttemptID = "replay-" + r.AttemptID
	f.replayAttempt = r.AttemptID
	result, err := f.dispatcher.OneShot(ctx, r)
	if err != nil {
		return nil, err
	}
	if result.Decision == "deny" && result.Model == nil {
		return nil, errRevoked
	}
	if !validReplay(result) {
		return nil, flowy.ErrActivityUnknown
	}
	return &delivery{State: s, Model: result.Model}, nil
}

func startLost(t *testing.T, dir string) {
	t.Helper()
	f := newFixture(t, dir, "start")
	first, err := f.runner.Start(t.Context(), "run", original())
	if !errors.Is(err, errLost) || first == nil || f.calls.Load() != 1 {
		t.Fatalf("start=%+v err=%v calls=%d", first, err, f.calls.Load())
	}
	if err = saveJSON(filepath.Join(dir, "resume"), first.ResumeToken); err != nil {
		t.Fatal(err)
	}
}

func checkRecovery(t *testing.T, dir, mode string) {
	t.Helper()
	f := newFixture(t, dir, mode)
	var token flowy.ResumeToken
	if err := readJSON(filepath.Join(dir, "resume"), &token); err != nil {
		t.Fatal(err)
	}
	second, err := f.resume(t.Context(), token)
	duplicate, again := f.resume(t.Context(), token)
	// Assert. The old token can never publish an additional answer.
	if f.calls.Load() != 0 {
		t.Fatalf("repeated effects=%d", f.calls.Load())
	}
	if !errors.Is(again, flowy.ErrConcurrencyConflict) || duplicate != nil {
		t.Fatalf("duplicate=%+v err=%v calls=%d", duplicate, again, f.calls.Load())
	}
	if want := map[string]error{"revoked": errRevoked, "unlinked": errNoLink}[mode]; want != nil {
		if !errors.Is(err, want) || second != nil {
			t.Fatalf("unauthorized result=%+v err=%v", second, err)
		}
		return
	}
	if err != nil || second == nil || second.Model == nil {
		t.Fatalf("resume=%+v err=%v", second, err)
	}
	result := second.Model
	want := "provider-original"
	if mode == "linked" {
		want = "recovered-provider"
	}
	var link correlation
	if err = readJSON(f.link.path, &link); err != nil {
		t.Fatal(err)
	}
	if result.CallID != want || link.Original != "provider-original" || link.Operation != "host-intent" ||
		link.Activity == "" ||
		link.Activity == link.Operation ||
		link.Attempt == f.replayAttempt ||
		f.replayAttempt == "" ||
		second.State.ActivityID != link.Activity ||
		second.State.CallID != link.Original ||
		second.State.OperationID != link.Operation {
		t.Fatalf("link=%+v model=%+v", link, result)
	}
	t.Logf(
		"original=%s reply=%s operation=%s attempts=%s,%s effects=1",
		link.Original,
		result.CallID,
		link.Operation,
		link.Attempt,
		f.replayAttempt,
	)
}

// lostReceipt simulates a downstream confirmation with an unavailable
// journal writer. The downstream system retains its own keyed response.
type lostReceipt struct {
	toolsy.OperationStore

	downstream map[string][]byte
	binding    toolsy.OperationBinding
}

func (s *lostReceipt) Finish(_ context.Context, finish toolsy.OperationFinish) error {
	s.binding = finish.Binding
	if finish.State == toolsy.OperationCompleted && len(finish.Result) > 0 {
		s.downstream[finish.Binding.DownstreamKey] = append([]byte(nil), finish.Result...)
	}
	return errors.New("receipt not persisted")
}

func TestIntegrationLostReceipt(t *testing.T) {
	// Arrange. An independent downstream receipt exists but Finish fails.
	ctx := t.Context()
	journal := toolsy.NewMemoryOperationStore()
	broken := &lostReceipt{OperationStore: journal, downstream: make(map[string][]byte)}
	var effects atomic.Int32
	d, _ := setup(t, broken, &effects, false)
	r, _ := hostRequest()
	r.Tool, r.CallID, r.Args = "write", "provider-original", []byte(activityInput)
	first, err := d.OneShot(ctx, r)
	if err != nil || first.Decision != "uncertain" || first.Model != nil {
		t.Fatal(first, err)
	}
	r.AttemptID = "retry-before-proof"
	blocked, err := d.OneShot(ctx, r)
	if err != nil || blocked.Decision != "uncertain" || blocked.Model != nil || effects.Load() != 1 {
		t.Fatal(blocked, err)
	}
	// Act. Expiry permits reconciliation only. Consult the original key.
	var lookup string
	err = toolsy.ReconcileOperation(
		ctx,
		journal,
		broken.binding,
		func() time.Time { return time.Now().Add(2 * time.Minute) },
		func(_ context.Context, record toolsy.OperationRecord) (toolsy.ReconciliationDecision, error) {
			lookup = record.Binding.DownstreamKey
			receipt, ok := broken.downstream[lookup]
			if !ok || lookup != r.OperationID {
				return toolsy.ReconciliationDecision{}, flowy.ErrActivityUnknown
			}
			return toolsy.ReconciliationDecision{
				ProofID: "external-proof",
				State:   toolsy.OperationCompleted,
				Result:  receipt,
			}, nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	r.AttemptID = "after-proof"
	result, err := d.OneShot(ctx, r)
	// Assert.
	if err != nil || !validReplay(result) || lookup != r.OperationID || effects.Load() != 1 {
		t.Fatalf("lookup=%s result=%+v err=%v", lookup, result, err)
	}
}

func validReplay(r recipe.Result) bool {
	return r.Err == nil && r.Outcome.ExecutionError == nil && r.Decision == recipe.Continue && r.Model != nil &&
		r.Outcome.Envelope.Metadata[toolsy.ReplaySourceMetadata] == toolsy.ReplaySourceOperation
}

func assertNoCheckpoint(t *testing.T, memory *diskCheckpoints) {
	t.Helper()
	disk, e := openCheckpoints(t.Context(), memory.path)
	if e != nil {
		t.Fatal(e)
	}
	for _, store := range []*diskCheckpoints{memory, disk} {
		if _, loadErr := store.LoadExecution(
			t.Context(),
			"run",
		); !errors.Is(loadErr, flowy.ErrThreadNotFound) ||
			len(store.rows) != 0 {
			t.Fatalf("uncommitted rows=%d error=%v", len(store.rows), loadErr)
		}
	}
}

func TestIntegrationCompletedRevocation(t *testing.T) {
	// Arrange. Capture both the completed Activity and terminal checkpoint.
	dir := t.TempDir()
	startLost(t, dir)
	f := newFixture(t, dir, "continue")
	token, err := flowy.InspectExecutionResume(t.Context(), f.store, "run")
	if err != nil {
		t.Fatal(err)
	}
	n := len(f.store.rows)
	delivered, err := f.resume(t.Context(), token)
	if err != nil || delivered == nil || len(f.store.rows) != n+2 {
		t.Fatal(delivered, err, len(f.store.rows)-n)
	}
	for i := n + 1; i <= len(f.store.rows); i++ {
		if e := saveJSON(filepath.Join(dir, "checkpoint"), f.store.rows[:i]); e != nil {
			t.Fatal(e)
		}
		revoked := newFixture(t, dir, "revoked")
		current, e := flowy.InspectExecutionResume(t.Context(), revoked.store, "run")
		if e != nil {
			t.Fatal(e)
		}
		// Act. Use a current token, so a stale revision cannot mask bypass.
		got, denied := revoked.resume(t.Context(), current)
		// Assert.
		if !errors.Is(denied, errRevoked) || got != nil || revoked.replayAttempt == "" ||
			revoked.replayAttempt == f.replayAttempt ||
			revoked.calls.Load() != 0 {
			t.Fatalf("revision=%d reply=%+v err=%v", i, got, denied)
		}
	}
}

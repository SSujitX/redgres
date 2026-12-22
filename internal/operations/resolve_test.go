package operations

import (
	"context"
	"errors"
	"testing"
	"time"
)

var resolveStart = time.Date(2026, 8, 26, 6, 0, 0, 0, time.UTC)

func duplicateInPhase(t *testing.T, store Store, name string, phases ...Phase) Operation {
	t.Helper()
	op, locks := queuedDuplicate(t, "src_"+name, "dst_"+name, "role_"+name)
	if err := store.InsertQueued(context.Background(), op, locks); err != nil {
		t.Fatal(err)
	}
	if err := store.Transition(context.Background(), op.ID, Transition{From: StatusQueued, To: StatusRunning, Phase: PhaseCloning}); err != nil {
		t.Fatal(err)
	}
	for _, phase := range phases {
		if err := store.SetPhase(context.Background(), op.ID, phase); err != nil {
			t.Fatal(err)
		}
	}
	return op
}

func mustStatus(t *testing.T, store Store, id string, want Status) Operation {
	t.Helper()
	got, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != want {
		t.Fatalf("status = %q phase = %q error = %+v, want %q", got.Status, got.Phase, got.Error, want)
	}
	return got
}

func sourceLocked(t *testing.T, store Store, name string) bool {
	t.Helper()
	held, err := store.LockHeld(context.Background(), []ResourceLock{{Kind: ResourceDatabase, Name: "src_" + name}})
	if err != nil {
		t.Fatal(err)
	}
	return held
}

// The vault row used to be written before ownership transfer and the final
// source check, so three existing objects do not prove the work finished.
func TestReconcileReportsSuccessOnlyFromVaultingPhase(t *testing.T) {
	complete := ProbeOutcome{CloneExists: true, RoleExists: true, VaultRowExists: true}
	for _, tc := range []struct {
		name            string
		phases          []Phase
		want            Status
		wantCompensated int
	}{
		{name: "cloning", want: StatusFailed, wantCompensated: 1},
		{name: "transferring", phases: []Phase{PhaseTransferringOwnership}, want: StatusFailed, wantCompensated: 1},
		{name: "vaulting", phases: []Phase{PhaseTransferringOwnership, PhaseVaulting}, want: StatusSucceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			op := duplicateInPhase(t, store, tc.name, tc.phases...)
			compensator := &fakeCompensator{}
			if err := store.Reconcile(context.Background(), &fakeProbe{outcome: complete}, compensator, resolveStart); err != nil {
				t.Fatal(err)
			}
			mustStatus(t, store, op.ID, tc.want)
			if compensator.calls != tc.wantCompensated {
				t.Fatalf("compensator calls = %d want %d", compensator.calls, tc.wantCompensated)
			}
			if sourceLocked(t, store, tc.name) {
				t.Fatal("resolved operation must release locks")
			}
		})
	}
}

func TestReconcileProbeErrorKeepsLocksAndRetries(t *testing.T) {
	store := newTestStore(t)
	op := duplicateInPhase(t, store, "retry")
	probe := &fakeProbe{err: errors.New("down")}
	compensator := &fakeCompensator{}
	if err := store.Reconcile(context.Background(), probe, compensator, resolveStart); err != nil {
		t.Fatal(err)
	}
	mustStatus(t, store, op.ID, StatusIndeterminate)
	if !sourceLocked(t, store, "retry") {
		t.Fatal("an unresolved operation must keep its locks")
	}
	probe.err = nil
	probe.outcome = ProbeOutcome{RoleExists: true}
	if err := store.Reconcile(context.Background(), probe, compensator, resolveStart.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	mustStatus(t, store, op.ID, StatusFailed)
	if compensator.calls != 1 {
		t.Fatalf("compensator calls = %d", compensator.calls)
	}
	if sourceLocked(t, store, "retry") {
		t.Fatal("resolved operation must release locks")
	}
}

func TestReconcileRetriesFailedCompensationWithoutProbing(t *testing.T) {
	store := newTestStore(t)
	op := duplicateInPhase(t, store, "comp")
	compensator := &fakeCompensator{err: errors.New("busy")}
	probe := &fakeProbe{outcome: ProbeOutcome{RoleExists: true}}
	if err := store.Reconcile(context.Background(), probe, compensator, resolveStart); err != nil {
		t.Fatal(err)
	}
	mustStatus(t, store, op.ID, StatusIndeterminate)
	probes := probe.calls
	if err := store.Reconcile(context.Background(), probe, compensator, resolveStart.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	mustStatus(t, store, op.ID, StatusIndeterminate)
	compensator.err = nil
	if err := store.Reconcile(context.Background(), probe, compensator, resolveStart.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	mustStatus(t, store, op.ID, StatusFailed)
	if compensator.calls != 3 || probe.calls != probes {
		t.Fatalf("compensator calls = %d probes = %d", compensator.calls, probe.calls-probes)
	}
	if sourceLocked(t, store, "comp") {
		t.Fatal("resolved operation must release locks")
	}
}

func TestReconcileReleasesLocksAfterResolveWindow(t *testing.T) {
	for _, tc := range []struct {
		name        string
		probe       *fakeProbe
		compensator *fakeCompensator
	}{
		{name: "probe", probe: &fakeProbe{err: errors.New("down")}, compensator: &fakeCompensator{}},
		{name: "compensation", probe: &fakeProbe{outcome: ProbeOutcome{RoleExists: true}}, compensator: &fakeCompensator{err: errors.New("busy")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			op := duplicateInPhase(t, store, tc.name)
			for _, at := range []time.Duration{0, time.Hour, ResolveWindow - time.Second} {
				if err := store.Reconcile(context.Background(), tc.probe, tc.compensator, resolveStart.Add(at)); err != nil {
					t.Fatal(err)
				}
				if !sourceLocked(t, store, tc.name) {
					t.Fatalf("locks released after %s", at)
				}
			}
			if err := store.Reconcile(context.Background(), tc.probe, tc.compensator, resolveStart.Add(ResolveWindow)); err != nil {
				t.Fatal(err)
			}
			got := mustStatus(t, store, op.ID, StatusIndeterminate)
			if got.Error == nil || got.Error.Message != unresolvedMessage {
				t.Fatalf("error = %+v", got.Error)
			}
			if sourceLocked(t, store, tc.name) {
				t.Fatal("locks must be released once the window ends")
			}
			// The names can be reused now, so the old row must never act again.
			probes, compensations := tc.probe.calls, tc.compensator.calls
			tc.probe.err, tc.compensator.err = nil, nil
			if err := store.Reconcile(context.Background(), tc.probe, tc.compensator, resolveStart.Add(ResolveWindow+time.Hour)); err != nil {
				t.Fatal(err)
			}
			mustStatus(t, store, op.ID, StatusIndeterminate)
			if tc.probe.calls != probes || tc.compensator.calls != compensations {
				t.Fatal("a released operation must not be retried")
			}
			if err := store.Transition(context.Background(), op.ID, Transition{From: StatusIndeterminate, To: StatusFailed}); !errors.Is(err, ErrIllegalEdge) {
				t.Fatalf("released indeterminate must stay terminal: %v", err)
			}
		})
	}
}

func TestSetPhaseOnlyMovesForwardWhileRunning(t *testing.T) {
	store := newTestStore(t)
	op := duplicateInPhase(t, store, "phase", PhaseTransferringOwnership)
	if err := store.SetPhase(context.Background(), op.ID, PhaseTransferringOwnership); err != nil {
		t.Fatalf("same phase: %v", err)
	}
	if err := store.SetPhase(context.Background(), op.ID, PhaseCloning); !errors.Is(err, ErrIllegalEdge) {
		t.Fatalf("backwards: %v", err)
	}
	if err := store.SetPhase(context.Background(), op.ID, PhaseCompensating); !errors.Is(err, ErrIllegalEdge) {
		t.Fatalf("not a running phase: %v", err)
	}
	if err := store.Transition(context.Background(), op.ID, Transition{From: StatusRunning, To: StatusInterrupted}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPhase(context.Background(), op.ID, PhaseVaulting); !errors.Is(err, ErrIllegalEdge) {
		t.Fatalf("not running: %v", err)
	}
	if got := mustStatus(t, store, op.ID, StatusInterrupted); got.Phase != PhaseTransferringOwnership {
		t.Fatalf("phase = %q", got.Phase)
	}
}

func TestLockHeldFollowsOperationLifetime(t *testing.T) {
	store := newTestStore(t)
	op, locks := queuedDuplicate(t, "src_held", "dst_held", "role_held")
	if err := store.InsertQueued(context.Background(), op, locks); err != nil {
		t.Fatal(err)
	}
	for _, lock := range locks {
		held, err := store.LockHeld(context.Background(), []ResourceLock{{Kind: ResourceDatabase, Name: "free"}, lock})
		if err != nil || !held {
			t.Fatalf("%v held = %v %v", lock, held, err)
		}
	}
	if held, err := store.LockHeld(context.Background(), []ResourceLock{{Kind: ResourceRole, Name: "src_held"}}); err != nil || held {
		t.Fatalf("kind must match: %v %v", held, err)
	}
	if err := store.Transition(context.Background(), op.ID, Transition{From: StatusQueued, To: StatusCanceled}); err != nil {
		t.Fatal(err)
	}
	if held, err := store.LockHeld(context.Background(), locks); err != nil || held {
		t.Fatalf("released = %v %v", held, err)
	}
}

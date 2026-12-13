package async

import (
	"context"
	"errors"
	"testing"
	"time"
)

// CanonicalABI.md canon_subtask_cancel: a sync cancel waits until the subtask resolves and returns its resolved state.
func TestSyncSubtaskCancelReturnsResolvedStateNotPendingStartedEvent(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = caller.AsyncContext(ctx)
	defer caller.EndSync(ctx)
	if err := callee.Backpressure(true); err != nil {
		t.Fatal(err)
	}
	status, err := caller.LowerTo(ctx, &callee, func(ctx context.Context) error {
		return WaitFor(ctx, time.Hour)
	})
	if err != nil || status&15 != starting {
		t.Fatalf("lower returned %#x, %v", status, err)
	}
	id := status >> 4
	if err := callee.Backpressure(false); err != nil {
		t.Fatal(err)
	}
	if ran, err := caller.advance(nil); !ran || err != nil {
		t.Fatalf("starting subtask did not start: %v, %v", ran, err)
	}
	got, err := caller.CancelSubtask(ctx, id, false)
	if err != nil || got != cancelledBeforeReturn {
		t.Fatalf("sync subtask.cancel returned %d, %v; want %d (CANCELLED_BEFORE_RETURNED)", got, err, cancelledBeforeReturn)
	}
}

// Exiting without task.return leaves the subtask unresolved, as in
// testdata/spec/async/exit-without-resolving.wast.
// https://github.com/WebAssembly/component-model/blob/fcdecfa312c904f46546ab9bc68a686a5c4157f9/design/mvp/CanonicalABI.md#L659-L663
func TestLiftedTaskExitingWithoutTaskReturnDeadlocksOnlyOnWait(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	defer callee.Close()
	ctx := caller.AsyncContext(t.Context())
	defer caller.EndSync(ctx)
	start := testWorker{run: func(context.Context) error { return nil }}
	status, err := caller.LowerTo(ctx, &callee, func(ctx context.Context) error {
		return callee.Lift(ctx, start, nil, nil, func(context.Context, []uint64) error { return nil })
	})
	if err != nil || status&15 != started || status>>4 == 0 {
		t.Fatalf("lower returned %#x, %v; want an unresolved STARTED subtask", status, err)
	}
	if _, err := caller.Await(ctx, status>>4); !errors.Is(err, errDeadlock) {
		t.Fatalf("waiting for an unresolved subtask returned %v, want deadlock", err)
	}
}

func TestSyncLoweredCallHasNoGuestVisibleSubtaskHandle(t *testing.T) {
	var s Scheduler
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = s.AsyncContext(ctx)
	defer s.EndSync(ctx)
	var guessed, cancelStatus uint32
	cancelErr := errors.New("sibling task never ran")
	sibling, err := s.Lower(ctx, func(ctx context.Context) error {
		if err := WaitFor(ctx, 10*time.Millisecond); err != nil {
			return err
		}
		cancelStatus, cancelErr = s.CancelSubtask(ctx, guessed, true)
		return nil
	})
	if err != nil || sibling&15 != started {
		t.Fatalf("sibling lower returned %#x, %v", sibling, err)
	}
	guessed = sibling>>4 + 1
	var callErr error
	if err := s.SyncLower(ctx, nil, func(ctx context.Context) error {
		callErr = WaitFor(ctx, 200*time.Millisecond)
		return callErr
	}); err != nil {
		t.Fatal(err)
	}
	if cancelErr == nil {
		t.Errorf("subtask.cancel(%d) on the in-flight synchronous call returned %#x; a sync-lowered call has no handle", guessed, cancelStatus)
	}
	if callErr != nil {
		t.Errorf("another task interrupted the synchronous call (%v) and SyncLower still reported success", callErr)
	}
}

// CanonicalABI.md Task.enter: a new call waits while num_waiting_to_enter > 0, even after backpressure clears.
func TestLowerQueuesBehindEarlierStartingSubtask(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	ctx := caller.AsyncContext(t.Context())
	defer caller.EndSync(ctx)
	if err := callee.Backpressure(true); err != nil {
		t.Fatal(err)
	}
	var order []int
	first, err := caller.LowerTo(ctx, &callee, func(context.Context) error { order = append(order, 1); return nil })
	if err != nil || first&15 != starting {
		t.Fatalf("first lower returned %#x, %v", first, err)
	}
	if err := callee.Backpressure(false); err != nil {
		t.Fatal(err)
	}
	second, err := caller.LowerTo(ctx, &callee, func(context.Context) error { order = append(order, 2); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if second&15 != starting {
		t.Errorf("second call entered with status %#x ahead of an earlier call still waiting to enter; entry order %v", second, order)
	}
}

package async

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func startedAfterBackpressure(t *testing.T, ctx context.Context, caller, callee *Scheduler, call func(context.Context) error) uint32 {
	t.Helper()
	if err := callee.Backpressure(true); err != nil {
		t.Fatal(err)
	}
	status, err := caller.LowerTo(ctx, callee, call)
	if err != nil || status&15 != starting {
		t.Fatalf("lower returned %#x, %v", status, err)
	}
	if err := callee.Backpressure(false); err != nil {
		t.Fatal(err)
	}
	if ran, err := caller.advance(nil); !ran || err != nil {
		t.Fatalf("starting subtask did not start: %v, %v", ran, err)
	}
	return status >> 4
}

func drain(t *testing.T, s *Scheduler) {
	t.Helper()
	for {
		ran, err := s.advance(nil)
		if err != nil {
			t.Fatal(err)
		}
		if !ran {
			return
		}
	}
}

func TestSyncSubtaskCancelReportsReturnedWhenCalleeIgnoresCancellation(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = caller.AsyncContext(ctx)
	defer caller.EndSync(ctx)
	id := startedAfterBackpressure(t, ctx, &caller, &callee, func(ctx context.Context) error {
		if err := WaitFor(ctx, time.Hour); err != nil && !errors.Is(err, errCancelled) {
			return err
		}
		return nil
	})
	got, err := caller.CancelSubtask(ctx, id, false)
	if err != nil || got != returned {
		t.Fatalf("sync subtask.cancel returned %d, %v; want %d (RETURNED)", got, err, returned)
	}
}

func TestSubtaskDropSucceedsAfterSyncCancel(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = caller.AsyncContext(ctx)
	defer caller.EndSync(ctx)
	id := startedAfterBackpressure(t, ctx, &caller, &callee, func(ctx context.Context) error {
		return WaitFor(ctx, time.Hour)
	})
	status, err := caller.CancelSubtask(ctx, id, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := caller.DropSubtask(id); err != nil {
		t.Fatalf("subtask.drop after sync cancel returned status %d: %v", status, err)
	}
}

func TestSyncSubtaskCancelBeforeStartReturnsCancelledBeforeStart(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	ctx := caller.AsyncContext(t.Context())
	defer caller.EndSync(ctx)
	if err := callee.Backpressure(true); err != nil {
		t.Fatal(err)
	}
	called := false
	status, err := caller.LowerTo(ctx, &callee, func(context.Context) error { called = true; return nil })
	if err != nil || status&15 != starting {
		t.Fatalf("lower returned %#x, %v", status, err)
	}
	got, err := caller.CancelSubtask(ctx, status>>4, false)
	if err != nil || got != cancelledBeforeStart || called {
		t.Fatalf("sync cancel returned %d, %v, invoked=%t; want %d", got, err, called, cancelledBeforeStart)
	}
	if err := caller.DropSubtask(status >> 4); err != nil {
		t.Fatal(err)
	}
}

func TestSyncSubtaskCancelAfterReturnReportsReturned(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	ctx := caller.AsyncContext(t.Context())
	defer caller.EndSync(ctx)
	id := startedAfterBackpressure(t, ctx, &caller, &callee, func(context.Context) error { return nil })
	got, err := caller.CancelSubtask(ctx, id, false)
	if err != nil || got != returned {
		t.Fatalf("sync cancel of a returned subtask returned %d, %v; want %d", got, err, returned)
	}
	if err := caller.DropSubtask(id); err != nil {
		t.Fatal(err)
	}
}

func TestSyncLoweredCallDoesNotConsumeAGuestHandleIndex(t *testing.T) {
	var s Scheduler
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = s.AsyncContext(ctx)
	defer s.EndSync(ctx)
	var allocated uint32
	sibling, err := s.Lower(ctx, func(ctx context.Context) error {
		if err := WaitFor(ctx, 10*time.Millisecond); err != nil {
			return err
		}
		allocated = s.NewSet()
		return nil
	})
	if err != nil || sibling&15 != started {
		t.Fatalf("sibling lower returned %#x, %v", sibling, err)
	}
	if err := s.SyncLower(ctx, nil, func(ctx context.Context) error {
		return WaitFor(ctx, 200*time.Millisecond)
	}); err != nil {
		t.Fatal(err)
	}
	if want := sibling>>4 + 1; allocated != want {
		t.Fatalf("waitable-set.new during an in-flight sync call returned %d, want %d", allocated, want)
	}
}

func TestSiblingSyncCancelCannotInterruptSyncLoweredCall(t *testing.T) {
	var s Scheduler
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = s.AsyncContext(ctx)
	defer s.EndSync(ctx)
	var guessed uint32
	sibling, err := s.Lower(ctx, func(ctx context.Context) error {
		if err := WaitFor(ctx, 10*time.Millisecond); err != nil {
			return err
		}
		_, _ = s.CancelSubtask(ctx, guessed, false)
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
	if callErr != nil {
		t.Fatalf("a sibling's sync subtask.cancel(%d) interrupted the synchronous call: %v", guessed, callErr)
	}
}

func TestSiblingCannotJoinInFlightSyncCallAfterCancellingIt(t *testing.T) {
	var s Scheduler
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = s.AsyncContext(ctx)
	defer s.EndSync(ctx)
	var guessed, set uint32
	joinErr := errors.New("sibling never ran")
	sibling, err := s.Lower(ctx, func(ctx context.Context) error {
		if err := WaitFor(ctx, 10*time.Millisecond); err != nil {
			return err
		}
		_, _ = s.CancelSubtask(ctx, guessed, true)
		joinErr = s.Join(guessed, set)
		return nil
	})
	if err != nil || sibling&15 != started {
		t.Fatalf("sibling lower returned %#x, %v", sibling, err)
	}
	set = s.NewSet()
	guessed = set + 1
	_ = s.SyncLower(ctx, nil, func(ctx context.Context) error {
		return WaitFor(ctx, 200*time.Millisecond)
	})
	if joinErr == nil {
		t.Fatalf("waitable.join(%d) succeeded on a synchronously awaited call", guessed)
	}
}

func TestLowerEntryOrderIsFIFOForThreeQueuedCallsAndALateArrival(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	ctx := caller.AsyncContext(t.Context())
	defer caller.EndSync(ctx)
	if err := callee.Backpressure(true); err != nil {
		t.Fatal(err)
	}
	var order []int
	lower := func(n int) uint32 {
		t.Helper()
		status, err := caller.LowerTo(ctx, &callee, func(context.Context) error { order = append(order, n); return nil })
		if err != nil {
			t.Fatal(err)
		}
		return status
	}
	for n := 1; n <= 3; n++ {
		if status := lower(n); status&15 != starting {
			t.Fatalf("call %d under backpressure returned %#x", n, status)
		}
	}
	if err := callee.Backpressure(false); err != nil {
		t.Fatal(err)
	}
	late := lower(4)
	drain(t, &caller)
	if want := []int{1, 2, 3, 4}; !slices.Equal(order, want) {
		t.Fatalf("entry order %v, want %v (late call status %#x)", order, want, late)
	}
}

func TestSyncLowerWaitsBehindEarlierStartingSubtask(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = caller.AsyncContext(ctx)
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
	if err := caller.SyncLower(ctx, &callee, func(context.Context) error { order = append(order, 2); return nil }); err != nil {
		t.Fatal(err)
	}
	drain(t, &caller)
	if want := []int{1, 2}; !slices.Equal(order, want) {
		t.Fatalf("entry order %v, want %v", order, want)
	}
}

func TestLowerFromAnotherCallerQueuesBehindWaitingEntry(t *testing.T) {
	var first, second, callee Scheduler
	defer first.Close()
	defer second.Close()
	ctx := first.AsyncContext(t.Context())
	defer first.EndSync(ctx)
	if err := callee.Backpressure(true); err != nil {
		t.Fatal(err)
	}
	waiting, err := first.LowerTo(ctx, &callee, func(context.Context) error { return nil })
	if err != nil || waiting&15 != starting {
		t.Fatalf("first caller's lower returned %#x, %v", waiting, err)
	}
	if err := callee.Backpressure(false); err != nil {
		t.Fatal(err)
	}
	other := second.AsyncContext(t.Context())
	defer second.EndSync(other)
	status, err := second.LowerTo(other, &callee, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if status&15 != starting {
		t.Fatalf("second caller entered with status %#x while another caller's call was still waiting to enter", status)
	}
}

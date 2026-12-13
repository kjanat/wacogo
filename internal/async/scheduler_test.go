package async

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A backpressured task cannot touch guest arguments until it is started.
// It is cancellable before its first guest instruction.
func TestCancelBeforeEntry(t *testing.T) {
	var caller, callee Scheduler
	defer caller.Close()
	if err := callee.Backpressure(true); err != nil {
		t.Fatal(err)
	}
	called := false
	status, err := caller.LowerTo(t.Context(), &callee, func(context.Context) error { called = true; return nil })
	if err != nil || status&15 != starting || status>>4 == 0 {
		t.Fatalf("lower returned %d, %v", status, err)
	}
	id := status >> 4
	got, err := caller.CancelSubtask(t.Context(), id, true)
	if err != nil || got != cancelledBeforeStart || called {
		t.Fatalf("cancel returned %d, %v, invoked=%t", got, err, called)
	}
	if err := caller.DropSubtask(id); err != nil {
		t.Fatal(err)
	}
	if err := callee.Backpressure(false); err != nil {
		t.Fatal(err)
	}
	if ran, err := caller.advance(nil); ran || err != nil {
		t.Fatalf("resumed cancelled subtask: %v, %v", ran, err)
	}
}

func TestIOProgressDoesNotBlockSiblings(t *testing.T) {
	var s Scheduler
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = s.AsyncContext(ctx)
	defer s.EndSync(ctx)
	allowed := make(chan struct{})
	var answer int
	job, err := s.Lower(ctx, func(ctx context.Context) error {
		var err error
		answer, err = RunIO(ctx, func() (int, error) {
			select {
			case <-allowed:
				return 42, nil
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}, nil)
		return err
	})
	if err != nil || job&15 != started {
		t.Fatalf("IO did not park: %d %v", job, err)
	}
	if got, err := s.Lower(ctx, func(context.Context) error { close(allowed); return nil }); err != nil || got != returned {
		t.Fatalf("sibling did not return: %d %v", got, err)
	}
	if got, err := s.Await(ctx, job>>4); err != nil || got != returned || answer != 42 {
		t.Fatalf("wait got %d,%v, result %d", got, err, answer)
	}
	if err := s.DropSubtask(job >> 4); err != nil {
		t.Fatal(err)
	}
}

func TestCloseDiscardsLateIO(t *testing.T) {
	var s Scheduler
	late := make(chan struct{})
	discarded := make(chan int, 1)
	job, err := s.Lower(t.Context(), func(ctx context.Context) error {
		_, err := RunIO(ctx, func() (int, error) { <-late; return 12, nil }, func(v int) { discarded <- v })
		return err
	})
	if err != nil || job&15 != started {
		t.Fatalf("did not suspend: %d %v", job, err)
	}
	s.Close()
	close(late)
	select {
	case v := <-discarded:
		if v != 12 {
			t.Fatalf("discarded %d", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker retained a result after component shutdown")
	}
}

func TestInvalidSubtaskAndSetOperations(t *testing.T) {
	var s Scheduler
	ctx := s.AsyncContext(t.Context())
	defer s.EndSync(ctx)
	defer s.Close()
	set := s.NewSet()
	if err := s.Join(set, set); err == nil {
		t.Fatal("joined a set as a waitable")
	}
	if _, err := s.Wait(ctx, set, false); !errors.Is(err, errDeadlock) {
		t.Fatal(err)
	}
	if err := s.DropSet(set); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Wait(ctx, set, true); err == nil {
		t.Fatal("polled dropped set")
	}
	if err := s.Backpressure(false); err == nil {
		t.Fatal("accepted negative backpressure")
	}
	if err := s.CancelTask(ctx); err == nil {
		t.Fatal("cancelled without delivered request")
	}
}

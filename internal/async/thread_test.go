package async

import (
	"context"
	"errors"
	"testing"

	"github.com/kjanat/wazero/api"
)

type testWorker struct {
	api.Function
	run func(context.Context) error
}

func (f testWorker) Call(ctx context.Context, args ...uint64) ([]uint64, error) {
	return nil, f.run(ctx)
}

func TestCloseUnwindsWorker(t *testing.T) {
	for _, wait := range []bool{false, true} {
		var s Scheduler
		ctx := s.SyncContext(t.Context())
		var stopped error
		set := s.NewSet()
		id, err := s.NewThread(ctx, testWorker{run: func(ctx context.Context) error {
			if wait {
				_, stopped = s.Wait(ctx, set, false)
			} else {
				stopped = s.Switch(ctx, "thread.suspend", 0)
			}
			return stopped
		}}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Switch(ctx, "thread.yield-then-resume", id); err != nil {
			t.Fatal(err)
		}
		if stopped != nil {
			t.Fatalf("worker stopped early: %v", stopped)
		}
		s.EndSync(ctx)
		s.Close()
		s.Close()
		if !errors.Is(stopped, errStopped) || len(s.threads.byIndex) != 0 || s.sets[set].waiting != 0 {
			t.Fatalf("worker did not unwind on close: %v", stopped)
		}
	}
}

// A reentrant synchronous call may switch back to its caller, then trap
// during stack unwinding. Returning the outer result must not hide that trap.
func TestNestedThreadTrap(t *testing.T) {
	var s Scheduler
	defer s.Close()
	ctx := s.SyncContext(t.Context())
	outer, err := s.ThreadIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("trap inside nested call")
	id, err := s.NewThread(ctx, testWorker{run: func(ctx context.Context) error {
		inner := s.SyncContext(ctx)
		defer s.EndSync(inner)
		if err := s.Switch(inner, "thread.yield-then-resume", outer); err != nil {
			return err
		}
		return want
	}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Switch(ctx, "thread.suspend-then-resume", id); err != nil {
		t.Fatal(err)
	}
	s.FinishSync(ctx, &err)
	if !errors.Is(err, want) || len(s.threads.byIndex) != 0 {
		t.Fatalf("nested trap lost or worker retained: %v", err)
	}
}

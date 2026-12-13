package async

import (
	"context"
	"errors"
	"testing"

	"github.com/kjanat/wazero/api"
)

type callbackResult struct {
	api.Function
	code  uint64
	calls int
}

func (f *callbackResult) Call(context.Context, ...uint64) ([]uint64, error) {
	f.calls++
	return []uint64{f.code}, nil
}

// EXIT ends the implicit thread. Only task.return or task.cancel resolves
// the subtask, even when the thread has previously yielded.
func TestCallbackExitWithoutResolution(t *testing.T) {
	for code, name := range []string{"exit", "yield-then-exit"} {
		t.Run(name, func(t *testing.T) {
			var caller, callee Scheduler
			defer caller.Close()
			defer callee.Close()
			ctx := caller.AsyncContext(t.Context())
			defer caller.EndSync(ctx)
			start, callback := &callbackResult{code: uint64(code)}, &callbackResult{}
			status, err := caller.LowerTo(ctx, &callee, func(ctx context.Context) error {
				return callee.Lift(ctx, start, callback, nil, nil)
			})
			if err != nil || status&15 != started || callback.calls != 0 {
				t.Fatalf("lower returned %#x, %v, callbacks %d", status, err, callback.calls)
			}
			set := caller.NewSet()
			if err := caller.Join(status>>4, set); err != nil {
				t.Fatal(err)
			}
			if ran, err := caller.advance(nil); err != nil || ran != (code == 1) || callback.calls != code {
				t.Fatalf("advance returned %t, %v, callbacks %d", ran, err, callback.calls)
			}
			checkStreamEvent(t, &caller, set, Event{})
			if _, err := caller.Wait(ctx, set, false); !errors.Is(err, errDeadlock) {
				t.Fatalf("wait returned %v, want deadlock", err)
			}
		})
	}
}

func TestNestedExitWithoutResolution(t *testing.T) {
	for _, tc := range []struct {
		name string
		wait bool
		want error
	}{{"no-wait", false, nil}, {"wait", true, errDeadlock}} {
		t.Run(tc.name, func(t *testing.T) {
			var outer, inner Scheduler
			defer outer.Close()
			defer inner.Close()
			start := testWorker{run: func(ctx context.Context) error {
				status, err := outer.LowerTo(ctx, &inner, func(ctx context.Context) error {
					exit := testWorker{run: func(context.Context) error { return nil }}
					return inner.Lift(ctx, exit, nil, nil, nil)
				})
				if err != nil {
					return err
				}
				if status&15 != started {
					return errors.New("inner call should remain unresolved")
				}
				if tc.wait {
					if _, err := outer.Await(ctx, status>>4); err != nil {
						return err
					}
				}
				return outer.Return(ctx, nil)
			}}
			err := outer.Lift(t.Context(), start, nil, nil, func(context.Context, []uint64) error { return nil })
			if !errors.Is(err, tc.want) {
				t.Fatalf("outer call returned %v, want %v", err, tc.want)
			}
		})
	}
}

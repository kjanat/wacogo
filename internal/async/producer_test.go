package async

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestGuestWaitsForMovedProducer(t *testing.T) {
	for _, tc := range []struct {
		name           string
		future, nested bool
	}{
		{"stream-await-timer", false, false},
		{"future-set-io", true, false},
		{"nested-stream-await-timer", false, true},
		{"nested-future-set-io", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var a, b, caller Scheduler
				defer a.Close()
				defer b.Close()
				defer caller.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				typ := TypeID(tc.future, "u8")
				r, w := newChannel(t, &a, tc.future)
				reader, err := a.TakeReadable(r, typ)
				if err != nil {
					t.Fatal(err)
				}
				id, err := reader.Move(&b, typ)
				if err != nil {
					t.Fatal(err)
				}
				startDelayedWriter(t, ctx, &a, w, typ)
				dst := &streamMemory{data: []byte{0}}
				consume := func(ctx context.Context) error {
					n, err := b.Transfer(id, typ, false, dst.bytes(0, 1))
					if err != nil {
						return err
					}
					if n != copyBlocked {
						return errors.New("expected a pending read")
					}
					if tc.future {
						set := b.NewSet()
						if err := b.Join(id, set); err != nil {
							return err
						}
						ev, err := b.Wait(ctx, set, false)
						if err != nil {
							return err
						}
						if ev != (Event{EventFutureRead, id, 0}) {
							return errors.New("wrong future event")
						}
						return nil
					}
					n, err = b.Await(ctx, id)
					if err == nil && n != 0x10 {
						return errors.New("wrong stream progress")
					}
					return err
				}
				if tc.nested {
					ctx = caller.AsyncContext(ctx)
					defer caller.EndSync(ctx)
					err = caller.SyncLower(ctx, &b, consume)
				} else {
					ctx = b.AsyncContext(ctx)
					defer b.EndSync(ctx)
					err = consume(ctx)
				}
				if err != nil || dst.data[0] != 42 {
					t.Fatalf("guest read = %d, %v", dst.data[0], err)
				}
			})
		})
	}
}

// Two instances can be waiting on one another with no runnable writer.
// The scheduler must traverse each instance once and report the deadlock.
func TestGuestWaitCycle(t *testing.T) {
	var a, b Scheduler
	defer a.Close()
	defer b.Close()
	typ := TypeID(false, "u8")
	pending := func(src, dst *Scheduler) uint32 {
		t.Helper()
		r, _ := newChannel(t, src, false)
		id, err := src.Move(r, dst, typ)
		if err != nil {
			t.Fatal(err)
		}
		mem := &streamMemory{data: []byte{0}}
		if n, err := dst.Transfer(id, typ, false, mem.bytes(0, 1)); n != copyBlocked || err != nil {
			t.Fatalf("read returned %d, %v", n, err)
		}
		return id
	}
	ra, rb := pending(&b, &a), pending(&a, &b)
	status, err := b.Lower(t.Context(), func(ctx context.Context) error {
		_, err := b.Await(ctx, rb)
		return err
	})
	if err != nil || status&15 != started {
		t.Fatal(status, err)
	}
	ctx := a.AsyncContext(t.Context())
	defer a.EndSync(ctx)
	if _, err := a.Await(ctx, ra); !errors.Is(err, errDeadlock) {
		t.Fatalf("cyclic wait returned %v", err)
	}
}

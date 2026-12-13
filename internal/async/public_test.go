package async

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// A produces the value, B passes the readable end through to Go. Nothing
// is queued on B. Both the timer and the I/O wakeup belong to A.
func TestMovedReadableWaitsForProducer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		future bool
	}{{"stream-timer", false}, {"future-io", true}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var producer, forwarder Scheduler
				defer producer.Close()
				defer forwarder.Close()
				typ := TypeID(tc.future, "u8")
				r, w := newChannel(t, &producer, tc.future)
				id, err := producer.Move(r, &forwarder, typ)
				if err != nil {
					t.Fatal(err)
				}
				out, err := forwarder.TakeReadable(id, typ)
				if err != nil {
					t.Fatal(err)
				}
				defer out.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				startDelayedWriter(t, ctx, &producer, w, typ)
				got, err := out.Read(ctx, func(b Buffer, offset uint32) (any, error) {
					data, err := b.span(offset, 1)
					if err != nil {
						return nil, err
					}
					return data[0], nil
				})
				if err != nil || got != byte(42) {
					t.Fatalf("Read() = %v, %v", got, err)
				}
			})
		})
	}
}

// Provide one byte only after the producer wakes on a timer or host I/O.
func startDelayedWriter(t *testing.T, ctx context.Context, producer *Scheduler, w uint32, typ PayloadID) {
	t.Helper()
	status, err := producer.Lower(ctx, func(ctx context.Context) error {
		if typ.future {
			if _, err := RunIO(ctx, func() (int, error) { time.Sleep(time.Second); return 1, nil }, nil); err != nil {
				return err
			}
		} else if err := WaitFor(ctx, time.Second); err != nil {
			return err
		}
		mem := &streamMemory{data: []byte{42}}
		_, err := producer.Transfer(w, typ, true, mem.bytes(0, 1))
		return err
	})
	if err != nil || status&15 != started {
		t.Fatal(status, err)
	}
}

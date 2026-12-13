package async

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

func TestHostFutureReadOnce(t *testing.T) {
	var s Scheduler
	defer s.Close()
	typ := TypeID(true, "u8")
	id, err := s.NewFuture(typ, []byte{42})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.TakeReadable(id, typ)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !r.Ready() {
		t.Fatal("host future should be ready")
	}
	v, err := r.Read(t.Context(), nil)
	if data, ok := v.([]byte); err != nil || !ok || len(data) != 1 || data[0] != 42 {
		t.Fatalf("first read = %v, %v", v, err)
	}
	if v, err := r.Read(t.Context(), nil); v != nil || !errors.Is(err, io.EOF) {
		t.Fatalf("second read = %v, %v, want EOF", v, err)
	}
	if _, err := r.Move(&s, typ); err == nil {
		t.Fatal("moved a consumed future")
	}
}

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

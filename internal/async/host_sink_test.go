package async

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Only the producer can wake the suspended write and close its end. The
// scheduler waiting for the host sink has no timer or I/O job of its own.
func movedSinkInput(t *testing.T, ctx context.Context, producer, sink *Scheduler, delay func(context.Context) error) uint32 {
	t.Helper()
	typ := TypeID(false, "u8")
	r, w := newChannel(t, producer, false)
	id, err := producer.Move(r, sink, typ)
	if err != nil {
		t.Fatal(err)
	}
	status, err := producer.Lower(ctx, func(ctx context.Context) error {
		if err := delay(ctx); err != nil {
			return err
		}
		m := &streamMemory{data: []byte{42}}
		n, err := producer.Transfer(w, typ, true, m.bytes(0, 1))
		if err == nil && n == copyBlocked {
			n, err = producer.Await(ctx, w)
		}
		if err != nil {
			return err
		}
		if n != 0x10 {
			return fmt.Errorf("write returned %#x, want one byte", n)
		}
		return producer.Drop(w, typ, true)
	})
	if err != nil || status&15 != started {
		t.Fatalf("producer returned %#x, %v", status, err)
	}
	return id
}

func TestWriteViaStreamWaitsForMovedProducer(t *testing.T) {
	for _, moved := range []bool{false, true} {
		name := "local-completion"
		if moved {
			name = "moved-completion"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var producer, sink, guest Scheduler
				defer producer.Close()
				defer sink.Close()
				defer guest.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				id := movedSinkInput(t, ctx, &producer, &sink, func(ctx context.Context) error {
					return WaitFor(ctx, time.Second)
				})
				var dst bytes.Buffer
				done, err := sink.WriteViaStream(id, &dst)
				if err != nil {
					t.Fatal(err)
				}
				typ := TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>")
				waiter := &sink
				if moved {
					done, err = sink.Move(done, &guest, typ)
					if err != nil {
						t.Fatal(err)
					}
					waiter = &guest
				}
				ctx = waiter.AsyncContext(ctx)
				defer waiter.EndSync(ctx)
				mem := &streamMemory{data: []byte{0xff, 0xff}}
				buf := Buffer{Memory: mem, Size: 2, Align: 1, NonNumeric: true}
				if n, err := waiter.Transfer(done, typ, false, buf); err != nil || n != copyBlocked {
					t.Fatalf("completion read returned %#x, %v, want pending", n, err)
				}
				if n, err := waiter.Await(ctx, done); err != nil || n != 0 {
					t.Fatalf("await completion returned %#x, %v", n, err)
				}
				if !bytes.Equal(mem.data, []byte{0, 0}) || !bytes.Equal(dst.Bytes(), []byte{42}) {
					t.Fatalf("completion = %x, output = %x", mem.data, dst.Bytes())
				}
			})
		})
	}
}

type stagedSink struct {
	bodyBuffer
	transmit func([]byte) error
}

func (s *stagedSink) SetTransmission(resolve func([]byte) error) { s.transmit = resolve }
func (s *stagedSink) CloseWithError(err error) error             { return err }

// request.new returns a transmission future, but the client must be able to
// finish staging the request even if the guest immediately drops the future.
func TestHTTPBodyWaitsForMovedProducerAfterFutureDrop(t *testing.T) {
	for _, name := range []string{"go", "guest", "another-guest"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var producer, sink Scheduler
				defer producer.Close()
				defer sink.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				id := movedSinkInput(t, ctx, &producer, &sink, func(ctx context.Context) error {
					_, err := RunIO(ctx, func() (int, error) {
						select {
						case <-ctx.Done():
							return 0, ctx.Err()
						case <-time.After(time.Second):
							return 1, nil
						}
					}, nil)
					return err
				})
				typ := TypeID(true, "result<_,error-code>")
				var body stagedSink
				done, err := sink.WriteHTTPBody(id, &body, typ)
				if err != nil {
					t.Fatal(err)
				}
				if err := sink.Drop(done, typ, false); err != nil {
					t.Fatal(err)
				}
				wait := func(ctx context.Context) error {
					return sink.WaitUntil(ctx, func() bool { return body.closed != 0 })
				}
				if name == "go" {
					err = wait(ctx)
				} else {
					caller := &sink
					if name == "another-guest" {
						caller = &Scheduler{}
						defer caller.Close()
					}
					ctx = caller.AsyncContext(ctx)
					defer caller.EndSync(ctx)
					err = caller.SyncLower(ctx, nil, wait)
				}
				if err != nil {
					t.Fatalf("wait for upload: %v", err)
				}
				if body.closed != 1 || !bytes.Equal(body.Bytes(), []byte{42}) {
					t.Fatalf("close count = %d, body = %x", body.closed, body.Bytes())
				}
				if err := body.transmit(make([]byte, 40)); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestHostSinkFollowsForwardedWriter(t *testing.T) {
	for _, name := range []string{"guest", "host"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var src, middle, sink Scheduler
				defer src.Close()
				defer middle.Close()
				defer sink.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				typ := TypeID(false, "u8")
				r, w := newChannel(t, &middle, false)
				id, err := middle.Move(r, &sink, typ)
				if err != nil {
					t.Fatal(err)
				}
				var dst bytes.Buffer
				done, err := sink.WriteViaStream(id, &dst)
				if err != nil {
					t.Fatal(err)
				}
				var input uint32
				if name == "guest" {
					input = movedSinkInput(t, ctx, &src, &middle, func(ctx context.Context) error { return WaitFor(ctx, time.Second) })
				} else {
					input = middle.FromReader(strings.NewReader("*"))
				}
				if err := middle.Forward(input, w, typ); err != nil {
					t.Fatal(err)
				}
				f, err := sink.TakeReadable(done, TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				v, err := f.Read(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(v.([]byte), []byte{0, 0}) || dst.String() != "*" {
					t.Fatalf("completion = %v, output = %q", v, dst.String())
				}
				if len(sink.sinks) != 0 {
					t.Fatal("completed sink retained its producer")
				}
			})
		})
	}
}

// Ending the request or the sink instance can precede the writer's first
// byte. No abandoned transfer should keep driving that producer.
func TestHostSinkReleasesPendingProducer(t *testing.T) {
	for _, name := range []string{"abort", "close", "writer-drop", "relay-stop"} {
		t.Run(name, func(t *testing.T) {
			var producer, sink Scheduler
			defer producer.Close()
			defer sink.Close()
			typ := TypeID(false, "u8")
			r, w := newChannel(t, &producer, false)
			id, err := producer.Move(r, &sink, typ)
			if err != nil {
				t.Fatal(err)
			}
			var body stagedSink
			_, err = sink.WriteHTTPBody(id, &body, TypeID(true, "result<_,error-code>"))
			if err != nil {
				t.Fatal(err)
			}
			if len(sink.sinks) != 1 {
				t.Fatal("expected an active upload")
			}
			switch name {
			case "abort":
				err = body.transmit([]byte{1})
			case "close":
				sink.Close()
			case "writer-drop":
				err = producer.Drop(w, typ, true)
			case "relay-stop":
				input := producer.FromReader(strings.NewReader("body"))
				err = producer.Forward(input, w, typ)
				producer.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(sink.sinks) != 0 {
				t.Fatal("inactive sink retained its producer")
			}
		})
	}
}

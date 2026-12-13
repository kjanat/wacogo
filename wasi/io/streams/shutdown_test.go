package streams

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

type blockingContextReader struct{ started chan struct{} }

func (r blockingContextReader) Read([]byte) (int, error) { return 0, io.EOF }
func (r blockingContextReader) ReadContext(ctx context.Context, _ []byte) (int, error) {
	close(r.started)
	<-ctx.Done()
	return 0, ctx.Err()
}

func TestInputViewChildren(t *testing.T) {
	ctx := t.Context()
	r := blockingContextReader{make(chan struct{})}
	s := NewIOReaderInputStream(nil, nil, r)
	defer s.DestroyOrphan(ctx)
	select {
	case <-r.started:
	case <-time.After(2 * time.Second):
		t.Fatal("ReadContext never started")
	}
	a, b := s.View().(*inputView), s.View().(*inputView)
	p, err := a.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if a.Drop(ctx) == nil {
		t.Fatal("dropped parent with live pollable")
	}
	if err := a.DestroyOrphan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Drop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.Drop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Drop(ctx); err != nil {
		t.Fatal(err)
	}
	ready := s.subscriptions.subscribe(s.readyForRead)
	if err := s.DestroyOrphan(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	default:
		t.Fatal("reader still waiting")
	}
}

func TestShutdownWakesOutputWaiter(t *testing.T) {
	s := &IOWriterOutputStream{w: io.Discard, wake: make(chan struct{}, 1)}
	s.flushReq.Store(true)
	ready := s.subscriptions.subscribe(s.readyForWrite)
	select {
	case <-ready:
		t.Fatal("unexpected readiness")
	default:
	}
	if err := s.DestroyOrphan(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	default:
		t.Fatal("writer still waiting")
	}
}

func TestShutdownInterruptsBlockedWrites(t *testing.T) {
	for _, op := range []string{"write", "zeroes", "splice"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &IOWriterOutputStream{w: io.Discard, wake: make(chan struct{}, 1), bufCap: 1, buf: make([]byte, 1)}
				s.tail.Store(1)
				ctx := t.Context()
				done := make(chan struct{})
				go func() {
					defer close(done)
					var result any
					var err error
					switch op {
					case "write":
						result, err = s.BlockingWriteAndFlush(ctx, []byte{1})
					case "zeroes":
						result, err = s.BlockingWriteZeroesAndFlush(ctx, 1)
					case "splice":
						result, err = s.BlockingSplice(ctx, nil, 1)
					}
					switch result.(type) {
					case Result_StreamErrorErr, ResultU64StreamErrorErr:
					default:
						t.Errorf("expected stream error, got %T, %v", result, err)
					}
				}()
				synctest.Wait()
				if len(s.subscriptions.subscriptions) != 1 {
					t.Fatal("write did not block")
				}
				if err := s.DestroyOrphan(ctx); err != nil {
					t.Fatal(err)
				}
				<-done
			})
		})
	}
}

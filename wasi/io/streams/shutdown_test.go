package streams

import (
	"context"
	"io"
	"testing"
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

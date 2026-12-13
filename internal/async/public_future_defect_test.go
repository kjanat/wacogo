package async

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func liftByte(b Buffer, offset uint32) (any, error) {
	data, err := b.span(offset, 1)
	if err != nil {
		return nil, err
	}
	return data[0], nil
}

func TestReadableHostFutureSecondReadReturnsEOF(t *testing.T) {
	var s Scheduler
	defer s.Close()
	typ := TypeID(true, "u8")
	id, err := s.NewFuture(typ, []byte{42})
	if err != nil {
		t.Fatal(err)
	}
	future, err := s.TakeReadable(id, typ)
	if err != nil {
		t.Fatal(err)
	}
	defer future.Close()
	value, err := future.Read(t.Context(), nil)
	if got, ok := value.([]byte); err != nil || !ok || !bytes.Equal(got, []byte{42}) {
		t.Fatalf("first read = %v, %v", value, err)
	}
	if value, err := future.Read(t.Context(), nil); value != nil || err != io.EOF {
		t.Fatalf("second read of a completed future = %v, %v; want nil, EOF", value, err)
	}
}

func TestReadableCompletionFutureDeliversStatusOnce(t *testing.T) {
	var s Scheduler
	defer s.Close()
	id, completion, err := s.ReadViaStream(strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	stream, err := s.TakeReadable(id, TypeID(false, "u8"))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	future, err := s.TakeReadable(completion, TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>"))
	if err != nil {
		t.Fatal(err)
	}
	defer future.Close()
	if b, err := stream.Read(t.Context(), nil); err != nil || b != byte('x') {
		t.Fatalf("stream read = %v, %v", b, err)
	}
	if b, err := stream.Read(t.Context(), nil); b != nil || err != io.EOF {
		t.Fatalf("stream end = %v, %v", b, err)
	}
	value, err := future.Read(t.Context(), nil)
	if got, ok := value.([]byte); err != nil || !ok || !bytes.Equal(got, []byte{0, 0}) {
		t.Fatalf("completion = %v, %v", value, err)
	}
	if value, err := future.Read(t.Context(), nil); value != nil || err != io.EOF {
		t.Fatalf("second read of the completion future = %v, %v; want nil, EOF", value, err)
	}
}

func TestReadableGuestFutureSecondReadReturnsEOF(t *testing.T) {
	var s Scheduler
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	typ := TypeID(true, "u8")
	r, w := newChannel(t, &s, true)
	future, err := s.TakeReadable(r, typ)
	if err != nil {
		t.Fatal(err)
	}
	defer future.Close()
	mem := &streamMemory{data: []byte{42}}
	if got, err := s.Transfer(w, typ, true, mem.bytes(0, 1)); err != nil || got != copyBlocked {
		t.Fatalf("future.write = %#x, %v", got, err)
	}
	if value, err := future.Read(ctx, liftByte); err != nil || value != byte(42) {
		t.Fatalf("first read = %v, %v", value, err)
	}
	if value, err := future.Read(ctx, liftByte); value != nil || err != io.EOF {
		t.Fatalf("second read of a completed future = %v, %v; want nil, EOF", value, err)
	}
}

func TestReadableHostFutureCloseAfterRead(t *testing.T) {
	var s Scheduler
	defer s.Close()
	typ := TypeID(true, "u8")
	id, err := s.NewFuture(typ, []byte{7})
	if err != nil {
		t.Fatal(err)
	}
	future, err := s.TakeReadable(id, typ)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := future.Read(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if err := future.Close(); err != nil {
		t.Fatalf("Close after a completed read: %v", err)
	}
	if value, err := future.Read(t.Context(), nil); value != nil || err != io.ErrClosedPipe {
		t.Fatalf("read after Close = %v, %v; want nil, ErrClosedPipe", value, err)
	}
}

package wasi

import (
	"strings"
	"testing"
	"time"

	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/wasi/io/streams"
)

func pr46StartAndCancelStdinRead(t *testing.T, s *async.Scheduler, source pr46ObservedStdin) uint32 {
	t.Helper()
	u8 := async.TypeID(false, "u8")
	r, _, err := s.ReadViaStream(source)
	if err != nil {
		t.Fatal(err)
	}
	m := &pr46Memory{data: make([]byte, 1)}
	if got, err := s.Transfer(r, u8, false, m.bytes(0, 1)); err != nil || got != pr46CopyBlocked {
		t.Fatalf("start read: %#x, %v", got, err)
	}
	select {
	case n := <-source.consumed:
		if n != 1 {
			t.Fatalf("host read %d bytes from stdin, want 1", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host never read from stdin")
	}
	if got, err := s.Cancel(r, u8, false); err != nil || got != 2 {
		t.Fatalf("cancel: %#x, %v", got, err)
	}
	if m.data[0] != 0 {
		t.Fatalf("cancelled read delivered %q to the guest", m.data[0])
	}
	return r
}

func pr46ReadOneByte(t *testing.T, s *async.Scheduler, r uint32) byte {
	t.Helper()
	m := &pr46Memory{data: make([]byte, 1)}
	u8 := async.TypeID(false, "u8")
	got, err := s.Transfer(r, u8, false, m.bytes(0, 1))
	if err == nil && got == pr46CopyBlocked {
		got, err = s.Await(t.Context(), r)
	}
	if err != nil || got != 0x10 {
		t.Fatalf("read one byte: %#x, %v", got, err)
	}
	return m.data[0]
}

func TestPreview3CancelledStdinReadKeepsBytesForNextPreview3Stream(t *testing.T) {
	ctx := t.Context()
	input := streams.NewIOReaderInputStream(nil, nil, strings.NewReader("abc"))
	defer func() { _ = input.DestroyOrphan(ctx) }()
	var s async.Scheduler
	defer s.Close()
	r := pr46StartAndCancelStdinRead(t, &s, pr46ObservedStdin{stdinReader{input}, make(chan int, 1)})
	if err := s.Drop(r, async.TypeID(false, "u8"), false); err != nil {
		t.Fatal(err)
	}
	next, _, err := s.ReadViaStream(pr46ObservedStdin{stdinReader{input}, make(chan int, 8)})
	if err != nil {
		t.Fatal(err)
	}
	if b := pr46ReadOneByte(t, &s, next); b != 'a' {
		t.Fatalf("new Preview 3 stdin stream read %q after a cancelled read on a dropped stream, want 'a'", b)
	}
}

func TestPreview3CancelledStdinReadKeepsBytesForSameStream(t *testing.T) {
	ctx := t.Context()
	input := streams.NewIOReaderInputStream(nil, nil, strings.NewReader("abc"))
	defer func() { _ = input.DestroyOrphan(ctx) }()
	var s async.Scheduler
	defer s.Close()
	source := pr46ObservedStdin{stdinReader{input}, make(chan int, 8)}
	r := pr46StartAndCancelStdinRead(t, &s, source)
	for _, want := range []byte("abc") {
		if b := pr46ReadOneByte(t, &s, r); b != want {
			t.Fatalf("read %q after a cancelled read on the same stream, want %q", b, want)
		}
	}
}

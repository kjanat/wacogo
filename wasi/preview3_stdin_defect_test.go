package wasi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/wasi/io/streams"
)

type pr46ObservedStdin struct {
	stdinReader
	consumed chan int
}

func (r pr46ObservedStdin) ReadContext(ctx context.Context, p []byte) (int, error) {
	n, err := r.stdinReader.ReadContext(ctx, p)
	r.consumed <- n
	return n, err
}

func TestPreview3CancelledStdinReadKeepsBytesForPreview2(t *testing.T) {
	ctx := t.Context()
	input := streams.NewIOReaderInputStream(nil, nil, strings.NewReader("abc"))
	defer func() { _ = input.DestroyOrphan(ctx) }()
	var s async.Scheduler
	defer s.Close()
	u8 := async.TypeID(false, "u8")
	source := pr46ObservedStdin{stdinReader{input}, make(chan int, 1)}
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
	if err := s.Drop(r, u8, false); err != nil {
		t.Fatal(err)
	}
	res, err := input.Read(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	ok, isOk := res.(streams.ResultListU8StreamErrorOk)
	if !isOk {
		t.Fatalf("Preview 2 read: %#v", res)
	}
	if got := string(ok.Value); got != "abc" {
		t.Fatalf("Preview 2 read %q after a cancelled Preview 3 read, want %q", got, "abc")
	}
}

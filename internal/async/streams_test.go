package async

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/kjanat/wazero/api"
)

type streamMemory struct {
	api.Memory
	data []byte
}

func (m *streamMemory) Read(p, n uint32) ([]byte, bool) {
	if uint64(p)+uint64(n) > uint64(len(m.data)) {
		return nil, false
	}
	return m.data[p : p+n], true
}

func (m *streamMemory) bytes(p, n uint32) Buffer {
	return Buffer{Memory: m, Ptr: p, Length: n, Size: 1, Align: 1}
}

func checkStreamEvent(t *testing.T, s *Scheduler, set uint32, want Event) {
	t.Helper()
	got, err := s.Wait(t.Context(), set, true)
	if err != nil || got != want {
		t.Fatalf("poll = %+v, %v; want %+v", got, err, want)
	}
}

func newChannel(t *testing.T, s *Scheduler, future bool) (uint32, uint32) {
	t.Helper()
	pair, err := s.New(future, TypeID(future, "u8"))
	if err != nil {
		t.Fatal(err)
	}
	return uint32(pair), uint32(pair >> 32)
}

func TestStreamProgressAndDrop(t *testing.T) {
	var s Scheduler
	r, w := newChannel(t, &s, false)
	typ := TypeID(false, "u8")
	ws := s.NewSet()
	if err := s.Join(w, ws); err != nil {
		t.Fatal(err)
	}
	m := &streamMemory{data: []byte("abcd....")}
	if got, err := s.Transfer(w, typ, true, m.bytes(0, 4)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if err := s.Drop(w, typ, true); err == nil {
		t.Fatal("dropped busy end")
	}
	if got, err := s.Transfer(r, typ, false, m.bytes(4, 1)); err != nil || got != 0x10 {
		t.Fatal(got, err)
	}
	// Simulate memory.grow between copies.
	m.data = append([]byte(nil), m.data...)
	m.data[1] = 'B'
	if got, err := s.Transfer(r, typ, false, m.bytes(5, 2)); err != nil || got != 0x20 {
		t.Fatal(got, err)
	}
	if got := string(m.data[4:]); got != "aBc." {
		t.Fatal(got)
	}
	if err := s.Drop(r, typ, false); err != nil {
		t.Fatal(err)
	}
	checkStreamEvent(t, &s, ws, Event{EventStreamWrite, w, 0x31})
	checkStreamEvent(t, &s, ws, Event{})
	if _, err := s.Transfer(w, typ, true, m.bytes(0, 1)); err == nil {
		t.Fatal("reuse after drop")
	}
}

func TestStreamMoveWithIdleDrop(t *testing.T) {
	var s, d Scheduler
	typ := TypeID(false, "u8")
	r, w := newChannel(t, &s, false)
	ws := d.NewSet()
	if err := s.Drop(w, typ, true); err != nil {
		t.Fatal(err)
	}
	id, err := s.Move(r, &d, typ)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Join(id, ws); err != nil {
		t.Fatal(err)
	}
	checkStreamEvent(t, &d, ws, Event{EventStreamRead, id, copyDropped})
	if _, err = d.Move(id, &s, typ); err == nil {
		t.Fatal("moved done stream")
	}
}

func TestStreamCopyCancel(t *testing.T) {
	var s Scheduler
	typ := TypeID(false, "u8")
	r, w := newChannel(t, &s, false)
	m := &streamMemory{data: []byte("abcdef")}
	if got, err := s.Transfer(r, typ, false, m.bytes(1, 5)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if got, err := s.Transfer(w, typ, true, m.bytes(0, 4)); err != nil || got != 0x40 {
		t.Fatal(got, err)
	}
	if got := string(m.data); got != "aabcdf" {
		t.Fatal(got)
	}
	if got, err := s.Cancel(r, typ, false); err != nil || got != 0x42 {
		t.Fatal(got, err)
	}
	if got, err := s.Transfer(r, typ, false, m.bytes(1, 1)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if got, err := s.Cancel(r, typ, false); err != nil || got != 2 {
		t.Fatal(got, err)
	}
}

func TestStreamZeroLength(t *testing.T) {
	var s Scheduler
	typ := TypeID(false, "u8")
	r, w := newChannel(t, &s, false)
	m := &streamMemory{data: []byte{3, 4}}
	ws := s.NewSet()
	if err := s.Join(w, ws); err != nil {
		t.Fatal(err)
	}
	if err := s.Join(r, ws); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Transfer(w, typ, true, m.bytes(2, 0)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if got, err := s.Transfer(r, typ, false, m.bytes(2, 0)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	checkStreamEvent(t, &s, ws, Event{EventStreamWrite, w, 0})
	checkStreamEvent(t, &s, ws, Event{})
	if got, err := s.Transfer(w, typ, true, m.bytes(0, 1)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	checkStreamEvent(t, &s, ws, Event{EventStreamRead, r, 0})
	if got, err := s.Transfer(r, typ, false, m.bytes(1, 1)); err != nil || got != 0x10 {
		t.Fatal(got, err)
	}
	checkStreamEvent(t, &s, ws, Event{EventStreamWrite, w, 0x10})
	if m.data[1] != 3 {
		t.Fatal(m.data)
	}
}

func TestStreamBufferChecks(t *testing.T) {
	var s Scheduler
	typ := TypeID(false, "u32")
	pair, _ := s.New(false, typ)
	r := uint32(pair)
	m := &streamMemory{data: make([]byte, 8)}
	for _, test := range []struct{ p, n uint32 }{{2, 0}, {12, 0}, {4, 2}, {0, 1 << 28}, {0xfffffff8, 3}} {
		b := Buffer{Memory: m, Ptr: test.p, Length: test.n, Align: 4, Size: 4}
		if _, err := s.Transfer(r, typ, false, b); err == nil {
			t.Fatal(test)
		}
	}
	if _, err := s.Transfer(r, TypeID(false, "u8"), false, m.bytes(0, 1)); err == nil {
		t.Fatal("accepted wrong type")
	}
	if _, err := s.Transfer(r, typ, true, m.bytes(0, 1)); err == nil {
		t.Fatal("accepted wrong end")
	}
	unit := TypeID(false, "")
	pair, _ = s.New(false, unit)
	if got, err := s.Transfer(uint32(pair), unit, false, Buffer{Ptr: 0xdeadbeef}); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
}

func TestFutureCompletionWinsCancelAndDrop(t *testing.T) {
	var s Scheduler
	typ := TypeID(true, "u8")
	r, w := newChannel(t, &s, true)
	m := &streamMemory{data: []byte{42, 0}}
	if err := s.Drop(w, typ, true); err == nil {
		t.Fatal("future writer dropped before completion")
	}
	if got, err := s.Transfer(w, typ, true, m.bytes(0, 1)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if got, err := s.Transfer(r, typ, false, m.bytes(1, 1)); err != nil || got != 0 {
		t.Fatal(got, err)
	}
	if err := s.Drop(r, typ, false); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Cancel(w, typ, true); err != nil || got != 0 {
		t.Fatal(got, err)
	}
	if m.data[1] != 42 {
		t.Fatal(m.data)
	}
	if err := s.Drop(w, typ, true); err != nil {
		t.Fatal(err)
	}
}

func TestStreamForwardAndClose(t *testing.T) {
	var s, d Scheduler
	typ := TypeID(false, "u8")
	r1, w1 := newChannel(t, &s, false)
	r2, w2 := newChannel(t, &s, false)
	m := &streamMemory{data: []byte("abc...")}
	if got, err := s.Transfer(w1, typ, true, m.bytes(0, 3)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	moved, err := s.Move(r2, &d, typ)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.Transfer(moved, typ, false, m.bytes(3, 3)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if err = s.Forward(r1, w2, typ); err != nil {
		t.Fatal(err)
	}
	if got := string(m.data); got != "abcabc" {
		t.Fatal(got)
	}
	if got, err := s.Await(t.Context(), w1); err != nil || got != 0x30 {
		t.Fatal(got, err)
	}
	s.closeStreams()
	if got, err := d.Await(t.Context(), moved); err != nil || got != 0x31 {
		t.Fatal(got, err)
	}
}

func transferAndAwait(t *testing.T, s *Scheduler, id uint32, typ PayloadID, write bool, buffer Buffer) (uint32, error) {
	t.Helper()
	n, err := s.Transfer(id, typ, write, buffer)
	if n == copyBlocked && err == nil {
		return s.Await(t.Context(), id)
	}
	return n, err
}

func TestHostStreams(t *testing.T) {
	var s Scheduler
	typ := TypeID(false, "u8")
	ft := TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>")
	m := &streamMemory{data: []byte(".....!!")}
	result := Buffer{Memory: m, Ptr: 5, Size: 2, Align: 1, NonNumeric: true}
	r, f, err := s.ReadViaStream(strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Transfer(f, ft, false, result); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if got, err := transferAndAwait(t, &s, r, typ, false, m.bytes(0, 5)); err != nil || got != 0x50 {
		t.Fatal(got, err)
	}
	if got, err := transferAndAwait(t, &s, r, typ, false, m.bytes(0, 5)); err != nil || got != copyDropped {
		t.Fatal(got, err)
	}
	if got, err := s.Await(t.Context(), f); err != nil || got != 0 {
		t.Fatal(got, err)
	}
	if got := string(m.data); got != "hello\x00\x00" {
		t.Fatal(got)
	}
	r, w := newChannel(t, &s, false)
	if got, err := s.Transfer(w, typ, true, m.bytes(0, 5)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	var out bytes.Buffer
	f, err = s.WriteViaStream(r, &out)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Await(t.Context(), w); err != nil || got != 0x50 {
		t.Fatal(got, err)
	}
	if got := out.String(); got != "hello" {
		t.Fatal(got)
	}
	if err = s.Drop(w, typ, true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Transfer(f, ft, false, result); err != nil || got != 0 {
		t.Fatal(got, err)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 1, errors.New("write failed") }

func TestHostStreamReportsWriteError(t *testing.T) {
	var s Scheduler
	r, w := newChannel(t, &s, false)
	f, err := s.WriteViaStream(r, brokenWriter{})
	if err != nil {
		t.Fatal(err)
	}
	m := &streamMemory{data: []byte("abc")}
	if got, err := transferAndAwait(t, &s, w, TypeID(false, "u8"), true, m.bytes(0, 3)); err != nil || got != 0x11 {
		t.Fatal(got, err)
	}
	b := Buffer{Memory: m, Ptr: 1, Size: 2, Align: 1, NonNumeric: true}
	if got, err := s.Transfer(f, TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>"), false, b); err != nil || got != 0 {
		t.Fatal(got, err)
	}
	if m.data[1] != 1 || m.data[2] != 0 {
		t.Fatal(m.data)
	}
}

type bodyBuffer struct {
	bytes.Buffer
	closed int
}

func (b *bodyBuffer) Close() error {
	b.closed++
	return nil
}

func TestHTTPStreamCloses(t *testing.T) {
	var s Scheduler
	typ := TypeID(false, "u8")
	ft := TypeID(true, "result<option<own<fields>>,error-code>")
	body := &bodyBuffer{}
	body.WriteString("abcd")
	r, f, err := s.ReadHTTPBody(body, ft)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Drop(r, typ, false); err != nil {
		t.Fatal(err)
	}
	if body.closed != 1 {
		t.Fatal(body.closed)
	}
	m := &streamMemory{data: bytes.Repeat([]byte{0xff}, 40)}
	result := Buffer{Memory: m, Size: 40, Align: 8, NonNumeric: true}
	if got, err := s.Transfer(f, ft, false, result); err != nil || got != 0 {
		t.Fatal(got, err)
	}
	if !bytes.Equal(m.data, make([]byte, 40)) {
		t.Fatalf("trailer result = %x", m.data)
	}
	var out bodyBuffer
	r, w := newChannel(t, &s, false)
	ft = TypeID(true, "result<_,error-code>")
	f, err = s.WriteHTTPBody(r, &out, ft)
	if err != nil {
		t.Fatal(err)
	}
	copy(m.data, "test")
	if got, err := s.Transfer(w, typ, true, m.bytes(0, 4)); err != nil || got != 0x40 {
		t.Fatal(got, err)
	}
	if out.closed != 0 {
		t.Fatal("writer closed too early")
	}
	if got, err := s.Transfer(f, ft, false, result); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if err = s.Drop(w, typ, true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Await(t.Context(), f); err != nil || got != 0 {
		t.Fatal(got, err)
	}
	s.Close()
	if out.closed != 1 || out.String() != "test" || body.closed != 1 {
		t.Fatal(out.closed, out.String(), body.closed)
	}
}

func TestStreamForwardHostRelay(t *testing.T) {
	var s Scheduler
	m := &streamMemory{data: make([]byte, 4)}
	r, rf, err := s.ReadViaStream(strings.NewReader("abc"))
	if err != nil {
		t.Fatal(err)
	}
	r2, w := newChannel(t, &s, false)
	var out bytes.Buffer
	wf, err := s.WriteViaStream(r2, &out)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Forward(r, w, TypeID(false, "u8")); err != nil {
		t.Fatal(err)
	}
	for i, f := range []uint32{rf, wf} {
		result := Buffer{Memory: m, Size: 2, Align: 1, Ptr: uint32(i * 2), NonNumeric: true}
		if got, err := transferAndAwait(t, &s, f, TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>"), false, result); err != nil || got != 0 {
			t.Fatal(got, err)
		}
	}
	if got := out.String(); got != "abc" {
		t.Fatal(got)
	}
}

func TestHostFutureMoveAndForward(t *testing.T) {
	var s, d Scheduler
	typ := TypeID(true, "u8")
	result := []byte{42}
	r, err := s.NewFuture(typ, result)
	if err != nil {
		t.Fatal(err)
	}
	result[0] = 10
	set := s.NewSet()
	if err = s.Join(r, set); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckStream(r, typ, true, false); err == nil {
		t.Fatal("sync transfer of joined future allowed")
	}
	if err = s.CheckStream(r, typ, true, true); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckLift(r, typ); err == nil {
		t.Fatal("lifted a joined future")
	}
	if err = s.Join(r, 0); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckLift(r, typ); err != nil {
		t.Fatal(err)
	}
	newID, err := s.Move(r, &d, typ)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CheckLift(r, typ); err == nil {
		t.Fatal("old owner retained future")
	}
	r2, w2 := newChannel(t, &d, true)
	m := &streamMemory{data: make([]byte, 1)}
	if got, err := d.Transfer(r2, typ, false, m.bytes(0, 1)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if err = d.Forward(newID, w2, typ); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Await(t.Context(), r2); err != nil || got != 0 {
		t.Fatal(got, err)
	}
	if m.data[0] != 42 {
		t.Fatal(m.data)
	}
	if err = d.CheckLift(r2, typ); err == nil {
		t.Fatal("lifted done future")
	}
}

func TestChannelUsesElementTransferAcrossInstances(t *testing.T) {
	var s, d Scheduler
	typ := TypeID(false, "string")
	pair, err := s.New(false, typ)
	if err != nil {
		t.Fatal(err)
	}
	w := uint32(pair >> 32)
	r, err := s.Move(uint32(pair), &d, typ)
	if err != nil {
		t.Fatal(err)
	}
	src := &streamMemory{data: make([]byte, 32)}
	dst := &streamMemory{data: make([]byte, 32)}
	calls := 0
	buf := Buffer{Memory: src, Length: 3, Size: 8, Align: 4, NonNumeric: true, Transfer: func(target Buffer, from, to, n uint32) error {
		if target.Memory != dst || from != uint32(calls) || to != 0 || n != 1 {
			t.Fatalf("bad element offset %d %d %d", from, to, n)
		}
		calls++
		return nil
	}}
	if got, err := s.Transfer(w, typ, true, buf); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	for range 2 {
		read := Buffer{Memory: dst, Length: 1, Size: 8, Align: 4, NonNumeric: true}
		if got, err := d.Transfer(r, typ, false, read); err != nil || got != 0x10 {
			t.Fatal(got, err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	if got, err := s.Cancel(w, typ, true); err != nil || got != 0x22 {
		t.Fatal(got, err)
	}
}

func TestSchedulerParkedReadAndClose(t *testing.T) {
	var s Scheduler
	r, _ := newChannel(t, &s, false)
	typ := TypeID(false, "u8")
	mem := &streamMemory{data: []byte{0}}
	if got, err := s.Transfer(r, typ, false, mem.bytes(0, 1)); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	var unwound bool
	code, err := s.Lower(t.Context(), func(ctx context.Context) error {
		defer func() { unwound = true }()
		_, err := s.Await(ctx, r)
		return err
	})
	if err != nil || code&15 != started || unwound {
		t.Fatal(code, err, unwound)
	}
	if _, err = s.Cancel(r, typ, false); err == nil {
		t.Fatal("cancelled a synchronously awaited read")
	}
	if err = s.Join(r, s.NewSet()); err == nil {
		t.Fatal("joined a synchronously awaited read")
	}
	s.Close()
	if !unwound || len(s.ends) != 0 {
		t.Fatal(unwound, len(s.ends))
	}
	s.Close()
}

func TestSchedulerCancelSuspendedHost(t *testing.T) {
	var s Scheduler
	// Lower must supply the owner even when no scheduler is in the parent context.
	ctx := t.Context()
	code, err := s.Lower(ctx, func(ctx context.Context) error {
		if FromContext(ctx) != &s {
			return errors.New("wrong owning scheduler")
		}
		return WaitFor(ctx, time.Hour)
	})
	if err != nil || code&15 != started {
		t.Fatal(code, err)
	}
	handle := code >> 4
	if err = s.DropSubtask(handle); err == nil {
		t.Fatal("dropped unfinished subtask")
	}
	if status, err := s.CancelSubtask(ctx, handle, false); err != nil || status != cancelledBeforeReturn {
		t.Fatal(status, err)
	}
	if err = s.DropSubtask(handle); err != nil {
		t.Fatal(err)
	}
	// Reusing the slot must not deliver the old subtask event.
	r, _ := newChannel(t, &s, false)
	if r != handle {
		t.Fatalf("stream got handle %d, want released subtask slot %d", r, handle)
	}
	set := s.NewSet()
	if err = s.Join(r, set); err != nil {
		t.Fatal(err)
	}
	checkStreamEvent(t, &s, set, Event{})
	if err = s.Join(r, 0); err != nil {
		t.Fatal(err)
	}
	if err = s.DropSet(set); err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestHostFutureCancelledReadAndDeferredCompletion(t *testing.T) {
	var s, d Scheduler
	typ := TypeID(false, "u8")
	ft := TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>")
	r, w := newChannel(t, &s, false)
	var out bytes.Buffer
	f, err := s.WriteViaStream(r, &out)
	if err != nil {
		t.Fatal(err)
	}
	m := &streamMemory{data: []byte("....")}
	result := Buffer{Memory: m, Size: 2, Align: 1, NonNumeric: true}
	if got, err := s.Transfer(f, ft, false, result); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if got, err := s.Cancel(f, ft, false); err != nil || got != copyCancelled {
		t.Fatal(got, err)
	}
	moved, err := s.Move(f, &d, ft)
	if err != nil {
		t.Fatal(err)
	}
	result.Ptr = 2
	if got, err := d.Transfer(moved, ft, false, result); err != nil || got != copyBlocked {
		t.Fatal(got, err)
	}
	if err = s.Drop(w, typ, true); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Await(t.Context(), moved); err != nil || got != 0 {
		t.Fatal(got, err)
	}
	if got := string(m.data); got != "..\x00\x00" {
		t.Fatal(got)
	}
}

func TestDroppingCompletionFutureStillClosesHTTPBody(t *testing.T) {
	var s Scheduler
	ft := TypeID(true, "result<option<own<fields>>,error-code>")
	body := &bodyBuffer{}
	_, f, err := s.ReadHTTPBody(body, ft)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Drop(f, ft, false); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s.Close()
	if body.closed != 1 {
		t.Fatal(body.closed)
	}
}

func TestHostStreamCancelAndRetry(t *testing.T) {
	var s Scheduler
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ctx = s.AsyncContext(ctx)
	defer s.EndSync(ctx)
	src, w := io.Pipe()
	defer src.Close()
	defer w.Close()
	r, _, err := s.ReadViaStream(src)
	if err != nil {
		t.Fatal(err)
	}
	typ := TypeID(false, "u8")
	m := &streamMemory{data: []byte(".....")}
	if n, err := s.Transfer(r, typ, false, m.bytes(0, 3)); n != copyBlocked || err != nil {
		t.Fatal(n, err)
	}
	// A timer must be able to run even while the read is blocked.
	timer, err := s.Lower(ctx, func(ctx context.Context) error { return WaitFor(ctx, time.Millisecond) })
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.Await(ctx, timer>>4); err != nil || n != returned {
		t.Fatal(n, err)
	}
	if n, err := s.Cancel(r, typ, false); err != nil || n != copyCancelled {
		t.Fatal(n, err)
	}
	if n, err := s.Transfer(r, typ, false, m.bytes(3, 2)); n != copyBlocked || err != nil {
		t.Fatal(n, err)
	}
	old := m.data
	m.data = bytes.Clone(old)
	go func() { _, _ = w.Write([]byte("abc")) }()
	if n, err := s.Await(ctx, r); n != 0x20 || err != nil {
		t.Fatal(n, err)
	}
	if string(old) != "....." || string(m.data) != "...ab" {
		t.Fatal(string(old), string(m.data))
	}
	if n, err := transferAndAwait(t, &s, r, typ, false, m.bytes(2, 1)); n != 0x10 || err != nil || string(m.data) != "..cab" {
		t.Fatal(n, err, string(m.data))
	}
}

func TestHostStreamPendingWriteOwnsBytes(t *testing.T) {
	var s Scheduler
	defer s.Close()
	r, w := newChannel(t, &s, false)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	if _, err := s.WriteViaStream(r, writer); err != nil {
		t.Fatal(err)
	}
	m := &streamMemory{data: []byte("hello")}
	typ := TypeID(false, "u8")
	if n, err := s.Transfer(w, typ, true, m.bytes(0, 5)); n != copyBlocked || err != nil {
		t.Fatal(n, err)
	}
	clear(m.data)
	if n, err := s.Cancel(w, typ, true); err != nil || n != copyBlocked {
		t.Fatal(n, err)
	}
	var data [5]byte
	if _, err := io.ReadFull(reader, data[:]); err != nil || string(data[:]) != "hello" {
		t.Fatal(data, err)
	}
	if n, err := s.Await(t.Context(), w); n != 0x50 || err != nil {
		t.Fatal(n, err)
	}
}

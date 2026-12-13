package wasi

import (
	"testing"

	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wazero/api"
)

const pr46CopyBlocked = 0xffffffff

type pr46Memory struct {
	api.Memory
	data []byte
}

func (m *pr46Memory) Read(p, n uint32) ([]byte, bool) {
	if uint64(p)+uint64(n) > uint64(len(m.data)) {
		return nil, false
	}
	return m.data[p : p+n], true
}

func (m *pr46Memory) bytes(p, n uint32) async.Buffer {
	return async.Buffer{Memory: m, Ptr: p, Length: n, Size: 1, Align: 1}
}

func (m *pr46Memory) errorCodeResult(p uint32) async.Buffer {
	return async.Buffer{Memory: m, Ptr: p, Size: 40, Align: 8, NonNumeric: true}
}

func newPR46Upload(t *testing.T, s *async.Scheduler) (req *p3Request, writable, transmitted uint32) {
	t.Helper()
	pair, err := s.New(false, async.TypeID(false, "u8"))
	if err != nil {
		t.Fatal(err)
	}
	req = &p3Request{}
	transmitted, err = s.WriteHTTPBody(uint32(pair), &req.body, async.TypeID(true, "result<_,error-code>"))
	if err != nil {
		t.Fatal(err)
	}
	return req, uint32(pair >> 32), transmitted
}

// wasi:http/types@0.3.0 request.new: "The returned future resolves to result of transmission of this request."
func TestPreview3RequestTransmissionFutureStaysPendingUntilSent(t *testing.T) {
	var s async.Scheduler
	defer s.Close()
	u8 := async.TypeID(false, "u8")
	req, w, transmitted := newPR46Upload(t, &s)
	m := &pr46Memory{data: make([]byte, 64)}
	copy(m.data, "body")
	if got, err := s.Transfer(w, u8, true, m.bytes(0, 4)); err != nil || got != 0x40 {
		t.Fatalf("body write: %#x, %v", got, err)
	}
	if err := s.Drop(w, u8, true); err != nil {
		t.Fatal(err)
	}
	if !req.body.closed || req.body.data.String() != "body" {
		t.Fatalf("staged body %q, closed=%t", req.body.data.String(), req.body.closed)
	}
	got, err := s.Transfer(transmitted, async.TypeID(true, "result<_,error-code>"), false, m.errorCodeResult(8))
	if err != nil {
		t.Fatal(err)
	}
	if got != pr46CopyBlocked {
		t.Fatalf("transmission future resolved with result tag %d before client.send ran", m.data[8])
	}
}

func TestPreview3UploadOverflowFutureReportsRequestBodySize(t *testing.T) {
	var s async.Scheduler
	defer s.Close()
	u8 := async.TypeID(false, "u8")
	req, w, transmitted := newPR46Upload(t, &s)
	const size = 8<<20 + 1
	body := &pr46Memory{data: make([]byte, size)}
	if got, err := s.Transfer(w, u8, true, body.bytes(0, size)); err != nil || got != 1 {
		t.Fatalf("oversized body write: %#x, %v", got, err)
	}
	if !req.body.overflow || !req.body.closed {
		t.Fatalf("overflow=%t closed=%t", req.body.overflow, req.body.closed)
	}
	result := &pr46Memory{data: make([]byte, 40)}
	got, err := s.Transfer(transmitted, async.TypeID(true, "result<_,error-code>"), false, result.errorCodeResult(0))
	if err != nil || got != 0 {
		t.Fatalf("read transmission future: %#x, %v", got, err)
	}
	if result.data[0] != 1 {
		t.Fatalf("oversized upload reported success: %x", result.data)
	}
	if code := result.data[8]; code != 17 {
		t.Fatalf("oversized upload reported error-code case %d, want 17 (HTTP-request-body-size)", code)
	}
}

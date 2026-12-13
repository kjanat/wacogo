package host

import (
	"context"
	"testing"

	"github.com/kjanat/wacogo/internal/core"
	"github.com/kjanat/wazero/api"
)

type byteMemory struct {
	api.Memory
	buf [16]byte
}

func (m *byteMemory) Read(p, n uint32) ([]byte, bool) {
	if uint64(p)+uint64(n) > uint64(len(m.buf)) {
		return nil, false
	}
	return m.buf[p : p+n], true
}

func (m *byteMemory) Write(p uint32, b []byte) bool {
	dst, ok := m.Read(p, uint32(len(b)))
	return ok && copy(dst, b) == len(b)
}

func TestCanonicalBytes(t *testing.T) {
	m := &byteMemory{}
	cc := core.NewCallContext(nil, nil, m, func(context.Context, uint32, uint32, uint32, uint32) (uint32, error) { return 8, nil })
	for _, want := range []string{"", "café", "12345678"} {
		if err := LowerBytesAt(t.Context(), cc, 0, []byte(want)); err != nil {
			t.Fatal(err)
		}
		b, err := LiftBytesAt[[]byte](m, 0)
		if err != nil {
			t.Fatal(err)
		}
		s, err := LiftBytesAt[string](m, 0)
		if err != nil {
			t.Fatal(err)
		}
		clear(m.buf[:])
		if s != want || string(b) != want || b == nil {
			t.Fatalf("after clearing guest memory: %q, %q, want %q", s, b, want)
		}
	}
	for _, p := range []uint32{9, 0xfffffffc} {
		if _, err := LiftBytesAt[string](m, p); err == nil {
			t.Errorf("read descriptor at %d", p)
		}
		if err := LowerBytesAt(t.Context(), cc, p, nil); err == nil {
			t.Errorf("wrote descriptor at %d", p)
		}
	}
	if _, err := LiftBytes[[]byte](m, 8, 9); err == nil {
		t.Fatal("read beyond memory")
	}
	if err := LowerBytesAt(t.Context(), cc, 0, make([]byte, 9)); err == nil {
		t.Fatal("wrote beyond memory")
	}
}

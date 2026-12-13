package host

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/kjanat/wazero/api"
)

// LiftBytes copies a canonical string or list<u8> out of guest memory.
func LiftBytes[T string | []byte](m api.Memory, ptr, n uint32) (T, error) {
	var zero T
	b, ok := m.Read(ptr, n)
	if !ok {
		return zero, fmt.Errorf("bad memory read: byte range out of bounds")
	}
	if _, ok := any(zero).(string); ok {
		return T(string(b)), nil
	}
	return T(append([]byte{}, b...)), nil
}

// LiftBytesAt reads a pointer-length pair and copies its payload.
func LiftBytesAt[T string | []byte](m api.Memory, addr uint32) (T, error) {
	var zero T
	pair, ok := m.Read(addr, 8)
	if !ok {
		return zero, fmt.Errorf("bad memory read: byte descriptor")
	}
	return LiftBytes[T](m, binary.LittleEndian.Uint32(pair), binary.LittleEndian.Uint32(pair[4:]))
}

// LowerBytes copies a string or list<u8> into guest memory and fills two flat slots.
func LowerBytes(ctx context.Context, cc *CallContext, stack []uint64, b []byte) error {
	if err := CheckListSize(uint64(len(b)), 1); err != nil {
		return err
	}
	n := uint32(len(b))
	ptr, err := cc.Realloc(ctx, 0, 0, 1, n)
	if err != nil {
		return fmt.Errorf("realloc failed: %w", err)
	}
	if !cc.Memory().Write(ptr, b) {
		return fmt.Errorf("bad memory write: byte range out of bounds")
	}
	stack[0], stack[1] = uint64(ptr), uint64(n)
	return nil
}

// LowerBytesAt writes the pointer-length pair into memory after allocation.
func LowerBytesAt(ctx context.Context, cc *CallContext, addr uint32, b []byte) error {
	var slots [2]uint64
	if err := LowerBytes(ctx, cc, slots[:], b); err != nil {
		return err
	}
	pair, ok := cc.Memory().Read(addr, 8)
	if !ok {
		return fmt.Errorf("bad memory write: byte descriptor")
	}
	binary.LittleEndian.PutUint32(pair, uint32(slots[0]))
	binary.LittleEndian.PutUint32(pair[4:], uint32(slots[1]))
	return nil
}

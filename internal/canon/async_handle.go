package canon

import (
	"context"
	"fmt"

	"github.com/kjanat/wacogo/internal/async"
)

// VisitAsyncHandle lowers a readable end as an i32. In transfers, unlike a
// plain u32, the handle changes owners. This also applies inside lists and
// variants where the enclosing memory cannot be copied verbatim.
func VisitAsyncHandle(visitor TypeVisitor, stream bool, elem Type) {
	switch v := visitor.(type) {
	case *flatToValVisitor:
		id := handleTypeID(stream, elem)
		slot := v.assignSlot()
		v.emit(func(_ context.Context, gcc *gocallContext, _ uint32) (Val, error) {
			return gcc.liftReadable(uint32(gcc.registers[slot]), id, stream, elem)
		})
	case *memToValVisitor:
		id := handleTypeID(stream, elem)
		off := v.assignBytes(4, 4)
		v.emit(func(_ context.Context, gcc *gocallContext, base uint32) (Val, error) {
			h, ok := gcc.callee.Memory.ReadUint32Le(base + off)
			if !ok {
				return nil, fmt.Errorf("out of bounds async handle read")
			}
			return gcc.liftReadable(h, id, stream, elem)
		})
	case *valToFlatVisitor:
		id := handleTypeID(stream, elem)
		slot := v.assignSlot()
		v.emit(func(_ context.Context, gcc *gocallContext, val Val, _ uint32) error {
			h, err := gcc.lowerReadable(val, id, stream, elem)
			if err != nil {
				return err
			}
			gcc.registers[slot] = uint64(h)
			return nil
		})
	case *valToMemVisitor:
		id := handleTypeID(stream, elem)
		off := v.assignBytes(4, 4)
		v.emit(func(_ context.Context, gcc *gocallContext, val Val, base uint32) error {
			if _, ok := gcc.callee.Memory.Read(base+off, 4); !ok {
				return fmt.Errorf("out of bounds async handle write")
			}
			h, err := gcc.lowerReadable(val, id, stream, elem)
			if err != nil {
				return err
			}
			gcc.callee.Memory.WriteUint32Le(base+off, h)
			return nil
		})
	case *flatTransferVisitor:
		id := handleTypeID(stream, elem)
		slot := v.assignSlot()
		v.emit(func(_ context.Context, tc *transferContext, _, _ uint32, _ *allocSource) {
			tc.registers[slot] = uint64(tc.moveReadable(uint32(tc.registers[slot]), id))
		})
	case *memTransferVisitor:
		id := handleTypeID(stream, elem)
		off := v.assignBytes(4, 4)
		v.byteEquivalent = false
		v.emit(func(_ context.Context, tc *transferContext, src, dst uint32, _ *allocSource) {
			h, ok := tc.caller.Memory.ReadUint32Le(src + off)
			if !ok {
				trapf("out of bounds async handle read")
			}
			if !tc.callee.Memory.WriteUint32Le(dst+off, tc.moveReadable(h, id)) {
				trapf("out of bounds async handle write")
			}
		})
	default:
		visitor.VisitU32()
	}
}

func handleTypeID(stream bool, elem Type) async.PayloadID {
	name := ""
	if elem != nil {
		name = elem.(interface{ AsyncElementKind() string }).AsyncElementKind()
	}
	return async.TypeID(!stream, name)
}

func (tc *transferContext) moveReadable(h uint32, id async.PayloadID) uint32 {
	src, dst := tc.caller.Scheduler, tc.callee.Scheduler
	// Host functions create and consume ends on the calling scheduler.
	if src == nil {
		src = dst
	}
	if dst == nil {
		dst = src
	}
	if src == nil {
		trapf("async handle without a scheduler")
	}
	moved, err := src.Move(h, &dst.Scheduler, id)
	mustTransfer(err)
	tc.calleeTouched = true
	return moved
}

// bindAsyncPayload gives a non-scalar stream element the same canonical
// validation, encoding, allocation and handle moves as an indirect argument.
// Only a description of a pending buffer survives suspension. The rendezvous
// code checks both memory ranges before passing the element offsets here.
func bindAsyncPayload(b *async.Buffer, ctx context.Context, side CallSide, payload Type) {
	b.Side = side
	b.Context = ctx
	if !b.NonNumeric {
		return
	}
	base, size := b.Ptr, b.Size
	b.Transfer = func(dst async.Buffer, srcOffset, dstOffset, n uint32) (err error) {
		to := dst.Side.(CallSide)
		tc := &transferContext{caller: transferSideFor(side), callee: transferSideFor(to)}
		defer poisonOnFailure(to.Instance, &err, &tc.calleeTouched)
		defer tc.endTaskOrTrap()
		prev := to.Instance.SuspendLeave()
		defer to.Instance.RestoreLeave(prev)
		mv := newMemTransferVisitor()
		payload.Accept(mv)
		for j := range n {
			if err = ctx.Err(); err != nil {
				return err
			}
			if err = dst.Context.Err(); err != nil {
				return err
			}
			runPhasedTransfer(dst.Context, tc, mv.out, base+(srcOffset+j)*size, dst.Ptr+(dstOffset+j)*size)
		}
		return nil
	}
}

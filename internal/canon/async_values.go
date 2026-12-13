package canon

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/kjanat/wacogo/internal/async"
)

// ValStream and ValFuture share their ownership state across Go copies.
type (
	ValStream struct{ r *readableValue }
	ValFuture struct{ r *readableValue }
)

func (*ValStream) val() {}
func (*ValFuture) val() {}

type readableValue struct {
	end    *async.Readable
	elem   Type
	limits LiftLimits
	values []Val
	closed bool
}

func NewValStream(values ...Val) *ValStream {
	return &ValStream{&readableValue{values: slices.Clone(values)}}
}

func NewValFuture(value Val) *ValFuture {
	return &ValFuture{&readableValue{values: []Val{value}}}
}

// Next reads a single value or returns io.EOF after the writer closes.
func (s *ValStream) Next(ctx context.Context) (Val, error) { return s.r.next(ctx) }

// Await consumes the future on success. A cancelled wait can be retried.
func (f *ValFuture) Await(ctx context.Context) (Val, error) {
	value, err := f.r.next(ctx)
	if err != nil {
		return nil, err
	}
	return value, f.Close()
}

// Close releases this stream. It is safe to call Close more than once.
func (s *ValStream) Close() error { return s.r.close() }

// Close releases this future. It is safe to call Close more than once.
func (f *ValFuture) Close() error { return f.r.close() }

func (r *readableValue) close() error {
	if r == nil || r.closed {
		return nil
	}
	r.closed = true
	r.values = nil
	if r.end != nil {
		end := r.end
		r.end = nil
		return end.Close()
	}
	return nil
}

func (r *readableValue) next(ctx context.Context) (Val, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil || r.closed {
		return nil, io.ErrClosedPipe
	}
	if r.end == nil {
		if len(r.values) == 0 {
			return nil, io.EOF
		}
		v := r.values[0]
		r.values[0] = nil
		r.values = r.values[1:]
		return v, nil
	}
	value, err := r.end.Read(ctx, func(b async.Buffer, index uint32) (any, error) {
		if r.elem == nil {
			return nil, nil
		}
		mv := &memToValVisitor{}
		r.elem.Accept(mv)
		gcc := &gocallContext{callee: transferSideFor(b.Side.(CallSide)), limits: r.limits}
		return r.liftElement(ctx, gcc, mv.out[0], b.Ptr+index*b.Size)
	})
	if err != nil {
		return nil, err
	}
	switch v := value.(type) {
	case nil:
		return nil, nil
	case Val:
		return v, nil
	case byte:
		return ValU8(v), nil
	case []byte:
		// WASI completion futures use an inline, pointer-free ABI value.
		if r.elem == nil && len(v) == 0 {
			return nil, nil
		}
		if r.elem == nil {
			return nil, fmt.Errorf("unexpected future payload")
		}
		layout := layoutFor([]Type{r.elem})
		if uint64(layout.size) != uint64(len(v)) {
			return nil, fmt.Errorf("future value size mismatch")
		}
		gcc := &gocallContext{callee: &transferSide{}, registers: make([]uint64, layout.slots), limits: r.limits}
		layout.run(v, gcc.registers, false)
		fv := &flatToValVisitor{}
		r.elem.Accept(fv)
		return r.liftElement(ctx, gcc, fv.out[0], 0)
	default:
		return nil, fmt.Errorf("unexpected host stream value %T", value)
	}
}

func (r *readableValue) liftElement(ctx context.Context, gcc *gocallContext, step gocallLiftStep, base uint32) (v Val, err error) {
	gcc.lift = liftBudget{limits: r.limits}
	if err = gcc.lift.reserveValues(1); err != nil {
		return nil, err
	}
	if err = gcc.lift.storage(valStorage); err != nil {
		return nil, err
	}
	defer func() {
		var results []Val
		p := recover()
		finishLift(ctx, gcc.owned, gcc.readables, &results, &err, p != nil)
		if p != nil {
			panic(p)
		}
	}()
	defer gcc.endTask(&err)
	return step(ctx, gcc, base)
}

func (gcc *gocallContext) liftReadable(h uint32, id async.PayloadID, stream bool, elem Type) (Val, error) {
	s := gcc.callee.Scheduler
	if gcc.validateOnly {
		// Host preflight has no scheduler. The subsequent transfer checks
		// and moves the actual readable before the host receives its handle.
		if s == nil {
			return nil, nil
		}
		return nil, s.CheckLift(h, id)
	}
	if s == nil {
		return nil, fmt.Errorf("async handle without a scheduler")
	}
	end, err := s.TakeReadable(h, id)
	if err != nil {
		return nil, err
	}
	r := &readableValue{end: end, elem: elem, limits: gcc.limits}
	gcc.readables = append(gcc.readables, r)
	if stream {
		return &ValStream{r}, nil
	}
	return &ValFuture{r}, nil
}

func (gcc *gocallContext) lowerReadable(v Val, id async.PayloadID, stream bool, elem Type) (uint32, error) {
	s := gcc.callee.Scheduler
	if s == nil {
		return 0, fmt.Errorf("async handle without a scheduler")
	}
	var r *readableValue
	if stream {
		value, ok := v.(*ValStream)
		if !ok || value == nil {
			return 0, fmt.Errorf("expected *ValStream, got %T", v)
		}
		r = value.r
	} else {
		value, ok := v.(*ValFuture)
		if !ok || value == nil {
			return 0, fmt.Errorf("expected *ValFuture, got %T", v)
		}
		r = value.r
	}
	if r == nil || r.closed {
		return 0, io.ErrClosedPipe
	}
	if r.end != nil {
		h, err := r.end.Move(&s.Scheduler, id)
		if err == nil {
			r.closed = true
			r.end = nil
		}
		return h, err
	}
	if id == async.TypeID(false, "u8") {
		raw := make([]byte, len(r.values))
		for i, v := range r.values {
			b, ok := v.(ValU8)
			if !ok {
				return 0, fmt.Errorf("expected ValU8, got %T", v)
			}
			raw[i] = byte(b)
		}
		r.closed = true
		r.values = nil
		return s.FromReader(bytes.NewReader(raw)), nil
	}
	var lower gocallLowerStep
	if elem != nil {
		mv := &valToMemVisitor{}
		elem.Accept(mv)
		lower = mv.out[0]
	}
	values := r.values
	r.values = nil
	r.closed = true
	return s.FromValues(id, func(dst *async.Buffer, index uint32) (any, error) {
		if len(values) == 0 {
			return nil, io.EOF
		}
		value := values[0]
		if lower == nil && value != nil {
			return nil, fmt.Errorf("unexpected value for empty async payload")
		}
		if lower != nil && dst != nil {
			if err := lowerElement(dst, index, value, lower); err != nil {
				return nil, err
			}
		}
		values[0] = nil
		values = values[1:]
		return value, nil
	}), nil
}

func lowerElement(dst *async.Buffer, index uint32, value Val, lower gocallLowerStep) (err error) {
	side := dst.Side.(CallSide)
	gcc := &gocallContext{callee: transferSideFor(side)}
	defer gcc.endTask(&err)
	prev := side.Instance.SuspendLeave()
	defer side.Instance.RestoreLeave(prev)
	return lower(dst.Context, gcc, value, dst.Ptr+index*dst.Size)
}

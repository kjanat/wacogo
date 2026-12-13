package canon

import (
	"context"
	"fmt"
	"strings"

	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/wasmparser"
	"github.com/kjanat/wazero/api"
)

// AsyncState is allocated only for components using concurrency features.
// A compiled component contains no mutable task or waitable state.
type AsyncState struct{ async.Scheduler }

func (s *AsyncState) Builtin(op wasmparser.CanonBuiltin, side CallSide, payload Type) (api.GoModuleFunction, error) {
	kind, action, _ := strings.Cut(op.Kind, ".")
	channel := kind == "future" || kind == "stream"
	future := kind == "future"
	var buffer async.Buffer
	var element string
	nargs := 0
	if payload != nil {
		if channel {
			desc, ok := payload.(interface{ AsyncElementKind() string })
			if !ok {
				return nil, fmt.Errorf("cannot determine channel element type")
			}
			element = desc.AsyncElementKind()
			v := &memToValVisitor{}
			payload.Accept(v)
			buffer.Align = max(v.maxAlign, 1)
			buffer.Size = alignUp(v.byteOff, buffer.Align)
			switch element {
			case "s8", "u8", "s16", "u16", "s32", "u32", "s64", "u64", "f32", "f64":
			default:
				buffer.NonNumeric = true
			}
		} else {
			nargs = int(flatCountForType(payload))
			if nargs > 16 {
				nargs = 1
			}
		}
	}
	side.Scheduler = s
	buffer.Memory = side.Memory
	id := async.TypeID(future, element)
	return api.GoModuleFunc(func(ctx context.Context, _ api.Module, stack []uint64) {
		if kind != "context" && kind != "backpressure" && !side.Instance.CanLeave() {
			trapf("cannot leave component instance")
		}
		var err error
		var ret uint32
		if channel {
			h := uint32(stack[0])
			if action != "new" {
				if err = s.CheckStream(h, id, future, op.Async || strings.HasPrefix(action, "drop-") || action == "forward"); err != nil {
					panic(err)
				}
			}
			switch action {
			case "new":
				stack[0], err = s.New(future, id)
			case "read", "write":
				b := buffer
				b.Ptr = uint32(stack[1])
				b.Length = 1
				if !future {
					b.Length = uint32(stack[2])
				}
				bindAsyncPayload(&b, ctx, side, payload)
				ret, err = s.Transfer(h, id, action == "write", b)
				if err == nil && !op.Async && ret == ^uint32(0) {
					ret, err = s.Await(ctx, h)
				}
				stack[0] = uint64(ret)
			case "cancel-read", "cancel-write":
				ret, err = s.Cancel(h, id, action == "cancel-write")
				if err == nil && !op.Async && ret == ^uint32(0) {
					ret, err = s.Await(ctx, h)
				}
				stack[0] = uint64(ret)
			case "drop-readable", "drop-writable":
				err = s.Drop(h, id, action == "drop-writable")
			case "forward":
				err = s.Forward(h, uint32(stack[1]), id)
			default:
				trapf("unsupported canonical operation %s", op.Kind)
			}
		} else {
			switch op.Kind {
			case "task.return":
				err = s.Return(withReturnSide(ctx, side, payload), stack[:nargs])
			case "task.cancel":
				err = s.CancelTask(ctx)
			case "context.set":
				v := uint32(stack[0])
				_, err = s.Context(ctx, op.Index, &v)
			case "context.get":
				ret, err = s.Context(ctx, op.Index, nil)
				stack[0] = uint64(ret)
			case "backpressure.inc", "backpressure.dec":
				err = s.Backpressure(action == "inc")
			case "waitable-set.new":
				stack[0] = uint64(s.NewSet())
			case "waitable-set.drop":
				err = s.DropSet(uint32(stack[0]))
			case "waitable.join":
				err = s.Join(uint32(stack[0]), uint32(stack[1]))
			case "waitable-set.wait", "waitable-set.poll":
				ptr := uint32(stack[1])
				var e async.Event
				e, err = s.Wait(ctx, uint32(stack[0]), action == "poll")
				if err == nil {
					if ptr%4 != 0 {
						trapf("event pointer not aligned")
					}
					if _, ok := side.Memory.Read(ptr, 8); !ok {
						trapf("event pointer out of bounds of memory")
					}
					side.Memory.WriteUint32Le(ptr, e.Index)
					side.Memory.WriteUint32Le(ptr+4, e.Payload)
					stack[0] = uint64(e.Code)
				}
			case "subtask.cancel":
				ret, err = s.CancelSubtask(ctx, uint32(stack[0]), op.Async)
				stack[0] = uint64(ret)
			case "subtask.drop":
				err = s.DropSubtask(uint32(stack[0]))
			case "thread.index":
				ret, err = s.ThreadIndex(ctx)
				stack[0] = uint64(ret)
			case "thread.resume-later", "thread.suspend-then-resume", "thread.yield-then-resume", "thread.suspend-then-promote", "thread.yield-then-promote":
				err = s.Switch(ctx, op.Kind, uint32(stack[0]))
				stack[0] = 0
			case "thread.suspend":
				err = s.Switch(ctx, op.Kind, 0)
				stack[0] = 0
			case "thread.yield":
				err = s.Yield(ctx)
				stack[0] = 0
			default:
				trapf("unsupported canonical operation %s", op.Kind)
			}
		}
		if err != nil {
			panic(err)
		}
	}), nil
}

package canon

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wazero/api"
)

// Only Call is used by a stackless lift. The host mock can deliberately
// mutate linear memory after task.return, before the entry point exits.
type asyncEntry struct {
	api.Function
	run func(context.Context, []uint64) ([]uint64, error)
}

func (f asyncEntry) Call(ctx context.Context, args ...uint64) ([]uint64, error) {
	return f.run(ctx, args)
}

func TestAsyncLiftCopiesAtReturn(t *testing.T) {
	state := &AsyncState{}
	mem := setupMem(t, 64)
	side := CallSide{Instance: &testInstance{}, Scheduler: state, Memory: mem}
	result := testStringType{}
	entry := asyncEntry{run: func(ctx context.Context, args []uint64) ([]uint64, error) {
		mem.WriteString(4, "answer")
		err := state.Return(withReturnSide(ctx, side, result), []uint64{4, 6})
		mem.WriteString(4, "poison")
		return nil, err
	}}
	cb := NewCallBinding(nil, []Type{result}, Callee{CallSide: side, Async: true, CoreFunc: entry})
	got, err := cb.Call(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ValString("answer") {
		t.Fatalf("lifted %v", got)
	}
	var raw string
	err = cb.CallRaw(t.Context(), func([]uint64) error { return nil }, func(out []uint64) error {
		b, _ := mem.Read(uint32(out[0]), uint32(out[1]))
		raw = string(b)
		return nil
	})
	if err != nil || raw != "answer" {
		t.Fatalf("raw result %q, err=%v", raw, err)
	}
}

func TestAsyncLiftChecksReturn(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"wrong-memory", "options differ"}, {"wrong-type", "type mismatch"}, {"missing-register", "registers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &AsyncState{}
			side := CallSide{Instance: &testInstance{}, Scheduler: state}
			returnSide := side
			var result Type = testU32Type{}
			values := []uint64{42}
			switch tc.name {
			case "wrong-memory":
				returnSide.Memory = setupMem(t, 64)
			case "wrong-type":
				result = testU8Type{}
			case "missing-register":
				values = nil
			}
			entry := asyncEntry{run: func(ctx context.Context, _ []uint64) ([]uint64, error) {
				return nil, state.Return(withReturnSide(ctx, returnSide, result), values)
			}}
			cb := NewCallBinding(nil, []Type{testU32Type{}}, Callee{CallSide: side, Async: true, CoreFunc: entry})
			_, err := cb.Call(t.Context(), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
}

func TestAsyncLowerIndirectArguments(t *testing.T) {
	mem := setupMem(t, 128)
	state := &AsyncState{}
	caller := CallSide{Async: true, Instance: &testInstance{}, Memory: mem, Scheduler: state}
	params := make([]Type, 5)
	for i := range params {
		params[i] = testU32Type{}
		mem.WriteUint32Le(8+uint32(i)*4, uint32(i+1))
	}
	callee := Callee{Instance: &testInstance{}, Direct: func(ctx context.Context, regs []uint64) {
		if !slices.Equal(regs, []uint64{1, 2, 3, 4, 5}) {
			panic("unexpected core parameters")
		}
		regs[0] = 42
	}}
	a, err := buildAsyncAdapter(caller, callee, params, []Type{testU32Type{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Params) != 2 || len(a.Results) != 1 {
		t.Fatalf("wrong ABI %v -> %v", a.Params, a.Results)
	}
	stack := []uint64{8, 48}
	a.Func.Call(t.Context(), nil, stack)
	got, _ := mem.ReadUint32Le(48)
	if stack[0] != 2 || got != 42 {
		t.Fatalf("status %d value %d", stack[0], got)
	}
}

func TestAsyncStreamTranscodesString(t *testing.T) {
	src, dst := setupMem(t, 128), setupMem(t, 128)
	src.WriteString(32, "é")
	src.WriteUint32Le(4, 32)
	src.WriteUint32Le(8, 2)
	w := async.Buffer{Ptr: 4, Size: 8, Length: 1, Memory: src, NonNumeric: true}
	r := async.Buffer{Ptr: 8, Size: 8, Length: 1, Memory: dst, NonNumeric: true}
	bindAsyncPayload(&w, t.Context(), CallSide{Instance: &testInstance{}, Memory: src}, testStringType{})
	bindAsyncPayload(&r, t.Context(), CallSide{Instance: &testInstance{}, Memory: dst, StringEncoding: EncUTF16, GoRealloc: func(context.Context, uint32, uint32, uint32, uint32) (uint32, error) { return 64, nil }}, testStringType{})
	if err := w.Transfer(r, 0, 0, 1); err != nil {
		t.Fatal(err)
	}
	p, _ := dst.ReadUint32Le(8)
	n, _ := dst.ReadUint32Le(12)
	u, _ := dst.ReadUint16Le(p)
	if p != 64 || n != 1 || u != 'é' {
		t.Fatalf("copied string ptr=%d len=%d unit=%d", p, n, u)
	}
}

func TestQueuedAsyncLowerOwnsItsRegisters(t *testing.T) {
	ctx := t.Context()
	parent, child := &AsyncState{}, &AsyncState{}
	defer parent.Close()
	defer child.Close()
	if err := child.Backpressure(true); err != nil {
		t.Fatal(err)
	}
	mem := setupMem(t, 128)
	caller := CallSide{Instance: &testInstance{}, Scheduler: parent, Async: true, Memory: mem}
	result := testU32Type{}
	side := CallSide{Instance: &testInstance{}, Scheduler: child}
	entry := asyncEntry{run: func(ctx context.Context, args []uint64) ([]uint64, error) {
		return nil, child.Return(withReturnSide(ctx, side, result), []uint64{args[0] + 1})
	}}
	a, err := buildAsyncAdapter(caller, Callee{CallSide: side, Async: true, AsyncType: true, CoreFunc: entry}, []Type{testU32Type{}}, []Type{result})
	if err != nil {
		t.Fatal(err)
	}
	stack := []uint64{41, 12}
	a.Func.Call(ctx, nil, stack)
	h := uint32(stack[0]) >> 4
	if h == 0 || stack[0]&15 != 0 {
		t.Fatalf("expected STARTING, got %#x", stack[0])
	}
	// The lowered core call has already returned. Both the argument and
	// destination address must survive reuse of the caller's stack.
	stack[0], stack[1] = 0, 20
	if err := child.Backpressure(false); err != nil {
		t.Fatal(err)
	}
	status, err := parent.Await(ctx, h)
	if err != nil || status != 2 {
		t.Fatalf("status=%d, err=%v", status, err)
	}
	if err := parent.DropSubtask(h); err != nil {
		t.Fatal(err)
	}
	if got, _ := mem.ReadUint32Le(12); got != 42 {
		t.Fatalf("result %d, want 42", got)
	}
	if got, _ := mem.ReadUint32Le(20); got != 0 {
		t.Fatalf("result at overwritten pointer %d, want 0", got)
	}
}

type asyncVariantType struct{}

func (asyncVariantType) Accept(v TypeVisitor) {
	v.VisitVariant([]VariantCase{{Name: "no-value"}, {Name: "text", Payload: testStringType{}}})
}

func TestAsyncRegisterLayoutUsesActiveVariant(t *testing.T) {
	layout := layoutFor([]Type{testU8Type{}, asyncVariantType{}, testU32Type{}})
	mem := setupMem(t, 128)
	if layout.slots != 5 || layout.size != 20 || layout.align != 4 {
		t.Fatalf("unexpected layout %+v", layout)
	}
	for _, regs := range [][]uint64{{1, 1, 16, 6, 42}, {1, 0, 0, 0, 84}} {
		layout.access(mem, 8, regs, true)
		got := make([]uint64, len(regs))
		layout.access(mem, 8, got, false)
		if !slices.Equal(regs, got) {
			t.Fatalf("registers %v, want %v", got, regs)
		}
	}
}

func TestAsyncAdapterReallocUsesCalleeTask(t *testing.T) {
	parent, child := &AsyncState{}, &AsyncState{}
	defer parent.Close()
	defer child.Close()
	ctx := parent.SyncContext(t.Context())
	defer parent.EndSync(ctx)
	caller := CallSide{Instance: &testInstance{}, Scheduler: parent, Memory: setupMem(t, 64)}
	caller.Memory.WriteString(4, "hello")
	side := CallSide{Instance: &testInstance{}, Scheduler: child, Memory: setupMem(t, 64)}
	side.GoRealloc = func(ctx context.Context, _, _, _, size uint32) (uint32, error) {
		_, err := child.Context(ctx, 0, &size)
		return 8, err
	}
	var length uint32
	entry := asyncEntry{run: func(ctx context.Context, _ []uint64) ([]uint64, error) {
		var err error
		length, err = child.Context(ctx, 0, nil)
		if err != nil {
			return nil, err
		}
		return nil, child.Return(withReturnSide(ctx, side, nil), nil)
	}}
	a, err := buildAsyncAdapter(caller, Callee{CallSide: side, Async: true, CoreFunc: entry}, []Type{testStringType{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Func.Call(ctx, nil, []uint64{4, 5})
	if length != 5 {
		t.Fatalf("allocator stored length %d, want 5", length)
	}
	if v, err := parent.Context(ctx, 0, nil); err != nil || v != 0 {
		t.Fatalf("caller context changed: %d, %v", v, err)
	}
}

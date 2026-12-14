package core

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/internal/canon"
)

// A task that yields once and returns the input + 1 via the callback. Its
// context must persist across the yield and be fresh for each new invocation.
const asyncIncrement = `(component
    (canon task.return (result u32) (core func $done))
    (canon context.get i32 0 (core func $get))
    (canon context.set i32 0 (core func $set))
    (core module $m
        (import "" "done" (func $done (param i32)))
        (import "" "get" (func $get (result i32)))
        (import "" "set" (func $set (param i32)))
        (func (export "start") (param i32) (result i32)
            (if (call $get) (then unreachable))
            (call $set (local.get 0))
            (i32.const 1))
        (func (export "resume") (param i32 i32 i32) (result i32)
            (call $done (i32.add (call $get) (i32.const 1)))
            (i32.const 0)))
    (core instance $i (instantiate $m (with "" (instance
        (export "done" (func $done))
        (export "get" (func $get))
        (export "set" (func $set))))))
    (func (export "inc") async (param "x" u32) (result u32)
        (canon lift (core func $i "start") async (callback (core func $i "resume")))))`

func TestAsyncCallbackLift(t *testing.T) {
	ctx := t.Context()
	wasm := buildComponentBytes(t, asyncIncrement)
	syncEngine := NewEngine(ctx)
	defer syncEngine.Close(ctx)
	if _, err := syncEngine.LoadComponent(ctx, bytes.NewReader(wasm)); err == nil {
		t.Fatal("async component loaded without opt-in")
	}
	engine := NewEngine(ctx, WithAsync())
	defer engine.Close(ctx)
	c, err := engine.LoadComponent(ctx, bytes.NewReader(wasm))
	if err != nil {
		t.Fatal(err)
	}
	first, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first.async == nil || first.async == second.async {
		t.Fatal("expected independent async states")
	}
	for i, inst := range []*ComponentInstance{first, second, first} {
		fn := inst.ExportedFunc("inc")
		if !fn.Type().Async || !fn.AsyncLift() {
			t.Fatal("missing async function type")
		}
		arg := ValU32(i + 40)
		got, err := fn.Call(ctx, arg)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != arg+1 {
			t.Fatalf("inc(%d) = %v", arg, got)
		}
	}
}

// A drop after task.return must not retroactively satisfy the borrow check.
// Use an imported resource so lowering actually creates a borrow handle.
func TestAsyncBorrowAtTaskReturn(t *testing.T) {
	ctx := t.Context()
	engine := NewEngine(ctx, WithAsync())
	defer engine.Close(ctx)
	load := func(wat string) *Component {
		t.Helper()
		c, err := engine.LoadComponent(ctx, bytes.NewReader(buildComponentBytes(t, wat)))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	source, err := load(`(component (type $r (resource (rep i32))) (export "r" (type $r)))`).Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close(ctx)
	rt := source.ExportedType("r").(*TypeResource)
	guest := load(`(component
  (import "r" (type $r (sub resource)))
  (canon task.return (core func $done))
  (core func $drop (canon resource.drop $r))
  (core module $m
    (import "" "done" (func $done))
    (import "" "drop" (func $drop (param i32)))
    (func (export "late") (param i32)
      (call $done)
      (call $drop (local.get 0)))
    (func (export "early") (param i32)
      (call $drop (local.get 0))
      (call $done)))
  (core instance $i (instantiate $m (with "" (instance
    (export "done" (func $done))
    (export "drop" (func $drop))))))
  (func (export "late") async (param "handle" (borrow $r)) (canon lift (core func $i "late") async))
  (func (export "early") async (param "handle" (borrow $r)) (canon lift (core func $i "early") async)))`)
	for _, mode := range []string{"Call", "CallRaw"} {
		t.Run(mode, func(t *testing.T) {
			inst, err := guest.Instantiate(ctx, WithResourceTypeImport("r", source, "r"))
			if err != nil {
				t.Fatal(err)
			}
			defer inst.Close(ctx)
			for _, name := range []string{"early", "late"} {
				fn := inst.ExportedFunc(name)
				if mode == "Call" {
					h := new(canon.ValOwnHandle)
					h.IssueOwn(resourceType{rt}, 42)
					_, err = fn.Call(ctx, h)
					if dropErr := h.Drop(ctx); dropErr != nil {
						t.Fatal(dropErr)
					}
				} else {
					h := source.resources.IssueOwn(rt, 42)
					var releasedArgs, releasedResults int
					err = fn.CallRaw(ctx, source, func(_, dst *CallContext, stack []uint64) error {
						dst.Task().AddRelease(func() { releasedArgs++ })
						b, err := h.LendTo(dst.TransferTarget(), dst.Task())
						if err != nil {
							return err
						}
						stack[0] = uint64(b.HandleID())
						return nil
					}, func(_, dst *CallContext, _ []uint64) error {
						if name == "late" || releasedArgs != 1 {
							t.Errorf("published results for %s drop after %d argument releases", name, releasedArgs)
						}
						dst.Task().AddRelease(func() { releasedResults++ })
						return nil
					})
					if dropErr := h.Drop(ctx); dropErr != nil {
						t.Fatal(dropErr)
					}
					if releasedArgs != 1 || name == "early" && releasedResults != 1 {
						t.Errorf("%s drop: argument releases = %d, result releases = %d", name, releasedArgs, releasedResults)
					}
				}
				if name == "early" && err != nil {
					t.Fatal(err)
				}
				if name == "late" && (err == nil || !strings.Contains(err.Error(), "outstanding borrows") || inst.Poisoned() == nil) {
					t.Fatalf("late drop: err = %v, poison = %v", err, inst.Poisoned())
				}
			}
		})
	}
}

func TestAsyncTypeWithSyncABI(t *testing.T) {
	ctx := t.Context()
	engine := NewEngine(ctx, WithAsync())
	defer engine.Close(ctx)
	wasm := buildComponentBytes(t, `(component
      (core module $m (func (export "run") (result i32) (i32.const 42)))
      (core instance $i (instantiate $m))
      (func (export "run") async (result u32) (canon lift (core func $i "run"))))`)
	c, err := engine.LoadComponent(ctx, bytes.NewReader(wasm))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fn := inst.ExportedFunc("run")
	if !fn.Type().Async || fn.AsyncLift() {
		t.Fatal("mixed up component function type and core ABI")
	}
	got, err := fn.Call(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ValU32(42) {
		t.Fatalf("run() = %v", got)
	}
}

func TestAsyncPayloadTypeIdentity(t *testing.T) {
	a, b := NewTypeResource(nil, nil), NewTypeResource(nil, nil)
	ty := func(r *TypeResource) canonType {
		return canonType{t: TypeFuture{Elem: TypeTuple{Types: []Type{TypeString{}, TypeOwn{ResourceType: r}}}}}
	}
	if !ty(a).SameAsyncType(ty(a)) || ty(a).SameAsyncType(ty(b)) {
		t.Fatal("task.return must preserve resource identity")
	}
}

func TestAsyncResourceIDsDoNotAliasWaitables(t *testing.T) {
	ctx := t.Context()
	i := &ComponentInstance{async: new(canon.AsyncState)}
	defer i.Close(ctx)
	table := NewResourceTable(i)
	rt := NewTypeResource(i, nil)
	set := i.async.NewSet()
	first := table.IssueOwn(rt, 42)
	if _, err := table.LookupOwn(rt, set); err == nil {
		t.Fatal("waitable set is also a resource handle")
	}
	id := first.HandleID()
	alias, err := table.LookupOwn(rt, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Drop(ctx); err != nil {
		t.Fatal(err)
	}
	otherSet := i.async.NewSet()
	if otherSet != id {
		t.Fatalf("expected released resource slot %d, got %d", id, otherSet)
	}
	if _, err = table.LookupOwn(rt, id); err == nil {
		t.Fatal("stale handle can access live waitable set")
	}
	if err = i.async.DropSet(otherSet); err != nil {
		t.Fatal(err)
	}
	next := table.IssueOwn(rt, 7)
	if next.HandleID() != id || alias.(*liveResourceHandle).isValid() {
		t.Fatal("recycled slot must invalidate previous aliases")
	}
}

func TestAsyncEnterOnlyFromScheduledTransfer(t *testing.T) {
	i := &ComponentInstance{async: new(canon.AsyncState), canLeave: true}
	ctx := i.async.SyncContext(t.Context())
	defer i.async.EndSync(ctx)
	if err := i.Enter(ctx); err != nil {
		t.Fatal(err)
	}
	defer i.Exit(ctx)
	if err := i.Enter(ctx); err == nil {
		t.Fatal("public reentry succeeded")
	}
	view := canonInstanceView{i: i}.TransferView()
	if err := view.Enter(t.Context()); err == nil {
		t.Fatal("reentry without a scheduler succeeded")
	}
	prior := i.SuspendLeave()
	if err := view.Enter(ctx); err == nil {
		t.Fatal("reentry during canonical lowering succeeded")
	}
	i.RestoreLeave(prior)
	if err := view.Enter(ctx); err != nil {
		t.Fatal(err)
	}
	view.Exit(ctx)
	if !i.entered || i.transfers != 0 {
		t.Fatal("nested transfer released outer entry")
	}
}

func TestAsyncEngineCloseParkedTransfer(t *testing.T) {
	wasm := buildComponentBytes(t, `(component
		(core module $m (table 1 2 funcref))
		(core instance (instantiate $m)))`)
	for _, mode := range []string{"engine", "instance", "reentrant"} {
		t.Run(mode, func(t *testing.T) {
			admission := &tableAdmission{limit: 2}
			ctx := WithCoreTableAllocator(t.Context(), admission.allocate)
			engine := NewEngine(ctx, WithAsync())
			defer engine.Close(ctx)
			component, err := engine.LoadComponent(ctx, bytes.NewReader(wasm))
			if err != nil {
				t.Fatal(err)
			}
			caller, err := component.Instantiate(ctx)
			if err != nil {
				t.Fatal(err)
			}
			callee, err := component.Instantiate(ctx)
			if err != nil {
				t.Fatal(err)
			}
			// A continuation is parked on the caller's scheduler while the
			// callee's transfer and its table reservation remain active.
			view := canonInstanceView{i: callee}.TransferView()
			stopped := false
			_, err = caller.async.Lower(ctx, func(ctx context.Context) error {
				if err := view.Enter(ctx); err != nil {
					return err
				}
				defer view.Exit(ctx)
				defer func() { stopped = true }()
				return async.WaitFor(ctx, time.Hour)
			})
			if err != nil || stopped || callee.activeOperations != 1 || admission.live != 2 {
				t.Fatalf("failed to park transfer: err=%v stopped=%v live=%d", err, stopped, admission.live)
			}
			switch mode {
			case "instance":
				if err := caller.Close(ctx); err != nil {
					t.Fatal(err)
				}
				if !stopped || len(engine.schedulers) != 1 || admission.live != 1 {
					t.Fatal("instance close must unregister only its own scheduler")
				}
			case "reentrant":
				if err := caller.RunInComponent(ctx, func() error {
					err := engine.Close(ctx)
					if stopped {
						t.Error("engine stopped a scheduler during its active call")
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := engine.Close(ctx); err != nil {
				t.Fatal(err)
			}
			if !stopped || callee.activeOperations != 0 || len(engine.schedulers) != 0 {
				t.Fatal("engine shutdown retained a parked transfer")
			}
			if admission.live != 0 || admission.releases != 2 {
				t.Fatalf("table reservations leaked: %+v", admission)
			}
			if err := caller.Close(ctx); err != nil {
				t.Fatal(err)
			}
			if err := callee.Close(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A WASIp3 libc can keep its stack pointer in a task context slot. The
// allocator runs before the entry point, while lowering a string argument.
func TestAsyncReallocSharesTaskContext(t *testing.T) {
	const wat = `(component
	  (canon context.get i32 0 (core func $get))
	  (canon context.set i32 0 (core func $set))
	  (core module $mem (memory (export "memory") 1))
	  (core instance $mem (instantiate $mem))
	  (canon task.return (result u32) (memory (core memory $mem "memory")) (core func $done))
	  (core module $m
	    (import "" "get" (func $get (result i32)))
	    (import "" "set" (func $set (param i32)))
	    (import "" "done" (func $done (param i32)))
	    (func (export "alloc") (param i32 i32 i32 i32) (result i32)
	      (if (call $get) (then unreachable))
	      (call $set (local.get 3))
	      (i32.const 16))
	    (func (export "start") (param i32 i32)
	      (call $done (call $get))))
	  (core instance $i (instantiate $m (with "" (instance
	    (export "get" (func $get))
	    (export "set" (func $set))
	    (export "done" (func $done))))))
	  (func (export "length") async (param "s" string) (result u32)
	    (canon lift (core func $i "start") async (memory (core memory $mem "memory")) (realloc (core func $i "alloc")))))`
	ctx := t.Context()
	e := NewEngine(ctx, WithAsync())
	defer e.Close(ctx)
	c, err := e.LoadComponent(ctx, bytes.NewReader(buildComponentBytes(t, wat)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	inst, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(ctx)
	f := inst.ExportedFunc("length")
	for _, input := range []string{"abc", "café"} {
		got, err := f.Call(ctx, ValString(input))
		if err != nil || len(got) != 1 || got[0] != ValU32(len(input)) {
			t.Fatalf("length(%q) = %v, %v", input, got, err)
		}
	}
	var length uint64
	err = f.CallRaw(ctx, nil, func(_, callee *CallContext, stack []uint64) error {
		p, err := callee.Realloc(ctx, 0, 0, 1, 4)
		stack[0], stack[1] = uint64(p), 4
		return err
	}, func(_, _ *CallContext, stack []uint64) error {
		length = stack[0]
		return nil
	})
	if err != nil || length != 4 {
		t.Fatalf("raw length = %d, %v", length, err)
	}
}

package core

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// $D defines the resource, so a borrow lent to $C is a real borrow handle
// in $C's table rather than the same-instance rep shortcut. "late" calls
// task.return while the borrow is live and drops it afterwards. "early"
// drops it first. $B makes the same two calls across a component boundary.
const borrowTimingWAT = `(component
  (component $D
    (type $R (resource (rep i32)))
    (core func $new (canon resource.new $R))
    (core module $m
      (import "" "new" (func $new (param i32) (result i32)))
      (func (export "make") (result i32) (call $new (i32.const 7))))
    (core instance $i (instantiate $m (with "" (instance (export "new" (func $new))))))
    (export $Re "r" (type $R))
    (func (export "make") (result (own $Re)) (canon lift (core func $i "make"))))

  (component $C
    (import "r" (type $R (sub resource)))
    (core func $drop (canon resource.drop $R))
    (canon task.return (core func $ret))
    (core module $m
      (import "" "drop" (func $drop (param i32)))
      (import "" "ret" (func $ret))
      (func (export "late") (param i32) (result i32)
        (call $ret)
        (call $drop (local.get 0))
        (i32.const 0))
      (func (export "early") (param i32) (result i32)
        (call $drop (local.get 0))
        (call $ret)
        (i32.const 0))
      (func (export "cb") (param i32 i32 i32) (result i32) unreachable))
    (core instance $i (instantiate $m (with "" (instance
      (export "drop" (func $drop))
      (export "ret" (func $ret))))))
    (func (export "late") async (param "r" (borrow $R))
      (canon lift (core func $i "late") async (callback (core func $i "cb"))))
    (func (export "early") async (param "r" (borrow $R))
      (canon lift (core func $i "early") async (callback (core func $i "cb")))))

  (component $B
    (import "r" (type $R (sub resource)))
    (import "make" (func $make (result (own $R))))
    (import "late" (func $late async (param "r" (borrow $R))))
    (import "early" (func $early async (param "r" (borrow $R))))
    (core func $make' (canon lower (func $make)))
    (core func $late' (canon lower (func $late)))
    (core func $early' (canon lower (func $early)))
    (core func $drop (canon resource.drop $R))
    (core module $m
      (import "" "make" (func $make (result i32)))
      (import "" "late" (func $late (param i32)))
      (import "" "early" (func $early (param i32)))
      (import "" "drop" (func $drop (param i32)))
      (func (export "run-late") (local $h i32)
        (local.set $h (call $make))
        (call $late (local.get $h))
        (call $drop (local.get $h)))
      (func (export "run-early") (local $h i32)
        (local.set $h (call $make))
        (call $early (local.get $h))
        (call $drop (local.get $h))))
    (core instance $i (instantiate $m (with "" (instance
      (export "make" (func $make'))
      (export "late" (func $late'))
      (export "early" (func $early'))
      (export "drop" (func $drop))))))
    (func (export "run-late") (canon lift (core func $i "run-late")))
    (func (export "run-early") (canon lift (core func $i "run-early"))))

  (instance $d (instantiate $D))
  (alias export $d "r" (type $R))
  (instance $c (instantiate $C (with "r" (type $R))))
  (instance $b (instantiate $B
    (with "r" (type $R))
    (with "make" (func $d "make"))
    (with "late" (func $c "late"))
    (with "early" (func $c "early"))))
  (export $ExportR "r" (type $R))
  (export "make" (func $d "make") (func (result (own $ExportR))))
  (export "late" (func $c "late") (func async (param "r" (borrow $ExportR))))
  (export "early" (func $c "early") (func async (param "r" (borrow $ExportR))))
  (export "run-late" (func $b "run-late"))
  (export "run-early" (func $b "run-early")))`

func instantiateBorrowTiming(t *testing.T) (context.Context, *ComponentInstance) {
	t.Helper()
	ctx := t.Context()
	wasm := buildComponentBytes(t, borrowTimingWAT)
	engine := NewEngine(ctx, WithAsync())
	t.Cleanup(func() { _ = engine.Close(context.Background()) })
	c, err := engine.LoadComponent(ctx, bytes.NewReader(wasm))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close(context.Background()) })
	return ctx, inst
}

func callBorrowTimingExport(ctx context.Context, t *testing.T, inst *ComponentInstance, name string, args ...Val) ([]Val, error) {
	t.Helper()
	fn := inst.ExportedFunc(name)
	if fn == nil {
		t.Fatalf("missing export %q", name)
	}
	return fn.Call(ctx, args...)
}

func makeBorrowTimingResource(ctx context.Context, t *testing.T, inst *ComponentInstance) *ValOwnHandle {
	t.Helper()
	results, err := callBorrowTimingExport(ctx, t, inst, "make")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("make returned %d values", len(results))
	}
	h, ok := results[0].(*ValOwnHandle)
	if !ok {
		t.Fatalf("make returned %T, want *ValOwnHandle", results[0])
	}
	return h
}

func TestAsyncGoCallTaskReturnWithLiveBorrowTraps(t *testing.T) {
	ctx, inst := instantiateBorrowTiming(t)
	h := makeBorrowTimingResource(ctx, t, inst)
	_, err := callBorrowTimingExport(ctx, t, inst, "late", h)
	if err == nil {
		t.Fatal("task.return succeeded while a borrow lent by Go was still live")
	}
	if !strings.Contains(err.Error(), "borrow") {
		t.Fatalf("got %v, want a borrow trap", err)
	}
	if err := h.Drop(ctx); err != nil {
		t.Fatalf("drop after the borrow trapped: %v", err)
	}
}

func TestAsyncGoCallBorrowDroppedBeforeTaskReturnSucceeds(t *testing.T) {
	ctx, inst := instantiateBorrowTiming(t)
	h := makeBorrowTimingResource(ctx, t, inst)
	if _, err := callBorrowTimingExport(ctx, t, inst, "early", h); err != nil {
		t.Fatalf("borrow dropped before task.return: %v", err)
	}
	if err := h.Drop(ctx); err != nil {
		t.Fatalf("drop after the borrow was released: %v", err)
	}
}

func TestAsyncCrossComponentTaskReturnWithLiveBorrowTraps(t *testing.T) {
	ctx, inst := instantiateBorrowTiming(t)
	_, err := callBorrowTimingExport(ctx, t, inst, "run-late")
	if err == nil {
		t.Fatal("task.return succeeded while a borrow lent by the caller component was still live")
	}
	if !strings.Contains(err.Error(), "borrow") {
		t.Fatalf("got %v, want a borrow trap", err)
	}
}

func TestAsyncCrossComponentBorrowDroppedBeforeTaskReturnSucceeds(t *testing.T) {
	ctx, inst := instantiateBorrowTiming(t)
	if _, err := callBorrowTimingExport(ctx, t, inst, "run-early"); err != nil {
		t.Fatalf("borrow dropped before task.return: %v", err)
	}
}

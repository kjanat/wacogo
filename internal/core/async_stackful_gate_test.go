package core

import (
	"bytes"
	"context"
	"testing"

	"github.com/kjanat/wacogo/wasmparser"
)

const stackfulReturnNineWAT = `(component
  (canon task.return (result u32) (core func $ret))
  (core module $m
    (import "" "ret" (func $ret (param i32)))
    (func (export "f") (call $ret (i32.const 9))))
  (core instance $i (instantiate $m (with "" (instance (export "ret" (func $ret))))))
  (func (export "f") async (result u32) (canon lift (core func $i "f") async)))`

// Upstream wasmparser gates an async lift without a callback behind its
// separate cm_async_stackful feature. WithAsync alone enables it here.
func TestStackfulAsyncLiftRunsWithAsyncButWithoutThreads(t *testing.T) {
	ctx := t.Context()
	wasm := buildComponentBytes(t, stackfulReturnNineWAT)
	engine := NewEngine(ctx, WithAsync())
	defer engine.Close(context.Background())
	if Features(engine).Has(wasmparser.FeatureThreads) {
		t.Fatal("WithAsync unexpectedly enabled component threads")
	}
	c, err := engine.LoadComponent(ctx, bytes.NewReader(wasm))
	if err != nil {
		t.Fatalf("stackful async lift rejected by WithAsync: %v", err)
	}
	inst, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(context.Background())
	fn := inst.ExportedFunc("f")
	if !fn.Type().Async || !fn.AsyncLift() {
		t.Fatal("expected an async function with an async lift")
	}
	got, err := fn.Call(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ValU32(9) {
		t.Fatalf("f() = %v, want [9]", got)
	}
}

func TestStackfulAsyncLiftRejectedByDefaultEngine(t *testing.T) {
	ctx := t.Context()
	wasm := buildComponentBytes(t, stackfulReturnNineWAT)
	engine := NewEngine(ctx)
	defer engine.Close(context.Background())
	if _, err := engine.LoadComponent(ctx, bytes.NewReader(wasm)); err == nil {
		t.Fatal("stackful async lift loaded without WithAsync")
	}
}

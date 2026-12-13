package core

import (
	"bytes"
	"testing"
)

// The start function is captured at creation. Replacing the table entry
// before switching must not redirect that worker. The two continuations also
// need independent context slots across yields.
func TestAsyncThreadSwitch(t *testing.T) {
	ctx := t.Context()
	wasm := buildComponentBytes(t, `(component
	  (core module $tables
	    (table 1 funcref)
	    (table (export "tbl") 1 funcref))
	  (core instance $tables (instantiate $tables))
	  (alias core export $tables "tbl" (core table $tbl))
	  (core type $start (func (param i32)))
	  (canon thread.new-indirect $start (core table $tbl) (core func $new))
	  (canon thread.yield-then-resume (core func $resume))
	  (canon thread.yield (core func $yield))
	  (canon context.get i32 1 (core func $get))
	  (canon context.set i32 1 (core func $set))
	  (core module $m
	    (import "" "new" (func $new (param i32 i32) (result i32)))
	    (import "" "resume" (func $resume (param i32) (result i32)))
	    (import "" "yield" (func $yield (result i32)))
	    (import "" "get" (func $get (result i32)))
	    (import "" "set" (func $set (param i32)))
	    (import "" "tbl" (table 1 funcref))
	    (global $answer (mut i32) (i32.const 0))
	    (func $worker (param i32)
	      (if (call $get) (then unreachable))
	      (call $set (local.get 0))
	      (drop (call $yield))
	      (global.set $answer (call $get)))
	    (elem declare func $worker)
	    (func (export "run") (param i32) (result i32)
	      (local $id i32)
	      (table.set (i32.const 0) (ref.func $worker))
	      (call $set (i32.const 1))
	      (local.set $id (call $new (i32.const 0) (local.get 0)))
	      (table.set (i32.const 0) (ref.null func))
	      (drop (call $resume (local.get $id)))
	      (drop (call $yield))
	      (i32.add (call $get) (global.get $answer))))
	  (core instance $m (instantiate $m (with "" (instance
	    (export "new" (func $new))
	    (export "resume" (func $resume))
	    (export "yield" (func $yield))
	    (export "get" (func $get))
	    (export "set" (func $set))
	    (export "tbl" (table $tbl))))))
	  (func (export "run") (param "x" u32) (result u32)
	    (canon lift (core func $m "run"))))`)
	plain := NewEngine(ctx, WithAsync())
	defer plain.Close(ctx)
	if _, err := plain.LoadComponent(ctx, bytes.NewReader(wasm)); err == nil {
		t.Fatal("loaded thread operations without WithAsyncThreads")
	}
	engine := NewEngine(ctx, WithAsyncThreads())
	defer engine.Close(ctx)
	c, err := engine.LoadComponent(ctx, bytes.NewReader(wasm))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 40; i < 44; i++ {
		v := ValU32(i)
		got, err := inst.ExportedFunc("run").Call(ctx, v)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != v+1 {
			t.Fatalf("run(%d) = %v", v, got)
		}
	}
}

package wacogo_test

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kjanat/wacogo"
)

// The producer hands its readable end to Go, then yields before writing.
// The consuming guest must drive that parked producer on the other instance.
func TestAsyncForwardStreamBetweenGuests(t *testing.T) {
	const wat = `(component
    (core module $mem (memory (export "mem") 1))
    (core instance $memory (instantiate $mem))
    (type $s (stream u32))
    (canon task.return (result $s) (core func $done))
    (canon thread.yield (core func $yield))
    (canon stream.new $s (core func $new))
    (canon stream.write $s (memory (core memory $memory "mem")) (core func $write))
    (canon stream.read $s (memory (core memory $memory "mem")) (core func $read))
    (canon stream.drop-writable $s (core func $drop-w))
    (canon stream.drop-readable $s (core func $drop-r))
    (core module $m
      (import "" "mem" (memory 1))
      (import "" "done" (func $done (param i32)))
      (import "" "yield" (func $yield (result i32)))
      (import "" "new" (func $new (result i64)))
      (import "" "write" (func $write (param i32 i32 i32) (result i32)))
      (import "" "read" (func $read (param i32 i32 i32) (result i32)))
      (import "" "drop-w" (func $drop-w (param i32)))
      (import "" "drop-r" (func $drop-r (param i32)))
      (func (export "produce") (local $ends i64) (local $writer i32)
        (local.set $ends (call $new))
        (local.set $writer (i32.wrap_i64 (i64.shr_u (local.get $ends) (i64.const 32))))
        (call $done (i32.wrap_i64 (local.get $ends)))
        (drop (call $yield))
        (i32.store (i32.const 0) (i32.const 42))
        (drop (call $write (local.get $writer) (i32.const 0) (i32.const 1)))
        (call $drop-w (local.get $writer)))
      (func (export "consume") (param $reader i32) (result i32)
        (drop (call $read (local.get $reader) (i32.const 0) (i32.const 1)))
        (call $drop-r (local.get $reader))
        (i32.load (i32.const 0))))
    (core instance $i (instantiate $m (with "" (instance
      (export "mem" (memory $memory "mem"))
      (export "done" (func $done))
      (export "yield" (func $yield))
      (export "new" (func $new))
      (export "write" (func $write))
      (export "read" (func $read))
      (export "drop-w" (func $drop-w))
      (export "drop-r" (func $drop-r))))))
    (func (export "produce") async (result $s) (canon lift (core func $i "produce") async))
    (func (export "consume") async (param "s" $s) (result u32) (canon lift (core func $i "consume"))))`
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wasm-tools", "parse", "-")
	cmd.Stdin = strings.NewReader(wat)
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("parse failed: %v: %s", err, data)
	}
	e := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer e.Close(ctx)
	c, err := e.LoadComponent(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	producer, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close(ctx)
	consumer, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close(ctx)
	result, err := producer.ExportedFunc("produce").Call(ctx)
	if err != nil || len(result) != 1 {
		t.Fatalf("produce returned %v, %v", result, err)
	}
	stream, ok := result[0].(*wacogo.ValStream)
	if !ok {
		t.Fatalf("produce returned %T, want *wacogo.ValStream", result[0])
	}
	defer stream.Close()
	got, err := consumer.ExportedFunc("consume").Call(ctx, stream)
	if err != nil || len(got) != 1 || got[0] != wacogo.ValU32(42) {
		t.Fatalf("consume returned %v, %v", got, err)
	}
}

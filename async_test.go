package wacogo_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
)

func ExampleValStream_Next() {
	stream := wacogo.NewValStream(wacogo.ValU32(12), wacogo.ValU32(30))
	defer stream.Close()
	for {
		value, err := stream.Next(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			panic(err)
		}
		fmt.Println(value)
	}
	// Output:
	// 12
	// 30
}

func TestAsyncGoValues(t *testing.T) {
	ctx := t.Context()
	const wat = `(component
      (core module $mem (memory (export "mem") 1))
      (core instance $memory (instantiate $mem))
      (type $FT (future u32))
      (type $ST (stream u32))
      (canon future.new $FT (core func $new))
      (canon future.write $FT async (memory (core memory $memory "mem")) (core func $write))
      (canon future.read $FT (memory (core memory $memory "mem")) (core func $read))
      (canon future.drop-readable $FT (core func $drop))
      (canon stream.read $ST (memory (core memory $memory "mem")) (core func $read-many))
      (canon stream.drop-readable $ST (core func $drop-many))
      (core module $m
        (import "" "mem" (memory 1))
        (import "" "new" (func $new (result i64)))
        (import "" "write" (func $write (param i32 i32) (result i32)))
        (import "" "read" (func $read (param i32 i32) (result i32)))
        (import "" "drop" (func $drop (param i32)))
        (import "" "read-many" (func $read-many (param i32 i32 i32) (result i32)))
        (import "" "drop-many" (func $drop-many (param i32)))
        (func (export "echo") (param i32) (result i32) local.get 0)
        (func (export "read-one") (param i32) (result i32)
          (drop (call $read (local.get 0) (i32.const 16)))
          (call $drop (local.get 0))
          (i32.load (i32.const 16)))
        (func (export "sum") (param i32) (result i32)
          (drop (call $read-many (local.get 0) (i32.const 16) (i32.const 4)))
          (call $drop-many (local.get 0))
          (i32.add (i32.load (i32.const 16)) (i32.load (i32.const 20))))
        (func (export "create") (result i32) (local $ends i64)
          (local.set $ends (call $new))
          (i32.store (i32.const 0) (i32.const 42))
          (drop (call $write (i32.wrap_i64 (i64.shr_u (local.get $ends) (i64.const 32))) (i32.const 0)))
          (i32.wrap_i64 (local.get $ends))))
      (core instance $i (instantiate $m (with "" (instance
        (export "mem" (memory $memory "mem"))
        (export "new" (func $new))
        (export "write" (func $write))
        (export "read" (func $read))
        (export "drop" (func $drop))
        (export "read-many" (func $read-many))
        (export "drop-many" (func $drop-many))))))
      (func (export "create") (result $FT) (canon lift (core func $i "create")))
      (func (export "echo") (param "s" $ST) (result $ST) (canon lift (core func $i "echo")))
      (func (export "read-one") (param "v" $FT) (result u32) (canon lift (core func $i "read-one")))
      (func (export "sum") (param "s" $ST) (result u32) (canon lift (core func $i "sum"))))`
	cmd := exec.CommandContext(ctx, "wasm-tools", "parse", "-")
	cmd.Stdin = strings.NewReader(wat)
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("parse failed: %v: %s", err, data)
	}
	engine := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer engine.Close(ctx)
	component, err := engine.LoadComponent(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	instance, err := component.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close(ctx)
	call := func(name string, args ...wacogo.Val) wacogo.Val {
		t.Helper()
		results, err := instance.ExportedFunc(name).Call(ctx, args...)
		if err != nil {
			t.Fatal(name, err)
		}
		return results[0]
	}

	f := call("create").(*wacogo.ValFuture)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.Await(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if got, err := f.Await(ctx); err != nil || got != wacogo.ValU32(42) {
		t.Fatalf("future: %v %v", got, err)
	}
	if _, err := f.Await(ctx); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("reuse: %v", err)
	}
	if got := call("read-one", wacogo.NewValFuture(wacogo.ValU32(77))); got != wacogo.ValU32(77) {
		t.Fatalf("read: %v", got)
	}
	stream := wacogo.NewValStream(wacogo.ValU32(2), wacogo.ValU32(20), wacogo.ValU32(30))
	returned := call("echo", stream).(*wacogo.ValStream)
	if _, err := stream.Next(ctx); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("moved stream: %v", err)
	}
	if got, err := returned.Next(ctx); err != nil || got != wacogo.ValU32(2) {
		t.Fatalf("stream: %v %v", got, err)
	}
	if got := call("sum", returned); got != wacogo.ValU32(50) {
		t.Fatalf("sum: %v", got)
	}
	if err := returned.Close(); err != nil {
		t.Fatal(err)
	}
}

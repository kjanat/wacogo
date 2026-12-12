package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/kjanat/wacogo/wasi"
	"github.com/kjanat/wacogo/wasmtools"
)

const greetWAT = `(component
  (import "example:people/people" (instance
    (export "person" (type $person (sub resource)))
    (export "[method]person.get-name" (func (param "self" (borrow $person)) (result string)))
  ))
  (core module $m
    (memory (export "mem") 1)
    (global $next (mut i32) (i32.const 1024))
    (data (i32.const 16) "hello, ")
    (func $realloc (export "realloc") (param i32 i32) (param $align i32) (param $size i32) (result i32)
      (local $p i32)
      (local.set $p
        (i32.and
          (i32.add (global.get $next) (i32.sub (local.get $align) (i32.const 1)))
          (i32.sub (i32.const 0) (local.get $align))))
      (global.set $next (i32.add (local.get $p) (local.get $size)))
      (local.get $p))
    (func (export "greeting") (param $ptr i32) (param $len i32) (result i32)
      (local $out i32) (local $ret i32)
      (local.set $out (call $realloc (i32.const 0) (i32.const 0) (i32.const 1) (i32.add (local.get $len) (i32.const 7))))
      (memory.copy (local.get $out) (i32.const 16) (i32.const 7))
      (memory.copy (i32.add (local.get $out) (i32.const 7)) (local.get $ptr) (local.get $len))
      (local.set $ret (call $realloc (i32.const 0) (i32.const 0) (i32.const 4) (i32.const 8)))
      (i32.store (local.get $ret) (local.get $out))
      (i32.store offset=4 (local.get $ret) (i32.add (local.get $len) (i32.const 7)))
      (local.get $ret))
  )
  (core instance $i (instantiate $m))
  (alias core export $i "mem" (core memory $mem))
  (alias core export $i "realloc" (core func $realloc))
  (alias core export $i "greeting" (core func $greeting-core))
  (func $greeting (param "name" string) (result string)
    (canon lift (core func $greeting-core) (memory $mem) (realloc $realloc)))
  (instance $greet (export "greeting" (func $greeting)))
  (export "example:people/greet" (instance $greet))
  (export "greeting" (func $greeting))
)`

func greetComponent(t *testing.T) []byte {
	t.Helper()
	ctx := context.Background()
	tool, err := wasmtools.Default(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := tool.Parse(ctx, []byte(greetWAT))
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestRun(t *testing.T) {
	bin := greetComponent(t)
	cases := []struct {
		name       string
		exportSpec string
		want       string
		wantErr    string
	}{
		{name: "NestedExport", exportSpec: "example:people/greet#greeting", want: "hello, Bob"},
		{name: "TopLevelExport", exportSpec: "greeting", want: "hello, Bob"},
		{name: "MissingTopLevelExport", exportSpec: "farewell", wantErr: `no exported func "farewell" on component`},
		{name: "MissingInstance", exportSpec: "example:people/farewell#greeting", wantErr: `no exported instance "example:people/farewell"`},
		{name: "MissingNestedFunc", exportSpec: "example:people/greet#farewell", wantErr: `no exported func "farewell" on instance "example:people/greet"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := run(context.Background(), bytes.NewReader(bin), "Bob", c.exportSpec, &wasi.Config{
				Stdin:  strings.NewReader(""),
				Stdout: io.Discard,
				Stderr: io.Discard,
			})
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("got %q, %v; want error containing %q", got, err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

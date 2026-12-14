package stdin_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
	"github.com/kjanat/wacogo/wasi/cli/stdin"
	"github.com/kjanat/wacogo/wasmtools"
)

type closeCountingReader struct {
	io.Reader
	closes atomic.Int32
}

func (r *closeCountingReader) Close() error {
	r.closes.Add(1)
	return nil
}

type stdinWorld struct {
	t      *testing.T
	ctx    context.Context
	engine *wacogo.Engine
	world  *wasi.World
}

func newStdinWorld(t *testing.T, stdin io.Reader) *stdinWorld {
	t.Helper()
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx)
	t.Cleanup(func() {
		if err := engine.Close(context.Background()); err != nil {
			t.Errorf("engine.Close: %v", err)
		}
	})
	world, err := wasi.NewWorld(ctx, engine, &wasi.Config{Stdin: stdin})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(func() {
		if err := world.Close(context.Background()); err != nil {
			t.Errorf("World.Close: %v", err)
		}
	})
	return &stdinWorld{t: t, ctx: ctx, engine: engine, world: world}
}

func (w *stdinWorld) getStdin() *wacogo.ValOwnHandle {
	w.t.Helper()
	results, err := w.world.Stdin.Core().ExportedFunc("get-stdin").Call(w.ctx)
	if err != nil {
		w.t.Fatalf("get-stdin: %v", err)
	}
	handle, ok := results[0].(*wacogo.ValOwnHandle)
	if !ok {
		w.t.Fatalf("get-stdin returned %T, want *ValOwnHandle", results[0])
	}
	w.t.Cleanup(func() {
		if err := handle.Drop(context.Background()); err != nil {
			w.t.Errorf("dropping a stdin handle: %v", err)
		}
	})
	return handle
}

func (w *stdinWorld) callStream(method string, stream *wacogo.ValOwnHandle, n uint64) wacogo.Val {
	w.t.Helper()
	results, err := w.world.Streams.Core().ExportedFunc("[method]input-stream."+method).Call(w.ctx, stream, wacogo.ValU64(n))
	if err != nil {
		w.t.Fatalf("%s: %v", method, err)
	}
	result, ok := results[0].(*wacogo.ValResult)
	if !ok || !result.IsOk() {
		w.t.Fatalf("%s returned %#v, want an ok result", method, results[0])
	}
	return result.Ok()
}

func (w *stdinWorld) read(method string, stream *wacogo.ValOwnHandle, n uint64) string {
	w.t.Helper()
	list, ok := w.callStream(method, stream, n).(*wacogo.ValList)
	if !ok {
		w.t.Fatalf("%s returned a non-list ok value", method)
	}
	var out strings.Builder
	for i := range list.Len() {
		out.WriteByte(byte(list.Get(i).(wacogo.ValU8)))
	}
	return out.String()
}

func (w *stdinWorld) skip(method string, stream *wacogo.ValOwnHandle, n uint64) uint64 {
	w.t.Helper()
	skipped, ok := w.callStream(method, stream, n).(wacogo.ValU64)
	if !ok {
		w.t.Fatalf("%s returned a non-u64 ok value", method)
	}
	return uint64(skipped)
}

func TestGetStdinSharesOneStreamAcrossHandles(t *testing.T) {
	w := newStdinWorld(t, strings.NewReader("abcdefgh"))
	first := w.getStdin()
	second := w.getStdin()

	if got := w.read("blocking-read", first, 2); got != "ab" {
		t.Fatalf("blocking-read through the first handle = %q, want %q", got, "ab")
	}
	if got := w.skip("blocking-skip", second, 1); got != 1 {
		t.Fatalf("blocking-skip through the second handle = %d, want 1", got)
	}
	if err := first.Drop(w.ctx); err != nil {
		t.Fatalf("dropping the first handle: %v", err)
	}
	if got := w.read("read", second, 2); got != "de" {
		t.Fatalf("read through the second handle = %q, want %q", got, "de")
	}
	if got := w.skip("skip", second, 1); got != 1 {
		t.Fatalf("skip through the second handle = %d, want 1", got)
	}
	third := w.getStdin()
	if got := w.read("blocking-read", third, 8); got != "gh" {
		t.Fatalf("blocking-read through a handle taken after the drop = %q, want %q", got, "gh")
	}
}

func TestGetStdinHandleSubscribesToTheSharedStream(t *testing.T) {
	w := newStdinWorld(t, strings.NewReader("x"))
	stream := w.getStdin()
	results, err := w.world.Streams.Core().ExportedFunc("[method]input-stream.subscribe").Call(w.ctx, stream)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	pollable, ok := results[0].(*wacogo.ValOwnHandle)
	if !ok {
		t.Fatalf("subscribe returned %T, want *ValOwnHandle", results[0])
	}
	if _, err := w.world.Poll.Core().ExportedFunc("[method]pollable.block").Call(w.ctx, pollable); err != nil {
		t.Fatalf("pollable.block: %v", err)
	}
	if err := pollable.Drop(w.ctx); err != nil {
		t.Fatalf("dropping the pollable: %v", err)
	}
	if got := w.read("read", stream, 1); got != "x" {
		t.Fatalf("read after the pollable resolved = %q, want %q", got, "x")
	}
}

func TestStdinReaderClosesWithTheWorld(t *testing.T) {
	reader := &closeCountingReader{Reader: strings.NewReader("data")}
	w := newStdinWorld(t, reader)
	if err := w.getStdin().Drop(w.ctx); err != nil {
		t.Fatalf("dropping a stdin handle: %v", err)
	}
	if got := reader.closes.Load(); got != 0 {
		t.Fatalf("reader closed %d times after a handle drop, want 0", got)
	}
	if err := w.world.Close(w.ctx); err != nil {
		t.Fatalf("World.Close: %v", err)
	}
	if got := reader.closes.Load(); got != 1 {
		t.Fatalf("reader closed %d times after World.Close, want 1", got)
	}
}

func TestStdinReaderClosesWithTheWorldWithoutAHandle(t *testing.T) {
	reader := &closeCountingReader{Reader: strings.NewReader("")}
	w := newStdinWorld(t, reader)
	if err := w.world.Close(w.ctx); err != nil {
		t.Fatalf("World.Close: %v", err)
	}
	if got := reader.closes.Load(); got != 1 {
		t.Fatalf("reader closed %d times after World.Close, want 1", got)
	}
}

func TestNewInstanceClosesTheReaderWhenInstantiationFails(t *testing.T) {
	w := newStdinWorld(t, nil)
	reader := &closeCountingReader{Reader: strings.NewReader("")}
	inst, err := stdin.NewInstance(w.ctx, w.engine, w.world.Error, w.world.Error, w.world.Poll, reader)
	if err == nil {
		inst.Close(w.ctx)
		t.Fatal("NewInstance accepted wasi:io/error as wasi:io/streams")
	}
	if got := reader.closes.Load(); got != 1 {
		t.Fatalf("reader closed %d times after a failed NewInstance, want 1", got)
	}
}

func TestWorldCloseReleasesAnIdleStdinPipe(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	w := newStdinWorld(t, pr)
	done := make(chan error, 1)
	go func() { done <- w.world.Close(w.ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("World.Close: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("World.Close blocked on an idle stdin pipe")
	}
}

// Each Preview 1 adapter acquires its own stdin handle at startup. Keep
// both handles live until both start functions have run.
func TestTwoStdinAdapters(t *testing.T) {
	const wat = `(component
	  (import "wasi:io/streams@0.2.8" (instance $streams
	    (export "input-stream" (type (sub resource)))))
	  (alias export $streams "input-stream" (type $stream))
	  (import "wasi:cli/stdin@0.2.8" (instance $stdin
	    (export "get-stdin" (func (result (own $stream))))))
	  (core func $get (canon lower (func $stdin "get-stdin")))
	  (core func $drop (canon resource.drop $stream))
	  (core module $adapter
	    (import "" "get" (func $get (result i32)))
	    (import "" "drop" (func $drop (param i32)))
	    (global $fd0 (mut i32) (i32.const 0))
	    (func $start (global.set $fd0 (call $get)))
	    (start $start)
	    (func (export "close") (call $drop (global.get $fd0))))
	  (core instance $imports (export "get" (func $get)) (export "drop" (func $drop)))
	  (core instance $a (instantiate $adapter (with "" (instance $imports))))
	  (core instance $b (instantiate $adapter (with "" (instance $imports))))
	  (func (export "close-a") (canon lift (core func $a "close")))
	  (func (export "close-b") (canon lift (core func $b "close"))))`
	w := newStdinWorld(t, strings.NewReader("abc"))
	tool, err := wasmtools.Default(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := tool.Parse(w.ctx, []byte(wat))
	if err != nil {
		t.Fatal(err)
	}
	c, err := w.engine.LoadComponent(w.ctx, bytes.NewReader(bin))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(w.ctx)
	inst, err := c.Instantiate(w.ctx, w.world.Imports()...)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(w.ctx)
	for _, name := range []string{"close-a", "close-b"} {
		if _, err := inst.ExportedFunc(name).Call(w.ctx); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got := w.read("blocking-read", w.getStdin(), 3); got != "abc" {
		t.Fatalf("stdin after both drops = %q", got)
	}
}

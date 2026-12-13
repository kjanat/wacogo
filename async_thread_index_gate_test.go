package wacogo_test

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
)

const threadIndexOnlyWAT = `(component
  (canon thread.index (core func $ti)))`

const threadIndexExportWAT = `(component
  (canon thread.index (core func $ti))
  (core module $m
    (import "" "ti" (func $ti (result i32)))
    (func (export "index") (result i32) (call $ti)))
  (core instance $i (instantiate $m (with "" (instance (export "ti" (func $ti))))))
  (func (export "index") (result u32) (canon lift (core func $i "index"))))`

func parseThreadIndexWAT(t *testing.T, wat string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "wasm-tools", "parse", "-")
	cmd.Stdin = strings.NewReader(wat)
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("parse failed: %v: %s", err, data)
	}
	return data
}

func TestThreadIndexRejectedByWithAsyncEngine(t *testing.T) {
	for name, wat := range map[string]string{"declared": threadIndexOnlyWAT, "called": threadIndexExportWAT} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			engine := wacogo.NewEngine(ctx, wacogo.WithAsync())
			defer engine.Close(context.Background())
			if _, err := engine.LoadComponent(ctx, bytes.NewReader(parseThreadIndexWAT(t, wat))); err == nil {
				t.Fatal("thread.index loaded on an engine without WithAsyncThreads")
			}
		})
	}
}

func TestThreadIndexAcceptedByWithAsyncThreadsEngine(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx, wacogo.WithAsyncThreads())
	defer engine.Close(context.Background())
	if _, err := engine.LoadComponent(ctx, bytes.NewReader(parseThreadIndexWAT(t, threadIndexOnlyWAT))); err != nil {
		t.Fatalf("thread.index rejected by WithAsyncThreads: %v", err)
	}
}

func TestThreadIndexCallableWithAsyncThreadsEngine(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx, wacogo.WithAsyncThreads())
	defer engine.Close(context.Background())
	component, err := engine.LoadComponent(ctx, bytes.NewReader(parseThreadIndexWAT(t, threadIndexExportWAT)))
	if err != nil {
		t.Fatalf("thread.index rejected by WithAsyncThreads: %v", err)
	}
	instance, err := component.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close(context.Background())
	results, err := instance.ExportedFunc("index").Call(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("index returned %d values", len(results))
	}
	if index, ok := results[0].(wacogo.ValU32); !ok || index == 0 {
		t.Fatalf("index() = %#v, want a nonzero thread index", results[0])
	}
}

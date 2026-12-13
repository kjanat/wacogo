package wasi_test

import (
	"context"
	"testing"
	"time"

	"github.com/kjanat/wacogo"
)

// The clock import is async, but its synchronous lowering must wait for the
// host timer before returning to the guest's stackful async entry point.
func TestPreview3SyncLowerWaitFor(t *testing.T) {
	const wat = `(component
    (import "wasi:clocks/monotonic-clock@0.3.0" (instance $clock
      (export "wait-for" (func async (param "how-long" u64)))))
    (core func $wait (canon lower (func $clock "wait-for")))
    (canon task.return (core func $done))
    (core module $m
      (import "" "wait" (func $wait (param i64)))
      (import "" "done" (func $done))
      (func (export "run") (param i64)
        (call $wait (local.get 0))
        (call $done)))
    (core instance $i (instantiate $m (with "" (instance
      (export "wait" (func $wait))
      (export "done" (func $done))))))
    (func (export "run") async (param "ns" u64)
      (canon lift (core func $i "run") async)))`
	inst := preview3Guest(t, nil, wat)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const delay = time.Millisecond
	start := time.Now()
	if _, err := inst.ExportedFunc("run").Call(ctx, wacogo.ValU64(delay)); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < delay {
		t.Fatalf("wait-for returned after %s, want at least %s", elapsed, delay)
	}
}

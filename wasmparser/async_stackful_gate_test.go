package wasmparser

import (
	"bytes"
	"io"
	"testing"
)

const stackfulAsyncLiftWAT = `(component
  (core module $m (func (export "f")))
  (core instance $i (instantiate $m))
  (func (export "f") async (canon lift (core func $i "f") async)))`

const callbackAsyncLiftWAT = `(component
  (core module $m
    (func (export "f") (result i32) (i32.const 0))
    (func (export "cb") (param i32 i32 i32) (result i32) (i32.const 0)))
  (core instance $i (instantiate $m))
  (func (export "f") async (canon lift (core func $i "f") async (callback (core func $i "cb")))))`

func validateStackfulGate(t *testing.T, wat string, fs FeatureSet) error {
	t.Helper()
	vp := NewValidatingParser(bytes.NewReader(wat2wasm(t, wat)), fs)
	for {
		if _, err := vp.Next(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

func asyncWithoutThreadsFeatures() FeatureSet {
	fs := DefaultFeatures()
	fs[FeatureAsync] = struct{}{}
	return fs
}

// Upstream wasmparser additionally requires its cm_async_stackful feature
// for an async lift without a callback. This validator has no such feature.
func TestStackfulAsyncLiftNeedsOnlyFeatureAsync(t *testing.T) {
	if err := validateStackfulGate(t, stackfulAsyncLiftWAT, asyncWithoutThreadsFeatures()); err != nil {
		t.Fatalf("stackful async lift rejected with FeatureAsync and without FeatureThreads: %v", err)
	}
}

func TestStackfulAsyncLiftRejectedWithoutFeatureAsync(t *testing.T) {
	if err := validateStackfulGate(t, stackfulAsyncLiftWAT, DefaultFeatures()); err == nil {
		t.Fatal("stackful async lift accepted by the default feature set")
	}
	threadsOnly := DefaultFeatures()
	threadsOnly[FeatureThreads] = struct{}{}
	if err := validateStackfulGate(t, stackfulAsyncLiftWAT, threadsOnly); err == nil {
		t.Fatal("stackful async lift accepted with FeatureThreads but without FeatureAsync")
	}
}

func TestStackfulAndCallbackAsyncLiftsShareTheSameGate(t *testing.T) {
	for name, wat := range map[string]string{"stackful": stackfulAsyncLiftWAT, "callback": callbackAsyncLiftWAT} {
		t.Run(name, func(t *testing.T) {
			if err := validateStackfulGate(t, wat, DefaultFeatures()); err == nil {
				t.Fatal("async lift accepted by the default feature set")
			}
			if err := validateStackfulGate(t, wat, asyncWithoutThreadsFeatures()); err != nil {
				t.Fatalf("async lift rejected with FeatureAsync: %v", err)
			}
		})
	}
}

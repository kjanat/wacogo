package wasmparser

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestAsyncValidation(t *testing.T) {
	for name, tc := range map[string]struct{ wat, want string }{
		"sync ABI for async type":            {`(component (import "foo" (func $f async)) (core func (canon lower (func $f))))`, ""},
		"synchronous lower of stream handle": {`(component (import "f" (func $f (param "s" (stream string)))) (core func (canon lower (func $f))))`, ""},
		"async lower of sync type":           {`(component (import "foo" (func $f)) (core func (canon lower (func $f) async)))`, "requires an async function type"},
		"async lower duplicate":              {`(component (import "foo" (func $f async)) (core func (canon lower (func $f) async async)))`, "specified more than once"},
		"scalar return requires memory":      {`(component (import "foo" (func $f async (result u32))) (core func (canon lower (func $f) async)))`, "memory"},
		"invalid callback":                   {`(component (core module $m (func (export "f") (result i32) i32.const 0)) (core instance $i (instantiate $m)) (func async (canon lift (core func $i "f") async (callback (core func $i "f")))))`, "incorrect signature"},
		"callback without async":             {`(component (core module $m (func (export "f")) (func (export "cb") (param i32 i32 i32) (result i32) i32.const 0)) (core instance $i (instantiate $m)) (func (canon lift (core func $i "f") (callback (core func $i "cb")))))`, "without async"},
		"stream of char":                     {`(component (type (stream char)))`, "stream<char>"},
		"future of borrow":                   {`(component (type $r (resource (rep i32))) (type (future (option (borrow $r)))))`, "borrow"},
		"task return of borrow":              {`(component (type $r (resource (rep i32))) (core func (canon task.return (result (borrow $r)))))`, "borrow"},
		"unresolved stream":                  {`(component (type (stream 22)))`, "out of bounds"},
		"future as stream":                   {`(component (type $t (future u8)) (core func (canon stream.new $t)))`, "requires a stream type"},
		"stream read memory":                 {`(component (type $t (stream u8)) (core func (canon stream.read $t async)))`, "memory"},
		"future read realloc":                {`(component (core module $m (memory (export "mem") 1)) (core instance $i (instantiate $m)) (type $t (future string)) (core func (canon future.read $t async (memory (core memory $i "mem")))))`, "realloc"},
		"thread gated slot":                  {`(component (core func (canon context.get i32 2)))`, "slot"},
		"invalid memory":                     {`(component (core func (canon waitable-set.wait (memory 4))))`, "memory"},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateWithAllFeatures(t, tc.wat)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestAsyncCoreSignatures(t *testing.T) {
	const wat = `(component
        (import "f" (func $f async (param "a" u64) (param "b" u32) (param "c" f64) (param "d" f32) (param "e" u64) (result u32)))
        (core module $m (memory (export "mem") 1))
        (core instance $i (instantiate $m))
        (alias core export $i "mem" (core memory $mem))
        (type $s (stream u8))
        (core func (canon lower (func $f) async (memory $mem)))
        (core func (canon task.return (result (tuple u32 u64))))
        (core func (canon stream.new $s))
        (core func (canon stream.read $s async (memory $mem))))`
	const i32, i64 = CoreValTypeI32, CoreValTypeI64
	want := []CoreFuncTypeDesc{
		{Params: []CoreValType{i32, i32}, Results: []CoreValType{i32}},
		{Params: []CoreValType{i32, i64}},
		{Results: []CoreValType{i64}},
		{Params: []CoreValType{i32, i32, i32}, Results: []CoreValType{i32}},
	}
	v := NewValidator(AllFeatures())
	n := 0
	for p, err := range ParseAll(bytes.NewReader(wat2wasm(t, wat))) {
		if err != nil {
			t.Fatal(err)
		}
		if err := v.ValidatePayload(p); err != nil {
			t.Fatal(err)
		}
		if sec, ok := p.(*ComponentCanonicalSectionPayload); ok {
			for _, item := range sec.ValidatedItems() {
				args, results, created := item.CoreFunc()
				if n >= len(want) || !created || !slices.Equal(args, want[n].Params) || !slices.Equal(results, want[n].Results) {
					t.Fatalf("unexpected signature for #%d: %v -> %v", n, args, results)
				}
				n++
			}
		}
	}
	if n != len(want) {
		t.Fatalf("got %d signatures, want %d", n, len(want))
	}
}

func TestAsyncSubtypeChecks(t *testing.T) {
	v := NewValidator(AllFeatures())
	sc := v.newSubtypeCheckerWithRemapping()
	syncFunc := v.arena.pushFuncType(FuncTypeDesc{})
	asyncFunc := v.arena.pushFuncType(FuncTypeDesc{Async: true})
	if sc.isFuncTypeSubtype(syncFunc, asyncFunc) == nil || sc.isFuncTypeSubtype(asyncFunc, syncFunc) == nil {
		t.Fatal("sync and async functions must not substitute for each other")
	}
	for _, kind := range []ComponentDefinedTypeKind{DefinedKindFuture, DefinedKindStream} {
		empty := v.arena.pushDefinedType(DefinedTypeDesc{Kind: kind})
		u32 := v.arena.pushDefinedType(DefinedTypeDesc{Kind: kind, Payload: Some(ValTypeDesc{IsPrimitive: true, Primitive: PrimU32})})
		u64 := v.arena.pushDefinedType(DefinedTypeDesc{Kind: kind, Payload: Some(ValTypeDesc{IsPrimitive: true, Primitive: PrimU64})})
		if sc.isDefinedTypeSubtype(empty, u32) == nil || sc.isDefinedTypeSubtype(u32, u64) == nil {
			t.Fatal("different payload types must not be interchangeable")
		}
	}
}

func TestAsyncMalformedImmediates(t *testing.T) {
	for _, buf := range [][]byte{{0x06, 2}, {0x1a}, {0x20, 1, 0}, {0x09, 1, 1}, {0x10, 0, 1}, {0x27, 1}} {
		if _, err := readCanonicalFunction(NewBinaryReader(bytes.NewReader(buf))); err == nil {
			t.Fatalf("accepted malformed builtin %x", buf)
		}
	}
	for _, buf := range [][]byte{{0x65, 2}, {0x66}, {0x65, 1}} {
		if _, err := readComponentDefinedType(NewBinaryReader(bytes.NewReader(buf))); err == nil {
			t.Fatalf("accepted malformed type %x", buf)
		}
	}
}

package fixturetests_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/internal/witgen/testdata/genfixtures/example/demo/divide"
	"github.com/kjanat/wacogo/internal/witgen/testdata/genfixtures/example/demo/maybe"
	"github.com/kjanat/wacogo/internal/witgen/testdata/genfixtures/example/demo/shapes"
)

func TestRejectInvalidFlatTagsBeforeDispatch(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	fac, err := shapes.NewFactory(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer fac.Close(ctx)
	for name, slot := range map[string]int{"focus": 2, "last": 8} {
		t.Run(name, func(t *testing.T) {
			received := shapes.Scene{}
			h, err := fac.NewInstance(ctx, myShapes{received: &received}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close(ctx)
			err = host.LookupExport(h.Core(), "depth").CallRaw(ctx, h, func(_, _ *host.CallContext, stack []uint64) error {
				clear(stack)
				stack[slot] = 2
				return nil
			}, func(_, _ *host.CallContext, _ []uint64) error {
				t.Fatal("returned a result for an invalid tag")
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), "invalid discriminant 2") || received.Last != nil {
				t.Fatalf("scene %#v, error %v", received, err)
			}
		})
	}
}

func TestRejectInvalidMemoryTags(t *testing.T) {
	const wat = `(component
	  (core module $m
	    (memory (export "memory") 1)
	    (data (i32.const 0) "\02")
	    (func (export "find") (param i32) (result i32) i32.const 0)
	    (func (export "divide") (param i32 i32) (result i32) i32.const 0))
	  (core instance $i (instantiate $m))
	  (alias core export $i "memory" (core memory $mem))
	  (func (export "find") (param "key" u32) (result (option string))
	    (canon lift (core func $i "find") (memory $mem)))
	  (func (export "divide") (param "a" u32) (param "b" u32) (result (result u32 (error string)))
	    (canon lift (core func $i "divide") (memory $mem))))`
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	c, err := e.LoadComponent(ctx, bytes.NewReader(watToBinary(t, wat)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	b, err := e.NewHostBuilder("caller").Build(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close(ctx)
	h, err := b.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	for _, name := range []string{"option", "result"} {
		t.Run(name, func(t *testing.T) {
			inst, err := c.Instantiate(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer inst.Close(ctx)
			if name == "option" {
				_, err = maybe.WrapInstance(h, inst).Find(ctx, 42)
			} else {
				_, err = divide.WrapInstance(h, inst).Divide(ctx, 1, 1)
			}
			if err == nil || !strings.Contains(err.Error(), "discriminant 2") || inst.Poisoned() == nil {
				t.Fatalf("error %v, poison %v", err, inst.Poisoned())
			}
		})
	}
}

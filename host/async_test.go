package host

import (
	"context"
	"strings"
	"testing"

	"github.com/kjanat/wacogo/internal/core"
)

func TestAsyncHostRequiresOptIn(t *testing.T) {
	for name, ft := range map[string]*FuncType{
		"function": {Async: true},
		"stream":   {Params: []Param{{Name: "input", Type: Stream{}}}},
		"future":   {Results: []ResultDecl{{Type: Option{Inner: Future{Elem: U32}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := newTestBuilder(t)
			b.AddFunction("test", ft, func(context.Context, *CallContext, *ComponentInstance, []uint64) error {
				return nil
			})
			if _, err := b.Build(t.Context()); err == nil || !strings.Contains(err.Error(), "WithAsync") {
				t.Fatalf("Build: %v, want WithAsync error", err)
			}
		})
	}
}

func TestAsyncHostSignature(t *testing.T) {
	ctx := t.Context()
	e := core.NewEngine(ctx, core.WithAsync())
	defer e.Close(ctx)
	b := NewBuilder(e, "async")
	input := b.AddType("bytes", Stream{Elem: U8})
	b.AddFunction("consume", &FuncType{
		Async:   true,
		Params:  []Param{{Name: "input", Type: input}},
		Results: []ResultDecl{{Type: Future{}}},
	}, func(context.Context, *CallContext, *ComponentInstance, []uint64) error {
		return nil
	})
	c, err := b.Build(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	i, err := c.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close(ctx)
	fn := i.Core().ExportedFunc("consume")
	f := WrapExportedFunc(fn)
	if !fn.Type().Async || f.AsyncLift() {
		t.Fatal("expected an async WIT function using the synchronous host ABI")
	}
	if stream, ok := f.ParamType(0).(core.TypeStream); !ok || stream.Elem != (core.TypeU8{}) {
		t.Fatalf("input: %#v", f.ParamType(0))
	}
	if future, ok := f.ResultType(0).(core.TypeFuture); !ok || future.Elem != nil {
		t.Fatalf("result: %#v", f.ResultType(0))
	}
}

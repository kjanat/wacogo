package host_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/internal/witgen/testdata/genfixtures/example/demo/counters"
	"github.com/kjanat/wacogo/internal/witgen/testdata/genfixtures/example/demo/failures"
)

type constructorProbe struct {
	counters.Counters
	called bool
}

func (p *constructorProbe) NewCounter(context.Context, uint32) (counters.ResultCounterString, error) {
	p.called = true
	return nil, errors.New("unexpected construction")
}

func TestReserveResultBeforeConstruction(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	deps, err := failures.NewFactory(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer deps.Close(ctx)
	failuresInst, err := deps.NewInstance(ctx, struct{}{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer failuresInst.Close(ctx)
	f, err := counters.NewFactory(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close(ctx)
	p := &constructorProbe{}
	h, err := f.NewInstance(ctx, p, &counters.Deps{Failures: failuresInst.Core()})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	h.SetReallocForTest(func(context.Context, uint32, uint32, uint32, uint32) (uint32, error) {
		return 0, errors.New("no result memory")
	})
	_, err = counters.WrapInstance(h, h.Core()).NewCounter(ctx, 42)
	if err == nil || !strings.Contains(err.Error(), "no result memory") || p.called {
		t.Fatalf("constructor called = %t, error = %v", p.called, err)
	}
}

package fixturetests_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/internal/witgen/testdata/genfixtures/example/demo/compass"
)

type myCompass struct {
	calls             *int
	invalidResult     *compass.TokenHandle
	invalidFlatResult bool
}

func (m myCompass) Nested(ctx context.Context, b compass.Bearing) (compass.Direction, error) {
	if c, ok := b.(compass.BearingCardinal); ok {
		return m.Reverse(ctx, c.Value)
	}
	return compass.DirectionNorth, nil
}

func (m myCompass) Exchange(ctx context.Context, s compass.Shipment) (compass.Shipment, error) {
	if m.calls != nil {
		*m.calls++
	}
	if m.invalidResult != nil {
		if err := s.Item.Drop(ctx); err != nil {
			return compass.Shipment{}, err
		}
		return compass.Shipment{Item: m.invalidResult, Bearings: []compass.Bearing{compass.BearingCardinal{Value: 4}}}, nil
	}
	return s, nil
}

type compassToken struct{}

func (compassToken) Value(context.Context) (uint32, error) { return 42, nil }

func (m myCompass) Reverse(ctx context.Context, d compass.Direction) (compass.Direction, error) {
	if m.calls != nil {
		*m.calls++
	}
	if m.invalidFlatResult {
		return compass.Direction(4), nil
	}
	switch d {
	case compass.DirectionNorth:
		return compass.DirectionSouth, nil
	case compass.DirectionSouth:
		return compass.DirectionNorth, nil
	case compass.DirectionEast:
		return compass.DirectionWest, nil
	case compass.DirectionWest:
		return compass.DirectionEast, nil
	}
	return d, nil
}

func TestCompass_EnumRoundTrip(t *testing.T) {
	ctx := context.Background()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)

	fac, err := compass.NewFactory(ctx, e)
	if err != nil {
		t.Fatalf("NewFactory: %v", err)
	}
	defer fac.Close(ctx)

	hostInst, err := fac.NewInstance(ctx, myCompass{}, nil)
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	defer hostInst.Close(ctx)

	importerWAT := `(component
  (import "h" (instance $h
    (type $dir (enum "north" "south" "east" "west"))
    (export "direction" (type $d (eq $dir)))
    (export "reverse" (func (param "d" $d) (result $d)))
  ))
  (alias export $h "reverse" (func $r))
  (export "reverse" (func $r))
)`
	bin := watToBinary(t, importerWAT)
	comp, err := e.LoadComponent(ctx, bytes.NewReader(bin))
	if err != nil {
		t.Fatalf("LoadComponent: %v", err)
	}
	inst, err := comp.Instantiate(ctx, wacogo.WithInstanceImport("h", hostInst.Core()))
	if err != nil {
		t.Fatalf("Instantiate importer: %v", err)
	}
	defer inst.Close(ctx)

	fn := inst.ExportedFunc("reverse")

	cases := []struct {
		in, want uint32 // discriminant values
	}{
		{0, 1}, // north → south
		{1, 0}, // south → north
		{2, 3}, // east → west
		{3, 2}, // west → east
	}
	for _, c := range cases {
		got, err := fn.Call(ctx, wacogo.NewValEnum(c.in))
		if err != nil {
			t.Fatalf("Call(%d): %v", c.in, err)
		}
		e := got[0].(*wacogo.ValEnum)
		if e.Discriminant() != c.want {
			t.Errorf("Reverse(%d) = %d, want %d", c.in, e.Discriminant(), c.want)
		}
	}
}

func TestCompassRejectsInvalidEnum(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	fac, err := compass.NewFactory(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer fac.Close(ctx)
	for _, invalid := range []uint64{4, 256} {
		calls := 0
		h, err := fac.NewInstance(ctx, myCompass{calls: &calls}, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = host.LookupExport(h.Core(), "reverse").CallRaw(ctx, h, func(_, _ *host.CallContext, stack []uint64) error {
			stack[0] = invalid
			return nil
		}, func(_, _ *host.CallContext, _ []uint64) error {
			t.Error("returned a result for an invalid enum")
			return nil
		})
		h.Close(ctx)
		if calls != 0 {
			t.Fatalf("implementation called %d times", calls)
		}
		if err == nil || !strings.Contains(err.Error(), "invalid direction discriminant") {
			t.Fatalf("discriminant %d: error %v", invalid, err)
		}
	}
}

func TestCompassNestedEnumABIWidth(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	fac, err := compass.NewFactory(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer fac.Close(ctx)
	calls := 0
	h, err := fac.NewInstance(ctx, myCompass{calls: &calls}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	fn := host.LookupExport(h.Core(), "nested")
	err = fn.CallRaw(ctx, h, func(_, _ *host.CallContext, stack []uint64) error {
		stack[0] = 0
		stack[1] = 1<<32 | 2
		return nil
	}, func(_, _ *host.CallContext, stack []uint64) error {
		if stack[0] != uint64(compass.DirectionWest) {
			t.Errorf("unexpected result: %d", stack[0])
		}
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("nested enum: calls=%d, err=%v", calls, err)
	}
}

// An invalid enum after an own in a nested memory payload must not consume
// that own or execute the callee. A subsequent valid call still works.
func TestCompassRejectsInvalidGoArgumentsBeforeTransfer(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	fac, err := compass.NewFactory(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer fac.Close(ctx)
	calls := 0
	h, err := fac.NewInstance(ctx, myCompass{calls: &calls}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	w := compass.WrapInstance(h, h.Core())
	item := compass.NewTokenHandle(compassToken{})
	defer item.Drop(ctx)
	for _, b := range []compass.Bearing{compass.BearingCardinal{Value: 4}, &compass.BearingCardinal{Value: 255}} {
		_, err := w.Exchange(ctx, compass.Shipment{Item: item, Bearings: []compass.Bearing{b}})
		if err == nil || !strings.Contains(err.Error(), "invalid direction discriminant") {
			t.Fatalf("invalid Go argument: %v", err)
		}
		if _, ok := item.LocalImpl(); !ok || calls != 0 {
			t.Fatalf("invalid argument consumed own or called implementation: calls=%d", calls)
		}
	}
	if _, err := w.Reverse(ctx, 4); err == nil {
		t.Fatal("invalid flat Go argument accepted")
	}
	if got, err := w.Reverse(ctx, compass.DirectionNorth); err != nil || got != compass.DirectionSouth || calls != 1 {
		t.Fatalf("valid call after rejection: got=%v calls=%d err=%v", got, calls, err)
	}
}

func TestCompassRejectsInvalidGoResultBeforeTransfer(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	fac, err := compass.NewFactory(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer fac.Close(ctx)
	item := compass.NewTokenHandle(compassToken{})
	defer item.Drop(ctx)
	calls := 0
	h, err := fac.NewInstance(ctx, myCompass{calls: &calls, invalidResult: item}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	w := compass.WrapInstance(h, h.Core())
	arg := compass.NewTokenHandle(compassToken{})
	defer arg.Drop(ctx)
	_, err = w.Exchange(ctx, compass.Shipment{Item: arg})
	if err == nil || !strings.Contains(err.Error(), "invalid direction discriminant") || calls != 1 {
		t.Fatalf("invalid Go result: calls=%d err=%v", calls, err)
	}
	if _, ok := item.LocalImpl(); !ok {
		t.Fatal("invalid result consumed own")
	}
}

func TestCompassRejectsInvalidFlatGoResult(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	fac, err := compass.NewFactory(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	defer fac.Close(ctx)
	calls := 0
	h, err := fac.NewInstance(ctx, myCompass{calls: &calls, invalidFlatResult: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	w := compass.WrapInstance(h, h.Core())
	_, err = w.Reverse(ctx, compass.DirectionNorth)
	if err == nil || !strings.Contains(err.Error(), "invalid direction discriminant") || calls != 1 {
		t.Fatalf("invalid Go result: calls=%d err=%v", calls, err)
	}
}

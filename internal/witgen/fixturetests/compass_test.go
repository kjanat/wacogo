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
	calls *int
}

func (m myCompass) Nested(ctx context.Context, b compass.Bearing) (compass.Direction, error) {
	return m.Reverse(ctx, b.(compass.BearingCardinal).Value)
}

func (m myCompass) Reverse(ctx context.Context, d compass.Direction) (compass.Direction, error) {
	if m.calls != nil {
		*m.calls++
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

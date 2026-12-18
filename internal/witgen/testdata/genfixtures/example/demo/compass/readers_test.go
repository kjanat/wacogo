package compass

import (
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/internal/core"
	"github.com/kjanat/wacogo/internal/wasm"
	"github.com/kjanat/wazero"
)

// These tests invoke generated readers directly, without runtime preflight.
func TestGeneratedFlatEnumReader(t *testing.T) {
	ty := wacogo.TypeVariant{}
	for _, tc := range []struct {
		slot  uint64
		valid bool
	}{
		{0, true}, {3, true}, {1<<32 | 3, true}, {4, false}, {256, false}, {1<<32 | 4, false},
	} {
		got, err := toGoFlatBearing(t.Context(), nil, nil, ty, []uint64{0, tc.slot})
		if tc.valid {
			if err != nil || got != (BearingCardinal{Value: Direction(uint32(tc.slot))}) {
				t.Fatalf("slot %d: got=%v err=%v", tc.slot, got, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "invalid direction discriminant") {
			t.Fatalf("slot %d: expected enum error, got %v", tc.slot, err)
		}
	}
}

func TestGeneratedMemoryEnumReaders(t *testing.T) {
	ty := wacogo.TypeVariant{}
	r := wazero.NewRuntime(t.Context())
	defer r.Close(t.Context())
	var mb wasm.ModuleBuilder
	mb.AddMemory(1, 0)
	mb.AddExportMemory("memory", 0)
	mod, err := r.Instantiate(t.Context(), mb.Encode())
	if err != nil {
		t.Fatal(err)
	}
	mem := mod.Memory()
	cc := core.NewCallContext(nil, nil, mem, nil)
	for _, disc := range []byte{0, 3, 4, 255} {
		if !mem.WriteByte(8, disc) {
			t.Fatal("write test discriminant")
		}
		for _, reader := range []struct {
			name string
			read func() (Bearing, error)
		}{
			{"host argument", func() (Bearing, error) { return toGoMemBearing(t.Context(), cc, nil, ty, 0) }},
			{"wrapper result", func() (Bearing, error) { return liftMemBearing(t.Context(), nil, cc, nil, nil, ty, 0) }},
		} {
			got, err := reader.read()
			if disc < 4 {
				if err != nil || got != (BearingCardinal{Value: Direction(disc)}) {
					t.Fatalf("%s: disc %d: got=%v err=%v", reader.name, disc, got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "invalid direction discriminant") {
				t.Fatalf("%s: disc %d: expected enum error, got %v", reader.name, disc, err)
			}
		}
	}
}

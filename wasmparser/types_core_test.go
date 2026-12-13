package wasmparser

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadCoreFunctionSubtype(t *testing.T) {
	for _, tt := range []struct {
		name   string
		prefix []byte
	}{
		{"final", []byte{0x4f}},
		{"non-final", []byte{0x00, 0x50}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// A subtype wrapper without an explicit supertype still describes a signature.
			input := append(bytes.Clone(tt.prefix), 0, 0x60, 0, 0)
			if ft, err := readCoreType(NewBinaryReader(bytes.NewReader(input))); err != nil {
				t.Fatal(err)
			} else if _, ok := ft.(*CoreFuncType); !ok {
				t.Fatalf("expected a function type, got %T", ft)
			}

			input = append(bytes.Clone(tt.prefix), 1, 0, 0x60, 0, 0)
			if _, err := readCoreType(NewBinaryReader(bytes.NewReader(input))); err == nil ||
				!strings.Contains(err.Error(), "core function subtypes with explicit supertypes are not supported") {
				t.Fatalf("expected unsupported supertype error, got %v", err)
			}
		})
	}
}

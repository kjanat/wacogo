package wasmparser

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func validateWithAllFeatures(t *testing.T, wat string) error {
	t.Helper()
	vp := NewValidatingParser(bytes.NewReader(wat2wasm(t, wat)), AllFeatures())
	for {
		if _, err := vp.Next(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

func TestMapKeyTypes(t *testing.T) {
	for name, tc := range map[string]struct {
		wat     string
		wantErr string
	}{
		"primitive alias":     {`(component (type $s string) (type (map $s u8)))`, ""},
		"non-primitive alias": {`(component (type $l (list u8)) (type (map $l u8)))`, "invalid map key type"},
		"float":               {`(component (type (map f64 u8)))`, "invalid map key type"},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateWithAllFeatures(t, tc.wat)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("want valid: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("got %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestMapValueTypesRejectHandles(t *testing.T) {
	for name, wat := range map[string]string{
		"error-context":       `(component (type (map u8 error-context)))`,
		"error-context alias": `(component (type $e error-context) (type (map u8 $e)))`,
		"own in variant":      `(component (type $r (resource (rep i32))) (type $v (variant (case "a" (own $r)))) (type (map u8 $v)))`,
		"own in list":         `(component (type $r (resource (rep i32))) (type $l (list (own $r))) (type (map u8 $l)))`,
		"own in result error": `(component (type $r (resource (rep i32))) (type $x (result (error (own $r)))) (type (map u8 $x)))`,
		"own in result ok":    `(component (type $r (resource (rep i32))) (type $x (result (own $r))) (type (map u8 $x)))`,
	} {
		t.Run(name, func(t *testing.T) {
			err := validateWithAllFeatures(t, wat)
			if err == nil || !strings.Contains(err.Error(), "map value type cannot contain a handle") {
				t.Fatalf("got %v", err)
			}
		})
	}
	for name, wat := range map[string]string{
		"variant without handles": `(component (type $v (variant (case "a") (case "b" u32))) (type (map u8 $v)))`,
		"result without handles":  `(component (type $x (result u32 (error string))) (type (map u8 $x)))`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateWithAllFeatures(t, wat); err != nil {
				t.Fatalf("want valid: %v", err)
			}
		})
	}
}

func TestMapTypeDecodingRejectsTruncatedInput(t *testing.T) {
	for name, data := range map[string][]byte{
		"no key":   {0x63},
		"no value": {0x63, 0x73},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readComponentDefinedType(NewBinaryReader(bytes.NewReader(data)))
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("got %v", err)
			}
		})
	}
	mt, err := readComponentDefinedType(NewBinaryReader(bytes.NewReader([]byte{0x63, 0x73, 0x79})))
	if err != nil {
		t.Fatal(err)
	}
	if got := mt.(*MapType); got.Key != PrimString || got.Value != PrimU32 {
		t.Fatalf("decoded %+v", got)
	}
}

func TestMapTypeRejectsUnknownTypeIndices(t *testing.T) {
	for name, wat := range map[string]string{
		"key":   `(component (type (map 5 u8)))`,
		"value": `(component (type (map u8 5)))`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateWithAllFeatures(t, wat); err == nil {
				t.Fatal("want an unknown type index rejected")
			}
		})
	}
}

func TestMapValueTypesWithoutHandles(t *testing.T) {
	for name, wat := range map[string]string{
		"enum":  `(component (type $e (enum "a" "b")) (type (map u8 $e)))`,
		"flags": `(component (type $f (flags "a" "b")) (type (map u8 $f)))`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateWithAllFeatures(t, wat); err != nil {
				t.Fatalf("want valid: %v", err)
			}
		})
	}
}

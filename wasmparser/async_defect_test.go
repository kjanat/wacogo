package wasmparser

import (
	"bytes"
	"io"
	"testing"
)

func TestThreadIndexRequiresThreadingFeature(t *testing.T) {
	component := []byte("\x00asm\x0d\x00\x01\x00\x08\x02\x01\x26")
	validate := func(fs FeatureSet) error {
		vp := NewValidatingParser(bytes.NewReader(component), fs)
		for {
			if _, err := vp.Next(); err == io.EOF {
				return nil
			} else if err != nil {
				return err
			}
		}
	}
	if err := validate(AllFeatures()); err != nil {
		t.Fatalf("thread.index rejected with every feature enabled: %v", err)
	}
	asyncOnly := DefaultFeatures()
	asyncOnly[FeatureAsync] = struct{}{}
	if err := validate(asyncOnly); err == nil {
		t.Fatal("thread.index accepted without FeatureThreads")
	}
}

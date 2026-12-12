package wacogo_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
)

func TestWithMapTypesAcceptsMapTypes(t *testing.T) {
	component := []byte("\x00asm\x0d\x00\x01\x00\x07\x04\x01\x63\x73\x79")
	ctx := context.Background()

	engine := wacogo.NewEngine(ctx)
	defer engine.Close(ctx)
	if _, err := engine.LoadComponent(ctx, bytes.NewReader(component)); err == nil || !strings.Contains(err.Error(), "`map` requires the component model map feature") {
		t.Fatalf("default engine: got %v", err)
	}

	mapEngine := wacogo.NewEngine(ctx, wacogo.WithMapTypes())
	defer mapEngine.Close(ctx)
	if _, err := mapEngine.LoadComponent(ctx, bytes.NewReader(component)); err != nil {
		t.Fatalf("map engine: %v", err)
	}
}

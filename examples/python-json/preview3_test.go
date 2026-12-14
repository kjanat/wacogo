package main

import (
	"os"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
)

func TestPythonJSONPreview3(t *testing.T) {
	path := os.Getenv("PYTHON_JSON_P3_COMPONENT")
	if path == "" {
		t.Skip("set PYTHON_JSON_P3_COMPONENT to the wasm32-wasip3 guest")
	}
	guest, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer engine.Close(ctx)
	component, err := engine.LoadComponent(ctx, guest)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	defer component.Close(ctx)
	hasWASI := false
	for _, imp := range component.Imports() {
		if !strings.HasPrefix(imp.Name, "wasi:") {
			continue
		}
		hasWASI = true
		if !strings.HasSuffix(imp.Name, "@0.3.0") {
			t.Fatalf("unexpected WASI version: %s", imp.Name)
		}
	}
	if !hasWASI {
		t.Fatal("expected an unstubbed WASIp3 component")
	}

	world, err := wasi.NewPreview3World(ctx, engine, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer world.Close(ctx)
	instance, err := component.Instantiate(ctx, world.Imports()...)
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close(ctx)
	iface := instance.ExportedInstance(formatterInterface)
	if iface == nil {
		t.Fatalf("missing exported interface %q", formatterInterface)
	}
	format := iface.ExportedFunc("format-json")
	if format == nil {
		t.Fatal("missing format-json export")
	}
	if !format.Type().Async || !format.AsyncLift() {
		t.Fatal("expected an async format-json export with an async lift")
	}
	if err := checkFormatter(t, func(source []byte) ([]byte, error) {
		return formatJSON(ctx, format, source)
	}); err != nil {
		t.Fatal(err)
	}
}

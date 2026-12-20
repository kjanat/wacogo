package wacogo_test

import (
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wazero"
)

func TestNewEngineWithRuntimeConfig(t *testing.T) {
	ctx := t.Context()
	cfg := wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(1)
	// A core module with one memory whose minimum is two pages.
	module := []byte{0, 'a', 's', 'm', 1, 0, 0, 0, 5, 3, 1, 0, 2}
	e := wacogo.NewEngineWithRuntimeConfig(ctx, cfg, wacogo.WithAsync())
	t.Cleanup(func() { _ = e.Close(ctx) })
	if !e.AsyncEnabled() {
		t.Fatal("engine options were not applied")
	}
	if _, err := e.WazeroRuntime().CompileModule(ctx, module); err == nil {
		t.Fatal("runtime ignored the configured memory limit")
	}

	replacement := cfg.WithMemoryLimitPages(2)
	overridden := wacogo.NewEngineWithRuntimeConfig(ctx, cfg, wacogo.WithRuntimeConfig(replacement))
	t.Cleanup(func() { _ = overridden.Close(ctx) })
	if _, err := overridden.WazeroRuntime().CompileModule(ctx, module); err != nil {
		t.Fatalf("runtime config option did not override the supplied config: %v", err)
	}
}

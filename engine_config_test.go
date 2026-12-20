package wacogo_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wazero"
)

// A core module with one memory whose minimum is two pages.
var coreModuleWithTwoPageMemory = []byte{0, 'a', 's', 'm', 1, 0, 0, 0, 5, 3, 1, 0, 2}

func TestNewEngineWithRuntimeConfigBuildsTheRuntimeOnTheSuppliedConfig(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngineWithRuntimeConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(1), wacogo.WithAsync())
	t.Cleanup(func() { _ = engine.Close(ctx) })
	if !engine.AsyncEnabled() {
		t.Fatal("engine options were not applied")
	}
	if _, err := engine.WazeroRuntime().CompileModule(ctx, coreModuleWithTwoPageMemory); err == nil {
		t.Fatal("runtime ignored the memory limit of the supplied config")
	}
}

func TestNewEngineAppliesTheWithRuntimeConfigOption(t *testing.T) {
	ctx := t.Context()
	engine := wacogo.NewEngine(ctx, wacogo.WithRuntimeConfig(wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(1)))
	t.Cleanup(func() { _ = engine.Close(ctx) })
	if _, err := engine.WazeroRuntime().CompileModule(ctx, coreModuleWithTwoPageMemory); err == nil {
		t.Fatal("runtime ignored the memory limit of the WithRuntimeConfig option")
	}
}

func TestNewEngineWithRuntimeConfigPanicsOnInvalidConfigArguments(t *testing.T) {
	for _, tc := range []struct {
		name          string
		runtimeConfig wazero.RuntimeConfig
		options       []wacogo.EngineOption
		wantPanic     string
	}{
		{
			name:      "nil runtime config",
			wantPanic: "wacogo: NewEngineWithRuntimeConfig requires a non-nil wazero.RuntimeConfig",
		},
		{
			name:          "WithRuntimeConfig option",
			runtimeConfig: wazero.NewRuntimeConfigInterpreter(),
			options:       []wacogo.EngineOption{wacogo.WithRuntimeConfig(wazero.NewRuntimeConfigInterpreter())},
			wantPanic:     "wacogo: NewEngineWithRuntimeConfig takes its wazero.RuntimeConfig as a parameter and rejects the WithRuntimeConfig option",
		},
		{
			name:          "WithRuntimeConfig option with a nil config",
			runtimeConfig: wazero.NewRuntimeConfigInterpreter(),
			options:       []wacogo.EngineOption{wacogo.WithRuntimeConfig(nil)},
			wantPanic:     "wacogo: NewEngineWithRuntimeConfig takes its wazero.RuntimeConfig as a parameter and rejects the WithRuntimeConfig option",
		},
		{
			name:          "WithRuntimeConfig option overridden by a later nil one",
			runtimeConfig: wazero.NewRuntimeConfigInterpreter(),
			options:       []wacogo.EngineOption{wacogo.WithRuntimeConfig(wazero.NewRuntimeConfigInterpreter()), wacogo.WithRuntimeConfig(nil)},
			wantPanic:     "wacogo: NewEngineWithRuntimeConfig takes its wazero.RuntimeConfig as a parameter and rejects the WithRuntimeConfig option",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if got := recover(); got != tc.wantPanic {
					t.Fatalf("panic = %v, want %q", got, tc.wantPanic)
				}
			}()
			engine := wacogo.NewEngineWithRuntimeConfig(t.Context(), tc.runtimeConfig, tc.options...)
			_ = engine.Close(t.Context())
		})
	}
}

func TestDefaultRuntimeCoreFeaturesRunTheDefaultConfigFeatureSet(t *testing.T) {
	ctx := t.Context()
	// A core module whose global initializer uses the extended-const i32.add.
	module := []byte{
		0, 'a', 's', 'm', 1, 0, 0, 0,
		6, 9, 1, 0x7f, 0, 0x41, 1, 0x41, 2, 0x6a, 0x0b,
	}
	for name, runtimeConfig := range map[string]wazero.RuntimeConfig{
		"DefaultRuntimeConfig":                        wacogo.DefaultRuntimeConfig(),
		"interpreter with DefaultRuntimeCoreFeatures": wazero.NewRuntimeConfigInterpreter().WithCoreFeatures(wacogo.DefaultRuntimeCoreFeatures),
	} {
		engine := wacogo.NewEngineWithRuntimeConfig(ctx, runtimeConfig)
		if _, err := engine.WazeroRuntime().CompileModule(ctx, module); err != nil {
			t.Errorf("%s rejected an extended-const global: %v", name, err)
		}
		_ = engine.Close(ctx)
	}
	plain := wacogo.NewEngineWithRuntimeConfig(ctx, wazero.NewRuntimeConfigInterpreter())
	t.Cleanup(func() { _ = plain.Close(ctx) })
	if _, err := plain.WazeroRuntime().CompileModule(ctx, module); err == nil {
		t.Fatal("interpreter without DefaultRuntimeCoreFeatures accepted an extended-const global")
	}
}

func TestEngineConstructorsLinkOnlyTheWazeroEnginesTheirConfigSelects(t *testing.T) {
	if testing.Short() {
		t.Skip("builds three linux/arm64 programs")
	}
	const (
		compiler    = "github.com/kjanat/wazero/internal/engine/wazevo.NewEngine"
		interpreter = "github.com/kjanat/wazero/internal/engine/interpreter.NewEngine"
		program     = `package main

import (
	"context"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wazero"
)

func main() {
	ctx := context.Background()
	engine := ENGINE
	if err := engine.Close(ctx); err != nil {
		panic(err)
	}
}
`
	)
	for _, tc := range []struct {
		name                            string
		engine                          string
		linksCompiler, linksInterpreter bool
	}{
		{
			name:             "NewEngineWithRuntimeConfig on the interpreter",
			engine:           "wacogo.NewEngineWithRuntimeConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithCoreFeatures(wacogo.DefaultRuntimeCoreFeatures))",
			linksInterpreter: true,
		},
		{
			name:          "NewEngineWithRuntimeConfig on the compiler",
			engine:        "wacogo.NewEngineWithRuntimeConfig(ctx, wazero.NewRuntimeConfigCompiler().WithCoreFeatures(wacogo.DefaultRuntimeCoreFeatures))",
			linksCompiler: true,
		},
		{
			name:             "NewEngine with an interpreter WithRuntimeConfig option",
			engine:           "wacogo.NewEngine(ctx, wacogo.WithRuntimeConfig(wazero.NewRuntimeConfigInterpreter()))",
			linksCompiler:    true,
			linksInterpreter: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "main.go")
			binary := filepath.Join(dir, "embedder")
			if err := os.WriteFile(source, []byte(strings.Replace(program, "ENGINE", tc.engine, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-o", binary, source)
			build.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0", "GOFLAGS=")
			if output, err := build.CombinedOutput(); err != nil {
				t.Fatalf("go build: %v\n%s", err, output)
			}
			output, err := exec.CommandContext(t.Context(), "go", "tool", "nm", binary).CombinedOutput()
			if err != nil {
				t.Fatalf("go tool nm: %v\n%s", err, output)
			}
			symbols := make(map[string]bool)
			for line := range strings.SplitSeq(string(output), "\n") {
				if fields := strings.Fields(line); len(fields) == 3 {
					symbols[fields[2]] = true
				}
			}
			for _, want := range []struct {
				symbol string
				linked bool
			}{{compiler, tc.linksCompiler}, {interpreter, tc.linksInterpreter}} {
				if got := symbols[want.symbol]; got != want.linked {
					t.Errorf("%s linked = %t, want %t", want.symbol, got, want.linked)
				}
			}
		})
	}
}

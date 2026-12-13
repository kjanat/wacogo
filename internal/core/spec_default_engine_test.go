package core_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kjanat/wacogo/internal/core"
	"github.com/kjanat/wacogo/internal/spectest"
)

// These assertions use async or thread constructs outside test/async. The
// skip manifest listed them before WithAsyncThreads became the spec engine.
var asyncOnlySpecAssertions = map[string][]int{
	"binary/binary.wast":       {557, 744, 755, 994, 1178, 1187, 1198, 1220, 1242, 1251, 1260, 1269, 1278, 1287},
	"validation/indicies.wast": {236, 251, 267},
	"validation/map.wast":      {3, 58, 62, 66},
	"values/post-return.wast":  append(append([]int{4}, specLineRange(213, 272)...), 276, 308, 309, 350, 374),
	"values/variants.wast":     {83, 183, 184, 185, 186},
}

func specLineRange(first, last int) []int {
	lines := make([]int, 0, last-first+1)
	for line := first; line <= last; line++ {
		lines = append(lines, line)
	}
	return lines
}

func isAsyncSpecFile(f spectest.File) bool {
	return f.Source == spectest.SourceSpec && strings.HasPrefix(f.Rel, "async/")
}

func planDefaultEngineSpecFiles(t *testing.T) ([]spectest.File, *spectest.SkipManifest) {
	t.Helper()
	layout, err := spectest.Discover()
	if err != nil {
		t.Fatalf("discover testdata layout: %v", err)
	}
	manifest, err := spectest.LoadSkipManifest(layout.ManifestPath)
	if err != nil {
		t.Fatalf("load skip manifest: %v", err)
	}
	files, err := layout.Plan(manifest)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := spectest.CheckFixturesExist(files); err != nil {
		t.Fatal(err)
	}
	return files, manifest
}

func readSpecFixture(t *testing.T, f spectest.File) specJSON {
	t.Helper()
	data, err := os.ReadFile(f.FixtureJSON)
	if err != nil {
		t.Fatal(err)
	}
	var spec specJSON
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestSpecConformanceOnDefaultEngine(t *testing.T) {
	files, manifest := planDefaultEngineSpecFiles(t)
	ran := 0
	for _, f := range files {
		if isAsyncSpecFile(f) {
			continue
		}
		t.Run(fmt.Sprintf("%s/%s", f.Source, strings.TrimSuffix(f.Rel, ".wast")), func(t *testing.T) {
			if f.SkipReason != "" {
				t.Skip(f.SkipReason)
			}
			spec := readSpecFixture(t, f)
			ctx := context.Background()
			engine := core.NewEngine(ctx, core.WithMapTypes())
			defer engine.Close(ctx)
			hostOpts, err := buildSpecHost(ctx, engine)
			if err != nil {
				t.Fatalf("build host harness: %v", err)
			}
			state := &specTestState{
				t:              t,
				ctx:            ctx,
				engine:         engine,
				definitions:    make(map[string]*core.Component),
				importOpts:     hostOpts,
				namedInstances: make(map[string]*core.ComponentInstance),
			}
			for i, cmd := range spec.Commands {
				t.Run(fmt.Sprintf("%s-%d-line%d", cmd.Type, i, cmd.Line), func(t *testing.T) {
					if f.Source == spectest.SourceSpec {
						if reason := manifest.AssertionSkip(f.Rel, cmd.Line); reason != "" {
							t.Skip(reason)
						}
						if slices.Contains(asyncOnlySpecAssertions[f.Rel], cmd.Line) {
							t.Skip("uses async or thread constructs")
						}
					}
					state.dispatch(t, f.FixtureWasmDir, cmd)
				})
			}
		})
		ran++
	}
	if ran == 0 {
		t.Fatal("no synchronous spec files planned")
	}
}

func TestAsyncSpecFilesRejectedOnDefaultEngine(t *testing.T) {
	files, _ := planDefaultEngineSpecFiles(t)
	ran := 0
	for _, f := range files {
		if !isAsyncSpecFile(f) || f.SkipReason != "" {
			continue
		}
		ran++
		t.Run(strings.TrimSuffix(f.Rel, ".wast"), func(t *testing.T) {
			spec := readSpecFixture(t, f)
			ctx := context.Background()
			engine := core.NewEngine(ctx, core.WithMapTypes())
			defer engine.Close(ctx)
			modules, rejected := 0, 0
			for _, cmd := range spec.Commands {
				if cmd.Type != "module" && cmd.Type != "module_definition" || cmd.Filename == "" {
					continue
				}
				modules++
				data, err := os.ReadFile(filepath.Join(f.FixtureWasmDir, cmd.Filename))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := engine.LoadComponent(ctx, bytes.NewReader(data)); err != nil {
					if msg := err.Error(); !strings.Contains(msg, "the component model") || !strings.Contains(msg, "feature") {
						t.Fatalf("line %d: rejected for a reason other than a feature gate: %v", cmd.Line, err)
					}
					rejected++
				}
			}
			if modules == 0 {
				t.Skip("no binary modules")
			}
			if rejected == 0 {
				t.Fatalf("all %d modules loaded without WithAsync", modules)
			}
		})
	}
	if ran == 0 {
		t.Fatal("no async spec files planned")
	}
}

package core_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kjanat/wacogo/internal/core"
	"github.com/kjanat/wacogo/internal/spectest"
	"github.com/kjanat/wacogo/wasmparser"
)

// --- JSON types for wasm-tools json-from-wast output ---

type specJSON struct {
	SourceFilename string        `json:"source_filename"`
	Commands       []specCommand `json:"commands"`
}

type specCommand struct {
	Type       string      `json:"type"`
	Line       int         `json:"line"`
	Filename   string      `json:"filename,omitempty"`
	ModuleType string      `json:"module_type,omitempty"`
	Text       string      `json:"text,omitempty"`
	Name       string      `json:"name,omitempty"`
	Action     *specAction `json:"action,omitempty"`
	Expected   []specValue `json:"expected,omitempty"`

	// module_instance fields
	Instance string `json:"instance,omitempty"`
	Module   string `json:"module,omitempty"`
}

type specAction struct {
	Type   string      `json:"type"`
	Module string      `json:"module,omitempty"`
	Field  string      `json:"field"`
	Args   []specValue `json:"args,omitempty"`
}

type specValue struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// --- Test runner state ---

type specTestState struct {
	t      *testing.T
	ctx    context.Context
	engine *core.Engine

	// Named module definitions (not yet instantiated)
	definitions map[string]*core.Component

	// importOpts is the accumulated list of core.InstantiateOption values
	// satisfying any import by name that the spec suite may require.
	// Seeded by buildSpecHost; extended whenever a test instantiates a
	// named component that subsequent components might import.
	importOpts []core.InstantiateOption

	// namedInstances maps a wast-declared name to its instantiated
	// core.ComponentInstance. Used by assert_return / assert_trap etc. to
	// locate the instance whose exported function to invoke.
	namedInstances map[string]*core.ComponentInstance

	// lastComponent is the most recently loaded anonymous module that
	// has not yet been instantiated. Parser-only files (e.g. wasm-tools/)
	// frequently declare modules whose imports cannot be satisfied, so
	// instantiation is deferred until a runtime assertion needs it.
	lastComponent *core.Component

	// lastInstance is the most recently instantiated module, named or
	// anonymous. Cleared whenever a new module directive is processed.
	lastInstance *core.ComponentInstance

	// A later entry can fail because an earlier trap poisoned this instance.
	// Keep the verified cause so an unrelated failure cannot satisfy it.
	traps map[*core.ComponentInstance]error
}

// Keep the default engine under test. Some upstream fixtures outside the
// async directory mix proposals with synchronous components in one file.
func specEngineOptions(rel string) []core.EngineOption {
	var opts []core.EngineOption
	switch rel {
	case "binary/binary.wast", "validation/map.wast", "values/concat.wast", "parser/map-types.wast":
		opts = append(opts, core.WithMapTypes())
	}
	switch rel {
	case "binary/binary.wast", "validation/indicies.wast", "values/post-return.wast":
		opts = append(opts, core.WithAsyncThreads())
	case "validation/map.wast", "values/variants.wast":
		opts = append(opts, core.WithAsync())
	default:
		if strings.HasPrefix(rel, "async/") {
			opts = append(opts, core.WithAsyncThreads())
		}
	}
	return opts
}

func TestSpecConformance(t *testing.T) {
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

	var ranFiles, ranAsserts, skippedFiles, skippedAsserts atomic.Int64
	for _, f := range files {
		runName := fmt.Sprintf("%s/%s", f.Source, strings.TrimSuffix(f.Rel, ".wast"))
		t.Run(runName, func(t *testing.T) {
			if f.SkipReason != "" {
				skippedFiles.Add(1)
				t.Skip(f.SkipReason)
				return
			}
			ranFiles.Add(1)

			data, err := os.ReadFile(f.FixtureJSON)
			if err != nil {
				t.Fatal(err)
			}
			var spec specJSON
			if err := json.Unmarshal(data, &spec); err != nil {
				t.Fatal(err)
			}

			ctx := context.Background()
			engine := core.NewEngine(ctx, specEngineOptions(f.Rel)...)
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
				testName := fmt.Sprintf("%s-%d-line%d", cmd.Type, i, cmd.Line)
				t.Run(testName, func(t *testing.T) {
					if f.Source == spectest.SourceSpec {
						if reason := manifest.AssertionSkip(f.Rel, cmd.Line); reason != "" {
							skippedAsserts.Add(1)
							t.Skip(reason)
							return
						}
					}
					ranAsserts.Add(1)
					state.dispatch(t, f.FixtureWasmDir, cmd)
				})
			}
		})
	}
	t.Logf("core spec coverage: %d files run, %d assertions ran, %d files whole-skipped, %d assertions skipped",
		ranFiles.Load(), ranAsserts.Load(), skippedFiles.Load(), skippedAsserts.Load())
}

func (s *specTestState) dispatch(t *testing.T, wasmDir string, cmd specCommand) {
	switch cmd.Type {
	case "module":
		s.handleModule(t, wasmDir, cmd)
	case "module_definition":
		s.handleModuleDefinition(t, wasmDir, cmd)
	case "module_instance":
		s.handleModuleInstance(t, cmd)
	case "assert_return", "action":
		s.handleAssertReturn(t, cmd)
	case "assert_trap":
		s.handleAssertTrap(t, cmd)
	case "assert_invalid":
		s.handleAssertInvalid(t, wasmDir, cmd)
	case "assert_malformed":
		s.handleAssertMalformed(t, wasmDir, cmd)
	case "assert_unlinkable":
		s.handleAssertUnlinkable(t, wasmDir, cmd)
	case "assert_uninstantiable":
		s.handleAssertUninstantiable(t, wasmDir, cmd)
	default:
		t.Fatalf("unsupported command type: %s", cmd.Type)
	}
}

func (s *specTestState) handleModule(t *testing.T, wasmDir string, cmd specCommand) {
	t.Helper()

	if cmd.Filename == "" {
		t.Skip("no filename")
	}

	data, err := os.ReadFile(filepath.Join(wasmDir, cmd.Filename))
	if err != nil {
		t.Fatalf("line %d: read wasm: %v", cmd.Line, err)
	}

	comp, err := s.engine.LoadComponent(s.ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("line %d: LoadComponent failed: %v", cmd.Line, err)
	}

	s.lastComponent = comp
	s.lastInstance = nil

	// Named modules are instantiated immediately so they can be wired into
	// importOpts for any subsequent component that imports them. Anonymous
	// modules are instantiated lazily on first runtime use, so parser-only
	// suites (wasm-tools/) don't fail on unsatisfiable imports.
	if cmd.Name != "" {
		inst, err := comp.Instantiate(s.ctx, s.importOpts...)
		if err != nil {
			t.Fatalf("line %d: Instantiate failed: %v", cmd.Line, err)
		}
		s.namedInstances[cmd.Name] = inst
		s.importOpts = append(s.importOpts, core.WithInstanceImport(cmd.Name, inst))
		s.lastInstance = inst
	}
}

// instantiateLast returns the lazy instance for the most recent anonymous
// module directive, instantiating it on first use. Returns nil if no module
// has been loaded yet.
func (s *specTestState) instantiateLast() (*core.ComponentInstance, error) {
	if s.lastInstance != nil {
		return s.lastInstance, nil
	}
	if s.lastComponent == nil {
		return nil, nil
	}
	inst, err := s.lastComponent.Instantiate(s.ctx, s.importOpts...)
	if err != nil {
		return nil, err
	}
	s.lastInstance = inst
	return inst, nil
}

func (s *specTestState) handleModuleDefinition(t *testing.T, wasmDir string, cmd specCommand) {
	t.Helper()

	if cmd.Filename == "" {
		t.Skip("no filename")
	}

	data, err := os.ReadFile(filepath.Join(wasmDir, cmd.Filename))
	if err != nil {
		t.Fatalf("line %d: read wasm: %v", cmd.Line, err)
	}

	comp, err := s.engine.LoadComponent(s.ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("line %d: LoadComponent failed: %v", cmd.Line, err)
	}

	// Nameless module_definitions are parser-only declarations (common in
	// wasm-tools/) — the .wast file just wants to verify the binary
	// parses+validates. Named module_definitions are stored for later
	// module_instance directives.
	if cmd.Name != "" {
		s.definitions[cmd.Name] = comp
	}
}

func (s *specTestState) handleModuleInstance(t *testing.T, cmd specCommand) {
	t.Helper()

	comp, ok := s.definitions[cmd.Module]
	if !ok {
		t.Fatalf("line %d: module_instance references undefined module %q", cmd.Line, cmd.Module)
		return
	}

	opts := s.importOpts

	inst, err := comp.Instantiate(s.ctx, opts...)
	if err != nil {
		t.Fatalf("line %d: Instantiate module %q as %q failed: %v", cmd.Line, cmd.Module, cmd.Instance, err)
	}

	s.lastInstance = inst
	if cmd.Instance != "" {
		s.namedInstances[cmd.Instance] = inst
		s.importOpts = append(s.importOpts, core.WithInstanceImport(cmd.Instance, inst))
	}
}

func (s *specTestState) handleAssertReturn(t *testing.T, cmd specCommand) {
	t.Helper()

	if cmd.Action == nil {
		t.Fatalf("line %d: assert_return without action", cmd.Line)
		return
	}

	if cmd.Action.Type != "invoke" {
		t.Fatalf("line %d: unsupported action type %q", cmd.Line, cmd.Action.Type)
		return
	}

	var inst *core.ComponentInstance
	if cmd.Action.Module != "" {
		var ok bool
		inst, ok = s.namedInstances[cmd.Action.Module]
		if !ok {
			t.Fatalf("line %d: assert_return references unknown module %q", cmd.Line, cmd.Action.Module)
			return
		}
	} else {
		var err error
		inst, err = s.instantiateLast()
		if err != nil {
			t.Fatalf("line %d: lazy Instantiate failed: %v", cmd.Line, err)
			return
		}
	}

	if inst == nil {
		t.Fatalf("line %d: assert_return but no component instance available (prior instantiation skipped)", cmd.Line)
		return
	}

	fn := inst.ExportedFunc(cmd.Action.Field)
	if fn == nil {
		t.Fatalf("line %d: exported function %q not found", cmd.Line, cmd.Action.Field)
		return
	}

	args, err := specValuesToVals(cmd.Action.Args, paramTypes(fn.Type()))
	if err != nil {
		t.Fatalf("line %d: unsupported arg type: %v", cmd.Line, err)
		return
	}

	results, err := fn.Call(s.ctx, args...)
	if err != nil {
		t.Fatalf("line %d: call %q failed (possibly unimplemented feature): %v", cmd.Line, cmd.Action.Field, err)
		return
	}

	if len(cmd.Expected) == 0 {
		return
	}

	expected, err := specValuesToVals(cmd.Expected, resultTypes(fn.Type()))
	if err != nil {
		t.Fatalf("line %d: unsupported expected type: %v", cmd.Line, err)
		return
	}

	if len(results) != len(expected) {
		t.Fatalf("line %d: %q returned %d values, expected %d (result count mismatch)", cmd.Line, cmd.Action.Field, len(results), len(expected))
		return
	}

	for i, exp := range expected {
		if !valEqual(results[i], exp) {
			t.Fatalf("line %d: %q result[%d]: got %v (%T), want %v (%T)",
				cmd.Line, cmd.Action.Field, i, results[i], results[i], exp, exp)
		}
	}
}

func (s *specTestState) handleAssertTrap(t *testing.T, cmd specCommand) {
	t.Helper()

	if cmd.Action == nil {
		t.Fatalf("line %d: assert_trap without action", cmd.Line)
		return
	}

	if cmd.Action.Type != "invoke" {
		t.Fatalf("line %d: unsupported action type %q", cmd.Line, cmd.Action.Type)
		return
	}

	var inst *core.ComponentInstance
	if cmd.Action.Module != "" {
		var ok bool
		inst, ok = s.namedInstances[cmd.Action.Module]
		if !ok {
			t.Fatalf("line %d: assert_trap references unknown module %q", cmd.Line, cmd.Action.Module)
			return
		}
	} else {
		var err error
		inst, err = s.instantiateLast()
		if err != nil {
			t.Fatalf("line %d: lazy Instantiate failed: %v", cmd.Line, err)
			return
		}
	}

	if inst == nil {
		t.Fatalf("line %d: assert_trap but no component instance available (prior instantiation skipped)", cmd.Line)
		return
	}

	fn := inst.ExportedFunc(cmd.Action.Field)
	if fn == nil {
		t.Fatalf("line %d: exported function %q not found", cmd.Line, cmd.Action.Field)
		return
	}

	args, err := specValuesToVals(cmd.Action.Args, paramTypes(fn.Type()))
	if err != nil {
		t.Fatalf("line %d: unsupported arg type: %v", cmd.Line, err)
		return
	}

	_, err = fn.Call(s.ctx, args...)
	if err == nil {
		t.Fatalf("line %d: expected trap calling %q, but succeeded (resource semantics not yet complete)", cmd.Line, cmd.Action.Field)
	}
	if cmd.Text == "cannot enter component instance" && strings.HasPrefix(err.Error(), "component instance unusable:") {
		// Enter wraps the cause directly. The first call may have joined
		// that cause with errors from cleanup.
		if cause := errors.Unwrap(err); cause != nil && errors.Is(s.traps[inst], cause) {
			return
		}
	}
	if cmd.Text != "" && !matchesTrap(err, cmd.Text) {
		t.Fatalf("line %d: trap error %q does not contain %q", cmd.Line, err.Error(), cmd.Text)
	}
	if s.traps == nil {
		s.traps = make(map[*core.ComponentInstance]error)
	}
	s.traps[inst] = err
}

func (s *specTestState) handleAssertInvalid(t *testing.T, wasmDir string, cmd specCommand) {
	t.Helper()

	if cmd.Filename == "" || cmd.ModuleType == "text" {
		t.Skip("text-only assert_invalid")
	}

	data, err := os.ReadFile(filepath.Join(wasmDir, cmd.Filename))
	if err != nil {
		t.Fatal(err)
	}

	var validationErr error
	vp := wasmparser.NewValidatingParser(bytes.NewReader(data), wasmparser.AllFeatures())
	for {
		_, err := vp.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			validationErr = err
			break
		}
	}

	if validationErr == nil {
		_, loadErr := s.engine.LoadComponent(s.ctx, bytes.NewReader(data))
		if loadErr != nil {
			validationErr = loadErr
		}
	}

	if validationErr == nil {
		t.Fatalf("line %d: expected validation error containing %q, but validation passed", cmd.Line, cmd.Text)
	}

	if cmd.Text != "" && !strings.Contains(validationErr.Error(), cmd.Text) {
		t.Fatalf("line %d: validation error %q does not contain expected %q", cmd.Line, validationErr.Error(), cmd.Text)
	}
}

func (s *specTestState) handleAssertMalformed(t *testing.T, wasmDir string, cmd specCommand) {
	t.Helper()

	if cmd.Filename == "" || cmd.ModuleType == "text" {
		t.Skip("text-only assert_malformed")
	}

	data, err := os.ReadFile(filepath.Join(wasmDir, cmd.Filename))
	if err != nil {
		t.Fatal(err)
	}

	var parseErr error
	for _, err := range wasmparser.ParseAll(bytes.NewReader(data)) {
		if err != nil {
			parseErr = err
			break
		}
	}
	if parseErr == nil {
		vp := wasmparser.NewValidatingParser(bytes.NewReader(data), wasmparser.AllFeatures())
		for {
			_, err := vp.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				parseErr = err
				break
			}
		}
	}
	if parseErr == nil {
		t.Fatalf("line %d: expected parse error containing %q, but succeeded", cmd.Line, cmd.Text)
	}
	if cmd.Text != "" && !strings.Contains(parseErr.Error(), cmd.Text) {
		t.Fatalf("line %d: parse error %q does not contain %q", cmd.Line, parseErr.Error(), cmd.Text)
	}
}

func (s *specTestState) handleAssertUnlinkable(t *testing.T, wasmDir string, cmd specCommand) {
	t.Helper()

	if cmd.Filename == "" {
		t.Skip("no filename")
	}

	data, err := os.ReadFile(filepath.Join(wasmDir, cmd.Filename))
	if err != nil {
		t.Fatal(err)
	}

	comp, err := s.engine.LoadComponent(s.ctx, bytes.NewReader(data))
	if err != nil {
		return
	}

	opts := s.importOpts

	_, instErr := comp.Instantiate(s.ctx, opts...)
	if instErr == nil {
		t.Fatalf("line %d: expected unlinkable error containing %q, but instantiation succeeded", cmd.Line, cmd.Text)
	}

	if cmd.Text != "" && !strings.Contains(instErr.Error(), cmd.Text) {
		t.Fatalf("line %d: unlinkable error %q does not contain expected %q", cmd.Line, instErr.Error(), cmd.Text)
	}
}

func (s *specTestState) handleAssertUninstantiable(t *testing.T, wasmDir string, cmd specCommand) {
	t.Helper()

	if cmd.Filename == "" {
		t.Skip("no filename")
	}

	data, err := os.ReadFile(filepath.Join(wasmDir, cmd.Filename))
	if err != nil {
		t.Fatal(err)
	}

	comp, err := s.engine.LoadComponent(s.ctx, bytes.NewReader(data))
	if err != nil {
		return
	}

	opts := s.importOpts

	_, instErr := comp.Instantiate(s.ctx, opts...)
	if instErr == nil {
		t.Fatalf("line %d: expected uninstantiable error containing %q, but succeeded", cmd.Line, cmd.Text)
	}

	if cmd.Text != "" && !strings.Contains(instErr.Error(), cmd.Text) {
		t.Fatalf("line %d: uninstantiable error %q does not contain expected %q", cmd.Line, instErr.Error(), cmd.Text)
	}
}

// --- Value conversion helpers ---

func paramTypes(ft *core.FuncType) []core.Type {
	types := make([]core.Type, len(ft.Params))
	for i, p := range ft.Params {
		types[i] = p.Type
	}
	return types
}

func resultTypes(ft *core.FuncType) []core.Type {
	types := make([]core.Type, len(ft.Results))
	for i, r := range ft.Results {
		types[i] = r.Type
	}
	return types
}

func specValuesToVals(svs []specValue, types []core.Type) ([]core.Val, error) {
	if len(svs) != len(types) {
		return nil, fmt.Errorf("%d values for %d types", len(svs), len(types))
	}
	vals := make([]core.Val, 0, len(svs))
	for i, sv := range svs {
		v, err := specValueToVal(sv, types[i])
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
	}
	return vals, nil
}

func specValueToVal(sv specValue, ty core.Type) (core.Val, error) {
	switch sv.Type {
	case "bool":
		var b bool
		if err := json.Unmarshal(sv.Value, &b); err != nil {
			return nil, fmt.Errorf("parse bool: %w", err)
		}
		return core.ValBool(b), nil

	case "u8":
		n, err := parseUintFromJSON(sv.Value)
		if err != nil {
			return nil, fmt.Errorf("parse u8: %w", err)
		}
		return core.ValU8(n), nil

	case "s8":
		n, err := parseIntFromJSON(sv.Value)
		if err != nil {
			return nil, fmt.Errorf("parse s8: %w", err)
		}
		return core.ValS8(n), nil

	case "u16":
		n, err := parseUintFromJSON(sv.Value)
		if err != nil {
			return nil, fmt.Errorf("parse u16: %w", err)
		}
		return core.ValU16(n), nil

	case "s16":
		n, err := parseIntFromJSON(sv.Value)
		if err != nil {
			return nil, fmt.Errorf("parse s16: %w", err)
		}
		return core.ValS16(n), nil

	case "u32":
		n, err := parseUintFromJSON(sv.Value)
		if err != nil {
			return nil, fmt.Errorf("parse u32: %w", err)
		}
		return core.ValU32(n), nil

	case "s32":
		n, err := parseIntFromJSON(sv.Value)
		if err != nil {
			return nil, fmt.Errorf("parse s32: %w", err)
		}
		return core.ValS32(n), nil

	case "u64":
		n, err := parseUintFromJSON(sv.Value)
		if err != nil {
			return nil, fmt.Errorf("parse u64: %w", err)
		}
		return core.ValU64(n), nil

	case "s64":
		n, err := parseIntFromJSON(sv.Value)
		if err != nil {
			return nil, fmt.Errorf("parse s64: %w", err)
		}
		return core.ValS64(n), nil

	case "f32":
		var s string
		if err := json.Unmarshal(sv.Value, &s); err != nil {
			return nil, fmt.Errorf("parse f32 string: %w", err)
		}
		bits, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("parse f32 bits: %w", err)
		}
		return core.ValF32(math.Float32frombits(uint32(bits))), nil

	case "f64":
		var s string
		if err := json.Unmarshal(sv.Value, &s); err != nil {
			return nil, fmt.Errorf("parse f64 string: %w", err)
		}
		bits, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse f64 bits: %w", err)
		}
		return core.ValF64(math.Float64frombits(bits)), nil

	case "char":
		var s string
		if err := json.Unmarshal(sv.Value, &s); err != nil {
			return nil, fmt.Errorf("parse char: %w", err)
		}
		runes := []rune(s)
		if len(runes) == 0 {
			return core.ValChar(0), nil
		}
		return core.ValChar(runes[0]), nil

	case "string":
		var s string
		if err := json.Unmarshal(sv.Value, &s); err != nil {
			return nil, fmt.Errorf("parse string: %w", err)
		}
		return core.ValString(s), nil

	case "list":
		var elem core.Type
		switch lt := ty.(type) {
		case core.TypeList:
			elem = lt.Elem
		case core.TypeMap:
			elem = core.TypeTuple{Types: []core.Type{lt.Key, lt.Value}}
		default:
			return nil, fmt.Errorf("list value for %T", ty)
		}
		var elems []specValue
		if err := json.Unmarshal(sv.Value, &elems); err != nil {
			return nil, fmt.Errorf("parse list: %w", err)
		}
		vals, err := specValuesToVals(elems, slices.Repeat([]core.Type{elem}, len(elems)))
		if err != nil {
			return nil, err
		}
		return core.NewValListOf(vals...), nil

	case "tuple":
		tt, ok := ty.(core.TypeTuple)
		if !ok {
			return nil, fmt.Errorf("tuple value for %T", ty)
		}
		var elems []specValue
		if err := json.Unmarshal(sv.Value, &elems); err != nil {
			return nil, fmt.Errorf("parse tuple: %w", err)
		}
		vals, err := specValuesToVals(elems, tt.Types)
		if err != nil {
			return nil, err
		}
		fields := make([]core.Field, len(vals))
		for i, v := range vals {
			fields[i] = core.Field{Name: strconv.Itoa(i), Val: v}
		}
		return core.NewValRecord(fields...), nil

	case "record":
		rt, ok := ty.(core.TypeRecord)
		if !ok {
			return nil, fmt.Errorf("record value for %T", ty)
		}
		var pairs [][2]json.RawMessage
		if err := json.Unmarshal(sv.Value, &pairs); err != nil {
			return nil, fmt.Errorf("parse record: %w", err)
		}
		if len(pairs) != len(rt.Fields) {
			return nil, fmt.Errorf("record value has %d fields, type has %d", len(pairs), len(rt.Fields))
		}
		fields := make([]core.Field, len(pairs))
		for i, pair := range pairs {
			var name string
			var field specValue
			if err := json.Unmarshal(pair[0], &name); err != nil {
				return nil, fmt.Errorf("parse record field name: %w", err)
			}
			if err := json.Unmarshal(pair[1], &field); err != nil {
				return nil, fmt.Errorf("parse record field %s: %w", name, err)
			}
			if name != rt.Fields[i].Name {
				return nil, fmt.Errorf("record field %d is %q, type has %q", i, name, rt.Fields[i].Name)
			}
			v, err := specValueToVal(field, rt.Fields[i].Type)
			if err != nil {
				return nil, err
			}
			fields[i] = core.Field{Name: name, Val: v}
		}
		return core.NewValRecord(fields...), nil

	case "variant":
		vt, ok := ty.(core.TypeVariant)
		if !ok {
			return nil, fmt.Errorf("variant value for %T", ty)
		}
		var variant struct {
			Case    string     `json:"case"`
			Payload *specValue `json:"payload"`
		}
		if err := json.Unmarshal(sv.Value, &variant); err != nil {
			return nil, fmt.Errorf("parse variant: %w", err)
		}
		i := slices.IndexFunc(vt.Cases, func(c core.CaseType) bool { return c.Name == variant.Case })
		if i < 0 {
			return nil, fmt.Errorf("variant has no case %q", variant.Case)
		}
		if variant.Payload == nil {
			return core.NewValVariant(uint32(i), nil), nil
		}
		payload, err := specValueToVal(*variant.Payload, vt.Cases[i].Payload)
		if err != nil {
			return nil, err
		}
		return core.NewValVariant(uint32(i), payload), nil

	case "enum":
		et, ok := ty.(core.TypeEnum)
		if !ok {
			return nil, fmt.Errorf("enum value for %T", ty)
		}
		var name string
		if err := json.Unmarshal(sv.Value, &name); err != nil {
			return nil, fmt.Errorf("parse enum: %w", err)
		}
		i := slices.Index(et.Cases, name)
		if i < 0 {
			return nil, fmt.Errorf("enum has no case %q", name)
		}
		return core.NewValEnum(uint32(i)), nil

	case "flags":
		ft, ok := ty.(core.TypeFlags)
		if !ok {
			return nil, fmt.Errorf("flags value for %T", ty)
		}
		var names []string
		if err := json.Unmarshal(sv.Value, &names); err != nil {
			return nil, fmt.Errorf("parse flags: %w", err)
		}
		for _, name := range names {
			if !slices.Contains(ft.Names, name) {
				return nil, fmt.Errorf("flags have no flag %q", name)
			}
		}
		return core.NewValFlags(ft.Names, names...), nil

	case "option":
		ot, ok := ty.(core.TypeOption)
		if !ok {
			return nil, fmt.Errorf("option value for %T", ty)
		}
		var inner *specValue
		if err := json.Unmarshal(sv.Value, &inner); err != nil {
			return nil, fmt.Errorf("parse option: %w", err)
		}
		if inner == nil {
			return core.ValOptionNone(), nil
		}
		v, err := specValueToVal(*inner, ot.Inner)
		if err != nil {
			return nil, err
		}
		return core.ValOptionSome(v), nil

	case "result":
		rt, ok := ty.(core.TypeResult)
		if !ok {
			return nil, fmt.Errorf("result value for %T", ty)
		}
		var result map[string]*specValue
		if err := json.Unmarshal(sv.Value, &result); err != nil {
			return nil, fmt.Errorf("parse result: %w", err)
		}
		if payload, ok := result["Ok"]; ok && len(result) == 1 {
			if payload == nil {
				return core.ValResultOk(nil), nil
			}
			v, err := specValueToVal(*payload, rt.Ok)
			if err != nil {
				return nil, err
			}
			return core.ValResultOk(v), nil
		}
		if payload, ok := result["Err"]; ok && len(result) == 1 {
			if payload == nil {
				return core.ValResultErr(nil), nil
			}
			v, err := specValueToVal(*payload, rt.Err)
			if err != nil {
				return nil, err
			}
			return core.ValResultErr(v), nil
		}
		return nil, fmt.Errorf("result value %s has neither Ok nor Err", sv.Value)

	default:
		return nil, fmt.Errorf("unsupported value type %q", sv.Type)
	}
}

func parseUintFromJSON(raw json.RawMessage) (uint64, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strconv.ParseUint(s, 10, 64)
	}
	var n uint64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, fmt.Errorf("cannot parse %q as uint", string(raw))
	}
	return n, nil
}

func parseIntFromJSON(raw json.RawMessage) (int64, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strconv.ParseInt(s, 10, 64)
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, fmt.Errorf("cannot parse %q as int", string(raw))
	}
	return n, nil
}

func valEqual(a, b core.Val) bool {
	switch av := a.(type) {
	case core.ValBool:
		bv, ok := b.(core.ValBool)
		return ok && av == bv
	case core.ValU8:
		bv, ok := b.(core.ValU8)
		return ok && av == bv
	case core.ValS8:
		bv, ok := b.(core.ValS8)
		return ok && av == bv
	case core.ValU16:
		bv, ok := b.(core.ValU16)
		return ok && av == bv
	case core.ValS16:
		bv, ok := b.(core.ValS16)
		return ok && av == bv
	case core.ValU32:
		bv, ok := b.(core.ValU32)
		return ok && av == bv
	case core.ValS32:
		bv, ok := b.(core.ValS32)
		return ok && av == bv
	case core.ValU64:
		bv, ok := b.(core.ValU64)
		return ok && av == bv
	case core.ValS64:
		bv, ok := b.(core.ValS64)
		return ok && av == bv
	case core.ValF32:
		bv, ok := b.(core.ValF32)
		if !ok {
			return false
		}
		if math.IsNaN(float64(av)) && math.IsNaN(float64(bv)) {
			return true
		}
		return av == bv
	case core.ValF64:
		bv, ok := b.(core.ValF64)
		if !ok {
			return false
		}
		if math.IsNaN(float64(av)) && math.IsNaN(float64(bv)) {
			return true
		}
		return av == bv
	case core.ValChar:
		bv, ok := b.(core.ValChar)
		return ok && av == bv
	case core.ValString:
		bv, ok := b.(core.ValString)
		return ok && av == bv
	case *core.ValList:
		bv, ok := b.(*core.ValList)
		if !ok || av.Len() != bv.Len() {
			return false
		}
		for i := range av.Len() {
			if !valEqual(av.Get(i), bv.Get(i)) {
				return false
			}
		}
		return true
	case *core.ValRecord:
		bv, ok := b.(*core.ValRecord)
		return ok && slices.EqualFunc(av.Fields(), bv.Fields(), func(x, y core.Field) bool {
			return x.Name == y.Name && valEqual(x.Val, y.Val)
		})
	case *core.ValVariant:
		bv, ok := b.(*core.ValVariant)
		return ok && av.Discriminant() == bv.Discriminant() && optionalValEqual(av.Val(), bv.Val())
	case *core.ValEnum:
		bv, ok := b.(*core.ValEnum)
		return ok && av.Discriminant() == bv.Discriminant()
	case *core.ValFlags:
		bv, ok := b.(*core.ValFlags)
		return ok && slices.Equal(av.Bits(), bv.Bits())
	case *core.ValOption:
		bv, ok := b.(*core.ValOption)
		if !ok || av.IsNone() != bv.IsNone() {
			return false
		}
		return av.IsNone() || valEqual(av.Val(), bv.Val())
	case *core.ValResult:
		bv, ok := b.(*core.ValResult)
		if !ok || av.IsOk() != bv.IsOk() {
			return false
		}
		if av.IsOk() {
			return optionalValEqual(av.Ok(), bv.Ok())
		}
		return optionalValEqual(av.Err(), bv.Err())
	default:
		return false
	}
}

func optionalValEqual(a, b core.Val) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return valEqual(a, b)
}

// The official fixtures use Wasmtime's wording. Match the corresponding
// wazero and wacogo diagnostics without accepting unrelated traps.
func matchesTrap(err error, want string) bool {
	if strings.HasPrefix(err.Error(), "component instance unusable:") {
		return false
	}
	if strings.Contains(err.Error(), want) {
		return true
	}
	return want == "wasm trap: wasm `unreachable` instruction executed" &&
		strings.HasPrefix(err.Error(), "wasm error: unreachable")
}

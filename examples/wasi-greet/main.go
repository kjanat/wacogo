// wasi-greet loads a wasi:cli@0.2.8 component from disk, wires up the
// full wasi:cli/imports world (stdio plumbed to this process), and
// invokes an exported func(name: string) -> string.
//
// Usage:
//
//	wasi-greet <component.wasm> <name> [export]
//
// The third argument selects the export to call:
//   - "example:people/greet#greeting" (default)
//   - "iface/path#fn"  — function "fn" inside the exported instance
//     named "iface/path" (e.g. "example:people/greet@0.1.0#greeting").
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/wasi"
)

func main() {
	if len(os.Args) < 3 {
		log.Fatalf("usage: %s <component.wasm> <name> [export]", os.Args[0])
	}
	wasmPath := os.Args[1]
	name := os.Args[2]
	exportSpec := "example:people/greet#greeting"
	if len(os.Args) > 3 {
		exportSpec = os.Args[3]
	}

	f, err := os.Open(wasmPath)
	if err != nil {
		log.Fatalf("open %s: %v", wasmPath, err)
	}
	defer f.Close()

	greeting, err := run(context.Background(), f, name, exportSpec, &wasi.Config{
		Args:   os.Args[1:],
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(greeting)
}

// run loads the component from wasm, wires the wasi:cli imports from cfg
// and the example:people/people host instance, and calls exportSpec with
// name.
func run(ctx context.Context, wasm io.Reader, name, exportSpec string, cfg *wasi.Config) (string, error) {
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)

	w, err := wasi.NewWorld(ctx, e, cfg)
	if err != nil {
		return "", fmt.Errorf("build wasi world: %w", err)
	}
	defer w.Close(ctx)

	peopleComp, err := buildPeople(ctx, e, nil)
	if err != nil {
		return "", fmt.Errorf("build people component: %w", err)
	}
	defer peopleComp.Close(ctx)

	peopleInst, err := peopleComp.Instantiate(ctx)
	if err != nil {
		return "", fmt.Errorf("instantiate people component: %w", err)
	}
	defer peopleInst.Close(ctx)

	comp, err := e.LoadComponent(ctx, wasm)
	if err != nil {
		return "", fmt.Errorf("load component: %w", err)
	}

	defer comp.Close(ctx)

	opts := []wacogo.InstantiateOption{
		wacogo.WithInstanceImport("example:people/people", peopleInst.Core()),
	}
	opts = append(opts, w.Imports()...)

	inst, err := comp.Instantiate(ctx, opts...)
	if err != nil {
		return "", fmt.Errorf("instantiate: %w", err)
	}
	defer inst.Close(ctx)

	fn, err := resolveExport(inst, exportSpec)
	if err != nil {
		return "", err
	}

	got, err := fn.Call(ctx, wacogo.ValString(name))
	if err != nil {
		return "", fmt.Errorf("call %s: %w", exportSpec, err)
	}
	if len(got) != 1 {
		return "", fmt.Errorf("expected 1 result from %s, got %d", exportSpec, len(got))
	}
	s, ok := got[0].(wacogo.ValString)
	if !ok {
		return "", fmt.Errorf("expected string result from %s, got %T", exportSpec, got[0])
	}
	return string(s), nil
}

// resolveExport finds a top-level or nested-instance exported function
// from spec. spec is "fn" for top-level or "iface#fn" for nested.
func resolveExport(inst *wacogo.ComponentInstance, spec string) (*wacogo.ExportedFunc, error) {
	ifaceName, fnName, nested := strings.Cut(spec, "#")
	if !nested {
		fn := inst.ExportedFunc(spec)
		if fn == nil {
			return nil, fmt.Errorf("no exported func %q on component", spec)
		}
		return fn, nil
	}
	sub := inst.ExportedInstance(ifaceName)
	if sub == nil {
		return nil, fmt.Errorf("no exported instance %q on component", ifaceName)
	}
	fn := sub.ExportedFunc(fnName)
	if fn == nil {
		return nil, fmt.Errorf("no exported func %q on instance %q", fnName, ifaceName)
	}
	return fn, nil
}

func buildPeople(ctx context.Context, e *wacogo.Engine, drop host.ResourceDtor) (*host.Component, error) {
	hb := e.NewHostBuilder("example:people/people")
	personType := hb.AddResource("person", drop)
	hb.AddFunction("[constructor]person", &host.FuncType{Results: []host.ResultDecl{{Type: personType.Own()}}}, func(_ context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
		typ := h.Core().ExportedType("person").(*wacogo.TypeResource)
		stack[0] = uint64(cc.IssueOwnHandle(typ, uint32(h.RegisterResource("Alice"))).HandleID())
		return nil
	})
	hb.AddFunction("[method]person.get-name", &host.FuncType{
		Params: []host.Param{
			{
				Name: "self",
				Type: personType.Borrow(),
			},
		},
		Results: []host.ResultDecl{
			{
				Type: host.String,
			},
		},
	}, func(ctx context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
		person, ok := h.LookupResource(host.ExternHandle(stack[0]))
		if !ok {
			return fmt.Errorf("unknown person")
		}
		name := person.(string)
		ptr, err := cc.Realloc(ctx, 0, 0, 1, uint32(len(name)))
		if err != nil {
			return err
		}
		if !cc.Memory().Write(ptr, []byte(name)) {
			return fmt.Errorf("person name outside guest memory")
		}
		result, err := cc.Realloc(ctx, 0, 0, 4, 8)
		if err != nil {
			return err
		}
		if !cc.Memory().WriteUint32Le(result, ptr) || !cc.Memory().WriteUint32Le(result+4, uint32(len(name))) {
			return fmt.Errorf("person result outside guest memory")
		}
		stack[0] = uint64(result)
		return nil
	})

	return hb.Build(ctx)
}

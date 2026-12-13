package witgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAsyncHandleImportedPayloadName(t *testing.T) {
	record := &TypeRecord{GoName: "Completion", GoPackageQualifier: "defs"}
	handle := &TypeAsyncHandle{Elem: record, Future: true}
	option := &TypeOption{Elem: handle, GoPackageQualifier: "defs"}
	if got := GoTypeOf(option); got != "defs.OptionFutureCompletion" {
		t.Errorf("imported option<future<completion>> mapped to %q", got)
	}
}

func TestAsyncBindings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "async.wit")
	const src = `package example:asyncs;
interface notifications {
    f: async func(input: future<u32>) -> stream<string>;
    ping: func();
    resource subscription {
        listen: async func() -> string;
        ready: static async func() -> future;
    }
}
world app {
    import notifications;
    export hello: async func();
}`
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		pkg, err := LowerWorld(res, "example:asyncs/app")
		if err != nil {
			t.Fatal(err)
		}
		iface := pkg.Interfaces[0]
		f := iface.Funcs[0]
		if !f.Async || iface.Funcs[1].Async || !iface.Resources[0].Methods[0].Async || !iface.Resources[0].Statics[0].Async {
			t.Fatal("async kind lost during lowering")
		}
		for _, typ := range []Type{f.Params[0].Type, f.Result, iface.Resources[0].Statics[0].Result} {
			if Size(typ) != 4 || Align(typ) != 4 || FlatSlots(typ) != 1 || GoTypeOf(typ) != "uint32" {
				t.Fatalf("unexpected async handle ABI for %s", TypeName(typ))
			}
		}
	}
	files, err := generateFromResolve(res, Options{WitPath: path, World: "example:asyncs/app", OutDir: ".", PackageRoot: "example.org/demo", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join("example", "asyncs", "notifications", "notifications")
	bind := string(files[base+".bind.go"])
	for _, s := range []string{"host.Future{Elem: host.U32}", "host.Stream{Elem: host.String}", "host.Future{Elem: nil}"} {
		if !strings.Contains(bind, s) {
			t.Errorf("missing %s in factory", s)
		}
	}
	if strings.Count(bind, "Async:") != 3 {
		t.Fatal("expected exactly three async functions")
	}
	wrap := string(files[base+".wrap.go"])
	for _, s := range []string{".AsyncLift()", "liftFlatString(", "liftMemString("} {
		if !strings.Contains(wrap, s) {
			t.Errorf("missing %s in wrapper", s)
		}
	}
}

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/wasi"
	"github.com/kjanat/wacogo/wasmtools"
	"github.com/kjanat/wazero"
)

func greetComponent(t *testing.T) []byte {
	t.Helper()
	ctx := context.Background()
	wat, err := os.ReadFile("guest/greet.wat")
	if err != nil {
		t.Fatal(err)
	}
	tool, err := wasmtools.Default(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := tool.Parse(ctx, wat)
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestRun(t *testing.T) {
	bin := greetComponent(t)
	cases := []struct {
		name       string
		exportSpec string
		want       string
		wantErr    string
	}{
		{name: "HostAndClock", exportSpec: "host-name", want: "Alice"},
		{name: "NestedExport", exportSpec: "example:people/greet#greeting", want: "hello, Bob"},
		{name: "TopLevelExport", exportSpec: "greeting", want: "hello, Bob"},
		{name: "MissingTopLevelExport", exportSpec: "farewell", wantErr: `no exported func "farewell" on component`},
		{name: "MissingInstance", exportSpec: "example:people/farewell#greeting", wantErr: `no exported instance "example:people/farewell"`},
		{name: "MissingNestedFunc", exportSpec: "example:people/greet#farewell", wantErr: `no exported func "farewell" on instance "example:people/greet"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := run(context.Background(), bytes.NewReader(bin), "Bob", c.exportSpec, &wasi.Config{
				Stdin:  strings.NewReader(""),
				Stdout: io.Discard,
				Stderr: io.Discard,
			})
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("got %q, %v; want error containing %q", got, err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestLongName(t *testing.T) {
	name := strings.Repeat("ø", 33000)
	got, err := run(t.Context(), bytes.NewReader(greetComponent(t)), name, "greeting", &wasi.Config{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard})
	if err != nil || got != "hello, "+name {
		t.Fatalf("length %d, err %v", len(got), err)
	}
}

func TestGuestDropsPerson(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	w, err := wasi.NewWorld(ctx, e, &wasi.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(ctx)
	drops := 0
	people, err := buildPeople(ctx, e, func(_ context.Context, _ *host.ComponentInstance, obj any) error {
		if obj != "Alice" {
			t.Errorf("dropped %v, want Alice", obj)
		}
		drops++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer people.Close(ctx)
	h, err := people.Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	c, err := e.LoadComponent(ctx, bytes.NewReader(greetComponent(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	inst, err := c.Instantiate(ctx, append(w.Imports(), wacogo.WithInstanceImport("example:people/people", h.Core()))...)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close(ctx)
	for i := 1; i <= 2; i++ {
		if _, err := inst.ExportedFunc("host-name").Call(ctx, wacogo.ValString("Bob")); err != nil {
			t.Fatal(err)
		}
		if drops != i {
			t.Fatalf("after call %d: %d person drops", i, drops)
		}
	}
}

func TestReallocKeepsCursorAfterTrap(t *testing.T) {
	ctx := t.Context()
	wat, err := os.ReadFile("guest/greet.wat")
	if err != nil {
		t.Fatal(err)
	}
	// Call the core export directly so a trap doesn't poison a component.
	_, body, ok := strings.Cut(string(wat), "(core module $m")
	module, _, end := strings.Cut(body, "(core instance $i")
	if !ok || !end {
		t.Fatal("missing greeting module")
	}
	tool, err := wasmtools.Default(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := tool.Parse(ctx, []byte("(module"+module))
	if err != nil {
		t.Fatal(err)
	}
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(1))
	defer rt.Close(ctx)
	m, err := rt.Instantiate(ctx, bin)
	if err != nil {
		t.Fatal(err)
	}
	realloc := m.ExportedFunction("realloc")
	for i, tc := range []struct{ align, size uint64 }{{0, 1}, {3, 1}, {1, 0xffffffff}, {4, 65536}} {
		if _, err := realloc.Call(ctx, 0, 0, tc.align, tc.size); err == nil {
			t.Fatalf("expected trap for %+v", tc)
		}
		got, err := realloc.Call(ctx, 0, 0, 1, 1)
		if err != nil || len(got) != 1 || got[0] != uint64(1024+i) {
			t.Fatalf("after %+v: %v, %v", tc, got, err)
		}
	}
}

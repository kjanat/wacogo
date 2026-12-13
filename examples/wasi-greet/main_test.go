package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/kjanat/wacogo/wasi"
	"github.com/kjanat/wacogo/wasmtools"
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

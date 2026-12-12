package witgen

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatSetAndString(t *testing.T) {
	for _, want := range []Format{FormatGofmt, FormatGofumpt} {
		var got Format
		if err := got.Set(want.String()); err != nil {
			t.Fatalf("Set(%q): %v", want.String(), err)
		}
		if got != want {
			t.Errorf("Set(%q): got %v, want %v", want.String(), got, want)
		}
	}
	f := FormatGofumpt
	if err := f.Set("goimports"); err == nil || !strings.Contains(err.Error(), `unknown format "goimports"`) {
		t.Fatalf("got %v, want unknown format error", err)
	}
	if f != FormatGofumpt {
		t.Errorf("failed Set changed f to %v", f)
	}
	if got := Format(7).String(); got != "Format(7)" {
		t.Errorf("Format(7).String() = %q", got)
	}
}

func TestOutputFormatter(t *testing.T) {
	src := []byte("package p\n\nfunc f(a int, b int) {}\n")

	gofmt, err := outputFormatter(FormatGofmt, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := gofmt("p.go", src)
	if err != nil || string(got) != string(src) {
		t.Errorf("gofmt: got %q, %v; want input unchanged", got, err)
	}

	if _, err := outputFormatter(FormatGofumpt, t.TempDir()); err == nil || !strings.Contains(err.Error(), "needs a go.mod") {
		t.Errorf("gofumpt without go.mod: got %v, want missing go.mod error", err)
	}

	if _, err := outputFormatter(Format(7), t.TempDir()); err == nil || !strings.Contains(err.Error(), "unknown format Format(7)") {
		t.Errorf("Format(7): got %v, want unknown format error", err)
	}
}

func TestGenerate_Format(t *testing.T) {
	module := t.TempDir()
	writeGoMod(t, module, "module example.test\n\ngo 1.27.0\n")
	cases := []struct {
		name   string
		format Format
		outDir string
		want   string
	}{
		{name: "Gofmt", format: FormatGofmt, outDir: t.TempDir(), want: "Add(ctx context.Context, a uint32, b uint32) (uint32, error)"},
		{name: "Gofumpt", format: FormatGofumpt, outDir: module, want: "Add(ctx context.Context, a, b uint32) (uint32, error)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files, err := generateCached(t, Options{
				WitPath:     "testdata/wit/add.wit",
				World:       "example:demo/arith",
				OutDir:      c.outDir,
				PackageRoot: "example.test/gen",
				Format:      c.format,
				DryRun:      true,
			})
			if err != nil {
				t.Fatal(err)
			}
			iface := string(files[filepath.Join("example", "demo", "calc", "calc.go")])
			if !strings.Contains(iface, c.want) {
				t.Errorf("calc.go missing %q:\n%s", c.want, iface)
			}
		})
	}
}

func TestGenerate_FormatErrors(t *testing.T) {
	broken := t.TempDir()
	writeGoMod(t, broken, "go 1.27.0\n")
	cases := []struct {
		name   string
		outDir string
		want   string
	}{
		{name: "NoGoMod", outDir: t.TempDir(), want: "needs a go.mod"},
		{name: "BrokenGoMod", outDir: broken, want: "has no module directive"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := generateCached(t, Options{
				WitPath:     "testdata/wit/add.wit",
				World:       "example:demo/arith",
				OutDir:      c.outDir,
				PackageRoot: "example.test/gen",
				Format:      FormatGofumpt,
				DryRun:      true,
			})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want error containing %q", err, c.want)
			}
		})
	}
}

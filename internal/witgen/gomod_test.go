package witgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeGoMod(t testing.TB, dir, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindOutputModule(t *testing.T) {
	cases := []struct {
		name  string
		gomod string
		want  outputModule
	}{
		{
			name:  "GoDirective",
			gomod: "module example.com/m\n\ngo 1.27.0\n",
			want:  outputModule{Path: "example.com/m", LangVersion: "go1.27.0"},
		},
		{
			name:  "NoGoDirective",
			gomod: "module example.com/m\n",
			want:  outputModule{Path: "example.com/m", LangVersion: "go1.16"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			writeGoMod(t, root, c.gomod)
			got, err := findOutputModule(filepath.Join(root, "not", "created", "yet"))
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestFindOutputModule_OutDirIsFile(t *testing.T) {
	root := t.TempDir()
	writeGoMod(t, root, "module example.com/m\n")
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := findOutputModule(file)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "example.com/m" {
		t.Errorf("path: got %q, want example.com/m", got.Path)
	}
}

func TestFindOutputModule_Errors(t *testing.T) {
	t.Run("NoGoMod", func(t *testing.T) {
		dir := t.TempDir()
		_, err := findOutputModule(dir)
		if err == nil || !strings.Contains(err.Error(), "gofumpt format needs a go.mod in "+dir) {
			t.Fatalf("got %v, want missing go.mod error", err)
		}
	})
	t.Run("NoModuleDirective", func(t *testing.T) {
		dir := t.TempDir()
		writeGoMod(t, dir, "go 1.27.0\n")
		_, err := findOutputModule(dir)
		if err == nil || !strings.Contains(err.Error(), "has no module directive") {
			t.Fatalf("got %v, want missing module directive error", err)
		}
	})
	t.Run("Unparsable", func(t *testing.T) {
		dir := t.TempDir()
		writeGoMod(t, dir, "module\n")
		_, err := findOutputModule(dir)
		if err == nil || !strings.Contains(err.Error(), "witgen: parse ") {
			t.Fatalf("got %v, want parse error", err)
		}
	})
	t.Run("Unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads files regardless of permissions")
		}
		dir := t.TempDir()
		writeGoMod(t, dir, "module example.com/m\n")
		if err := os.Chmod(filepath.Join(dir, "go.mod"), 0); err != nil {
			t.Fatal(err)
		}
		_, err := findOutputModule(dir)
		if err == nil || !strings.Contains(err.Error(), "witgen: read ") {
			t.Fatalf("got %v, want read error", err)
		}
	})
}

func TestOutputModuleGofumpt(t *testing.T) {
	m := outputModule{Path: "example.com/m", LangVersion: "go1.27.0"}
	src := "package p\n\nfunc f(a int, b int) (n int) {\n\tn = a + b\n\treturn\n}\nfunc g() {\n\tf(1, 2)\n}\n"
	want := "package p\n\nfunc f(a, b int) (n int) {\n\tn = a + b\n\treturn n\n}\n\nfunc g() {\n\tf(1, 2)\n}\n"
	got, err := m.gofumpt("p.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if _, err := m.gofumpt("p.go", []byte("package")); err == nil || !strings.Contains(err.Error(), "witgen: gofumpt p.go") {
		t.Fatalf("got %v, want gofumpt error", err)
	}
}

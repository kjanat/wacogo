package witgen

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerate_AddDryRun(t *testing.T) {
	files, err := generateCached(t, Options{
		WitPath:     "testdata/wit/add.wit",
		World:       "example:demo/arith",
		OutDir:      "/dev/null",
		PackageRoot: "example.test/gen",
		DryRun:      true,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(files) != 4 {
		t.Fatalf("file count: got %d, want 4", len(files))
	}
	for _, name := range []string{"calc.go", "calc.bind.go", "calc.wrap.go", "doc.go"} {
		if files[filepath.Join("example", "demo", "calc", name)] == nil {
			t.Errorf("missing %s", name)
		}
	}
}

func TestGeneratedPackageComment(t *testing.T) {
	for _, tc := range []struct{ name, comment, types string }{
		{"calc", "", "calc.go"},
		{"doc", "Adds two values.", "doc.types.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "add.wit")
			src := "package example:demo;\n"
			if tc.comment != "" {
				src += "/// " + tc.comment + "\n"
			}
			src += "interface " + tc.name + " { add: func(a: u32, b: u32) -> u32; }\nworld arith { import " + tc.name + "; }"
			if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
			files, err := Generate(Options{WitPath: path, World: "example:demo/arith", OutDir: dir, PackageRoot: "example.test/gen", DryRun: true})
			if err != nil {
				t.Fatal(err)
			}
			if files[filepath.Join("example", "demo", tc.name, tc.types)] == nil {
				t.Fatalf("missing %s", tc.types)
			}
			if len(files) != 4 {
				t.Fatalf("got %d files, want 4", len(files))
			}
			for path, src := range files {
				f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ParseComments)
				if err != nil {
					t.Fatal(err)
				}
				want := ""
				switch filepath.Base(path) {
				case "doc.go":
					want = "Package " + tc.name + " provides Go bindings for the example:demo/" + tc.name + " interface.\n"
					if tc.comment != "" {
						want += "\n" + tc.comment + "\n"
					}
					if len(f.Decls) != 0 {
						t.Error("unexpected declarations in doc.go")
					}
				case tc.types:
					if len(f.Decls) == 0 {
						t.Error("missing interface declarations")
					}
				}
				if got := f.Doc.Text(); got != want {
					t.Errorf("%s docs = %q, want %q", path, got, want)
				}
			}
		})
	}
}

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const addWit = "../../internal/witgen/testdata/wit/add.wit"

func TestGenerateFormatFlag(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "Default", want: "Add(ctx context.Context, a uint32, b uint32) (uint32, error)"},
		{name: "Gofmt", args: []string{"--format", "gofmt"}, want: "Add(ctx context.Context, a uint32, b uint32) (uint32, error)"},
		{name: "Gofumpt", args: []string{"--format", "gofumpt"}, want: "Add(ctx context.Context, a, b uint32) (uint32, error)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.test\n\ngo 1.27.0\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			args := append(c.args, "-w", "example:demo/arith", "-o", dir, "-p", "example.test", addWit)
			cmdGenerate(args)
			got, err := os.ReadFile(filepath.Join(dir, "example", "demo", "calc", "calc.go"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(got), c.want) {
				t.Errorf("calc.go missing %q:\n%s", c.want, got)
			}
		})
	}
}

func TestGenerateFormatFlagRejectsUnknown(t *testing.T) {
	if os.Getenv("WITGEN_FORMAT_FLAG_CHILD") == "1" {
		cmdGenerate([]string{"--format", "goimports", "-w", "example:demo/arith", "-o", t.TempDir(), "-p", "example.test", addWit})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateFormatFlagRejectsUnknown$")
	cmd.Env = append(os.Environ(), "WITGEN_FORMAT_FLAG_CHILD=1")
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("got err %v, want exit status 2\n%s", err, out)
	}
	if !strings.Contains(string(out), `unknown format "goimports", want gofmt or gofumpt`) {
		t.Errorf("output missing unknown format error:\n%s", out)
	}
}

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegenerateIgnoresSyncWorkspaces(t *testing.T) {
	in, out := t.TempDir(), t.TempDir()
	for _, name := range []string{".syncspec-old-retained", ".syncspec-new-active"} {
		dir := filepath.Join(in, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "ignored.wast"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir()) // No generator is needed for ignored input.
	if err := regenerate(in, out, nil); err != nil {
		t.Fatal(err)
	}
}

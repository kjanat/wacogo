package examples_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunnableExamplesHaveSmokeSteps(t *testing.T) {
	b, err := os.ReadFile("../.github/workflows/test-examples.yml")
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("*/main.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		name := filepath.Dir(f)
		if !strings.Contains(string(b), "go run ./examples/"+name+" ") {
			t.Errorf("missing CLI smoke step for %s", name)
		}
	}
}

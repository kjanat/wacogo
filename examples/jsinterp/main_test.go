package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func wrappers(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{"embedded": wrapperWasm}
	if path := os.Getenv("JSINTERP_WRAPPER"); path != "" {
		built, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out["built"] = built
	}
	return out
}

func TestRun(t *testing.T) {
	script := []byte("const greet = (who) => `hello, ${who}!`;\nconsole.log(greet('world'));\nconsole.log('1 + 2 =', 1 + 2);\n")
	for name, wrapper := range wrappers(t) {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if err := run(context.Background(), wrapper, script, strings.NewReader(""), &stdout, &stderr); err != nil {
				t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
			}
			if want := "hello, world!\n1 + 2 = 3\n"; stdout.String() != want {
				t.Errorf("stdout = %q, want %q", stdout.String(), want)
			}
		})
	}
}

func scriptFile(t *testing.T, name string) []byte {
	t.Helper()
	script, err := os.ReadFile("testdata/" + name + ".js")
	if err != nil {
		t.Fatal(err)
	}
	return script
}

func TestRun_LoggedErrorIsNotAThrow(t *testing.T) {
	const message = "Error evaluating code: handled"
	script := scriptFile(t, "log")
	for name, wrapper := range wrappers(t) {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if err := run(t.Context(), wrapper, script, strings.NewReader(""), &stdout, &stderr); err != nil {
				t.Fatalf("run: %v\nstderr: %s", err, stderr.String())
			}
			if !strings.Contains(stderr.String(), message) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), message)
			}
		})
	}
}

func TestRun_ScriptThrows(t *testing.T) {
	for name, wrapper := range wrappers(t) {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if err := run(context.Background(), wrapper, scriptFile(t, "throw"), strings.NewReader(""), &stdout, &stderr); !errors.Is(err, errEvaluation) {
				t.Fatalf("expected evaluation error, got %v", err)
			}
			if stdout.String() != "ready\n" {
				t.Fatalf("did not reach throw: %q", stdout.String())
			}
			if name == "built" {
				return
			}
			if got := stderr.String(); !strings.Contains(got, "Error evaluating code:") || !strings.Contains(got, "boom") {
				t.Errorf("stderr = %q, want the wrapper's evaluation error for boom", got)
			}
		})
	}
}

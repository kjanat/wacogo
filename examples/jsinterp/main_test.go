package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	script := []byte("const greet = (who) => `hello, ${who}!`;\nconsole.log(greet('world'));\nconsole.log('1 + 2 =', 1 + 2);\n")
	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), script, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
	}
	if want := "hello, world!\n1 + 2 = 3\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestRun_ScriptThrows(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []byte("throw new Error('boom');\n"), strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := stderr.String(); !strings.Contains(got, "Error evaluating code:") || !strings.Contains(got, "boom") {
		t.Errorf("stderr = %q, want the wrapper's evaluation error for boom", got)
	}
}

package examples_test

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var smoke = flag.Bool("smoke", false, "build and run the example CLIs with the supplied guest components")

type invocation struct {
	args                  []string
	stdin, stdout, stderr string
	exit                  int
}

func TestExampleCLI(t *testing.T) {
	greet := os.Getenv("GUEST")
	cases := map[string][]invocation{
		"calculator":   {{stdout: "7 + 35 = 42\n"}},
		"host-imports": {{stdout: "opened seed: 42\nafter write: 100\n"}},
		"jsinterp": {
			{args: []string{"jsinterp/answer.js"}, stdout: "42\n"},
			{args: []string{"jsinterp/testdata/log.js"}, stderr: "Error evaluating code: handled"},
			{args: []string{"jsinterp/testdata/throw.js"}, stdout: "ready\n", stderr: "script evaluation failed", exit: 1},
		},
		"python-json": {{
			args:   []string{os.Getenv("PYTHON_JSON_COMPONENT")},
			stdin:  `{"name":"café","valid":true}`,
			stdout: "{\n  \"name\": \"café\",\n  \"valid\": true\n}\n",
		}},
		"wasi-greet": {
			{args: []string{greet, "Bob"}, stdout: "hello, Bob\n"},
			{args: []string{greet, "Bob", "host-name"}, stdout: "Alice\n"},
		},
	}

	files, err := filepath.Glob("*/main.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		name := filepath.Dir(f)
		if len(cases[name]) == 0 {
			t.Errorf("missing CLI smoke case for %s", name)
		}
	}
	if !*smoke {
		return
	}
	for name, calls := range cases {
		t.Run(name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), name)
			if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./"+name).CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			for _, c := range calls {
				cmd := exec.CommandContext(t.Context(), bin, c.args...)
				cmd.Stdin = strings.NewReader(c.stdin)
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != c.exit || stdout.String() != c.stdout || !strings.Contains(stderr.String(), c.stderr) {
					t.Errorf("%s: %v, stdout %q, stderr %q; want exit %d, stdout %q, stderr containing %q", cmd, err, stdout.String(), stderr.String(), c.exit, c.stdout, c.stderr)
				}
			}
		})
	}
}

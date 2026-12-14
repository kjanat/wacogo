package main

import (
	"os"
	"strings"
	"testing"
)

func TestInputLimit(t *testing.T) {
	for _, n := range []int{maxInput, maxInput + 1} {
		b, err := readInput(strings.NewReader(strings.Repeat("x", n)))
		if (err == nil) != (n == maxInput) || len(b) > maxInput {
			t.Fatalf("size %d: %v", n, err)
		}
	}
}

func TestPythonJSON(t *testing.T) {
	path := os.Getenv("PYTHON_JSON_COMPONENT")
	if path == "" {
		t.Skip("set PYTHON_JSON_COMPONENT to a component built from guest/formatter.py")
	}
	guest, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	err = withFormatter(t.Context(), guest, func(format formatter) error {
		return checkFormatter(t, format)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func checkFormatter(t *testing.T, format formatter) error {
	t.Helper()
	call := func(s string) ([]byte, error) { return format([]byte(s)) }
	first, err := call(`{"name":"café 🦉","valid":true}`)
	if err != nil {
		return err
	}
	const want = "{\n  \"name\": \"café 🦉\",\n  \"valid\": true\n}\n"
	if string(first) != want {
		t.Errorf("first = %q", first)
	}
	for _, s := range []string{"{", "\xff", "NaN", "1e400", `"\ud800"`, strings.Repeat("[", 2000) + strings.Repeat("]", 2000)} {
		b, err := call(s)
		if b != nil || err == nil || !strings.HasPrefix(err.Error(), "format-json: ") {
			t.Fatalf("expected WIT error for %.24q, got %.24q, %v", s, b, err)
		}
		for _, v := range []string{"null", "42", "[]", "{}", `"🦉"`} {
			b, err = call(v)
			if err != nil || string(b) != v+"\n" {
				t.Fatalf("reuse %s: %q, %v", v, b, err)
			}
		}
	}
	if string(first) != want {
		t.Errorf("prior result changed to %q", first)
	}
	return nil
}

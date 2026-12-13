package p3_test

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
	"github.com/kjanat/wacogo/wasi/filesystem/preopens"
)

// echoClient makes fetch deterministic without giving the guest network access.
type echoClient struct{}

func (echoClient) Do(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		defer req.Body.Close()
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
	}
	msg := req.Method + " " + req.URL.RequestURI() + " " + string(body)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/plain"}},
		Body:       io.NopCloser(strings.NewReader(strings.TrimSpace(msg))),
	}, nil
}

// The generated QuickJS binary is large. Build it outside the checkout
// using the instructions in README.md.
func TestQuickJSPreview3(t *testing.T) {
	path := os.Getenv("JSINTERP_P3_WRAPPER")
	if path == "" {
		t.Skip("set JSINTERP_P3_WRAPPER to the generated Preview 3 component")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ctx := t.Context()
	e := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer e.Close(ctx)
	c, err := e.LoadComponent(ctx, f)
	if err != nil {
		t.Fatalf("load QuickJS: %v", err)
	}
	defer c.Close(ctx)
	var stdout, stderr bytes.Buffer
	script := `await new Promise(resolve => setTimeout(resolve, 1));
const reply = await fetch("https://example.test/hello?x=1");
console.log(reply.status, await reply.text());
const echoed = await fetch("https://example.test/echo", {method:"POST",body:"done"});
console.log(echoed.status, await echoed.text());`
	fs := fstest.MapFS{"script.js": &fstest.MapFile{Data: []byte(script)}}
	w, err := wasi.NewPreview3World(ctx, e, &wasi.Config{
		Stdout:     &stdout,
		Stderr:     &stderr,
		HttpClient: echoClient{},
		Preopens:   preopens.NewFSPreopens(preopens.ImmutableFS{FS: fs}),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(ctx)
	inst, err := c.Instantiate(ctx, w.Imports()...)
	if err != nil {
		t.Fatalf("instantiate QuickJS: %v", err)
	}
	defer inst.Close(ctx)
	inc := inst.ExportedFunc("increment")
	eval := inst.ExportedFunc("eval-path")
	if inc == nil || eval == nil {
		t.Fatal("expected increment and eval-path exports")
	}
	for _, n := range []wacogo.ValU32{41, 0} {
		got, err := inc.Call(ctx, n)
		if err != nil || len(got) != 1 || got[0] != n+1 {
			t.Fatalf("increment(%d): %v, %v; stderr: %s", n, got, err, stderr.String())
		}
	}
	got, err := eval.Call(ctx, wacogo.ValString("/script.js"))
	if err != nil || len(got) != 1 {
		t.Fatalf("eval-path: %v, %v; stderr: %s", got, err, stderr.String())
	}
	if r, ok := got[0].(*wacogo.ValResult); !ok || !r.IsOk() || stdout.String() != "200 GET /hello?x=1\n200 POST /echo done\n" {
		t.Fatalf("eval-path: %v; stdout: %q, stderr: %q", got, stdout.String(), stderr.String())
	}
}

package p3_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
	"github.com/kjanat/wacogo/wasi/filesystem/preopens"
)

// echoClient makes fetch deterministic without giving the guest network access.
type echoClient struct{ get, post chan struct{} }

func (c echoClient) Do(req *http.Request) (*http.Response, error) {
	// Both requests must be in flight before either gets its response.
	started, peer := c.get, c.post
	if req.Method == "POST" {
		started, peer = peer, started
	}
	close(started)
	select {
	case <-peer:
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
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

func TestQuickJSPreview3(t *testing.T) {
	path := os.Getenv("JSINTERP_WRAPPER")
	if path == "" {
		t.Skip("set JSINTERP_WRAPPER to the generated Preview 3 component")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	e := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer e.Close(ctx)
	c, err := e.LoadComponent(ctx, f)
	if err != nil {
		t.Fatalf("load QuickJS: %v", err)
	}
	defer c.Close(ctx)
	var stdout, stderr bytes.Buffer
	script := `const timers = Array.from({length: 32}, (_, i) =>
  new Promise(resolve => setTimeout(() => resolve(i), 1 + i % 5)));
const values = await Promise.all(timers);
if (values.some((v, i) => v !== i)) throw new Error("lost timer");
const [reply, echoed] = await Promise.all([
  fetch("https://example.test/hello?x=1"),
  fetch("https://example.test/echo", {method:"POST",body:"done"}),
]);
console.log(reply.status, await reply.text());
console.log(echoed.status, await echoed.text());`
	fs := fstest.MapFS{"script.js": &fstest.MapFile{Data: []byte(script)}}
	w, err := wasi.NewPreview3World(ctx, e, &wasi.Config{
		Stdout:     &stdout,
		Stderr:     &stderr,
		HttpClient: echoClient{get: make(chan struct{}), post: make(chan struct{})},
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
	if eval != nil && !eval.Type().Async && inc == nil {
		t.Skip("the synchronous CLI wrapper has no async exports")
	}
	if inc == nil || eval == nil || !inc.Type().Async || !eval.Type().Async {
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

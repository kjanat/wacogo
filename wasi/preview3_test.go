package wasi_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
	"github.com/kjanat/wacogo/wasi/filesystem/preopens"
)

func preview3Guest(t *testing.T, cfg *wasi.Config, wat string) *wacogo.ComponentInstance {
	t.Helper()
	guest, _ := preview3GuestWithWorld(t, cfg, wat)
	return guest
}

func preview3GuestWithWorld(t *testing.T, cfg *wasi.Config, wat string) (*wacogo.ComponentInstance, *wasi.World) {
	t.Helper()
	ctx := t.Context()
	e := wacogo.NewEngine(ctx, wacogo.WithAsync())
	t.Cleanup(func() { _ = e.Close(ctx) })
	w, err := wasi.NewPreview3World(ctx, e, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	cmd := exec.CommandContext(ctx, "wasm-tools", "parse", "-")
	cmd.Stdin = strings.NewReader(wat)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("parse test component: %v: %s", err, stderr.String())
	}
	c, err := e.LoadComponent(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(ctx) })
	inst, err := c.Instantiate(ctx, w.Imports()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close(ctx) })
	return inst, w
}

func TestPreview3WorldRequiresAsync(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)
	cfg := &wasi.Config{Preopens: func(preopens.Deps) preopens.Preopens {
		t.Error("constructed Preview 2 imports before checking async support")
		return preopens.EmptyFS{}
	}}
	if _, err := wasi.NewPreview3World(ctx, e, cfg); err == nil || !strings.Contains(err.Error(), "WithAsync") {
		t.Fatalf("got %v, want WithAsync error", err)
	}
}

func TestPreview3WorldMixedVersions(t *testing.T) {
	cfg := &wasi.Config{Args: []string{"test", "argument"}, InitialCwd: "/test"}
	i := preview3Guest(t, cfg, `(component
      (import "wasi:cli/environment@0.2.12" (instance $p2
        (export "initial-cwd" (func (result (option string))))))
      (import "wasi:cli/environment@0.3.0" (instance $p3
        (export "get-initial-cwd" (func (result (option string))))
        (export "get-arguments" (func (result (list string))))))
      (import "wasi:random/random@0.3.0" (instance $random
        (export "get-random-bytes" (func (param "max-len" u64) (result (list u8))))))
      (import "wasi:clocks/monotonic-clock@0.3.0" (instance $monotonic
        (export "now" (func (result u64)))
        (export "wait-for" (func async (param "how-long" u64)))))
      (export "cwd-two" (func $p2 "initial-cwd"))
      (export "cwd-three" (func $p3 "get-initial-cwd"))
      (export "args" (func $p3 "get-arguments"))
      (export "random" (func $random "get-random-bytes"))
      (export "now" (func $monotonic "now"))
      (export "wait" (func $monotonic "wait-for")))`)
	ctx := t.Context()
	for _, name := range []string{"cwd-two", "cwd-three"} {
		got, err := i.ExportedFunc(name).Call(ctx)
		if err != nil || got[0].(*wacogo.ValOption).Val() != wacogo.ValString("/test") {
			t.Fatalf("%s: %v, %v", name, got, err)
		}
	}
	args, err := i.ExportedFunc("args").Call(ctx)
	if err != nil || args[0].(*wacogo.ValList).Get(1) != wacogo.ValString("argument") {
		t.Fatalf("args: %v, %v", args, err)
	}
	for _, n := range []uint64{0, 7, math.MaxUint64} {
		got, err := i.ExportedFunc("random").Call(ctx, wacogo.ValU64(n))
		if err != nil {
			t.Fatal(err)
		}
		if actual := got[0].(*wacogo.ValList).Len(); uint64(actual) != min(n, 64<<10) {
			t.Fatalf("random(%d) returned %d bytes", n, actual)
		}
	}
	before, err := i.ExportedFunc("now").Call(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wait := i.ExportedFunc("wait")
	if !wait.Type().Async {
		t.Fatal("wait-for lost async type")
	}
	if _, err := wait.Call(ctx, wacogo.ValU64(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	after, err := i.ExportedFunc("now").Call(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := after[0].(wacogo.ValU64) - before[0].(wacogo.ValU64); elapsed < wacogo.ValU64(time.Millisecond) {
		t.Fatalf("short wait: %d ns", elapsed)
	}
	expired, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := wait.Call(expired, wacogo.ValU64(math.MaxUint64)); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait-for: %v", err)
	}
}

type brokenOutput struct{}

func (brokenOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPreview3Stdout(t *testing.T) {
	wat, err := os.ReadFile("testdata/preview3-stdout.wat")
	if err != nil {
		t.Fatal(err)
	}
	for _, fail := range []bool{false, true} {
		var output bytes.Buffer
		cfg := &wasi.Config{Stdout: &output}
		var want wacogo.ValU32
		if fail {
			cfg.Stdout = brokenOutput{}
			want = 1
		}
		inst := preview3Guest(t, cfg, string(wat))
		got, err := inst.ExportedFunc("run").Call(t.Context())
		if err != nil || got[0] != want {
			t.Fatalf("write-via-stream, fail=%t: %v, %v", fail, got, err)
		}
		if !fail && output.String() != "hello" {
			t.Fatalf("stdout: %q", output.String())
		}
	}
}

type brokenInput struct{}

func (brokenInput) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestPreview3Stdin(t *testing.T) {
	wat, err := os.ReadFile("testdata/preview3-stdin.wat")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		reader io.Reader
		want   wacogo.ValU32 // first byte | result discriminant << 8
	}{
		{strings.NewReader("hello"), 'h'},
		{nil, 0},
		{brokenInput{}, 1 << 8},
	} {
		i := preview3Guest(t, &wasi.Config{Stdin: tc.reader}, string(wat))
		got, err := i.ExportedFunc("run").Call(t.Context())
		if err != nil || got[0] != tc.want {
			t.Fatalf("read-via-stream(%T): %v, %v, want %d", tc.reader, got, err, tc.want)
		}
	}
}

func TestPreview3StdinAfterPreview2HandleDrop(t *testing.T) {
	wat, err := os.ReadFile("testdata/preview3-stdin.wat")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	guest, world := preview3GuestWithWorld(t, &wasi.Config{Stdin: strings.NewReader("abc")}, string(wat))
	readPreview2 := func() wacogo.ValU8 {
		t.Helper()
		handles, err := world.Stdin.Core().ExportedFunc("get-stdin").Call(ctx)
		if err != nil {
			t.Fatal(err)
		}
		h := handles[0].(*wacogo.ValOwnHandle)
		read := world.Streams.Core().ExportedFunc("[method]input-stream.blocking-read")
		got, err := read.Call(ctx, h, wacogo.ValU64(1))
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Drop(ctx); err != nil {
			t.Fatal(err)
		}
		r := got[0].(*wacogo.ValResult)
		if !r.IsOk() {
			t.Fatalf("blocking-read failed: %v", r.Err())
		}
		return r.Ok().(*wacogo.ValList).Get(0).(wacogo.ValU8)
	}
	if b := readPreview2(); b != 'a' {
		t.Fatalf("Preview 2 read %q, want a", b)
	}
	got, err := guest.ExportedFunc("run").Call(ctx)
	if err != nil || got[0] != wacogo.ValU32('b') {
		t.Fatalf("Preview 3 read after dropping Preview 2 handle: %v, %v, want b", got, err)
	}
	if b := readPreview2(); b != 'c' {
		t.Fatalf("fresh Preview 2 handle read %q, want c", b)
	}
}

func TestPreview3NoFilesystemCapability(t *testing.T) {
	cfg := &wasi.Config{Preopens: preopens.NewFSPreopens(os.DirFS(t.TempDir()))}
	i := preview3Guest(t, cfg, `(component
	  (import "wasi:filesystem/types@0.3.0" (instance $types
	    (export "descriptor" (type (sub resource)))))
	  (alias export $types "descriptor" (type $desc))
	  (import "wasi:filesystem/preopens@0.3.0" (instance $dirs
	    (export "descriptor" (type $d (eq $desc)))
	    (export "get-directories" (func (result (list (tuple (own $d) string)))))))
	  (export "descriptor" (type $desc))
	  (export "dirs" (func $dirs "get-directories")))`)
	got, err := i.ExportedFunc("dirs").Call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].(*wacogo.ValList).Len() != 0 {
		t.Fatalf("Preview 2 preopens leaked into Preview 3: %v", got)
	}
}

package wasi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/internal/async"
	httptypes "github.com/kjanat/wacogo/wasi/http/types"
	"github.com/kjanat/wacogo/wasi/io/streams"
)

func TestPreview3NoSocketCapability(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer e.Close(ctx)
	var world World
	defer world.Close(ctx)
	for _, tc := range []struct {
		register func(*host.Builder)
		name     string
		arg      wacogo.Val
	}{
		{registerSockets, "[static]tcp-socket.create", wacogo.NewValEnum(0)},
		{registerSockets, "[static]udp-socket.create", wacogo.NewValEnum(1)},
		{registerNameLookup, "resolve-addresses", wacogo.ValString("example.invalid")},
	} {
		b := e.NewHostBuilder(tc.name)
		tc.register(b)
		inst, err := world.buildNamed(ctx, b, tc.name, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := inst.Core().ExportedFunc(tc.name).Call(ctx, tc.arg)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		r := got[0].(*wacogo.ValResult)
		if r.IsOk() || r.Err().(*wacogo.ValVariant).Discriminant() != 0 {
			t.Fatalf("%s: expected access-denied, got %v", tc.name, r)
		}
	}
}

func TestPreview3UploadLimitAndClose(t *testing.T) {
	var u httpUpload
	// Hide WriterTo to catch an accidental ReaderFrom method promoted from
	// bytes.Buffer, which would let io.Copy bypass the upload limit.
	source := io.LimitReader(bytes.NewReader(make([]byte, 8<<20+1)), 8<<20+1)
	if _, err := io.Copy(&u, source); err == nil || !u.overflow || u.data.Len() > 8<<20 {
		t.Fatalf("len=%d overflow=%t err=%v", u.data.Len(), u.overflow, err)
	}
	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := u.Write([]byte("next")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("Write after Close: %v", err)
	}
}

type countedBody struct {
	io.Reader
	closes int
}

func (b *countedBody) Close() error { b.closes++; return nil }

func TestPreview3UndrainedHTTPResponseClosedOnce(t *testing.T) {
	ctx := context.Background()
	body := &countedBody{Reader: strings.NewReader("response")}
	response := &p3Response{&http.Response{Body: body}}
	for range 2 {
		if err := httpDtor(ctx, nil, response); err != nil {
			t.Fatal(err)
		}
	}
	if body.closes != 1 {
		t.Fatalf("closed response body %d times", body.closes)
	}
}

type preview3Doer func(*http.Request) (*http.Response, error)

func (f preview3Doer) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestPreview3RequestContextLifecycle(t *testing.T) {
	ctx := t.Context()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, fail := range []bool{false, true} {
		var requestCtx context.Context
		body := &countedBody{Reader: strings.NewReader("response")}
		client := preview3Doer(func(req *http.Request) (*http.Response, error) {
			requestCtx = req.Context()
			if fail {
				return nil, io.ErrUnexpectedEOF
			}
			return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
		})
		resp, err := awaitHTTP(ctx, client, req)
		if fail {
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("Do: %v, want unexpected EOF", err)
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			if err := requestCtx.Err(); err != nil {
				t.Fatalf("request canceled before response body consumed: %v", err)
			}
			if err := resp.Body.Close(); err != nil || body.closes != 1 {
				t.Fatalf("body close: %v, calls=%d", err, body.closes)
			}
		}
		if !errors.Is(requestCtx.Err(), context.Canceled) {
			t.Fatalf("request left live, fail=%t", fail)
		}
	}
}

func TestPreview3SharedOutput(t *testing.T) {
	dst := &bytes.Buffer{}
	cfg := &Config{Stdout: dst, Stderr: dst}
	c := preview3Config(cfg)
	if cfg.Stdout != dst || cfg.Stderr != dst {
		t.Fatal("NewPreview3World would modify caller's config")
	}
	var wg sync.WaitGroup
	for _, out := range []io.Writer{c.Stdout, c.Stderr} {
		wg.Go(func() {
			for range 100 {
				if _, err := out.Write([]byte("X")); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if dst.Len() != 200 {
		t.Fatalf("got %d output bytes, want 200", dst.Len())
	}
}

func TestPreview3HTTPCancellation(t *testing.T) {
	var s async.Scheduler
	defer s.Close()
	ctx := s.AsyncContext(t.Context())
	defer s.EndSync(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	client := preview3Doer(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		close(stopped)
		return nil, req.Context().Err()
	})
	job, err := s.Lower(ctx, func(ctx context.Context) error {
		_, err := awaitHTTP(ctx, client, req)
		_, interrupted := httpFailure(ctx, err)
		return interrupted
	})
	const started, cancelledBeforeReturn = 1, 4
	if err != nil || job&15 != started {
		t.Fatalf("HTTP did not suspend: %d, %v", job, err)
	}
	if status, err := s.CancelSubtask(ctx, job>>4, false); err != nil || status != cancelledBeforeReturn {
		t.Fatalf("HTTP cancellation: %d, %v", status, err)
	}
	if err := s.DropSubtask(job >> 4); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled task left the HTTP request running")
	}
}

func TestPreview3HTTPTransportErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code byte
	}{
		{&httptypes.CodedError{Code: httptypes.ErrorCodeHTTPRequestDenied{}}, 15},
		{context.DeadlineExceeded, 33},
		{io.ErrUnexpectedEOF, 38},
	} {
		if code, err := httpFailure(t.Context(), tc.err); err != nil || code != tc.code {
			t.Fatalf("httpFailure(%v): %d, %v", tc.err, code, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := httpFailure(ctx, context.Canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation was lost: %v", err)
	}
}

func TestPreview3WorldCloseReleasesStdin(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer e.Close(ctx)
	r, writer := io.Pipe()
	defer writer.Close()
	world, err := NewPreview3World(ctx, e, &Config{Stdin: r})
	if err != nil {
		t.Fatal(err)
	}
	reader := stdinReader{world.stdin}
	done := make(chan error, 1)
	go func() {
		_, err := reader.Read(make([]byte, 1))
		done <- err
	}()
	if err := world.Close(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("read after world close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("World.Close did not release stdin")
	}
}

// A canceled read relinquishes its claim immediately, even when the guest
// keeps its stream and retries after a Preview 2 consumer advances stdin.
func TestPreview3StdinCancelAndRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	input := streams.NewIOReaderInputStream(nil, nil, strings.NewReader("abc"))
	defer input.DestroyOrphan(ctx)
	var s async.Scheduler
	defer s.Close()
	source := pr46ObservedStdin{stdinReader{input}, make(chan int, 1)}
	r, _, err := s.ReadViaStream(source)
	if err != nil {
		t.Fatal(err)
	}
	mem := &pr46Memory{data: make([]byte, 2)}
	typ := async.TypeID(false, "u8")
	start := func() {
		t.Helper()
		if n, err := s.Transfer(r, typ, false, mem.bytes(0, 2)); err != nil || n != pr46CopyBlocked {
			t.Fatalf("start: %#x, %v", n, err)
		}
	}
	start()
	select {
	case <-source.consumed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if n, err := s.Cancel(r, typ, false); n != 2 || err != nil {
		t.Fatalf("cancel: %#x, %v", n, err)
	}
	res, err := input.Read(ctx, 1)
	if ok, present := res.(streams.ResultListU8StreamErrorOk); err != nil || !present || string(ok.Value) != "a" {
		t.Fatalf("read after cancellation = %#v, %v", res, err)
	}
	start()
	if n, err := s.Await(ctx, r); err != nil || n != 0x20 || string(mem.data) != "bc" {
		t.Fatalf("retry: %#x, %v, %q", n, err, mem.data)
	}
}

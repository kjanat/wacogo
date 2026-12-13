package wasi

import (
	"io"
	"net/http"
	"testing"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/internal/core"
)

func TestPreview3RequestTransmission(t *testing.T) {
	ctx := t.Context()
	e := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer e.Close(ctx)
	var w World
	defer w.Close(ctx)
	const name = "wasi:http/types@0.3.0"
	b := e.NewHostBuilder(name)
	if err := registerHTTPTypes(b); err != nil {
		t.Fatal(err)
	}
	h, err := w.buildNamed(ctx, b, name, []host.InstantiateOption{host.WithUserState(&uploadBudget{})})
	if err != nil {
		t.Fatal(err)
	}
	ft := h.Core().ExportedFunc("[static]request.new").Type()
	trailerType := ft.Params[2].Type.(core.TypeFuture)
	doneType := futureType(ft.Results[0].Type.(core.TypeTuple).Types[1])
	for _, tc := range []struct {
		name                       string
		noBody, abort, early, fail bool
		wantCode                   byte
	}{
		{name: "success"},
		{name: "transport error", fail: true, wantCode: httpInternalError},
		{name: "transport error without body", noBody: true, fail: true, wantCode: httpInternalError},
		{name: "aborted body without Content-Length", abort: true, wantCode: httpConnectionTerminated},
		{name: "abort before body closed", abort: true, early: true, wantCode: httpConnectionTerminated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s async.Scheduler
			defer s.Close()
			req := &p3Request{authority: "example.invalid", scheme: "https", path: "/", method: "POST", headers: make(http.Header)}
			req.body.budget = h.UserState().(*uploadBudget)
			trailer := make([]byte, 40)
			if tc.abort {
				trailer[0], trailer[8] = 1, httpConnectionTerminated
			}
			id, err := s.NewFuture(futureType(trailerType), trailer)
			if err != nil {
				t.Fatal(err)
			}
			req.trailers, err = core.TakeHostFuture(h.Core(), &s, id, trailerType)
			if err != nil {
				t.Fatal(err)
			}
			var pair uint64
			u8 := async.TypeID(false, "u8")
			if !tc.noBody {
				pair, err = s.New(false, u8)
				if err != nil {
					t.Fatal(err)
				}
			}
			transmitted, err := s.WriteHTTPBody(uint32(pair), &req.body, doneType)
			if err != nil {
				t.Fatal(err)
			}
			m := &pr46Memory{data: make([]byte, 40)}
			if !tc.noBody {
				copy(m.data, "body")
				writer := uint32(pair >> 32)
				if n, err := s.Transfer(writer, u8, true, m.bytes(0, 4)); err != nil || n != 0x40 {
					t.Fatal(n, err)
				}
				if !tc.early {
					if err := s.Drop(writer, u8, true); err != nil {
						t.Fatal(err)
					}
				}
			}
			clear(m.data)
			if got, err := s.Transfer(transmitted, doneType, false, m.errorCodeResult(0)); err != nil || got != pr46CopyBlocked {
				t.Fatalf("transmission settled before send: %d %v", got, err)
			}
			called := false
			client := preview3Doer(func(r *http.Request) (*http.Response, error) {
				called = true
				if tc.fail {
					return nil, io.ErrUnexpectedEOF
				}
				if !tc.noBody {
					data, err := io.ReadAll(r.Body)
					if err != nil || string(data) != "body" {
						t.Errorf("request body = %q, %v", data, err)
					}
				}
				return &http.Response{StatusCode: 200}, nil
			})
			response, code, err := req.send(t.Context(), client)
			if err != nil || code != tc.wantCode || (response != nil) != (code == 0) || called == tc.abort {
				t.Fatalf("called=%v response=%v code=%d err=%v", called, response, code, err)
			}
			if response != nil {
				_ = response.Body.Close()
			}
			if tc.early {
				// The outstanding writer must see the peer drop. Its failed
				// write cannot settle the transmission future a second time.
				if n, err := s.Transfer(uint32(pair>>32), u8, true, m.bytes(0, 4)); err != nil || n != 1 {
					t.Fatalf("write after abort: %d %v", n, err)
				}
			}
			if n, err := s.Await(t.Context(), transmitted); err != nil || n != 0 {
				t.Fatal(n, err)
			}
			if (m.data[0] != 0) != (code != 0) || m.data[8] != code {
				t.Fatalf("transmission result = %x, expected code %d", m.data, code)
			}
			if n := req.body.budget.used.Load(); n != 0 {
				t.Errorf("request retained %d staged bytes", n)
			}
		})
	}
}

func TestPreview3StagedRequestBudget(t *testing.T) {
	var s async.Scheduler
	defer s.Close()
	budget := new(uploadBudget)
	// Model earlier requests without allocating the whole staging budget.
	const reserved = maxStagedBytes - 64
	budget.used.Store(reserved)
	a, _, done := newPR46Upload(t, &s)
	b, w, overflow := newPR46Upload(t, &s)
	a.body.budget, b.body.budget = budget, budget
	if _, err := a.body.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	m := &pr46Memory{data: make([]byte, 40)}
	u8 := async.TypeID(false, "u8")
	doneType := async.TypeID(true, "result<_,error-code>")
	if got, err := s.Transfer(w, u8, true, m.bytes(0, 1)); err != nil || got != 1 || !b.body.overflow {
		t.Fatalf("combined upload limit ignored: %d %v", got, err)
	}
	if got, err := s.Transfer(overflow, doneType, false, m.errorCodeResult(0)); err != nil || got != 0 || m.data[0] != 1 || m.data[8] != httpRequestBodySize {
		t.Fatalf("aggregate overflow: %d %v %x", got, err, m.data)
	}
	if err := a.Drop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := budget.used.Load(); n != reserved {
		t.Fatalf("budget after drop = %d, want %d", n, reserved)
	}
	n, err := s.Transfer(done, doneType, false, m.errorCodeResult(0))
	if err != nil || n != 0 || m.data[0] != 1 || m.data[8] != httpConnectionTerminated {
		t.Fatalf("abandoned request: %d %v %x", n, err, m.data)
	}
	c, _, _ := newPR46Upload(t, &s)
	c.body.budget = budget
	if _, err := c.body.Write([]byte("c")); err != nil {
		t.Fatalf("budget not reusable: %v", err)
	}
	if err := c.Drop(t.Context()); err != nil {
		t.Fatal(err)
	}
}

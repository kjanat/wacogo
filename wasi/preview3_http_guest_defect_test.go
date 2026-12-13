package wasi_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
)

const pr46HTTPGuestWAT = `(component $C
  (import "wasi:http/types@0.3.0" (instance $types
    (export "fields" (type $fields (sub resource)))
    (export "request" (type $request (sub resource)))
    (export "response" (type $response (sub resource)))
    (export "request-options" (type $options (sub resource)))
    (type $dns-t (record (field "rcode" (option string)) (field "info-code" (option u16))))
    (export "DNS-error-payload" (type $dns (eq $dns-t)))
    (type $tls-t (record (field "alert-id" (option u8)) (field "alert-message" (option string))))
    (export "TLS-alert-received-payload" (type $tls (eq $tls-t)))
    (type $size-t (record (field "field-name" (option string)) (field "field-size" (option u32))))
    (export "field-size-payload" (type $size (eq $size-t)))
    (type $ec-t (variant
      (case "DNS-timeout")
      (case "DNS-error" $dns)
      (case "destination-not-found")
      (case "destination-unavailable")
      (case "destination-IP-prohibited")
      (case "destination-IP-unroutable")
      (case "connection-refused")
      (case "connection-terminated")
      (case "connection-timeout")
      (case "connection-read-timeout")
      (case "connection-write-timeout")
      (case "connection-limit-reached")
      (case "TLS-protocol-error")
      (case "TLS-certificate-error")
      (case "TLS-alert-received" $tls)
      (case "HTTP-request-denied")
      (case "HTTP-request-length-required")
      (case "HTTP-request-body-size" (option u64))
      (case "HTTP-request-method-invalid")
      (case "HTTP-request-URI-invalid")
      (case "HTTP-request-URI-too-long")
      (case "HTTP-request-header-section-size" (option u32))
      (case "HTTP-request-header-size" (option $size))
      (case "HTTP-request-trailer-section-size" (option u32))
      (case "HTTP-request-trailer-size" $size)
      (case "HTTP-response-incomplete")
      (case "HTTP-response-header-section-size" (option u32))
      (case "HTTP-response-header-size" $size)
      (case "HTTP-response-body-size" (option u64))
      (case "HTTP-response-trailer-section-size" (option u32))
      (case "HTTP-response-trailer-size" $size)
      (case "HTTP-response-transfer-coding" (option string))
      (case "HTTP-response-content-coding" (option string))
      (case "HTTP-response-timeout")
      (case "HTTP-upgrade-failed")
      (case "HTTP-protocol-error")
      (case "loop-detected")
      (case "configuration-error")
      (case "internal-error" (option string))))
    (export "error-code" (type $ec (eq $ec-t)))
    (type $he-t (variant
      (case "invalid-syntax")
      (case "forbidden")
      (case "immutable")
      (case "size-exceeded")
      (case "other" (option string))))
    (export "header-error" (type $he (eq $he-t)))
    (type $append-result (result (error $he)))
    (type $unit-result (result))
    (type $body (stream u8))
    (type $trailers (future (result (option (own $fields)) (error $ec))))
    (type $transmitted (future (result (error $ec))))
    (type $created (tuple (own $request) $transmitted))
    (export "[constructor]fields" (func (result (own $fields))))
    (export "[method]fields.append" (func
      (param "self" (borrow $fields)) (param "name" string) (param "value" (list u8))
      (result $append-result)))
    (export "[static]request.new" (func
      (param "headers" (own $fields)) (param "contents" (option $body))
      (param "trailers" $trailers) (param "options" (option (own $options)))
      (result $created)))
    (export "[method]request.set-authority" (func
      (param "self" (borrow $request)) (param "authority" (option string))
      (result $unit-result)))))
  (alias export $types "fields" (type $fields))
  (alias export $types "request" (type $request))
  (alias export $types "response" (type $response))
  (alias export $types "error-code" (type $ec))
  (import "wasi:http/client@0.3.0" (instance $client
    (alias outer $C $request (type $req))
    (alias outer $C $response (type $resp))
    (alias outer $C $ec (type $err))
    (type $sent (result (own $resp) (error $err)))
    (export "send" (func async (param "request" (own $req)) (result $sent)))))
  (alias export $types "[constructor]fields" (func $fields-new-f))
  (alias export $types "[method]fields.append" (func $append-f))
  (alias export $types "[static]request.new" (func $request-new-f))
  (alias export $types "[method]request.set-authority" (func $set-authority-f))
  (type $body (stream u8))
  (type $trailers (future (result (option (own $fields)) (error $ec))))
  (type $transmitted (future (result (error $ec))))
  (type $prepared (tuple (own $request) $transmitted))
  (core module $libc
    (memory (export "memory") 160)
    (global $next (mut i32) (i32.const 9437184))
    (func (export "realloc") (param i32 i32 i32 i32) (result i32) (local $p i32)
      (local.set $p (i32.and
        (i32.add (global.get $next) (i32.sub (local.get 2) (i32.const 1)))
        (i32.sub (i32.const 0) (local.get 2))))
      (global.set $next (i32.add (local.get $p) (local.get 3)))
      (local.get $p)))
  (core instance $libc (instantiate $libc))
  (alias core export $libc "memory" (core memory $mem))
  (alias core export $libc "realloc" (core func $realloc))
  (canon lower (func $fields-new-f) (core func $fields-new))
  (canon lower (func $append-f) (memory $mem) (realloc $realloc) (core func $append))
  (canon lower (func $request-new-f) (memory $mem) (realloc $realloc) (core func $request-new))
  (canon lower (func $set-authority-f) (memory $mem) (core func $set-authority))
  (canon stream.new $body (core func $stream-new))
  (canon stream.write $body (memory $mem) (core func $stream-write))
  (canon stream.drop-writable $body (core func $stream-drop))
  (canon future.new $trailers (core func $future-new))
  (canon future.write $trailers async (memory $mem) (core func $future-write))
  (core module $guest
    (import "" "memory" (memory 1))
    (import "" "fields-new" (func $fields-new (result i32)))
    (import "" "append" (func $append (param i32 i32 i32 i32 i32 i32)))
    (import "" "request-new" (func $request-new (param i32 i32 i32 i32 i32 i32 i32)))
    (import "" "set-authority" (func $set-authority (param i32 i32 i32 i32) (result i32)))
    (import "" "stream-new" (func $stream-new (result i64)))
    (import "" "stream-write" (func $stream-write (param i32 i32 i32) (result i32)))
    (import "" "stream-drop" (func $stream-drop (param i32)))
    (import "" "future-new" (func $future-new (result i64)))
    (import "" "future-write" (func $future-write (param i32 i32) (result i32)))
    (data (i32.const 1024) "content-length")
    (data (i32.const 1040) "4")
    (data (i32.const 1048) "example.test")
    (data (i32.const 65536) "body")
    (func (export "relay") (param $body i32) (param $trailers i32) (result i32)
      (call $request-new (call $fields-new) (i32.const 1) (local.get $body) (local.get $trailers) (i32.const 0) (i32.const 0) (i32.const 512))
      (drop (call $set-authority (i32.load (i32.const 512)) (i32.const 1) (i32.const 1048) (i32.const 12)))
      (i32.const 512))
    (func (export "prepare") (param $len i32) (param $has-body i32) (param $content-length i32) (param $trailers i32) (result i32)
      (local $fields i32) (local $ends i64) (local $body-r i32) (local $body-w i32)
      (local $t-ends i64) (local $t-r i32) (local $t-w i32)
      (local.set $fields (call $fields-new))
      (if (local.get $content-length)
        (then (call $append (local.get $fields) (i32.const 1024) (i32.const 14) (i32.const 1040) (i32.const 1) (i32.const 256))))
      (local.set $t-ends (call $future-new))
      (local.set $t-r (i32.wrap_i64 (local.get $t-ends)))
      (local.set $t-w (i32.wrap_i64 (i64.shr_u (local.get $t-ends) (i64.const 32))))
      (if (local.get $has-body)
        (then
          (local.set $ends (call $stream-new))
          (local.set $body-r (i32.wrap_i64 (local.get $ends)))
          (local.set $body-w (i32.wrap_i64 (i64.shr_u (local.get $ends) (i64.const 32))))))
      (call $request-new (local.get $fields) (local.get $has-body) (local.get $body-r) (local.get $t-r) (i32.const 0) (i32.const 0) (i32.const 512))
      (drop (call $set-authority (i32.load (i32.const 512)) (i32.const 1) (i32.const 1048) (i32.const 12)))
      (if (local.get $has-body)
        (then
          (drop (call $stream-write (local.get $body-w) (i32.const 65536) (local.get $len)))
          (call $stream-drop (local.get $body-w))))
      (if (i32.lt_u (local.get $trailers) (i32.const 2))
        (then
          (i64.store (i32.const 576) (i64.const 0))
          (i64.store (i32.const 584) (i64.const 0))
          (i64.store (i32.const 592) (i64.const 0))
          (i64.store (i32.const 600) (i64.const 0))
          (i64.store (i32.const 608) (i64.const 0))
          (if (local.get $trailers)
            (then
              (i32.store8 (i32.const 576) (i32.const 1))
              (i32.store8 (i32.const 584) (i32.const 38))))
          (drop (call $future-write (local.get $t-w) (i32.const 576)))))
      (i32.const 512)))
  (core instance $g (instantiate $guest (with "" (instance
    (export "memory" (memory $mem))
    (export "fields-new" (func $fields-new))
    (export "append" (func $append))
    (export "request-new" (func $request-new))
    (export "set-authority" (func $set-authority))
    (export "stream-new" (func $stream-new))
    (export "stream-write" (func $stream-write))
    (export "stream-drop" (func $stream-drop))
    (export "future-new" (func $future-new))
    (export "future-write" (func $future-write))))))
  (func (export "prepare")
    (param "len" u32) (param "has-body" u32) (param "content-length" u32) (param "trailers" u32)
    (result $prepared)
    (canon lift (core func $g "prepare") (memory $mem)))
  (func (export "relay")
    (param "body" $body) (param "trailers" $trailers) (result $prepared)
    (canon lift (core func $g "relay") (memory $mem)))
  (export "send" (func $client "send")))`

const (
	pr46TrailersOk    = 0
	pr46TrailersErr   = 1
	pr46TrailersNever = 2

	pr46RequestBodySize = 17
	pr46StagingLimit    = 8 << 20
)

type pr46Upload struct {
	method string
	body   []byte
	err    error
}

type pr46RecordingDoer struct {
	mu      sync.Mutex
	fail    error
	uploads []pr46Upload
}

func (d *pr46RecordingDoer) Do(req *http.Request) (*http.Response, error) {
	if d.fail != nil {
		return nil, d.fail
	}
	var body []byte
	var err error
	if req.Body != nil {
		body, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	d.mu.Lock()
	d.uploads = append(d.uploads, pr46Upload{method: req.Method, body: body, err: err})
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody}, nil
}

func (d *pr46RecordingDoer) attempts() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.uploads)
}

func (d *pr46RecordingDoer) completed() []pr46Upload {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []pr46Upload
	for _, u := range d.uploads {
		if u.err == nil {
			out = append(out, u)
		}
	}
	return out
}

type pr46HTTPGuest struct {
	t    *testing.T
	ctx  context.Context
	inst *wacogo.ComponentInstance
}

func newPR46HTTPGuest(t *testing.T, doer wasi.HTTPDoer) *pr46HTTPGuest {
	t.Helper()
	inst := preview3Guest(t, &wasi.Config{HttpClient: doer}, pr46HTTPGuestWAT)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	return &pr46HTTPGuest{t: t, ctx: ctx, inst: inst}
}

func pr46Flag(b bool) wacogo.ValU32 {
	if b {
		return 1
	}
	return 0
}

func (g *pr46HTTPGuest) prepare(size uint32, hasBody, contentLength bool, trailers uint32) (*wacogo.ValOwnHandle, *wacogo.ValFuture) {
	g.t.Helper()
	got, err := g.inst.ExportedFunc("prepare").Call(g.ctx, wacogo.ValU32(size), pr46Flag(hasBody), pr46Flag(contentLength), wacogo.ValU32(trailers))
	if err != nil {
		g.t.Fatalf("prepare: %v", err)
	}
	parts, ok := got[0].(*wacogo.ValRecord)
	if !ok {
		g.t.Fatalf("prepare returned %T", got[0])
	}
	req, ok := parts.FieldByIndex(0).(*wacogo.ValOwnHandle)
	if !ok {
		g.t.Fatalf("prepare returned request %T", parts.FieldByIndex(0))
	}
	done, ok := parts.FieldByIndex(1).(*wacogo.ValFuture)
	if !ok {
		g.t.Fatalf("prepare returned transmission future %T", parts.FieldByIndex(1))
	}
	g.t.Cleanup(func() {
		_ = req.Drop(context.Background())
		_ = done.Close()
	})
	return req, done
}

func (g *pr46HTTPGuest) send(req *wacogo.ValOwnHandle) (*wacogo.ValResult, error) {
	g.t.Helper()
	got, err := g.inst.ExportedFunc("send").Call(g.ctx, req)
	if err != nil {
		return nil, err
	}
	r, ok := got[0].(*wacogo.ValResult)
	if !ok {
		g.t.Fatalf("send returned %T", got[0])
	}
	if r.IsOk() {
		if resp, ok := r.Ok().(*wacogo.ValOwnHandle); ok {
			if err := resp.Drop(g.ctx); err != nil {
				g.t.Fatalf("drop response: %v", err)
			}
		}
	}
	return r, nil
}

func (g *pr46HTTPGuest) await(done *wacogo.ValFuture) *wacogo.ValResult {
	g.t.Helper()
	v, err := done.Await(g.ctx)
	if err != nil {
		g.t.Fatalf("await transmission future: %v", err)
	}
	r, ok := v.(*wacogo.ValResult)
	if !ok {
		g.t.Fatalf("transmission future value %T", v)
	}
	return r
}

func (g *pr46HTTPGuest) resolvedBeforeSend(done *wacogo.ValFuture) (wacogo.Val, bool) {
	ctx, cancel := context.WithTimeout(g.ctx, 200*time.Millisecond)
	defer cancel()
	v, err := done.Await(ctx)
	return v, err == nil
}

func pr46ErrorCase(t *testing.T, r *wacogo.ValResult) (uint32, bool) {
	t.Helper()
	if r.IsOk() {
		return 0, false
	}
	v, ok := r.Err().(*wacogo.ValVariant)
	if !ok {
		t.Fatalf("error payload %T", r.Err())
	}
	return v.Discriminant(), true
}

func TestPreview3TrailersErrAbortsUpload(t *testing.T) {
	for _, tc := range []struct {
		name          string
		contentLength bool
	}{
		{"no-content-length", false},
		{"matching-content-length", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doer := &pr46RecordingDoer{}
			g := newPR46HTTPGuest(t, doer)
			req, _ := g.prepare(4, true, tc.contentLength, pr46TrailersErr)
			_, _ = g.send(req)
			if done := doer.completed(); len(done) != 0 {
				t.Fatalf("aborted upload reached the HTTP client as a complete %s with body %q", done[0].method, done[0].body)
			}
		})
	}
}

func TestPreview3UnfinishedUploadIsNotSentComplete(t *testing.T) {
	doer := &pr46RecordingDoer{}
	g := newPR46HTTPGuest(t, doer)
	req, _ := g.prepare(4, true, false, pr46TrailersNever)
	_, _ = g.send(req)
	if done := doer.completed(); len(done) != 0 {
		t.Fatalf("upload without a trailers result reached the HTTP client as a complete %s with body %q", done[0].method, done[0].body)
	}
}

func TestPreview3TransmissionFutureErrWhenClientFails(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hasBody bool
	}{
		{"with-body", true},
		{"without-body", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newPR46HTTPGuest(t, &pr46RecordingDoer{fail: errors.New("connection refused by test")})
			req, done := g.prepare(4, tc.hasBody, false, pr46TrailersOk)
			sent, err := g.send(req)
			if err != nil {
				t.Fatal(err)
			}
			if _, failed := pr46ErrorCase(t, sent); !failed {
				t.Fatal("send succeeded although the HTTP client failed")
			}
			if r := g.await(done); r.IsOk() {
				t.Fatal("transmission future reported ok for a request the HTTP client rejected")
			}
		})
	}
}

func TestPreview3TransmissionFuturePendingUntilSendSucceeds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hasBody bool
	}{
		{"with-body", true},
		{"without-body", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doer := &pr46RecordingDoer{}
			g := newPR46HTTPGuest(t, doer)
			req, done := g.prepare(4, tc.hasBody, false, pr46TrailersOk)
			if v, resolved := g.resolvedBeforeSend(done); resolved {
				t.Fatalf("transmission future resolved to %v before client.send", v)
			}
			sent, err := g.send(req)
			if err != nil {
				t.Fatal(err)
			}
			if code, failed := pr46ErrorCase(t, sent); failed {
				t.Fatalf("send failed with error-code case %d", code)
			}
			if r := g.await(done); !r.IsOk() {
				t.Fatalf("transmission future reported %v after a successful send", r.Err())
			}
			if len(doer.completed()) != 1 {
				t.Fatalf("HTTP client saw %d complete requests, want 1", len(doer.completed()))
			}
		})
	}
}

func TestPreview3OversizedUploadReportsRequestBodySizeEverywhere(t *testing.T) {
	doer := &pr46RecordingDoer{}
	g := newPR46HTTPGuest(t, doer)
	req, done := g.prepare(pr46StagingLimit+1, true, false, pr46TrailersOk)
	sent, err := g.send(req)
	if err != nil {
		t.Fatal(err)
	}
	if code, failed := pr46ErrorCase(t, sent); !failed || code != pr46RequestBodySize {
		t.Fatalf("send: error-code case %d (failed=%t), want %d", code, failed, pr46RequestBodySize)
	}
	if code, failed := pr46ErrorCase(t, g.await(done)); !failed || code != pr46RequestBodySize {
		t.Fatalf("transmission future: error-code case %d (failed=%t), want %d like send", code, failed, pr46RequestBodySize)
	}
	if n := doer.attempts(); n != 0 {
		t.Fatalf("HTTP client saw %d requests for an oversized upload", n)
	}
}

func TestPreview3StagedUploadsShareOneLimit(t *testing.T) {
	doer := &pr46RecordingDoer{}
	g := newPR46HTTPGuest(t, doer)
	const size = 6 << 20
	first, _ := g.prepare(size, true, false, pr46TrailersOk)
	second, _ := g.prepare(size, true, false, pr46TrailersOk)
	sent, err := g.send(first)
	if err != nil {
		t.Fatal(err)
	}
	if code, failed := pr46ErrorCase(t, sent); failed {
		t.Fatalf("first upload within the limit failed with error-code case %d", code)
	}
	sent, err = g.send(second)
	if err == nil {
		if _, failed := pr46ErrorCase(t, sent); !failed {
			t.Fatalf("second upload succeeded with %d MiB staged in one instance, limit %d MiB", 2*size>>20, pr46StagingLimit>>20)
		}
	}
	if done := doer.completed(); len(done) != 1 || len(done[0].body) != size {
		t.Fatalf("HTTP client saw %d complete requests, want only the first", len(done))
	}
}

func TestPreview3DroppedRequestReleasesStagedShare(t *testing.T) {
	doer := &pr46RecordingDoer{}
	g := newPR46HTTPGuest(t, doer)
	const size = 6 << 20
	dropped, droppedDone := g.prepare(size, true, false, pr46TrailersOk)
	if err := dropped.Drop(g.ctx); err != nil {
		t.Fatal(err)
	}
	if err := droppedDone.Close(); err != nil {
		t.Fatal(err)
	}
	req, _ := g.prepare(size, true, false, pr46TrailersOk)
	sent, err := g.send(req)
	if err != nil {
		t.Fatal(err)
	}
	if code, failed := pr46ErrorCase(t, sent); failed {
		t.Fatalf("upload after dropping an earlier request failed with error-code case %d", code)
	}
	if done := doer.completed(); len(done) != 1 || len(done[0].body) != size {
		t.Fatalf("HTTP client saw %d complete requests, want 1 with %d bytes", len(done), size)
	}
}

func TestPreview3TwoUploadsUnderSharedLimitBothSend(t *testing.T) {
	doer := &pr46RecordingDoer{}
	g := newPR46HTTPGuest(t, doer)
	const size = 3 << 20
	first, _ := g.prepare(size, true, false, pr46TrailersOk)
	second, _ := g.prepare(size, true, false, pr46TrailersOk)
	for i, req := range []*wacogo.ValOwnHandle{first, second} {
		sent, err := g.send(req)
		if err != nil {
			t.Fatal(err)
		}
		if code, failed := pr46ErrorCase(t, sent); failed {
			t.Fatalf("upload %d failed with error-code case %d", i, code)
		}
	}
	done := doer.completed()
	if len(done) != 2 || len(done[0].body) != size || len(done[1].body) != size {
		t.Fatalf("HTTP client saw %d complete requests, want 2 of %d bytes", len(done), size)
	}
}

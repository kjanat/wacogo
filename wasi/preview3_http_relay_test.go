package wasi_test

import (
	"io"
	"testing"

	"github.com/kjanat/wacogo"
)

// Go supplies the readable stream instead of the guest writing into a new
// guest stream. Both ends of the resulting transfer belong to host code.
// The client.send re-export must still drive the upload to completion.
func TestPreview3HTTPGoStreamRelay(t *testing.T) {
	for _, tc := range []struct {
		name     string
		abort    bool
		fail     error
		wantCode uint32
	}{
		{name: "delivered"},
		{name: "transport error", fail: io.ErrUnexpectedEOF, wantCode: 38}, // internal-error
		{name: "aborted", abort: true, wantCode: 7},                        // connection-terminated
	} {
		t.Run(tc.name, func(t *testing.T) {
			doer := &pr46RecordingDoer{fail: tc.fail}
			g := newPR46HTTPGuest(t, doer)
			body := wacogo.NewValStream(wacogo.ValU8('G'), wacogo.ValU8('o'))
			trailer := wacogo.ValResultOk(wacogo.ValOptionNone())
			if tc.abort {
				trailer = wacogo.ValResultErr(wacogo.NewValVariant(7, nil)) // connection-terminated
			}
			got, err := g.inst.ExportedFunc("relay").Call(g.ctx, body, wacogo.NewValFuture(trailer))
			if err != nil {
				t.Fatalf("request.new: %v", err)
			}
			pair := got[0].(*wacogo.ValRecord)
			req := pair.FieldByIndex(0).(*wacogo.ValOwnHandle)
			done := pair.FieldByIndex(1).(*wacogo.ValFuture)
			defer done.Close()
			sent, err := g.send(req)
			if err != nil {
				t.Fatalf("client.send: %v", err)
			}
			wantOK := tc.wantCode == 0
			result := g.await(done)
			for name, r := range map[string]*wacogo.ValResult{"send": sent, "transmission": result} {
				if code, failed := pr46ErrorCase(t, r); failed == wantOK || code != tc.wantCode {
					t.Fatalf("%s: ok=%t, code=%d, want ok=%t, code=%d", name, !failed, code, wantOK, tc.wantCode)
				}
			}
			uploads := doer.completed()
			if wantOK && (len(uploads) != 1 || string(uploads[0].body) != "Go") {
				t.Fatalf("uploads = %v, want exactly one body containing Go", uploads)
			}
			if tc.abort && doer.attempts() != 0 {
				t.Fatalf("aborted body reached client: %v", uploads)
			}
		})
	}
}

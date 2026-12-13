// Package wasi provides WASI Preview 2 bindings via NewWorld and experimental
// mixed Preview 2 and Preview 3 bindings via NewPreview3World.
//
// HTTP egress is governed by Config.HttpClient, which is an HTTPDoer.
// To deny or modify outgoing requests, supply a custom Doer:
//
//	type policyDoer struct{ inner *http.Client }
//
//	func (p *policyDoer) Do(r *http.Request) (*http.Response, error) {
//		if strings.HasSuffix(r.URL.Hostname(), ".internal") {
//			return nil, &types.CodedError{
//				Code: types.ErrorCodeHTTPRequestDenied{},
//				Msg:  "egress to *.internal blocked by policy",
//			}
//		}
//		r.Header.Set("X-Trace-Id", newTraceID())
//		return p.inner.Do(r)
//	}
//
//	cfg := wasi.Config{HttpClient: &policyDoer{inner: http.DefaultClient}}
//
// Preview 2 maps plain errors to ErrorCodeInternalError and passes through
// the code in *types.CodedError. Preview 3 recognizes HTTP-request-denied
// and context deadline errors. Other transport failures map to internal-error.
package wasi

//go:generate go run github.com/kjanat/wacogo/cmd/wacogo-witgen generate --format gofumpt -w wasi:wacogo/imports -o ../internal/wasi/gen -p github.com/kjanat/wacogo/internal/wasi/gen ../internal/wasi/wit/

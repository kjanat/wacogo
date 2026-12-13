package wasi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/internal/canon"
	"github.com/kjanat/wacogo/internal/core"
	httptypes "github.com/kjanat/wacogo/wasi/http/types"
)

type p3Request struct {
	method, scheme, authority, path string
	headers                         http.Header
	body                            httpUpload
	scheduler                       *async.Scheduler
	trailers                        *canon.HostFuture
	sending                         bool
}

func (r *p3Request) Drop(context.Context) error {
	if r.sending {
		// client.send took ownership before releasing the guest handle.
		return nil
	}
	return r.finish(httpConnectionTerminated)
}

func (r *p3Request) finish(code byte) error {
	err := r.body.finish(code)
	if r.trailers != nil {
		err = errors.Join(err, r.trailers.Close())
		r.trailers = nil
	}
	return err
}

type p3Response struct {
	*http.Response
}

func (r *p3Response) Drop(context.Context) error {
	if r.Body == nil {
		return nil
	}
	body := r.Body
	r.Body = nil
	return body.Close()
}

func futureType(typ core.Type) async.PayloadID {
	return async.TypeID(true, core.AsyncElementKind(typ.(core.TypeFuture).Elem))
}

func newHTTPRequest(ctx context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
	s := async.FromContext(ctx)
	if s == nil {
		return errors.New("wasi:http: no scheduler")
	}
	fields, own, err := httpTake[httptypes.Fields](cc, h, "fields", stack[0])
	if err != nil {
		return err
	}
	entries, err := fields.Entries(ctx)
	if err = errors.Join(err, own.Drop(ctx)); err != nil {
		return err
	}
	req := &p3Request{method: "GET", scheme: "https", path: "/", headers: make(http.Header), scheduler: s}
	for _, entry := range entries {
		req.headers.Add(entry.F0, string(entry.F1))
	}
	typ := cc.Instance().ExportedFunc("[static]request.new").Type()
	if uint32(stack[4]) != 0 {
		return errors.New("wasi:http: unsupported request options")
	}
	var stream uint32
	if uint32(stack[1]) != 0 {
		stream = uint32(stack[2])
		if stream == 0 {
			return errors.New("wasi:http: invalid upload stream")
		}
	}
	req.body.budget = h.UserState().(*uploadBudget)
	req.trailers, err = core.TakeHostFuture(h.Core(), s, uint32(stack[3]), typ.Params[2].Type.(core.TypeFuture))
	if err != nil {
		return err
	}
	id := futureType(typ.Results[0].Type.(core.TypeTuple).Types[1])
	done, err := s.WriteHTTPBody(stream, &req.body, id)
	if err != nil {
		return errors.Join(err, req.Drop(ctx))
	}
	return writePair(ctx, cc, stack, httpOwn(cc, h, "request", req), done)
}

func setRequestField(field string) host.Func {
	return func(_ context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
		r, err := httpLookup[*p3Request](h, uint32(stack[0]))
		if err != nil {
			return err
		}
		tag := uint32(stack[1])
		stack[0] = 1
		switch field {
		case "method":
			methods := [...]string{"GET", "HEAD", "POST", "PUT", "DELETE", "CONNECT", "OPTIONS", "TRACE", "PATCH"}
			if tag < uint32(len(methods)) {
				r.method = methods[tag]
			} else {
				data, err := httpBytes(cc, stack[2:])
				if err != nil {
					return err
				}
				if len(data) == 0 {
					return nil
				}
				if _, err := http.NewRequest(string(data), "http://localhost", nil); err != nil {
					return nil
				}
				r.method = string(data)
			}
		case "scheme":
			if tag == 0 {
				r.scheme = "https"
			} else {
				switch uint32(stack[2]) {
				case 0:
					r.scheme = "http"
				case 1:
					r.scheme = "https"
				default:
					return nil
				}
			}
		case "authority", "path-with-query":
			var value string
			if tag != 0 {
				data, err := httpBytes(cc, stack[2:])
				if err != nil {
					return err
				}
				value = string(data)
			}
			if field == "authority" {
				if strings.ContainsAny(value, "/?#@") {
					return nil
				}
				if _, err := url.Parse("https://" + value); err != nil {
					return nil
				}
				r.authority = value
			} else {
				if value == "" {
					value = "/"
				}
				if !strings.HasPrefix(value, "/") {
					return nil
				}
				if _, err := url.ParseRequestURI(value); err != nil {
					return nil
				}
				r.path = value
			}
		}
		stack[0] = 0
		return nil
	}
}

// request/response error-code contains an optional u64, so both the variant
// payload and the result payload are 8-aligned and the result spans 40 bytes.
func sendHTTP(types *host.ComponentInstance, client HTTPDoer) host.Func {
	return func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		req, own, err := httpTake[*p3Request](cc, types, "request", stack[0])
		if err != nil {
			return err
		}
		req.sending = true
		if err = own.Drop(ctx); err != nil {
			return errors.Join(err, req.finish(httpInternalError))
		}
		response, code, err := req.send(ctx, client)
		if err != nil {
			return err
		}
		var result [40]byte
		if code != 0 {
			result[0], result[8] = 1, code
		} else {
			handle := httpOwn(cc, types, "response", &p3Response{response})
			binary.LittleEndian.PutUint32(result[8:], handle)
		}
		return writeReturn(ctx, cc, stack, 8, result[:])
	}
}

// request.new uses the trailers future to distinguish a complete body from
// an aborted one. A closed byte stream alone is insufficient, including when
// the request has no Content-Length. Wait for either end to report failure.
func (r *p3Request) waitUpload(ctx context.Context) (byte, error) {
	for {
		closed := r.body.isClosed()
		if closed && r.body.failure != 0 {
			return r.body.failure, nil
		}
		if r.trailers != nil && r.trailers.Ready() {
			value, err := r.trailers.Await(ctx)
			if err != nil {
				return 0, err
			}
			r.trailers = nil
			result := value.(*core.ValResult)
			if !result.IsOk() {
				return httpConnectionTerminated, nil
			}
			opt := result.Ok().(*core.ValOption)
			if !opt.IsNone() {
				// This client does not serialize trailer fields. Consume their
				// owned resource rather than silently dropping the fields.
				return httpProtocolError, opt.Val().(*core.ValOwnHandle).Drop(ctx)
			}
		}
		if closed && r.trailers == nil {
			return 0, nil
		}
		if err := r.scheduler.WaitUntil(ctx, func() bool {
			return !closed && r.body.isClosed() || r.trailers != nil && r.trailers.Ready()
		}); err != nil {
			return 0, err
		}
	}
}

func (r *p3Request) send(ctx context.Context, client HTTPDoer) (response *http.Response, code byte, err error) {
	defer func() {
		completion := code
		if completion == 0 && response == nil {
			completion = httpConnectionTerminated
		}
		if failure := r.finish(completion); failure != nil {
			if response != nil && response.Body != nil {
				failure = errors.Join(failure, response.Body.Close())
			}
			err = errors.Join(err, failure)
		}
	}()
	if r.authority == "" {
		return nil, httpInvalidURI, nil
	}
	if code, err = r.waitUpload(ctx); err != nil || code != 0 {
		return nil, code, err
	}
	if length := r.headers.Get("Content-Length"); length != "" {
		if length != strconv.Itoa(r.body.data.Len()) {
			return nil, httpRequestBodySize, nil
		}
		r.headers.Del("Content-Length")
	}
	out, err := http.NewRequestWithContext(ctx, r.method, r.scheme+"://"+r.authority+r.path, bytes.NewReader(r.body.data.Bytes()))
	if err != nil {
		return nil, httpInvalidURI, nil
	}
	out.Header = r.headers
	response, err = awaitHTTP(ctx, client, out)
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		code, interrupted := httpFailure(ctx, err)
		return nil, code, interrupted
	}
	if response == nil {
		return nil, httpIncompleteResponse, nil
	}
	if response.Body == nil {
		response.Body = http.NoBody
	}
	return response, 0, nil
}

// Distinguish cancellation of the calling task from a failed HTTP request.
// A transport deadline is a WIT error, but a scheduler interrupt must unwind
// the call so the guest sees CANCELLED_BEFORE_RETURN.
func httpFailure(ctx context.Context, err error) (code byte, interrupted error) {
	if async.IsStopped(err) {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if coded, ok := errors.AsType[*httptypes.CodedError](err); ok {
		if _, ok := coded.Code.(httptypes.ErrorCodeHTTPRequestDenied); ok {
			return 15, nil
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return 33, nil
	}
	return 38, nil
}

func httpStatus(_ context.Context, _ *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
	r, err := httpLookup[*p3Response](h, uint32(stack[0]))
	if err != nil {
		return err
	}
	stack[0] = uint64(r.StatusCode)
	return nil
}

func httpHeaders(_ context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
	r, err := httpLookup[*p3Response](h, uint32(stack[0]))
	if err != nil {
		return err
	}
	stack[0] = uint64(httpOwn(cc, h, "fields", httptypes.NewFieldsFromHeader(r.Header, true)))
	return nil
}

func consumeHTTPBody(ctx context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
	s := async.FromContext(ctx)
	if s == nil {
		return errors.New("wasi:http: no scheduler")
	}
	typ := cc.Instance().ExportedFunc("[static]response.consume-body").Type()
	if err := s.Drop(uint32(stack[1]), futureType(typ.Params[1].Type), false); err != nil {
		return err
	}
	response, own, err := httpTake[*p3Response](cc, h, "response", stack[0])
	if err != nil {
		return err
	}
	body := response.Body
	response.Body = nil
	if err = own.Drop(ctx); err != nil {
		return errors.Join(err, body.Close())
	}
	id := futureType(typ.Results[0].Type.(core.TypeTuple).Types[1])
	stream, done, err := s.ReadHTTPBody(body, id)
	if err != nil {
		return errors.Join(err, body.Close())
	}
	return writePair(ctx, cc, stack, stream, done)
}

// Keep the request context live until its streaming body is closed. Cancelling
// at the end of Do would truncate a response after headers were received.
type responseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *responseBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

func awaitHTTP(ctx context.Context, client HTTPDoer, req *http.Request) (*http.Response, error) {
	requestCtx, cancel := context.WithCancel(ctx)
	delivered := false
	defer func() {
		if !delivered {
			cancel()
		}
	}()
	r, err := async.RunIO(ctx, func() (*http.Response, error) {
		return client.Do(req.WithContext(requestCtx))
	}, func(r *http.Response) {
		if r != nil && r.Body != nil {
			_ = r.Body.Close()
		}
	})
	if err == nil && r != nil && r.Body != nil {
		r.Body = &responseBody{r.Body, cancel}
		delivered = true
	}
	return r, err
}

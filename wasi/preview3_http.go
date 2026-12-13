package wasi

import (
	"context"
	"net/http"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
)

// addHTTP binds the client and the types it consumes to the same resource
// identities. The request sender uses the same egress policy as Preview 2.
func (w *World) addHTTP(ctx context.Context, e *wacogo.Engine, cfg *Config, opts []host.InstantiateOption) error {
	b := e.NewHostBuilder("wasi:http/types@0.3.0")
	if err := registerHTTPTypes(b); err != nil {
		return err
	}
	types, err := w.buildNamed(ctx, b, "wasi:http/types@0.3.0", append(opts, host.WithUserState(&uploadBudget{})))
	if err != nil {
		return err
	}
	client := cfg.HttpClient
	if client == nil {
		client = http.DefaultClient
	}
	b = e.NewHostBuilder("wasi:http/client@0.3.0")
	request := b.AddResourceRef("request")
	response := b.AddResourceRef("response")
	errCode := httpErrorType(b)
	b.AddFunction("send", &host.FuncType{Async: true, Params: []host.Param{{Name: "request", Type: request.Own()}}, Results: []host.ResultDecl{{Type: host.Result{Ok: response.Own(), Err: errCode}}}}, sendHTTP(types, client))
	opts = append(opts, host.WithResourceFrom(request, types.Core(), "request"), host.WithResourceFrom(response, types.Core(), "response"))
	_, err = w.buildNamed(ctx, b, "wasi:http/client@0.3.0", opts)
	return err
}

func httpErrorType(b *host.Builder) *host.TypeRef {
	optString := host.Option{Inner: host.String}
	optU32 := host.Option{Inner: host.U32}
	optU64 := host.Option{Inner: host.U64}
	dns := b.AddType("DNS-error-payload", host.Record{Fields: []host.Field{
		{Name: "rcode", Type: optString}, {Name: "info-code", Type: host.Option{Inner: host.U16}},
	}})
	tls := b.AddType("TLS-alert-received-payload", host.Record{Fields: []host.Field{
		{Name: "alert-id", Type: host.Option{Inner: host.U8}}, {Name: "alert-message", Type: optString},
	}})
	size := b.AddType("field-size-payload", host.Record{Fields: []host.Field{
		{Name: "field-name", Type: optString}, {Name: "field-size", Type: optU32},
	}})
	return b.AddType("error-code", host.Variant{Cases: []host.Case{
		{Name: "DNS-timeout"},
		{Name: "DNS-error", Payload: dns},
		{Name: "destination-not-found"},
		{Name: "destination-unavailable"},
		{Name: "destination-IP-prohibited"},
		{Name: "destination-IP-unroutable"},
		{Name: "connection-refused"},
		{Name: "connection-terminated"},
		{Name: "connection-timeout"},
		{Name: "connection-read-timeout"},
		{Name: "connection-write-timeout"},
		{Name: "connection-limit-reached"},
		{Name: "TLS-protocol-error"},
		{Name: "TLS-certificate-error"},
		{Name: "TLS-alert-received", Payload: tls},
		{Name: "HTTP-request-denied"},
		{Name: "HTTP-request-length-required"},
		{Name: "HTTP-request-body-size", Payload: optU64},
		{Name: "HTTP-request-method-invalid"},
		{Name: "HTTP-request-URI-invalid"},
		{Name: "HTTP-request-URI-too-long"},
		{Name: "HTTP-request-header-section-size", Payload: optU32},
		{Name: "HTTP-request-header-size", Payload: host.Option{Inner: size}},
		{Name: "HTTP-request-trailer-section-size", Payload: optU32},
		{Name: "HTTP-request-trailer-size", Payload: size},
		{Name: "HTTP-response-incomplete"},
		{Name: "HTTP-response-header-section-size", Payload: optU32},
		{Name: "HTTP-response-header-size", Payload: size},
		{Name: "HTTP-response-body-size", Payload: optU64},
		{Name: "HTTP-response-trailer-section-size", Payload: optU32},
		{Name: "HTTP-response-trailer-size", Payload: size},
		{Name: "HTTP-response-transfer-coding", Payload: optString},
		{Name: "HTTP-response-content-coding", Payload: optString},
		{Name: "HTTP-response-timeout"},
		{Name: "HTTP-upgrade-failed"},
		{Name: "HTTP-protocol-error"},
		{Name: "loop-detected"},
		{Name: "configuration-error"},
		{Name: "internal-error", Payload: optString},
	}})
}

func registerHTTPTypes(b *host.Builder) error {
	fields := b.AddResource("fields", httpDtor)
	for _, alias := range []string{"headers", "trailers"} {
		if err := b.AddResourceAlias(alias, fields); err != nil {
			return err
		}
	}
	req := b.AddResource("request", httpDtor)
	resp := b.AddResource("response", httpDtor)
	opts := b.AddResource("request-options", httpDtor)
	code := httpErrorType(b)
	status := b.AddType("status-code", host.U16)
	fieldName := b.AddType("field-name", host.String)
	fieldValue := b.AddType("field-value", host.List{Elem: host.U8})
	fieldPair := host.Tuple{Types: []host.TypeExpr{fieldName, fieldValue}}
	headerErr := b.AddType("header-error", host.Variant{Cases: []host.Case{
		{Name: "invalid-syntax"}, {Name: "forbidden"}, {Name: "immutable"}, {Name: "size-exceeded"}, {Name: "other", Payload: host.Option{Inner: host.String}},
	}})
	scheme := b.AddType("scheme", host.Variant{Cases: []host.Case{{Name: "HTTP"}, {Name: "HTTPS"}, {Name: "other", Payload: host.String}}})
	method := b.AddType("method", host.Variant{Cases: []host.Case{
		{Name: "get"},
		{Name: "head"},
		{Name: "post"},
		{Name: "put"},
		{Name: "delete"},
		{Name: "connect"},
		{Name: "options"},
		{Name: "trace"},
		{Name: "patch"},
		{Name: "other", Payload: host.String},
	}})
	bytes := host.Stream{Elem: host.U8}
	trailers := host.Future{Elem: host.Result{Ok: host.Option{Inner: fields.Own()}, Err: code}}
	done := host.Future{Elem: host.Result{Err: code}}

	add := func(name string, fn host.Func, res host.TypeExpr, params ...host.Param) {
		ft := outputType(res)
		ft.Params = params
		b.AddFunction(name, ft, fn)
	}
	add("[constructor]fields", newHTTPFields, fields.Own())
	add("[method]fields.append", appendHTTPField, host.Result{Err: headerErr}, host.Param{Name: "self", Type: fields.Borrow()}, host.Param{Name: "name", Type: fieldName}, host.Param{Name: "value", Type: fieldValue})
	add("[method]fields.copy-all", copyHTTPFields, host.List{Elem: fieldPair}, host.Param{Name: "self", Type: fields.Borrow()})
	add("[static]request.new", newHTTPRequest, host.Tuple{Types: []host.TypeExpr{req.Own(), done}},
		host.Param{Name: "headers", Type: fields.Own()}, host.Param{Name: "contents", Type: host.Option{Inner: bytes}},
		host.Param{Name: "trailers", Type: trailers}, host.Param{Name: "options", Type: host.Option{Inner: opts.Own()}})
	for _, p := range []host.Param{{Name: "method", Type: method}, {Name: "path-with-query", Type: host.Option{Inner: host.String}}, {Name: "scheme", Type: host.Option{Inner: scheme}}, {Name: "authority", Type: host.Option{Inner: host.String}}} {
		add("[method]request.set-"+p.Name, setRequestField(p.Name), host.Result{}, host.Param{Name: "self", Type: req.Borrow()}, p)
	}
	add("[method]response.get-status-code", httpStatus, status, host.Param{Name: "self", Type: resp.Borrow()})
	add("[method]response.get-headers", httpHeaders, fields.Own(), host.Param{Name: "self", Type: resp.Borrow()})
	add("[static]response.consume-body", consumeHTTPBody, host.Tuple{Types: []host.TypeExpr{bytes, trailers}},
		host.Param{Name: "this", Type: resp.Own()}, host.Param{Name: "res", Type: done})
	return nil
}

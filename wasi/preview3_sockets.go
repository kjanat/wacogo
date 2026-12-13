package wasi

import (
	"context"
	"errors"

	"github.com/kjanat/wacogo/host"
)

// The default world has no raw network capability. Socket creation and
// name lookup return the WIT access-denied case. In particular, linking a
// component that happens to import sockets must not grant network access.
func deniedSocket(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
	// result discriminant 1, followed by the error-code variant at offset 4.
	// Both error-code variants have a largest payload of option<string>.
	var data [20]byte
	data[0] = 1
	return writeReturn(ctx, cc, stack, 4, data[:])
}

func socketErrors(b *host.Builder, names ...string) host.TypeExpr {
	var cases []host.Case
	for _, n := range names {
		cases = append(cases, host.Case{Name: n})
	}
	cases = append(cases, host.Case{Name: "other", Payload: host.Option{Inner: host.String}})
	return b.AddType("error-code", host.Variant{Cases: cases})
}

func socketIPs(b *host.Builder) (v4, v6, ip host.TypeExpr) {
	v4 = b.AddType("ipv4-address", host.Tuple{Types: []host.TypeExpr{host.U8, host.U8, host.U8, host.U8}})
	v6 = b.AddType("ipv6-address", host.Tuple{Types: []host.TypeExpr{host.U16, host.U16, host.U16, host.U16, host.U16, host.U16, host.U16, host.U16}})
	ip = b.AddType("ip-address", host.Variant{Cases: []host.Case{{Name: "ipv4", Payload: v4}, {Name: "ipv6", Payload: v6}}})
	return v4, v6, ip
}

func registerNameLookup(b *host.Builder) {
	_, _, ip := socketIPs(b)
	code := socketErrors(b, "access-denied", "invalid-argument", "name-unresolvable", "temporary-resolver-failure", "permanent-resolver-failure")
	ft := outputType(host.Result{Ok: host.List{Elem: ip}, Err: code})
	ft.Async = true
	ft.Params = []host.Param{{Name: "name", Type: host.String}}
	b.AddFunction("resolve-addresses", ft, deniedSocket)
}

func registerSockets(b *host.Builder) {
	family := b.AddType("ip-address-family", host.Enum{Cases: []string{"ipv4", "ipv6"}})
	code := socketErrors(b, "access-denied", "not-supported", "invalid-argument", "out-of-memory", "timeout", "invalid-state", "address-not-bindable", "address-in-use", "remote-unreachable", "connection-refused", "connection-broken", "connection-reset", "connection-aborted", "datagram-too-large")
	v4, v6, _ := socketIPs(b)
	port := host.Field{Name: "port", Type: host.U16}
	addr4 := b.AddType("ipv4-socket-address", host.Record{Fields: []host.Field{port, {Name: "address", Type: v4}}})
	addr6 := b.AddType("ipv6-socket-address", host.Record{Fields: []host.Field{port, {Name: "flow-info", Type: host.U32}, {Name: "address", Type: v6}, {Name: "scope-id", Type: host.U32}}})
	addr := b.AddType("ip-socket-address", host.Variant{Cases: []host.Case{{Name: "ipv4", Payload: addr4}, {Name: "ipv6", Payload: addr6}}})
	duration := b.AddType("duration", host.U64)
	result := func(t host.TypeExpr) host.TypeExpr { return host.Result{Ok: t, Err: code} }
	value := func(t host.TypeExpr) host.Param { return host.Param{Name: "value", Type: t} }
	for _, name := range []string{"tcp-socket", "udp-socket"} {
		rt := b.AddResource(name, nil)
		create := outputType(result(rt.Own()))
		create.Params = []host.Param{{Name: "address-family", Type: family}}
		b.AddFunction("[static]"+name+".create", create, deniedSocket)
		method := func(op string, async bool, out host.TypeExpr, params ...host.Param) {
			ft := outputType(out)
			ft.Async = async
			ft.Params = append([]host.Param{{Name: "self", Type: rt.Borrow()}}, params...)
			// There can be no live socket of this resource type in a world
			// which denied its creation. Never silently accept a forged handle.
			b.AddFunction("[method]"+name+"."+op, ft, func(context.Context, *host.CallContext, *host.ComponentInstance, []uint64) error {
				return errors.New("wasi: no socket capability")
			})
		}
		tcp := name == "tcp-socket"
		method("bind", false, result(nil), host.Param{Name: "local-address", Type: addr})
		method("connect", tcp, result(nil), host.Param{Name: "remote-address", Type: addr})
		method("get-local-address", false, result(addr))
		method("get-remote-address", false, result(addr))
		method("get-address-family", false, family)
		for _, opt := range []string{"receive-buffer-size", "send-buffer-size"} {
			method("set-"+opt, false, result(nil), value(host.U64))
			if !tcp {
				method("get-"+opt, false, result(host.U64))
			}
		}
		if tcp {
			bytes := host.Stream{Elem: host.U8}
			done := host.Future{Elem: result(nil)}
			method("listen", false, result(host.Stream{Elem: rt.Own()}))
			method("send", false, done, host.Param{Name: "data", Type: bytes})
			method("receive", false, host.Tuple{Types: []host.TypeExpr{bytes, done}})
			method("set-listen-backlog-size", false, result(nil), value(host.U64))
			method("set-keep-alive-enabled", false, result(nil), value(host.Bool))
			method("set-keep-alive-idle-time", false, result(nil), value(duration))
		} else {
			bytes := host.List{Elem: host.U8}
			method("disconnect", false, result(nil))
			method("send", true, result(nil), host.Param{Name: "data", Type: bytes}, host.Param{Name: "remote-address", Type: host.Option{Inner: addr}})
			method("receive", true, result(host.Tuple{Types: []host.TypeExpr{bytes, addr}}))
			method("get-unicast-hop-limit", false, result(host.U8))
			method("set-unicast-hop-limit", false, result(nil), value(host.U8))
		}
	}
}

package wasi

import (
	"context"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
)

// Preview 3 has no preopens. Its descriptor is distinct from Preview 2's,
// so even a world configured with Preview 2 directories cannot supply one.
func (w *World) addFilesystem(ctx context.Context, e *wacogo.Engine, opts []host.InstantiateOption) error {
	const typesName = "wasi:filesystem/types@0.3.0"
	b := e.NewHostBuilder(typesName)
	registerDescriptors(b)
	types, err := w.buildNamed(ctx, b, typesName, opts)
	if err != nil {
		return err
	}
	const preopensName = "wasi:filesystem/preopens@0.3.0"
	b = e.NewHostBuilder(preopensName)
	desc := b.AddResourceRef("descriptor")
	dirs := host.List{Elem: host.Tuple{Types: []host.TypeExpr{desc.Own(), host.String}}}
	b.AddFunction("get-directories", outputType(dirs), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		return writePair(ctx, cc, stack, 0, 0)
	})
	_, err = w.buildNamed(ctx, b, preopensName, append(opts, host.WithResourceFrom(desc, types.Core(), "descriptor")))
	return err
}

func registerDescriptors(b *host.Builder) {
	desc := b.AddResource("descriptor", nil)
	size := b.AddType("filesize", host.U64)
	links := b.AddType("link-count", host.U64)
	instant := instantType(b)
	optionalInstant := host.Option{Inner: instant}
	timestamp := b.AddType("new-timestamp", host.Variant{Cases: []host.Case{
		{Name: "no-change"}, {Name: "now"}, {Name: "timestamp", Payload: instant},
	}})
	code := variantWithOther(b, "error-code", "access", "already", "bad-descriptor", "busy", "deadlock",
		"quota", "exist", "file-too-large", "illegal-byte-sequence", "in-progress", "interrupted", "invalid",
		"io", "is-directory", "loop", "too-many-links", "message-size", "name-too-long", "no-device", "no-entry",
		"no-lock", "insufficient-memory", "insufficient-space", "not-directory", "not-empty", "not-recoverable",
		"unsupported", "no-tty", "no-such-device", "overflow", "not-permitted", "pipe", "read-only", "invalid-seek",
		"text-file-busy", "cross-device")
	kind := variantWithOther(b, "descriptor-type", "block-device", "character-device", "directory", "fifo", "symbolic-link", "regular-file", "socket")
	entry := b.AddType("directory-entry", host.Record{Fields: []host.Field{{Name: "type", Type: kind}, {Name: "name", Type: host.String}}})
	stat := b.AddType("descriptor-stat", host.Record{Fields: []host.Field{
		{Name: "type", Type: kind},
		{Name: "link-count", Type: links},
		{Name: "size", Type: size},
		{Name: "data-access-timestamp", Type: optionalInstant},
		{Name: "data-modification-timestamp", Type: optionalInstant},
		{Name: "status-change-timestamp", Type: optionalInstant},
	}})
	hash := b.AddType("metadata-hash-value", host.Record{Fields: []host.Field{{Name: "lower", Type: host.U64}, {Name: "upper", Type: host.U64}}})
	advice := b.AddType("advice", host.Enum{Cases: []string{"normal", "sequential", "random", "will-need", "dont-need", "no-reuse"}})
	flags := b.AddType("descriptor-flags", host.Flags{Names: []string{"read", "write", "file-integrity-sync", "data-integrity-sync", "requested-write-sync", "mutate-directory"}})
	pathFlags := b.AddType("path-flags", host.Flags{Names: []string{"symlink-follow"}})
	openFlags := b.AddType("open-flags", host.Flags{Names: []string{"create", "directory", "exclusive", "truncate"}})

	param := func(name string, typ host.TypeExpr) host.Param { return host.Param{Name: name, Type: typ} }
	method := unavailableMethods(b, "descriptor", desc)
	result := func(t host.TypeExpr) host.TypeExpr { return host.Result{Ok: t, Err: code} }
	done := host.Future{Elem: result(nil)}
	stream := host.Stream{Elem: host.U8}
	offset := param("offset", size)
	data := param("data", stream)
	method("read-via-stream", false, host.Tuple{Types: []host.TypeExpr{stream, done}}, offset)
	method("write-via-stream", false, done, data, offset)
	method("append-via-stream", false, done, data)
	method("read-directory", false, host.Tuple{Types: []host.TypeExpr{host.Stream{Elem: entry}, done}})

	path := param("path", host.String)
	at := param("path-flags", pathFlags)
	access := param("data-access-timestamp", timestamp)
	modified := param("data-modification-timestamp", timestamp)
	oldPath := param("old-path", host.String)
	newPath := param("new-path", host.String)
	target := param("new-descriptor", desc.Borrow())
	method("advise", true, result(nil), offset, param("length", size), param("advice", advice))
	method("sync-data", true, result(nil))
	method("get-flags", true, result(flags))
	method("set-size", true, result(nil), param("size", size))
	method("set-times", true, result(nil), access, modified)
	method("sync", true, result(nil))
	method("create-directory-at", true, result(nil), path)
	method("stat", true, result(stat))
	method("stat-at", true, result(stat), at, path)
	method("set-times-at", true, result(nil), at, path, access, modified)
	method("link-at", true, result(nil), param("old-path-flags", pathFlags), oldPath, target, newPath)
	method("open-at", true, result(desc.Own()), at, path, param("open-flags", openFlags), param("flags", flags))
	method("readlink-at", true, result(host.String), path)
	method("remove-directory-at", true, result(nil), path)
	method("rename-at", true, result(nil), oldPath, target, newPath)
	method("symlink-at", true, result(nil), oldPath, newPath)
	method("unlink-file-at", true, result(nil), path)
	method("metadata-hash", true, result(hash))
	method("metadata-hash-at", true, result(hash), at, path)
}

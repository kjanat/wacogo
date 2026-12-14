package wasi

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
)

// NewPreview3World adds experimental WASI 0.3.0 imports to the Preview 2
// world. Rust components can import both versions. Construct the engine
// with wacogo.WithAsync().
//
// The supported surface includes CLI, clocks, random, logging and the HTTP
// client operations used by wasm-rquickjs. HTTP uses Config.HttpClient and
// shares an 8 MiB staging budget across requests in a world. Trailer errors abort
// the upload. Trailer fields and request options are unsupported. DNS and raw
// socket creation return access-denied. Only Preview 2 exposes configured preopens.
// Stdout and Stderr remain caller-owned. Nil output writers discard output.
func NewPreview3World(ctx context.Context, e *wacogo.Engine, cfg *Config) (*World, error) {
	if !e.AsyncEnabled() {
		return nil, errors.New("wasi: NewPreview3World requires wacogo.WithAsync()")
	}
	config := preview3Config(cfg)
	cfg = &config
	w, err := NewWorld(ctx, e, cfg)
	if err != nil {
		return nil, err
	}
	var opts []host.InstantiateOption
	if cfg.CallListener != nil {
		opts = append(opts, host.WithCallListener(cfg.CallListener))
	}

	for _, iface := range []struct {
		name     string
		register func(*host.Builder)
	}{
		{"sockets/types", registerSockets},
		{"sockets/ip-name-lookup", registerNameLookup},
		{"clocks/types", func(b *host.Builder) { b.AddType("duration", host.U64) }},
		{"clocks/monotonic-clock", registerMonotonic},
		{"clocks/system-clock", registerSystem},
		{"clocks/timezone", registerTimezone},
		{"cli/types", func(b *host.Builder) { cliError(b) }},
		{"cli/stdin", func(b *host.Builder) { registerStdin(b, w.stdin) }},
		{"cli/stdout", func(b *host.Builder) { registerOutput(b, cfg.Stdout) }},
		{"cli/stderr", func(b *host.Builder) { registerOutput(b, cfg.Stderr) }},
		{"cli/environment", func(b *host.Builder) { registerEnvironment(b, cfg) }},
		{"cli/exit", registerExit},
		{"random/random", func(b *host.Builder) { registerRandom(b, "") }},
		{"random/insecure", func(b *host.Builder) { registerRandom(b, "insecure-") }},
		{"random/insecure-seed", registerSeed},
	} {
		name := "wasi:" + iface.name + "@0.3.0"
		b := e.NewHostBuilder(name)
		iface.register(b)
		if _, err := w.buildNamed(ctx, b, name, opts); err != nil {
			return nil, errors.Join(err, w.Close(ctx))
		}
	}
	if err := w.addFilesystem(ctx, e, opts); err != nil {
		return nil, errors.Join(err, w.Close(ctx))
	}
	if err := w.addLogging(ctx, e, cfg, opts); err != nil {
		return nil, errors.Join(err, w.Close(ctx))
	}
	if err := w.addHTTP(ctx, e, cfg, opts); err != nil {
		return nil, errors.Join(err, w.Close(ctx))
	}
	// Terminal resource interfaces have identical signatures in both
	// versions. Share the corresponding instances and resource identities.
	w.addPreview3("cli/terminal-input", w.TerminalInput)
	w.addPreview3("cli/terminal-output", w.TerminalOutput)
	w.addPreview3("cli/terminal-stdin", w.TerminalStdin)
	w.addPreview3("cli/terminal-stdout", w.TerminalStdout)
	w.addPreview3("cli/terminal-stderr", w.TerminalStderr)
	return w, nil
}

func (w *World) buildNamed(ctx context.Context, b *host.Builder, name string, opts []host.InstantiateOption) (*host.ComponentInstance, error) {
	c, err := b.Build(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	i, err := c.Instantiate(ctx, opts...)
	err = errors.Join(err, c.Close(ctx))
	if i != nil {
		w.closeOrder = append(w.closeOrder, i)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	w.preview3 = append(w.preview3, wacogo.WithInstanceImport(name, i.Core()))
	return i, nil
}

func (w *World) addPreview3(name string, inst *host.ComponentInstance) {
	w.preview3 = append(w.preview3, wacogo.WithInstanceImport("wasi:"+name+"@0.3.0", inst.Core()))
}

func variantWithOther(b *host.Builder, name string, names ...string) host.TypeExpr {
	var cases []host.Case
	for _, n := range names {
		cases = append(cases, host.Case{Name: n})
	}
	cases = append(cases, host.Case{Name: "other", Payload: host.Option{Inner: host.String}})
	return b.AddType(name, host.Variant{Cases: cases})
}

// These resource types have no live handles. Declare the methods for
// linking, and trap if a call ever reaches the implementation.
func unavailableMethods(b *host.Builder, name string, rt *host.ResourceType) func(string, bool, host.TypeExpr, ...host.Param) {
	return func(op string, async bool, out host.TypeExpr, args ...host.Param) {
		ft := outputType(out)
		ft.Async = async
		ft.Params = append([]host.Param{{Name: "self", Type: rt.Borrow()}}, args...)
		b.AddFunction("[method]"+name+"."+op, ft, func(context.Context, *host.CallContext, *host.ComponentInstance, []uint64) error {
			return fmt.Errorf("wasi: no %s capability", name)
		})
	}
}

func outputType(typ host.TypeExpr) *host.FuncType {
	return &host.FuncType{Results: []host.ResultDecl{{Type: typ}}}
}

// writeReturn lowers an indirect result into the host instance's memory.
// Allocate any referenced buffers first, since Realloc can grow memory.
func writeReturn(ctx context.Context, cc *host.CallContext, stack []uint64, align uint32, data []byte) error {
	ptr, err := lowerBytes(ctx, cc, align, data)
	if err != nil {
		return err
	}
	stack[0] = uint64(ptr)
	return nil
}

func writePair(ctx context.Context, cc *host.CallContext, stack []uint64, first, second uint32) error {
	var data [8]byte
	binary.LittleEndian.PutUint32(data[:], first)
	binary.LittleEndian.PutUint32(data[4:], second)
	return writeReturn(ctx, cc, stack, 4, data[:])
}

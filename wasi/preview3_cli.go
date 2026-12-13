package wasi

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/wasi/io/streams"
)

// ExitError reports an explicit WASI CLI exit without exiting the host.
type ExitError struct{ Code uint8 }

func (e *ExitError) Error() string { return fmt.Sprintf("wasi:cli/exit: status %d", e.Code) }

func registerExit(b *host.Builder) {
	b.AddFunction("exit", &host.FuncType{Params: []host.Param{{Name: "status", Type: host.Result{}}}}, exitStatus)
	b.AddFunction("exit-with-code", &host.FuncType{Params: []host.Param{{Name: "status-code", Type: host.U8}}}, exitStatus)
}

func exitStatus(_ context.Context, _ *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
	return &ExitError{Code: uint8(stack[0])}
}

func registerEnvironment(b *host.Builder, cfg *Config) {
	args, env, cwd := slices.Clone(cfg.Args), slices.Clone(cfg.Env), cfg.InitialCwd
	b.AddFunction("get-arguments", outputType(host.List{Elem: host.String}), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		return stringsList(ctx, cc, stack, len(args), 1, func(i int) string { return args[i] })
	})
	b.AddFunction("get-environment", outputType(host.List{Elem: host.Tuple{Types: []host.TypeExpr{host.String, host.String}}}), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		return stringsList(ctx, cc, stack, len(env), 2, func(i int) string { return env[i/2][i%2] })
	})
	b.AddFunction("get-initial-cwd", outputType(host.Option{Inner: host.String}), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		return optionalString(ctx, cc, stack, cwd)
	})
}

func lowerBytes(ctx context.Context, cc *host.CallContext, align uint32, data []byte) (uint32, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if uint64(len(data)) > math.MaxUint32 {
		return 0, errors.New("wasi: value exceeds memory32")
	}
	ptr, err := cc.Realloc(ctx, 0, 0, align, uint32(len(data)))
	if err != nil {
		return 0, err
	}
	if !cc.Memory().Write(ptr, data) {
		return 0, errors.New("wasi: failed to write value")
	}
	return ptr, nil
}

func byteList(ctx context.Context, cc *host.CallContext, stack []uint64, data []byte) error {
	p, err := lowerBytes(ctx, cc, 1, data)
	if err != nil {
		return err
	}
	return writePair(ctx, cc, stack, p, uint32(len(data)))
}

func putString(ctx context.Context, cc *host.CallContext, dst []byte, s string) error {
	if !utf8.ValidString(s) {
		return errors.New("wasi: invalid UTF-8 string")
	}
	ptr, err := lowerBytes(ctx, cc, 1, []byte(s))
	if err != nil {
		return err
	}
	binary.LittleEndian.PutUint32(dst, ptr)
	binary.LittleEndian.PutUint32(dst[4:], uint32(len(s)))
	return nil
}

func optionalString(ctx context.Context, cc *host.CallContext, stack []uint64, s string) error {
	var data [12]byte
	if s != "" {
		data[0] = 1
		if err := putString(ctx, cc, data[4:], s); err != nil {
			return err
		}
	}
	return writeReturn(ctx, cc, stack, 4, data[:])
}

func stringsList(ctx context.Context, cc *host.CallContext, stack []uint64, n, width int, at func(int) string) error {
	if uint64(n) > min(math.MaxInt, uint64(math.MaxUint32))/8/uint64(width) {
		return errors.New("wasi: too many strings")
	}
	data := make([]byte, n*width*8)
	for i := range n * width {
		if err := putString(ctx, cc, data[8*i:], at(i)); err != nil {
			return err
		}
	}
	ptr, err := lowerBytes(ctx, cc, 4, data)
	if err != nil {
		return err
	}
	return writePair(ctx, cc, stack, ptr, uint32(n))
}

func cliError(b *host.Builder) *host.TypeRef {
	return b.AddType("error-code", host.Enum{Cases: []string{"io", "illegal-byte-sequence", "pipe"}})
}

type stdinReader struct {
	*streams.IOReaderInputStream
}

func (r stdinReader) Read(p []byte) (int, error) {
	return r.ReadContext(context.Background(), p)
}

func registerStdin(b *host.Builder, input *streams.IOReaderInputStream) {
	data := host.Stream{Elem: host.U8}
	result := host.Future{Elem: host.Result{Err: cliError(b)}}
	b.AddFunction("read-via-stream", outputType(host.Tuple{Types: []host.TypeExpr{data, result}}), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		s := async.FromContext(ctx)
		if s == nil {
			return errors.New("wasi:cli/stdin: no scheduler")
		}
		stream, future, err := s.ReadViaStream(stdinReader{input})
		if err != nil {
			return err
		}
		return writePair(ctx, cc, stack, stream, future)
	})
}

func registerOutput(b *host.Builder, w io.Writer) {
	if w == nil {
		w = io.Discard
	}
	ft := outputType(host.Future{Elem: host.Result{Err: cliError(b)}})
	ft.Params = []host.Param{{Name: "data", Type: host.Stream{Elem: host.U8}}}
	b.AddFunction("write-via-stream", ft, func(ctx context.Context, _ *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		s := async.FromContext(ctx)
		if s == nil {
			return errors.New("wasi:cli: no scheduler")
		}
		future, err := s.WriteViaStream(uint32(stack[0]), w)
		if err != nil {
			return err
		}
		stack[0] = uint64(future)
		return nil
	})
}

// Both Preview 2 drainers and Preview 3 streams (including the logging
// interface) can write concurrently. Use one lock because stdout and stderr
// may refer to the same writer. Guest drops must not close a shared destination.
type cliWriter struct {
	mu   *sync.Mutex
	dest io.Writer
}

func (w cliWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dest.Write(p)
}

func (w cliWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if f, ok := w.dest.(streams.Flusher); ok {
		return f.Flush()
	}
	return nil
}

func preview3Config(cfg *Config) Config {
	var copied Config
	if cfg != nil {
		copied = *cfg
	}
	var mu sync.Mutex
	for _, out := range []*io.Writer{&copied.Stdout, &copied.Stderr} {
		if *out == nil {
			*out = io.Discard
		} else {
			*out = cliWriter{&mu, *out}
		}
	}
	return copied
}

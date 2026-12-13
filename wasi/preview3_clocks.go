package wasi

import (
	"context"
	"encoding/binary"
	"math"
	"time"

	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/internal/async"
)

func registerMonotonic(b *host.Builder) {
	start := time.Now()
	now := func() uint64 { return uint64(time.Since(start)) }
	duration := b.AddType("duration", host.U64)
	mark := b.AddType("mark", host.U64)
	b.AddFunction("now", outputType(mark), func(_ context.Context, _ *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		stack[0] = now()
		return nil
	})
	b.AddFunction("get-resolution", outputType(duration), resolution)
	b.AddFunction("wait-for", &host.FuncType{Async: true, Params: []host.Param{{Name: "how-long", Type: duration}}},
		func(ctx context.Context, _ *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
			return waitFor(ctx, stack[0])
		})
	b.AddFunction("wait-until", &host.FuncType{Async: true, Params: []host.Param{{Name: "when", Type: mark}}},
		func(ctx context.Context, _ *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
			n := now()
			if stack[0] <= n {
				return ctx.Err()
			}
			return waitFor(ctx, stack[0]-n)
		})
}

// A WASI duration is unsigned and can exceed Go's signed time.Duration.
func waitFor(ctx context.Context, ns uint64) error {
	for ns > 0 {
		delta := min(ns, math.MaxInt64)
		if err := async.WaitFor(ctx, time.Duration(delta)); err != nil {
			return err
		}
		ns -= delta
	}
	return ctx.Err()
}

func resolution(_ context.Context, _ *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
	stack[0] = 1
	return nil
}

func instantType(b *host.Builder) *host.TypeRef {
	return b.AddType("instant", host.Record{Fields: []host.Field{{Name: "seconds", Type: host.S64}, {Name: "nanoseconds", Type: host.U32}}})
}

func registerSystem(b *host.Builder) {
	duration := b.AddType("duration", host.U64)
	b.AddFunction("get-resolution", outputType(duration), resolution)
	b.AddFunction("now", outputType(instantType(b)), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		n := time.Now()
		var data [16]byte
		binary.LittleEndian.PutUint64(data[:], uint64(n.Unix()))
		binary.LittleEndian.PutUint32(data[8:], uint32(n.Nanosecond()))
		return writeReturn(ctx, cc, stack, 8, data[:])
	})
}

func registerTimezone(b *host.Builder) {
	// Use UTC for deterministic local time independent of the host's zone.
	b.AddFunction("iana-id", outputType(host.Option{Inner: host.String}), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		return optionalString(ctx, cc, stack, "Etc/UTC")
	})
	ft := outputType(host.Option{Inner: host.S64})
	ft.Params = []host.Param{{Name: "when", Type: instantType(b)}}
	b.AddFunction("utc-offset", ft, func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		data := [16]byte{1}
		return writeReturn(ctx, cc, stack, 8, data[:])
	})
	b.AddFunction("to-debug-string", outputType(host.String), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		return byteList(ctx, cc, stack, []byte("UTC"))
	})
}

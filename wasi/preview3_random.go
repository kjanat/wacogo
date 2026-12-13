package wasi

import (
	"context"
	"crypto/rand"
	"encoding/binary"

	"github.com/kjanat/wacogo/host"
)

func registerRandom(b *host.Builder, prefix string) {
	ft := outputType(host.List{Elem: host.U8})
	ft.Params = []host.Param{{Name: "max-len", Type: host.U64}}
	b.AddFunction("get-"+prefix+"random-bytes", ft, func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		// Preview 3 permits short reads. Bound the allocation even for u64::MAX.
		data := make([]byte, min(stack[0], 64<<10))
		if _, err := rand.Read(data); err != nil {
			return err
		}
		return byteList(ctx, cc, stack, data)
	})
	b.AddFunction("get-"+prefix+"random-u64", outputType(host.U64), func(_ context.Context, _ *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		var buf [8]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return err
		}
		stack[0] = binary.LittleEndian.Uint64(buf[:])
		return nil
	})
}

func registerSeed(b *host.Builder) {
	b.AddFunction("get-insecure-seed", outputType(host.Tuple{Types: []host.TypeExpr{host.U64, host.U64}}), func(ctx context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return err
		}
		return writeReturn(ctx, cc, stack, 8, buf[:])
	})
}

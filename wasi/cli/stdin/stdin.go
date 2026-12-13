// Package stdin is the wasi:cli/stdin host component. It exposes a
// single input stream backed by an io.Reader supplied by the embedder.
package stdin

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
	gen "github.com/kjanat/wacogo/internal/wasi/gen/wasi/cli/stdin"
	"github.com/kjanat/wacogo/wasi/io/poll"
	"github.com/kjanat/wacogo/wasi/io/streams"
)

// InterfaceName is the canonical WIT id of this interface.
const InterfaceName = gen.InterfaceName

type Stdin = gen.Stdin

type impl struct {
	streamsInst *host.ComponentInstance
	stdin       *streams.IOReaderInputStream
}

func (i *impl) GetStdin(_ context.Context) (*streams.InputStreamHandle, error) {
	return streams.NewInputStreamHandleIn(i.streamsInst, stdinHandleStream{stdin: i.stdin}), nil
}

var _ gen.Stdin = (*impl)(nil)

type stdinHandleStream struct {
	stdin *streams.IOReaderInputStream
}

func (s stdinHandleStream) Read(ctx context.Context, n uint64) (streams.ResultListU8StreamError, error) {
	return s.stdin.Read(ctx, n)
}

func (s stdinHandleStream) BlockingRead(ctx context.Context, n uint64) (streams.ResultListU8StreamError, error) {
	return s.stdin.BlockingRead(ctx, n)
}

func (s stdinHandleStream) Skip(ctx context.Context, n uint64) (streams.ResultU64StreamError, error) {
	return s.stdin.Skip(ctx, n)
}

func (s stdinHandleStream) BlockingSkip(ctx context.Context, n uint64) (streams.ResultU64StreamError, error) {
	return s.stdin.BlockingSkip(ctx, n)
}

func (s stdinHandleStream) Subscribe(ctx context.Context) (*poll.PollableHandle, error) {
	return s.stdin.Subscribe(ctx)
}

var _ streams.InputStream = stdinHandleStream{}

func NewInstance(ctx context.Context, engine *wacogo.Engine, streamsInst, errorInst, pollInst *host.ComponentInstance, stdin io.Reader, opts ...host.InstantiateOption) (*host.ComponentInstance, error) {
	inst, _, err := NewSharedInstance(ctx, engine, streamsInst, errorInst, pollInst, stdin, opts...)
	return inst, err
}

// NewSharedInstance also returns the buffered input stream. A second interface
// such as Preview 3 stdin must consume the same buffer, since the Preview 2
// stream starts reading from stdin immediately.
func NewSharedInstance(ctx context.Context, engine *wacogo.Engine, streamsInst, errorInst, pollInst *host.ComponentInstance, stdin io.Reader, opts ...host.InstantiateOption) (*host.ComponentInstance, *streams.IOReaderInputStream, error) {
	fac, err := gen.NewFactory(ctx, engine)
	if err != nil {
		return nil, nil, err
	}
	if stdin == nil {
		stdin = bytes.NewReader(nil)
	}
	is := streams.NewIOReaderInputStream(errorInst, pollInst, stdin)
	inst, err := fac.NewInstance(ctx, &impl{streamsInst: streamsInst, stdin: is}, &gen.Deps{
		Error:   errorInst.Core(),
		Poll:    pollInst.Core(),
		Streams: streamsInst.Core(),
	}, opts...)
	if err != nil {
		return nil, nil, errors.Join(err, is.DestroyOrphan(ctx))
	}
	inst.RegisterResource(is)
	return inst, is, nil
}

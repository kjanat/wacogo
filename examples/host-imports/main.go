// Host-imports example: two Go-implemented components wired together.
// streams provides data-stream resources; filesystem imports streams and
// uses them to implement Open(seed).
//
// Demonstrates the cross-package resource minting pattern: when a host
// component (filesystem) needs to mint a resource defined by an imported
// component (streams), it uses the lender package's
// New<R>HandleIn(definer, impl) free function. The constructor
// registers the impl in definer's resource table and returns an unbound
// handle that the trampoline binds to the caller's canon resource table.
//
// Run with: go run github.com/kjanat/wacogo/examples/host-imports
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/kjanat/wacogo"
	filesystem "github.com/kjanat/wacogo/examples/host-imports/gen/example/host-imports/filesystem"
	streams "github.com/kjanat/wacogo/examples/host-imports/gen/example/host-imports/streams"
	"github.com/kjanat/wacogo/host"
)

//go:generate go run github.com/kjanat/wacogo/cmd/wacogo-witgen generate --format gofumpt -w example:host-imports/host-imports -o ./gen -p github.com/kjanat/wacogo/examples/host-imports/gen ./host-imports.wit

// myStreams is the Go implementation of the streams interface.
type myStreams struct{}

func (myStreams) NewDataStream(ctx context.Context, seed uint32) (*streams.DataStreamHandle, error) {
	return streams.NewDataStreamHandle(&myDataStream{value: seed}), nil
}

// myDataStream is a single in-memory data-stream resource.
type myDataStream struct{ value uint32 }

func (s *myDataStream) Read(ctx context.Context) (uint32, error)  { return s.value, nil }
func (s *myDataStream) Write(ctx context.Context, v uint32) error { s.value = v; return nil }

// Filesystem returns resources defined by the streams instance.
type myFilesystem struct{ streamsInst *host.ComponentInstance }

func (f *myFilesystem) Open(_ context.Context, seed uint32) (*streams.DataStreamHandle, error) {
	return streams.NewDataStreamHandleIn(f.streamsInst, &myDataStream{value: seed}), nil
}

func exercise(ctx context.Context, inst *host.ComponentInstance) (before, after uint32, err error) {
	fs := filesystem.WrapInstance(inst, inst.Core())
	ds, err := fs.Open(ctx, 42)
	if err != nil {
		return 0, 0, err
	}
	defer func() { err = errors.Join(err, ds.Drop(ctx)) }()
	before, err = ds.Read(ctx)
	if err != nil {
		return 0, 0, err
	}
	if err = ds.Write(ctx, 100); err != nil {
		return 0, 0, err
	}
	after, err = ds.Read(ctx)
	return before, after, err
}

func main() {
	ctx := context.Background()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)

	// Build and instantiate the streams host component. streams defines
	// the data-stream resource.
	streamsFac, err := streams.NewFactory(ctx, e)
	if err != nil {
		log.Fatal(err)
	}
	defer streamsFac.Close(ctx)

	streamsInst, err := streamsFac.NewInstance(ctx, myStreams{}, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer streamsInst.Close(ctx)

	// Build and instantiate the filesystem host component, injecting
	// streamsInst as the lender for the imported data-stream resource.
	fsFac, err := filesystem.NewFactory(ctx, e)
	if err != nil {
		log.Fatal(err)
	}
	defer fsFac.Close(ctx)

	fsImpl := &myFilesystem{streamsInst: streamsInst}
	fsInst, err := fsFac.NewInstance(ctx, fsImpl, &filesystem.Deps{Streams: streamsInst.Core()})
	if err != nil {
		log.Fatal(err)
	}
	defer fsInst.Close(ctx)
	before, after, err := exercise(ctx, fsInst)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("opened seed: %d\nafter write: %d\n", before, after)
}

package main

import (
	"context"
	"testing"

	"github.com/kjanat/wacogo"
	filesystem "github.com/kjanat/wacogo/examples/host-imports/gen/example/host-imports/filesystem"
	streams "github.com/kjanat/wacogo/examples/host-imports/gen/example/host-imports/streams"
)

func TestHostImports_CrossPackageMint(t *testing.T) {
	ctx := context.Background()
	e := wacogo.NewEngine(ctx)
	defer e.Close(ctx)

	streamsFac, err := streams.NewFactory(ctx, e)
	if err != nil {
		t.Fatalf("streams.NewFactory: %v", err)
	}
	defer streamsFac.Close(ctx)

	streamsInst, err := streamsFac.NewInstance(ctx, myStreams{}, nil)
	if err != nil {
		t.Fatalf("streams.NewInstance: %v", err)
	}
	defer streamsInst.Close(ctx)

	fsFac, err := filesystem.NewFactory(ctx, e)
	if err != nil {
		t.Fatalf("filesystem.NewFactory: %v", err)
	}
	defer fsFac.Close(ctx)

	fsImpl := &myFilesystem{streamsInst: streamsInst}
	fsInst, err := fsFac.NewInstance(ctx, fsImpl, &filesystem.Deps{Streams: streamsInst.Core()})
	if err != nil {
		t.Fatalf("filesystem.NewInstance: %v", err)
	}
	defer fsInst.Close(ctx)

	before, after, err := exercise(ctx, fsInst)
	if err != nil || before != 42 || after != 100 {
		t.Fatal(before, after, err)
	}
	// The first stream occupies slot 1 in the fresh lender. Check before
	// Close can drain a leaked stream.
	if _, ok := streamsInst.LookupResource(1); ok {
		t.Fatal("data stream still registered after exercise")
	}
}

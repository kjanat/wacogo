// jsinterp loads a wrapper WASI component and uses it to
// evaluate a JavaScript file passed on the command line.
//
// Usage:
//
//	jsinterp <script.js>
//
// The wrapper component is embedded into the binary via go:embed.
// At runtime the script file is exposed to the guest under a virtual
// filesystem rooted at "/".
package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"testing/fstest"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/wasi"
	"github.com/kjanat/wacogo/wasi/filesystem/preopens"
)

//go:embed wrapper/wrapper.wasm
var wrapperWasm []byte

func main() {
	if len(os.Args) < 2 {
		log.Fatalf("usage: %s <script.js>", os.Args[0])
	}
	scriptPath := os.Args[1]

	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		log.Fatalf("read %s: %v", scriptPath, err)
	}

	wrapper := wrapperWasm
	if path := os.Getenv("JSINTERP_WRAPPER"); path != "" {
		wrapper, err = os.ReadFile(path)
		if err != nil {
			log.Fatalf("read wrapper %s: %v", path, err)
		}
	}
	if err := run(context.Background(), wrapper, scriptBytes, os.Stdin, os.Stdout, os.Stderr); err != nil {
		log.Fatal(err)
	}
}

// run evaluates script in the wrapper component with the given stdio.
func run(ctx context.Context, wrapper, script []byte, stdin io.Reader, stdout, stderr io.Writer) error {
	scriptFS := fstest.MapFS{
		"script.js": &fstest.MapFile{Data: script},
	}

	var diagnostics bytes.Buffer
	e := wacogo.NewEngine(ctx, wacogo.WithAsync())
	defer e.Close(ctx)

	w, err := wasi.NewPreview3World(ctx, e, &wasi.Config{
		Args:     []string{},
		Stdin:    stdin,
		Stdout:   stdout,
		Stderr:   io.MultiWriter(stderr, &diagnostics),
		Preopens: preopens.NewFSPreopens(preopens.ImmutableFS{FS: scriptFS}),
	})
	if err != nil {
		return fmt.Errorf("build wasi world: %w", err)
	}
	defer w.Close(ctx)

	comp, err := e.LoadComponent(ctx, bytes.NewReader(wrapper))
	if err != nil {
		return fmt.Errorf("load wrapper.wasm: %w", err)
	}

	defer comp.Close(ctx)

	inst, err := comp.Instantiate(ctx, w.Imports()...)
	if err != nil {
		return fmt.Errorf("instantiate wrapper.wasm: %w", err)
	}
	defer inst.Close(ctx)

	runFn := inst.ExportedFunc("eval-path")
	if runFn == nil {
		return errors.New(`component does not export "eval-path" function`)
	}

	results, err := runFn.Call(ctx, wacogo.ValString("/script.js"))
	if err != nil {
		return fmt.Errorf("call eval-path: %w", err)
	}
	if len(results) != 1 {
		return fmt.Errorf("expected 1 result from eval-path, got %d", len(results))
	}

	r, ok := results[0].(*wacogo.ValResult)
	if !ok {
		return fmt.Errorf("expected result<_,_> from eval-path, got %T", results[0])
	}
	if bytes.Contains(diagnostics.Bytes(), []byte("Error evaluating code:")) {
		return errors.New("script evaluation failed")
	}
	if !r.IsOk() {
		return fmt.Errorf("script exited with error %v", r.Err())
	}
	return nil
}

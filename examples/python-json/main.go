// python-json runs a synchronous Python JSON formatter as a Wasm component.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/kjanat/wazero"
	"github.com/kjanat/wazero/api"
	"github.com/kjanat/wazero/experimental"

	"github.com/kjanat/wacogo"
)

const formatterInterface = "example:python-json/formatter@0.1.0"

const maxInput = 1 << 20

func readInput(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxInput {
		return nil, errors.New("JSON input exceeds 1 MiB")
	}
	return b, nil
}

// The export stays live only during use. Calls on this instance are serial.
func withFormatter(ctx context.Context, guest io.Reader, use func(*wacogo.ExportedFunc) error) error {
	cfg := wazero.NewRuntimeConfig().WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExtendedConst).WithMemoryLimitPages(4096).WithCloseOnContextDone(true)
	engine := wacogo.NewEngine(ctx, wacogo.WithRuntimeConfig(cfg), wacogo.WithLiftLimits(wacogo.LiftLimits{MaxValues: 8 << 20, MaxBytes: 64 << 20}))
	defer engine.Close(ctx)

	component, err := engine.LoadComponent(ctx, guest)
	if err != nil {
		return fmt.Errorf("load Python component: %w", err)
	}
	defer component.Close(ctx)
	instance, err := component.Instantiate(ctx)
	if err != nil {
		return fmt.Errorf("instantiate Python component: %w", err)
	}
	defer instance.Close(ctx)

	formatter := instance.ExportedInstance(formatterInterface)
	if formatter == nil {
		return fmt.Errorf("missing exported interface %q", formatterInterface)
	}
	format := formatter.ExportedFunc("format-json")
	if format == nil {
		return errors.New("missing format-json export")
	}

	return use(format)
}

func formatJSON(ctx context.Context, format *wacogo.ExportedFunc, source []byte) ([]byte, error) {
	input := make([]wacogo.ValU8, len(source))
	for i, b := range source {
		input[i] = wacogo.ValU8(b)
	}
	values, err := format.Call(ctx, wacogo.NewValListOf(input...))
	if err != nil {
		return nil, fmt.Errorf("call format-json: %w", err)
	}
	if len(values) != 1 {
		return nil, fmt.Errorf("format-json returned %d values, want 1", len(values))
	}
	result, ok := values[0].(*wacogo.ValResult)
	if !ok {
		return nil, fmt.Errorf("format-json returned %T, want result", values[0])
	}
	if !result.IsOk() {
		message, ok := result.Err().(wacogo.ValString)
		if !ok {
			return nil, fmt.Errorf("format-json returned %T as error, want string", result.Err())
		}
		return nil, fmt.Errorf("format-json: %s", message)
	}
	list, ok := result.Ok().(*wacogo.ValList)
	if !ok {
		return nil, fmt.Errorf("format-json returned %T as success, want list<u8>", result.Ok())
	}
	output := make([]byte, list.Len())
	for i := range output {
		b, ok := list.Get(i).(wacogo.ValU8)
		if !ok {
			return nil, fmt.Errorf("output byte %d has type %T, want u8", i, list.Get(i))
		}
		output[i] = byte(b)
	}
	return output, nil
}

func main() {
	if len(os.Args) != 2 {
		log.Fatalf("usage: %s COMPONENT.wasm < INPUT.json", os.Args[0])
	}
	if err := run(os.Args[1]); err != nil {
		log.Fatal(err)
	}
}

func run(path string) error {
	guest, err := os.Open(path)
	if err != nil {
		return err
	}
	defer guest.Close()
	source, err := readInput(os.Stdin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return withFormatter(ctx, guest, func(format *wacogo.ExportedFunc) error {
		output, err := formatJSON(ctx, format, source)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(output)
		return err
	})
}

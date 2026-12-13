package wasi

import (
	"context"
	"fmt"
	"io"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
)

// The default wasm-rquickjs profile uses this separate, unversioned
// interface for console.info, console.warn and related methods.
func (w *World) addLogging(ctx context.Context, e *wacogo.Engine, cfg *Config, opts []host.InstantiateOption) error {
	const name = "wasi:logging/logging"
	b := e.NewHostBuilder(name)
	levels := []string{"trace", "debug", "info", "warn", "error", "critical"}
	level := b.AddType("level", host.Enum{Cases: levels})
	t := &host.FuncType{Params: []host.Param{
		{Name: "level", Type: level},
		{Name: "context", Type: host.String},
		{Name: "message", Type: host.String},
	}}
	stdout, stderr := cfg.Stdout, cfg.Stderr
	b.AddFunction("log", t, func(_ context.Context, cc *host.CallContext, _ *host.ComponentInstance, stack []uint64) error {
		severity := uint32(stack[0])
		if severity >= uint32(len(levels)) {
			return fmt.Errorf("wasi:logging: invalid level %d", severity)
		}
		out := stdout
		if severity >= 3 {
			out = stderr
		}
		if out == nil {
			out = io.Discard
		}
		group, ok := cc.Memory().Read(uint32(stack[1]), uint32(stack[2]))
		if !ok {
			return fmt.Errorf("wasi:logging: invalid context range")
		}
		msg, ok := cc.Memory().Read(uint32(stack[3]), uint32(stack[4]))
		if !ok {
			return fmt.Errorf("wasi:logging: invalid message range")
		}
		if len(group) != 0 {
			_, err := fmt.Fprintf(out, "%s [%s]: %s\n", levels[severity], group, msg)
			return err
		}
		_, err := fmt.Fprintf(out, "%s: %s\n", levels[severity], msg)
		return err
	})
	_, err := w.buildNamed(ctx, b, name, opts)
	return err
}

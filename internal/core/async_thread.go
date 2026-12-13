package core

import (
	"context"
	"fmt"

	"github.com/kjanat/wacogo/internal/canon"
	"github.com/kjanat/wacogo/internal/wasm"
	"github.com/kjanat/wazero"
	"github.com/kjanat/wazero/api"
	"github.com/kjanat/wazero/experimental"
	"github.com/kjanat/wazero/experimental/table"
)

// bindThread imports just the selected table so that lookup always addresses
// table 0, even when its source exports several core tables under aliases.
func (s *instantiationState) bindThread(ctx context.Context, step *planAsyncBuiltin) error {
	if uint64(step.op.Index) >= uint64(len(s.coreTables)) {
		return fmt.Errorf("wacogo: thread.new-indirect table out of bounds")
	}
	src := s.coreTables[step.op.Index]
	var bridge wasm.ModuleBuilder
	bridge.AddImportTable("source", src.name, 0, 0, 0x70)
	inst := s.inst
	compiled, err := inst.engine.runtime.CompileModule(ctx, bridge.Encode())
	if err != nil {
		return fmt.Errorf("wacogo: compile thread table bridge: %w", err)
	}
	inst.owned = append(inst.owned, compiled)
	ctx = experimental.WithImportResolver(ctx, func(string) api.Module { return src.instance })
	mod, err := inst.engine.runtime.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return fmt.Errorf("wacogo: instantiate thread table bridge: %w", err)
	}
	inst.owned = append(inst.owned, mod)
	params := []api.ValueType{api.ValueTypeI32}
	fn := api.GoModuleFunc(func(ctx context.Context, _ api.Module, stack []uint64) {
		if !inst.CanLeave() {
			panic("cannot leave component instance")
		}
		// The funcref is captured at creation, not when the thread is
		// resumed. Lookup traps on null, out of bounds or wrong signature.
		start := table.LookupFunction(mod, 0, uint32(stack[0]), params, nil)
		index, err := inst.async.NewThread(ctx, start, uint32(stack[1]))
		if err != nil {
			panic(err)
		}
		stack[0] = uint64(index)
	})
	sig := s.hostFuncs.sigs[step.hostFuncIndex]
	return s.bindHostFunc(step.hostFuncIndex, &canon.CallAdapter{Func: fn, Params: sig.params, Results: sig.results})
}

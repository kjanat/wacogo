package canon

import (
	"context"
	"fmt"

	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wazero/api"
)

const maxFlatAsyncParams = 4

// asyncAdapter bridges independently chosen lift/lower ABIs. The plan is
// immutable. Registers, resources and all addresses pending completion are
// owned by a single invocation, including while its subtask is suspended.
type asyncAdapter struct {
	caller                    CallSide
	callee                    Callee
	results                   []Type
	plan                      *transferPlan
	paramLayout, resultLayout *registerLayout
	numArgs                   int
	indirectResult            bool
}

func buildAsyncAdapter(caller CallSide, callee Callee, params, results []Type) (*CallAdapter, error) {
	if caller.Async && caller.Scheduler == nil || callee.Async && callee.Scheduler == nil {
		return nil, fmt.Errorf("async adapter requires a scheduler")
	}
	calleeResultLimit := uint32(maxFlatResults)
	if callee.Async {
		calleeResultLimit = maxFlatParams
	}
	a := &asyncAdapter{caller: caller, callee: callee, results: results, plan: compileTransferPlanWithLimit(params, results, calleeResultLimit)}
	adapter := &CallAdapter{Func: a}
	paramLimit, resultLimit := uint32(maxFlatParams), uint32(maxFlatResults)
	if caller.Async {
		paramLimit, resultLimit = maxFlatAsyncParams, 0
	}
	if pickFlat(params, paramLimit) {
		adapter.Params = apiTypes(params)
	} else {
		adapter.Params = []api.ValueType{api.ValueTypeI32}
		if a.plan.paramMemSize == 0 {
			a.paramLayout = layoutFor(params)
		}
	}
	a.numArgs = len(adapter.Params)
	if !pickFlat(results, resultLimit) {
		adapter.Params = append(adapter.Params, api.ValueTypeI32)
		a.indirectResult = true
		if !a.plan.returnMem {
			a.resultLayout = layoutFor(results)
		}
	}
	if caller.Async {
		adapter.Results = []api.ValueType{api.ValueTypeI32} // packed subtask status
	} else if !a.indirectResult {
		adapter.Results = apiTypes(results)
	}
	return adapter, nil
}

func apiTypes(ts []Type) []api.ValueType {
	var out []api.ValueType
	for _, t := range ts {
		for _, c := range flattenTypeOf(t) {
			out = append(out, coreValueTypeToAPI(c))
		}
	}
	return out
}

func (a *asyncAdapter) Call(ctx context.Context, mod api.Module, stack []uint64) {
	if !a.caller.Instance.CanLeave() {
		trapf("cannot leave component instance")
	}
	if mod != nil {
		ctx = WithCallerCoreModule(ctx, mod)
	}
	var target *async.Scheduler
	if a.callee.Scheduler != nil {
		target = &a.callee.Scheduler.Scheduler
	}
	if !a.caller.Async {
		if (a.callee.Async || a.callee.AsyncType) && a.caller.Scheduler != nil {
			mustTransfer(a.caller.Scheduler.SyncLower(ctx, target, func(ctx context.Context) error { return a.invoke(ctx, stack) }))
		} else {
			mustTransfer(a.invoke(ctx, stack))
		}
		return
	}
	// The lowered core function can return STARTED while a.invoke is
	// parked. Never retain the wazero callback stack across that boundary.
	saved := append([]uint64(nil), stack...)
	status, err := a.caller.Scheduler.LowerTo(ctx, target, func(ctx context.Context) error { return a.invoke(ctx, saved) })
	mustTransfer(err)
	stack[0] = uint64(status)
}

func transferSideFor(s CallSide) *transferSide {
	return &transferSide{Scheduler: s.Scheduler, Instance: s.Instance, Memory: s.Memory, Realloc: s.realloc(), StringEncoding: s.StringEncoding, ResourceTable: s.Instance.ResourceTable()}
}

func (a *asyncAdapter) invoke(ctx context.Context, stack []uint64) (err error) {
	inst := a.callee.Instance
	if nested, ok := inst.(interface{ TransferView() Instance }); ok {
		inst = nested.TransferView()
	}
	if err = inst.Enter(ctx); err != nil {
		return err
	}
	defer exitWithError(ctx, inst, &err)
	tc := &transferContext{caller: transferSideFor(a.caller), callee: transferSideFor(a.callee.CallSide)}
	defer poisonOnFailure(inst, &err, &tc.calleeTouched)
	defer func() {
		if e := tc.Task.End(); e != nil && err == nil {
			err = e
		}
	}()
	if s := a.callee.Scheduler; s != nil && !a.callee.Async {
		ctx = s.callContext(ctx, a.callee.AsyncType)
		defer s.FinishSync(ctx, &err)
	}

	var retptr uint32
	if a.indirectResult {
		retptr = uint32(stack[a.numArgs])
	}
	registers := make([]uint64, max(a.plan.nParamRegs, a.plan.nResultRegs))
	if a.paramLayout != nil {
		a.paramLayout.access(tc.caller.Memory, uint32(stack[0]), registers, false)
	} else {
		copy(registers, stack[:a.numArgs])
	}
	if validator := a.callee.Arguments; validator != nil {
		if err = validator.ValidateTransfer(ctx, a.caller.Memory, a.caller.StringEncoding, registers); err != nil {
			return err
		}
	}
	tc.registers = registers

	receive := func(ctx context.Context, values []uint64) error {
		if len(values) != a.plan.nResultRegs {
			return fmt.Errorf("callee passed %d registers, want %d", len(values), a.plan.nResultRegs)
		}
		// task.return releases the caller's lends before signalling RETURNED.
		// A continuation may keep executing after that point.
		if a.callee.Async {
			if err := tc.Task.End(); err != nil {
				return fmt.Errorf("borrow handles still remain at the end of the call: %w", err)
			}
		}
		tc.caller, tc.callee = tc.callee, tc.caller
		prev := tc.callee.Instance.SuspendLeave()
		defer tc.callee.Instance.RestoreLeave(prev)
		var src uint32
		if a.plan.returnMem {
			src = uint32(values[0])
			mustTransfer(checkAlignment(src, a.plan.resultMaxAlign))
			mustTransfer(checkAlignment(retptr, a.plan.resultMaxAlign))
		}
		tc.registers = values
		runPhasedTransfer(ctx, tc, a.plan.resultSteps, src, retptr)
		if a.resultLayout != nil {
			a.resultLayout.access(tc.callee.Memory, retptr, values, true)
		} else if !a.indirectResult {
			copy(stack, values)
		}
		return nil
	}
	if a.callee.Async {
		return a.callee.lift(ctx, func(ctx context.Context) ([]uint64, error) {
			a.transferParams(ctx, tc)
			return registers[:a.plan.nParamRegs], nil
		}, a.results, receive)
	}
	a.transferParams(ctx, tc)
	if (a.caller.Async || a.callee.AsyncType) && a.callee.Direct != nil {
		if gate, ok := inst.(interface{ ParkHostCall() func() error }); ok {
			async.BindHostGate(ctx, gate.ParkHostCall)
		}
	}
	if err = a.callee.core().CallWithStack(ctx, registers); err != nil {
		if a.callee.Direct != nil && async.IsStopped(err) {
			// Cancelling a detached host operation is a subtask status, not
			// a trap. The same interface may serve a later request.
			tc.calleeTouched = false
		}
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	out := registers[:a.plan.nResultRegs]
	// Post-return receives the callee's original register contents, before
	// transfer translates handles to the caller's indices.
	if err = receive(ctx, append([]uint64(nil), out...)); err != nil {
		return err
	}
	if post := a.callee.PostReturn; post != nil {
		prev := inst.SuspendLeave()
		defer inst.RestoreLeave(prev)
		return post.CallWithStack(ctx, out)
	}
	return nil
}

func (a *asyncAdapter) transferParams(ctx context.Context, tc *transferContext) {
	prev := tc.callee.Instance.SuspendLeave()
	defer tc.callee.Instance.RestoreLeave(prev)
	var src, dst uint32
	if a.plan.paramMemSize > 0 {
		src = uint32(tc.registers[0])
		mustTransfer(checkAlignment(src, a.plan.paramMaxAlign))
		tc.calleeTouched = true
		var err error
		dst, err = callRealloc(ctx, tc.callee.Realloc, tc.callee.Memory, 0, 0, a.plan.paramMaxAlign, a.plan.paramMemSize)
		mustTransfer(err)
		tc.registers[0] = uint64(dst)
	}
	runPhasedTransfer(ctx, tc, a.plan.paramSteps, src, dst)
	tc.calleeTouched = true
}

// The WIT function type, independent of the selected lift ABI, controls
// whether an otherwise synchronous core function can block.
func (s *AsyncState) callContext(ctx context.Context, asyncType bool) context.Context {
	if asyncType {
		return s.AsyncContext(ctx)
	}
	return s.SyncContext(ctx)
}

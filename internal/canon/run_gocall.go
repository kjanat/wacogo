package canon

import (
	"context"
	"errors"
	"fmt"
)

// runGocallPlan executes a compiled gocallPlan for a Go→component call
// (Func.Call). Returns the lifted result []Val or an error. Exit cleanup
// failures are joined with the call error at the deferred boundary.
func runGocallPlan(
	ctx context.Context,
	plan *gocallPlan,
	gcc *gocallContext,
	args []Val,
	calleeFn coreCallable,
	postReturn PostReturnFunc,
) (results []Val, err error) {
	// Returns are named so the borrow-trap defer below can write err.
	if len(args) != len(plan.paramSteps) {
		return nil, fmt.Errorf("expected %d args, got %d", len(plan.paramSteps), len(args))
	}

	// 1. Enter callee (reentrance lock).
	if err := gcc.callee.Instance.Enter(ctx); err != nil {
		return nil, err
	}
	defer func() {
		panicked := recover()
		// Destructors can call this same binding after Exit. Detach its tracker
		// first so the nested call cannot consume or clear this call's owns.
		owned, readables := gcc.owned, gcc.readables
		gcc.owned, gcc.readables = nil, nil
		exitWithError(ctx, gcc.callee.Instance, &err)
		finishLift(ctx, owned, readables, &results, &err, panicked != nil)
		if panicked != nil {
			if err != nil {
				if cause, ok := panicked.(error); ok {
					panic(errors.Join(cause, err))
				}
				panic(errors.Join(fmt.Errorf("component call panic: %v", panicked), err))
			}
			panic(panicked)
		}
	}()
	defer poisonOnFailure(gcc.callee.Instance, &err, nil)
	gcc.lift = liftBudget{limits: gcc.limits}

	// Borrow-trap & release defer. gcc.Task.End() drains per-call release
	// closures (caller-side unlends from LendTo) and returns an error if
	// any callee-side borrows are still live. Method-bound defer (rather
	// than a func literal) so escape analysis keeps gcc on the caller's
	// stack frame.
	gcc.Task.NumBorrows = 0
	defer gcc.endTask(&err)
	// Nested synchronous calls still execute guest code. Resume them while
	// the entry gate and borrow scope are live so a trap poisons this call.
	if s := gcc.callee.Scheduler; s != nil {
		ctx = s.callContext(ctx, gcc.asyncType)
		defer s.FinishSync(ctx, &err)
	}

	// 2-3. Lower params under may_leave=false. The callee's realloc may
	// be invoked here (param block, plus string/list buffers); spec
	// requires that realloc cannot make outgoing calls (resource.new,
	// resource.drop, canon.lower, ...) while a lowering is in flight.
	//
	// plan.coreStack is the buffer we hand to CallWithStack below: params
	// in at slots 0..nParamRegs, results overwrite slots 0..nResultRegs
	// after the call. Zero before use — variant flat encodings leave
	// unused joined-payload slots untouched, and canon ABI requires
	// those to be zero on the wire. Sized to max(nParamRegs, nResultRegs)
	// at plan-compile time.
	stack := plan.coreStack
	clear(stack)
	gcc.registers = stack
	if err := lowerGoParams(ctx, plan, gcc, args); err != nil {
		return nil, err
	}

	// 4. Invoke the callee core function. CallWithStack reuses the
	// same buffer for params and results — no per-call allocation in
	// wazero. If wasm traps here, the callee instance's state is
	// unreliable: poison it before returning so subsequent Enter calls
	// see the trap reason.
	if cerr := calleeFn.CallWithStack(ctx, stack); cerr != nil {
		gcc.callee.Instance.Poison(cerr)
		return nil, cerr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// 5. Lift results. Flat-mode steps read gcc.registers (= stack);
	// mem-mode steps read callee.Memory at base+off.
	results, err = liftGoResults(ctx, plan, gcc)
	if err != nil {
		return nil, err
	}

	// Canonical post-return is reached only after the complete result lifts.
	// A trap during lifting poisons the instance and skips this guest callback.
	if postReturn != nil {
		if err := func() error {
			prev := gcc.callee.Instance.SuspendLeave()
			defer gcc.callee.Instance.RestoreLeave(prev)
			return postReturn(ctx, stack[:plan.nResultRegs])
		}(); err != nil {
			return nil, err
		}
	}

	return results, nil
}

func lowerGoParams(ctx context.Context, plan *gocallPlan, gcc *gocallContext, args []Val) error {
	stack := gcc.registers
	var paramBase uint32
	prev := gcc.callee.Instance.SuspendLeave()
	defer gcc.callee.Instance.RestoreLeave(prev)

	if plan.paramMemSize > 0 {
		ptr, rerr := callRealloc(ctx, gcc.callee.Realloc, gcc.callee.Memory, 0, 0, plan.paramMaxAlign, plan.paramMemSize)
		if rerr != nil {
			return rerr
		}
		paramBase = ptr
		stack[0] = uint64(ptr)
	}

	for i, step := range plan.paramSteps {
		if serr := step(ctx, gcc, args[i], paramBase); serr != nil {
			return serr
		}
	}
	return nil
}

func liftGoResults(ctx context.Context, plan *gocallPlan, gcc *gocallContext) ([]Val, error) {
	stack := gcc.registers
	var resultBase uint32
	if plan.nResultRegs > 0 {
		resultBase = uint32(stack[0])
	}
	if plan.returnMem {
		if err := checkAlignment(resultBase, plan.resultMaxAlign); err != nil {
			return nil, err
		}
	}
	if err := gcc.lift.reserveValues(uint64(len(plan.resultSteps))); err != nil {
		return nil, err
	}
	if err := gcc.lift.storage(uint64(len(plan.resultSteps)) * valStorage); err != nil {
		return nil, err
	}
	results := make([]Val, len(plan.resultSteps))
	for i, step := range plan.resultSteps {
		v, err := step(ctx, gcc, resultBase)
		if err != nil {
			return nil, err
		}
		results[i] = v
	}
	return results, nil
}

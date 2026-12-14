package canon

import (
	"context"
	"fmt"
	"reflect"
)

// A task.return instruction belongs to a particular memory and encoding. The
// task being completed can differ from the function containing that instruction.
type returnSide struct {
	side   CallSide
	result Type
}
type returnSideKey struct{}

func withReturnSide(ctx context.Context, side CallSide, result Type) context.Context {
	return context.WithValue(ctx, returnSideKey{}, returnSide{side, result})
}

func sameResultType(results []Type, result Type) bool {
	if result == nil {
		return len(results) == 0
	}
	if len(results) != 1 {
		return false
	}
	if t, ok := results[0].(interface{ SameAsyncType(Type) bool }); ok {
		return t.SameAsyncType(result)
	}
	return reflect.DeepEqual(results[0], result)
}

// lift executes the entry point and any continuations. Consume results at
// task.return itself: the guest may reuse their backing memory immediately
// afterwards, even while the callback continues to run.
func (c Callee) lift(ctx context.Context, lower func(context.Context) ([]uint64, error), results []Type, receive func(context.Context, []uint64) error) error {
	if c.Scheduler == nil {
		return fmt.Errorf("async lift has no scheduler")
	}
	return c.Scheduler.Lift(ctx, c.CoreFunc, c.Callback, lower, func(ctx context.Context, stack []uint64) error {
		info, ok := ctx.Value(returnSideKey{}).(returnSide)
		// A result-less task.return has no memory or encoding to lift.
		// The entry point can still require memory for indirect parameters.
		if !ok || (info.result != nil && (info.side.Memory != c.Memory || info.side.StringEncoding != c.StringEncoding)) {
			return fmt.Errorf("task.return options differ from canon lift")
		}
		if !sameResultType(results, info.result) {
			return fmt.Errorf("task.return result type mismatch")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return receive(ctx, stack)
	})
}

func (cb *CallBinding) callAsync(ctx context.Context, args []Val) (results []Val, err error) {
	if len(args) != len(cb.plan.paramSteps) {
		return nil, fmt.Errorf("expected %d args, got %d", len(cb.plan.paramSteps), len(args))
	}
	gcc := gocallContext{callee: cb.side, limits: cb.callee.LiftLimits, lift: liftBudget{limits: cb.callee.LiftLimits}}
	defer func() {
		p := recover()
		finishLift(ctx, gcc.owned, gcc.readables, &results, &err, p != nil)
		if p != nil {
			panic(p)
		}
	}()
	// A continuation may drop a borrow after task.return. End the argument
	// scope before lifting results, with the deferred finalizer as a fallback
	// for errors in lowering or guest execution.
	ended := false
	endArgs := func() error {
		if ended {
			return nil
		}
		ended = true
		return gcc.Task.End()
	}
	err = cb.invokeAsync(ctx, func(ctx context.Context, stack []uint64) error {
		gcc.registers = stack
		return lowerGoParams(ctx, cb.plan, &gcc, args)
	}, func(ctx context.Context, stack []uint64) error {
		if err := endArgs(); err != nil {
			return err
		}
		gcc.registers = stack
		var e error
		results, e = liftGoResults(ctx, cb.plan, &gcc)
		return e
	}, endArgs)
	return results, err
}

func (cb *CallBinding) callAsyncRaw(ctx context.Context, write func(context.Context, []uint64) error, read func([]uint64) error, finish func() error) error {
	return cb.invokeAsync(ctx, func(ctx context.Context, stack []uint64) error {
		prev := cb.callee.Instance.SuspendLeave()
		defer cb.callee.Instance.RestoreLeave(prev)
		return write(ctx, stack)
	}, func(ctx context.Context, stack []uint64) error {
		if e := cb.preflightRawResults(ctx, stack); e != nil {
			return e
		}
		return read(stack)
	}, finish)
}

func (cb *CallBinding) invokeAsync(ctx context.Context, write func(context.Context, []uint64) error, read func(context.Context, []uint64) error, finish func() error) (err error) {
	inst := cb.callee.Instance
	if err = inst.Enter(ctx); err != nil {
		return err
	}
	defer exitWithError(ctx, inst, &err)
	defer poisonOnFailure(inst, &err, nil)
	if finish != nil {
		defer finalizeRawCall(&err, finish)
	}
	// Keep every mutable value on the invocation, never on a shared plan.
	lower := func(ctx context.Context) ([]uint64, error) {
		stack := make([]uint64, cb.plan.nParamRegs)
		return stack, write(ctx, stack)
	}
	return cb.callee.lift(ctx, lower, cb.results, func(ctx context.Context, values []uint64) error {
		if len(values) != cb.plan.nResultRegs {
			return fmt.Errorf("task.return passed %d registers, want %d", len(values), cb.plan.nResultRegs)
		}
		return read(ctx, values)
	})
}

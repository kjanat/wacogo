package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/kjanat/wacogo/internal/canon"
	"github.com/kjanat/wacogo/wasmparser"
	"github.com/kjanat/wazero/api"
)

// planAsyncBuiltin fills one of the host function slots allocated by the
// loader. The signature is validator-owned; memory, allocator, task state and
// resource identities belong to the instance.
type planAsyncBuiltin struct {
	op            wasmparser.CanonBuiltin
	hostFuncIndex int
}

func (step *planAsyncBuiltin) execute(ctx context.Context, s *instantiationState) error {
	op := step.op
	if s.inst.async == nil {
		return fmt.Errorf("wacogo: %s requires async support", op.Kind)
	}
	if op.Kind == "thread.new-indirect" {
		return s.bindThread(ctx, step)
	}
	options := mapCanonicalOptions(op.Options)
	options.async = op.Async
	switch op.Kind {
	case "waitable-set.wait", "waitable-set.poll":
		options.memory, options.hasMemory = op.Index, true
	}
	side, err := s.resolveCallSide(options, op.Kind)
	if err != nil {
		return err
	}
	payload, err := s.asyncPayload(op)
	if err != nil {
		return err
	}
	fn, err := s.inst.async.Builtin(op, side, optionalCanonType(payload))
	if err != nil {
		return fmt.Errorf("wacogo: %s: %w", op.Kind, err)
	}
	sig := s.hostFuncs.sigs[step.hostFuncIndex]
	return s.bindHostFunc(step.hostFuncIndex, &canon.CallAdapter{Func: fn, Params: sig.params, Results: sig.results})
}

func (s *instantiationState) asyncPayload(op wasmparser.CanonBuiltin) (Type, error) {
	if op.Result.Valid {
		payload := componentValTypeResolver(op.Result.Value).resolve(&resolverCtx{inst: s.inst, imports: s.imports, state: s})
		if payload == nil {
			return nil, fmt.Errorf("wacogo: %s: unresolved result type", op.Kind)
		}
		return payload, nil
	}
	isStream := strings.HasPrefix(op.Kind, "stream.")
	if !isStream && !strings.HasPrefix(op.Kind, "future.") {
		return nil, nil
	}
	if uint64(op.TypeIndex) < uint64(len(s.types)) {
		switch t := s.types[op.TypeIndex].(type) {
		case TypeStream:
			if isStream {
				return t.Elem, nil
			}
		case TypeFuture:
			if !isStream {
				return t.Elem, nil
			}
		}
	}
	return nil, fmt.Errorf("wacogo: %s: unresolved channel type %d", op.Kind, op.TypeIndex)
}

// wazero api.Function owns the stack of a running call. Re-entering the
// same export while an outer call is suspended requires a distinct function
// object. Destructors also start with fresh thread-local context slots.
type reentrantFunction struct {
	api.Function
	export    coreFunc
	dtorState *canon.AsyncState
}

func (f coreFunc) reentrant(fn api.Function, dtorState *canon.AsyncState) api.Function {
	return &reentrantFunction{Function: fn, export: f, dtorState: dtorState}
}

func (f *reentrantFunction) Call(ctx context.Context, args ...uint64) ([]uint64, error) {
	if f.dtorState != nil {
		ctx = f.dtorState.SyncContext(ctx)
		defer f.dtorState.EndSync(ctx)
	}
	return f.export.instance.ExportedFunction(f.export.name).Call(ctx, args...)
}

func (f *reentrantFunction) CallWithStack(ctx context.Context, stack []uint64) error {
	return f.export.instance.ExportedFunction(f.export.name).CallWithStack(ctx, stack)
}

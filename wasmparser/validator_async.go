package wasmparser

import (
	"fmt"
	"strings"
)

// canonBuiltin assigns a checked core signature to each concurrency
// intrinsic. These signatures are also used by the runtime's host adapters.
func (v *Validator) canonBuiltin(cs *ComponentState, b CanonBuiltin) error {
	if !cs.features.Has(FeatureAsync) {
		return fmt.Errorf("`%s` requires the component model async feature", b.Kind)
	}
	if strings.HasPrefix(b.Kind, "thread.") && b.Kind != "thread.yield" && b.Kind != "thread.index" && !cs.features.Has(FeatureThreads) {
		return fmt.Errorf("`%s` requires the component model threading feature", b.Kind)
	}
	if b.Kind == "task.return" {
		return v.canonTaskReturn(cs, b)
	}
	if prefix, _, ok := strings.Cut(b.Kind, "."); ok && (prefix == "stream" || prefix == "future") {
		if err := v.checkTransferBuiltin(cs, b, prefix); err != nil {
			return err
		}
	}
	var params, results []CoreValType
	const i32 = CoreValTypeI32
	switch b.Kind {
	case "context.get", "context.set":
		if b.Index > 1 || b.Index == 1 && !cs.features.Has(FeatureThreads) {
			return fmt.Errorf("invalid %s slot %d", b.Kind, b.Index)
		}
		if b.Kind == "context.get" {
			results = []CoreValType{i32}
		} else {
			params = []CoreValType{i32}
		}
	case "task.cancel", "backpressure.inc", "backpressure.dec":
	case "subtask.drop", "waitable-set.drop", "thread.resume-later", "future.drop-readable", "future.drop-writable", "stream.drop-readable", "stream.drop-writable":
		params = []CoreValType{i32}
	case "subtask.cancel", "future.cancel-read", "future.cancel-write", "stream.cancel-read", "stream.cancel-write",
		"thread.suspend-then-resume", "thread.yield-then-resume", "thread.suspend-then-promote", "thread.yield-then-promote":
		params = []CoreValType{i32}
		results = []CoreValType{i32}
	case "waitable-set.new", "thread.index", "thread.yield", "thread.suspend":
		results = []CoreValType{i32}
	case "waitable.join", "future.forward", "stream.forward":
		params = []CoreValType{i32, i32}
	case "waitable-set.wait", "waitable-set.poll":
		if _, err := cs.getCoreMemory(b.Index); err != nil {
			return err
		}
		params = []CoreValType{i32, i32}
		results = []CoreValType{i32}
	case "future.new", "stream.new":
		results = []CoreValType{CoreValTypeI64}
	case "future.read", "future.write":
		params = []CoreValType{i32, i32}
		results = []CoreValType{i32}
	case "stream.read", "stream.write":
		params = []CoreValType{i32, i32, i32}
		results = []CoreValType{i32}
	case "thread.new-indirect":
		ty, err := cs.getCoreType(b.TypeIndex)
		if err != nil {
			return err
		}
		if ty.Kind != CoreAnyTypeFunc {
			return fmt.Errorf("expected a core function type")
		}
		start := v.arena.CoreFuncTypes[ty.Index]
		if !coreValTypesEqual(start.Params, []CoreValType{i32}) || len(start.Results) != 0 {
			return fmt.Errorf("start function has an incorrect type")
		}
		table, err := cs.getCoreTable(b.Index)
		if err != nil {
			return err
		}
		if table.ElemType != CoreValTypeFuncRef {
			return fmt.Errorf("thread.new-indirect requires a funcref table")
		}
		params = []CoreValType{i32, i32}
		results = []CoreValType{i32}
	default:
		return fmt.Errorf("unknown canonical builtin %s", b.Kind)
	}
	cs.coreFuncs = append(cs.coreFuncs, v.arena.pushCoreFuncType(CoreFuncTypeDesc{Params: params, Results: results}))
	return nil
}

func (v *Validator) canonTaskReturn(cs *ComponentState, b CanonBuiltin) error {
	var ft FuncTypeDesc
	if b.Result.Valid {
		result, err := internalValTypeFromParsed(b.Result.Value, cs)
		if err != nil {
			return err
		}
		if v.valTypeContainsBorrow(result) {
			return fmt.Errorf("`task.return` result cannot contain a `borrow` type")
		}
		ft.Params = []FuncParamDesc{{Type: result}}
	}
	opts, err := v.checkCanonOptions(cs, b.Options, false)
	if err != nil {
		return err
	}
	if opts.async || opts.hasRealloc {
		return fmt.Errorf("task.return does not allow async or realloc")
	}
	if memory, _ := v.lowerRequirements(&ft); memory && !opts.hasMemory {
		return fmt.Errorf("canonical option `memory` is required")
	}
	signature := v.flattenFuncType(&ft, false)
	cs.coreFuncs = append(cs.coreFuncs, v.arena.pushCoreFuncType(signature))
	return nil
}

func (v *Validator) checkTransferBuiltin(cs *ComponentState, b CanonBuiltin, kind string) error {
	id, err := cs.getType(b.TypeIndex)
	if err != nil {
		return err
	}
	if id.Kind != AnyTypeDefined || definedTypeKindName(v.arena.DefinedTypes[id.Index].Kind) != kind {
		return fmt.Errorf("`%s` requires a %s type", b.Kind, kind)
	}
	if !strings.HasSuffix(b.Kind, ".read") && !strings.HasSuffix(b.Kind, ".write") {
		return nil
	}
	opts, err := v.checkCanonOptions(cs, b.Options, false)
	if err != nil {
		return err
	}
	payload := v.arena.DefinedTypes[id.Index].Payload
	if payload.Valid && !opts.hasMemory {
		return fmt.Errorf("canonical option `memory` is required")
	}
	if payload.Valid && strings.HasSuffix(b.Kind, ".read") && v.valTypeContainsPtr(payload.Value) && !opts.hasRealloc {
		return fmt.Errorf("canonical option `realloc` is required")
	}
	if opts.hasRealloc {
		rt := v.arena.CoreFuncTypes[opts.reallocFuncID]
		if !coreValTypesEqual(rt.Params, reallocParamTypes) || !coreValTypesEqual(rt.Results, reallocResultTypes) {
			return fmt.Errorf("canonical option `realloc` uses a core function with an incorrect signature")
		}
	}
	return nil
}

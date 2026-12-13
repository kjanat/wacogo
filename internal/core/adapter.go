package core

import (
	"context"
	"fmt"

	"github.com/kjanat/wacogo/internal/canon"
	"github.com/kjanat/wazero/api"
)

// execLowerWithGoAdapter creates a cross-component adapter via canon.Host.BuildAdapter.
// The adapter bridges a call from the caller's core ABI into the callee's core ABI
// using a pre-compiled transfer plan. Caller options come from the lower step;
// the callee side comes from fn.Callee().
func (s *instantiationState) execLowerWithGoAdapter(ctx context.Context, step planLower, fn *ExportedFunc) error {
	caller, err := s.resolveCallSide(step.options, "lower")
	if err != nil {
		return err
	}
	callee := fn.binding.Callee()

	adapter, err := s.inst.engine.canonHost.BuildAdapter(ctx,
		caller, callee,
		FuncTypeParamsAsCanon(fn.funcType),
		FuncTypeResultsAsCanon(fn.funcType))
	if err != nil {
		return fmt.Errorf("wacogo: lower adapter: %w", err)
	}
	return s.bindHostFunc(step.hostFuncIndex, adapter)
}

// execResourceNew creates a core function for canon resource.new.
// Signature: (rep: i32) -> (handle: i32)
func (step *planResourceNew) execute(_ context.Context, s *instantiationState) error {
	rtype := lookupResourceType(s, step.typeID)
	return s.bindHostFunc(step.hostFuncIndex, s.inst.engine.canonHost.BuildResourceNew(canonInstanceView{i: s.inst}, resourceType{rt: rtype}))
}

// execResourceDrop creates a core function for canon resource.drop.
// Signature: (handle: i32) -> ()
//
// The destructor is no longer threaded through the BuildResourceDrop
// signature — canon's ResourceTable.Drop reaches it via
// ResourceType.Destructor() which forwards to *TypeResource.dtor.
// step.dtorFuncIndex still influences load-time core-func wiring (the
// dtor api.Function is registered as a regular core function for
// alias resolution etc.), but canon no longer consumes it directly
// from this code path.
func (step *planResourceDrop) execute(_ context.Context, s *instantiationState) error {
	rtype := lookupResourceType(s, step.typeID)
	return s.bindHostFunc(step.hostFuncIndex, s.inst.engine.canonHost.BuildResourceDrop(canonInstanceView{i: s.inst}, resourceType{rt: rtype}))
}

// execResourceRep creates a core function for canon resource.rep.
// Signature: (handle: i32) -> (rep: i32)
func (step *planResourceRep) execute(_ context.Context, s *instantiationState) error {
	rtype := lookupResourceType(s, step.typeID)
	return s.bindHostFunc(step.hostFuncIndex, s.inst.engine.canonHost.BuildResourceRep(canonInstanceView{i: s.inst}, resourceType{rt: rtype}))
}

func (s *instantiationState) canonicalFunc(index uint32, description string) (api.Function, error) {
	if uint64(index) >= uint64(len(s.coreFuncs)) {
		return nil, fmt.Errorf("wacogo: %s index %d out of range", description, index)
	}
	f := s.coreFuncs[index]
	fn := f.instance.ExportedFunction(f.name)
	if fn == nil {
		return nil, fmt.Errorf("wacogo: %s %q not exported by module", description, f.name)
	}
	if s.inst.async != nil {
		fn = f.reentrant(fn, nil)
	}
	return fn, nil
}

// resolveCallSide uses the component's core index spaces for all canonical
// functions, including builtins. The importing core module need not own the
// memory or allocator named by the canonical options.
func (s *instantiationState) resolveCallSide(options canonicalOptions, op string) (canon.CallSide, error) {
	side := canon.CallSide{
		Instance:       canonInstanceView{i: s.inst},
		StringEncoding: options.stringEncoding,
		Async:          options.async,
		Scheduler:      s.inst.async,
	}
	if options.hasMemory {
		if uint64(options.memory) >= uint64(len(s.coreMemories)) {
			return canon.CallSide{}, fmt.Errorf("wacogo: %s: memory index %d out of range", op, options.memory)
		}
		m := s.coreMemories[options.memory]
		side.Memory = m.instance.ExportedMemory(m.name)
		if side.Memory == nil {
			return canon.CallSide{}, fmt.Errorf("wacogo: %s: memory %q not exported by module", op, m.name)
		}
	}
	if options.hasRealloc {
		realloc, err := s.canonicalFunc(options.realloc, op+": realloc")
		if err != nil {
			return canon.CallSide{}, err
		}
		f := s.coreFuncs[options.realloc]
		side.Realloc = realloc
		side.ReallocModName = f.instance.Name()
		side.ReallocFnExport = f.name
	}
	return side, nil
}

package host

import (
	"context"
	"fmt"

	"github.com/kjanat/wacogo/internal/core"
)

// ExportedFunc is a host-callable wrapper around an exported component
// function. Use it to invoke a component export from a host Func body
// with full canonical-ABI lift/lower control.
type ExportedFunc struct {
	fn   *core.ExportedFunc
	name string
}

// WrapExportedFunc returns an ExportedFunc that invokes fn. fn must
// be an export taken from a live ComponentInstance.
func WrapExportedFunc(fn *core.ExportedFunc) *ExportedFunc {
	return &ExportedFunc{fn: fn}
}

// ParamType returns the component-model type of the i-th parameter
// of the wrapped function's signature. Panics if i is out of range.
func (f *ExportedFunc) ParamType(i int) core.Type {
	return f.fn.Type().Params[i].Type
}

// ResultType returns the component-model type of the i-th result of
// the wrapped function's signature. Panics if i is out of range.
func (f *ExportedFunc) ResultType(i int) core.Type {
	return f.fn.Type().Results[i].Type
}

// CallRaw invokes the wrapped function. write is called before the
// call to populate stack with flat arguments; read is called after to
// consume flat results. Each callback receives two CallContext values
// — caller for the host instance issuing the call and callee for the
// instance providing the export.
// Returning an error from write stops guest execution. Returning an error from
// read skips post-return. Failed canonical conversions poison the callee.
//
// CallRaw returns an error if any borrows handed to the callee were
// not dropped before the call returned.
func (f *ExportedFunc) CallRaw(
	ctx context.Context,
	caller *ComponentInstance,
	write func(caller, callee *CallContext, stack []uint64) error,
	read func(caller, callee *CallContext, stack []uint64) error,
) error {
	if f == nil {
		return fmt.Errorf("missing exported function")
	}
	if f.fn == nil {
		return fmt.Errorf("missing export %q", f.name)
	}
	return f.fn.CallRaw(ctx, caller.Core(), write, read)
}

// AsyncLift reports whether CallRaw uses the async lift ABI. The component
// type alone does not determine the ABI of the underlying core function.
func (f *ExportedFunc) AsyncLift() bool { return f != nil && f.fn != nil && f.fn.AsyncLift() }

// LookupExport preserves the requested name for diagnostics on a missing export.
func LookupExport(inst *core.ComponentInstance, name string) *ExportedFunc {
	f := &ExportedFunc{name: name}
	if inst != nil {
		f.fn = inst.ExportedFunc(name)
	}
	return f
}

// CallMethodRaw lends self to the callee for the duration of a resource
// method call. The optional writer receives the full stack with slot 0 set.
func (f *ExportedFunc) CallMethodRaw(ctx context.Context, caller *ComponentInstance, self core.ResourceHandle, write, read func(*CallContext, *CallContext, []uint64) error) error {
	return f.CallRaw(ctx, caller, func(src, dst *CallContext, stack []uint64) error {
		borrowed, err := self.LendTo(dst.TransferTarget(), dst.Task())
		if err != nil {
			return err
		}
		stack[0] = uint64(borrowed.HandleID())
		if write != nil {
			return write(src, dst, stack)
		}
		return nil
	}, read)
}

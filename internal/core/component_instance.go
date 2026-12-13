package core

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/internal/canon"
	"github.com/kjanat/wacogo/wasmparser"
)

// ComponentInstance is a live instance of a Component.
// ComponentInstance is NOT safe for concurrent use from multiple goroutines.
// WithAsync permits nested calls through the scheduler on the same thread.
type ComponentInstance struct {
	engine    *Engine
	component *Component
	// owned records only newly instantiated modules, adapters and components,
	// in creation order. Imported instances and aliases remain borrowed.
	owned   []instanceCloser
	closed  bool
	exports map[string]exportEntry
	// resources is the per-instance canonical-ABI resource table.
	// Populated during instantiation.
	resources *ResourceTable
	// async is shared by this instance's lifts, lowerings and builtins. A
	// nested instance gets its own waitables and task context.
	async     *canon.AsyncState
	entered   bool
	transfers uint32
	// activeOperations and refundPending are guarded by engine.lifecycleMu.
	activeOperations uint32
	refundPending    bool
	canLeave         bool
	// poisoned is set by Poison when a trap leaves the instance in an
	// unreliable state. Non-nil makes Enter fail; nil means usable.
	poisoned error

	// wpInstance is the opaque wasmparser handle to this instance's actual type,
	// set at creation time. Nil only for an instance built by NewInstance without
	// one. Used when this instance is supplied as an instance import to another
	// component's Instantiate call.
	wpInstance *wasmparser.InstanceType

	// ascribedFrom owns the runtime state behind a narrowed export.
	ascribedFrom *ComponentInstance

	// externTable, when non-nil, supplies LookupExtern. Set from
	// InstanceSpec.ExternTable at construction time.
	externTable ExternTable
}

type instanceCloser interface {
	Close(context.Context) error
}

// LookupExtern returns the Go object registered at rep in this
// instance's extern table, or (nil, false) if no extern table was
// supplied at construction time or rep is not registered.
func (i *ComponentInstance) LookupExtern(rep uint32) (any, bool) {
	i = i.runtimeOwner()
	if i.externTable == nil {
		return nil, false
	}
	return i.externTable.Lookup(rep)
}

type exportEntry struct {
	kind           Sort
	funcVal        *ExportedFunc
	instance       *ComponentInstance
	compiledModule *CompiledModule // for SortCoreModule exports
	component      *Component      // for SortComponent exports
	typ            Type            // populated only for SortType entries
}

// ParserInstanceType returns the wasmparser instance-type handle for
// this instance, or nil if none was minted. Use this to query extended
// type information about the instance (e.g. exported resource type IDs)
// beyond what the runtime API exposes directly.
func (i *ComponentInstance) ParserInstanceType() *wasmparser.InstanceType {
	return i.wpInstance
}

func (i *ComponentInstance) runtimeOwner() *ComponentInstance {
	if i != nil && i.ascribedFrom != nil {
		return i.ascribedFrom
	}
	return i
}

func (i *ComponentInstance) withExportView(view *wasmparser.InstanceType) *ComponentInstance {
	if i == nil || view == nil || view == i.wpInstance {
		return i
	}
	return &ComponentInstance{wpInstance: view, ascribedFrom: i.runtimeOwner()}
}

func (i *ComponentInstance) lookupExport(name string) (exportEntry, bool) {
	if i.ascribedFrom == nil {
		e, ok := i.exports[name]
		return e, ok
	}
	if !i.wpInstance.HasExport(name) {
		return exportEntry{}, false
	}
	e, ok := i.ascribedFrom.exports[name]
	if ok && e.kind == SortInstance {
		e.instance = e.instance.withExportView(i.wpInstance.ExportedInstance(name))
	}
	return e, ok
}

// ExportedFunc returns the exported function with the given name, or nil if not found.
func (i *ComponentInstance) ExportedFunc(name string) *ExportedFunc {
	e, ok := i.lookupExport(name)
	if !ok || e.kind != SortFunc {
		return nil
	}
	return e.funcVal
}

// ExportedInstance returns the exported component instance with the given name, or nil if not found.
// If the returned instance is closed, calls that reach it through this instance fail.
// A restricted export shares its underlying instance's lifetime. Closing either
// view closes both. Closing the consumer leaves its imports open; closing a
// restricted export of an imported instance closes that imported instance.
func (i *ComponentInstance) ExportedInstance(name string) *ComponentInstance {
	e, ok := i.lookupExport(name)
	if !ok || e.kind != SortInstance {
		return nil
	}
	return e.instance
}

// ExportedModule returns the exported core module with the given name, or nil if not found.
func (i *ComponentInstance) ExportedModule(name string) *CompiledModule {
	e, ok := i.lookupExport(name)
	if !ok || e.kind != SortCoreModule {
		return nil
	}
	return e.compiledModule
}

// ExportedComponent returns the exported component with the given name, or nil if not found.
func (i *ComponentInstance) ExportedComponent(name string) *Component {
	e, ok := i.lookupExport(name)
	if !ok || e.kind != SortComponent {
		return nil
	}
	return e.component
}

// exportedType returns the Type exported under the given name, or nil if the
// export is missing or is not a type export. Unlinkable component pairs
// surface here as missing exports and must be reported as normal
// instantiation errors, not runtime panics.
func (i *ComponentInstance) exportedType(name string) Type {
	e, ok := i.lookupExport(name)
	if !ok || e.kind != SortType {
		return nil
	}
	return e.typ
}

// ExportedType returns the Type exported under the given name, or nil
// if the export is missing or is not a type export. Used by the host
// layer to resolve cross-component resource type references.
func (i *ComponentInstance) ExportedType(name string) Type {
	return i.exportedType(name)
}

// Enter acquires the instance's reentrance lock. Reentrance and poisoned instances
// return errors; poisoning errors wrap the original trap. Pair each successful
// Enter with exactly one Exit; a failed Enter must not call Exit.
// Enter and Exit are not safe for concurrent use. RunInComponent pairs them.
func (i *ComponentInstance) Enter(ctx context.Context) error {
	return i.enter(ctx, false)
}

// Only the canonical transfer adapter and resource destructors can nest their
// entries, and only while running in the cooperative scheduler. Public entries
// still use shared per-function scratch and must reject reentrance.
func (i *ComponentInstance) enter(ctx context.Context, transfer bool) error {
	i = i.runtimeOwner()
	if i == nil {
		return nil
	}
	if i.poisoned != nil {
		return fmt.Errorf("component instance unusable: %w", i.poisoned)
	}
	if i.entered || i.transfers != 0 {
		// Only one host call can be active, but a guest transfer can be
		// parked while the host enters a different export to wake it up.
		if i.async == nil || !i.canLeave || (transfer && async.FromContext(ctx) == nil) || (!transfer && i.entered) {
			return fmt.Errorf("cannot enter component instance (reentrance trap)")
		}
	}
	if err := i.beginOperation(transfer); err != nil {
		return err
	}
	if transfer {
		i.transfers++
	} else {
		i.entered = true
	}
	return nil
}

// Exit releases the reentrance lock acquired by Enter. Idempotent on a nil
// receiver. The caller MUST NOT call Exit unless a matching Enter succeeded.
func (i *ComponentInstance) Exit(_ context.Context) {
	original := recover()
	defer finishTableCleanup(nil, i.finishCall)
	if original != nil {
		panic(original)
	}
}

func (i *ComponentInstance) finishCall() error {
	i = i.runtimeOwner()
	if i == nil {
		return nil
	}
	i.entered = false
	return i.endOperation(false)
}

func (i *ComponentInstance) finishTransfer() error {
	i = i.runtimeOwner()
	i.transfers--
	return i.endOperation(true)
}

// Poison marks the instance as unusable due to a trap. Subsequent Enter
// calls return an error wrapping reason. Idempotent — only the first
// reason is retained. The canonical-ABI runners call this from their
// outermost recover-on-trap defer; user code can also call it directly
// when an external failure (e.g. a Go-side resource error) makes the
// instance's state unreliable.
func (i *ComponentInstance) Poison(reason error) {
	i = i.runtimeOwner()
	if i == nil || i.poisoned != nil {
		return
	}
	if reason == nil {
		reason = fmt.Errorf("trap")
	}
	i.poisoned = reason
}

// Poisoned returns the trap reason that poisoned this instance, or nil
// when the instance is still usable.
func (i *ComponentInstance) Poisoned() error {
	i = i.runtimeOwner()
	if i == nil {
		return nil
	}
	return i.poisoned
}

// CanLeave reports whether the instance is currently in a state that
// permits a call to leave its boundary (the canonical-ABI may_leave
// flag). The runtime consults this at every lower point to decide
// whether allocations such as realloc are legal. Most users should
// never call this: it is exposed only for low-level call paths that
// build their own lift/lower steps.
func (i *ComponentInstance) CanLeave() bool {
	i = i.runtimeOwner()
	if i == nil {
		return true
	}
	return i.canLeave
}

// SuspendLeave clears the may_leave flag and returns the prior value. The
// caller MUST pass that prior value to RestoreLeave exactly once (typically
// via defer) to put it back. It is part of the canonical-ABI post-return
// protocol — invoked around the callee's post-return hook so that realloc
// and other leaving operations trap during teardown.
//
// Calling without a matching RestoreLeave, or restoring twice, corrupts the
// runtime invariants. Most users should never call this directly.
func (i *ComponentInstance) SuspendLeave() (prev bool) {
	i = i.runtimeOwner()
	if i == nil {
		return true
	}
	prev = i.canLeave
	i.canLeave = false
	return prev
}

// RestoreLeave restores the may_leave flag to prev. Idempotent on a nil
// receiver.
func (i *ComponentInstance) RestoreLeave(prev bool) {
	i = i.runtimeOwner()
	if i == nil {
		return
	}
	i.canLeave = prev
}

// RunInComponent runs fn with the instance entered, releasing on return
// regardless of whether fn errored.
func (i *ComponentInstance) RunInComponent(ctx context.Context, fn func() error) (err error) {
	if err := i.Enter(ctx); err != nil {
		return err
	}
	defer finishTableCleanup(&err, i.finishCall)
	return fn()
}

// Close releases the modules, adapters and nested components this instance
// created. Outstanding resource handles do not run destructors. Further Enter
// calls fail; repeated Close calls do nothing. Errors are joined after teardown.
// Closing a restricted export closes the underlying instance and its other views.
func (i *ComponentInstance) Close(ctx context.Context) (err error) {
	i = i.runtimeOwner()
	if i == nil || i.closed {
		return nil
	}
	i.closed = true
	i.Poison(fmt.Errorf("component instance closed"))
	stopScheduler := i.beginClose()
	defer finishTableCleanup(&err, func() error { return i.endOperation(false) })
	if stopScheduler {
		// Unwind suspended tasks while the modules they use are still live.
		i.async.Close()
	}
	owned := i.owned
	i.owned = nil
	var errs []error
	// Close in reverse creation order so providers outlive their consumers.
	for _, o := range slices.Backward(owned) {
		if err := o.Close(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

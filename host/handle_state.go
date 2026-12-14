package host

import (
	"context"
	"fmt"

	"github.com/kjanat/wacogo/internal/core"
)

// HandleState manages the lifetime of a generated resource handle.
// The zero value represents a transferred or dropped handle.
type HandleState struct{ value any }

type pendingResource struct {
	definer *ComponentInstance
	impl    any
	resolve func(any) *core.TypeResource
}

type shortcutBorrow struct {
	defining *ComponentInstance
	rep      uint32
	impl     any
}

// PendingHandle delays registration until the first call supplies an owner.
func PendingHandle[S any](definer *ComponentInstance, impl any, get func(*S) *core.TypeResource) HandleState {
	return HandleState{&pendingResource{definer, impl, func(state any) *core.TypeResource {
		s, ok := state.(*S)
		if !ok || s == nil {
			return nil
		}
		return get(s)
	}}}
}

// BoundHandle wraps an existing canonical handle.
func BoundHandle(rh core.ResourceHandle) HandleState { return HandleState{rh} }

// BorrowedRep wraps a same-component borrow without issuing a table entry.
func BorrowedRep(defining *ComponentInstance, rep uint32, impl any) HandleState {
	return HandleState{&shortcutBorrow{defining, rep, impl}}
}

// Bind returns the wire value in cc, registering a pending resource once.
func (s *HandleState) Bind(cc *CallContext, owner *ComponentInstance) (uint32, error) {
	switch h := s.value.(type) {
	case *pendingResource:
		d := h.definer
		if d == nil {
			d = owner
		}
		if d == nil {
			return 0, fmt.Errorf("missing resource owner")
		}
		tr := h.resolve(d.UserState())
		if tr == nil {
			return 0, fmt.Errorf("wacogo/witgen: resources not defined in this component must be created via NewXXXHandleIn")
		}
		rh := cc.IssueOwnHandle(tr, uint32(d.RegisterResource(h.impl)))
		s.value = rh
		return owner.boundID(cc, rh), nil
	case core.ResourceHandle:
		if h.Instance() != cc.Instance() {
			return 0, fmt.Errorf("wacogo/witgen: handle bound to wrong instance")
		}
		return owner.boundID(cc, h), nil
	case *shortcutBorrow:
		if cc.Instance() != h.defining.Core() {
			return 0, fmt.Errorf("wacogo/witgen: shortcut-borrow handle cannot be re-passed to a non-defining instance")
		}
		return h.rep, nil
	default:
		return 0, fmt.Errorf("wacogo/witgen: handle has been invalidated")
	}
}

// LocalImpl resolves the original Go value if it is still reachable.
func (s HandleState) LocalImpl() any {
	switch h := s.value.(type) {
	case *pendingResource:
		return h.impl
	case *shortcutBorrow:
		return h.impl
	case core.ResourceHandle:
		if d := h.Type().Instance(); d != nil {
			obj, _ := d.LookupExtern(h.Rep())
			return obj
		}
	}
	return nil
}

// Drop invalidates owned handles before invoking potentially reentrant
// destructors. A shortcut borrow remains scoped to its lender's task.
func (s *HandleState) Drop(ctx context.Context, invalidate func()) error {
	switch h := s.value.(type) {
	case *pendingResource:
		s.value = nil
		invalidate()
		if d, ok := h.impl.(interface{ Drop(context.Context) error }); ok {
			return d.Drop(ctx)
		}
	case core.ResourceHandle:
		s.value = nil
		return h.Drop(ctx)
	}
	return nil
}

// Wrapper arguments use a separate CallRaw context with its own rollback.
func (h *ComponentInstance) boundID(cc *CallContext, rh core.ResourceHandle) uint32 {
	id := rh.HandleID()
	if h != nil && cc == h.hostCallCC {
		h.results.Track(rh)
	}
	return id
}

package core

import (
	"github.com/kjanat/wacogo/internal/async"
	"github.com/kjanat/wacogo/internal/canon"
)

// TakeHostFuture transfers a guest future to a host function, retaining the
// engine's lift limits even if the value arrives after the function returns.
func TakeHostFuture(inst *ComponentInstance, s *async.Scheduler, handle uint32, typ TypeFuture) (*canon.HostFuture, error) {
	return canon.TakeHostFuture(s, handle, optionalCanonType(typ.Elem), inst.runtimeOwner().engine.liftLimits)
}

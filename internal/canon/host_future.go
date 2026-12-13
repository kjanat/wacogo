package canon

import "github.com/kjanat/wacogo/internal/async"

// HostFuture lets a host import wait cooperatively before lifting a guest
// value. Await uses the same canonical lifting and ownership checks as Go calls.
type HostFuture struct{ ValFuture }

func TakeHostFuture(s *async.Scheduler, handle uint32, elem Type, limits LiftLimits) (*HostFuture, error) {
	end, err := s.TakeReadable(handle, handleTypeID(false, elem))
	if err != nil {
		return nil, err
	}
	return &HostFuture{ValFuture{&readableValue{end: end, elem: elem, limits: limits}}}, nil
}

func (f *HostFuture) Ready() bool {
	return f.r.closed || f.r.end.Ready()
}

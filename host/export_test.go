package host

import "github.com/kjanat/wacogo/internal/core"

func (h *ComponentInstance) SetReallocForTest(fn core.ReallocFunc) {
	h.hostCallCC = core.NewCallContext(h.core, nil, h.hostCallCC.Memory(), fn)
}

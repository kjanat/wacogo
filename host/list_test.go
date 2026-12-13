package host

import (
	"testing"

	"github.com/kjanat/wazero/api"
)

type tinyMemory struct{ api.Memory }

func (tinyMemory) Read(p, n uint32) ([]byte, bool) { return nil, uint64(p)+uint64(n) <= 16 }
func TestListBounds(t *testing.T) {
	for _, c := range []struct {
		n    uint64
		size uint32
		ok   bool
	}{{1 << 32, 0, false}, {1 << 30, 4, false}, {1<<30 - 1, 4, true}, {0xffffffff, 1, true}} {
		if (CheckListSize(c.n, c.size) == nil) != c.ok {
			t.Errorf("size %+v", c)
		}
	}
	for _, c := range []struct {
		ptr, n uint32
		ok     bool
	}{{4, 3, true}, {4, 4, false}, {1, 1, false}, {0, 1 << 30, false}, {0xfffffffc, 2, false}} {
		if (CheckListRange(tinyMemory{}, c.ptr, c.n, 4, 4) == nil) != c.ok {
			t.Errorf("range %+v", c)
		}
	}
}

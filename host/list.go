package host

import (
	"fmt"

	"github.com/kjanat/wazero/api"
)

// CheckListSize validates a canonical list before narrowing its length to wasm32.
func CheckListSize(n uint64, size uint32) error {
	if n > 0xffffffff || n*uint64(size) > 0xffffffff {
		return fmt.Errorf("list byte length exceeds wasm32")
	}
	return nil
}

// CheckListRange verifies the entire guest span before a generated decoder allocates.
func CheckListRange(m api.Memory, ptr, n, size, align uint32) error {
	if err := CheckListSize(uint64(n), size); err != nil {
		return err
	}
	if align == 0 || ptr%align != 0 {
		return fmt.Errorf("unaligned list pointer")
	}
	if _, ok := m.Read(ptr, n*size); !ok {
		return fmt.Errorf("bad memory read: list out of bounds")
	}
	return nil
}

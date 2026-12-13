package canon

import (
	"encoding/binary"

	"github.com/kjanat/wazero/api"
)

// Async lowers accept at most four flat parameters and no flat results, but
// async lifts and task.return accept up to sixteen of each. When only one
// side is indirect, unpack the source registers or pack the transferred
// destination registers. These operations only touch the top-level record.
// The flat transfer plan does every deep copy and resource operation once.
type registerLayout struct {
	size, align uint32
	slots       int
	steps       []func(memory []byte, registers []uint64, store bool)
}

func layoutFor(ts []Type) *registerLayout {
	v := &registerLayout{align: 1}
	for _, t := range ts {
		t.Accept(v)
	}
	v.size = alignUp(v.size, v.align)
	return v
}

func (v *registerLayout) run(memory []byte, regs []uint64, store bool) {
	for _, step := range v.steps {
		step(memory, regs, store)
	}
}

func (v *registerLayout) access(mem api.Memory, ptr uint32, regs []uint64, store bool) {
	mustTransfer(checkAlignment(ptr, v.align))
	if mem == nil {
		trapf("indirect values require a memory")
	}
	data, ok := mem.Read(ptr, v.size)
	if !ok {
		trapf("indirect values out of bounds")
	}
	v.run(data, regs, store)
}

func (v *registerLayout) reserve(size, align uint32, slots int) (uint32, int) {
	start := alignUp(v.size, align)
	reg := v.slots
	v.size = start + size
	v.align = max(v.align, align)
	v.slots += slots
	return start, reg
}

func (v *registerLayout) scalar(n uint32) {
	off, reg := v.reserve(n, n, 1)
	v.steps = append(v.steps, func(mem []byte, regs []uint64, store bool) {
		b := mem[off:]
		if store {
			x := regs[reg]
			switch n {
			case 1:
				b[0] = byte(x)
			case 2:
				binary.LittleEndian.PutUint16(b, uint16(x))
			case 4:
				binary.LittleEndian.PutUint32(b, uint32(x))
			case 8:
				binary.LittleEndian.PutUint64(b, x)
			}
		} else {
			switch n {
			case 1:
				regs[reg] = uint64(b[0])
			case 2:
				regs[reg] = uint64(binary.LittleEndian.Uint16(b))
			case 4:
				regs[reg] = uint64(binary.LittleEndian.Uint32(b))
			case 8:
				regs[reg] = binary.LittleEndian.Uint64(b)
			}
		}
	})
}

func (v *registerLayout) VisitBool()                { v.scalar(1) }
func (v *registerLayout) VisitU8()                  { v.scalar(1) }
func (v *registerLayout) VisitU16()                 { v.scalar(2) }
func (v *registerLayout) VisitU32()                 { v.scalar(4) }
func (v *registerLayout) VisitU64()                 { v.scalar(8) }
func (v *registerLayout) VisitS8()                  { v.scalar(1) }
func (v *registerLayout) VisitS16()                 { v.scalar(2) }
func (v *registerLayout) VisitS32()                 { v.scalar(4) }
func (v *registerLayout) VisitS64()                 { v.scalar(8) }
func (v *registerLayout) VisitF32()                 { v.scalar(4) }
func (v *registerLayout) VisitF64()                 { v.scalar(8) }
func (v *registerLayout) VisitChar()                { v.scalar(4) }
func (v *registerLayout) VisitString()              { v.scalar(4); v.scalar(4) }
func (v *registerLayout) VisitList(Type)            { v.VisitString() }
func (v *registerLayout) VisitFlags(names []string) { v.scalar(flagsByteSize(uint32(len(names)))) }
func (v *registerLayout) VisitOwn(ResourceType)     { v.scalar(4) }
func (v *registerLayout) VisitBorrow(ResourceType)  { v.scalar(4) }
func (v *registerLayout) VisitEnum(n uint32)        { v.scalar(discByteSize(n)) }
func (v *registerLayout) VisitRecord(fields []RecordField) {
	ts := make([]Type, len(fields))
	for i, f := range fields {
		ts[i] = f.Type
	}
	v.VisitTuple(ts)
}

func (v *registerLayout) VisitTuple(types []Type) {
	child := layoutFor(types)
	off, slot := v.reserve(child.size, child.align, child.slots)
	v.steps = append(v.steps, func(mem []byte, regs []uint64, store bool) {
		child.run(mem[off:], regs[slot:], store)
	})
}

func (v *registerLayout) VisitVariant(cases []VariantCase) {
	children := make([]*registerLayout, len(cases))
	size, align, slots := uint32(0), uint32(1), 0
	for i, c := range cases {
		if c.Payload != nil {
			child := layoutFor([]Type{c.Payload})
			children[i] = child
			size, align, slots = max(size, child.size), max(align, child.align), max(slots, child.slots)
		}
	}
	discSize := discByteSize(uint32(len(cases)))
	payload := alignUp(discSize, align)
	align = max(align, discSize)
	off, reg := v.reserve(alignUp(payload+size, align), align, slots+1)
	disc := &registerLayout{}
	disc.scalar(discSize)
	v.steps = append(v.steps, func(mem []byte, regs []uint64, store bool) {
		disc.run(mem[off:], regs[reg:], store)
		idx := uint32(regs[reg])
		if idx >= uint32(len(children)) {
			trapf("invalid variant discriminant %d", idx)
		}
		if child := children[idx]; child != nil {
			child.run(mem[off+payload:], regs[reg+1:], store)
		}
	})
}

func (v *registerLayout) VisitOption(inner Type) { v.VisitVariant([]VariantCase{{}, {Payload: inner}}) }

func (v *registerLayout) VisitResult(ok, err Type) {
	v.VisitVariant([]VariantCase{{Payload: ok}, {Payload: err}})
}

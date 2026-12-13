package wasmparser

// CanonOptAsync selects the async ABI. An async-typed function can also
// be lifted or lowered without this option, using the synchronous ABI.
type CanonOptAsync struct{}

func (CanonOptAsync) canonicalOption() {}

// CanonOptCallback identifies a core function to resume a stackless task.
type CanonOptCallback struct{ Index uint32 }

func (CanonOptCallback) canonicalOption() {}

// CanonBuiltin describes a canonical concurrency operation. Kind is the
// canonical text-format name. TypeIndex selects a stream/future type or a
// core start type for thread.new-indirect. Index selects the memory for
// wait/poll, context slot for get/set, or table for thread.new-indirect.
// Result is the optional task.return payload.
type CanonBuiltin struct {
	Kind      string
	TypeIndex uint32
	Index     uint32
	Result    Optional[ComponentValType]
	Options   []CanonicalOption
	Async     bool
}

func (CanonBuiltin) canonicalFunction() {}

// The immediate layout varies by operation. Unassigned opcodes are invalid.
var builtinNames = [...]string{
	0x05: "task.cancel",
	0x06: "subtask.cancel",
	0x09: "task.return",
	0x0a: "context.get",
	0x0b: "context.set",
	0x0c: "thread.yield",
	0x0d: "subtask.drop",
	0x0e: "stream.new",
	0x0f: "stream.read",
	0x10: "stream.write",
	0x11: "stream.cancel-read",
	0x12: "stream.cancel-write",
	0x13: "stream.drop-readable",
	0x14: "stream.drop-writable",
	0x15: "future.new",
	0x16: "future.read",
	0x17: "future.write",
	0x18: "future.cancel-read",
	0x19: "future.cancel-write",
	0x1a: "future.drop-readable",
	0x1b: "future.drop-writable",
	0x1f: "waitable-set.new",
	0x20: "waitable-set.wait",
	0x21: "waitable-set.poll",
	0x22: "waitable-set.drop",
	0x23: "waitable.join",
	0x24: "backpressure.inc",
	0x25: "backpressure.dec",
	0x26: "thread.index",
	0x27: "thread.new-indirect",
	0x28: "thread.resume-later",
	0x29: "thread.suspend",
	0x2a: "thread.suspend-then-resume",
	0x2b: "thread.yield-then-resume",
	0x2c: "thread.suspend-then-promote",
	0x2d: "thread.yield-then-promote",
	0x2e: "stream.forward",
	0x2f: "future.forward",
}

func readCanonicalBuiltin(r *BinaryReader, op byte) (CanonicalFunction, error) {
	if int(op) >= len(builtinNames) || builtinNames[op] == "" {
		return nil, errfAt(r.Offset()-1, "invalid leading byte (0x%x) for canonical function", op)
	}
	b := CanonBuiltin{Kind: builtinNames[op]}
	var err error
	switch op {
	case 0x09:
		tag, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		switch tag {
		case 0:
			t, err := readComponentValType(r)
			if err != nil {
				return nil, err
			}
			b.Result = Some(t)
		case 1:
			if err := readReservedZero(r); err != nil {
				return nil, err
			}
		default:
			return nil, errfAt(r.Offset()-1, "invalid task.return result tag: 0x%x", tag)
		}
	case 0x0a, 0x0b:
		t, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if t != 0x7f {
			return nil, errfAt(r.Offset()-1, "%s requires i32", b.Kind)
		}
		b.Index, err = r.ReadU32()
		if err != nil {
			return nil, err
		}
	case 0x0c, 0x20, 0x21, 0x29, 0x2a, 0x2b, 0x2c, 0x2d:
		if err := readReservedZero(r); err != nil {
			return nil, err
		}
		if op == 0x20 || op == 0x21 {
			b.Index, err = r.ReadU32()
		}
	case 0x27:
		b.TypeIndex, err = r.ReadU32()
		if err == nil {
			b.Index, err = r.ReadU32()
		}
	default:
		if op >= 0x0e && op <= 0x1b || op == 0x2e || op == 0x2f {
			b.TypeIndex, err = r.ReadU32()
		}
	}
	if err != nil {
		return nil, err
	}
	switch op {
	case 0x09, 0x0f, 0x10, 0x16, 0x17:
		b.Options, err = readCanonicalOptions(r)
		if err != nil {
			return nil, err
		}
		for _, opt := range b.Options {
			if _, ok := opt.(CanonOptAsync); ok {
				b.Async = true
			}
		}
	case 0x06, 0x11, 0x12, 0x18, 0x19:
		flag, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if flag > 1 {
			return nil, errfAt(r.Offset()-1, "invalid async flag: 0x%x", flag)
		}
		b.Async = flag == 1
	}
	return b, nil
}

func readReservedZero(r *BinaryReader) error {
	b, err := r.ReadByte()
	if err != nil {
		return err
	}
	if b != 0 {
		return errfAt(r.Offset()-1, "invalid leading byte (0x%x) for zero byte", b)
	}
	return nil
}

package witgen

import (
	"go/scanner"
	"go/token"
	"strings"
)

// emitUsedHelpers starts with the calls in both directions of the binding.
// Nested conversions can switch from flat slots to memory (e.g. list elements),
// so follow references in each newly emitted helper until the set is closed.
func emitUsedHelpers(iface *Interface, trampoline, wrapper []byte) string {
	type helper struct {
		emit func(*strings.Builder)
		body string
	}
	pending := map[string]*helper{}
	var ordered []*helper
	add := func(name string, emit func(*strings.Builder)) {
		h := &helper{emit: emit}
		pending[name] = h
		ordered = append(ordered, h)
	}
	wrapperType := lcfirst(iface.WrapName) + "Wrapper"
	for _, t := range HelperTypes(CollectTypes(iface)) {
		name := TypeName(t)
		switch t.(type) {
		case *TypeVariant, *TypeResult:
			add("normalize"+name, func(w *strings.Builder) { emitCaseNormalizer(w, t) })
		}
		for mode := modeToGoFlat; mode <= modeLowerMem; mode++ {
			add(helperPrefixes[mode]+name, func(w *strings.Builder) { emitHelper(w, t, mode, wrapperType) })
		}
	}
	var queue []*helper
	scan := func(src []byte) {
		var s scanner.Scanner
		f := token.NewFileSet().AddFile("", -1, len(src))
		s.Init(f, src, nil, 0)
		for {
			_, tok, lit := s.Scan()
			if tok == token.EOF {
				break
			}
			if tok == token.IDENT && pending[lit] != nil {
				queue = append(queue, pending[lit])
				delete(pending, lit)
			}
		}
	}
	scan(trampoline)
	scan(wrapper)
	for len(queue) > 0 {
		h := queue[0]
		queue = queue[1:]
		var b strings.Builder
		h.emit(&b)
		h.body = b.String()
		scan([]byte(h.body))
	}
	// Preserve type order even when functions are added or reordered.
	var out strings.Builder
	for _, h := range ordered {
		out.WriteString(h.body)
	}
	return out.String()
}

package witgen

import (
	"fmt"
	"strings"
)

// emitEnumValidation checks Go-produced enum values before lowering starts.
// Walk only payloads present in the value, without touching resources or ABI
// memory. Checking every argument first prevents partial own transfers.
func emitEnumValidation(w *strings.Builder, t Type, value string, sink errSink) {
	emitNestedEnumValidation(w, t, value, sink, 0)
}

func emitNestedEnumValidation(w *strings.Builder, t Type, value string, sink errSink, depth int) {
	child := func(w *strings.Builder, t Type, value string) {
		emitNestedEnumValidation(w, t, value, sink, depth+1)
	}
	local := fmt.Sprintf("enumValue%d_", depth)
	switch t := t.(type) {
	case *TypeEnum:
		fmt.Fprintln(w, enumDiscriminantCheck(t, "uint64("+value+")", sink))
	case *TypeRecord:
		for _, f := range t.Fields {
			child(w, f.Type, value+"."+f.GoName)
		}
	case *TypeTuple:
		for i, f := range t.Fields {
			child(w, f, fmt.Sprintf("%s.F%d", value, i))
		}
	case *TypeList:
		var body strings.Builder
		child(&body, t.Elem, local)
		if body.Len() != 0 {
			fmt.Fprintf(w, "for _, %s := range %s {\n%s}\n", local, value, body.String())
		}
	case *TypeOption:
		var body strings.Builder
		child(&body, t.Elem, value+".Value")
		if body.Len() != 0 {
			fmt.Fprintf(w, "if %s.IsSome {\n%s}\n", value, body.String())
		}
	case *TypeVariant, *TypeResult:
		var arms strings.Builder
		arm := func(name string, payload Type) {
			var body strings.Builder
			child(&body, payload, local+".Value")
			if body.Len() != 0 {
				fmt.Fprintf(&arms, "case %s:\n%s", name, body.String())
			}
		}
		switch t := t.(type) {
		case *TypeVariant:
			for _, c := range t.Cases {
				arm(variantCaseName(t, c), c.Payload)
			}
		case *TypeResult:
			arm(ResultCaseGoName(t, "Ok"), t.OK)
			arm(ResultCaseGoName(t, "Err"), t.Err)
		}
		if arms.Len() != 0 {
			fmt.Fprintf(w, "switch %s := normalize%s(%s).(type) {\n%s}\n", local, TypeName(t), value, arms.String())
		}
	}
}

package witgen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/kjanat/go-modules/wit"
	"github.com/kjanat/wacogo/wasmtools"
)

// go-modules v0.13 understands the payload of an async function but rejects
// the async variants of its kind. Keep the extra bit on the function, never
// on a global table (separate invocations may share names).
type asyncKind struct{ wit.FunctionKind }

func loadAsyncWIT(path string) (*wit.Resolve, error) {
	ctx := context.Background()
	tool, err := wasmtools.Default(ctx)
	if err != nil {
		return nil, err
	}
	data, err := tool.WITJSON(ctx, path)
	if err != nil {
		return nil, err
	}
	// Transform only the structured function kinds, preserving full type IDs,
	// overloaded resource method names and the original source documentation.
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var mark []func(*wit.Resolve) *wit.Function
	interfaces, _ := doc["interfaces"].([]any)
	for i, raw := range interfaces {
		iface, _ := raw.(map[string]any)
		funcs, _ := iface["functions"].(map[string]any)
		for key, f := range funcs {
			if normalizeAsyncKind(f) {
				mark = append(mark, func(r *wit.Resolve) *wit.Function { return r.Interfaces[i].Functions.Get(key) })
			}
		}
	}
	worlds, _ := doc["worlds"].([]any)
	for i, raw := range worlds {
		world, _ := raw.(map[string]any)
		for _, side := range []string{"imports", "exports"} {
			items, _ := world[side].(map[string]any)
			for key, rawItem := range items {
				item, _ := rawItem.(map[string]any)
				if normalizeAsyncKind(item["function"]) {
					mark = append(mark, func(r *wit.Resolve) *wit.Function {
						w := r.Worlds[i]
						x := w.Imports.Get(key)
						if side == "exports" {
							x = w.Exports.Get(key)
						}
						f, _ := x.(*wit.Function)
						return f
					})
				}
			}
		}
	}
	normalized, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	r, err := wit.DecodeJSON(bytes.NewReader(normalized))
	if err != nil {
		return nil, err
	}
	for _, lookup := range mark {
		f := lookup(r)
		if f == nil {
			return nil, fmt.Errorf("cannot locate async function in decoded WIT")
		}
		f.Kind = asyncKind{f.Kind}
	}
	return r, nil
}

func normalizeAsyncKind(raw any) bool {
	f, _ := raw.(map[string]any)
	switch k := f["kind"].(type) {
	case string:
		if k == "async-freestanding" {
			f["kind"] = "freestanding"
			return true
		}
	case map[string]any:
		for _, kind := range []string{"method", "static"} {
			if id, ok := k["async-"+kind]; ok {
				f["kind"] = map[string]any{kind: id}
				return true
			}
		}
	}
	return false
}

// TypeAsyncHandle describes an opaque readable end. The handle is an
// instance-local index, independent of the size and alignment of its payload.
type TypeAsyncHandle struct {
	Elem   Type
	Future bool
}

func (h *TypeAsyncHandle) kind() string {
	if h.Future {
		return "Future"
	}
	return "Stream"
}

func (h *TypeAsyncHandle) GoType() string { return "uint32" }

func (h *TypeAsyncHandle) HostTypeExpr() string {
	elem := "nil"
	if h.Elem != nil {
		elem = hostTypeExpr(h.Elem)
	}
	return "host." + h.kind() + "{Elem: " + elem + "}"
}

func lowerAsyncHandle(elem wit.Type, future bool, defs map[*wit.TypeDef]Type) (Type, error) {
	h := &TypeAsyncHandle{Future: future}
	if elem != nil {
		var err error
		h.Elem, err = lowerType(elem, defs)
		if err != nil {
			return nil, err
		}
	}
	return h, nil
}

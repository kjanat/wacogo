package wasi

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/kjanat/wacogo"
	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/internal/core"
	httptypes "github.com/kjanat/wacogo/wasi/http/types"
)

func httpDtor(ctx context.Context, _ *host.ComponentInstance, obj any) error {
	if drop, ok := obj.(host.Drop); ok {
		return drop.Drop(ctx)
	}
	return nil
}

func httpOwn(cc *host.CallContext, h *host.ComponentInstance, name string, obj any) uint32 {
	typ := h.Core().ExportedType(name).(*wacogo.TypeResource)
	return cc.IssueOwnHandle(typ, uint32(h.RegisterResource(obj))).HandleID()
}

func httpLookup[T any](h *host.ComponentInstance, rep uint32) (T, error) {
	obj, _ := h.LookupResource(host.ExternHandle(rep))
	value, ok := obj.(T)
	if !ok {
		return value, fmt.Errorf("wasi:http: invalid resource representation %d", rep)
	}
	return value, nil
}

func httpTake[T any](cc *host.CallContext, h *host.ComponentInstance, name string, slot uint64) (T, core.ResourceHandle, error) {
	typ := h.Core().ExportedType(name).(*wacogo.TypeResource)
	handle, err := cc.LookupOwn(typ, uint32(slot))
	if err != nil {
		var zero T
		return zero, nil, err
	}
	obj, err := httpLookup[T](h, handle.Rep())
	return obj, handle, err
}

func httpBytes(cc *host.CallContext, stack []uint64) ([]byte, error) {
	data, ok := cc.Memory().Read(uint32(stack[0]), uint32(stack[1]))
	if !ok {
		return nil, errors.New("wasi:http: invalid byte range")
	}
	return data, nil
}

func newHTTPFields(_ context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
	stack[0] = uint64(httpOwn(cc, h, "fields", httptypes.NewFieldsFromHeader(nil, false)))
	return nil
}

func appendHTTPField(ctx context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
	f, err := httpLookup[httptypes.Fields](h, uint32(stack[0]))
	if err != nil {
		return err
	}
	name, err := httpBytes(cc, stack[1:])
	if err != nil {
		return err
	}
	value, err := httpBytes(cc, stack[3:])
	if err != nil {
		return err
	}
	r, err := f.Append(ctx, string(name), value)
	if err != nil {
		return err
	}
	// result<_, header-error> includes other(option<string>).
	var data [20]byte
	if failure, ok := r.(httptypes.Result_HeaderErrorErr); ok {
		data[0] = 1
		switch failure.Value.(type) {
		case httptypes.HeaderErrorForbidden:
			data[4] = 1
		case httptypes.HeaderErrorImmutable:
			data[4] = 2
		}
	}
	return writeReturn(ctx, cc, stack, 4, data[:])
}

func copyHTTPFields(ctx context.Context, cc *host.CallContext, h *host.ComponentInstance, stack []uint64) error {
	f, err := httpLookup[httptypes.Fields](h, uint32(stack[0]))
	if err != nil {
		return err
	}
	values, err := f.Entries(ctx)
	if err != nil {
		return err
	}
	if uint64(len(values)) > min(uint64(math.MaxUint32), math.MaxInt)/16 {
		return errors.New("wasi:http: too many fields")
	}
	buf := make([]byte, len(values)*16)
	for i, entry := range values {
		row := buf[i*16:]
		if err := putString(ctx, cc, row, entry.F0); err != nil {
			return err
		}
		p, err := lowerBytes(ctx, cc, 1, entry.F1)
		if err != nil {
			return err
		}
		binary.LittleEndian.PutUint32(row[8:], p)
		binary.LittleEndian.PutUint32(row[12:], uint32(len(entry.F1)))
	}
	ptr, err := lowerBytes(ctx, cc, 4, buf)
	if err != nil {
		return err
	}
	return writePair(ctx, cc, stack, ptr, uint32(len(values)))
}

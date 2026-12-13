package async

import (
	"context"
	"errors"
	"io"
)

// Readable owns a Go-side channel end. Give it a separate handle table so
// the guest cannot reuse its old index after lifting the end into Go.
type Readable struct {
	table  Scheduler
	driver *Scheduler
	id     uint32
	typ    PayloadID
}

func (s *Scheduler) TakeReadable(id uint32, typ PayloadID) (*Readable, error) {
	r := &Readable{driver: s, typ: typ}
	h, err := s.Move(id, &r.table, typ)
	if err != nil {
		return nil, err
	}
	r.id = h
	return r, nil
}

func (r *Readable) Move(dst *Scheduler, typ PayloadID) (uint32, error) {
	if r.id == 0 {
		return 0, io.ErrClosedPipe
	}
	h, err := r.table.Move(r.id, dst, typ)
	if err == nil {
		r.id = 0
	}
	return h, err
}

func (r *Readable) Close() error {
	if r.id == 0 {
		return nil
	}
	err := r.table.Drop(r.id, r.typ, false)
	if err == nil {
		r.id = 0
	}
	return err
}

// Ready reports whether a future can be read without driving the scheduler.
// Host imports can wait for this condition while the guest writes the value.
func (r *Readable) Ready() bool {
	if r.id == 0 {
		return true
	}
	reader := r.table.ends[r.id]
	w := reader.peer
	return reader.done || w == nil || w.buffer != nil ||
		w.host != nil && (w.host.ready || w.host.readValue != nil)
}

// Read consumes one value in its producer's memory before waking that
// producer. The caller must serialize this with all other instance calls.
func (r *Readable) Read(ctx context.Context, lift func(Buffer, uint32) (any, error)) (any, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.id == 0 {
			return nil, io.ErrClosedPipe
		}
		reader := r.table.ends[r.id]
		if reader.done {
			return nil, io.EOF
		}
		w := reader.peer
		if w == nil {
			if err := reader.readErr; err != nil {
				reader.readErr = nil
				return nil, err
			}
			return nil, io.EOF
		}
		if h := w.host; h != nil {
			switch {
			case h.readValue != nil:
				v, err := h.readValue(nil, 0)
				if err == nil && reader.future {
					reader.done = true
				}
				return v, err
			case h.reader != nil:
				var b [1]byte
				op := h.reader.start(1)
				select {
				case <-ctx.Done():
					h.reader.cancelRead()
					return nil, ctx.Err()
				case <-op.done:
				}
				n, err := h.reader.Read(b[:])
				if err != nil {
					// Resolve the completion future now, even if the caller
					// closes immediately after consuming the final byte.
					reader.peer, w.peer = nil, nil
					if completeErr := h.complete(err); completeErr != nil {
						err = errors.Join(err, completeErr)
					}
					if n == 0 {
						return nil, err
					}
					reader.readErr = err
				}
				return b[0], nil
			case h.ready:
				reader.done = true
				return h.payload, nil
			}
		} else if w.buffer != nil {
			if w.buffer.Length == w.progress {
				w.buffer = nil
				w.notify()
				continue
			}
			value, err := lift(*w.buffer, w.progress)
			if err != nil {
				return nil, err
			}
			w.progress++
			reader.done = reader.future
			if w.buffer.Length == w.progress {
				w.buffer = nil
			}
			w.notify()
			return value, nil
		}
		// The initial call may have returned before a callback supplied
		// its first value. Drive that continuation from the host read.
		ran, err := r.driver.advance(w.owner)
		if err != nil {
			return nil, err
		}
		if !ran {
			if err := r.driver.idle(ctx, w.owner); err != nil {
				return nil, err
			}
		}
	}
}

// ValueSource lowers one host value directly into a supplied guest buffer.
// A nil buffer means ownership returned to Go without reading in wasm.
type ValueSource func(dst *Buffer, offset uint32) (any, error)

func (s *Scheduler) FromValues(typ PayloadID, source ValueSource) uint32 {
	r := &streamEnd{future: typ.future, typ: typ}
	r.peer = &streamEnd{write: true, peer: r, future: typ.future, typ: typ, host: &hostStream{readValue: source}}
	return s.register(r)
}

func (e *streamEnd) transferValues(read ValueSource) (bool, error) {
	for e.progress < e.buffer.Length {
		_, err := read(e.buffer, e.progress)
		if errors.Is(err, io.EOF) && !e.future {
			e.peer.peer = nil
			e.peer = nil
			break
		}
		if err != nil {
			return false, err
		}
		e.progress++
	}
	e.buffer = nil
	return true, nil
}

// FromReader creates a byte stream that can also be forwarded to a WASI sink.
func (s *Scheduler) FromReader(reader io.Reader) uint32 {
	r := &streamEnd{typ: TypeID(false, "u8")}
	r.peer = &streamEnd{write: true, typ: r.typ, peer: r, host: &hostStream{reader: newStreamReader(reader)}}
	return s.register(r)
}

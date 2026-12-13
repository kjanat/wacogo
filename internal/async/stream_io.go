package async

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
)

// Workers operate on private byte slices. Only the scheduler can touch a
// guest buffer, emit an event or change the ownership of a stream end.
type streamJob struct {
	done   <-chan struct{}
	finish func() error
	stop   func()
}

func (s *Scheduler) streamsReady() bool {
	for _, job := range s.jobs {
		select {
		case <-job.done:
			return true
		default:
		}
	}
	return false
}

func (s *Scheduler) drainStreams() (bool, error) {
	ran := false
	for i := 0; i < len(s.jobs); {
		job := s.jobs[i]
		select {
		case <-job.done:
			s.jobs = slices.Delete(s.jobs, i, i+1)
			ran = true
			if err := job.finish(); err != nil {
				return true, err
			}
		default:
			i++
		}
	}
	return ran, nil
}

type byteOperation struct {
	done chan struct{}
	data []byte
	err  error
}

// A guest can ask for nearly 256 MiB in a single call. A bounded partial
// transfer permits backpressure and avoids a second guest-sized allocation.
const maxTransfer = 64 << 10

func startBytes(data []byte, work func([]byte) (int, error)) *byteOperation {
	op := &byteOperation{done: make(chan struct{}), data: data}
	go func() {
		defer close(op.done)
		defer func() {
			if v := recover(); v != nil {
				op.data = nil
				op.err = fmt.Errorf("host stream panic: %v", v)
			}
		}()
		n, err := work(data)
		if n < 0 || n > len(data) {
			n, err = 0, errors.New("invalid byte count from host")
		}
		op.data, op.err = data[:n], err
	}()
	return op
}

// Keep one outstanding read per source. Cancelling the guest's buffer
// relinquishes it immediately, but the bytes are still available to the
// next reader, including after a move or a forward.
type streamReader struct {
	src     io.Reader
	ctx     context.Context
	cancel  context.CancelFunc
	commit  func(int)
	pending *byteOperation
}

func newStreamReader(src io.Reader) *streamReader {
	ctx, cancel := context.WithCancel(context.Background())
	r := &streamReader{src: src, ctx: ctx, cancel: cancel}
	// Shared input can keep bytes in its own ring until delivery. A second
	// consumer (including Preview 2 stdin) can then read any abandoned bytes.
	if shared, ok := src.(interface {
		ReadContext(context.Context, []byte) (int, error)
		BeginRead(context.Context) (context.Context, func(int))
	}); ok {
		r.ctx, r.commit = shared.BeginRead(ctx)
		release := r.commit
		r.cancel = func() {
			cancel()
			release(0)
		}
	}
	return r
}

func (r *streamReader) cancelRead() {
	if r.commit != nil {
		r.cancel()
		*r = *newStreamReader(r.src)
	}
}

func (r *streamReader) start(size int) *byteOperation {
	if r.pending == nil {
		read := r.src.Read
		if in, ok := r.src.(interface {
			ReadContext(context.Context, []byte) (int, error)
		}); ok {
			ctx := r.ctx
			read = func(b []byte) (int, error) { return in.ReadContext(ctx, b) }
		}
		r.pending = startBytes(make([]byte, min(size, maxTransfer)), func(buf []byte) (int, error) {
			for range 100 {
				n, err := read(buf)
				if n != 0 || err != nil {
					return n, err
				}
			}
			return 0, io.ErrNoProgress
		})
	}
	return r.pending
}

func (r *streamReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	op := r.start(len(p))
	<-op.done
	n := copy(p, op.data)
	if r.commit != nil {
		r.commit(n)
		r.pending = nil
		return n, op.err
	}
	op.data = op.data[n:]
	if len(op.data) != 0 {
		return n, nil
	}
	r.pending = nil
	return n, op.err
}

func (e *streamEnd) startBytes(h *hostStream, mem []byte) {
	var op *byteOperation
	if e.write {
		w := h.writer
		op = startBytes(slices.Clone(mem[:min(len(mem), maxTransfer)]), func(data []byte) (int, error) {
			n, err := w.Write(data)
			if n != len(data) && err == nil {
				err = io.ErrShortWrite
			}
			return n, err
		})
	} else {
		op = h.reader.start(len(mem))
	}
	e.job = &streamJob{done: op.done, finish: func() error {
		e.job = nil
		n, err := len(op.data), op.err
		if !e.write {
			dst, failure := e.buffer.span(e.progress, e.buffer.Length-e.progress)
			if failure != nil {
				return failure
			}
			n, err = h.reader.Read(dst)
		}
		e.progress += uint32(n)
		e.buffer = nil
		if err != nil {
			e.peer.peer = nil
			e.peer = nil
			if failure := h.complete(err); failure != nil {
				return failure
			}
		}
		e.notify()
		return nil
	}}
	e.owner.jobs = append(e.owner.jobs, e.job)
}

func (s *Scheduler) relayHostStream(dst, src *hostStream) error {
	if dst.writer == nil || src.reader == nil {
		dst.releaseSink()
		return errors.New("direct forwarding requires host byte streams")
	}
	if src.completion != nil {
		src.completion.owner = s
	}
	w, r := dst.writer, src.reader
	op := startBytes(nil, func([]byte) (int, error) {
		_, err := io.Copy(w, r)
		return 0, err
	})
	s.jobs = append(s.jobs, &streamJob{
		done:   op.done,
		finish: func() error { return errors.Join(dst.complete(op.err), src.complete(op.err)) },
		stop: func() {
			// An HTTP response body owns its request cancellation. An output
			// writer may still be in use, so it must not be closed concurrently.
			dst.releaseSink()
			_ = src.complete(io.ErrClosedPipe)
			if dst.closer != nil {
				closer := dst.closer
				go func() { <-op.done; _ = closer.Close() }()
			}
		},
	})
	return nil
}

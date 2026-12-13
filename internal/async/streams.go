package async

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/kjanat/wazero/api"
)

// Type indices in the component binary are local to the type section. Use
// structural names here so an end keeps its type when moved to a new instance.
type PayloadID struct {
	future  bool
	element string
}

func TypeID(future bool, element string) PayloadID {
	return PayloadID{future: future, element: element}
}

const (
	copyBlocked   uint32 = 0xffffffff
	copyDropped   uint32 = 1
	copyCancelled uint32 = 2
)

// Buffer describes a canonical ABI buffer in the issuing instance. Hold an
// address, not a slice: pending copies can outlive a memory.grow.
type Buffer struct {
	Memory                   api.Memory
	Ptr, Length, Size, Align uint32
	NonNumeric               bool
	// Cross-component compound values must cross the canonical ABI;
	// pointers and handles in one memory cannot be copied to another.
	Side     any
	Context  context.Context
	Transfer func(dst Buffer, srcOffset, dstOffset, n uint32) error
}

func (b Buffer) span(offset, n uint32) ([]byte, error) {
	if b.Length >= 1<<28 || offset > b.Length || n > b.Length-offset {
		return nil, errors.New("invalid stream buffer length")
	}
	if b.Size == 0 {
		return nil, nil // No element, so even an arbitrary pointer is valid.
	}
	if b.Align != 0 && b.Ptr%b.Align != 0 {
		return nil, errors.New("buffer pointer not aligned")
	}
	const bounds = "buffer pointer out of bounds of memory"
	start := uint64(b.Ptr) + uint64(offset)*uint64(b.Size)
	size := uint64(n) * uint64(b.Size)
	if b.Memory == nil || start >= 1<<32 || size >= 1<<32 || start+size > 1<<32 {
		return nil, errors.New(bounds)
	}
	mem, ok := b.Memory.Read(uint32(start), uint32(size))
	if !ok {
		return nil, errors.New(bounds)
	}
	return mem, nil
}

// Streams is embedded in an instance scheduler. Only the scheduler driving
// guest execution accesses ends, including ends moved across instances.
type Streams struct {
	ends map[uint32]*streamEnd
	// Host sinks consume their readable handles, but are still pending
	// reads. Keep the end so forwarding can change the writer underneath it.
	sinks map[*hostStream]*streamEnd
	jobs  []*streamJob
}

type streamEnd struct {
	owner         *Scheduler
	peer          *streamEnd
	id            uint32
	typ           PayloadID
	write, future bool
	busy, done    bool
	buffer        *Buffer
	progress      uint32
	host          *hostStream
	job           *streamJob
	readErr       error // host error to report after delivering the last byte to Go
}

func (s *Scheduler) register(e *streamEnd) uint32 {
	if s.ends == nil {
		s.ends = make(map[uint32]*streamEnd)
	}
	e.owner, e.id = s, s.allocate()
	s.ends[e.id] = e
	return e.id
}

func (e *streamEnd) remove() {
	delete(e.owner.ends, e.id)
	e.owner.release(e.id)
	e.id, e.owner = 0, nil
}

func (s *Scheduler) New(future bool, typeIndex PayloadID) (uint64, error) {
	if typeIndex.future != future {
		return 0, errors.New("mismatched stream or future type")
	}
	r := &streamEnd{future: future, typ: typeIndex}
	w := &streamEnd{future: future, typ: typeIndex, write: true, peer: r}
	r.peer = w
	ri := s.register(r)
	wi := s.register(w)
	return uint64(ri) | uint64(wi)<<32, nil
}

func (s *Scheduler) CheckStream(handle uint32, typeIndex PayloadID, future, async bool) error {
	e := s.ends[handle]
	if e == nil || e.typ != typeIndex || e.future != future {
		return s.handleError(handle)
	}
	if !async && s.joined(handle) {
		return errors.New("waitable cannot be used synchronously while added to a waitable set")
	}
	return nil
}

func (s *Scheduler) end(handle uint32, typeIndex PayloadID, write bool) (*streamEnd, error) {
	e := s.ends[handle]
	if e == nil || e.typ != typeIndex || e.write != write {
		return nil, s.handleError(handle)
	}
	return e, nil
}

func (s *Scheduler) handleError(id uint32) error {
	if s.slots[id] == nil && s.sets[id] == nil {
		return fmt.Errorf("unknown handle index %d", id)
	}
	return fmt.Errorf("handle index %d used with the wrong type", id)
}

func (e *streamEnd) kind() string {
	if e.future {
		return "future"
	}
	return "stream"
}

func (e *streamEnd) idle(op string) error {
	kind := e.kind()
	switch {
	case e.busy:
		if op == "read from" || op == "write to" {
			return errors.New("cannot have concurrent operations active on a future/stream")
		}
		return fmt.Errorf("cannot %s busy %s", op, kind)
	case e.done:
		if e.future {
			if e.write {
				return fmt.Errorf("cannot %s future after previous write succeeded or readable end dropped", op)
			}
			return fmt.Errorf("cannot %s future after previous read succeeded", op)
		}
		peer := "writable"
		if e.write {
			peer = "readable"
		}
		return fmt.Errorf("cannot %s stream after being notified that the %s end dropped", op, peer)
	case (op == "forward" || op == "lift") && e.owner.joined(e.id):
		return fmt.Errorf("cannot %s %s while it's in a waitable set", op, kind)
	}
	return nil
}

func (e *streamEnd) eventCode() uint32 {
	if e.future {
		if e.write {
			return EventFutureWrite
		}
		return EventFutureRead
	}
	if e.write {
		return EventStreamWrite
	}
	return EventStreamRead
}

// A future that transferred its value is complete even if the other end
// disappeared before delivery. A stream instead reports both progress and
// the peer drop in a single event.
func (e *streamEnd) result(cancel bool) uint32 {
	if e.future && e.progress == 1 {
		return 0
	}
	var result uint32
	if e.peer == nil {
		result = copyDropped
	} else if cancel {
		result = copyCancelled
	}
	if !e.future {
		result |= e.progress << 4
	}
	return result
}

func (e *streamEnd) notify() {
	e.owner.emit(e.id, e.eventCode(), e.result(false))
}

func (s *Scheduler) consumeStream(handle uint32) {
	if e := s.ends[handle]; e != nil {
		e.done = e.peer == nil || (e.future && e.progress == 1)
		if e.done && e.peer != nil && e.peer.host != nil {
			// The one-shot host payload is no longer needed, even if a
			// guest keeps its completed future handle indefinitely.
			e.peer.peer = nil
			e.peer = nil
		}
		e.busy = false
		e.progress = 0
		e.buffer = nil
	}
}

func (e *streamEnd) finish(cancel bool) uint32 {
	result := e.result(cancel)
	e.owner.clear(e.id)
	e.owner.consumeStream(e.id)
	return result
}

// rendezvous copies the smaller available span. A larger pending peer
// buffer stays available for further rendezvous until its event is polled.
func rendezvous(r, w *streamEnd) error {
	if r.owner == w.owner && (r.buffer.NonNumeric || w.buffer.NonNumeric) {
		return errors.New("cannot read from and write to intra-component future/stream with non-numeric payload")
	}
	if r.buffer.Size != w.buffer.Size {
		return errors.New("incompatible stream element sizes")
	}
	read := r.buffer.Length - r.progress
	write := w.buffer.Length - w.progress
	switch {
	case write == 0:
		// If both buffers have zero length, only the writer completes.
		w.buffer = nil
		w.notify()
	case read == 0:
		r.buffer = nil
		r.notify()
	default:
		n := min(read, write)
		if r.buffer.NonNumeric || w.buffer.NonNumeric {
			if w.buffer.Transfer == nil {
				return errors.New("cross-component non-numeric stream transfer requires a value adapter")
			}
			if err := w.buffer.Transfer(*r.buffer, w.progress, r.progress, n); err != nil {
				return err
			}
		} else {
			src, err := w.buffer.span(w.progress, n)
			if err != nil {
				return err
			}
			dst, err := r.buffer.span(r.progress, n)
			if err != nil {
				return err
			}
			copy(dst, src)
		}
		r.progress += n
		w.progress += n
		if read == n {
			r.buffer = nil
		}
		if write == n {
			w.buffer = nil
		}
		r.notify()
		w.notify()
	}
	return nil
}

func (s *Scheduler) Transfer(handle uint32, typeIndex PayloadID, write bool, payload Buffer) (uint32, error) {
	e, err := s.end(handle, typeIndex, write)
	if err != nil {
		return 0, err
	}
	op := "read from"
	if write {
		op = "write to"
	}
	if err := e.idle(op); err != nil {
		return 0, err
	}
	if e.future {
		payload.Length = 1
	}
	if _, err := payload.span(0, payload.Length); err != nil {
		return 0, err
	}
	if e.peer == nil {
		return e.finish(false), nil
	}
	e.busy = true
	e.buffer = &payload
	peer := e.peer
	if peer.host != nil {
		return e.copyHost()
	}
	if peer.buffer == nil {
		return copyBlocked, nil
	}
	r, w := e, peer
	if write {
		r, w = w, r
	}
	if err := rendezvous(r, w); err != nil {
		e.busy = false
		e.buffer = nil
		return 0, err
	}
	if e.progress == 0 && e.buffer != nil {
		return copyBlocked, nil
	}
	return e.finish(false), nil
}

func (s *Scheduler) Cancel(handle uint32, typeIndex PayloadID, write bool) (uint32, error) {
	e, err := s.end(handle, typeIndex, write)
	if err != nil {
		return 0, err
	}
	if !e.busy || s.slots[handle].waiting {
		return 0, errors.New("cannot cancel a stream or future without a pending operation")
	}
	if e.job != nil {
		// A submitted write may already have reached the sink. Its actual
		// progress must be observed before the guest can reuse the end.
		if write {
			return copyBlocked, nil
		}
		s.jobs = slices.DeleteFunc(s.jobs, func(job *streamJob) bool { return e.job == job })
		e.job = nil
		e.peer.host.reader.cancelRead()
	}
	return e.finish(true), nil
}

func (s *Scheduler) Drop(handle uint32, typeIndex PayloadID, write bool) error {
	e, err := s.end(handle, typeIndex, write)
	if err != nil {
		return err
	}
	if e.busy {
		if !write {
			return fmt.Errorf("cannot remove busy %s", e.kind())
		}
		return fmt.Errorf("cannot drop busy %s", e.kind())
	}
	if write && e.future && !e.done {
		return errors.New("cannot drop future write end without first writing a value")
	}
	e.remove()
	return e.detach()
}

// Discard local pending buffers before detaching peers. An end owned by
// another live instance must still see its peer disappear.
func (s *Scheduler) closeStreams() {
	for h := range s.sinks {
		h.releaseSink()
	}
	for _, job := range s.jobs {
		if job.stop != nil {
			job.stop()
		}
	}
	s.jobs = nil
	for _, e := range s.ends {
		e.buffer = nil
		e.done = true
	}
	for _, e := range s.ends {
		e.remove()
		_ = e.detach()
	}
}

func (e *streamEnd) detach() error {
	peer := e.peer
	if peer == nil {
		return nil
	}
	e.peer, peer.peer = nil, nil
	if peer.host != nil {
		return peer.host.complete(nil)
	}
	if !peer.done {
		peer.notify()
	}
	return nil
}

// CheckLift validates a readable end leaving its instance for the host.
func (s *Scheduler) CheckLift(handle uint32, typ PayloadID) error {
	e, err := s.end(handle, typ, false)
	if err != nil {
		return err
	}
	return e.idle("lift")
}

// Move changes the owner and reindexes pending idle-drop notifications.
func (s *Scheduler) Move(readable uint32, dst *Scheduler, typeIndex PayloadID) (uint32, error) {
	e, err := s.end(readable, typeIndex, false)
	if err != nil {
		return 0, err
	}
	if err := e.idle("lift"); err != nil {
		return 0, err
	}
	if dst == nil {
		return 0, errors.New("missing stream destination")
	}
	e.remove()
	id := dst.register(e)
	if e.peer == nil {
		e.notify()
	}
	return id, nil
}

func (s *Scheduler) Forward(ri, wi uint32, typeIndex PayloadID) error {
	r, err := s.end(ri, typeIndex, false)
	if err != nil {
		return err
	}
	if err := r.idle("forward"); err != nil {
		return err
	}
	if ri == wi {
		return fmt.Errorf("unknown handle index %d", wi)
	}
	w, err := s.end(wi, typeIndex, true)
	if err != nil {
		return err
	}
	if err := w.idle("forward"); err != nil {
		return err
	}
	src, dst := r.peer, w.peer

	r.remove()
	w.remove()
	if src == w {
		r.peer, w.peer = nil, nil
		return nil
	}
	if src == nil || dst == nil {
		return errors.Join(r.detach(), w.detach())
	}
	r.peer, w.peer = nil, nil
	src.peer, dst.peer = dst, src
	if src.host != nil && dst.host != nil {
		// The relay now runs here, even if the sink belongs to another
		// instance. Keep the sink linked to the job until it completes.
		src.owner = s
		return s.relayHostStream(dst.host, src.host)
	}
	if dst.buffer != nil && src.buffer != nil {
		return rendezvous(dst, src)
	}
	if src.host != nil && dst.buffer != nil {
		return dst.notifyHost()
	}
	if dst.host != nil && src.buffer != nil {
		return src.notifyHost()
	}
	return nil
}

// Host-backed byte streams transfer only when the guest supplies a buffer.
// The associated completion future may be read before or after the last byte.
type hostStream struct {
	readValue  ValueSource
	reader     *streamReader
	closer     io.Closer
	http       bool
	writer     io.Writer
	sinkOwner  *Scheduler
	completion *streamEnd
	ready      bool
	payload    []byte
}

func (s *Scheduler) hostFuture(typ PayloadID) *streamEnd {
	r := &streamEnd{future: true, typ: typ}
	w := &streamEnd{future: true, typ: typ, write: true, peer: r, host: &hostStream{}}
	r.peer = w
	s.register(r)
	return r
}

// NewFuture creates a ready future holding a fixed-width canonical value.
// The host supplies the exact inline representation, without guest pointers.
func (s *Scheduler) NewFuture(typeIndex PayloadID, payload []byte) (uint32, error) {
	if !typeIndex.future {
		return 0, errors.New("expected future type")
	}
	r := s.hostFuture(typeIndex)
	r.peer.host.payload = append([]byte(nil), payload...)
	r.peer.host.ready = true
	return r.id, nil
}

func (h *hostStream) releaseSink() {
	if h.sinkOwner != nil {
		delete(h.sinkOwner.sinks, h)
		h.sinkOwner = nil
	}
}

func (h *hostStream) complete(err error) error {
	h.releaseSink()
	// EOF is normal for readers; any writer error fails the transfer.
	if h.reader != nil {
		h.reader.cancel()
		if errors.Is(err, io.EOF) {
			err = nil
		}
	}
	if h.closer != nil {
		closer := h.closer
		h.closer = nil
		if upload, ok := closer.(transmissionWriter); ok && h.writer != nil {
			if err != nil {
				return upload.CloseWithError(err)
			}
			return upload.Close()
		}
		if closeErr := closer.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}
	writer := h.completion
	h.completion = nil
	if writer == nil || writer.peer == nil {
		return nil
	}
	status := byte(0)
	if err != nil {
		status = 1
	}
	// WASI 0.3 stdio: result<_,enum<io,illegal-byte-sequence,pipe>>, where io is case 0.
	payload := []byte{status, 0}
	if h.http {
		// HTTP error-code is an 8-aligned variant. Its 32-byte payload
		// follows the result tag, including for successful empty trailers.
		payload = make([]byte, 40)
		if status != 0 {
			payload[0] = 1
			payload[8] = 25
		}
	}
	return resolveFuture(writer, payload)
}

func resolveFuture(writer *streamEnd, payload []byte) error {
	writer.owner = nil
	f := writer.peer
	if f == nil {
		return nil
	}
	if writer.host.ready {
		return errors.New("future already resolved")
	}
	writer.host.payload = payload
	writer.host.ready = true
	if f.buffer != nil {
		return f.notifyHost()
	}
	return nil
}

// ReadViaStream implements the pair returned by wasi:cli/stdin.read-via-stream.
func (s *Scheduler) ReadViaStream(reader io.Reader) (readable, future uint32, err error) {
	return s.input(reader, nil, TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>"))
}

// ReadHTTPBody closes the supplied body when it reaches EOF or is dropped.
func (s *Scheduler) ReadHTTPBody(reader io.ReadCloser, futureType PayloadID) (uint32, uint32, error) {
	return s.input(reader, reader, futureType)
}

func (s *Scheduler) input(reader io.Reader, closer io.Closer, typ PayloadID) (uint32, uint32, error) {
	if reader == nil || !typ.future {
		return 0, 0, errors.New("missing stream reader")
	}
	r := &streamEnd{typ: TypeID(false, "u8")}
	s.register(r)
	f := s.hostFuture(typ)
	r.peer = &streamEnd{peer: r, write: true, typ: r.typ, host: &hostStream{reader: newStreamReader(reader), closer: closer, http: closer != nil, completion: f.peer}}
	return r.id, f.id, nil
}

// WriteViaStream moves a readable byte stream to a WASI output sink. The
// writer can already have an operation in flight when the host receives it.
func (s *Scheduler) WriteViaStream(readable uint32, writer io.Writer) (uint32, error) {
	return s.output(readable, writer, TypeID(true, "result<_,enum<io,illegal-byte-sequence,pipe>>"), false)
}

// A staged HTTP upload completes its transmission future when the request
// is sent or abandoned. Closing the stream only finishes staging the body.
// The resolver must be called on the scheduler, never from an I/O worker.
type transmissionWriter interface {
	io.WriteCloser
	CloseWithError(error) error
	SetTransmission(func(payload []byte) error)
}

func (s *Scheduler) WriteHTTPBody(readable uint32, writer io.Writer, futureType PayloadID) (uint32, error) {
	return s.output(readable, writer, futureType, true)
}

func (s *Scheduler) output(readable uint32, writer io.Writer, typ PayloadID, http bool) (uint32, error) {
	upload, staged := writer.(transmissionWriter)
	staged = http && staged
	if writer == nil || !typ.future {
		return 0, errors.New("invalid output stream")
	}
	var r *streamEnd
	var err error
	if staged && readable == 0 {
		// A request without a body still has a transmission result.
		r = &streamEnd{}
	} else {
		r, err = s.end(readable, TypeID(false, "u8"), false)
		if err != nil {
			return 0, err
		}
		if r.future || r.busy || r.done || s.joined(readable) {
			return 0, errors.New("invalid output stream")
		}
		r.remove()
	}
	f := s.hostFuture(typ)
	// The completion may itself move to a third instance or to Go.
	// Its writer is driven by the scheduler that took the stream.
	f.peer.owner = s
	r.host = &hostStream{writer: writer, http: http, completion: f.peer}
	if http {
		r.host.closer, _ = writer.(io.Closer)
	}
	if staged {
		end, sink := f.peer, r.host
		r.host.completion = nil
		upload.SetTransmission(func(payload []byte) error {
			// A request may be dropped or aborted before the body closes.
			sink.releaseSink()
			return resolveFuture(end, payload)
		})
	}
	switch {
	case r.peer == nil:
		err = r.host.complete(nil)
	case r.peer.host != nil:
		err = s.relayHostStream(r.host, r.peer.host)
	default:
		if s.sinks == nil {
			s.sinks = make(map[*hostStream]*streamEnd)
		}
		r.host.sinkOwner = s
		s.sinks[r.host] = r
		if r.peer.buffer != nil {
			err = r.peer.notifyHost()
			if err != nil {
				r.host.releaseSink()
			}
		}
	}
	return f.id, err
}

func (e *streamEnd) notifyHost() error {
	ready, err := e.transferHost()
	if err == nil && ready {
		e.notify()
	}
	return err
}

func (e *streamEnd) copyHost() (uint32, error) {
	ready, err := e.transferHost()
	if err != nil {
		e.buffer = nil
		e.busy = false
		return 0, err
	}
	if !ready {
		return copyBlocked, nil
	}
	return e.finish(false), nil
}

func (e *streamEnd) transferHost() (bool, error) {
	h := e.peer.host
	if h.readValue != nil {
		return e.transferValues(h.readValue)
	}
	if e.future && !h.ready {
		return false, nil
	}
	mem, err := e.buffer.span(e.progress, e.buffer.Length-e.progress)
	if err != nil {
		return false, err
	}
	if e.future {
		if len(mem) != len(h.payload) {
			return false, errors.New("future value size mismatch")
		}
		copy(mem, h.payload)
		e.progress = 1
		e.buffer = nil
		return true, nil
	}
	if e.buffer.Size != 1 {
		return false, errors.New("host stream requires bytes")
	}
	if len(mem) == 0 {
		e.buffer = nil
		return true, nil
	}
	// The HTTP request sink is a bounded in-memory upload owned by
	// the scheduler. No worker may mutate it during request construction.
	if e.write && h.http {
		n, err := h.writer.Write(mem)
		if n < 0 || n > len(mem) {
			return false, errors.New("invalid byte count from host")
		}
		if n != len(mem) && err == nil {
			err = io.ErrShortWrite
		}
		e.progress += uint32(n)
		e.buffer = nil
		if err != nil {
			e.peer.peer = nil
			e.peer = nil
			return true, h.complete(err)
		}
		return true, nil
	}
	e.startBytes(h, mem)
	return false, nil
}

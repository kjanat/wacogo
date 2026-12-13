package streams

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"

	"github.com/kjanat/wacogo/host"
	"github.com/kjanat/wacogo/wasi/io/poll"
	"github.com/kjanat/wacogo/wasi/io/wioerror"
)

const defaultIOReaderBufferSize = 4 * 1024

// IOReaderInputStreamOption configures an IOReaderInputStream.
type IOReaderInputStreamOption interface {
	applyToReader(*ioReaderConfig)
}

type ioReaderConfig struct {
	bufferSize int
}

func (o BufferSizeOption) applyToReader(c *ioReaderConfig) { c.bufferSize = o.n }

// IOReaderInputStream adapts an io.Reader to the wasi:io/streams
// input-stream resource. A background pumper goroutine reads bytes
// from the underlying reader into a ring buffer. Consumers share one read
// cursor even when Preview 2 and Preview 3 read concurrently. Non-blocking
// reads return promptly. EOF closes the stream cleanly;
// non-EOF errors are reported once as last-operation-failed and
// subsequent calls return closed.
//
// If the underlying reader implements io.Closer, Drop invokes Close.
// An *os.File, *io.PipeReader or net.Conn is closed before Drop waits
// for the pumper. Close cannot interrupt every kernel read. Readers that
// implement ReadContext(context.Context, []byte) (int, error) can observe
// shutdown directly. Other closers are closed after the pumper stops.
//
// Construct with NewIOReaderInputStream and wrap the result in
// NewInputStreamHandle (or NewInputStreamHandleIn) before passing it
// across a component boundary.
type IOReaderInputStream struct {
	r         io.Reader
	errorInst *host.ComponentInstance
	pollInst  *host.ComponentInstance

	buf    []byte
	bufCap uint64

	head atomic.Uint64 // consumer writes; pumper reads
	tail atomic.Uint64 // pumper writes; consumer reads

	closed  atomic.Bool // EOF, error, or drop
	stopReq atomic.Bool // Drop sets; pumper observes

	wake            chan struct{} // consumer → pumper doorbell (cap 1)
	activePollables atomic.Int64
	subscriptions   subscriptionSet
	lastErr         atomic.Pointer[error]

	consumerMu sync.Mutex
	reserved   *readReservation // only the owner may advance the cursor
	pumperWG   sync.WaitGroup
	cancel     context.CancelFunc
}

// NewIOReaderInputStream returns an input stream that reads from r.
// errorInst is the wasi:io/error component instance whose error
// resource type is referenced by stream-error::last-operation-failed;
// it is used to construct the error handle when the underlying reader
// fails. pollInst is the wasi:io/poll component instance whose
// pollable resource type is returned from Subscribe.
func NewIOReaderInputStream(errorInst, pollInst *host.ComponentInstance, r io.Reader, opts ...IOReaderInputStreamOption) *IOReaderInputStream {
	cfg := ioReaderConfig{bufferSize: defaultIOReaderBufferSize}
	for _, opt := range opts {
		opt.applyToReader(&cfg)
	}
	if cfg.bufferSize <= 0 {
		cfg.bufferSize = defaultIOReaderBufferSize
	}
	s := &IOReaderInputStream{
		r:         r,
		errorInst: errorInst,
		pollInst:  pollInst,
		buf:       make([]byte, cfg.bufferSize),
		bufCap:    uint64(cfg.bufferSize),
		wake:      make(chan struct{}, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.pumperWG.Go(func() { s.pump(ctx) })
	return s
}

// Drop stops the pumper, invalidates every pollable derived from the
// stream, and, if the underlying reader is an io.Closer, closes it.
// Bytes still in the buffer are discarded. Per spec, every derived
// pollable must be dropped first; calling Drop while any remain
// returns an error and leaves the stream untouched. Use DestroyOrphan
// for orphan-time cleanup that bypasses this check.
func (s *IOReaderInputStream) Drop(_ context.Context) error {
	if s.activePollables.Load() > 0 {
		return fmt.Errorf("wasi:io/streams: dropping input stream with active pollables")
	}
	return s.destroy()
}

// DestroyOrphan tears down the stream regardless of any outstanding
// pollables. Invoked from instance close drain when the guest never
// followed the drop protocol.
func (s *IOReaderInputStream) DestroyOrphan(_ context.Context) error {
	return s.destroy()
}

func (s *IOReaderInputStream) destroy() error {
	if !s.stopReq.CompareAndSwap(false, true) {
		return nil
	}
	s.closed.Store(true)
	s.cancel()
	s.signal(s.wake)
	s.subscriptions.notify()
	return closeUnderlyingAndWaitForWorker(s.r, &s.pumperWG)
}

func (s *IOReaderInputStream) signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// pump fills the ring buffer from the underlying reader until the
// stream is dropped, EOF arrives, or a non-EOF error is observed.
func (s *IOReaderInputStream) pump(ctx context.Context) {
	read := s.r.Read
	if r, ok := s.r.(interface {
		ReadContext(context.Context, []byte) (int, error)
	}); ok {
		read = func(buf []byte) (int, error) { return r.ReadContext(ctx, buf) }
	} else if f, ok := s.r.(*os.File); ok {
		read = func(buf []byte) (int, error) { return readFile(ctx, f, buf) }
	}
	for {
		if s.stopReq.Load() {
			return
		}
		head := s.head.Load()
		tail := s.tail.Load()
		used := tail - head
		free := s.bufCap - used
		if free == 0 {
			<-s.wake
			continue
		}
		startIdx := tail % s.bufCap
		n := free
		if startIdx+n > s.bufCap {
			n = s.bufCap - startIdx
		}
		chunk := s.buf[startIdx : startIdx+n]
		rn, err := read(chunk)
		if s.stopReq.Load() {
			return
		}
		if rn > 0 {
			s.tail.Store(tail + uint64(rn))
			s.subscriptions.notify()
		}
		if errors.Is(err, io.EOF) {
			s.closed.Store(true)
			s.subscriptions.notify()
			return
		}
		if err != nil {
			s.failWith(err)
			return
		}
	}
}

func (s *IOReaderInputStream) failWith(err error) {
	s.lastErr.Store(&err)
	s.closed.Store(true)
	s.subscriptions.notify()
}

// takeStreamError returns the StreamError to report to the caller.
// The captured underlying-reader error is consumed once and reported
// as last-operation-failed; subsequent calls observe a plain Closed.
func (s *IOReaderInputStream) takeStreamError() StreamError {
	if errp := s.lastErr.Swap(nil); errp != nil {
		return StreamErrorLastOperationFailed{
			Value: wioerror.NewErrorResourceHandleIn(s.errorInst, streamFailure{*errp}),
		}
	}
	return StreamErrorClosed{}
}

func (s *IOReaderInputStream) availableNow() uint64 {
	head := s.head.Load()
	return s.tail.Load() - head
}

// readyForRead reports whether a non-blocking read would return data
// or report a stream error. A reservation must be settled before a
// competing consumer can observe the remaining bytes or EOF.
func (s *IOReaderInputStream) readyForRead() bool {
	s.consumerMu.Lock()
	defer s.consumerMu.Unlock()
	return s.stopReq.Load() || s.reserved == nil && (s.closed.Load() || s.availableNow() > 0)
}

// peek copies bytes without releasing them to the pumper for reuse.
func (s *IOReaderInputStream) peek(out []byte) {
	head := s.head.Load()
	n := uint64(len(out))
	startIdx := head % s.bufCap
	if startIdx+n <= s.bufCap {
		copy(out, s.buf[startIdx:startIdx+n])
	} else {
		first := s.bufCap - startIdx
		copy(out[:first], s.buf[startIdx:])
		copy(out[first:], s.buf[:n-first])
	}
}

func (s *IOReaderInputStream) copyInto(out []byte) {
	s.peek(out)
	s.dropOut(uint64(len(out)))
}

// dropOut advances head by n without copying — used by Skip.
func (s *IOReaderInputStream) dropOut(n uint64) {
	s.head.Store(s.head.Load() + n)
}

// lockReadable serializes consumers without holding the lock while waiting
// for input. A competing consumer may drain the buffer before a waiter runs,
// so recheck readiness on every wakeup. A successful return holds consumerMu.
func (s *IOReaderInputStream) lockReadable(ctx context.Context, wait bool) (n uint64, closed bool, err error) {
	for {
		s.consumerMu.Lock()
		if s.stopReq.Load() {
			return 0, true, nil
		}
		if s.reserved == nil {
			closed = s.closed.Load()
			n = s.availableNow()
		}
		if !wait || n > 0 || closed {
			return n, closed, nil
		}
		s.consumerMu.Unlock()
		ready := s.subscriptions.subscribe(s.readyForRead)
		select {
		case <-ctx.Done():
			s.subscriptions.unsubscribe(ready)
			return 0, false, ctx.Err()
		case <-ready:
		}
	}
}

type readReservationKey struct{}

type readReservation struct {
	stream *IOReaderInputStream
	n      uint64
}

// BeginRead returns a context for asynchronous ReadContext calls and a
// callback that advances the shared cursor by the number of bytes delivered.
// The caller must finish each successful read before starting another and
// cancel the parent context before abandoning an in-flight read.
func (s *IOReaderInputStream) BeginRead(ctx context.Context) (context.Context, func(int)) {
	r := &readReservation{stream: s}
	return context.WithValue(ctx, readReservationKey{}, r), func(n int) {
		s.consumerMu.Lock()
		if s.reserved != r {
			s.consumerMu.Unlock()
			return
		}
		s.reserved = nil
		if n > 0 {
			s.dropOut(min(uint64(n), r.n))
			s.signal(s.wake)
		}
		// Readiness checks take consumerMu while subscriptionSet holds its
		// own lock. Release consumerMu before waking the other readers.
		s.consumerMu.Unlock()
		s.subscriptions.notify()
	}
}

// ReadContext reads bytes for a host-side consumer without allocating any
// Preview 2 resource handles. It shares the cursor with Read and Skip.
func (s *IOReaderInputStream) ReadContext(ctx context.Context, p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n, _, err := s.lockReadable(ctx, true)
	if err != nil {
		return 0, err
	}
	defer s.consumerMu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if n == 0 {
		if failure := s.lastErr.Swap(nil); failure != nil {
			return 0, *failure
		}
		return 0, io.EOF
	}
	n = min(n, uint64(len(p)))
	if r, ok := ctx.Value(readReservationKey{}).(*readReservation); ok && r.stream == s {
		r.n = n
		s.reserved = r
		s.peek(p[:n])
		return int(n), nil
	}
	s.copyInto(p[:n])
	s.signal(s.wake)
	return int(n), nil
}

func (s *IOReaderInputStream) Read(ctx context.Context, n uint64) (ResultListU8StreamError, error) {
	return s.read(ctx, n, false)
}

func (s *IOReaderInputStream) BlockingRead(ctx context.Context, n uint64) (ResultListU8StreamError, error) {
	return s.read(ctx, n, n > 0)
}

func (s *IOReaderInputStream) read(ctx context.Context, n uint64, wait bool) (ResultListU8StreamError, error) {
	avail, closed, err := s.lockReadable(ctx, wait)
	if err != nil {
		return nil, err
	}
	defer s.consumerMu.Unlock()
	if avail == 0 {
		if closed {
			return ResultListU8StreamErrorErr{Value: s.takeStreamError()}, nil
		}
		return ResultListU8StreamErrorOk{Value: nil}, nil
	}
	out := make([]byte, min(n, avail))
	s.copyInto(out)
	s.signal(s.wake)
	return ResultListU8StreamErrorOk{Value: out}, nil
}

func (s *IOReaderInputStream) Skip(ctx context.Context, n uint64) (ResultU64StreamError, error) {
	return s.skip(ctx, n, false)
}

func (s *IOReaderInputStream) BlockingSkip(ctx context.Context, n uint64) (ResultU64StreamError, error) {
	return s.skip(ctx, n, n > 0)
}

func (s *IOReaderInputStream) skip(ctx context.Context, n uint64, wait bool) (ResultU64StreamError, error) {
	avail, closed, err := s.lockReadable(ctx, wait)
	if err != nil {
		return nil, err
	}
	defer s.consumerMu.Unlock()
	if avail == 0 {
		if closed {
			return ResultU64StreamErrorErr{Value: s.takeStreamError()}, nil
		}
		return ResultU64StreamErrorOk{Value: 0}, nil
	}
	n = min(n, avail)
	s.dropOut(n)
	s.signal(s.wake)
	return ResultU64StreamErrorOk{Value: n}, nil
}

// View gives a stdin handle its own pollable lifetime and shares the cursor.
// Dropping a view never closes the underlying reader.
func (s *IOReaderInputStream) View() InputStream { return &inputView{InputStream: s, source: s} }

type inputView struct {
	InputStream
	source   *IOReaderInputStream
	children atomic.Int64
}

func (v *inputView) Subscribe(context.Context) (*poll.PollableHandle, error) {
	v.children.Add(1)
	return v.source.subscribe(&v.children), nil
}

// The world owns the reader and tears down pollables separately.
func (*inputView) DestroyOrphan(context.Context) error { return nil }

func (v *inputView) Drop(context.Context) error {
	if v.children.Load() != 0 {
		return errors.New("wasi:io/streams: dropping stdin handle with active pollables")
	}
	return nil
}

// Subscribe returns a fresh pollable that resolves when the stream
// has at least one byte available or has been closed. Each call
// returns an independent pollable. The stream tracks every pollable
// it hands out and invalidates them on Drop.
func (s *IOReaderInputStream) Subscribe(_ context.Context) (*poll.PollableHandle, error) {
	return s.subscribe(nil), nil
}

func (s *IOReaderInputStream) subscribe(parent *atomic.Int64) *poll.PollableHandle {
	s.activePollables.Add(1)
	return poll.NewPollableHandleIn(s.pollInst, &inputPollable{stream: s, parent: parent})
}

// inputPollable backs each pollable handed out by Subscribe. It holds
// only a back-reference to the stream and a sticky dropped flag; all
// blocking is done against the stream's cond.
type inputPollable struct {
	stream  *IOReaderInputStream
	parent  *atomic.Int64
	dropped bool
}

func (p *inputPollable) Done() <-chan struct{} {
	return p.stream.subscriptions.subscribe(p.stream.readyForRead)
}

func (p *inputPollable) Ready(_ context.Context) (bool, error) {
	if p.dropped {
		return false, fmt.Errorf("wasi:io/streams: pollable dropped")
	}
	return p.stream.readyForRead(), nil
}

func (p *inputPollable) Block(_ context.Context) error {
	if p.dropped {
		return fmt.Errorf("wasi:io/streams: pollable dropped")
	}
	if p.stream.readyForRead() {
		return nil
	}
	<-p.stream.subscriptions.subscribe(p.stream.readyForRead)
	return nil
}

// Drop is invoked by the poll resource destructor when the wasm side
// drops the handle.
func (p *inputPollable) Drop(_ context.Context) error {
	if p.dropped {
		return nil
	}
	p.dropped = true
	p.stream.activePollables.Add(-1)
	if p.parent != nil {
		p.parent.Add(-1)
	}
	return nil
}

var _ InputStream = (*IOReaderInputStream)(nil)

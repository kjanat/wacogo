// Package async implements the component model's cooperative task scheduler.
// Guest calls, callbacks, and host transfers on one instance are serialized.
package async

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"time"

	"github.com/kjanat/wazero/api"
)

const (
	EventNone uint32 = iota
	EventSubtask
	EventStreamRead
	EventStreamWrite
	EventFutureRead
	EventFutureWrite
	EventTaskCancelled
)

const (
	starting uint32 = iota
	started
	returned
	cancelledBeforeStart
	cancelledBeforeReturn
)

// Event is delivered either to a callback or via the wait/poll memory area.
type Event struct{ Code, Index, Payload uint32 }

type waitable struct {
	set     uint32
	event   Event
	child   *subtask
	waiting bool
}

type set struct {
	members []uint32
	waiting int
}

// Scheduler is owned by a component instance. Its zero value is usable.
// Waitables and sets share a single index space. Zero means no set.
type Scheduler struct {
	threads threadTable
	Streams
	slots          map[uint32]*waitable
	sets           map[uint32]*set
	last           uint32
	free           []uint32
	pressure       uint16
	waitingToEnter int
	exclusive      *subtask
	queue          []*subtask
}

type (
	taskKey  struct{}
	childKey struct{}
	ownerKey struct{}
	task     struct {
		lock                           *subtask
		sync                           bool
		implicit                       *thread
		owner                          *Scheduler
		storage                        [2]uint32
		onReturn                       func(context.Context, []uint64) error
		resolved, cancelled, delivered bool
	}
)

// FromContext retrieves the caller of an async host import.
func FromContext(ctx context.Context) *Scheduler {
	if s, _ := ctx.Value(ownerKey{}).(*Scheduler); s != nil {
		return s
	}
	if t := current(ctx); t != nil {
		return t.owner
	}
	return nil
}

// WithTask gives a raw allocator access to the invocation's task storage
// while preserving the context and cancellation supplied to Realloc.
func WithTask(ctx, invocation context.Context) context.Context {
	if t := current(invocation); t != nil {
		ctx = context.WithValue(ctx, taskKey{}, t)
		ctx = context.WithValue(ctx, ownerKey{}, t.owner)
	}
	return ctx
}

func current(ctx context.Context) *task    { t, _ := ctx.Value(taskKey{}).(*task); return t }
func childOf(ctx context.Context) *subtask { c, _ := ctx.Value(childKey{}).(*subtask); return c }

func (s *Scheduler) allocate() uint32 {
	if s.slots == nil {
		s.slots = make(map[uint32]*waitable)
		s.sets = make(map[uint32]*set)
	}
	var id uint32
	if n := len(s.free); n > 0 {
		id = s.free[n-1]
		s.free = s.free[:n-1]
	} else {
		if s.last >= 1<<28-1 {
			panic("async handle table full")
		}
		s.last++
		id = s.last
	}
	s.slots[id] = &waitable{}
	return id
}

func (s *Scheduler) release(id uint32) {
	if w := s.slots[id]; w != nil {
		if w.set != 0 {
			s.detach(id, w)
		}
		delete(s.slots, id)
	} else if s.sets[id] != nil {
		delete(s.sets, id)
	} else {
		return
	}
	s.free = append(s.free, id)
}

func (s *Scheduler) joined(id uint32) bool         { w := s.slots[id]; return w != nil && w.set != 0 }
func (s *Scheduler) emit(id, code, payload uint32) { s.slots[id].event = Event{code, id, payload} }
func (s *Scheduler) clear(id uint32)               { s.slots[id].event = Event{} }

func (s *Scheduler) NewSet() uint32 {
	id := s.allocate()
	delete(s.slots, id)
	s.sets[id] = &set{}
	return id
}

func (s *Scheduler) DropSet(id uint32) error {
	g := s.sets[id]
	if g == nil {
		return errors.New("invalid waitable set")
	}
	if g.waiting != 0 {
		return errors.New("cannot drop waitable set with waiters")
	}
	if len(g.members) > 0 {
		return errors.New("waitable set is in use")
	}
	s.release(id)
	return nil
}

func (s *Scheduler) detach(id uint32, w *waitable) {
	g := s.sets[w.set]
	for i, m := range g.members {
		if m == id {
			g.members = append(g.members[:i], g.members[i+1:]...)
			break
		}
	}
	w.set = 0
}

func (s *Scheduler) Join(id, to uint32) error {
	w := s.slots[id]
	if w != nil && w.waiting {
		return errors.New("waitable cannot be used synchronously while added to a waitable set")
	}
	if w == nil {
		return errors.New("invalid or synchronously awaited waitable")
	}
	if to != 0 && s.sets[to] == nil {
		return errors.New("invalid waitable set")
	}
	if w.set != 0 {
		s.detach(id, w)
	}
	if to != 0 {
		s.sets[to].members = append(s.sets[to].members, id)
		w.set = to
	}
	return nil
}

func (s *Scheduler) take(id uint32) Event {
	w := s.slots[id]
	e := w.event
	s.clear(id)
	if w.child != nil {
		w.child.delivered = e.Payload >= returned
	} else if e.Code != 0 {
		s.consumeStream(id)
	}
	return e
}

func (s *Scheduler) Wait(ctx context.Context, id uint32, poll bool) (Event, error) {
	return s.wait(ctx, id, poll, false)
}

func (s *Scheduler) wait(ctx context.Context, id uint32, poll, callback bool) (Event, error) {
	g := s.sets[id]
	if g == nil {
		return Event{}, errors.New("invalid waitable set")
	}
	if _, err := s.drainStreams(); err != nil {
		return Event{}, err
	}
	g.waiting++
	defer func() { g.waiting-- }()
	for {
		if callback && s.deliverCancellation(ctx) {
			return Event{Code: EventTaskCancelled}, nil
		}
		for _, m := range g.members {
			if s.slots[m].event.Code != 0 {
				return s.take(m), nil
			}
		}
		if poll {
			return Event{}, nil
		}
		if err := s.park(ctx, callback, func() bool {
			for _, m := range g.members {
				if s.slots[m].event.Code != 0 {
					return true
				}
			}
			return false
		}); err != nil {
			return Event{}, err
		}
	}
}

// Await waits on the operation itself, as distinct from joining a set.
func (s *Scheduler) Await(ctx context.Context, id uint32) (uint32, error) {
	w := s.slots[id]
	if w == nil || w.waiting || w.set != 0 {
		return 0, errors.New("invalid synchronous wait")
	}
	w.waiting = true
	defer func() { w.waiting = false }()
	for w.event.Code == 0 {
		if err := s.park(ctx, false, func() bool { return w.event.Code != 0 }); err != nil {
			return 0, err
		}
	}
	return s.take(id).Payload, nil
}

func (s *Scheduler) Context(ctx context.Context, index uint32, value *uint32) (uint32, error) {
	t := current(ctx)
	if t == nil || t.owner != s || index >= uint32(len(t.storage)) {
		return 0, errors.New("invalid task context")
	}
	storage := &t.storage
	if w := explicitThread(ctx); w != nil {
		storage = &w.storage
	}
	if value != nil {
		storage[index] = *value
	}
	return storage[index], nil
}

func (s *Scheduler) Backpressure(inc bool) error {
	if inc {
		if s.pressure == 65535 {
			return errors.New("backpressure overflow")
		}
		s.pressure++
	} else {
		if s.pressure == 0 {
			return errors.New("backpressure underflow")
		}
		s.pressure--
	}
	return nil
}

func (s *Scheduler) Return(ctx context.Context, stack []uint64) error {
	t := current(ctx)
	if t == nil || t.owner != s || t.resolved || t.onReturn == nil {
		return errors.New("invalid task.return")
	}
	if err := t.onReturn(ctx, stack); err != nil {
		return err
	}
	t.onReturn = nil
	t.resolved = true
	if c := childOf(ctx); c != nil && c.target == s {
		c.resolved = true
	}
	return nil
}

func (s *Scheduler) CancelTask(ctx context.Context) error {
	t := current(ctx)
	if t == nil || t.owner != s || t.resolved || !t.delivered {
		return errors.New("`task.cancel` called by task which has not been cancelled")
	}
	t.onReturn = nil
	t.resolved = true
	t.cancelled = true
	if c := childOf(ctx); c != nil && c.target == s {
		c.resolved = true
		c.cancelled = true
	}
	return nil
}

func (s *Scheduler) deliverCancellation(ctx context.Context) bool {
	t, c := current(ctx), childOf(ctx)
	if t != nil && t.owner == s && c != nil && c.cancel && !t.delivered && !t.resolved {
		t.delivered = true
		return true
	}
	return false
}

// Lift drives a stackful entry point or its stackless callback loop. Keep the
// task's storage and result sink live until the last callback exits.
func (s *Scheduler) Lift(ctx context.Context, start, callback api.Function, lower func(context.Context) ([]uint64, error), onReturn func(context.Context, []uint64) error) (err error) {
	if childOf(ctx) == nil {
		// A root call may resolve its result while its implicit thread remains
		// parked. Keep that continuation on the component's queue, with no
		// public subtask handle or reference to the caller's result buffers.
		c := &subtask{owner: s, target: s, root: true}
		ctx = context.WithValue(ctx, childKey{}, c)
		c.next, c.stop = iter.Pull(func(yield func(func() bool) bool) {
			c.suspend = yield
			s.exclusive = c
			defer func() {
				if s.exclusive == c {
					s.exclusive = nil
				}
			}()
			c.err = s.Lift(ctx, start, callback, lower, onReturn)
		})
		if err := s.resumeSubtask(c); err != nil {
			return err
		}
		if !c.done {
			return errDeadlock
		}
		return nil
	}
	if c := childOf(ctx); callback == nil && c == s.exclusive {
		// Stackful tasks never hold the instance lock across a suspension.
		s.exclusive = nil
	}
	t := &task{owner: s}
	ctx = context.WithValue(ctx, taskKey{}, t)
	defer s.exitThread(ctx)
	ctx = context.WithValue(ctx, ownerKey{}, s)
	if err = ctx.Err(); err != nil {
		return err
	}
	defer func() {
		if err != nil && !errors.Is(err, errStopped) {
			s.Close()
		}
	}()
	for s.pressure != 0 {
		if err = s.step(ctx, false); err != nil {
			return err
		}
	}
	// Guest realloc may use context.get/set to maintain its stack pointer.
	// Lower in this task, but only allow task.return once entry begins.
	var params []uint64
	if lower != nil {
		params, err = lower(ctx)
		if err != nil {
			return err
		}
	}
	t.onReturn = onReturn
	result, err := start.Call(ctx, params...)
	if err != nil {
		return err
	}
	for callback != nil {
		if len(result) != 1 {
			return errors.New("expected callback code")
		}
		packed := uint32(result[0])
		code := packed & 15
		if code == 0 {
			break
		}
		if code > 2 {
			return fmt.Errorf("unsupported callback code %d", code)
		}
		var e Event
		if s.deliverCancellation(ctx) {
			e.Code = EventTaskCancelled
		} else if code == 1 {
			if err = s.park(ctx, true, func() bool { return true }); err != nil {
				return err
			}
			if s.deliverCancellation(ctx) {
				e.Code = EventTaskCancelled
			}
		} else {
			e, err = s.wait(ctx, packed>>4, false, true)
			if err != nil {
				return err
			}
		}
		result, err = callback.Call(ctx, uint64(e.Code), uint64(e.Index), uint64(e.Payload))
		if err != nil {
			return err
		}
	}
	if err = s.finishImplicit(ctx, t); err != nil {
		return err
	}
	if !t.resolved {
		// Exiting the last thread does not resolve its task. A caller
		// that waits for it may subsequently encounter a deadlock.
		if c := childOf(ctx); c != nil {
			c.abandoned = true
			return nil
		}
		return errDeadlock
	}

	return nil
}

var (
	errCancelled = errors.New("async task cancelled")
	errStopped   = errors.New("async scheduler stopped")
	errDeadlock  = errors.New("wasm trap: deadlock detected: event loop cannot make further progress")
)

// A pull iterator preserves the Go and guest stacks at a suspension point.
// Only the scheduler resumes it. No goroutine can concurrently enter wasm.
type subtask struct {
	owner, target                  *Scheduler
	waitingOn                      *Scheduler
	id                             uint32
	root, callback, starting       bool
	resolved, cancelled, abandoned bool
	delivered, cancel, done        bool
	probing                        bool
	deadline                       time.Time
	wakes                          []<-chan struct{}

	next     func() (func() bool, bool)
	stop     func()
	suspend  func(func() bool) bool
	ready    func() bool
	parkHost func() func() error
	err      error
}

func (s *Scheduler) Lower(ctx context.Context, call func(context.Context) error) (uint32, error) {
	return s.LowerTo(ctx, nil, call)
}

// LowerTo starts a lowered call eagerly unless the target is under backpressure.
// A blocked call gets a waitable handle only when it has not yet returned.
func (s *Scheduler) LowerTo(ctx context.Context, target *Scheduler, call func(context.Context) error) (uint32, error) {
	c, err := s.startLower(ctx, target, call)
	if err != nil {
		return 0, err
	}
	if c.done {
		return returned, nil
	}
	c.id = s.allocate()
	s.slots[c.id].child = c
	if c.starting {
		return c.id << 4, nil
	}
	return c.id<<4 | started, nil
}

// Only an asynchronous lowering exposes its suspended call in the handle table.
func (s *Scheduler) startLower(ctx context.Context, target *Scheduler, call func(context.Context) error) (*subtask, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &subtask{owner: s, target: target}
	ctx = context.WithValue(ctx, ownerKey{}, s)
	ctx = context.WithValue(ctx, childKey{}, c)
	c.next, c.stop = iter.Pull(func(yield func(func() bool) bool) {
		c.suspend = yield
		if target != nil {
			target.exclusive = c
			defer func() {
				if target.exclusive == c {
					target.exclusive = nil
				}
			}()
		}
		c.err = call(ctx)
	})
	if target != nil {
		// Residual backpressure makes new calls queue even after the
		// gate opens. Already queued calls only check the gate itself.
		c.ready = func() bool { return target.pressure == 0 && target.exclusive == nil }
		if target.waitingToEnter > 0 || !c.ready() {
			target.waitingToEnter++
			c.starting = true
			s.queue = append(s.queue, c)
			return c, nil
		}
	}
	return c, s.resumeSubtask(c)
}

// SyncLower must return as soon as the result is available, even when the
// callee is still executing after task.return.
func (s *Scheduler) SyncLower(ctx context.Context, target *Scheduler, call func(context.Context) error) error {
	c, err := s.startLower(ctx, target, call)
	if err != nil {
		return err
	}
	return s.waitResolved(ctx, c)
}

func (s *Scheduler) waitResolved(ctx context.Context, c *subtask) error {
	for !c.done {
		if err := s.park(ctx, false, func() bool { return c.done }); err != nil {
			return err
		}
	}
	return nil
}

func (c *subtask) leaveEntryQueue() {
	if c.starting {
		c.target.waitingToEnter--
		c.starting = false
	}
}

func (s *Scheduler) resumeSubtask(c *subtask) error {
	wasStarting := c.starting
	c.leaveEntryQueue()
	ready, more := c.next()
	if more {
		c.ready = ready
		s.queue = append(s.queue, c)
	}
	if c.err != nil {
		if !errors.Is(c.err, errCancelled) || !c.cancel {
			return c.err
		}
		c.cancelled = true
	}
	if c.done {
		return nil
	}
	if !c.resolved && (more || c.abandoned) {
		if wasStarting && c.id != 0 {
			s.emit(c.id, EventSubtask, started)
		}
		return nil
	}
	c.done = true
	if c.id != 0 {
		status := returned
		if c.cancelled {
			status = cancelledBeforeReturn
		}
		s.emit(c.id, EventSubtask, status)
	}
	return nil
}

// waitSources follows pending reads to the schedulers that still own their
// writers. A readable can move again or be forwarded, so resolve the peer
// at wait time. Multiple handles can share a writer instance, and two
// instances can each be waiting on the other.
func (s *Scheduler) waitSources(producer *Scheduler) iter.Seq[*Scheduler] {
	return func(yield func(*Scheduler) bool) {
		seen := map[*Scheduler]bool{s: true}
		queue := []*Scheduler{s}
		add := func(p *Scheduler) {
			if p != nil && !seen[p] {
				seen[p] = true
				queue = append(queue, p)
			}
		}
		add(producer)
		for i := 0; i < len(queue); i++ {
			src := queue[i]
			if !yield(src) {
				return
			}
			for _, c := range src.queue {
				add(c.waitingOn)
			}
			for _, r := range src.sinks {
				if r.peer != nil {
					add(r.peer.owner)
				}
			}
			for id, e := range src.ends {
				if e.write || e.buffer == nil || e.peer == nil || e.peer.owner == src {
					continue
				}
				w := src.slots[id]
				if w.waiting || w.set != 0 && src.sets[w.set].waiting > 0 {
					add(e.peer.owner)
				}
			}
		}
	}
}

func (s *Scheduler) advance(producer *Scheduler) (bool, error) {
	for src := range s.waitSources(producer) {
		if ran, err := src.advanceLocal(); ran || err != nil {
			return ran, err
		}
	}
	return false, nil
}

// Remove a continuation before resuming it. Nested calls may themselves
// suspend or schedule more work on this instance.
func (s *Scheduler) advanceLocal() (bool, error) {
	if ran, err := s.drainStreams(); ran || err != nil {
		return ran, err
	}
	for i, c := range s.queue {
		if !c.canResume() {
			continue
		}
		s.queue = slices.Delete(s.queue, i, i+1)
		return true, s.resumeSubtask(c)
	}
	return false, nil
}

func (s *Scheduler) step(ctx context.Context, yield bool) error {
	if yield {
		return s.park(ctx, false, func() bool { return true })
	}
	return s.park(ctx, false, func() bool { return s.pressure == 0 })
}

func (s *Scheduler) park(ctx context.Context, callback bool, ready func() bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w := explicitThread(ctx); w != nil && w.task.owner == s {
		w.status = waiting
		w.waitFor = ready
		if !w.suspend(nil) {
			return errStopped
		}
		w.waitFor = nil
		return ctx.Err()
	}
	if c := childOf(ctx); c != nil && callback && c.target == s && s.exclusive == c {
		s.exclusive = nil
		defer func() { s.exclusive = c }()
	}
	if ran, err := s.runReadyThread(ctx); ran || err != nil {
		return err
	}
	if c := childOf(ctx); c == nil || c.root && !c.resolved {
		if progressed, err := s.advance(nil); progressed || err != nil {
			return err
		}
	}
	if c := childOf(ctx); c != nil && (!c.root || c.resolved) {
		return s.parkChild(ctx, c, callback, ready)
	}
	if ready() {
		return nil
	}
	if t := current(ctx); len(s.jobs) == 0 && (t != nil && t.sync || t == nil && childOf(ctx) == nil) {
		return errors.New("cannot block a synchronous task before returning")
	}
	return s.idle(ctx, nil)
}

// parkChild yields to the caller before driving more work in this instance.
func (s *Scheduler) parkChild(ctx context.Context, c *subtask, callback bool, ready func() bool) error {
	c.callback = callback
	c.deadline, c.wakes = s.wakeups(nil, c.owner)
	if !c.suspend(func() bool {
		if callback && s.exclusive != nil && s.exclusive != c {
			return false
		}
		if callback && c.cancel || ready() || s.threads.hasReadyWorker() || s.streamsReady() {
			return true
		}
		for src := range s.waitSources(nil) {
			// The calling scheduler already checks its own queue.
			if src == c.owner {
				continue
			}
			if src != s && src.streamsReady() {
				return true
			}
			for _, inner := range src.queue {
				if inner != c && inner.canResume() {
					return true
				}
			}
		}
		return false
	}) {
		return errStopped
	}
	c.callback = false
	c.wakes = nil
	c.deadline = time.Time{}
	if !ready() && s.threads.hasReadyWorker() {
		_, err := s.runReadyThread(ctx)
		return err
	}
	if !ready() && !c.cancel {
		if _, err := s.advance(nil); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// BindHostGate lets a lowered Go host import release its entry lock while
// parked. WaitFor, WaitUntil and RunIO are suspension points for detached
// Go values only. No pointer into host staging memory may span such a wait.
func BindHostGate(ctx context.Context, park func() func() error) {
	if c := childOf(ctx); c != nil {
		c.parkHost = park
	}
}

func (c *subtask) waitHost(ctx context.Context, ready func() bool) error {
	var resume func() error
	if c.parkHost != nil {
		resume = c.parkHost()
	}
	running := c.suspend(func() bool { return c.cancel || ready() })
	if resume != nil {
		if err := resume(); running && err != nil {
			return err
		}
	}
	if !running {
		return errStopped
	}
	if c.cancel {
		return errCancelled
	}
	return ctx.Err()
}

// WaitUntil yields a lowered host import to its caller. A host function
// re-exported directly to Go has no such caller. In that case the scheduler
// that owns the pending operation must drive it, just as for Readable.Read.
func (s *Scheduler) WaitUntil(ctx context.Context, ready func() bool) error {
	for !ready() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c := childOf(ctx); c != nil {
			// A request handle can move to another guest before send.
			// Let that guest drive the original upload while suspended.
			c.waitingOn = s
			err := c.waitHost(ctx, ready)
			c.waitingOn = nil
			if err != nil {
				return err
			}
			continue
		}
		if s == nil {
			return errDeadlock
		}
		if ran, err := s.advance(nil); err != nil {
			return err
		} else if !ran {
			if err := s.idle(ctx, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Scheduler) Yield(ctx context.Context) error { return s.step(ctx, true) }

func (s *Scheduler) CancelSubtask(ctx context.Context, id uint32, async bool) (uint32, error) {
	w := s.slots[id]
	if w != nil && w.set != 0 {
		return 0, errors.New("waitable cannot be used synchronously while added to a waitable set")
	}
	if w == nil || w.child == nil || w.child.delivered || w.child.cancel {
		return 0, errors.New("invalid subtask cancellation")
	}
	c := w.child
	if c.done {
		return s.take(id).Payload, nil
	}
	c.cancel = true
	w.waiting = true
	defer func() { w.waiting = false }()
	if c.starting || c.callback {
		for i, q := range s.queue {
			if q == c {
				if !c.starting && !c.canResume() {
					break
				}
				s.queue = slices.Delete(s.queue, i, i+1)
				if c.starting {
					c.leaveEntryQueue()
					c.stop()
					c.done = true
					s.emit(id, EventSubtask, cancelledBeforeStart)
				} else if err := s.resumeSubtask(c); err != nil {
					return 0, err
				}
				break
			}
		}
	}
	if async && !c.done {
		return ^uint32(0), nil
	}
	// A pending STARTED notification is progress, not the result of
	// cancellation. Keep the synchronous wait until the final event.
	if err := s.waitResolved(ctx, c); err != nil {
		return 0, err
	}
	return s.take(id).Payload, nil
}

func (s *Scheduler) DropSubtask(id uint32) error {
	w := s.slots[id]
	if w == nil || w.child == nil || !w.child.delivered {
		return errors.New("cannot drop a subtask which has not yet resolved")
	}
	s.release(id)
	return nil
}

// Close unwinds suspended call stacks on traps and instance teardown.
func (s *Scheduler) Close() {
	defer s.closeThreads()
	defer s.closeStreams()
	queue := s.queue
	s.queue = nil
	for _, c := range queue {
		c.leaveEntryQueue()
		c.stop()
	}
}

// SyncContext creates fresh thread storage for a synchronous call or destructor.
func (s *Scheduler) SyncContext(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, taskKey{}, &task{owner: s, sync: true})
	return context.WithValue(ctx, ownerKey{}, s)
}

// WaitFor parks a host timer on the current subtask without blocking the
// caller's wasm stack. Only an idle scheduler actually sleeps.
func WaitFor(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	if c := childOf(ctx); c != nil {
		c.deadline = time.Now().Add(d)
		defer func() { c.deadline = time.Time{} }()
		return c.waitHost(ctx, func() bool { return !time.Now().Before(c.deadline) })
	}
	return sleep(ctx, d)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// AsyncContext supplies task state when the type is async but the lift uses the synchronous ABI.
func (s *Scheduler) AsyncContext(ctx context.Context) context.Context {
	t := &task{owner: s}
	if s.exclusive == nil {
		t.lock = &subtask{target: s}
		s.exclusive = t.lock
	}
	ctx = context.WithValue(ctx, taskKey{}, t)
	return context.WithValue(ctx, ownerKey{}, s)
}

func (s *Scheduler) releaseExclusive(ctx context.Context) {
	if t := current(ctx); t != nil && t.lock != nil && s.exclusive == t.lock {
		s.exclusive = nil
	}
}

// A callback can depend on a nested call into the same component. Do not
// follow cyclic wait dependencies indefinitely while looking for ready work.
func (c *subtask) canResume() bool {
	if c.probing {
		return false
	}
	c.probing = true
	defer func() { c.probing = false }()
	return c.ready()
}

package async

import (
	"context"
	"errors"
	"iter"
	"slices"
	"strings"

	"github.com/kjanat/wazero/api"
)

// Threads of one instance share a table independent of its waitables. An
// implicit thread runs on the call's stack; explicit workers preserve their
// stacks in pull iterators. Only one guest continuation is running at a time.
type threadTable struct {
	byIndex map[uint32]*thread
	next    uint32
	free    []uint32
	ready   []*thread
}

type threadStatus uint8

const (
	suspended threadStatus = iota
	ready
	running
	waiting
	blocked // a nested synchronous call on this stack has switched away
)

type thread struct {
	id      uint32
	task    *task
	status  threadStatus
	call    *subtask    // continuation of a parked implicit thread
	waitFor func() bool // operation awaited by a worker
	stack   *thread     // worker holding this nested synchronous call
	storage [2]uint32
	next    func() (*thread, bool)
	stop    func()
	suspend func(*thread) bool
	err     error
}
type workerKey struct{}

func explicitThread(ctx context.Context) *thread {
	w, _ := ctx.Value(workerKey{}).(*thread)
	if w != nil && w.task == current(ctx) {
		return w
	}
	return nil
}

func (tt *threadTable) register(t *task) *thread {
	if tt.byIndex == nil {
		tt.byIndex = make(map[uint32]*thread)
	}
	var id uint32
	if n := len(tt.free); n > 0 {
		id = tt.free[n-1]
		tt.free = tt.free[:n-1]
	} else {
		tt.next++
		id = tt.next
	}
	w := &thread{id: id, task: t}
	tt.byIndex[id] = w
	return w
}

func (tt *threadTable) remove(w *thread) {
	if tt.byIndex[w.id] != w {
		return
	}
	tt.unqueue(w)
	delete(tt.byIndex, w.id)
	tt.free = append(tt.free, w.id)
}

func (tt *threadTable) queue(w *thread) {
	w.status = ready
	tt.ready = append(tt.ready, w)
}

func (tt *threadTable) unqueue(w *thread) {
	if w.status != ready {
		return
	}
	if i := slices.Index(tt.ready, w); i >= 0 {
		tt.ready = slices.Delete(tt.ready, i, i+1)
	}
}

func (s *Scheduler) threadFor(ctx context.Context) (*thread, error) {
	t := current(ctx)
	if t == nil || t.owner != s {
		return nil, errors.New("missing thread context")
	}
	if w := explicitThread(ctx); w != nil {
		return w, nil
	}
	if t.implicit == nil {
		t.implicit = s.threads.register(t)
		t.implicit.status = running
		if c := childOf(ctx); c != nil && c.target == s {
			t.implicit.call = c
		}
	}
	return t.implicit, nil
}

func (s *Scheduler) ThreadIndex(ctx context.Context) (uint32, error) {
	w, err := s.threadFor(ctx)
	if err != nil {
		return 0, err
	}
	return w.id, nil
}

// NewThread creates a suspended thread. The resource limit uses the ABI's
// failure sentinel and bounds the number of saved stacks per instance.
func (s *Scheduler) NewThread(ctx context.Context, start api.Function, arg uint32) (uint32, error) {
	parent, err := s.threadFor(ctx)
	if err != nil {
		return 0, err
	}
	if len(s.threads.byIndex) >= 1024 {
		return ^uint32(0), nil
	}
	w := s.threads.register(parent.task)
	w.next, w.stop = iter.Pull(func(yield func(*thread) bool) {
		w.suspend = yield
		_, w.err = start.Call(context.WithValue(ctx, workerKey{}, w), uint64(arg))
	})
	return w.id, nil
}

func (w *thread) promotable() bool {
	if w.status == ready || w.status == waiting && w.waitFor() {
		return true
	}
	// A parked callback or stackful thread lives in the caller's queue.
	c := w.call
	return c != nil && c.owner != nil && slices.Contains(c.owner.queue, c) && c.canResume()
}

func (tt *threadTable) hasReadyWorker() bool {
	for _, w := range tt.byIndex {
		if w.next != nil && w.promotable() {
			return true
		}
	}
	return false
}

func (tt *threadTable) wake() {
	for _, w := range tt.byIndex {
		if w.status == waiting && w.waitFor() {
			tt.queue(w)
		}
	}
}

var errCannotResume = errors.New("cannot resume thread which is not suspended")

// Switch handles immediate switches and deferred wakeups. A promotion is
// conditional on readiness, while an explicit resume requires suspension.
func (s *Scheduler) Switch(ctx context.Context, op string, index uint32) error {
	w, err := s.threadFor(ctx)
	if err != nil {
		return err
	}
	tt := &s.threads
	var to *thread
	if op != "thread.suspend" && op != "thread.yield" {
		to = tt.byIndex[index]
		if to == nil || to == w {
			return errCannotResume
		}
		if strings.HasSuffix(op, "-promote") {
			if !to.promotable() {
				to = nil
			}
		} else if to.status != suspended {
			return errCannotResume
		}
		if op == "thread.resume-later" {
			tt.queue(to)
			return nil
		}
	}
	if strings.HasPrefix(op, "thread.yield") {
		tt.queue(w)
	} else {
		w.status = suspended
	}
	if stack, _ := ctx.Value(workerKey{}).(*thread); stack != nil && stack != w && stack.task.owner == s && w.task.sync && to != nil {
		// A reentrant synchronous call can switch to an implicit thread
		// while its enclosing explicit thread is still on the stack.
		w.stack = stack
		stack.status = blocked
		defer func() { w.stack = nil }()
		if !stack.suspend(to) {
			return errStopped
		}
		return ctx.Err()
	}
	if w.suspend != nil {
		if !w.suspend(to) {
			return errStopped
		}
		return ctx.Err()
	}
	// The implicit thread drives the explicit continuations until it is
	// resumed. No recursive Go calls are needed for direct worker switches.
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		tt.wake()
		if to == nil && len(tt.ready) > 0 {
			to = tt.ready[0]
		}
		if to == nil {
			if err := s.park(ctx, false, func() bool { return w.status != suspended || len(tt.ready) > 0 }); err != nil {
				return err
			}
			if w.status == running {
				return nil
			}
			continue
		}
		if to == w {
			tt.unqueue(w)
			w.status = running
			return nil
		}
		to, err = s.resumeThread(to)
		if err != nil {
			return err
		}
	}
}

// resumeThread advances a continuation until it blocks or exits. A parked
// implicit thread may be in a different scheduler's queue.
func (s *Scheduler) resumeThread(w *thread) (*thread, error) {
	tt := &s.threads
	tt.unqueue(w)
	w.status = running
	if w.stack != nil {
		return s.resumeThread(w.stack)
	}
	if w.next == nil {
		if c := w.call; c != nil && c.owner != nil {
			if i := slices.Index(c.owner.queue, c); i >= 0 {
				c.owner.queue = slices.Delete(c.owner.queue, i, i+1)
				return nil, c.owner.resumeSubtask(c)
			}
		}
		return nil, nil
	}
	next, more := w.next()
	if !more {
		tt.remove(w)
	}
	return next, w.err
}

func (s *Scheduler) runReadyThread(ctx context.Context) (bool, error) {
	tt := &s.threads
	tt.wake()
	if len(tt.ready) == 0 {
		return false, nil
	}
	to := tt.ready[0]
	for to != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		var err error
		to, err = s.resumeThread(to)
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *Scheduler) exitThread(ctx context.Context) {
	if t := current(ctx); t != nil && t.owner == s && t.implicit != nil {
		s.threads.remove(t.implicit)
		t.implicit = nil
	}
}

func (tt *threadTable) hasWorkers(t *task) bool {
	for _, w := range tt.byIndex {
		if w.task == t && w.next != nil {
			return true
		}
	}
	return false
}

// An explicit worker can keep a task alive after its implicit thread has
// exited. Defer that work to the caller's next scheduling point, even when
// the last callback ran synchronously as part of subtask.cancel.
func (s *Scheduler) finishImplicit(ctx context.Context, t *task) error {
	if t.implicit == nil {
		return nil
	}
	s.exitThread(ctx)
	c := childOf(ctx)
	if s.exclusive == c {
		s.exclusive = nil
	}
	// Another continuation may resume the last worker directly. The
	// parked task then needs to finish even if no more workers are ready.
	finished := func() bool { return !s.threads.hasWorkers(t) }
	for !finished() {
		if !c.root || c.resolved {
			if err := s.parkChild(ctx, c, false, finished); err != nil {
				return err
			}
		} else if err := s.park(ctx, false, finished); err != nil {
			return err
		}
	}
	return nil
}

// EndSync releases the implicit thread of a synchronous call.
func (s *Scheduler) EndSync(ctx context.Context) {
	s.releaseExclusive(ctx)
	s.exitThread(ctx)
}

// FinishSync unwinds any reentrant synchronous calls that switched to the
// returning implicit thread. Unlike unrelated ready workers these are still
// part of this call stack, so their traps must reach the original caller.
func (s *Scheduler) FinishSync(ctx context.Context, callErr *error) {
	defer s.EndSync(ctx)
	if p := recover(); p != nil {
		panic(p)
	}
	if *callErr != nil {
		return
	}
	for {
		var nested *thread
		for _, w := range s.threads.ready {
			if w.stack != nil && w.stack.task == current(ctx) {
				nested = w
				break
			}
		}
		if nested == nil {
			return
		}
		for nested != nil {
			if *callErr = ctx.Err(); *callErr != nil {
				return
			}
			nested, *callErr = s.resumeThread(nested)
			if *callErr != nil {
				return
			}
		}
	}
}

func (s *Scheduler) closeThreads() {
	tt := s.threads
	s.threads = threadTable{}
	for _, w := range tt.byIndex {
		if w.stop != nil && w.status != running {
			w.stop()
		}
	}
}

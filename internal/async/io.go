package async

import (
	"context"
	"reflect"
	"time"
)

// RunIO keeps blocking host work off the guest's scheduler. The worker must
// operate on detached Go data only. It must not access the guest, any
// resources or their handle tables. On abandonment the caller should cancel
// the underlying operation, and discard releases any late result.
func RunIO[T any](ctx context.Context, work func() (T, error), discard func(T)) (value T, err error) {
	if err = ctx.Err(); err != nil {
		return value, err
	}
	c := childOf(ctx)
	if c == nil || c.root {
		return work()
	}
	var result T
	var failure error
	var trapped any
	finished := make(chan struct{})
	accept := make(chan bool, 1)
	go func() {
		defer func() {
			trapped = recover()
			close(finished)
			if !<-accept && discard != nil {
				discard(result)
			}
		}()
		result, failure = work()
	}()
	taken := false
	defer func() { c.wakes = nil; accept <- taken }()
	c.wakes = []<-chan struct{}{finished}
	complete := func() bool {
		select {
		case <-finished:
			return true
		default:
			return false
		}
	}
	for !complete() {
		if err = c.waitHost(ctx, complete); err != nil {
			return value, err
		}
	}
	if trapped != nil {
		panic(trapped)
	}
	taken = true
	return result, failure
}

// A nested wait passes its wakeups to the caller. Skip that caller's
// own queue to avoid copying its signals back into the suspended task.
func (s *Scheduler) wakeups(producer, caller *Scheduler) (deadline time.Time, signals []<-chan struct{}) {
	for src := range s.waitSources(producer) {
		if src == caller {
			continue
		}
		for _, job := range src.jobs {
			signals = append(signals, job.done)
		}
		for _, c := range src.queue {
			signals = append(signals, c.wakes...)
			if d := c.deadline; !d.IsZero() && (deadline.IsZero() || d.Before(deadline)) {
				deadline = d
			}
		}
	}
	return deadline, signals
}

// Only the outermost idle scheduler blocks. Wait on both the consumer
// and its producers, including a writer passed through Go.
func (s *Scheduler) idle(ctx context.Context, producer *Scheduler) error {
	deadline, signals := s.wakeups(producer, nil)
	if len(signals) == 0 {
		if deadline.IsZero() {
			return errDeadlock
		}
		return sleep(ctx, time.Until(deadline))
	}
	cases := make([]reflect.SelectCase, 0, len(signals)+2)
	receive := func(ch any) {
		cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(ch)})
	}
	receive(ctx.Done())
	for _, ch := range signals {
		receive(ch)
	}
	if !deadline.IsZero() {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		receive(timer.C)
	}
	reflect.Select(cases)
	return ctx.Err()
}

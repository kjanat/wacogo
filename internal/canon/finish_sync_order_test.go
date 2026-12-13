package canon

import (
	"context"
	"testing"
)

// finishSyncDepthInstance counts Enter/Exit pairs so a test can observe
// whether guest code runs while its instance operation is still charged.
type finishSyncDepthInstance struct{ depth int }

func (i *finishSyncDepthInstance) Enter(context.Context) error { i.depth++; return nil }
func (i *finishSyncDepthInstance) Exit(context.Context)        { i.depth-- }
func (*finishSyncDepthInstance) CanLeave() bool                { return true }
func (*finishSyncDepthInstance) SuspendLeave() bool            { return true }
func (*finishSyncDepthInstance) RestoreLeave(bool)             {}
func (*finishSyncDepthInstance) ResourceTable() ResourceTable  { return nil }
func (*finishSyncDepthInstance) Poison(error)                  {}

// newNestedSyncSwitchBinding builds a synchronous export whose core function
// starts an explicit worker. The worker makes a nested synchronous call on
// the same instance, which switches back to the export's implicit thread.
// The export then schedules the nested call to resume and returns, leaving
// FinishSync to run the rest of the nested call. observe records the entry
// depth at the moment the nested call continues.
func newNestedSyncSwitchBinding(t *testing.T, observe func(int)) (*CallBinding, *finishSyncDepthInstance) {
	t.Helper()
	state := &AsyncState{}
	t.Cleanup(state.Close)
	inst := &finishSyncDepthInstance{}
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	direct := func(ctx context.Context, _ []uint64) {
		var outer, nested uint32
		worker := asyncEntry{run: func(wctx context.Context, _ []uint64) ([]uint64, error) {
			inner := state.SyncContext(wctx)
			defer state.EndSync(inner)
			index, err := state.ThreadIndex(inner)
			if err != nil {
				return nil, err
			}
			nested = index
			if err := state.Switch(inner, "thread.suspend-then-resume", outer); err != nil {
				return nil, err
			}
			observe(inst.depth)
			return nil, nil
		}}
		index, err := state.ThreadIndex(ctx)
		must(err)
		outer = index
		x, err := state.NewThread(ctx, worker, 0)
		must(err)
		must(state.Switch(ctx, "thread.suspend-then-resume", x))
		if nested == 0 {
			panic("nested synchronous call did not switch back to the export")
		}
		must(state.Switch(ctx, "thread.resume-later", nested))
	}
	cb := NewCallBinding(nil, nil, Callee{CallSide: CallSide{Instance: inst, Scheduler: state}, Direct: direct})
	return cb, inst
}

func TestFinishSyncResumesNestedCallBeforeCallExits(t *testing.T) {
	var observed []int
	cb, inst := newNestedSyncSwitchBinding(t, func(depth int) { observed = append(observed, depth) })
	if _, err := cb.Call(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if len(observed) != 1 {
		t.Fatalf("nested call resumed %d times, want 1", len(observed))
	}
	if observed[0] != 1 {
		t.Fatalf("nested call resumed at entry depth %d, want 1: FinishSync ran after Exit", observed[0])
	}
	if inst.depth != 0 {
		t.Fatalf("entry depth %d after the call, want 0", inst.depth)
	}
}

func TestFinishSyncRawResumesNestedCallBeforeCallExits(t *testing.T) {
	var observed []int
	cb, inst := newNestedSyncSwitchBinding(t, func(depth int) { observed = append(observed, depth) })
	err := cb.CallRaw(t.Context(), func([]uint64) error { return nil }, func([]uint64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(observed) != 1 {
		t.Fatalf("nested call resumed %d times, want 1", len(observed))
	}
	if observed[0] != 1 {
		t.Fatalf("nested call resumed at entry depth %d, want 1: FinishSync ran after Exit", observed[0])
	}
	if inst.depth != 0 {
		t.Fatalf("entry depth %d after the call, want 0", inst.depth)
	}
}

package jsworker

import (
	"context"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// What a script is handed exists once more as text here, and several times in
// the worker: there it is text, and then values that take more than ours do.
// Ten large runs that each reached a script at once ended a small server within
// a second, long before anything saw the workers grow. So the memory is asked
// for from what large runs share (see runmemory), before it is taken.

// small is a text that is not worth counting.
const small = 1 << 20

func large(bytes int64) int64 {
	if bytes < small {
		return 0
	}
	return bytes
}

// borrowInput waits until there is memory to hand the task's items to a script.
// Those of a run that is not counted are few, and not measured.
func borrowInput(ctx context.Context, task jsrun.Task) (handBack func(), err error) {
	memory := int64(0)
	if runmemory.IsLarge(ctx) {
		for _, item := range task.Items {
			memory += runmemory.InScript(item.JSON)
		}
	}
	return runmemory.Borrow(ctx, large(memory))
}

// borrowView is borrowInput for the items of another node, which the script has
// until the step ends. The script's own time runs on while it asks, so the wait
// is short.
func borrowView(ctx context.Context, host jsrun.Host, name string, timeout time.Duration, deadline *deadline) error {
	if host.Weigh == nil || !runmemory.IsLarge(ctx) {
		return nil
	}
	deadline.hold()
	defer deadline.release()
	ctx, cancel := context.WithTimeout(ctx, timeout/2)
	defer cancel()
	_, err := runmemory.Borrow(ctx, large(host.Weigh(name)))
	return err
}

func textOf(outputs []string) (bytes int64) {
	for _, output := range outputs {
		bytes += int64(len(output))
	}
	return bytes
}

// place is one job's slot. The job gives it up while it waits for memory: a run
// that has the memory may need the slot to go on.
type place struct {
	slots  chan struct{}
	ctx    context.Context
	cancel context.CancelFunc

	mu sync.Mutex
	// away is how many of the job's calls wait for memory, and has whether the
	// job has its slot.
	away int
	has  bool
}

// enter waits for a slot. The context it returns is the job's.
func (pool *Pool) enter(ctx context.Context) (context.Context, *place, error) {
	place := &place{slots: pool.slots}
	place.ctx, place.cancel = context.WithCancel(ctx)
	if !place.take() {
		place.cancel()
		return nil, nil, ctx.Err()
	}
	return runmemory.InPlace(ctx, place.leave), place, nil
}

func (place *place) take() bool {
	select {
	case place.slots <- struct{}{}:
		place.has = true
	case <-place.ctx.Done():
	}
	return place.has
}

func (place *place) giveUp() {
	if place.has {
		<-place.slots
		place.has = false
	}
}

// leave gives the slot up until back is called.
func (place *place) leave() (back func()) {
	place.mu.Lock()
	defer place.mu.Unlock()
	if place.away++; place.away == 1 {
		place.giveUp()
	}
	return func() {
		place.mu.Lock()
		defer place.mu.Unlock()
		if place.away--; place.away == 0 && place.ctx.Err() == nil {
			place.take()
		}
	}
}

// done gives the slot up for good.
func (place *place) done() {
	place.cancel()
	place.mu.Lock()
	defer place.mu.Unlock()
	place.giveUp()
}

package jsworker

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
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

// borrowView is borrowInput for the items of another node. The script's own time
// runs on while it asks, so the wait is short.
func borrowView(ctx context.Context, host jsrun.Host, name string, timeout time.Duration, deadline *deadline) (handBack func(), err error) {
	if host.Weigh == nil || !runmemory.IsLarge(ctx) {
		return func() {}, nil
	}
	deadline.hold()
	defer deadline.release()
	ctx, cancel := context.WithTimeout(ctx, timeout/2)
	defer cancel()
	return runmemory.Borrow(ctx, large(host.Weigh(name)))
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
	pool   *Pool
	ctx    context.Context
	cancel context.CancelFunc

	mu sync.Mutex
	// away is how many of the job's calls wait for memory, has whether the job has
	// its slot, and begun whether it counts among the running ones then.
	away       int
	has, begun bool
	// grown ends the time in which the script counts with what it is expected to take.
	grown func()
}

// running has the scripts that have a slot and have begun, and since when.
type running struct {
	mu     sync.Mutex
	places map[*place]time.Time
	// line has those that wait for memory to begin, in the order they came.
	line []*place
	// moved is closed when one has ended, or has given up its place in line, if
	// anybody waits for that.
	moved chan struct{}
	// largest is the most that one held with its process, and at when. It counts for
	// rememberedFor.
	largest int64
	at      time.Time
}

// held notes the most that a script held with its process.
func (running *running) held(bytes int64) {
	running.mu.Lock()
	defer running.mu.Unlock()
	if now := time.Now(); bytes >= running.largest || now.Sub(running.at) > rememberedFor {
		running.largest, running.at = bytes, now
	}
}

// roomEvery is how often a script that waits for memory looks for it, besides
// whenever another one ends.
const roomEvery = 50 * time.Millisecond

const (
	// scriptMemory is what a script comes to hold with ten thousand items, on top
	// of the workerMemory of its process. One counts with more once another one
	// has held more.
	scriptMemory = 72 << 20
	workerMemory = 24 << 20
	// settled is after how long a script counts with what it holds. One that only
	// waits for a service then takes the room of others no longer.
	settled = time.Second
	// rememberedFor is for how long others are expected to take what a large one took.
	rememberedFor = time.Minute
	// firstWaits is for how long the only script waits while large runs have the memory.
	// Then it begins without: they may be waiting for this one.
	firstWaits = 3 * time.Second
)

// begin adds a place that has waited this long. There has to be memory for it, unless
// it was among them before, or is the only one and has waited long enough. Where it
// has to wait it is in line, and those that come later begin after it: next is
// closed then once it is worth looking again.
func (running *running) begin(place *place, waited time.Duration) (next <-chan struct{}) {
	running.mu.Lock()
	defer running.mu.Unlock()
	now, each := time.Now(), int64(scriptMemory)
	// Only another one that ends would forget the largest, and there may be none.
	if now.Sub(running.at) < rememberedFor {
		each = max(each, running.largest-workerMemory)
	}
	need := each
	for _, since := range running.places {
		if now.Sub(since) < settled {
			need += each
		}
	}
	if !place.pool.hasIdle() {
		need += workerMemory
	}
	first := len(running.line) == 0 || running.line[0] == place
	waits := len(running.places) > 0 || runmemory.Short() && waited < firstWaits
	if !place.begun && (!first || waits && !runmemory.Fits(need)) {
		if !slices.Contains(running.line, place) {
			running.line = append(running.line, place)
		}
		if running.moved == nil {
			running.moved = make(chan struct{})
		}
		return running.moved
	}
	running.places[place] = now
	running.leaveLine(place)
	return nil
}

func (running *running) end(place *place) {
	running.mu.Lock()
	defer running.mu.Unlock()
	delete(running.places, place)
	running.moves()
}

// giveUp takes a place that waits no longer out of the line.
func (running *running) giveUp(place *place) {
	running.mu.Lock()
	defer running.mu.Unlock()
	running.leaveLine(place)
	running.moves()
}

// leaveLine wakes nobody. When a place begins, the next one looks again only after
// roomEvery: the memory that the first one's process takes shows by then.
func (running *running) leaveLine(place *place) {
	if at := slices.Index(running.line, place); at >= 0 {
		running.line = slices.Delete(running.line, at, at+1)
	}
}

func (running *running) moves() {
	if running.moved != nil {
		close(running.moved)
		running.moved = nil
	}
}

// enter waits for a slot, and for memory to use it. The context it returns is the
// job's.
func (pool *Pool) enter(ctx context.Context) (context.Context, *place, error) {
	place := &place{pool: pool}
	place.ctx, place.cancel = context.WithCancel(ctx)
	if !place.take() {
		place.done()
		return nil, nil, ctx.Err()
	}
	// What a script asks another service for keeps its slot, so its run keeps its place.
	return awaiting.Stay(runmemory.InPlace(ctx, place.leave)), place, nil
}

func (place *place) take() bool {
	select {
	case place.pool.slots <- struct{}{}:
	case <-place.ctx.Done():
		return false
	}
	running := &place.pool.running
	came := time.Now()
	for next := running.begin(place, 0); next != nil; next = running.begin(place, time.Since(came)) {
		select {
		case <-next:
		case <-time.After(roomEvery):
		case <-place.ctx.Done():
			running.giveUp(place)
			<-place.pool.slots
			return false
		}
	}
	place.has, place.begun = true, true
	place.grown = runmemory.Expect(scriptMemory)
	time.AfterFunc(settled, place.grown)
	return true
}

func (place *place) giveUp() {
	if place.has {
		place.grown()
		place.pool.running.end(place)
		<-place.pool.slots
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

package jsworker

import (
	"context"
	"maps"
	"slices"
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

// borrowItems is borrowInput for the items of another node. The wait is short, since the
// script keeps its process meanwhile. The code is not charged for it (see
// message.Waited), except in a Node.js worker, which cannot stop its time.
func borrowItems(ctx context.Context, host jsrun.Host, name string, index int, timeout time.Duration, deadline *deadline) (handBack func(), err error) {
	if host.Weigh == nil {
		return func() {}, nil
	}
	return borrow(ctx, func() int64 { return host.Weigh(name, index) }, timeout, deadline)
}

// borrow is how a running script's job borrows what weigh says, where its run is
// counted.
func borrow(ctx context.Context, weigh func() int64, timeout time.Duration, deadline *deadline) (handBack func(), err error) {
	if !runmemory.IsLarge(ctx) {
		return func() {}, nil
	}
	deadline.hold()
	defer deadline.release()
	ctx, cancel := context.WithTimeout(ctx, timeout/2)
	defer cancel()
	return runmemory.Borrow(ctx, large(weigh()))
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
	tenant string
	ctx    context.Context
	cancel context.CancelFunc

	mu sync.Mutex
	// away is how many of the job's calls wait for memory, and has whether the job
	// has its slot.
	away int
	has  bool
	// grown ends the time in which the script counts with what it is expected to take.
	grown func()

	// The rest is running's, under its lock. begun is whether the script has had a
	// slot before, and first since when it waits only for memory.
	begun bool
	first time.Time
	// turn hears that it is worth looking again.
	turn chan struct{}
}

// running has the scripts that have a slot, and those that wait for one.
//
// The tenants take turns: a slot goes to the one with the fewest scripts at work, and
// among those to the script that has waited longest. In one line for all, a tenant with
// twenty scripts that never end kept everybody else's waiting until they were through.
type running struct {
	mu sync.Mutex
	// most is how many run at once, places has those that do and since when, and
	// atWork how many of each tenant.
	most   int
	places map[*place]time.Time
	atWork map[string]int
	// line has those that wait for a slot, and for memory to use it, in the order they
	// came.
	line []*place
	// tenants has those with a script lately.
	tenants map[string]scripts
}

// scripts is what is known of a tenant's. One held the most with its process at a time,
// which counts for rememberedFor, and the last was over at another.
type scripts struct {
	most     int64
	at, last time.Time
}

func newRunning(most int) running {
	return running{most: most, places: map[*place]time.Time{}, atWork: map[string]int{}, tenants: map[string]scripts{}}
}

// held notes the most that a script of a tenant held with its process.
func (running *running) held(tenant string, bytes int64) {
	running.mu.Lock()
	defer running.mu.Unlock()
	now := time.Now()
	known := running.tenants[tenant]
	if bytes >= known.most || now.Sub(known.at) > rememberedFor {
		known.most, known.at = bytes, now
	}
	known.last = now
	if len(running.tenants) >= mostKnown {
		maps.DeleteFunc(running.tenants, func(_ string, other scripts) bool { return now.Sub(other.last) > rememberedFor })
	}
	running.tenants[tenant] = known
}

// expected is what a script of a tenant comes to hold, on top of its process: as much as
// its others lately. Of a tenant without any, as much as anybody's.
func (running *running) expected(tenant string, now time.Time) int64 {
	most := int64(0)
	if known, ok := running.tenants[tenant]; !ok || now.Sub(known.last) > knownFor {
		for _, other := range running.tenants {
			if now.Sub(other.at) < rememberedFor {
				most = max(most, other.most)
			}
		}
	} else if now.Sub(known.at) < rememberedFor {
		most = known.most
	}
	return max(scriptMemory, most-workerMemory)
}

// roomEvery is how often the next script in line looks for memory, besides whenever
// another one ends.
const roomEvery = 50 * time.Millisecond

const (
	// scriptMemory is what a script comes to hold with ten thousand items, on top
	// of the workerMemory of its process. One counts with more once another one of
	// its tenant has held more.
	scriptMemory = 72 << 20
	workerMemory = 24 << 20
	// settled is after how long a script counts with what it holds. One that only
	// waits for a service then takes the room of others no longer. It is also how long
	// all of them run before another tenant gets a slot beside them (see spare).
	settled = time.Second
	// rememberedFor is for how long others are expected to take what a large one took,
	// and knownFor for how long a tenant without a script counts as one with small ones.
	rememberedFor = time.Minute
	knownFor      = time.Hour
	// mostKnown is from how many tenants on those without a script lately are forgotten.
	mostKnown = 1000
	// firstWaits is for how long the only script waits while other large runs have the
	// memory. Then it begins without: they may be waiting for this one.
	firstWaits = 3 * time.Second
)

// next is whose turn it is. One that has begun before goes first: it has its process, and
// may hold the memory that the others wait for. Where all slots are taken, though, it may
// not be able to have the one beside them (see spare), which it would keep from others.
func (running *running) next() (next *place) {
	for _, place := range running.line {
		switch {
		case place.begun && (len(running.places) < running.most || running.atWork[place.tenant] == 0):
			return place
		case next == nil || running.atWork[place.tenant] < running.atWork[next.tenant]:
			next = place
		}
	}
	return next
}

// spare is how long it takes until a tenant gets a slot although all are taken: one with
// no script at work does, once the others' have all run for a while. They may go on
// until their time limit, and the slots are only so many to share the processors well.
// There is one such slot, or none for now.
func (running *running) spare(tenant string, now time.Time) (wait time.Duration, ok bool) {
	if len(running.places) > running.most || running.atWork[tenant] > 0 {
		return 0, false
	}
	for _, since := range running.places {
		wait = max(wait, settled-now.Sub(since))
	}
	return wait, true
}

// begin gives a place its slot, or puts it in line. There has to be memory for its
// script, unless it has begun before, or is the only one and has waited long enough.
// Where it does not begin it looks again after a while, or with none only once its turn
// says so.
func (running *running) begin(place *place) (begins bool, again time.Duration) {
	running.mu.Lock()
	defer running.mu.Unlock()
	if !slices.Contains(running.line, place) {
		running.line = append(running.line, place)
	}
	if running.next() != place {
		return false, 0
	}
	now := time.Now()
	if len(running.places) >= running.most {
		wait, ok := running.spare(place.tenant, now)
		if !ok || wait > 0 {
			return false, wait
		}
	}
	need := int64(0)
	if !place.begun {
		if place.first.IsZero() {
			place.first = now
		}
		need = running.expected(place.tenant, now)
		for other, since := range running.places {
			if now.Sub(since) < settled {
				need += running.expected(other.tenant, now)
			}
		}
		if !place.pool.hasIdle() {
			need += workerMemory
		}
		waits := len(running.places) > 0 || runmemory.Short() && now.Sub(place.first) < firstWaits && runmemory.OthersHold(place.ctx)
		if waits && !runmemory.Fits(need) {
			return false, roomEvery
		}
	}
	running.places[place] = now
	running.atWork[place.tenant]++
	running.leaveLine(place)
	place.begun = true
	if next := running.next(); next != nil && !next.begun && !runmemory.Fits(need+running.expected(next.tenant, now)+workerMemory) {
		// The memory that this one's process takes shows by then.
		time.AfterFunc(roomEvery, func() {
			running.mu.Lock()
			defer running.mu.Unlock()
			running.wake()
		})
	} else {
		running.wake()
	}
	return true, 0
}

func (running *running) end(place *place) {
	running.mu.Lock()
	defer running.mu.Unlock()
	delete(running.places, place)
	if running.atWork[place.tenant]--; running.atWork[place.tenant] == 0 {
		delete(running.atWork, place.tenant)
	}
	running.wake()
}

// giveUp takes a place that waits no longer out of the line.
func (running *running) giveUp(place *place) {
	running.mu.Lock()
	defer running.mu.Unlock()
	running.leaveLine(place)
	running.wake()
}

func (running *running) leaveLine(place *place) {
	if at := slices.Index(running.line, place); at >= 0 {
		running.line = slices.Delete(running.line, at, at+1)
	}
}

// wake has the next one look. Whatever changes whose turn it is calls it.
func (running *running) wake() {
	if next := running.next(); next != nil {
		select {
		case next.turn <- struct{}{}:
		default:
		}
	}
}

func (running *running) count() int {
	running.mu.Lock()
	defer running.mu.Unlock()
	return len(running.places)
}

// newPlace is the place of a tenant's job, which has no slot yet.
func (pool *Pool) newPlace(ctx context.Context, tenant string) *place {
	place := &place{pool: pool, tenant: tenant, turn: make(chan struct{}, 1)}
	place.ctx, place.cancel = context.WithCancel(ctx)
	return place
}

// enter waits for a slot, and for memory to use it. The context it returns is the
// job's.
func (pool *Pool) enter(ctx context.Context, tenant string) (context.Context, *place, error) {
	place := pool.newPlace(ctx, tenant)
	if !place.take() {
		place.done()
		return nil, nil, ctx.Err()
	}
	return runmemory.InPlace(ctx, place.leave), place, nil
}

func (place *place) take() bool {
	running := &place.pool.running
	for begins, again := running.begin(place); !begins; begins, again = running.begin(place) {
		var look <-chan time.Time
		if again > 0 {
			look = time.After(again)
		}
		select {
		case <-place.turn:
		case <-look:
		case <-place.ctx.Done():
			running.giveUp(place)
			return false
		}
	}
	place.has = true
	place.grown = runmemory.Expect(scriptMemory)
	time.AfterFunc(settled, place.grown)
	return true
}

func (place *place) giveUp() {
	if place.has {
		place.grown()
		place.pool.running.end(place)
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

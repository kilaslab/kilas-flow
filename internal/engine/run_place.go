package engine

import (
	"context"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// runPlace is the place of one run among those that work at once, or nil where
// they are not counted. The run gives it up for as long as it waits, for memory or for
// another service.
//
// One that waits for memory is large, and only small runs may begin on its place:
// they need none, and would wait behind large ones that do nothing. One that waits for
// a service is small, and anything may begin on its place, as long as those that wait
// do not hold too much together.
type runPlace struct {
	slots  *fastSlots
	tenant string
	// workflow is whose run it is, which a worker knows once it has claimed one.
	workflow string
	// text is the size of what the run was started with, and document the workflow, if
	// it was read for this run alone.
	text     int
	document *workflow.Document
	// standIn is called when the run waits for a service, whose worker does so too.
	standIn func()

	mu sync.Mutex
	is placeState
	// service is set while the run is without its place for a service it waits for.
	service bool
	// serving is how many of the run's steps wait for a service, and asking how many for
	// memory. soon ends the moment for which the run keeps its place while some do.
	serving, asking int
	soon            *time.Timer
	// holds is what those steps hold that wait for a service, and got what all steps
	// have received so far.
	holds, got int64
	// unaside is set while the run is out, and has its data no longer counted for it.
	unaside func()
}

type placeState int

const (
	// placeless is a run that is over, or was cancelled before it had its place again.
	placeless placeState = iota
	placed
	// away is a run whose place is for small ones, and out one whose place is for any.
	away
	out
)

// outAfter is how long a run keeps its place while a step of it waits for a service. Most
// answer sooner, and then it does not have to wait for another run to have one again.
const outAfter = 20 * time.Millisecond

// lightWait is what a run may take that waits for a service without a place and leaves
// its workflow among the small ones.
const lightWait = 256 << 10

// placeOf is the place that acquire took for a run of the workflow, or
// acquireWorkers for one that is not known yet.
func (slots *fastSlots) placeOf(tenant, workflow string) *runPlace {
	return &runPlace{slots: slots, tenant: tenant, workflow: workflow, is: placed}
}

// leave gives the place up until back is called, which waits for it for as long
// as ctx, the run's, goes on. It comes free: whoever has one works, or leaves it
// to wait for memory. The tools of an agent that work beside each other share the
// place: while one of them waits, the others work on without it.
func (place *runPlace) leave(ctx context.Context) (back func()) {
	place.mu.Lock()
	defer place.mu.Unlock()
	place.goAwayLocked()
	place.asking++
	return func() {
		place.mu.Lock()
		defer place.mu.Unlock()
		place.asking--
		place.comeBack(ctx)
	}
}

// goAway gives the place up to small runs, until leave's back or free.
func (place *runPlace) goAway() {
	if place == nil {
		return
	}
	place.mu.Lock()
	defer place.mu.Unlock()
	place.goAwayLocked()
}

func (place *runPlace) goAwayLocked() {
	if place.is == placed {
		place.slots.goAway(place.tenant, place.workflow, false)
		place.is, place.service = away, false
	}
}

// waitingRun is the run of a place for its steps that wait for another service.
type waitingRun struct {
	place *runPlace
	ctx   context.Context
}

// Waits is leave for a step that waits for a service. The run keeps its place for a
// moment, and then leaves it to any other.
func (run waitingRun) Waits(holds int64) (done func()) {
	place, ctx := run.place, run.ctx
	place.mu.Lock()
	defer place.mu.Unlock()
	place.serving++
	place.holds += holds
	if place.is == out && holds > 0 {
		// It went out with less than that.
		place.comeBack(ctx)
	} else if place.serving == 1 {
		place.goSoon(ctx)
	}
	return func() {
		place.mu.Lock()
		defer place.mu.Unlock()
		place.serving--
		place.holds -= holds
		place.soon.Stop()
		place.comeBack(ctx)
	}
}

func (run waitingRun) Got(bytes int64) {
	run.place.mu.Lock()
	defer run.place.mu.Unlock()
	run.place.got += bytes
}

// goSoon has the run leave its place in a moment, if a step of it waits then. The caller
// holds the lock.
func (place *runPlace) goSoon(ctx context.Context) {
	if place.soon == nil {
		place.soon = time.AfterFunc(outAfter, func() { place.goOut(ctx) })
		return
	}
	place.soon.Reset(outAfter)
}

func (place *runPlace) goOut(ctx context.Context) {
	place.mu.Lock()
	defer place.mu.Unlock()
	switch {
	case place.is != placed || ctx.Err() != nil:
		return
	case place.asking > 0:
		place.slots.goAway(place.tenant, place.workflow, false)
		place.is, place.service = away, false
		return
	case place.serving == 0:
		return
	}
	back, takes, ok := runmemory.From(ctx).Aside(place.takes(), place.got)
	if ok && place.slots.goOut(place.tenant) {
		place.is, place.service, place.unaside = out, true, back
		if place.standIn != nil {
			place.standIn()
		}
		return
	}
	if ok {
		back()
	}
	// The place is still of use to a small run.
	place.slots.goAway(place.tenant, place.workflow, takes <= lightWait)
	place.is, place.service = away, true
}

// takes is what the run holds beside the data of its steps while it waits. The caller
// holds the lock.
func (place *runPlace) takes() int64 {
	if place.document != nil {
		var nodes []workflow.Item
		for _, node := range place.document.Nodes {
			nodes = append(nodes, workflow.Item{JSON: node.Parameters}, workflow.Item{JSON: node.Settings})
		}
		// It is there as it was read, and compiled.
		place.text, place.document = place.text+int(2*runmemory.Room(nodes)), nil
	}
	return int64(place.text) + place.holds
}

// comeBack waits for the place that the run gave up, if it did. The caller holds the
// lock.
func (place *runPlace) comeBack(ctx context.Context) {
	if was := place.is; was == away || was == out {
		place.is = placeless
		if place.slots.comeBack(ctx, place.tenant, was == out, place.service) {
			place.is = placed
		}
		place.counted()
	}
	// The step that goes on may be the last that does anything but wait.
	if place.serving+place.asking > 0 {
		place.goSoon(ctx)
	}
}

// counted ends what holds while the run is out. The caller holds the lock.
func (place *runPlace) counted() {
	if place.unaside != nil {
		place.unaside()
		place.unaside = nil
	}
}

// during is ctx for the run's steps, which leave the place while they wait.
func (place *runPlace) during(ctx context.Context) context.Context {
	if place == nil {
		return ctx
	}
	ctx = place.serves(ctx)
	return runmemory.InPlace(ctx, func() func() { return place.leave(ctx) })
}

// serves is during for a run that keeps its place while it waits for memory.
func (place *runPlace) serves(ctx context.Context) context.Context {
	if place.slots.maxOut == 0 {
		return ctx
	}
	return awaiting.With(ctx, waitingRun{place, ctx})
}

// ran is called when all steps of the run are done, with whether it was large.
func (place *runPlace) ran(large bool) {
	if place != nil {
		place.slots.mu.Lock()
		defer place.slots.mu.Unlock()
		place.slots.note(place.workflow, large)
	}
}

// over is called when only the trace of the run is left to write. A large run waits
// for others with that, so it does not keep its place.
func (place *runPlace) over(large bool) {
	if place != nil && large {
		place.goAway()
	}
}

// free gives the place up for good.
func (place *runPlace) free() {
	if place == nil {
		return
	}
	place.mu.Lock()
	defer place.mu.Unlock()
	switch place.is {
	case placed:
		place.slots.release(place.tenant)
	case away, out:
		place.slots.stayAway(place.tenant, place.is == out)
	}
	place.is = placeless
	place.counted()
}

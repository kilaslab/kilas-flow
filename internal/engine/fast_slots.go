package engine

import (
	"context"
	"errors"
	"math"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// ErrFastBusy is returned when every place for a fast run stayed taken for as
// long as a request may wait for one. Nothing ran, so the caller may retry.
var ErrFastBusy = errors.New("every place for a fast run is taken")

// fastSlots hands out the places fast runs execute in.
//
// Tenants take turns: a place that comes free goes to the next tenant in line
// and not to the next request, so one tenant's flood makes its own requests
// wait and costs another tenant one turn. When the line is full, the tenant
// with the longest one loses its newest request. No tenant may take the last
// quarter of the places, so one whose runs are slow leaves room for the rest.
// A tenant whose plan allows fewer runs at once is passed over while it has
// that many.
//
// The workers may have all places, and so may one tenant's runs in the queue. Once all
// were taken for a while and none was given anew, a tenant with no run at work gets one
// more beside them (see beside). Its runs waited until one of those was over otherwise,
// which may take as long as a workflow may.
//
// A run that waits for the memory of other large runs gives its place up
// meanwhile (see runPlace), for small runs: more large ones than places would only
// hold what the others wait for. So only a workflow whose runs were small lately
// begins on such a place, and not one without a run yet, or whatever a worker
// claims next. Two workers beside the others may: one that claims only runs that are
// small as far as is known (see smallRuns), and the one that begins the run which room
// was made for, since those that are away wait for that one.
//
// A request that may begin there goes before the others of its tenant that wait for a
// place, and gets into a full line in the place of one of them. Once it waited too long
// it is in the queue behind all that is there, while its caller waits. The others lose
// little: they end up in the queue too, and the workers, who begin what is there, have
// their own turn.
//
// A run in the queue costs many times what one in the line does, so those that are left
// over are not to slow the rest down. So many may wait as there is memory for, and for
// longer as long as their turn is near (see stays), but for those of a workflow with
// large runs, and less so beside large runs. Runs whose callers have their answer already wait beside the requests of
// their tenant, and have every other turn while there are both.
type fastSlots struct {
	mu      sync.Mutex
	free    int
	waiting int
	// places is how many there are.
	places int
	// maxWaiting refuses at once what could not be served in time anyway, so
	// an overload costs the server a refusal and not a queue. It is for the largeOnes,
	// the requests that wait and whose workflow had large runs lately.
	maxWaiting, largeOnes int
	// maxAnswered is how many bytes the runs may hold that wait and whose callers have
	// their answer, and answeredBytes what they hold, with those that are about to wait.
	// No caller holds back the next ones.
	maxAnswered, answeredBytes int
	// roomy is runmemory.Roomy. Where it is false none of these waits, nor a request that
	// could be stored in the queue.
	roomy func() bool
	// maxLine is how many may wait in all, if that is more, and longest how many times
	// as long as they asked for.
	maxLine, longest int
	// ending is closed once the server stops. Nobody waits for longer then.
	ending <-chan struct{}
	// share is how many places one tenant may have.
	share   int
	tenants map[string]*fastTenant
	// turns is every tenant with a request waiting, next one first.
	turns []*fastTenant
	// away is how many runs gave their place up for a while, and maxAway from how
	// many on nothing begins on such a place.
	away, maxAway int
	// returning are those of them that want one again. They go before every
	// request.
	returning []*fastWaiter
	// out is how many runs wait for another service without a place, and maxOut how
	// many may, or 0 for none. They are small (see runmemory.Account.Aside), so that
	// anything may begin on a place that such a run left.
	out, maxOut int
	// stuck is when a run last had to go on beside those that work (see unstick).
	stuck time.Time
	// claimed is how many runs of each tenant have a place that a worker took, and of
	// othersRun how many such places have no run yet.
	claimed map[string]int
	// beside is whose run began beside the others, as in claimed, until that tenant has
	// none at work, or empty if nobody stands there.
	beside string
	// gave is when a place was last given that is not beside the others, and looks
	// whether someone looks again once that is long enough ago.
	gave  time.Time
	looks bool
	// ran has the workflows that had a run, and until when one counts as one with
	// large runs. lastLarge is when the last one was seen.
	ran       map[string]time.Time
	lastLarge time.Time
}

type fastTenant struct {
	id      string
	running int
	// limit is the tenant's own cap, never more than the share.
	limit int
	// patient waits outside the bounds of the line: it is this process's own
	// workers, of which there are few, and not requests.
	patient bool
	queue   []*fastWaiter // oldest first
	// answered are the runs that nobody waits for, oldest first, and answeredNext says
	// that one of them has the next turn.
	answered     []*fastWaiter
	answeredNext bool
	// unknown is how many of the queue are not known to be small, and large how many of
	// both are known to be large.
	unknown, large int
	// turns tells how often the tenant was given a place.
	turns pace
	// away is how many of its runs gave their place up for a while, and out how many
	// wait for another service.
	away, out int
}

type fastWaiter struct {
	// workflow is whose run is to begin, or empty if that is not known, or one of
	// anyRun, smallRuns, roomyRun and othersRun for a worker.
	workflow string
	// tenant is set for a run that comes back, owner if a worker claimed it, and out if
	// it does from a wait for another service. service is set for one that waited for a
	// service, out or not.
	tenant       *fastTenant
	owner        string
	out, service bool
	// small and large are what was known of its workflow when it got into the line.
	small, large bool
	// answered is set for a run whose caller does not wait for it, and brief for a
	// request that has to be stored in time.
	answered, brief bool
	// late is set for one that has waited for as long as it asked and goes on to. Its
	// turn comes before that of the small ones behind it.
	late bool
	// settled is closed when the request got a place or lost its turn.
	settled chan struct{}
	// given and lost say which. They are set under the lock, so a request that
	// stops waiting in the same instant knows whether it holds a place.
	given, lost bool
}

func newFastSlots(places int) *fastSlots {
	return &fastSlots{places: places, free: places, maxWaiting: places * 8, maxAway: places * 2, share: places - places/4, roomy: runmemory.Roomy,
		tenants: map[string]*fastTenant{}, claimed: map[string]int{}, ran: map[string]time.Time{}}
}

// lineMemory is what a request in the line is taken to hold, beside its connection and
// its body, which are there wherever it waits.
const lineMemory = 4 << 10

// answeredMemory is what a run holds whose caller has its answer, which is all that it
// needs to begin, beside answeredCopies of its input. One waits with up to answeredInput
// of that: its text, the strings in it and its values.
const (
	answeredMemory = 8 * lineMemory
	answeredCopies = 3
	answeredInput  = 64 << 10
)

// longerLine lets as many requests wait as a sixteenth of the server's memory holds, and
// for up to longest times as long as they asked for, until ending is closed.
func (slots *fastSlots) longerLine(longest int, ending <-chan struct{}) {
	slots.longest, slots.ending = longest, ending
	slots.maxLine = int(min(debug.SetMemoryLimit(-1)/16/lineMemory, 10_000))
	slots.maxAnswered = max(slots.maxLine*lineMemory, slots.maxWaiting*answeredMemory)
}

// acquire takes a place for a run of one of tenant's workflows, waiting at most
// wait, or a few times that where its turn is near. The caller releases it with release.
func (slots *fastSlots) acquire(ctx context.Context, tenant, workflow string, limit int, wait time.Duration) error {
	most := slots.share
	if limit > 0 {
		most = min(limit, slots.share)
	}
	return slots.take(ctx, tenant, workflow, most, wait)
}

// acquireAnswered is acquire for a run whose caller has its answer already, and which
// reserve made so much room for.
func (slots *fastSlots) acquireAnswered(ctx context.Context, tenant, workflow string, room int, wait time.Duration) error {
	defer slots.unreserve(room)
	return slots.takeFor(ctx, tenant, &fastWaiter{workflow: workflow, answered: true}, slots.share, wait)
}

// acquireBriefly is acquire for a request that is to be stored while it has a place.
func (slots *fastSlots) acquireBriefly(ctx context.Context, tenant, workflow string, wait time.Duration) error {
	return slots.takeFor(ctx, tenant, &fastWaiter{workflow: workflow, brief: true}, slots.share, wait)
}

// reserve makes room in the line for a run of the workflow with so much input, which is to
// be stored and answered first. It answers how much room that is, or 0 if there is none.
// acquireAnswered or unreserve follows.
func (slots *fastSlots) reserve(workflow string, input int) (room int) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	select {
	case <-slots.ending:
		return 0
	default:
	}
	room = answeredMemory + answeredCopies*input
	if slots.answeredBytes+room > slots.maxAnswered || !slots.hasRoom(&fastWaiter{large: slots.hadLarge(workflow)}) {
		return 0
	}
	slots.answeredBytes += room
	return room
}

// unreserve gives the room back.
func (slots *fastSlots) unreserve(room int) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.answeredBytes -= room
}

// longestWait is how many times as long as it asked for a request stays in the line. A
// fast run has to be refused before its request is out of time, and a run that is stored
// before it is answered has to have time left for that.
const (
	longestWait     = 10
	longestWaitFast = 4
)

// What a worker takes a place for, before it knows which run it gets. No workflow has
// such an ID.
const (
	anyRun = ""
	// smallRuns is for a run that is small as far as is known. It begins on a place
	// that a waiting run left, and only while there is none for any run.
	smallRuns = "\x00small"
	// roomyRun is for the run that room was made for.
	roomyRun = "\x00roomy"
	// othersRun is for a run of a tenant that has none at work. It begins beside the
	// others only.
	othersRun = "\x00others"
)

// acquireWorkers takes a place for a worker, which may have all of them, waiting for
// as long as ctx lets it.
func (slots *fastSlots) acquireWorkers(ctx context.Context, what string) error {
	if what == othersRun {
		return slots.take(ctx, othersTurn, what, math.MaxInt, forever)
	}
	return slots.take(ctx, workersPlace, what, math.MaxInt, forever)
}

// forever is the wait of one that only its context ends.
const forever = time.Duration(-1)

// othersTurn is the worker for othersRun in the line. Under the name of the others, its
// turn beside the places would cost them theirs in the line each time.
const othersTurn = "\x00others' turn"

// runsFor is who has the place that one in the line gets. The caller holds the lock.
func (slots *fastSlots) runsFor(tenant *fastTenant) *fastTenant {
	if tenant.id == othersTurn {
		return slots.of(workersPlace, math.MaxInt)
	}
	return tenant
}

func (slots *fastSlots) take(ctx context.Context, tenant, workflow string, most int, wait time.Duration) error {
	return slots.takeFor(ctx, tenant, &fastWaiter{workflow: workflow}, most, wait)
}

func (slots *fastSlots) takeFor(ctx context.Context, tenant string, waiter *fastWaiter, most int, wait time.Duration) error {
	workflow := waiter.workflow
	slots.mu.Lock()
	state := slots.of(tenant, most)
	if slots.mayBegin(state, workflow) {
		ordinary := slots.left() > 0
		slots.takes(slots.runsFor(state))
		slots.forget(state)
		if !ordinary {
			slots.standsBeside(besideFor(tenant, workflow))
		}
		// It may have been the last place for any run, so that those left are for
		// small ones now.
		slots.handOut()
		slots.mu.Unlock()
		return nil
	}
	// One that waits for nothing does not get into the line, where it would take the
	// place of another.
	if ctx.Err() != nil || wait == 0 {
		slots.forget(state)
		slots.mu.Unlock()
		if wait == 0 {
			return ErrFastBusy
		}
		return context.Cause(ctx)
	}
	inTurns := state.waiting() > 0
	waiter.settled, waiter.small, waiter.large = make(chan struct{}), slots.small(workflow), slots.hadLarge(workflow)
	if !state.patient && !waiter.answered && !slots.hasRoom(waiter) && !slots.dropFor(state, waiter) {
		slots.forget(state)
		slots.mu.Unlock()
		return ErrFastBusy
	}
	if !inTurns {
		slots.turns = append(slots.turns, state)
	}
	line := state.line(waiter)
	*line = append(*line, waiter)
	slots.count(state, waiter, 1)
	slots.lookLater()
	slots.mu.Unlock()

	longest := slots.longest
	if waiter.brief {
		longest = min(longest, longestWaitFast)
	}
	var over <-chan time.Time
	if wait != forever {
		timer := time.NewTicker(wait)
		defer timer.Stop()
		over = timer.C
	}
	var cause error
	for waits := 1; cause == nil; waits++ {
		select {
		case <-waiter.settled:
			cause = ErrFastBusy
		case <-ctx.Done():
			cause = context.Cause(ctx)
		case <-over:
			if !slots.stays(state, waiter, wait, waits, longest) {
				cause = ErrFastBusy
			}
		}
	}
	slots.mu.Lock()
	defer slots.mu.Unlock()
	switch {
	case waiter.given:
		return nil
	case waiter.lost:
		return ErrFastBusy
	}
	*line = slices.DeleteFunc(*line, func(other *fastWaiter) bool { return other == waiter })
	slots.count(state, waiter, -1)
	if state.waiting() == 0 {
		slots.leaveTurns(state)
	}
	slots.forget(state)
	return cause
}

// stays reports whether a request goes on to wait that waited so many times what it asked
// for, of longest: its turn comes within the time left if its tenant goes on to have as
// many as just now. Beside large runs that is a guess: they take the places for longer
// than those before them did. So one may wait twice as long then and not longer, for in
// the queue it passes them.
func (slots *fastSlots) stays(tenant *fastTenant, waiter *fastWaiter, wait time.Duration, waits, longest int) bool {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	if waiter.given || waiter.lost {
		return true
	}
	select {
	case <-slots.ending:
		return false
	default:
	}
	before := slices.Index(*tenant.line(waiter), waiter)
	if len(tenant.queue) > 0 && len(tenant.answered) > 0 {
		before *= 2
	}
	if (waiter.answered || waiter.brief) && !slots.roomy() {
		return false // it is as well off in the queue, which is not in memory
	}
	if time.Since(slots.lastLarge) < largeLately {
		longest = min(longest, 2)
	}
	left := wait * time.Duration(longest-waits)
	waiter.late = !slots.hadLarge(waiter.workflow) && before < tenant.turns.within(left, time.Now())
	return waiter.late
}

// line is where the waiter stands among those of its tenant.
func (tenant *fastTenant) line(waiter *fastWaiter) *[]*fastWaiter {
	if waiter.answered {
		return &tenant.answered
	}
	return &tenant.queue
}

// waiting is how many of the tenant's wait.
func (tenant *fastTenant) waiting() int { return len(tenant.queue) + len(tenant.answered) }

// hasRoom reports whether the line has room for one more. The caller holds the lock.
func (slots *fastSlots) hasRoom(waiter *fastWaiter) bool {
	return slots.waiting < max(slots.maxWaiting, slots.maxLine) && (!waiter.large || slots.largeOnes < slots.maxWaiting)
}

// pace tells how often something happened lately. Its zero value is one that never did.
type pace struct {
	// since is when now began to be counted. before is the count of the time before it.
	since       time.Time
	now, before int
}

const paceWindow = 500 * time.Millisecond

func (pace *pace) count(at time.Time) {
	pace.turn(at)
	pace.now++
}

func (pace *pace) turn(at time.Time) {
	switch passed := at.Sub(pace.since); {
	case passed >= 2*paceWindow:
		pace.since, pace.now, pace.before = at, 0, 0
	case passed >= paceWindow:
		pace.since, pace.now, pace.before = pace.since.Add(paceWindow), 0, pace.now
	}
}

// within is how often it happens in so much time if it goes on like this.
func (pace *pace) within(wait time.Duration, at time.Time) int {
	pace.turn(at)
	passed := at.Sub(pace.since)
	return int(float64(pace.now+pace.before) * float64(wait) / float64(passed+paceWindow))
}

// of is the tenant, whose runs may have so many places. The caller holds the lock.
func (slots *fastSlots) of(tenant string, most int) *fastTenant {
	state := slots.tenants[tenant]
	if state == nil {
		state = &fastTenant{id: tenant}
		slots.tenants[tenant] = state
	}
	state.limit, state.patient = most, most == math.MaxInt
	return state
}

// mayBegin reports whether a run may begin now. The caller holds the lock.
func (slots *fastSlots) mayBegin(tenant *fastTenant, workflow string) bool {
	if !tenant.mayRun() {
		return false
	}
	left := slots.left()
	if left <= 0 {
		return slots.mayStandBeside(tenant, workflow)
	}
	switch workflow {
	case othersRun:
		return false
	case smallRuns:
		return left <= slots.away && slots.away < slots.maxAway
	case roomyRun:
		return true
	}
	if slots.small(workflow) {
		return slots.away < slots.maxAway
	}
	return left > slots.away && tenant.running+tenant.away < tenant.limit
}

// left is how many places are free. The run beside them has none of them, so whoever of
// the others is over leaves one. The caller holds the lock.
func (slots *fastSlots) left() int {
	if slots.beside != "" {
		return slots.free + 1
	}
	return slots.free
}

// besideAfter is how long all places have been taken before there is one beside them.
const besideAfter = time.Second

// fewPlaces is how many places a server has that is to do little at once.
const fewPlaces = 3

// strict is whether no more runs may work than there are places, because there are a few
// only, or because somebody set how many runs may be under way (see maxOut).
func (slots *fastSlots) strict() bool { return slots.places <= fewPlaces || slots.maxOut == 0 }

// longTaken reports whether there may be a place beside the others now: all have been
// taken for a while, and nobody is beside them. The caller holds the lock.
func (slots *fastSlots) longTaken() bool {
	return !slots.strict() && slots.beside == "" && slots.free == 0 && time.Since(slots.gave) >= besideAfter
}

// besideFor is whose run a worker, or a request of the tenant, stands beside the others
// with.
func besideFor(tenant, workflow string) string {
	if workflow == othersRun {
		return othersRun
	}
	return tenant
}

// standsBeside notes that the run that was just given a place is beside the others, and
// whose it is, or othersRun. The caller holds the lock.
func (slots *fastSlots) standsBeside(whose string) {
	slots.beside = whose
	if whose == othersRun {
		slots.claimed[whose]++
	}
}

// leavesBeside has nobody stand beside the others if that was the tenant's last run at
// work. Where it has another by now, either counts as the one beside. The caller holds
// the lock.
func (slots *fastSlots) leavesBeside(tenant string) {
	if slots.beside == tenant && slots.atWork(tenant) == 0 {
		slots.beside = ""
	}
}

// mayStandBeside reports whether a run may begin beside those that have all places, which one may
// at a time. Its tenant has no other at work, and it needs no memory that large ones wait
// for. The caller holds the lock.
func (slots *fastSlots) mayStandBeside(tenant *fastTenant, workflow string) bool {
	switch {
	case !slots.longTaken():
		return false
	case workflow == othersRun:
		return slots.away == 0
	case tenant.patient || slots.atWork(tenant.id) > 0:
		return false
	}
	return slots.away == 0 || slots.away < slots.maxAway && slots.small(workflow)
}

// atWork is how many runs of a tenant have a place. The caller holds the lock.
func (slots *fastSlots) atWork(tenant string) int {
	runs := slots.claimed[tenant]
	if state := slots.tenants[tenant]; state != nil {
		runs += state.running
	}
	return runs
}

// tenantsAtWork is the tenants that have a run with a place.
func (slots *fastSlots) tenantsAtWork() (tenants []string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	for tenant := range slots.claimed {
		if tenant != othersRun {
			tenants = append(tenants, tenant)
		}
	}
	for tenant, state := range slots.tenants {
		if tenant != workersPlace && state.running > 0 && slots.claimed[tenant] == 0 {
			tenants = append(tenants, tenant)
		}
	}
	return tenants
}

// holds notes that a run that a worker claimed for a tenant has a place.
func (slots *fastSlots) holds(tenant string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.claimed[tenant]++
}

// holdsNone notes that it has none any more, and reports whether it was the one beside the
// others.
func (slots *fastSlots) holdsNone(tenant string) (wasBeside bool) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	wasBeside = slots.beside == tenant
	slots.letsGo(tenant)
	return wasBeside && slots.beside == ""
}

// holdsStill takes holdsNone back.
func (slots *fastSlots) holdsStill(tenant string, wasBeside bool) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.claimed[tenant]++
	if wasBeside && slots.beside == "" && slots.free < 0 {
		slots.beside = tenant
	}
}

func (slots *fastSlots) letsGo(tenant string) {
	if slots.claimed[tenant]--; slots.claimed[tenant] == 0 {
		delete(slots.claimed, tenant)
	}
	slots.leavesBeside(tenant)
}

// found notes that the worker beside the others claimed a run of the tenant.
func (slots *fastSlots) found(tenant string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.claimed[tenant]++
	if slots.beside == othersRun {
		slots.beside = tenant
	}
	slots.letsGo(othersRun)
}

// lookLater has the places handed out again once one may begin beside the others: nobody
// gives one back then. The caller holds the lock.
func (slots *fastSlots) lookLater() {
	if slots.strict() {
		return
	}
	wait := besideAfter - time.Since(slots.gave)
	if slots.looks || wait <= 0 || slots.beside != "" || slots.free != 0 || len(slots.turns) == 0 && len(slots.returning) == 0 {
		return
	}
	slots.looks = true
	time.AfterFunc(wait, func() {
		slots.mu.Lock()
		defer slots.mu.Unlock()
		slots.looks = false
		slots.handOut()
	})
}

// small reports whether the workflow's runs were small lately, as far as they are
// known. The caller holds the lock.
func (slots *fastSlots) small(workflow string) bool {
	until, ran := slots.ran[workflow]
	return ran && !time.Now().Before(until)
}

// hadLarge reports whether the workflow had a large run lately. The caller holds the lock.
func (slots *fastSlots) hadLarge(workflow string) bool {
	return time.Now().Before(slots.ran[workflow])
}

// largeFor is how long a workflow counts as one with large runs after the last.
const largeFor = 10 * time.Minute

// largeLately is for how long after a large run there may be more of them at work.
const largeLately = 5 * time.Second

// mostRan is how many workflows are remembered. A server with more forgets them
// all now and then: the next run of each is as good as its first.
const mostRan = 10_000

// note remembers whether a run of the workflow was large. The caller holds the lock.
func (slots *fastSlots) note(workflow string, large bool) {
	until, ran := slots.ran[workflow]
	switch {
	case workflow == "" || ran && !large:
		return
	case large:
		slots.lastLarge = time.Now()
		until = slots.lastLarge.Add(largeFor)
	}
	if !ran && len(slots.ran) >= mostRan {
		clear(slots.ran)
	}
	slots.ran[workflow] = until
}

// large is the workflows that had a large run lately.
func (slots *fastSlots) large() (workflows []string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	now := time.Now()
	for workflow, until := range slots.ran {
		if now.Before(until) {
			workflows = append(workflows, workflow)
		}
	}
	return workflows
}

// goOut is release for a small run that waits for another service and comes back. It
// reports false if as many do already as may. One tenant may have three quarters of
// them, as it may of the places, and so may the runs of the queue.
func (slots *fastSlots) goOut(tenant string) bool {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	state := slots.tenants[tenant]
	if slots.out >= slots.maxOut || state.out >= slots.maxOut-slots.maxOut/4 {
		return false
	}
	slots.out++
	state.out++
	slots.giveBack(tenant)
	return true
}

// outOf is how many runs of the tenant wait for another service.
func (slots *fastSlots) outOf(tenant string) int {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	if state := slots.tenants[tenant]; state != nil {
		return state.out
	}
	return 0
}

// goAway is release for a run that comes back, or that is over soon. A large one waits
// for memory, and small says that this one only holds more than may go out.
func (slots *fastSlots) goAway(tenant, workflow string, small bool) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.goesAway(tenant, workflow, small)
}

// goAside is goAway for a run that could as well keep its place. It does once as many are
// away as may be for others to begin.
func (slots *fastSlots) goAside(tenant, workflow string, small bool) bool {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	if slots.away >= slots.maxAway {
		return false
	}
	slots.goesAway(tenant, workflow, small)
	return true
}

func (slots *fastSlots) goesAway(tenant, workflow string, small bool) {
	if !small {
		slots.note(workflow, true)
	}
	slots.away++
	slots.tenants[tenant].away++
	slots.giveBack(tenant)
}

// comeBack takes a place again for a run that went away: the next one that its
// tenant may have, before any request. It waits as long as ctx goes on, and
// reports whether it has one. owner is its tenant where a worker claimed it. A run
// that waited for another service does not wait without end (see unstick).
func (slots *fastSlots) comeBack(ctx context.Context, tenant, owner string, out, service bool) bool {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	state := slots.tenants[tenant]
	waiter := &fastWaiter{tenant: state, owner: owner, out: out, service: service, settled: make(chan struct{})}
	slots.returning = append(slots.returning, waiter)
	slots.handOut()
	came, looks := time.Now(), time.NewTicker(stuckNext/2)
	defer looks.Stop()
	for !waiter.given && ctx.Err() == nil {
		slots.mu.Unlock()
		tries := false
		select {
		case <-waiter.settled:
		case <-ctx.Done():
		case <-looks.C:
			tries = true
		}
		slots.mu.Lock()
		if tries && service && !waiter.given {
			slots.unstick(waiter, time.Since(came))
		}
	}
	if !waiter.given {
		slots.returning = slices.DeleteFunc(slots.returning, func(other *fastWaiter) bool { return other == waiter })
		slots.isBack(state, out)
	}
	return waiter.given
}

// lost is for a run without a place that wants one again, as one that is away.
func (slots *fastSlots) lost(tenant string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	state := slots.tenants[tenant]
	if state == nil {
		most := slots.share
		if tenant == workersPlace {
			most = math.MaxInt
		}
		state = slots.of(tenant, most)
	}
	slots.away++
	state.away++
}

// stayAway is for a run that is over while it is away.
func (slots *fastSlots) stayAway(tenant string, out bool) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.isBack(slots.tenants[tenant], out)
}

// isBack is called for a run that is not away any more. The caller holds the lock.
func (slots *fastSlots) isBack(tenant *fastTenant, out bool) {
	slots.returned(tenant, out)
	slots.handOut()
	slots.forget(tenant)
}

// back gives a run its place again. The caller holds the lock.
func (slots *fastSlots) back(waiter *fastWaiter) {
	slots.returned(waiter.tenant, waiter.out)
	slots.give(waiter.tenant, waiter)
	if waiter.owner != "" {
		slots.claimed[waiter.owner]++
	}
}

const (
	// stuckAfter is how long a run waits for its place until it goes on beside those that
	// work. Once one had to, another does each stuckNext, for stuckFor, or each stuckMany
	// while as many work without a place as there are places.
	stuckAfter = 15 * time.Second
	stuckNext  = 2 * time.Second
	stuckMany  = 5 * time.Second
	stuckFor   = time.Minute
)

// unstick has the run go on without a place that came free, if it is the first that waits
// after a service and has done so for too long. The runs that have a place may all wait
// for what this one holds, or one behind it, so each has its turn some time. The caller
// holds the lock.
func (slots *fastSlots) unstick(waiter *fastWaiter, waited time.Duration) {
	most := stuckAfter
	if since := time.Since(slots.stuck); !slots.stuck.IsZero() && since < stuckFor {
		if most = stuckNext; slots.free <= -slots.maxAway/2 {
			most = stuckMany
		}
		if since < most {
			return
		}
	}
	first := slices.IndexFunc(slots.returning, func(other *fastWaiter) bool { return other.service })
	if waited >= most && slots.returning[first] == waiter {
		slots.stuck = time.Now()
		slots.returning = slices.Delete(slots.returning, first, first+1)
		slots.back(waiter)
	}
}

func (slots *fastSlots) returned(tenant *fastTenant, out bool) {
	if out {
		slots.out--
		tenant.out--
		return
	}
	slots.away--
	tenant.away--
}

// release gives back a place acquire handed out, to the next tenant in line.
func (slots *fastSlots) release(tenant string) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.giveBack(tenant)
}

func (slots *fastSlots) giveBack(tenant string) {
	state := slots.tenants[tenant]
	state.running--
	slots.free++
	slots.leavesBeside(tenant)
	slots.handOut()
	slots.forget(state)
}

// handOut gives the free places to those who wait. The caller holds the lock.
func (slots *fastSlots) handOut() {
	for index := 0; slots.left() > 0 && index < len(slots.returning); {
		waiter := slots.returning[index]
		if !waiter.tenant.mayRun() {
			index++
			continue
		}
		slots.returning = slices.Delete(slots.returning, index, index+1)
		slots.back(waiter)
	}
	for index := 0; slots.left() > 0 && index < len(slots.turns); {
		next := slots.turns[index]
		if !next.mayRun() {
			index++
			continue
		}
		waiter := slots.nextOf(next)
		if waiter == nil {
			index++
			continue
		}
		next.answeredNext = !waiter.answered
		slots.count(next, waiter, -1)
		next.turns.count(time.Now())
		slots.give(next, waiter)
		slots.hadTurn(index)
	}
	slots.handOutBeside()
	slots.lookLater()
}

// handOutBeside gives the place beside the others, if there is one now.
func (slots *fastSlots) handOutBeside() {
	if !slots.longTaken() {
		return
	}
	for index, waiter := range slots.returning {
		id := waiter.tenant.id
		if waiter.owner != "" {
			id = waiter.owner
		}
		if waiter.tenant.mayRun() && slots.atWork(id) == 0 {
			slots.returning = slices.Delete(slots.returning, index, index+1)
			slots.back(waiter)
			slots.standsBeside(id)
			return
		}
	}
	for index, next := range slots.turns {
		if waiter := slots.nextOf(next); waiter != nil {
			next.answeredNext = !waiter.answered
			slots.count(next, waiter, -1)
			next.turns.count(time.Now())
			slots.give(slots.runsFor(next), waiter)
			slots.standsBeside(besideFor(next.id, waiter.workflow))
			slots.hadTurn(index)
			slots.forget(next)
			return
		}
	}
}

// nextOf takes the one that may begin out of a tenant's lines, or returns nil if there is
// none. The caller holds the lock.
func (slots *fastSlots) nextOf(tenant *fastTenant) *fastWaiter {
	lines := [2]*[]*fastWaiter{&tenant.queue, &tenant.answered}
	if tenant.answeredNext {
		lines[0], lines[1] = lines[1], lines[0]
	}
	for _, line := range lines {
		place := slices.IndexFunc(*line, func(waiter *fastWaiter) bool {
			return (waiter.late || slots.small(waiter.workflow)) && slots.mayBegin(tenant, waiter.workflow)
		})
		if place < 0 {
			place = slices.IndexFunc(*line, func(waiter *fastWaiter) bool { return slots.mayBegin(tenant, waiter.workflow) })
		}
		if place >= 0 {
			waiter := (*line)[place]
			*line = slices.Delete(*line, place, place+1)
			return waiter
		}
	}
	return nil
}

// hadTurn moves a tenant to the back of the line, or out of it with nothing left to ask
// for.
func (slots *fastSlots) hadTurn(index int) {
	next := slots.turns[index]
	slots.turns = append(slots.turns[:index:index], slots.turns[index+1:]...)
	if next.waiting() > 0 {
		slots.turns = append(slots.turns, next)
	}
}

func (slots *fastSlots) give(tenant *fastTenant, waiter *fastWaiter) {
	slots.takes(tenant)
	waiter.given = true
	close(waiter.settled)
}

func (slots *fastSlots) takes(tenant *fastTenant) {
	slots.free--
	tenant.running++
	if slots.left() >= 0 {
		slots.gave = time.Now()
	}
}

// count notes that a waiter got into the line, or with -1 that it left.
func (slots *fastSlots) count(tenant *fastTenant, waiter *fastWaiter, waiting int) {
	if tenant.patient {
		return
	}
	slots.waiting += waiting
	if !waiter.small && !waiter.answered {
		tenant.unknown += waiting
	}
	if waiter.large {
		slots.largeOnes += waiting
		tenant.large += waiting
	}
}

func (tenant *fastTenant) mayRun() bool { return tenant.running < tenant.limit }

// dropFor makes room in a full line for a request of tenant's, by refusing one of the
// tenant with the longest line: the newest whose caller has its answer, for it is as well
// off in the queue, or else the newest that is not known as small, or else the newest.
// Where only those with large runs are too many, they alone count. When that is tenant
// itself, a request takes the room only of one that goes before it in this order. It
// reports false if there is none.
func (slots *fastSlots) dropFor(tenant *fastTenant, waiter *fastWaiter) bool {
	onlyLarge := slots.waiting < max(slots.maxWaiting, slots.maxLine)
	length := func(state *fastTenant) int {
		if onlyLarge {
			return state.large
		}
		return state.waiting()
	}
	longest := tenant
	for _, state := range slots.turns {
		if !state.patient && length(state) > length(longest)+1 {
			longest = state
		}
	}
	newest := longest.newest(onlyLarge)
	if newest == nil || longest == tenant && newest.worth() >= waiter.worth() {
		return false
	}
	line := longest.line(newest)
	*line = slices.DeleteFunc(*line, func(other *fastWaiter) bool { return other == newest })
	slots.count(longest, newest, -1)
	newest.lost = true
	close(newest.settled)
	return true
}

// newest is the one of a tenant that gives its room up first.
func (tenant *fastTenant) newest(onlyLarge bool) *fastWaiter {
	for _, line := range [][]*fastWaiter{tenant.answered, tenant.queue} {
		for index := len(line) - 1; index >= 0; index-- {
			// Without any other, the newest will do, which is not worth a look at all.
			if waiter := line[index]; waiter.large || !onlyLarge && (waiter.answered || !waiter.small || tenant.unknown == 0) {
				return waiter
			}
		}
	}
	return nil
}

// worth orders those in the line by who keeps its room.
func (waiter *fastWaiter) worth() int {
	switch {
	case waiter.answered:
		return 0
	case !waiter.small:
		return 1
	}
	return 2
}

func (slots *fastSlots) leaveTurns(tenant *fastTenant) {
	for index, state := range slots.turns {
		if state == tenant {
			slots.turns = append(slots.turns[:index:index], slots.turns[index+1:]...)
			return
		}
	}
}

// forget drops a tenant with nothing running and nothing waiting.
func (slots *fastSlots) forget(tenant *fastTenant) {
	if tenant.running == 0 && tenant.waiting() == 0 && tenant.away == 0 && tenant.out == 0 {
		delete(slots.tenants, tenant.id)
	}
}

package runmemory

import (
	"math"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// elsewhere makes room for memory that is not this process's Go: SQLite's copies
// of a large text, and the processes scripts run in. Go fills what it may have
// with garbage before it collects any, up to the memory limit the server gave
// it, and the others came on top: together they went past the container's
// memory, with half of Go's part garbage.
//
// So Go's limit is lower by what they take once the two no longer fit. Nothing
// happens where no container limits the memory (see Container).
var elsewhere = outside{beside: besideGo}

type outside struct {
	mu        sync.Mutex
	container int64
	bytes     int64
	meters    map[*Meter]int64
	// expected is what those that begin are to take, which their meters don't show yet,
	// and before what all meters showed when the first of them began.
	expected, before int64
	// beside is what the process has besides Go, and kept what of it nobody had told of
	// when copies were announced last.
	beside func() int64
	kept   int64

	// asked is how often Go's limit was to change since somebody began to see to it.
	asked atomic.Int64
	// telling is held while Go is told, which may take until it has collected. It is
	// taken before mu.
	telling sync.Mutex
	// limit is Go's memory limit without them, and now what it was told last.
	// Both are 0 while it is as it was.
	limit, now int64
	// heap is what Go may take with garbage that it could collect, less what others take,
	// and garbage the percentage it was told (see CollectLess). heap is 0 where it
	// collects as usual.
	heap    int64
	garbage int
	// freed is when Go gave memory back last, and freedAt what others took then.
	freed   time.Time
	freedAt int64
}

const (
	// outsideStep is how much has to change before Go is told, since that stops
	// everything for a moment.
	outsideStep = 8 << 20
	// filledShare is the part of the container that Go and the others may fill,
	// and crowdedShare the part from which on a script has to go. What is left
	// is for what nobody counts, and for how much changes between two readings.
	filledShare  = 0.8
	crowdedShare = 0.85
	// shortShare is the part that large runs, SQLite and scripts have from
	// which on nothing is kept that only might be used again.
	shortShare = 0.3
	// worthwhile is the part of the container a script holds at least before it
	// has to go: without a small one there would be no more room than with it.
	worthwhile = 12
	// lastPart of the container, and at least lastMemory, is what a script that grows
	// must not reach whatever fills the rest: the system would end something then.
	lastPart   = 10
	lastMemory = 16 << 20
	// ownMemory is what the server holds at rest.
	ownMemory = 20 << 20
	// withGarbage is how much Go has for what it holds while it collects.
	withGarbage = 1.3
)

// Container says how much memory the container has. It is called once, after Go
// got its limit.
func Container(bytes int64) {
	elsewhere.mu.Lock()
	defer elsewhere.mu.Unlock()
	elsewhere.container = bytes
	short.most.Store(int64(float64(bytes) * shortShare))
	short.take(0)
}

// Meter is what one thing outside of Go takes, as last read.
type Meter struct {
	mu     sync.Mutex
	bytes  int64
	closed bool
}

// Set says that it takes bytes now.
func (meter *Meter) Set(bytes int64) { meter.set(bytes, false) }

// Close says that it is gone. A reading that comes late counts for nothing.
func (meter *Meter) Close() { meter.set(0, true) }

func (meter *Meter) set(bytes int64, last bool) {
	meter.mu.Lock()
	defer meter.mu.Unlock()
	if meter.closed {
		return
	}
	elsewhere.read(meter, bytes)
	by := bytes - meter.bytes
	meter.bytes, meter.closed = bytes, last
	if by != 0 {
		elsewhere.add(by)
		elsewhere.ask()
	}
}

// Crowded reports whether everything together no longer fits into the container,
// whatever Go gives back, and this is the largest of what is metered.
func (meter *Meter) Crowded() bool { return elsewhere.crowded(meter) }

// Fits reports whether the container has room for this much more outside of Go.
func Fits(bytes int64) bool {
	elsewhere.mu.Lock()
	defer elsewhere.mu.Unlock()
	if elsewhere.container <= 0 {
		return true
	}
	// The last collection has not seen what large runs took since.
	held := max(liveHeap(), short.taken.Load()-elsewhere.bytes+ownMemory)
	return float64(held)*withGarbage+float64(elsewhere.bytes+elsewhere.unseen()+bytes) <= float64(elsewhere.container)*crowdedShare
}

// shortage is whether memory runs short, and what can go then without a loss. It
// has no part in the locks above, under which Go may be told to collect.
type shortage struct {
	// most is the part of the container to be taken before it does, or 0 where
	// nothing limits it. taken is what large runs, SQLite and scripts have.
	most, taken atomic.Int64
	is          atomic.Bool

	mu    sync.Mutex
	spare map[*func()]struct{}
}

var short shortage

// Spare registers release, which lets go of what is only kept for the next one
// that needs it. It is called when large runs take much of the container.
func Spare(release func()) (done func()) {
	short.mu.Lock()
	defer short.mu.Unlock()
	if short.spare == nil {
		short.spare = map[*func()]struct{}{}
	}
	short.spare[&release] = struct{}{}
	return func() {
		short.mu.Lock()
		defer short.mu.Unlock()
		delete(short.spare, &release)
	}
}

// Short reports whether nothing should be kept that only might be used again.
func Short() bool { return short.is.Load() }

// take counts what is taken, and has what can be spared let go of when memory
// gets short.
func (shortage *shortage) take(by int64) {
	// In one piece: of two at once, the one that counted first could answer last,
	// and its answer would stay until the next change.
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	taken, most := shortage.taken.Add(by), shortage.most.Load()
	is := most > 0 && taken > most
	if was := shortage.is.Swap(is); was || !is {
		return
	}
	for release := range shortage.spare {
		go (*release)()
	}
}

// copies reports whether somebody told of bytes that no meter shows: they are for a while.
func (outside *outside) copies() bool {
	outside.mu.Lock()
	defer outside.mu.Unlock()
	return outside.bytes > outside.metered()
}

// Elsewhere says that something outside of Go takes bytes until done is called.
func Elsewhere(bytes int64) (done func()) {
	elsewhere.change(bytes)
	return func() { elsewhere.change(-bytes) }
}

// Expect says that something metered is about to take bytes, until done is called: Go
// gives back what it has too much before that grows, and not after.
func Expect(bytes int64) (done func()) {
	elsewhere.expect(bytes)
	return sync.OnceFunc(func() { elsewhere.expect(-bytes) })
}

func (outside *outside) expect(by int64) {
	outside.mu.Lock()
	if outside.expected == 0 {
		outside.before = outside.metered()
	}
	outside.expected += by
	outside.mu.Unlock()
	outside.tell()
}

// metered is what all meters show.
func (outside *outside) metered() (bytes int64) {
	for _, held := range outside.meters {
		bytes += held
	}
	return bytes
}

func (outside *outside) read(meter *Meter, bytes int64) {
	outside.mu.Lock()
	defer outside.mu.Unlock()
	if bytes == 0 {
		delete(outside.meters, meter)
		return
	}
	if outside.meters == nil {
		outside.meters = map[*Meter]int64{}
	}
	outside.meters[meter] = bytes
}

func (outside *outside) crowded(meter *Meter) bool {
	outside.mu.Lock()
	defer outside.mu.Unlock()
	mine := outside.meters[meter]
	if outside.container <= 0 || mine < outside.container/worthwhile {
		return false
	}
	for _, other := range outside.meters {
		if other > mine {
			return false
		}
	}
	others := outside.bytes + outside.unseen()
	return float64(others+liveHeap()) > float64(outside.container)*crowdedShare ||
		// Go gives garbage back only as fast as it can collect it.
		others+footprint() > outside.container-max(outside.container/lastPart, lastMemory)
}

// scriptsWait is how long something of the server's waits for the end of a script when
// both don't fit. A script that takes longer is met by what crowded says.
const (
	scriptsWait  = 2 * time.Second
	scriptsEvery = 20 * time.Millisecond
)

// waitForScripts holds back what is about to take many bytes while a script holds much
// and both together don't fit.
func (outside *outside) waitForScripts(bytes int64) {
	for began := time.Now(); outside.meetsAScript(bytes) && !Fits(bytes) && time.Since(began) < scriptsWait; {
		time.Sleep(scriptsEvery)
	}
}

// meetsAScript reports whether this is much, and a script holds much or is about to.
func (outside *outside) meetsAScript(bytes int64) bool {
	outside.mu.Lock()
	defer outside.mu.Unlock()
	if outside.container <= 0 || bytes < outside.container/worthwhile {
		return false
	}
	for _, held := range outside.meters {
		if held > outside.container/worthwhile*2 {
			return true
		}
	}
	return outside.expected > 0
}

func (outside *outside) change(by int64) {
	if by == 0 {
		return
	}
	outside.mu.Lock()
	if by > 0 {
		outside.kept = outside.unseen()
	}
	outside.mu.Unlock()
	outside.add(by)
	outside.tell()
}

// unseen is what nobody told of: SQLite keeps pages of the database, and memory of large
// rows that it had. In a small container that is a good part of it. The caller holds mu.
func (outside *outside) unseen() int64 {
	if outside.container <= 0 {
		return 0
	}
	bytes := outside.beside()
	if announced := outside.bytes - outside.metered(); announced > 0 {
		// The copies come on top of what was there, or was left of it since.
		bytes = max(bytes-announced, min(outside.kept, bytes))
	}
	if bytes < outsideStep {
		return 0
	}
	return bytes
}

// besideGo is the private memory of the process that Go does not have, or 0 where that
// can't be read.
func besideGo() int64 {
	return besideOf(footprint, func() int64 { return Private("self") })
}

// besideOf is what the process has beside Go. Go's part is read before and after, and the
// larger counts: neither what it gives back meanwhile nor what it takes is memory of others.
func besideOf(inGo, private func() int64) int64 {
	before := inGo()
	all := private()
	return max(all-max(before, inGo()), 0)
}

// Private is the memory that a process has for itself, without the files it reads, or 0
// where that can't be read.
func Private(process string) int64 {
	text, err := os.ReadFile("/proc/" + process + "/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(text))
	if len(fields) < 3 {
		return 0
	}
	resident, _ := strconv.ParseInt(fields[1], 10, 64)
	shared, _ := strconv.ParseInt(fields[2], 10, 64)
	return max(resident-shared, 0) * int64(os.Getpagesize())
}

func (outside *outside) add(by int64) {
	outside.mu.Lock()
	outside.bytes += by
	outside.mu.Unlock()
	short.take(by)
}

// ask has Go told without waiting for it. Whoever reads how scripts grow has to
// go on reading: a large one takes a tenth of a small container in the time Go
// needs to collect.
func (outside *outside) ask() {
	if outside.asked.Add(1) > 1 {
		return
	}
	go func() {
		for {
			asked := outside.asked.Load()
			outside.tell()
			if outside.asked.CompareAndSwap(asked, 0) {
				return
			}
		}
	}()
}

// others is what they take, and are about to.
func (outside *outside) others() int64 {
	outside.mu.Lock()
	defer outside.mu.Unlock()
	return outside.bytes + max(outside.expected-max(outside.metered()-outside.before, 0), 0)
}

// tell sets Go's limit to what the others leave it.
func (outside *outside) tell() {
	outside.telling.Lock()
	defer outside.telling.Unlock()
	bytes := outside.others()
	outside.allow(bytes)
	outside.mu.Lock()
	container := outside.container
	bytes += outside.unseen()
	outside.mu.Unlock()
	limit := outside.limit
	if limit == 0 {
		if container <= 0 || bytes < outsideStep {
			return
		}
		if limit = debug.SetMemoryLimit(-1); limit == math.MaxInt64 {
			return
		}
	}
	past := bytes + limit - int64(float64(container)*filledShare)
	if past <= 0 {
		if outside.limit != 0 {
			debug.SetMemoryLimit(outside.limit)
			outside.limit, outside.now = 0, 0
		}
		return
	}
	if outside.limit == 0 {
		outside.limit, outside.now = limit, limit
	}
	want := max(limit-past, limit/2)
	change := want - outside.now
	if max(change, -change) < outsideStep {
		return
	}
	outside.now = want
	debug.SetMemoryLimit(want)
	if change < 0 && footprint() > want {
		debug.FreeOSMemory()
	}
}

// Roomy reports whether Go holds so little of what it may have that requests may wait in
// memory which could do so in the database: three quarters, with what goroutines take.
func Roomy() bool {
	held, most := heldOf()
	return held <= most/4*3
}

// Requests is the room that there is for requests, which Go holds. Share is the part of
// what Go may have from which on no more of them fit.
type Requests struct{ Share float64 }

// Limit is how much Go may have, or 0 if nothing limits it.
func (Requests) Limit() int64 {
	if limit := debug.SetMemoryLimit(-1); limit < math.MaxInt64 {
		return limit
	}
	return 0
}

// Fits reports whether so much fits beside what the last collection found and what
// goroutines take.
func (requests Requests) Fits(bytes int64) bool {
	held, most := heldOf()
	return float64(held+uint64(bytes)) <= float64(most)*requests.Share
}

// heldOf is what Go holds without garbage, with what goroutines take, and what it may have.
func heldOf() (held, most uint64) {
	samples := []metrics.Sample{{Name: "/gc/heap/live:bytes"}, {Name: "/memory/classes/heap/stacks:bytes"}, {Name: "/gc/gomemlimit:bytes"}}
	metrics.Read(samples)
	return samples[0].Value.Uint64() + samples[1].Value.Uint64(), samples[2].Value.Uint64()
}

// liveHeap is what the last collection could not free.
func liveHeap() int64 {
	samples := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(samples)
	return int64(samples[0].Value.Uint64())
}

// footprint is the memory Go has from the system now.
func footprint() int64 {
	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(samples)
	return int64(samples[0].Value.Uint64() - samples[1].Value.Uint64())
}

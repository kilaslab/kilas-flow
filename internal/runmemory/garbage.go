package runmemory

import (
	"os"
	"runtime"
	"runtime/debug"
	"time"
)

const (
	// roomyFrom is how large a container has to be for Go to use more of it than it needs.
	// In a smaller one garbage is what makes it run out.
	roomyFrom = 1 << 30
	// roomyShare is the part of the container that Go may take that way, less what others
	// take.
	roomyShare = 4
	// usualGarbage is how much garbage there may be when Go collects it, in percent of what
	// is in use, as Go has it by itself. mostGarbage is it where there is room.
	usualGarbage = 100
	mostGarbage  = 300
	// garbageStep is how much has to change before Go is told.
	garbageStep = 10
	// freedAgain is how long nothing is given back after Go gave back what it could, unless
	// others take much more by then.
	freedAgain = time.Second
)

// CollectLess has Go collect garbage less often while little is in use beside the memory
// of the container. Most of what a request leaves is garbage, so a server that has little
// in use spends a good part of its time on it. It is called once, after Container, with
// what the machine has, or 0. It answers how much Go may take that way, or 0 where all
// stays as it was: in a small container or on a small machine, without a limit of its own,
// whose true one nobody can tell, and where the operator set GOGC.
func CollectLess(machine int64) int64 {
	if os.Getenv("GOGC") != "" {
		return 0
	}
	roomy := elsewhere.roomy(machine)
	if roomy > 0 {
		afterEachCollection(elsewhere.collected)
	}
	return roomy
}

func (outside *outside) roomy(machine int64) int64 {
	outside.telling.Lock()
	defer outside.telling.Unlock()
	outside.mu.Lock()
	defer outside.mu.Unlock()
	room := outside.container
	if machine > 0 {
		// The limit may be more than there is.
		room = min(room, machine)
	}
	if room < roomyFrom {
		return 0
	}
	outside.heap, outside.garbage = room/roomyShare, usualGarbage
	return outside.heap
}

// collected is called after each collection, when it is known what is in use.
func (outside *outside) collected() {
	outside.telling.Lock()
	defer outside.telling.Unlock()
	outside.allow(outside.others())
}

// allow sets how much garbage there may be beside what others take. The caller holds
// telling.
func (outside *outside) allow(others int64) {
	if outside.heap == 0 {
		return
	}
	live, most := liveHeap(), max(outside.heap-others, 0)
	now := garbageFor(live, most)
	if change := now - outside.garbage; max(change, -change) >= garbageStep || now == usualGarbage && change != 0 {
		// This stops everything for a moment.
		debug.SetGCPercent(now)
		outside.garbage = now
	}
	// What is there already goes at once: whoever takes the memory does not wait.
	again := time.Since(outside.freed) >= freedAgain || others-outside.freedAt >= outside.heap/4
	if others >= outsideStep && again && footprint() > max(most, 2*live)+ownMemory {
		debug.FreeOSMemory()
		outside.freed, outside.freedAt = time.Now(), others
	}
}

// garbageFor is the percentage with which a heap with so much in use gets no larger than
// most, between the usual one and mostGarbage.
func garbageFor(live, most int64) int {
	if live <= 0 {
		return usualGarbage
	}
	return int(min(max((most-live)*100/live, usualGarbage), mostGarbage))
}

// collection is an object that nothing uses, so each collection finds it.
type collection struct{ over func() }

func afterEachCollection(do func()) {
	var again func(*collection)
	again = func(one *collection) {
		one.over()
		runtime.SetFinalizer(one, again)
	}
	runtime.SetFinalizer(&collection{over: do}, again)
}

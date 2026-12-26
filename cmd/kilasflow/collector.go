package main

import (
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
)

const (
	// roomyFrom is how much memory there has to be for the server to use more of it than
	// it needs. In a smaller container garbage is what makes it run out.
	roomyFrom = 1 << 30
	// roomyShare is the part of a container that the heap may take with its garbage before
	// it is collected as in a small one, and roomyMachineShare that of a machine, which has
	// other programs.
	roomyShare        = 4
	roomyMachineShare = 8
	// usualGarbage is how much garbage there may be when the next collection ends, in
	// percent of what is in use: Go's own default. mostGarbage is it where there is room.
	usualGarbage = 100
	mostGarbage  = 300
)

// collectLess has the collector work less often while the heap is small beside the memory
// of the container, or else of the machine. Most of what a request leaves is garbage, so
// a server that has little in use would spend a good part of its time on collecting it. It
// answers how large the heap may get that way, or 0 where all stays as it was.
func collectLess(container, machine int64) int64 {
	memory, share := container, int64(roomyShare)
	if container <= 0 {
		memory, share = machine, roomyMachineShare
	}
	if memory < roomyFrom || os.Getenv("GOGC") != "" {
		return 0
	}
	heap := memory / share
	now := usualGarbage
	afterEachCollection(func() {
		// Telling the collector stops everything for a moment.
		if next := garbageFor(liveHeap(), heap); max(next-now, now-next) >= 10 || next == usualGarbage && now != next {
			debug.SetGCPercent(next)
			now = next
		}
	})
	return heap
}

// garbageFor is the percentage with which a heap with so much in use gets no larger than
// most, between the usual one and mostGarbage.
func garbageFor(live, most int64) int {
	if live <= 0 {
		return usualGarbage
	}
	return int(min(max((most-live)*100/live, usualGarbage), mostGarbage))
}

// liveHeap is what the last collection could not free.
func liveHeap() int64 {
	samples := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(samples)
	return int64(samples[0].Value.Uint64())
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

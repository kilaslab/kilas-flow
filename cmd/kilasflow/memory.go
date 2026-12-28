package main

import (
	"io/fs"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/poller"
)

// memoryShare is how much of a container's memory the server itself may
// take before the collector works harder. The rest is for JavaScript workers,
// which are processes of their own under the same limit, and for the page
// cache.
const memoryShare = 0.7

// limitMemory tells the collector how much memory the container has, and
// returns the limit it set, or 0 where there is none to go by or GOMEMLIMIT
// names one.
//
// Without it the heap doubles between two collections whatever the container
// allows, and a run over many items is killed for garbage it no longer needs.
// The limit is soft: a run that needs more still gets it.
func limitMemory(cgroup fs.FS) int64 {
	if os.Getenv("GOMEMLIMIT") != "" {
		return 0
	}
	memory := containerMemory(cgroup)
	if memory == 0 {
		return 0
	}
	limit := int64(float64(memory) * memoryShare)
	debug.SetMemoryLimit(limit)
	return limit
}

// containerMemory is how much memory the container may use, in bytes, or 0
// where nothing limits it.
func containerMemory(cgroup fs.FS) int64 {
	// Version 2 and version 1 of the interface, as a container sees them.
	for _, name := range []string{"memory.max", "memory/memory.limit_in_bytes"} {
		text, err := fs.ReadFile(cgroup, name)
		if err != nil {
			continue
		}
		bytes, err := strconv.ParseInt(strings.TrimSpace(string(text)), 10, 64)
		// "max", and the huge number version 1 has in its place, are no limit.
		if err != nil || bytes <= 0 || bytes > math.MaxInt64/2 {
			continue
		}
		return bytes
	}
	return 0
}

// runMemoryShare is how much of a container's memory the data of large runs may
// take together, and machineRunShare how much of a machine's, which has other
// programs. What is left is for the server itself, small runs, and garbage.
const (
	runMemoryShare  = 0.6
	machineRunShare = 0.5
	// besideRunMemory is what the server needs beside that, however small the
	// container is.
	besideRunMemory = 128 << 20
	// leastRunMemory is for a container that has less than that to give. The server
	// takes about 100 MiB under load, so half of 128 MiB does not fit beside it.
	// It is enough for a run of some thousand items.
	leastRunMemory = 32 << 20
	// collecting is what a container of 256 MiB and more needs beside it. Large
	// runs make a hundred MiB of garbage while the collector works, and scripts
	// take as much. Where that leaves too little, they get runMemoryShare without
	// what the first script takes at once.
	collecting  = 280 << 20
	firstScript = 51 << 20
	// unknownRunMemory is for a machine that does not say what it has.
	unknownRunMemory = 2 << 30
)

// runMemory is what the data of large runs may take: the configured size, else
// a share of the container's memory, else of the machine's.
func runMemory(configuredMB int, container, machine int64) int64 {
	switch {
	case configuredMB > 0:
		return int64(configuredMB) << 20
	case container > 0:
		least := max(container/4, min(container/2, leastRunMemory))
		return min(int64(float64(container)*runMemoryShare),
			max(least, container-besideRunMemory),
			max(least, int64(float64(container)*runMemoryShare)-firstScript, container-collecting))
	case machine > 0:
		return int64(float64(machine) * machineRunShare)
	default:
		return unknownRunMemory
	}
}

// pollPlaces is how many triggers poll beside each other. Each may hold an answer of
// the largest size allowed, which takes four times that once it is read, and all of
// them get a quarter of the container. Two is the least: with one, a service that
// does not answer would hold up every other trigger.
func pollPlaces(container, answer int64) int {
	if container <= 0 || answer <= 0 {
		return poller.DefaultPlaces
	}
	return int(min(max(container/(16*answer), 2), poller.DefaultPlaces))
}

// liveHistory is how much the live history of ended runs may take, which a reader
// who connects late replays, and as much again that of runs that go on or wait
// while nobody reads it. 0 is the broker's default.
func liveHistory(container int64) int {
	if container <= 0 || container >= 2<<30 {
		return 0
	}
	return int(container / 32)
}

// compiledShare is the part of the container that the compiled workflows kept
// between runs may take. One that is not kept is compiled again for its next run.
const compiledShare = 16

// settledBelow is the size of a container that files on their way to the disk could
// fill.
const settledBelow = 1 << 30

// importShare is the part of the container that files on their way into data tables
// may take together. A larger file is imported while no other is.
const importShare = 8

// machineMemory is how much memory the machine has, in bytes, as Linux says it
// in proc's meminfo, or 0.
func machineMemory(proc fs.FS) int64 {
	text, err := fs.ReadFile(proc, "meminfo")
	if err != nil {
		return 0
	}
	for line := range strings.Lines(string(text)) {
		if rest, found := strings.CutPrefix(line, "MemTotal:"); found {
			kilobytes, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
			if err != nil || kilobytes <= 0 || kilobytes > math.MaxInt64>>10 {
				return 0
			}
			return kilobytes << 10
		}
	}
	return 0
}

// smallestHeapCeiling keeps the default usable in a very small container.
const smallestHeapCeiling = 64 << 20

// javaScriptHeapCeiling is the live heap at which one worker's script is
// stopped: the configured size, else the runtime's default, else half the
// container's memory where that is less. Each worker is its own process, so
// the ceiling is per worker, and a worker that exceeds it in one step is
// stopped by its address-space limit or the kernel instead.
//
// A ceiling past the container's memory is never reached: the kernel steps in
// first. It picks the worker where it picks a process, but an orchestrator may
// have it end the whole container, server included.
func javaScriptHeapCeiling(configuredMB int, containerMemory int64) uint64 {
	if configuredMB > 0 {
		return uint64(configuredMB) << 20
	}
	if containerMemory <= 0 {
		return jsrun.DefaultHeapCeiling
	}
	return min(max(uint64(containerMemory)/2, smallestHeapCeiling), jsrun.DefaultHeapCeiling)
}

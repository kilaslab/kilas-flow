package main

import (
	"io/fs"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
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

// readMemory is how much of a container's memory reading runs with much data back
// may take, for the editor and the API, or 0 where nothing limits it.
func readMemory(containerMemory int64) int64 { return containerMemory / 2 }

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

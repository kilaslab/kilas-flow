package main

import (
	"io/fs"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

// memoryShare is how much of a container's memory the server's own heap may
// take before the collector works harder. The rest is for JavaScript workers,
// which are processes of their own under the same limit, for stacks, and for
// the page cache.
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
		limit := int64(float64(bytes) * memoryShare)
		debug.SetMemoryLimit(limit)
		return limit
	}
	return 0
}

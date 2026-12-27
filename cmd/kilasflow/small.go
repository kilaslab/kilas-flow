package main

import (
	"log/slog"
	"math"
	"os"
	"runtime"

	"github.com/kilaslab/kilas-flow/internal/config"
)

const (
	// memoryPerCPU is how much of a container's memory goes with one CPU. A
	// script process holds about 23 MiB before its script has any data, and Go
	// keeps memory for each CPU it uses. A container with a memory limit and no
	// CPU limit sees every CPU of its machine, many more than it has room for:
	// one of 256 MiB does nearly twice the work with four as it does with 32.
	memoryPerCPU = 64 << 20

	// smallestContainer has room for a script beside the server, and for the data
	// of ten ordinary runs. In a smaller one runsBelow work at once.
	smallestContainer = 128 << 20
	runsBelow         = 4
)

// cpusFor is how many of the CPUs a container sees fit its memory, but at least
// fewest of them.
func cpusFor(container int64, seen, fewest int) int {
	if container <= 0 {
		return seen
	}
	return min(seen, max(int(min(container/memoryPerCPU, math.MaxInt32)), fewest))
}

// fitContainer settles what the configuration leaves open and depends on how
// much memory the container has. What an operator set stays.
func fitContainer(cfg *config.Config, container int64, log *slog.Logger) {
	seen := runtime.GOMAXPROCS(0)
	if cfg.Code.JavaScriptMaxConcurrent == 0 {
		cfg.Code.JavaScriptMaxConcurrent = cpusFor(container, seen, 1)
	}
	if cpus := cpusFor(container, seen, 2); cpus < seen && os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(cpus)
		log.Info("using fewer CPUs than there are, because more would not fit the container's memory: set GOMAXPROCS to choose the number yourself",
			"cpus", cpus, "seen", seen, "containerMiB", container>>20, "scripts", cfg.Code.JavaScriptMaxConcurrent)
	}
	if container > 0 && container < smallestContainer {
		cfg.LowerRuns(runsBelow)
		log.Warn("the container has less than 128 MiB of memory, which is enough for small workflows without Code steps: "+
			"set execution.max_concurrent to choose yourself how many run at once",
			"containerMiB", container>>20, "atOnce", cfg.Execution.MaxConcurrent)
	}
}

// receiveBuffer is how many bytes a connection may have received that nobody has read:
// 64 KiB in a container of 128 MiB, and 0 without a limit or from a gigabyte on.
func receiveBuffer(container int64) int {
	if container <= 0 || container >= 1<<30 {
		return 0
	}
	return int(max(container/2048, 32<<10))
}

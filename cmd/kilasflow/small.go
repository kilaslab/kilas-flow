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

	// roomyContainer is from where on nothing has to be held back so that the
	// server stays up, and scripts have room beside it.
	roomyContainer = 128 << 20

	// memoryPerRun is how much of a smaller one goes with each run at work, and
	// fewestRuns how many there are in any.
	memoryPerRun = 32 << 20
	fewestRuns   = 2
)

// cpusFor is how many of the CPUs a container sees fit its memory, but at least
// fewest of them.
func cpusFor(container int64, seen, fewest int) int {
	if container <= 0 {
		return seen
	}
	return min(seen, max(int(min(container/memoryPerCPU, math.MaxInt32)), fewest))
}

// runsFor is how many runs work at once where execution.max_concurrent names no
// number.
func runsFor(container int64) int {
	if container <= 0 || container >= roomyContainer {
		return config.DefaultConcurrency
	}
	return min(config.DefaultConcurrency, max(int(container/memoryPerRun), fewestRuns))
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
	if cfg.Execution.MaxConcurrent == 0 {
		cfg.Execution.MaxConcurrent = runsFor(container)
	}
	if container > 0 && container < roomyContainer {
		log.Warn("the container has less than 128 MiB of memory, which fits small workflows without Code steps: "+
			"set execution.max_concurrent to choose yourself how many run at once",
			"containerMiB", container>>20, "atOnce", cfg.Execution.MaxConcurrent)
	}
}

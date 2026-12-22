package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Usage reads what a group of containers has used, from their cgroups: every
// process in them counts, so an engine that runs scripts in child processes is
// charged for those too. Both cgroup layouts are supported.
type Usage struct{ ids []string }

func readNumber(path string) (float64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
}

func readKey(path, key string) (float64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(raw)) {
		if name, value, ok := strings.Cut(strings.TrimSpace(line), " "); ok && name == key {
			return strconv.ParseFloat(value, 64)
		}
	}
	return 0, fmt.Errorf("%s has no %s", path, key)
}

func unified() bool {
	_, err := os.Stat("/sys/fs/cgroup/cgroup.controllers")
	return err == nil
}

func unifiedDir(id string) string {
	dir := filepath.Join("/sys/fs/cgroup/system.slice", "docker-"+id+".scope")
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	return filepath.Join("/sys/fs/cgroup/docker", id)
}

// CPUSeconds is the CPU time used since the containers started.
func (u Usage) CPUSeconds() (float64, error) {
	total := 0.0
	for _, id := range u.ids {
		if unified() {
			value, err := readKey(filepath.Join(unifiedDir(id), "cpu.stat"), "usage_usec")
			if err != nil {
				return 0, err
			}
			total += value / 1e6
			continue
		}
		value, err := readNumber(filepath.Join("/sys/fs/cgroup/cpuacct/docker", id, "cpuacct.usage"))
		if err != nil {
			return 0, err
		}
		total += value / 1e9
	}
	return total, nil
}

// MemoryMiB is anonymous memory, the part that cannot be dropped. Page cache
// is left out: it grows with file size and is given back under pressure.
func (u Usage) MemoryMiB() (float64, error) {
	total := 0.0
	for _, id := range u.ids {
		path, key := filepath.Join("/sys/fs/cgroup/memory/docker", id, "memory.stat"), "total_rss"
		if unified() {
			path, key = filepath.Join(unifiedDir(id), "memory.stat"), "anon"
		}
		value, err := readKey(path, key)
		if err != nil {
			return 0, err
		}
		total += value / (1 << 20)
	}
	return total, nil
}

// peakMemory samples MemoryMiB until the returned function is called, which
// answers the highest sample.
func (u Usage) peakMemory() func() float64 {
	stop, done := make(chan struct{}), make(chan struct{})
	peak, _ := u.MemoryMiB()
	go func() {
		defer close(done)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if value, err := u.MemoryMiB(); err == nil {
					peak = max(peak, value)
				}
			}
		}
	}()
	return func() float64 { close(stop); <-done; return peak }
}

// stolen is the time, in seconds summed over the cores, that the hypervisor
// gave to other machines while this one wanted to run. A measurement that lost
// much of it says more about the host than about the engine.
func stolen() float64 {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 {
		return 0
	}
	ticks, _ := strconv.ParseFloat(fields[8], 64)
	return ticks / 100
}

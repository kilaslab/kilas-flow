package main

import (
	"math"
	"runtime/debug"
	"testing"
	"testing/fstest"
)

func TestLimitMemoryFollowsTheContainer(t *testing.T) {
	before := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(before) })
	for name, test := range map[string]struct {
		file, text, variable string
		want                 int64
	}{
		"version 2":           {"memory.max", "1000000000\n", "", 700000000},
		"version 2, no limit": {"memory.max", "max\n", "", 0},
		"version 1":           {"memory/memory.limit_in_bytes", "1000000000\n", "", 700000000},
		"version 1, no limit": {"memory/memory.limit_in_bytes", "9223372036854771712\n", "", 0},
		"no container":        {"other", "", "", 0},
		"set by the operator": {"memory.max", "1000000000\n", "500MiB", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GOMEMLIMIT", test.variable)
			debug.SetMemoryLimit(math.MaxInt64)
			if got := limitMemory(fstest.MapFS{test.file: {Data: []byte(test.text)}}); got != test.want {
				t.Fatalf("limitMemory() = %d, want %d", got, test.want)
			}
			want := test.want
			if want == 0 {
				want = math.MaxInt64
			}
			if got := debug.SetMemoryLimit(-1); got != want {
				t.Errorf("the collector's limit = %d, want %d", got, want)
			}
		})
	}
}

func TestTheHeapCeilingFitsTheContainer(t *testing.T) {
	const mebibyte = 1 << 20
	for name, test := range map[string]struct {
		configuredMB int
		container    int64
		wantMB       uint64
	}{
		"no container limit":              {0, 0, 1024},
		"a small container":               {0, 384 * mebibyte, 192},
		"a very small container":          {0, 96 * mebibyte, 64},
		"room for the default":            {0, 2048 * mebibyte, 1024},
		"more room than the default":      {0, 16384 * mebibyte, 1024},
		"the operator's own, smaller":     {128, 2048 * mebibyte, 128},
		"the operator's own, and too big": {1024, 384 * mebibyte, 1024},
	} {
		t.Run(name, func(t *testing.T) {
			if got := javaScriptHeapCeiling(test.configuredMB, test.container) / mebibyte; got != test.wantMB {
				t.Errorf("javaScriptHeapCeiling(%d, %d) = %d MiB, want %d", test.configuredMB, test.container, got, test.wantMB)
			}
		})
	}
}

func TestLargeRunsGetAShareOfTheMemoryThereIs(t *testing.T) {
	const mebibyte = 1 << 20
	for name, test := range map[string]struct {
		configuredMB       int
		container, machine int64
		wantMB             int64
	}{
		"a container":            {0, 1000 * mebibyte, 16000 * mebibyte, 600},
		"a small container":      {0, 300 * mebibyte, 16000 * mebibyte, 172},
		"a very small container": {0, 256 * mebibyte, 16000 * mebibyte, 128},
		"the smallest":           {0, 100 * mebibyte, 16000 * mebibyte, 50},
		"a machine":              {0, 0, 16000 * mebibyte, 8000},
		"the operator's own":     {200, 1000 * mebibyte, 16000 * mebibyte, 200},
		"nobody says what it is": {0, 0, 0, 2048},
	} {
		if got := runMemory(test.configuredMB, test.container, test.machine) / mebibyte; got != test.wantMB {
			t.Errorf("%s: runs may take %d MiB, want %d", name, got, test.wantMB)
		}
	}
	for text, want := range map[string]int64{
		"MemTotal:       16303424 kB\nMemFree:          513144 kB\n": 16303424 << 10,
		"MemFree: 5 kB\n": 0, "MemTotal: many kB\n": 0, "MemTotal: -5 kB\n": 0, "": 0,
	} {
		if got := machineMemory(fstest.MapFS{"meminfo": {Data: []byte(text)}}); got != want {
			t.Errorf("machineMemory(%q) = %d, want %d", text, got, want)
		}
	}
	if got := machineMemory(fstest.MapFS{}); got != 0 {
		t.Errorf("without a meminfo the machine has %d", got)
	}
}

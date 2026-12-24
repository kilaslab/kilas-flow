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

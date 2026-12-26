package main

import (
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

func TestGarbageForAHeap(t *testing.T) {
	const mebibyte = 1 << 20
	for name, test := range map[string]struct {
		live, most int64
		want       int
	}{
		"small":            {30 * mebibyte, 1024 * mebibyte, 300},
		"up to the most":   {256 * mebibyte, 1024 * mebibyte, 300},
		"half way":         {400 * mebibyte, 1024 * mebibyte, 156},
		"large":            {512 * mebibyte, 1024 * mebibyte, 100},
		"larger than that": {2048 * mebibyte, 1024 * mebibyte, 100},
		"nothing known":    {0, 1024 * mebibyte, 100},
	} {
		if got := garbageFor(test.live, test.most); got != test.want {
			t.Errorf("%s: %d%%, want %d%%", name, got, test.want)
		}
	}
}

// Only a server with room collects less, and it goes back once much is in use.
func TestTheCollectorWorksLessWhereThereIsRoom(t *testing.T) {
	percent := func() int {
		now := debug.SetGCPercent(usualGarbage)
		debug.SetGCPercent(now)
		return now
	}
	debug.SetGCPercent(usualGarbage)
	t.Cleanup(func() { debug.SetGCPercent(usualGarbage) })
	becomes := func(want int) bool {
		for began := time.Now(); time.Since(began) < 5*time.Second; time.Sleep(5 * time.Millisecond) {
			runtime.GC()
			if percent() == want {
				return true
			}
		}
		return false
	}
	for name, test := range map[string]struct{ container, machine int64 }{
		"a small container on a large machine": {512 << 20, 64 << 30},
		"a small machine":                      {0, 512 << 20},
		"nothing known":                        {0, 0},
	} {
		if heap := collectLess(test.container, test.machine); heap != 0 {
			t.Errorf("%s: the heap may take %d MiB", name, heap>>20)
		}
	}
	t.Run("set by the operator", func(t *testing.T) {
		t.Setenv("GOGC", "50")
		if collectLess(4<<30, 0) != 0 {
			t.Error("what the operator set is changed")
		}
	})
	if heap := collectLess(0, 4<<30); heap != 512<<20 {
		t.Errorf("on a machine the heap may take %d MiB", heap>>20)
	}
	if heap := collectLess(1<<30, 64<<30); heap != 256<<20 {
		t.Errorf("in a container the heap may take %d MiB", heap>>20)
	}
	if !becomes(mostGarbage) {
		t.Fatalf("with little in use it is %d%%", percent())
	}
	much := make([]byte, 600<<20)
	if !becomes(usualGarbage) {
		t.Errorf("with %d MiB in use it is %d%%", len(much)>>20, percent())
	}
	runtime.KeepAlive(much)
	much = nil
	if !becomes(mostGarbage) {
		t.Errorf("with little in use again it is %d%%", percent())
	}
}

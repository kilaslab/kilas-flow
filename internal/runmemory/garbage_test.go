package runmemory

import (
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

func TestGarbageForAHeap(t *testing.T) {
	for name, test := range map[string]struct {
		live, most int64
		want       int
	}{
		"small":            {30 * mb, 1024 * mb, 300},
		"up to the most":   {256 * mb, 1024 * mb, 300},
		"half way":         {400 * mb, 1024 * mb, 156},
		"large":            {512 * mb, 1024 * mb, 100},
		"larger than that": {2048 * mb, 1024 * mb, 100},
		"nothing left":     {30 * mb, 0, 100},
		"nothing known":    {0, 1024 * mb, 100},
	} {
		if got := garbageFor(test.live, test.most); got != test.want {
			t.Errorf("%s: %d%%, want %d%%", name, got, test.want)
		}
	}
}

// roomyContainer has the test run in a container of that size.
func roomyContainer(t *testing.T, bytes int64) (percent func() int) {
	t.Setenv("GOGC", "")
	limit, before := debug.SetMemoryLimit(-1), debug.SetGCPercent(usualGarbage)
	Container(bytes)
	t.Cleanup(func() {
		elsewhere.telling.Lock()
		elsewhere.heap, elsewhere.freed = 0, time.Time{}
		elsewhere.telling.Unlock()
		Container(0)
		debug.SetMemoryLimit(limit)
		debug.SetGCPercent(before)
	})
	return func() int {
		elsewhere.telling.Lock()
		defer elsewhere.telling.Unlock()
		now := debug.SetGCPercent(usualGarbage)
		debug.SetGCPercent(now)
		return now
	}
}

func becomes(percent func() int, want int) bool {
	for began := time.Now(); time.Since(began) < 5*time.Second; time.Sleep(5 * time.Millisecond) {
		runtime.GC()
		if percent() == want {
			return true
		}
	}
	return false
}

// Go collects less while little is in use, and as usual once much is.
func TestGoCollectsLessWhereThereIsRoom(t *testing.T) {
	percent := roomyContainer(t, 1<<30)
	if roomy := CollectLess(); roomy != 256*mb {
		t.Fatalf("Go may take %d MB", roomy/mb)
	}
	if !becomes(percent, mostGarbage) {
		t.Fatalf("with little in use it is %d%%", percent())
	}
	much := make([]byte, 300*mb)
	if !becomes(percent, usualGarbage) {
		t.Errorf("with %d MB in use it is %d%%", len(much)/mb, percent())
	}
	runtime.KeepAlive(much)
	much = nil
	if !becomes(percent, mostGarbage) {
		t.Errorf("with little in use again it is %d%%", percent())
	}
}

// What scripts and SQLite take comes first: the garbage goes as they begin, and there is
// no more of it until they are done.
func TestGarbageGivesWayToScripts(t *testing.T) {
	percent := roomyContainer(t, 1<<30)
	CollectLess()
	if !becomes(percent, mostGarbage) {
		t.Fatalf("with little in use it is %d%%", percent())
	}
	garbage := make([]byte, 200*mb)
	for index := 0; index < len(garbage); index += 4096 {
		garbage[index] = 1
	}
	runtime.KeepAlive(garbage)
	garbage = nil
	runtime.GC()
	if footprint() < 200*mb {
		t.Fatalf("Go has %d MB", footprint()/mb)
	}
	done := Expect(480 * mb)
	if now := footprint(); percent() != usualGarbage || now > 100*mb {
		t.Errorf("as scripts begin it is %d%%, and Go has %d MB", percent(), now/mb)
	}
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	if percent() != usualGarbage {
		t.Errorf("beside scripts it is %d%%", percent())
	}
	done()
	if !becomes(percent, mostGarbage) {
		t.Errorf("after them it is %d%%", percent())
	}
}

func TestGoCollectsAsUsualWithoutRoom(t *testing.T) {
	for name, bytes := range map[string]int64{"a small container": 1<<30 - 1, "no container": 0} {
		t.Run(name, func(t *testing.T) {
			roomyContainer(t, bytes)
			if roomy := CollectLess(); roomy != 0 {
				t.Errorf("Go may take %d MB", roomy/mb)
			}
		})
	}
	t.Run("set by the operator", func(t *testing.T) {
		roomyContainer(t, 4<<30)
		t.Setenv("GOGC", "100")
		if CollectLess() != 0 {
			t.Error("what the operator set is changed")
		}
	})
}

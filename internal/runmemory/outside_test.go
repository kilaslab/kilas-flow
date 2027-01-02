package runmemory

import (
	"math"
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

// The other tests are about what is announced and metered.
func nothingBeside() int64 { return 0 }

func init() { elsewhere.beside = nothingBeside }

// Go's limit gives way to what others take, past a part that is left for them,
// never below half, and is as it was when they are gone. Not parallel: the
// limit is the process's.
func TestGoGivesWayToWhatIsOutsideOfIt(t *testing.T) {
	before := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(before) })
	debug.SetMemoryLimit(700 * mb)
	Container(1000 * mb)
	t.Cleanup(func() { Container(0) })
	limit := func() int64 {
		for elsewhere.asked.Load() != 0 {
			time.Sleep(time.Millisecond)
		}
		return debug.SetMemoryLimit(-1) / mb
	}

	small := Elsewhere(50 * mb)
	if limit() != 700 {
		t.Errorf("50 MB outside make it %d MB, want the 700 it was: there is room for them", limit())
	}
	text := Elsewhere(150 * mb)
	if limit() != 600 {
		t.Errorf("200 MB outside make it %d MB, want 600", limit())
	}
	var worker, gone Meter
	worker.Set(300 * mb)
	worker.Set(100 * mb)
	if limit() != 500 {
		t.Errorf("300 MB outside make it %d MB, want 500", limit())
	}
	if gone.Crowded() || worker.Crowded() {
		t.Error("there is room, and somebody has to go")
	}
	gone.Set(5000 * mb)
	if limit() != 350 {
		t.Errorf("more than there is makes it %d MB, want half", limit())
	}
	if !gone.Crowded() || worker.Crowded() {
		t.Errorf("the largest has to go: %t, and nobody else: %t", gone.Crowded(), worker.Crowded())
	}
	gone.Set(80 * mb)
	worker.Set(0)
	full := Elsewhere(5000 * mb)
	if gone.Crowded() {
		t.Error("a small script has to go, which would make no room")
	}
	full()
	worker.Set(100 * mb)
	gone.Close()
	gone.Set(5000 * mb) // A reading that was under way.
	if limit() != 500 {
		t.Errorf("without that one it is %d MB, want 500", limit())
	}
	text()
	worker.Close()
	if limit() != 700 {
		t.Errorf("with 50 MB outside it is %d MB, want 700", limit())
	}
	small()

	// A save in SQLite counts, and one in PostgreSQL is in another process.
	for apart, want := range map[bool]int64{false: 600, true: 700} {
		account := New(1000*mb, apart).Account()
		saved := account.Save(account.Saving(0, 100*mb))
		if limit() != want {
			t.Errorf("saving 100 MB (apart %t) makes it %d MB, want %d", apart, limit(), want)
		}
		saved()
		if limit() != 700 {
			t.Errorf("after the save it is %d MB, want 700", limit())
		}
	}

	debug.SetMemoryLimit(math.MaxInt64)
	Elsewhere(5000 * mb)()
	if debug.SetMemoryLimit(-1) != math.MaxInt64 {
		t.Error("a process without a limit got one")
	}
}

// Go gives back what a script is expected to take before it grows, and once: not again
// for what the script then holds of it. Nobody has to go because of it.
func TestGoGivesWayBeforeAScriptGrows(t *testing.T) {
	before := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(before) })
	debug.SetMemoryLimit(700 * mb)
	Container(1000 * mb)
	t.Cleanup(func() { Container(0) })
	is := func(when string, want int64) {
		t.Helper()
		for elsewhere.asked.Load() != 0 {
			time.Sleep(time.Millisecond)
		}
		if limit := debug.SetMemoryLimit(-1) / mb; limit != want {
			t.Errorf("%s it is %d MB, want %d", when, limit, want)
		}
	}
	var script Meter
	grown := Expect(200 * mb)
	is("before the script grows", 600)
	script.Set(150 * mb)
	is("while it grows", 600)
	script.Set(300 * mb)
	is("once it holds more", 500)
	script.Set(100 * mb)
	grown()
	grown()
	is("once it was to be grown", 700)
	grown = Expect(200 * mb)
	is("before another one grows beside it", 500)
	grown()
	far := Expect(5000 * mb)
	if is("with far too much to come", 350); script.Crowded() {
		t.Error("a script has to go for what another one may take")
	}
	far()
	script.Close()
	is("in the end", 700)
}

// A save waits for the end of a script when both don't fit, though not for long, and
// for nothing else.
func TestASaveWaitsForAScriptThatHoldsMuch(t *testing.T) {
	for name, test := range map[string]struct {
		container, script, save int64
		// ends is after how long the script gives back what it has, or 0.
		ends, least, most time.Duration
	}{
		"no container":       {0, 400 * mb, 400 * mb, 0, 0, scriptsWait / 2},
		"both fit":           {1000 * mb, 200 * mb, 200 * mb, 0, 0, scriptsWait / 2},
		"the script is idle": {1000 * mb, 100 * mb, 900 * mb, 0, 0, scriptsWait / 2},
		"the save is small":  {1000 * mb, 850 * mb, 50 * mb, 0, 0, scriptsWait / 2},
		"the script ends":    {1000 * mb, 600 * mb, 400 * mb, scriptsWait / 4, scriptsWait / 4, scriptsWait * 3 / 4},
		"it goes on":         {1000 * mb, 600 * mb, 400 * mb, 0, scriptsWait, 2 * scriptsWait},
	} {
		t.Run(name, func(t *testing.T) {
			Container(test.container)
			t.Cleanup(func() { Container(0) })
			var script Meter
			defer script.Close()
			script.Set(test.script)
			if test.ends > 0 {
				time.AfterFunc(test.ends, func() { script.Set(0) })
			}
			began := time.Now()
			elsewhere.waitForScripts(test.save)
			if took := time.Since(began); took < test.least || took > test.most {
				t.Errorf("the save waited %v, want %v to %v", took, test.least, test.most)
			}
		})
	}
	Container(1000 * mb)
	t.Cleanup(func() { Container(0) })
	began, grown := time.Now(), Expect(100*mb)
	time.AfterFunc(scriptsWait/4, grown)
	elsewhere.waitForScripts(900 * mb)
	if took := time.Since(began); took < scriptsWait/4 || took > scriptsWait*3/4 {
		t.Errorf("a save beside a script that begins waited %v", took)
	}
}

// Telling Go may take until it has collected. A script that grows meanwhile is read
// on, and has to go when the container is about to be full.
func TestScriptsAreReadWhileGoCollects(t *testing.T) {
	Container(1000 * mb)
	t.Cleanup(func() { Container(0) })
	elsewhere.telling.Lock()
	var script Meter
	crowded := make(chan bool, 1)
	go func() {
		script.Set(100 * mb)
		script.Set(2000 * mb)
		crowded <- script.Crowded()
	}()
	select {
	case has := <-crowded:
		if !has {
			t.Error("a script that fills the container twice may stay")
		}
	case <-time.After(10 * time.Second):
		t.Error("the reading waits for Go")
	}
	elsewhere.telling.Unlock()
	script.Close()
	for elsewhere.asked.Load() != 0 {
		time.Sleep(time.Millisecond)
	}
}

// What SQLite keeps counts as well: it is no part of what is announced, and copies come
// on top of it. It counts for as long as it is there.
func TestWhatNobodyToldOfCounts(t *testing.T) {
	before := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(before) })
	debug.SetMemoryLimit(700 * mb)
	Container(1000 * mb)
	t.Cleanup(func() { Container(0) })
	var there int64
	elsewhere.beside = func() int64 { return there }
	t.Cleanup(func() { elsewhere.beside = nothingBeside })
	is := func(when string, want int64) {
		t.Helper()
		if limit := debug.SetMemoryLimit(-1) / mb; limit != want {
			t.Errorf("%s it is %d MB, want %d", when, limit, want)
		}
	}

	there = 5 * mb
	first := Elsewhere(100 * mb)
	is("with a little that is always there", 700)
	there = 90 * mb
	first()
	there = 200 * mb
	copies := Elsewhere(100 * mb)
	is("with copies to come beside 200 MB", 500)
	there = 300 * mb
	more := Elsewhere(50 * mb)
	is("once they are there, with more to come", 450)
	more()
	is("without more", 500)
	there = 400 * mb
	Elsewhere(10 * mb)()
	is("where they take more than announced", 400)

	var script Meter
	script.Set(500 * mb)
	if !script.Crowded() {
		t.Error("a script may have 500 MB beside 400 MB")
	}
	there = 0
	copies()
	if script.Crowded() || !Fits(100*mb) {
		t.Error("what is gone still counts")
	}
	there = 400 * mb
	if Fits(100 * mb) {
		t.Error("500 MB, 400 MB and 100 MB fit into 1000 MB")
	}
	there = 0
	script.Close()
	Elsewhere(100 * mb)()
	is("in the end", 700)

	// The input of a run is announced for as long as that takes, and more comes and goes.
	there = 200 * mb
	run := Elsewhere(50 * mb)
	is("with a run beside 200 MB", 550)
	there = 50 * mb
	Elsewhere(10 * mb)()
	is("once SQLite gave them back during the run", 700)
	there = 250 * mb
	copies = Elsewhere(100 * mb)
	is("with copies to come beside 200 MB that came during the run", 450)
	copies()
	there = 0
	run()
	is("after the run", 700)
}

// What is only kept in case it is needed again goes when large runs take much of
// the container, and is not kept again before they are done.
func TestWhatCanBeSparedGoesFirst(t *testing.T) {
	Container(100 * mb)
	t.Cleanup(func() { Container(0) })
	released := make(chan struct{}, 10)
	defer Spare(func() { released <- struct{}{} })()
	run := New(60*mb, true).Account()
	if err := take(t, run, 20*mb, 0); err != nil || Short() {
		t.Fatalf("20 of 100 MB: error = %v, short = %t", err, Short())
	}
	if err := take(t, run, 20*mb, 0); err != nil || !Short() {
		t.Fatalf("40 of 100 MB: error = %v, short = %t", err, Short())
	}
	<-released
	run.Close()
	if Short() || len(released) > 0 {
		t.Errorf("after the run: short = %t, and released again %d times", Short(), len(released))
	}
}

// What is held and what goroutines take leave room or not. Garbage does not count.
func TestRoomyIsALookAtWhatIsHeld(t *testing.T) {
	before := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(before) })
	held := make([]byte, 60<<20)
	runtime.GC()
	for limit, want := range map[int64]bool{math.MaxInt64: true, 200 << 20: true, 64 << 20: false} {
		debug.SetMemoryLimit(limit)
		if Roomy() != want {
			t.Errorf("with 60 MB of %d held Roomy() = %v, want %v", limit, !want, want)
		}
	}
	runtime.KeepAlive(held)
}

// Go's part and the process's can't be read at once. What Go takes or gives back in
// between is its own all the same.
func TestWhatGoTakesMeanwhileIsNotBesideIt(t *testing.T) {
	for name, test := range map[string]struct{ before, all, after, want int64 }{
		"nothing moves":    {before: 100, all: 130, after: 100, want: 30},
		"Go takes more":    {before: 100, all: 180, after: 150, want: 30},
		"Go gives back":    {before: 150, all: 130, after: 100, want: 0},
		"nothing is known": {before: 100, all: 0, after: 100, want: 0},
	} {
		inGo := []int64{test.before, test.after}
		got := besideOf(func() int64 {
			now := inGo[0]
			inGo = inGo[1:]
			return now
		}, func() int64 { return test.all })
		if got != test.want {
			t.Errorf("%s: %d beside Go, want %d", name, got, test.want)
		}
	}
}

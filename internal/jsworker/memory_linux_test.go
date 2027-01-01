package jsworker

import (
	"context"
	"errors"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// hoard keeps well over 100 MB for a while.
const hoard = `
const kept = [];
for (let index = 0; index < 12; index++) kept.push(new Array(1000000).fill(index));
const until = Date.now() + 500;
while (Date.now() < until) {}
return [{ json: { kept: kept.length } }];`

// The script that holds the most goes before the container is full, which would
// end the server. A small one beside it goes on, and so does the next one.
func TestTheLargestScriptGoesBeforeTheContainerIsFull(t *testing.T) {
	withoutRaceOnly(t)
	gojaOnly(t, "the sizes are its; both are watched alike")
	pool := newTestPool(t, Options{MaxConcurrent: 2, HeapCeiling: 1 << 30})
	run := func(source string) error {
		_, err := pool.Run(context.Background(), jsrun.Task{Source: source, Limits: jsrun.Limits{Timeout: 20 * time.Second}})
		return err
	}
	if err := run(hoard); err != nil {
		t.Fatalf("with room for it: %v", err)
	}

	runmemory.Container(130 << 20)
	t.Cleanup(func() { runmemory.Container(0) })
	small := make(chan error, 1)
	go func() {
		small <- run(`const until = Date.now() + 500; while (Date.now() < until) {} return items`)
	}()
	err := run(hoard)
	if !errors.Is(err, jsrun.ErrMemoryLimit) || !strings.Contains(err.Error(), "nearly filled the server's memory") {
		t.Errorf("in a container it nearly fills: %v, want it stopped, saying why", err)
	}
	if err := <-small; err != nil {
		t.Errorf("the small script beside it: %v", err)
	}
	if err := run("return items"); err != nil {
		t.Errorf("the script after it: %v", err)
	}
}

// A worker waits for its next job for minutes, and does not keep what a large
// one took.
func TestAWorkerGivesBackWhatALargeJobTook(t *testing.T) {
	withoutRaceOnly(t)
	gojaOnly(t, "a Node.js worker that holds most of its limit is replaced")
	pool := newTestPool(t, Options{HeapCeiling: 1 << 30})
	if _, err := pool.Run(context.Background(), jsrun.Task{Source: hoard, Limits: jsrun.Limits{Timeout: 20 * time.Second}}); err != nil {
		t.Fatal(err)
	}
	if held := residentMemory(pool.cmds[0].Process.Pid) >> 20; held > 100 {
		t.Errorf("it holds %d MB after a large job", held)
	}
}

// Workers that only wait for the next job go when large runs need the memory:
// the kernel would end them first, and with them the container where it ends all
// of it at once.
func TestIdleWorkersGiveWayToLargeRuns(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 2})
	run := func() {
		t.Helper()
		if _, err := pool.Run(context.Background(), jsrun.Task{Source: "return items", Limits: jsrun.Limits{Timeout: 20 * time.Second}}); err != nil {
			t.Fatal(err)
		}
	}
	idle := func() int {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		return len(pool.idle)
	}
	run()
	if idle() != 1 {
		t.Fatalf("%d workers are kept, want one", idle())
	}
	runmemory.Container(1000 << 20)
	t.Cleanup(func() { runmemory.Container(0) })
	large := runmemory.New(600<<20, true).Account()
	if err := large.Take(t.Context(), runmemory.Ask{Data: 400 << 20}); err != nil {
		t.Fatal(err)
	}
	for began := time.Now(); idle() > 0; time.Sleep(time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatal("the idle worker is still there")
		}
	}
	run()
	if idle() != 0 {
		t.Error("a worker is kept beside a large run")
	}
	large.Close()
	run()
	if idle() != 1 {
		t.Errorf("%d workers are kept after the large run, want one", idle())
	}
}

// Scripts that wait for memory begin in the order they came. One that comes just as
// there is room again used to go before those that had waited.
func TestScriptsThatWaitForMemoryBeginInOrder(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 4})
	runmemory.Container(100 * mb)
	t.Cleanup(func() { runmemory.Container(0) })
	places := map[string]*place{}
	begins := func(name string) bool {
		if places[name] == nil {
			places[name] = pool.newPlace(t.Context(), "")
		}
		begins, _ := pool.running.begin(places[name])
		return begins
	}
	told := func(name string) bool {
		select {
		case <-places[name].turn:
			return true
		default:
			return false
		}
	}
	if !begins("a") {
		t.Fatal("the only script does not begin")
	}
	if begins("gone") || begins("b") || begins("c") {
		t.Fatal("two begin beside a script that takes all the memory")
	}
	pool.running.giveUp(places["gone"]) // It was cancelled.
	if !told("b") || told("c") {
		t.Error("only the next one has to hear that one has left the line")
	}
	pool.running.end(places["a"])
	if begins("d") {
		t.Error("one begins before the first in line")
	}
	if begins("c") {
		t.Fatal("the second in line begins before the first")
	}
	if !told("b") || !begins("b") {
		t.Error("the first in line does not begin")
	}
	if told("c") {
		t.Error("the next one looks again before the memory of the first one's process shows")
	}
	until(t, "the turn of the next one", func() bool { return told("c") })
	// It comes back after it gave its place up for memory of its own.
	pool.running.end(places["b"])
	if !begins("b") {
		t.Error("a script that has begun waits in line")
	}
	pool.running.end(places["b"])
	pool.running.giveUp(places["c"])
	if !begins("d") {
		t.Error("the next one waits for one that gave up")
	}
	if left := len(pool.running.line); left != 0 {
		t.Errorf("%d are still in line", left)
	}
}

// A script that begins beside another needs room for what both may come to hold. One
// that has run for a while without taking it no longer keeps others out.
func TestAScriptBeginsOnceThereIsRoomForIt(t *testing.T) {
	withoutRaceOnly(t)
	gojaOnly(t, "the sizes are its; both begin alike")
	busy := func(pool *testPool, milliseconds string, done chan<- error) {
		_, err := pool.Run(t.Context(), jsrun.Task{
			Source: "const until = Date.now() + " + milliseconds + "; while (Date.now() < until) {} return items",
			Limits: jsrun.Limits{Timeout: 20 * time.Second},
		})
		done <- err
	}
	for name, test := range map[string]struct {
		container int64
		// together is whether both run at once, and wait at least how long the
		// second waits for that.
		together bool
		wait     time.Duration
		// large is how long ago a script held 900 MB, or 0.
		large time.Duration
	}{
		"no limit":            {0, true, 0, 0},
		"room for both":       {1000 * mb, true, 0, 0},
		"room once it is old": {170 * mb, true, settled / 2, 0},
		"room for one":        {100 * mb, false, 0, 0},
		"a large one ended":   {1000 * mb, false, 0, time.Second},
		"it ended long ago":   {1000 * mb, true, 0, 2 * rememberedFor},
	} {
		t.Run(name, func(t *testing.T) {
			pool := newTestPool(t, Options{MaxConcurrent: 4})
			runmemory.Container(test.container)
			t.Cleanup(func() { runmemory.Container(0) })
			if test.large > 0 {
				pool.running.tenants["another"] = scripts{most: 900 * mb, at: time.Now().Add(-test.large)}
			}
			first, second := make(chan error, 1), make(chan error, 1)
			go busy(pool, "3000", first)
			until(t, "the first script", func() bool { return pool.running.count() == 1 })
			began := time.Now()
			go busy(pool, "50", second)
			var firstErr error
			select {
			case err := <-second:
				if err != nil {
					t.Fatal(err)
				}
				if took := time.Since(began); !test.together || took < test.wait {
					t.Errorf("the second script was done after %v beside the first", took)
				}
				firstErr = <-first
			case firstErr = <-first:
				if test.together {
					t.Error("the second script waited until the first was done")
				}
				if err := <-second; err != nil {
					t.Errorf("the second script: %v", err)
				}
			}
			if firstErr != nil {
				t.Errorf("the first script: %v", firstErr)
			}
			if pool.running.count() != 0 {
				t.Errorf("%d scripts still run", pool.running.count())
			}
		})
	}
}

// The only script waits while large runs have the memory, but not for long: they may be
// waiting for it. One that has begun and comes back from a wait waits no more.
func TestTheOnlyScriptWaitsForLargeRunsForAWhile(t *testing.T) {
	gojaOnly(t, "both begin alike")
	for name, test := range map[string]struct {
		container, taken int64
		// free is after how long the runs give the memory back, or 0.
		free, least, most time.Duration
	}{
		"nothing is taken":   {100 * mb, 0, 0, 0, firstWaits / 2},
		"there is room":      {1000 * mb, 400 * mb, 0, 0, firstWaits / 2},
		"it is given back":   {400 * mb, 300 * mb, time.Second, time.Second, firstWaits * 5 / 6},
		"it is never enough": {400 * mb, 300 * mb, 0, firstWaits, 2 * firstWaits},
	} {
		t.Run(name, func(t *testing.T) {
			pool := newTestPool(t, Options{MaxConcurrent: 1})
			runmemory.Container(test.container)
			t.Cleanup(func() { runmemory.Container(0) })
			giveBack := sync.OnceFunc(runmemory.Elsewhere(test.taken))
			t.Cleanup(giveBack)
			if test.free > 0 {
				time.AfterFunc(test.free, giveBack)
			}
			began := time.Now()
			_, place, err := pool.enter(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			defer place.done()
			if took := time.Since(began); took < test.least || took > test.most {
				t.Errorf("it began after %v, want %v to %v", took, test.least, test.most)
			}
			began = time.Now()
			place.leave()()
			if took := time.Since(began); took > firstWaits/2 {
				t.Errorf("it came back after %v", took)
			}
		})
	}
}

// The only script of the only run that holds data does not wait: nobody gives anything
// back. Once another run holds some it waits, also where that begins meanwhile.
func TestTheOnlyScriptDoesNotWaitForItsOwnRun(t *testing.T) {
	gojaOnly(t, "both begin alike")
	pool := newTestPool(t, Options{MaxConcurrent: 1})
	runmemory.Container(400 * mb)
	t.Cleanup(func() { runmemory.Container(0) })
	memory := runmemory.New(400*mb, true)
	mine, other := memory.Account(), memory.Account()
	t.Cleanup(mine.Close)
	t.Cleanup(other.Close)
	ctx, step := runmemory.Begin(t.Context(), mine)
	defer step.End()
	if err := mine.Take(ctx, runmemory.Ask{Data: 300 * mb}); err != nil {
		t.Fatal(err)
	}
	enter := func() time.Duration {
		t.Helper()
		began := time.Now()
		_, place, err := pool.enter(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		place.done()
		return time.Since(began)
	}
	if took := enter(); took > firstWaits/2 {
		t.Errorf("alone it began after %v", took)
	}
	if err := other.Take(t.Context(), runmemory.Ask{Data: 50 * mb}); err != nil {
		t.Fatal(err)
	}
	if took := enter(); took < firstWaits {
		t.Errorf("beside another run it began after %v, want %v", took, firstWaits)
	}
	time.AfterFunc(time.Second, other.Close)
	if took := enter(); took < time.Second || took > firstWaits*5/6 {
		t.Errorf("it began after %v, want it as soon as the other run is over", took)
	}
}

// Who waits for room and gives up leaves nothing behind.
func TestAScriptThatWaitsForRoomCanBeCancelled(t *testing.T) {
	withoutRaceOnly(t)
	gojaOnly(t, "the sizes are its; both begin alike")
	pool := newTestPool(t, Options{MaxConcurrent: 2})
	runmemory.Container(100 * mb)
	t.Cleanup(func() { runmemory.Container(0) })
	first := make(chan error, 1)
	go func() {
		_, err := pool.Run(t.Context(), jsrun.Task{Source: "const until = Date.now() + 1500; while (Date.now() < until) {} return items"})
		first <- err
	}()
	until(t, "the first script", func() bool { return pool.running.count() == 1 })
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := pool.Run(ctx, jsrun.Task{Source: "return items"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want the time to be over", err)
	}
	if pool.running.count() != 1 {
		t.Errorf("%d places are taken, want only the first script's", pool.running.count())
	}
	if err := <-first; err != nil {
		t.Error(err)
	}
	if _, err := pool.Run(t.Context(), jsrun.Task{Source: "return items"}); err != nil {
		t.Errorf("the next script: %v", err)
	}
}

// Go makes room for a script from its start, and has it back as soon as a short one
// ends, or once a long one has had the time to grow.
func TestRoomIsMadeForAScriptAsItBegins(t *testing.T) {
	withoutRaceOnly(t)
	gojaOnly(t, "both begin alike")
	pool := newTestPool(t, Options{MaxConcurrent: 1})
	before := debug.SetMemoryLimit(700 * mb)
	t.Cleanup(func() { debug.SetMemoryLimit(before) })
	runmemory.Container(940 * mb)
	t.Cleanup(func() { runmemory.Container(0) })
	for milliseconds, held := range map[string]time.Duration{"200": 200 * time.Millisecond, "2500": settled} {
		done := make(chan error, 1)
		began := time.Now()
		go func() {
			_, err := pool.Run(context.Background(), jsrun.Task{
				Source: "const until = Date.now() + " + milliseconds + "; while (Date.now() < until) {} return items",
				Limits: jsrun.Limits{Timeout: 20 * time.Second},
			})
			done <- err
		}()
		for debug.SetMemoryLimit(-1) == 700*mb {
			if time.Since(began) > 10*time.Second {
				t.Fatal("no room is made for the script")
			}
			time.Sleep(time.Millisecond)
		}
		for debug.SetMemoryLimit(-1) != 700*mb && time.Since(began) < 10*time.Second {
			time.Sleep(time.Millisecond)
		}
		if took := time.Since(began); took < held*9/10 || took > held+time.Second {
			t.Errorf("a script of %s ms had room made for it for %s, want about %s", milliseconds, took, held)
		}
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

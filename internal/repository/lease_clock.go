package repository

import (
	"sync"
	"time"
)

// leaseClock tells the claim which leases have run out, on a wall clock that
// can be stepped underneath it.
//
// A lease says "this worker is still here", and its expiry is a wall-clock
// time because every process has to read it. When the wall clock jumps ahead
// (a laptop wakes, a paused virtual machine resumes, NTP corrects a clock that
// was behind), every lease on the machine expires in the same instant although
// no worker died: a sibling worker of the same process then took over runs
// that were still running, and their steps happened twice.
//
// The monotonic clock is not stepped and does not count time asleep, so a
// jump is the difference between the two. For the length of one lease after
// one, leases are judged by the clock as it was before: a worker that is alive
// renews well within that time and writes the new clock's expiry, and the
// lease of a worker that had died still runs out on time.
//
// What it cannot do is judge another machine: a worker whose clock is simply
// wrong still reads the others' leases by it (operate/deployment, "What
// every process needs"). A clock stepped back only makes the leases written before it last
// longer.
type leaseClock struct {
	mu sync.Mutex
	// wall and elapsed are the previous reading, one of each clock.
	wall    time.Time
	elapsed time.Duration
	// ahead is how far the wall clock has jumped since the leases that are
	// still judged by the old one were written, and until is the monotonic
	// reading up to which they are.
	ahead time.Duration
	until time.Duration
}

// monotonicStart is what the monotonic readings are counted from.
var monotonicStart = time.Now()

// expiry returns the instant by which a lease of the given length must have
// ended to count as run out. wall is the wall clock's reading and elapsed the
// monotonic clock's, taken together.
func (clock *leaseClock) expiry(wall time.Time, elapsed, lease time.Duration) time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	// Two workers claim at once, and the one that read the clocks first may
	// get here second. Its reading is older news than what is known already.
	if elapsed < clock.elapsed {
		return wall.Add(-clock.ahead)
	}
	if elapsed >= clock.until {
		clock.ahead = 0
	}
	if !clock.wall.IsZero() {
		// Round(0) drops the monotonic reading a time.Time carries, so this
		// difference is the wall clock's alone.
		jump := wall.Round(0).Sub(clock.wall) - (elapsed - clock.elapsed)
		// A lease is renewed every third of its length, so at least two
		// thirds of it are left at any time and a smaller jump ends none.
		if lease > 0 && jump > lease/4 {
			clock.ahead += jump
			clock.until = elapsed + lease
		}
	}
	clock.wall, clock.elapsed = wall.Round(0), elapsed
	return wall.Add(-clock.ahead)
}

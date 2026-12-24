package repository

import (
	"context"
	"errors"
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
	// heard is the monotonic reading when the database last answered a claim or
	// a renewal of this process, zero before the first, and lease how long the
	// leases are.
	heard time.Duration
	lease time.Duration
	// away is set while the database is not known to take changes, and
	// quietUntil is the monotonic reading a quarter of a lease after it did
	// again. Until then no lease counts as run out.
	away       bool
	quietUntil time.Duration
	// grace is how long after its end a lease is still left alone.
	grace time.Duration
}

// read, wrote and failed tell the clock how a claim or a renewal went.
//
// No worker can renew while the database is away, or takes no changes, as a
// standby does until it is promoted. When it is back the leases of the living
// have run out with those of the dead, and a claim must not be quicker than the
// renewals. A renewal is tried every twelfth of a lease and gives up on a try
// after five seconds, so for a quarter of a lease from the first change that
// went through, nothing is taken over.
//
// Silence counts as much as a failure. A process hears from the database every
// third of a lease at least when it holds a run, and many times a second when it
// holds none. After half a lease without an answer it cannot know what the
// others went through: its connection hung, or all of its workers were busy, and
// it never saw an error.
func (clock *leaseClock) read(lease time.Duration) { clock.answered(lease, false) }

func (clock *leaseClock) wrote(lease time.Duration) { clock.answered(lease, true) }

func (clock *leaseClock) answered(lease time.Duration, changed bool) {
	elapsed := time.Since(monotonicStart)
	clock.mu.Lock()
	defer clock.mu.Unlock()
	clock.lengthIs(lease)
	if clock.heard > 0 && clock.lease > 0 && elapsed-clock.heard > clock.lease/2 {
		clock.away = true
	}
	clock.heard = max(clock.heard, elapsed)
	if clock.away && changed {
		clock.away = false
		clock.quietUntil = elapsed + clock.lease/4
	}
}

func (clock *leaseClock) failed(ctx context.Context, lease time.Duration) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	clock.mu.Lock()
	defer clock.mu.Unlock()
	clock.lengthIs(lease)
	clock.away = true
}

// ServeWorkers tells the store that a pool of workers begins to claim from it.
// They leave a run whose lease has ended a little longer than the lease says.
//
// At first they take over nothing, as after an outage. A process that has
// just started cannot know whether the database was away until a moment ago, and
// the others may be about to renew.
//
// After that a run is left alone for a tenth of a lease past its end. A worker
// whose renewals were refused tries again every twelfth, and one that could not
// write until just now is late by no more than that. This process may have seen
// nothing of it, since it had nothing to write.
func (store *GORMExecutionStore) ServeWorkers(lease time.Duration) {
	store.leases.mu.Lock()
	store.leases.grace = lease / 10
	store.leases.mu.Unlock()
	store.leases.failed(context.Background(), lease)
}

// lengthIs keeps how long a lease is. Zero is a caller that does not know. The
// caller holds the lock.
func (clock *leaseClock) lengthIs(lease time.Duration) {
	if lease > 0 {
		clock.lease = lease
	}
}

// quiet reports whether nothing may be taken over for now, and unsure whether
// that is so until the database takes a change.
func (clock *leaseClock) quiet() (quiet, unsure bool) {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.away || time.Since(monotonicStart) < clock.quietUntil, clock.away
}

// claimLookTimeout bounds the first question of a claim.
const claimLookTimeout = 5 * time.Second

// monotonicStart is what the monotonic readings are counted from.
var monotonicStart = time.Now()

// expiry returns the instant by which a lease of the given length must have
// ended to count as run out. wall is the wall clock's reading and elapsed the
// monotonic clock's, taken together.
func (clock *leaseClock) expiry(wall time.Time, elapsed, lease time.Duration) time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	judged := clock.judge(wall, elapsed, lease)
	if clock.away || elapsed < clock.quietUntil {
		return time.Time{}
	}
	return judged.Add(-clock.grace)
}

// judge is expiry for a database that answers. The caller holds the lock.
func (clock *leaseClock) judge(wall time.Time, elapsed, lease time.Duration) time.Time {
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

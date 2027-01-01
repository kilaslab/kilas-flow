package runmemory

import (
	"slices"
	"time"
)

// A run that comes with much, or goes on with much after a wait, begins once there is
// room for its steps too. A run that has begun can only wait for others, and two that
// wait for each other cannot both go on. Until then it waits outside, in the queue.

// StartNeeds is how often a run that comes with much is expected to hold that. Each
// of its steps that hands it on makes a copy, and one for its own work.
const StartNeeds = 6

// Run says which run the account is of, for the room that is made for it.
func (account *Account) Run(id string) {
	if account == nil {
		return
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	account.run = id
}

// Start takes what a run starts with, and answers ErrBusy when there is no room for
// it yet. It answers a TooMuch when there will never be enough.
func (account *Account) Start(bytes int64) error {
	if account == nil {
		return nil
	}
	if limit := account.pool.limit; bytes+account.pool.batch() > limit {
		return &TooMuch{Need: bytes + account.pool.batch(), Limit: limit}
	}
	return account.start(Ask{Data: bytes}, StartNeeds*bytes, bytes)
}

// GoOn is Start for a run that goes on after a wait. most is what its next steps
// are expected to take, with what it has. Its data was let in before, so it is not
// too much: with more than there may be, the run goes on once it is alone.
func (account *Account) GoOn(ask Ask, most int64) error {
	if account == nil {
		return nil
	}
	return account.start(ask, most, 0)
}

func (account *Account) start(ask Ask, most, came int64) error {
	pool := account.pool
	pool.mu.Lock()
	if !pool.mayStart(account, max(ask.Data, most)) {
		pool.mu.Unlock()
		return ErrBusy
	}
	account.begin(account.data+ask.Data-ask.Back, most, came)
	pool.settle()
	pool.mu.Unlock()
	pool.collect()
	return nil
}

// begin has a run hold what it starts with. The caller holds the lock.
func (account *Account) begin(data, most, came int64) {
	account.most, account.came = most, came
	account.set(data, account.save)
}

// mayStart reports whether there is room for account's run, which is expected to
// take most with what it has already. The caller holds the lock.
func (pool *Pool) mayStart(account *Account, most int64) bool {
	return (pool.madeFor == "" || pool.madeFor == account.run) && pool.hasRoom(most, pool.beside(account))
}

// taken is what runs are expected to take, and what bodies hold.
type taken struct{ runs, bodies int64 }

// beside is what others than account take. The caller holds the lock.
func (pool *Pool) beside(account *Account) (all taken) {
	for other := range pool.large {
		switch {
		case other == account:
		case other.body:
			all.bodies += other.data
		default:
			all.runs += max(other.data, other.most)
		}
	}
	return all
}

// hasRoom reports whether most fits beside all, or none of the runs is left.
func (pool *Pool) hasRoom(most int64, all taken) bool {
	if all.runs == 0 && all.bodies <= pool.limit/alwaysShare {
		return true
	}
	return all.runs+all.bodies+pool.aside+most+max(pool.saving, pool.largestSave(), pool.batch()) <= pool.limit
}

// room is a run that waits for it.
type room struct {
	run   string
	most  int64
	since time.Time
	call  func()
}

// WhenRoom calls call once a run that was told ErrBusy may start. since is when it
// began to wait: the one that has waited for longest is told first.
func (pool *Pool) WhenRoom(run string, most int64, since time.Time, call func()) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	waits := &room{run: run, most: most, since: since, call: call}
	pool.rooms = slices.DeleteFunc(pool.rooms, func(other *room) bool { return other.run == run })
	if run == pool.madeFor {
		pool.madeMost = most
	}
	at, _ := slices.BinarySearchFunc(pool.rooms, since, func(other *room, since time.Time) int { return other.since.Compare(since) })
	pool.rooms = slices.Insert(pool.rooms, at, waits)
	pool.settle()
}

// NoRoom is for a run that waits no more.
func (pool *Pool) NoRoom(run string) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	pool.rooms = slices.DeleteFunc(pool.rooms, func(other *room) bool { return other.run == run })
}

// MakeRoom makes room for a run that is expected to take most, until it is called with
// another, or with none. Those that begin with much wait until then, and so do those
// that began with little before they hold much, and all but a few bodies. Runs with
// little data go on as ever, and so do the large ones that are under way, and answers.
// A reader goes on that fits beside what the run needs.
func (pool *Pool) MakeRoom(run string, most int64) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	pool.madeFor, pool.madeMost = run, most
	pool.settle()
}

// makesRoom reports whether the account's run has to wait before it holds much, for
// the one that room is made for. An error workflow does not: the run that failed gives
// nothing back before it ends. Nor does the answer of a run that is over, and settle
// has a reader wait where it is in the way.
func (account *Account) makesRoom() bool {
	pool := account.pool
	if account.answer || account.reader {
		return false
	}
	return pool.madeFor != "" && pool.madeFor != account.run && !account.counted() && account.failed == nil
}

// roomAgain is how long the others wait for one that was told that there is room, and
// that did not begin: another worker, here or in another process, had it by then.
const roomAgain = 100 * time.Millisecond

// tellRoom is the end of settle: it tells those that may start.
func (pool *Pool) tellRoom() {
	waiting := len(pool.rooms)
	if waiting == 0 {
		return
	}
	all := pool.beside(nil)
	pool.rooms = slices.DeleteFunc(pool.rooms, func(waits *room) bool {
		if pool.madeFor != "" && pool.madeFor != waits.run || !pool.hasRoom(waits.most, all) {
			return false
		}
		all.runs += waits.most
		go waits.call()
		return true
	})
	// Nothing may change once it is told, and then nobody would look again.
	if left := len(pool.rooms); left > 0 && left < waiting && !pool.looksAgain {
		pool.looksAgain = true
		time.AfterFunc(roomAgain, func() {
			pool.mu.Lock()
			defer pool.mu.Unlock()
			pool.looksAgain = false
			pool.settle()
		})
	}
}

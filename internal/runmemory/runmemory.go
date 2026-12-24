// Package runmemory keeps the data of large runs within what the server has.
//
// A run holds all its steps' data until it ends, and what is saved of it exists
// a few times over while it is on its way to the database. Nothing used to
// bound that, so one run could take all the memory of a server and end it, with
// every other run in it. Here a run asks before it takes more. One that needs
// more than there is at all is refused, and fails like any run whose step
// failed. One that would fit without its neighbours waits for them.
//
// Runs with little data, nearly all, are only counted: they never ask, and they
// never wait.
package runmemory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Setting is the setting that says how much there is.
const Setting = "execution.run_memory_mb"

// smallest is how much a run may hold before it has to ask, on a server with
// little memory. smallShare is the same as a share of what there is.
const (
	smallest   = 1 << 20
	smallShare = 64
)

// Pool is the memory that large runs share. A nil Pool has no end.
type Pool struct {
	limit int64
	small int64
	// apart is set where a large row's input and output are saved one after
	// the other (see Saving).
	apart bool

	mu sync.Mutex
	// taken is what the large runs hold, and saving how much of it goes when a
	// save is done.
	taken, saving int64
	// told is what elsewhere knows of saving.
	told int64
	// large and waiting count the runs that hold a part of taken, and those of
	// them that wait for more.
	large, waiting int
	// given is closed, and made anew, when somebody gives something back.
	given chan struct{}
}

// New is a pool of limit bytes, or no pool where limit is not positive. apart
// says that the database takes a large row's input and output apart, as
// PostgreSQL does here and SQLite cannot.
func New(limit int64, apart bool) *Pool {
	if limit <= 0 {
		return nil
	}
	return &Pool{limit: limit, small: max(smallest, limit/smallShare), apart: apart, given: make(chan struct{})}
}

// Account is what one run holds, its sub-workflows included. A nil Account
// holds nothing and may take anything.
type Account struct {
	pool *Pool

	mu           sync.Mutex
	held, saving int64
	// known and knownSaving are what the pool counts of them: all of it once
	// the run is large, and nothing before.
	known, knownSaving int64
	// waiters is how many of the run's steps wait. Only a run that calls
	// several sub-workflows at once has more than one.
	waiters int
	closed  bool
}

// Account is a new run's.
func (pool *Pool) Account() *Account {
	if pool == nil {
		return nil
	}
	return &Account{pool: pool}
}

// TooMuch is a run that needs more memory than there is for runs.
type TooMuch struct{ Need, Limit int64 }

func (err *TooMuch) Error() string {
	return fmt.Sprintf("the run holds too much data for this server: to keep and save it takes about %d MB of memory, and runs may take %d MB. "+
		"Let a sub-workflow do a part of the work, since its data is let go when it ends, give the server more memory, or raise %s",
		megabytes(err.Need), megabytes(err.Limit), Setting)
}

// ErrBusy is a run that would have to wait for runs that wait for it.
var ErrBusy = errors.New("the run holds much data, and other large runs hold the memory it needs to go on. Run it again when they are done, give the server more memory, or raise " + Setting)

func megabytes(bytes int64) int64 { return (bytes + 1<<19) >> 20 }

// Large reports whether the run has to ask before it takes more.
func (account *Account) Large() bool { return account.Would(0) }

// Would reports whether it would have to with more bytes than it holds.
func (account *Account) Would(more int64) bool {
	if account == nil {
		return false
	}
	account.mu.Lock()
	defer account.mu.Unlock()
	return account.held+more > account.pool.small
}

// Take adds bytes to what the run holds, and saving, which goes once a save is
// done (see Give). It waits while other large runs, or saves of its own that
// are still under way, hold what this one needs, for as long as ctx allows.
func (account *Account) Take(ctx context.Context, bytes, saving int64) error {
	if account == nil || bytes+saving <= 0 {
		return nil
	}
	pool := account.pool
	for {
		given, err := account.try(bytes, saving)
		if given == nil {
			account.pool.settle(saving)
			return err
		}
		select {
		case <-given:
			err = nil
		case <-ctx.Done():
			err = ctx.Err()
		}
		account.mu.Lock()
		pool.mu.Lock()
		if account.waiters--; account.waiters == 0 && account.known > 0 {
			pool.waiting--
		}
		pool.mu.Unlock()
		account.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

// TryTake is Take for somebody who has other work to do than to wait. It answers
// ErrBusy where Take would have waited.
func (account *Account) TryTake(bytes, saving int64) error {
	now, cancel := context.WithCancel(context.Background())
	cancel()
	err := account.Take(now, bytes, saving)
	if errors.Is(err, context.Canceled) {
		return ErrBusy
	}
	return err
}

// try takes the memory if it is there. If the run has to wait it answers what
// to wait for.
func (account *Account) try(bytes, saving int64) (<-chan struct{}, error) {
	pool := account.pool
	account.mu.Lock()
	defer account.mu.Unlock()
	held := account.held + bytes + saving
	if account.closed || held <= pool.small {
		account.held, account.saving = held, account.saving+saving
		return nil, nil
	}
	if held-account.saving > pool.limit {
		return nil, &TooMuch{Need: held - account.saving, Limit: pool.limit}
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.taken-account.known+held <= pool.limit {
		account.held, account.saving = held, account.saving+saving
		account.tell()
		return nil, nil
	}
	others, waiting := pool.large, pool.waiting
	if account.known > 0 {
		others--
		if account.waiters > 0 {
			waiting--
		}
	}
	if pool.saving == 0 && waiting >= others {
		// Everybody else who holds something waits, and nothing is being
		// saved: nobody would give anything back.
		return nil, ErrBusy
	}
	if account.waiters++; account.waiters == 1 && account.known > 0 {
		pool.waiting++
	}
	return pool.given, nil
}

// Hold is Take for what the run has already, whatever there is.
func (account *Account) Hold(bytes, saving int64) {
	if account == nil {
		return
	}
	defer account.pool.settle(saving)
	account.mu.Lock()
	defer account.mu.Unlock()
	account.held, account.saving = account.held+bytes+saving, account.saving+saving
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	account.tell()
}

// Give takes back what Take or Hold added.
func (account *Account) Give(bytes, saving int64) {
	if account == nil || bytes+saving <= 0 {
		return
	}
	defer account.pool.settle(saving)
	account.mu.Lock()
	defer account.mu.Unlock()
	if account.closed {
		return
	}
	account.held, account.saving = account.held-bytes-saving, account.saving-saving
	if account.known == 0 {
		return
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	account.tell()
}

// Close gives back everything the run holds, when it is over.
func (account *Account) Close() {
	if account == nil {
		return
	}
	defer account.pool.settle(1)
	account.mu.Lock()
	defer account.mu.Unlock()
	account.held, account.saving, account.closed = 0, 0, true
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	account.tell()
}

// tell has the pool count what the run holds now. The caller holds both locks.
func (account *Account) tell() {
	pool := account.pool
	known, saving := account.held, account.saving
	if known <= pool.small || account.closed {
		known, saving = 0, 0
	}
	if known == account.known && saving == account.knownSaving {
		return
	}
	switch {
	case known > 0 && account.known == 0:
		pool.large++
		if account.waiters > 0 {
			pool.waiting++
		}
	case known == 0 && account.known > 0:
		pool.large--
		if account.waiters > 0 {
			pool.waiting--
		}
	}
	less := known < account.known
	pool.taken += known - account.known
	pool.saving += saving - account.knownSaving
	account.known, account.knownSaving = known, saving
	if less {
		close(pool.given)
		pool.given = make(chan struct{})
	}
}

// settle is called after a change of what is being saved, without a lock. What
// SQLite takes of it is not Go's; PostgreSQL is in a process of its own.
func (pool *Pool) settle(saving int64) {
	if pool.apart || saving == 0 {
		return
	}
	pool.mu.Lock()
	change := pool.saving*sqliteCopies/savedCopies - pool.told
	pool.told += change
	pool.mu.Unlock()
	elsewhere.change(change)
}

// Taken is what large runs hold now, and Limit what they may.
func (pool *Pool) Taken() int64 {
	if pool == nil {
		return 0
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	return pool.taken
}

// Saving is about how much memory it takes to save a row with this much text
// beside the data itself: the text, and the copies on its way to the database.
func (account *Account) Saving(input, output int64) int64 {
	if account == nil {
		return 0
	}
	if account.pool.apart {
		return input + output + postgresCopies*max(input, output)
	}
	return savedCopies * (input + output)
}

// Input counts the text a run was started with, which it holds until done. SQLite
// writes a run's row whole, and so holds that text twice for a moment, each time
// the run's lease is renewed.
func (account *Account) Input(text []byte) (done func()) {
	bytes := int64(len(text))
	if account == nil || bytes < smallest {
		return func() {}
	}
	account.Hold(bytes, 0)
	rewritten := func() {}
	if !account.pool.apart {
		rewritten = Elsewhere(sqliteCopies * bytes)
	}
	return func() {
		account.Give(bytes, 0)
		rewritten()
	}
}

// savedCopies is what a text takes until it is in the database: itself, and
// SQLite's copies of it, as a parameter and in the row. PostgreSQL's driver
// makes two as well, as a parameter and in the message to the server.
const (
	savedCopies    = 1 + sqliteCopies
	sqliteCopies   = 2
	postgresCopies = 2
)

type accountKey struct{}

// With is ctx for the steps of a run, which take what they gather from its
// account.
func With(ctx context.Context, account *Account) context.Context {
	if account == nil {
		return ctx
	}
	return context.WithValue(ctx, accountKey{}, account)
}

// From is the account of the run whose step has ctx, or nil.
func From(ctx context.Context) *Account {
	account, _ := ctx.Value(accountKey{}).(*Account)
	return account
}

// Step is what one step gathers before anybody sees its output, such as the
// answers of a hundred requests. It is given back when the step ends, whose
// output is counted then.
type Step struct {
	account *Account
	mu      sync.Mutex
	taken   int64
}

type stepKey struct{}

// Begin is ctx for a step of the account's run.
func Begin(ctx context.Context, account *Account) (context.Context, *Step) {
	if account == nil {
		return ctx, nil
	}
	step := &Step{account: account}
	return context.WithValue(ctx, stepKey{}, step), step
}

// End gives back what the step gathered.
func (step *Step) End() {
	if step == nil {
		return
	}
	step.mu.Lock()
	defer step.mu.Unlock()
	step.account.Give(step.taken, 0)
	step.taken = 0
}

// Gathering reports whether ctx is a step's whose run is counted.
func Gathering(ctx context.Context) bool {
	step, _ := ctx.Value(stepKey{}).(*Step)
	return step != nil
}

// gatherEvery is how much a step may gather between two calls of Gather.
const gatherEvery = 1 << 20

// Gatherer calls Gather for a step that gathers in small pieces.
type Gatherer struct {
	Context context.Context
	pending int64
}

// Add counts bytes more.
func (gatherer *Gatherer) Add(bytes int64) error {
	if gatherer.pending += bytes; gatherer.pending < gatherEvery {
		return nil
	}
	bytes, gatherer.pending = gatherer.pending, 0
	return Gather(gatherer.Context, bytes)
}

// Reader is source for a step that keeps what it reads.
func Reader(ctx context.Context, source io.Reader) io.Reader {
	return &gatheredReader{source: source, gatherer: Gatherer{Context: ctx}}
}

type gatheredReader struct {
	source   io.Reader
	gatherer Gatherer
}

func (reader *gatheredReader) Read(into []byte) (int, error) {
	count, err := reader.source.Read(into)
	if refused := reader.gatherer.Add(int64(count)); refused != nil {
		return count, refused
	}
	return count, err
}

// Gather is called by a step that is about to keep bytes more. The error is the
// step's.
func Gather(ctx context.Context, bytes int64) error {
	step, _ := ctx.Value(stepKey{}).(*Step)
	if step == nil {
		return nil
	}
	if err := step.account.Take(ctx, bytes, 0); err != nil {
		return err
	}
	step.mu.Lock()
	step.taken += bytes
	step.mu.Unlock()
	return nil
}

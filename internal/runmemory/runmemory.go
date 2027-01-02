// Package runmemory keeps the data of large runs within what the server has.
//
// A run holds all its steps' data until it ends, and what is saved of it exists
// a few times over while it is on its way to the database. Nothing used to
// bound that, so one run could take all the memory of a server and end it, with
// every other run in it. Here a run asks before it takes more. One that needs
// more than there is at all is refused, and fails like any run whose step
// failed. One that would fit without its neighbours waits for them.
//
// Runs with little data, nearly all, are not counted: they never wait.
//
// # Why every wait ends
//
// What a run asks for is either data, which it holds until it ends, or the
// memory for a save, which it holds while something is written.
//
//  1. Whoever saves asks for all of it just before the write, gives it back
//     right after it, and asks for nothing in between. So a save under way
//     always ends, and those that wait for it take their turns.
//  2. A run says how much its saves will take when it asks for the data that is
//     saved (Ask.Save), and data is only given while the largest of these still
//     fits beside it. So a save waits for other saves, and never for data. One
//     that nobody foresaw goes ahead when no other is under way, after a moment
//     in which somebody may give data back.
//  3. A run waits for data while a save or another large run goes on. When all
//     that hold data wait for more, nobody would give any back: the last to
//     come is refused, fails, and gives back what it holds. That is for the others:
//     until one of them goes on, no run is given data that holds none yet.
//  4. Who reads a finished run back asks for all of it at once, and lets go of
//     it without asking for more that it needs. Runs come first: a reader is
//     given nothing that a run which waits would miss once the other runs are
//     done, and stops sending from memory when it is wanted (see Wanted).
//  5. The bodies of requests have a small part of the pool, and wait only for
//     each other and for memory, a few seconds (see Body).
//  6. A run that is to begin and has waited for long may have room made for it:
//     those that hold little wait before they hold much, for a while (see MakeRoom).
//     Who waits for the answer of a run does not, nor does a reader who fits beside.
//  7. A wait ends with its context, and after longestWait in any case, for what
//     the pool cannot see, such as a run that waits for the answer of another.
//
// Everything is decided under one lock, by settle, after each change: who waits
// is given what it waits for there, and is not woken to look for itself.
package runmemory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"runtime/metrics"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Setting is the setting that says how much there is.
const Setting = "execution.run_memory_mb"

// A run is counted, and has to ask, once it holds more than small. So is one
// with a save of more than smallSave: the same text a thousand times is one in
// memory, and a thousand in the database.
const (
	small     = 1 << 20
	smallSave = 8 << 20
)

var (
	// longestWait is how long a run waits for data. The worker it occupies is
	// one that small runs could use.
	longestWait = 2 * time.Minute
	// saveWait is how long a save that nobody foresaw waits for data to be
	// given back before it goes ahead.
	saveWait = 5 * time.Second
)

// Pool is the memory that large runs share. A nil Pool has no end.
type Pool struct {
	limit int64
	// container is what the whole server may take (see In).
	container int64
	// apart is set where a large row's input and output are saved one after
	// the other (see Saving).
	apart bool

	mu sync.Mutex
	// data is what the large runs hold, and saving what the saves under way do.
	// read is the part of data that readers hold.
	data, saving, read int64
	// aside is what the runs may take that stand aside (see Aside).
	aside int64
	large map[*Account]struct{}
	// known is what the shortage knows of the two.
	known int64
	// garbage is what was given back since the collection that began after
	// cycle.
	garbage int64
	cycle   uint64
	// asking wait for data, and savers for the memory to save, first come
	// first.
	asking, savers []*waiter
	bodies         lines
	// rooms are the runs that are to begin when there is room, the one that waits
	// for longest first (see WhenRoom), and madeFor is which of them room is made for,
	// which is expected to take madeMost.
	rooms    []*room
	madeFor  string
	madeMost int64
	// looksAgain is set while the rooms are to be looked at again (see roomAgain).
	looksAgain bool
}

// New is a pool of limit bytes, or no pool where limit is not positive. apart
// says that the database takes a large row's input and output apart, as
// PostgreSQL does here and SQLite cannot.
func New(limit int64, apart bool) *Pool {
	if limit <= 0 {
		return nil
	}
	return &Pool{limit: limit, apart: apart, large: map[*Account]struct{}{}}
}

// In tells the pool what the whole server may take, or 0 where nothing ends it for taking
// more. Call it before the pool is used.
func (pool *Pool) In(container int64) *Pool {
	if pool != nil {
		pool.container = container
	}
	return pool
}

// Account is what one run holds, its sub-workflows included. A nil Account
// holds nothing and may take anything. The pool's lock guards it.
type Account struct {
	pool *Pool
	data int64
	// loan is the part of data that is borrowed (see Borrow).
	loan int64
	// save is the most that one of its saves takes, as far as it said.
	save int64
	// waits is how many of the run's steps wait for data.
	waits  int
	closed bool
	// reader is set for one who reads a finished run back.
	reader bool
	// answer is set for one who waits for a run (see Answer).
	answer bool
	// busy is set once a step of the run was turned away (see TurnedAway), and
	// missed is what the run would have taken then.
	busy   bool
	missed int64
	// body is set while it is a request's (see Body), and came is what a run got
	// with the request that it was made of.
	body bool
	came int64
	// most is what a run that started with much is expected to take (see Start),
	// and run is which one it is.
	most int64
	run  string
	// failed is the account of the run whose error workflow this one is.
	failed *Account
	// again reports whether the run starts again when it is refused (see Again).
	again func() bool
}

// Ask is what a run asks for.
type Ask struct {
	// Data is what it is about to hold, and Back what it lets go of for it.
	Data, Back int64
	// Save is what the largest save will take that this leads to.
	Save int64
	// Spare is set for what a run cannot do without, though it may be more than runs may
	// take: it gets that as well where the server has it and so much more.
	Spare int64
	// loan is set for what a step only borrows (see Borrow). A run that is alone
	// always gets that: where it has too little room for it, less is counted.
	loan bool
	// needed is set for what the run is over without (see Need).
	needed bool
}

// waiter is somebody who waits, until answer has why it was refused, or nil.
type waiter struct {
	account *Account
	ask     Ask
	bytes   int64
	since   time.Time
	answer  chan error
	// given is how much data it was given.
	given int64
}

// Account is a new run's.
func (pool *Pool) Account() *Account {
	if pool == nil {
		return nil
	}
	return &Account{pool: pool}
}

// Reader is an account for somebody who reads a finished run back.
func (pool *Pool) Reader() *Account {
	account := pool.Account()
	if account != nil {
		account.reader = true
	}
	return account
}

// Answer is an account for somebody who waits for a run and hears how it ended, or how
// it goes on after a wait. It counts as a run's that is under way: the run is of no use
// without it.
func (pool *Pool) Answer() *Account {
	account := pool.Account()
	if account != nil {
		account.answer = true
	}
	return account
}

// Wanted reports whether somebody waits for memory.
func (account *Account) Wanted() bool {
	if account == nil {
		return false
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	return len(account.pool.asking) > 0
}

// Keep gives back all but so many bytes.
func (account *Account) Keep(bytes int64) {
	if account == nil {
		return
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	account.set(min(account.data, bytes), 0)
	account.pool.settle()
}

// TooMuch is a run that needs more memory than there is for runs.
type TooMuch struct {
	Need, Limit int64
	// server is set where Limit is what the server has, and not what runs may take.
	server bool
}

func (err *TooMuch) Error() string {
	if err.server {
		return fmt.Sprintf("the run holds too much data for this server: to keep and save it takes about %d MB of memory, and the server has %d MB. "+
			"Let a sub-workflow do a part of the work, since its data is let go when it ends, or give the server more memory", megabytes(err.Need), megabytes(err.Limit))
	}
	return fmt.Sprintf("the run holds too much data for this server: to keep and save it takes about %d MB of memory, and runs may take %d MB. "+
		"Let a sub-workflow do a part of the work, since its data is let go when it ends, give the server more memory, or raise %s",
		max(megabytes(err.Need), megabytes(err.Limit)+1), megabytes(err.Limit), Setting)
}

// ErrBusy is a run that would have to wait for runs that wait for it, or that
// waited for long enough.
var ErrBusy = errors.New("the run holds much data, and other large runs hold the memory it needs to go on. Run it again when they are done, give the server more memory, or raise " + Setting)

// Refused reports whether err says that a run gets no memory for its data. What was
// refused is not to be tried another way: that would ask for the same again.
func Refused(err error) bool {
	var tooMuch *TooMuch
	return errors.As(err, &tooMuch) || errors.Is(err, ErrBusy)
}

func megabytes(bytes int64) int64 { return (bytes + 1<<19) >> 20 }

// Large reports whether the run has to ask for more.
func (account *Account) Large() bool {
	if account == nil {
		return false
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	return account.asks()
}

// asks is Large for who holds the lock. What a run came with is counted, but as
// long as it adds little to it, it is as good as a small one.
func (account *Account) asks() bool {
	return account.data > account.came+small || account.save > smallSave
}

// counted reports whether the pool counts what the account holds.
func (account *Account) counted() bool {
	_, counted := account.pool.large[account]
	return counted
}

// Would reports whether it would be with more bytes than it holds.
func (account *Account) Would(more int64) bool {
	if account == nil {
		return false
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	return account.data+more > account.came+small
}

// Data is what the run holds.
func (account *Account) Data() int64 {
	if account == nil {
		return 0
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	return account.data
}

const (
	// asideShare is the part of the pool that the runs may take which stand aside.
	asideShare = 4
	// asideRun is what a run takes beside its data while it waits.
	asideRun = 128 << 10
)

// Aside is what a run takes that waits for another service without a place, or nil where
// nothing bounds that.
type Aside struct {
	pool  *Pool
	bytes int64
}

// Aside is asked before a run gives its place up to any other, because it only waits
// for another service. A run with little data is not counted, since only a few work at
// once. How many wait is not bounded like that, so here their sum is. holds is what the
// run has beside the data of its steps, and got what a step has received and not put out.
//
// It reports false for a run that is counted, and where the others leave no room. Then
// bytes is what the run takes.
func (account *Account) Aside(holds, got int64) (aside *Aside, bytes int64, ok bool) {
	if account == nil {
		return nil, 0, true
	}
	pool := account.pool
	pool.mu.Lock()
	defer pool.mu.Unlock()
	// Its steps are kept as text as well, to be saved when it ends.
	bytes = 2*(account.data+got) + holds + asideRun
	if account.counted() || !pool.setAside(bytes) {
		return nil, bytes, false
	}
	return &Aside{pool, bytes}, bytes, true
}

func (pool *Pool) setAside(bytes int64) bool {
	aside := pool.aside + bytes
	if aside > pool.limit/asideShare || aside+pool.data+pool.saving > pool.limit {
		return false
	}
	pool.aside = aside
	return true
}

// Got counts so many bytes more that have come, and reports false where there is no
// room for them.
func (aside *Aside) Got(bytes int64) bool {
	if aside == nil {
		return true
	}
	aside.pool.mu.Lock()
	defer aside.pool.mu.Unlock()
	if !aside.pool.setAside(2 * bytes) {
		return false
	}
	aside.bytes += 2 * bytes
	return true
}

// End is called when the run goes on.
func (aside *Aside) End() {
	if aside == nil {
		return
	}
	aside.pool.mu.Lock()
	defer aside.pool.mu.Unlock()
	aside.pool.aside -= aside.bytes
	aside.bytes = 0
	aside.pool.settle()
}

// Take asks for data. It waits while other large runs hold it, for as long as
// ctx allows, and whatever ctx says takes what is there. The caller must not
// have a save under way.
func (account *Account) Take(ctx context.Context, ask Ask) error {
	_, err := account.take(ctx, ask)
	return err
}

// take is Take, and says how much data was given.
func (account *Account) take(ctx context.Context, ask Ask) (given int64, refused error) {
	if account == nil {
		return 0, nil
	}
	pool := account.pool
	pool.mu.Lock()
	after := account.data + ask.Data - ask.Back
	ask.Save = max(ask.Save, account.save)
	counted := after > account.came+small || ask.Save > smallSave
	if counted {
		ask.Save = max(ask.Save, pool.batch())
	}
	if account.closed || !counted || ask.Data <= ask.Back && ask.Save <= account.save {
		account.set(after, account.saves(ask))
		if ask.loan {
			account.loan += ask.Data
		}
		pool.settle()
		pool.mu.Unlock()
		return ask.Data, nil
	}
	if need := after - account.loan + ask.Save; need > pool.most(ask) && !ask.loan {
		pool.mu.Unlock()
		if ask.Spare > 0 {
			return 0, &TooMuch{Need: need, Limit: pool.container, server: true}
		}
		return 0, &TooMuch{Need: need, Limit: pool.limit}
	}
	waiting := &waiter{account: account, ask: ask, answer: make(chan error, 1)}
	pool.asking = append(pool.asking, waiting)
	account.wait(1)
	pool.settle()
	pool.mu.Unlock()
	defer func() {
		if refused == nil {
			pool.collect()
		}
	}()
	select {
	case err := <-waiting.answer:
		return waiting.given, err
	default:
	}
	if leave, _ := ctx.Value(placeKey{}).(func() func()); leave != nil {
		defer leave()()
	}
	limit := time.NewTimer(longestWait)
	defer limit.Stop()
	var ended error
	select {
	case err := <-waiting.answer:
		return waiting.given, err
	case <-ctx.Done():
		if ended = context.Cause(ctx); errors.Is(ended, context.DeadlineExceeded) {
			// The step's time was up while it waited, and not at its work.
			ended = ErrBusy
		}
	case <-limit.C:
		ended = ErrBusy
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	place := slices.Index(pool.asking, waiting)
	if place < 0 {
		// Answered in the meantime.
		err := <-waiting.answer
		return waiting.given, err
	}
	pool.asking = slices.Delete(pool.asking, place, place+1)
	account.wait(-1)
	pool.settle()
	return 0, ended
}

// TryTake is Take for somebody who has other work to do than to wait. It answers
// ErrBusy where Take would have waited.
func (account *Account) TryTake(ask Ask) error {
	now, cancel := context.WithCancelCause(context.Background())
	cancel(ErrBusy)
	return account.Take(now, ask)
}

// Need is Take for what a run cannot go on without. A run that is turned away
// because others hold the memory is over, whatever becomes of the error on its
// way (see TurnedAway).
func (account *Account) Need(ctx context.Context, ask Ask) error {
	_, err := account.need(ctx, ask)
	return err
}

func (account *Account) need(ctx context.Context, ask Ask) (given int64, err error) {
	ask.needed = true
	given, err = account.take(ctx, ask)
	if errors.Is(err, ErrBusy) {
		account.pool.mu.Lock()
		account.busy = true
		held := account.data + ask.Data - ask.Back
		// It may not have said what it takes to save what it holds. That is a guess, so it
		// has no more than one other such run wait for this one.
		unsaid := min(held+account.Saving(0, held), account.pool.limit/2)
		account.missed = max(account.missed, held+max(ask.Save, account.save), unsaid)
		account.pool.mu.Unlock()
	}
	return given, err
}

// Missed is what the run would have held with what it was turned away with, and what
// it takes to save that, or 0.
func (account *Account) Missed() int64 {
	if account == nil {
		return 0
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	return account.missed
}

// TurnedAway is ErrBusy once a step of the run was refused what it needed, and
// nil otherwise. The step may have made something else of the error: an item
// that failed, or an answer to a model.
func (account *Account) TurnedAway() error {
	if account == nil {
		return nil
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	if account.busy {
		return ErrBusy
	}
	return nil
}

// ForErrorWorkflow is an account for the error workflow of a run that failed and
// still holds its data. It holds nothing yet, so a small one never asks, however
// much the failed run has. The caller closes it.
func (account *Account) ForErrorWorkflow() *Account {
	if account == nil {
		return nil
	}
	return &Account{pool: account.pool, failed: account}
}

// wait counts a step that waits, or no longer does. The failed run gives nothing
// back before its error workflow ends, so it waits as well.
func (account *Account) wait(steps int) {
	for ; account != nil; account = account.failed {
		account.waits += steps
	}
}

// holds is what is not given back before the account's wait is over.
func (account *Account) holds() (data int64) {
	for ; account != nil; account = account.failed {
		data += account.data
	}
	return data
}

// Again says when the run is not lost by being refused, because it starts again.
// may is called with the pool locked.
func (account *Account) Again(may func() bool) {
	if account == nil {
		return
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	account.again = may
}

// gives reports whether something is given back when the run ends.
func (account *Account) gives() bool {
	for ; account != nil; account = account.failed {
		if account.counted() && !account.empty() {
			return true
		}
	}
	return false
}

// Hold counts what the run has already, whatever there is.
func (account *Account) Hold(bytes int64) {
	if account == nil || bytes == 0 {
		return
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	account.set(account.data+bytes, account.save)
	account.pool.settle()
}

// Give takes back what Take or Hold added.
func (account *Account) Give(bytes int64) { account.Hold(-bytes) }

// Close gives back everything the run holds, when it is over.
func (account *Account) Close() {
	if account == nil {
		return
	}
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	account.most = 0
	account.set(0, 0)
	account.closed = true
	account.pool.settle()
}

// Save asks for what a write takes (see Saving), and waits for the saves before
// it. done gives it back, once the write is over. In between the caller must
// neither take data nor save anything else, or it could wait for itself.
//
// It has no error: what is saved is in memory already, so there is no use in
// refusing the write. Too much to save is refused with the data.
func (account *Account) Save(bytes int64) (done func()) {
	if account == nil || bytes <= 0 {
		return func() {}
	}
	pool := account.pool
	waiting := &waiter{account: account, bytes: bytes, since: time.Now(), answer: make(chan error, 1)}
	pool.mu.Lock()
	if !account.asks() && bytes <= smallSave {
		pool.mu.Unlock()
		return func() {}
	}
	pool.savers = append(pool.savers, waiting)
	pool.settle()
	pool.mu.Unlock()
	select {
	case <-waiting.answer:
	default:
		again := time.NewTicker(saveWait)
		for granted := false; !granted; {
			select {
			case <-waiting.answer:
				granted = true
			case <-again.C:
				pool.mu.Lock()
				pool.settle()
				pool.mu.Unlock()
			}
		}
		again.Stop()
	}
	pool.collect()
	written := pool.elsewhere(bytes)
	var once sync.Once
	return func() {
		once.Do(func() {
			written()
			pool.mu.Lock()
			defer pool.mu.Unlock()
			pool.saving -= bytes
			if pool.apart {
				pool.letGo(bytes)
			} else {
				pool.letGo(bytes / savedCopies) // The rest was SQLite's, not Go's.
			}
			pool.settle()
		})
	}
}

// set has the pool count what the run holds now. The caller holds the lock.
func (account *Account) set(data, save int64) {
	if account.closed {
		return
	}
	pool := account.pool
	if account.counted() {
		pool.data -= account.data
		if account.reader {
			pool.read -= account.data
		}
		delete(pool.large, account)
	}
	pool.letGo(account.data - data)
	account.data, account.save = data, save
	// A run that was let in with much counts from then on, though it holds nothing yet.
	if data > small || save > smallSave || account.body && data > 0 || account.most > 0 {
		pool.data += data
		if account.reader {
			pool.read += data
		}
		pool.large[account] = struct{}{}
	}
}

// settle gives those who wait what they can have, and refuses the last of them
// if nothing would ever be given back. The caller holds the lock.
func (pool *Pool) settle() {
	defer pool.told()
	defer pool.tellRoom()
	defer pool.settleBodies()
	for len(pool.savers) > 0 && pool.maySave(pool.savers[0]) {
		pool.saving += pool.savers[0].bytes
		pool.savers[0].answer <- nil
		pool.savers = slices.Delete(pool.savers, 0, 1)
	}
	if len(pool.asking) == 0 {
		return
	}
	saves := pool.largestSave()
	for _, waiting := range pool.savers {
		saves = max(saves, waiting.bytes)
	}
	give := func(waiting *waiter) bool {
		if waiting.account.makesRoom() {
			return false
		}
		account, ask := waiting.account, waiting.asks(max(saves, pool.saving))
		account.giveWay(ask, saves)
		data := pool.data + ask.Data - ask.Back
		if !account.counted() {
			data += account.data
		}
		if data+max(saves, pool.saving, ask.Save) > pool.most(ask) {
			return false
		}
		account.set(account.data+ask.Data-ask.Back, account.saves(ask))
		if ask.loan {
			account.loan += ask.Data
		}
		saves = max(saves, ask.Save)
		account.wait(-1)
		waiting.given = ask.Data
		waiting.answer <- nil
		return true
	}
	pool.asking = slices.DeleteFunc(pool.asking, func(waiting *waiter) bool {
		return !waiting.account.reader && !waiting.account.isNew() && give(waiting)
	})
	if !pool.standsStill() {
		pool.asking = slices.DeleteFunc(pool.asking, func(waiting *waiter) bool { return waiting.account.isNew() && give(waiting) })
	}
	// What the runs that still wait will need once the others are done, and the one
	// that room is made for once it begins.
	needed := int64(0)
	if pool.madeFor != "" {
		needed = pool.madeMost + max(saves, pool.batch())
	}
	for _, waiting := range pool.asking {
		if account, ask := waiting.account, waiting.asks(saves); !account.reader {
			needed = max(needed, account.holds()+ask.Data-ask.Back+max(saves, ask.Save))
		}
	}
	pool.asking = slices.DeleteFunc(pool.asking, func(waiting *waiter) bool {
		return waiting.account.reader && (needed == 0 || needed+pool.read+waiting.ask.Data <= pool.limit) && give(waiting)
	})
	for len(pool.asking) > 0 && pool.saving == 0 && len(pool.savers) == 0 && pool.stuck() {
		// One is refused, and with it the other steps of its run that wait.
		index := pool.refused()
		if index < 0 {
			break
		}
		waiting := pool.asking[index]
		pool.asking = slices.Delete(pool.asking, index, index+1)
		waiting.account.wait(-1)
		// Known at once, and not once its step has heard it: what it gives back
		// is not for a new run (see standsStill).
		waiting.account.busy = waiting.account.busy || waiting.ask.needed
		waiting.answer <- ErrBusy
	}
}

// refused is which of those who wait goes when all of them do: the last to come
// whose run starts again, and otherwise the last. Refusing a run that holds
// nothing would give nothing back. It is -1 if there is none.
func (pool *Pool) refused() int {
	last := -1
	for index, waiting := range slices.Backward(pool.asking) {
		account := waiting.account
		if !account.gives() {
			continue
		}
		if account.again != nil && account.again() {
			return index
		}
		last = max(last, index)
	}
	return last
}

// giveWay takes back of the run's loans what a firm ask of the run itself would
// miss even without the other runs. A loan is an estimate, and the run cannot go
// on without the other. The caller holds the lock.
func (account *Account) giveWay(ask Ask, saves int64) {
	if ask.loan || account.loan == 0 {
		return
	}
	missing := account.holds() + ask.Data - ask.Back + max(saves, ask.Save) - account.pool.limit
	if missing = min(missing, account.loan); missing > 0 {
		account.loan -= missing
		account.set(account.data-missing, account.save)
	}
}

// saves is the run's largest save once it has what it asked for. A loan leads to
// none, and a small run is small again after it. Nor is one counted that may take more than
// runs may have: no other run would be given anything beside it. It goes ahead like one that
// nobody foresaw.
func (account *Account) saves(ask Ask) int64 {
	if ask.loan || ask.Spare > 0 {
		return account.save
	}
	return max(account.save, ask.Save)
}

// repay gives back a loan, or what is left of it, but for as much as the run keeps.
// It answers how much that is.
func (account *Account) repay(bytes, keeps int64) (kept int64) {
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	bytes = min(bytes, account.loan)
	kept = min(bytes, keeps)
	account.loan -= bytes
	account.set(account.data-bytes+kept, account.save)
	account.pool.settle()
	return kept
}

// asks is what is waited for, with saves to be left beside it. The caller holds
// the lock.
func (waiting *waiter) asks(saves int64) Ask {
	ask := waiting.ask
	if ask.loan {
		room := waiting.account.pool.limit - waiting.account.holds() - max(saves, ask.Save)
		ask.Data = max(min(ask.Data, room), 0)
	}
	return ask
}

// told tells who keeps what might be used again how much there is left.
func (pool *Pool) told() {
	now := pool.data + pool.saving
	if now == pool.known {
		return
	}
	short.take(now - pool.known)
	pool.known = now
}

// letGo counts what is garbage from now on. The caller holds the lock.
func (pool *Pool) letGo(bytes int64) {
	if bytes > 0 && short.most.Load() > 0 {
		pool.garbage += bytes
		pool.cycle = cycles()
	}
}

// collect is called by who was given memory, before using it. What was given
// back is still there until the next collection. Where a container limits the
// memory, Go is made to collect before the two together are more than there is:
// it would do so a moment later by itself, and be that moment too late.
func (pool *Pool) collect() {
	if short.most.Load() == 0 {
		return
	}
	pool.mu.Lock()
	due := pool.garbage > pool.limit/16 && pool.data+pool.saving+pool.garbage > pool.limit
	// The first of the two may have been under way when it was given back.
	if due && cycles() >= pool.cycle+2 {
		due, pool.garbage = false, 0
	}
	if due {
		pool.garbage = 0
	}
	pool.mu.Unlock()
	if due {
		runtime.GC()
	}
}

// cycles is how many collections there were.
func cycles() uint64 {
	samples := []metrics.Sample{{Name: "/gc/cycles/total:gc-cycles"}}
	metrics.Read(samples)
	return samples[0].Value.Uint64()
}

// stuck reports whether everybody who holds data waits for more. Bodies do not
// count: none of them gives back what a run waits for.
func (pool *Pool) stuck() bool {
	held := false
	for account := range pool.large {
		if account.body || account.empty() {
			continue
		}
		if account.waits == 0 {
			return false
		}
		held = true
	}
	return held
}

// empty reports whether the account is counted for nothing but what its run was let in
// for (see Start), so that nobody waits for what it has.
func (account *Account) empty() bool { return account.data == 0 && account.save <= smallSave }

// isNew reports whether the account's run holds nothing yet that counts, and was not
// let in for more either (see Start). Somebody who waits for a run is not new, nor is
// the error workflow of one: see makesRoom.
func (account *Account) isNew() bool {
	return !account.reader && !account.answer && account.failed == nil && !account.counted()
}

// standsStill reports whether the runs that hold data all wait for more, or are over
// because they were refused it (see TurnedAway). What those give back is for the
// others: a new run that took it would wait next, and the runs would be refused in
// turn, without end.
func (pool *Pool) standsStill() bool {
	waits := false
	for account := range pool.large {
		if account.body || account.empty() {
			continue
		}
		if account.waits == 0 && !account.busy {
			return false
		}
		waits = waits || account.waits > 0
	}
	return waits
}

// maySave reports whether a save may go ahead now.
func (pool *Pool) maySave(waiting *waiter) bool {
	if pool.data+pool.saving+waiting.bytes <= pool.limit {
		return true
	}
	return pool.saving == 0 && (time.Since(waiting.since) >= saveWait || pool.nobodyGives())
}

// nobodyGives reports whether everybody who holds data waits, for more or for a
// save. Then it is of no use to wait until some is given back.
func (pool *Pool) nobodyGives() bool {
	for account := range pool.large {
		if !account.empty() && account.waits == 0 && !slices.ContainsFunc(pool.savers, func(saver *waiter) bool { return saver.account == account }) {
			return false
		}
	}
	return true
}

// largestSave is the most that a save may take that a run said it will make.
func (pool *Pool) largestSave() int64 {
	most := int64(0)
	for account := range pool.large {
		most = max(most, account.save)
	}
	return most
}

// batch is what the small rows of a run may take that are saved together.
func (pool *Pool) batch() int64 { return min(12<<20, pool.limit/16) }

// Batch is how much of a large run's rows is saved together: as much as its
// largest row takes, or a few megabytes.
func (account *Account) Batch() int64 {
	account.pool.mu.Lock()
	defer account.pool.mu.Unlock()
	return max(account.save, account.pool.batch())
}

// TooMuch is an error if the run can never save so much beside what it holds.
func (account *Account) TooMuch(save int64) error {
	if account == nil || account.Data()+save <= account.pool.limit {
		return nil
	}
	return &TooMuch{Need: account.Data() + save, Limit: account.pool.limit}
}

// BesideSave is what a server needs beside the data and the save of its only large run. What
// is counted for those comes close to what they use: with 256 MB, 216 went through and 232
// ended the server now and then, with 512 MB it was 485 and 511, with 1 GB 914 and 1,084.
const BesideSave = 26 << 20

// Container is what the whole server may take, or 0 (see In).
func (account *Account) Container() int64 {
	if account == nil {
		return 0
	}
	return account.pool.container
}

// most is what runs may hold, with a save beside it, once one of them was given ask.
func (pool *Pool) most(ask Ask) int64 {
	switch {
	case ask.Spare == 0:
		return pool.limit
	case pool.container <= 0:
		return math.MaxInt64
	default:
		return max(pool.limit, pool.container-ask.Spare)
	}
}

// elsewhere counts what SQLite takes of a save, which is not Go's. PostgreSQL is
// in a process of its own.
func (pool *Pool) elsewhere(save int64) (done func()) {
	if pool.apart {
		return func() {}
	}
	copies := save * sqliteCopies / savedCopies
	elsewhere.waitForScripts(copies)
	return Elsewhere(copies)
}

// Limit is what large runs may take, or 0 without one.
func (pool *Pool) Limit() int64 {
	if pool == nil {
		return 0
	}
	return pool.limit
}

// Taken is what large runs hold and save now.
func (pool *Pool) Taken() int64 {
	if pool == nil {
		return 0
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	return pool.data + pool.saving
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
	if account == nil || bytes < small {
		return func() {}
	}
	account.Hold(bytes)
	rewritten := func() {}
	if !account.pool.apart {
		rewritten = Elsewhere(sqliteCopies * bytes)
	}
	return func() {
		account.Give(bytes)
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
	// taken is what the step gathered, and loaned what it borrowed and has not
	// given back.
	taken, loaned int64
}

type (
	stepKey  struct{}
	placeKey struct{}
)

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
	step.account.Give(step.Handed())
}

// Handed is what the step gathered, for the caller to give back.
func (step *Step) Handed() int64 {
	if step == nil {
		return 0
	}
	step.mu.Lock()
	taken, loaned := step.taken, step.loaned
	step.taken, step.loaned = 0, 0
	step.mu.Unlock()
	if loaned > 0 {
		step.account.repay(loaned, 0)
	}
	return taken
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
	// pending is atomic because an agent's tools run beside each other.
	pending atomic.Int64
}

// Add counts bytes more.
func (gatherer *Gatherer) Add(bytes int64) error {
	if gatherer.pending.Add(bytes) < gatherEvery {
		return nil
	}
	return Gather(gatherer.Context, gatherer.pending.Swap(0))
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
func Gather(ctx context.Context, bytes int64) error { return GatherFor(ctx, Ask{Data: bytes}) }

// GatherFor is Gather for who knows more about it: a step that says what its output will
// take to be saved waits before it takes anything, and not in the middle.
func GatherFor(ctx context.Context, ask Ask) error {
	step, _ := ctx.Value(stepKey{}).(*Step)
	if step == nil {
		return nil
	}
	if err := step.account.Need(ctx, ask); err != nil {
		return err
	}
	step.add(ask.Data)
	return nil
}

// TryGather is Gather for a step that holds something others need, such as a
// database connection, and can let go of it. It answers ErrBusy where Gather would
// have waited, and the step is not refused by that: it gives back what it gathered
// (Return) and asks for all of it at once.
func TryGather(ctx context.Context, bytes int64) error {
	step, _ := ctx.Value(stepKey{}).(*Step)
	if step == nil {
		return nil
	}
	if err := step.account.TryTake(Ask{Data: bytes}); err != nil {
		return err
	}
	step.add(bytes)
	return nil
}

// Saving is what the engine will ask for beside data to save so many items with so
// much text, once the step returns them. A step that asks for it as well can go on
// once it has its data. It is 0 for a run that is not counted with that data.
func Saving(ctx context.Context, data, items, text int64) int64 {
	step, _ := ctx.Value(stepKey{}).(*Step)
	if step == nil || !step.account.Would(data) {
		return 0
	}
	return step.account.Saving(0, text+items*itemRoom)
}

// Return gives back some of what the step gathered.
func Return(ctx context.Context, bytes int64) {
	step, _ := ctx.Value(stepKey{}).(*Step)
	if step == nil {
		return
	}
	step.mu.Lock()
	bytes = min(bytes, step.taken)
	step.taken -= bytes
	step.mu.Unlock()
	step.account.Give(bytes)
}

// Borrow is Gather for an estimate of what the step needs for a while, such as
// the memory of a script. back gives it back; the end of the step does so too.
// It waits for other runs, and can be refused because of them. A run that is
// alone is not, since the estimate may be far too high: it gets what is left. And
// what the run asks for otherwise comes first: the loan is less then.
func Borrow(ctx context.Context, bytes int64) (back func(), err error) {
	settle, err := Lend(ctx, bytes)
	if err != nil {
		return nil, err
	}
	return func() { settle(0) }, nil
}

// Lend is Borrow for one whose result is in what it borrowed. settle ends the loan,
// and leaves as much of it with the step as the result takes: it never waits for
// what it has already. It answers how much that is, and nothing the second time.
func Lend(ctx context.Context, bytes int64) (settle func(result int64) (kept int64), err error) {
	step, _ := ctx.Value(stepKey{}).(*Step)
	if step == nil || bytes <= 0 {
		return func(int64) int64 { return 0 }, nil
	}
	given, err := step.account.need(ctx, Ask{Data: bytes, loan: true})
	if err != nil {
		return nil, err
	}
	step.mu.Lock()
	defer step.mu.Unlock()
	step.loaned += given
	return func(result int64) int64 {
		step.mu.Lock()
		// The end of the step may have been before.
		back := min(given, step.loaned)
		step.loaned -= back
		given = 0
		step.mu.Unlock()
		kept := step.account.repay(back, result)
		step.add(kept)
		return kept
	}, nil
}

// Holds counts what the step has already, whatever there is, until done or the
// end of the step.
func Holds(ctx context.Context, bytes int64) (done func()) {
	step, _ := ctx.Value(stepKey{}).(*Step)
	if step == nil || bytes <= 0 {
		return func() {}
	}
	step.account.Hold(bytes)
	step.add(bytes)
	return sync.OnceFunc(func() {
		step.mu.Lock()
		bytes := min(bytes, step.taken)
		step.taken -= bytes
		step.mu.Unlock()
		step.account.Give(bytes)
	})
}

func (step *Step) add(bytes int64) {
	step.mu.Lock()
	defer step.mu.Unlock()
	step.taken += bytes
}

// InPlace is ctx for somebody who has one of a few places, such as one of the
// scripts that may run at once. leave is called before a wait for memory, and
// what it returns after it. Otherwise all places could be taken by runs that
// wait for memory, and all memory by runs that wait for a place.
func InPlace(ctx context.Context, leave func() (back func())) context.Context {
	if outer, _ := ctx.Value(placeKey{}).(func() func()); outer != nil {
		inner := leave
		leave = func() func() {
			innerBack, outerBack := inner(), outer()
			return func() { outerBack(); innerBack() }
		}
	}
	return context.WithValue(ctx, placeKey{}, leave)
}

// IsLarge reports whether ctx is a step's of a run that is counted.
func IsLarge(ctx context.Context) bool {
	step, _ := ctx.Value(stepKey{}).(*Step)
	return step != nil && step.account.Large()
}

// OthersHold reports whether anybody but the run whose step has ctx has memory that may
// be given back: another run, a save, or SQLite with its copies. Sub-workflows are part
// of the run. Without a step nobody knows, and it is so.
func OthersHold(ctx context.Context) bool {
	step, _ := ctx.Value(stepKey{}).(*Step)
	if step == nil {
		return true
	}
	return step.account.othersHold() || elsewhere.copies()
}

func (account *Account) othersHold() bool {
	pool := account.pool
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.saving > 0 {
		return true
	}
	for other := range pool.large {
		if other != account && !other.empty() {
			return true
		}
	}
	return false
}

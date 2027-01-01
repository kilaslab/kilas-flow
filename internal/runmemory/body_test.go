package runmemory

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// waitFor changes how long bodies wait, for one test.
func waitFor(t *testing.T, wait, slow time.Duration) {
	t.Helper()
	before, slowBefore, patienceBefore := BodyWait, SlowBody, patience
	BodyWait, SlowBody, patience = wait, slow, 10*time.Millisecond
	t.Cleanup(func() { BodyWait, SlowBody, patience = before, slowBefore, patienceBefore })
}

// Of 160 MB, 10 are for bodies that arrive and 40 for those that are read, with
// three quarters of each for one workspace.
func TestLargeBodiesTakeTurns(t *testing.T) {
	waitFor(t, 50*time.Millisecond, time.Hour)
	for _, test := range []struct {
		name          string
		take          func(*Body, int64) error
		each, others  int64
		fit, together int
	}{
		{"arriving", func(body *Body, bytes int64) error { return body.Arrive(t.Context(), bytes) }, mb, 3 * mb, 7, 1},
		{"reading", func(body *Body, bytes int64) error { return body.Read(t.Context(), bytes) }, 5 * mb, 10 * mb, 6, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			pool := New(160*mb, false)
			var held []*Body
			for {
				body := pool.Body("one", nil)
				if err := test.take(body, test.each); err != nil {
					if !errors.Is(err, ErrBusy) {
						t.Fatalf("a body without a turn got %v", err)
					}
					break
				}
				held = append(held, body)
			}
			if len(held) != test.fit {
				t.Errorf("%d bodies of one workspace had a turn at once, want %d", len(held), test.fit)
			}
			other := pool.Body("other", nil)
			if err := test.take(other, test.others); err != nil {
				t.Errorf("a workspace had to wait for another one's bodies: %v", err)
			}
			if err := test.take(pool.Body("third", nil), test.others); !errors.Is(err, ErrBusy) {
				t.Errorf("a body past the share of all got %v", err)
			}
			// One that waits has its turn as soon as there is room.
			next, answered := pool.Body("one", nil), make(chan error, 1)
			BodyWait = 10 * time.Second
			go func() { answered <- test.take(next, test.each) }()
			held[0].Close()
			if err := <-answered; err != nil {
				t.Errorf("a body that waited got %v once there was room", err)
			}
			BodyWait = 50 * time.Millisecond
			for _, body := range append(held, other, next) {
				body.Close()
				body.Close()
			}
			// One that is larger than the share has its turn alone.
			large := pool.Body("one", nil)
			if err := test.take(large, 100*mb); err != nil {
				t.Errorf("a body larger than the share got %v", err)
			}
			if err := test.take(pool.Body("other", nil), test.each); !errors.Is(err, ErrBusy) {
				t.Errorf("a body beside it got %v", err)
			}
			large.Close()
			var tooMuch *TooMuch
			if err := test.take(pool.Body("one", nil), 161*mb); !errors.As(err, &tooMuch) {
				t.Errorf("a body larger than all there is got %v", err)
			}
			pool.idle(t)
		})
	}
}

// A few bodies are read whatever the runs hold, and others wait for the memory.
func TestBodiesHaveALittleOfTheirOwn(t *testing.T) {
	waitFor(t, 50*time.Millisecond, time.Hour)
	pool := New(160*mb, false)
	run := pool.Account()
	if err := take(t, run, 140*mb, 0); err != nil {
		t.Fatal(err)
	}
	few, more := pool.Body("one", nil), pool.Body("other", nil)
	if err := few.Read(t.Context(), 20*mb); err != nil {
		t.Errorf("beside runs that hold all, a few bodies got %v", err)
	}
	if err := more.Read(t.Context(), 10*mb); !errors.Is(err, ErrBusy) {
		t.Errorf("more of them got %v", err)
	}
	run.Close()
	if err := more.Read(t.Context(), 10*mb); err != nil {
		t.Errorf("without the runs they got %v", err)
	}
	few.Close()
	more.Close()
	pool.idle(t)
}

// Who sends slowly keeps nobody waiting, and is left alone while nobody waits.
func TestASlowBodyMakesRoom(t *testing.T) {
	waitFor(t, 10*time.Second, 200*time.Millisecond)
	pool := New(160*mb, false)
	dropped := make(chan struct{})
	slow := pool.Body("one", func() { close(dropped) })
	if err := slow.Arrive(t.Context(), 8*mb); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	select {
	case <-dropped:
		t.Fatal("a slow body was ended while nobody waited")
	default:
	}
	answered := make(chan error, 1)
	next := pool.Body("other", nil)
	go func() { answered <- next.Arrive(t.Context(), 8*mb) }()
	select {
	case <-dropped:
	case <-time.After(5 * time.Second):
		t.Fatal("a slow body kept another one waiting")
	}
	slow.Close()
	if err := <-answered; err != nil {
		t.Errorf("the one that waited got %v", err)
	}
	next.Close()
	pool.idle(t)
}

// A workspace that waits for its own part to come free holds up no other one.
func TestAWorkspaceOverItsPartHoldsUpNobody(t *testing.T) {
	waitFor(t, 10*time.Second, time.Hour)
	pool := New(160*mb, false)
	first := pool.Body("one", nil)
	if err := first.Read(t.Context(), 28*mb); err != nil {
		t.Fatal(err)
	}
	// It is over its own part, and over all of the line's.
	second, answered := pool.Body("one", nil), make(chan error, 1)
	go func() { answered <- second.Read(t.Context(), 15*mb) }()
	for waiting := 0; waiting == 0; time.Sleep(time.Millisecond) {
		pool.mu.Lock()
		waiting = len(pool.bodies.waiting)
		pool.mu.Unlock()
	}
	other, began := pool.Body("other", nil), time.Now()
	if err := other.Read(t.Context(), 10*mb); err != nil || time.Since(began) > time.Second {
		t.Errorf("another workspace waited %s and got %v", time.Since(began), err)
	}
	first.Close()
	if err := <-answered; err != nil {
		t.Errorf("the one that waited got %v", err)
	}
	other.Close()
	second.Close()
	pool.idle(t)
}

// Of a workspace's bodies, smaller ones go ahead of one that waits, but never have
// more than a quarter of its part together: with a smaller one always at hand, the
// older one would never find room. Another workspace waits for none of them.
func TestSmallerBodiesLeaveRoomForOlderOnes(t *testing.T) {
	waitFor(t, 10*time.Second, time.Hour)
	for name, test := range map[string]struct {
		take func(*Body, int64) error
		unit int64
	}{
		"arriving": {func(body *Body, bytes int64) error { return body.Arrive(t.Context(), bytes) }, mb / 4},
		"reading":  {func(body *Body, bytes int64) error { return body.Read(t.Context(), bytes) }, mb},
	} {
		t.Run(name, func(t *testing.T) {
			// The workspace may hold 30 units.
			pool := New(160*mb, false)
			waiting := func() int {
				pool.mu.Lock()
				defer pool.mu.Unlock()
				return len(pool.bodies.waiting)
			}
			send := func(tenant string, units int64) (*Body, chan error) {
				before, body, answered := waiting(), pool.Body(tenant, nil), make(chan error, 1)
				go func() { answered <- test.take(body, units*test.unit) }()
				for waiting() == before && len(answered) == 0 {
					time.Sleep(time.Millisecond)
				}
				return body, answered
			}
			had := func(what string, answered chan error) {
				t.Helper()
				select {
				case err := <-answered:
					if err != nil {
						t.Errorf("%s got %v", what, err)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("%s had no turn", what)
				}
			}
			first, answered := send("one", 20)
			had("the first body", answered)
			older, olderAnswered := send("one", 12)
			large, largeAnswered := send("one", 10)
			small, answered := send("one", 5)
			had("a small body", answered)
			next, nextAnswered := send("one", 5)
			other, answered := send("other", 10)
			had("another workspace's body", answered)
			if len(olderAnswered) > 0 || len(largeAnswered) > 0 || len(nextAnswered) > 0 {
				t.Errorf("turns: the older body %t, one a little smaller %t, a second small one %t, want none",
					len(olderAnswered) > 0, len(largeAnswered) > 0, len(nextAnswered) > 0)
			}
			small.Close()
			had("the next small body", nextAnswered)
			first.Close()
			had("the older body", olderAnswered)
			had("the one a little smaller", largeAnswered)
			for _, body := range []*Body{older, large, next, other} {
				body.Close()
			}
			for at := range places {
				if len(pool.bodies.tenants[at]) > 0 || len(pool.bodies.ahead[at]) > 0 {
					t.Errorf("left behind: %v, of which went ahead %v", pool.bodies.tenants[at], pool.bodies.ahead[at])
				}
			}
			pool.idle(t)
		})
	}
}

// What a body holds is the run's once that has started, which is not asked again
// for as much. It starts when there is room for its steps too.
func TestARunHasWhatItsBodyHad(t *testing.T) {
	pool := New(160*mb, false)
	start := func(bytes int64) (*Body, *Account, bool) {
		body := pool.Body("one", nil)
		if err := body.Read(t.Context(), bytes+5*mb); err != nil {
			t.Fatal(err)
		}
		body.Keep(bytes)
		account, came, handed := body.Run()
		if handed && came != bytes {
			t.Errorf("a run came with %d bytes, want %d", came, bytes)
		}
		return body, account, handed
	}
	body, first, handed := start(15 * mb)
	if !handed || pool.Taken() != 15*mb {
		t.Fatalf("the run was handed its body: %v, and the pool has %d MB", handed, pool.Taken()>>20)
	}
	body.Close()
	if pool.Taken() != 15*mb || first.Large() {
		t.Errorf("after the request the run has %d MB, and is large: %v", pool.Taken()>>20, first.Large())
	}
	if first.Would(mb/2) || !first.Would(2*mb) {
		t.Error("what the run came with counts as what it made of it")
	}
	// Each may take six times what it came with: 90 MB and 60, but not 90 twice.
	second, _, handed := start(15 * mb)
	if handed {
		t.Error("a run started without room for its steps")
	}
	if pool.Taken() != 30*mb {
		t.Errorf("a body that no run took holds %d MB beside the run", (pool.Taken()-15*mb)>>20)
	}
	second.Close()
	third, small, handed := start(mb / 2)
	if !handed || small.Large() {
		t.Error("a small run was not handed its body")
	}
	third.Close()

	// One from the queue goes back there, until there is room.
	queued, room := pool.Account(), make(chan struct{}, 1)
	if err := queued.Start(15 * mb); !errors.Is(err, ErrBusy) {
		t.Errorf("a second run started with much: %v", err)
	}
	pool.WhenRoom("queued", StartNeeds*15*mb, time.Now(), func() { room <- struct{}{} })
	select {
	case <-room:
		t.Error("there was no room yet")
	case <-time.After(20 * time.Millisecond):
	}
	first.Close()
	<-room
	if err := queued.Start(15 * mb); err != nil {
		t.Errorf("the run after it got %v", err)
	}
	var tooMuch *TooMuch
	if err := pool.Account().Start(155 * mb); !errors.As(err, &tooMuch) {
		t.Errorf("a run there is never room for got %v", err)
	}
	queued.Close()
	small.Close()
	pool.idle(t)
}

// Bodies are no reason for runs that wait for each other to wait any longer: one
// that arrives, one that is read, or an upload that is held.
func TestRunsThatWaitForEachOtherDoNotWaitForBodies(t *testing.T) {
	for name, hold := range map[string]func(*Body) error{
		"arrives": func(body *Body) error { return body.Arrive(t.Context(), 2*mb) },
		"is read": func(body *Body) error { return body.Read(t.Context(), 2*mb) },
		"is held": func(body *Body) error { body.Hold(2 * mb); return nil },
	} {
		t.Run(name, func(t *testing.T) { runsBesideABody(t, hold) })
	}
}

func runsBesideABody(t *testing.T, hold func(*Body) error) {
	pool := New(160*mb, false)
	body := pool.Body("one", nil)
	if err := hold(body); err != nil {
		t.Fatal(err)
	}
	one, other := pool.Account(), pool.Account()
	for _, run := range []*Account{one, other} {
		if err := take(t, run, 60*mb, 0); err != nil {
			t.Fatal(err)
		}
	}
	answers := make(chan error, 2)
	for _, run := range []*Account{one, other} {
		go func() {
			err := run.Take(t.Context(), Ask{Data: 60 * mb})
			if err != nil {
				run.Close()
			}
			answers <- err
		}()
	}
	refused := 0
	for range 2 {
		select {
		case err := <-answers:
			if errors.Is(err, ErrBusy) {
				refused++
			}
		case <-time.After(10 * time.Second):
			t.Fatal("two runs wait for each other")
		}
	}
	if refused != 1 {
		t.Errorf("%d of two runs were refused, want one", refused)
	}
	one.Close()
	other.Close()
	body.Close()
	pool.idle(t)
}

// However requests and runs come together, all of them end, and nothing is left.
func TestEveryBodyEnds(t *testing.T) {
	waitFor(t, 300*time.Millisecond, 100*time.Millisecond)
	for seed := range uint64(20) {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			pool := New(64*mb, seed%2 == 0)
			var all sync.WaitGroup
			var ran, turnedAway atomic.Int64
			for worker := range uint64(40) {
				all.Go(func() {
					random := rand.New(rand.NewPCG(seed, worker))
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					defer cancel()
					for range 10 {
						if oneRequest(ctx, random, pool) {
							ran.Add(1)
						} else {
							turnedAway.Add(1)
						}
					}
				})
			}
			done := make(chan struct{})
			go func() { all.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(time.Minute):
				t.Fatalf("seed %d: requests are still waiting", seed)
			}
			pool.idle(t)
			pool.mu.Lock()
			defer pool.mu.Unlock()
			if pool.bodies.held != [places]int64{} || len(pool.bodies.waiting)+len(pool.bodies.here) != 0 ||
				len(pool.bodies.tenants[arriving])+len(pool.bodies.tenants[reading]) != 0 {
				t.Errorf("seed %d: left over: %+v", seed, pool.bodies)
			}
			if ran.Load() == 0 {
				t.Errorf("seed %d: no request got a run, %d were turned away", seed, turnedAway.Load())
			}
		})
	}
}

// oneRequest sends a body of a random size, and has a run of it take more. It
// reports whether there was one.
func oneRequest(ctx context.Context, random *rand.Rand, pool *Pool) bool {
	work := func() { time.Sleep(time.Duration(random.IntN(3000)) * time.Microsecond) }
	dropped := make(chan struct{})
	body := pool.Body([]string{"one", "other", "third"}[random.IntN(3)], func() { close(dropped) })
	defer body.Close()
	size := int64(random.IntN(2*mb) + 1)
	if body.Arrive(ctx, size) != nil {
		return false
	}
	work()
	select {
	case <-dropped:
		return false
	default:
	}
	made := size * int64(1+random.IntN(8))
	if body.Read(ctx, 4*size+made) != nil {
		return false
	}
	work()
	body.Keep(2*size + made)
	account, _, handed := body.Run()
	if !handed {
		// As a worker does with a run from the queue.
		body.Close()
		account = pool.Account()
		for errors.Is(account.Start(made), ErrBusy) {
			room := make(chan struct{})
			pool.WhenRoom(strconv.FormatUint(random.Uint64(), 36), StartNeeds*made, time.Now(), func() { close(room) })
			select {
			case <-room:
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	defer account.Close()
	for range random.IntN(4) {
		if account.Take(ctx, Ask{Data: int64(random.IntN(8 * mb)), Save: int64(random.IntN(4 * mb))}) != nil {
			return true
		}
		work()
		account.Save(int64(random.IntN(4 * mb)))()
	}
	return true
}

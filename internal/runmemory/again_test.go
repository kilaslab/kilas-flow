package runmemory

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// Six runs hold a little, and none of them can go on before others end. What the last
// of them gives back when it is refused is for the others: a new run gets nothing of
// it, although it fits, or it would be the next that is refused.
func TestWhatARefusedRunGivesBackIsForThoseWhoWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(128*mb, false)
		var runs []*Account
		for range 6 {
			run := pool.Account()
			if err := take(t, run, 11*mb, 35*mb); err != nil {
				t.Fatal(err)
			}
			runs = append(runs, run)
		}
		asked := make(chan error, len(runs))
		for _, run := range runs {
			go func() { asked <- run.Need(t.Context(), Ask{Save: 70 * mb}) }()
			synctest.Wait()
		}
		if err := <-asked; !errors.Is(err, ErrBusy) {
			t.Fatalf("all wait for each other: error = %v, want the last refused", err)
		}
		if missed := runs[5].Missed(); missed != 81*mb {
			t.Errorf("it needs %d MB to go through, want what it holds and what it takes to save it, 81", missed/mb)
		}
		newcomer, small := pool.Account(), pool.Account()
		if err := newcomer.TryTake(Ask{Data: 11 * mb, Save: 35 * mb}); !errors.Is(err, ErrBusy) {
			t.Errorf("a new run took what the others wait for: %v", err)
		}
		if err := small.TryTake(Ask{Data: mb / 2}); err != nil {
			t.Errorf("a small run had to wait: %v", err)
		}
		came := make(chan error, 1)
		go func() { came <- take(t, newcomer, 11*mb, 35*mb) }()
		synctest.Wait()
		// The refused run is over, and one of the others can go on.
		runs[5].Close()
		synctest.Wait()
		for range 5 {
			select {
			case err := <-asked:
				if err != nil {
					t.Fatalf("another run was refused: %v", err)
				}
			default:
				t.Fatal("nobody went on")
			}
		}
		for _, run := range runs[:5] {
			run.Close()
		}
		if err := <-came; err != nil {
			t.Errorf("the new run, once the others are over: %v", err)
		}
		newcomer.Close()
		small.Close()
		pool.idle(t)
	})
}

// A run that starts again loses nothing by being refused. So it goes before one that
// came later and would be lost.
func TestARunThatStartsAgainIsRefusedFirst(t *testing.T) {
	for name, test := range map[string]struct {
		again [3]bool
		want  int
	}{
		"none starts again": {want: 2},
		"the first does":    {again: [3]bool{true, false, false}, want: 0},
		"two do":            {again: [3]bool{true, true, false}, want: 1},
		"all do":            {again: [3]bool{true, true, true}, want: 2},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pool := New(100*mb, true)
				var runs []*Account
				var asked []chan error
				for index := range 3 {
					run := pool.Account()
					run.Again(func() bool { return test.again[index] })
					if err := take(t, run, 25*mb, 10*mb); err != nil {
						t.Fatal(err)
					}
					runs, asked = append(runs, run), append(asked, make(chan error, 1))
				}
				for index, run := range runs {
					go func() { asked[index] <- run.Need(t.Context(), Ask{Data: 40 * mb, Save: 10 * mb}) }()
					synctest.Wait()
				}
				for index := range runs {
					select {
					case err := <-asked[index]:
						if index != test.want || !errors.Is(err, ErrBusy) {
							t.Errorf("run %d got %v, want run %d refused", index, err, test.want)
						}
					default:
						if index == test.want {
							t.Errorf("run %d still waits", index)
						}
					}
				}
				for _, run := range runs {
					run.Close()
				}
				synctest.Wait()
				pool.idle(t)
			})
		})
	}
}

// A new run that waits already gets nothing in the moment between the refusal and the
// end of the refused run.
func TestANewRunIsNotFasterThanTheEndOfTheRefused(t *testing.T) {
	pool := New(128*mb, false)
	asks := func(run *Account, ask Ask) *waiter {
		waiting := &waiter{account: run, ask: ask, answer: make(chan error, 1)}
		pool.asking = append(pool.asking, waiting)
		run.wait(1)
		return waiting
	}
	pool.mu.Lock()
	var last *waiter
	var runs []*Account
	newcomer := asks(pool.Account(), Ask{Data: 11 * mb, Save: 35 * mb, needed: true})
	for range 6 {
		run := pool.Account()
		run.set(11*mb, 35*mb)
		runs = append(runs, run)
		last = asks(run, Ask{Save: 70 * mb, needed: true})
	}
	pool.settle()
	pool.settle()
	pool.mu.Unlock()
	select {
	case err := <-last.answer:
		if !errors.Is(err, ErrBusy) {
			t.Errorf("the last got %v", err)
		}
	default:
		t.Error("nobody was refused")
	}
	select {
	case err := <-newcomer.answer:
		t.Errorf("the new run was given what the others wait for: %v", err)
	default:
	}
	for _, run := range append(runs, newcomer.account) {
		run.Close()
	}
	pool.idle(t)
}

// However the wait of those who hold data ends, a new run gets its turn.
func TestANewRunWaitsNoLongerThanTheOthers(t *testing.T) {
	for name, end := range map[string]func(cancel func(), waiting *Account){
		"it is cancelled":       func(cancel func(), _ *Account) { cancel() },
		"its run ends":          func(_ func(), waiting *Account) { waiting.Close() },
		"it waited long enough": func(func(), *Account) { time.Sleep(longestWait) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pool := New(100*mb, true)
				// The error workflow of a run that was refused still works, so that the
				// one that waits is not refused at once.
				over, waiting, newcomer := pool.Account(), pool.Account(), pool.Account()
				if err := errors.Join(take(t, over, 40*mb, 0), take(t, waiting, 20*mb, 0)); err != nil {
					t.Fatal(err)
				}
				if err := over.Need(cancelledFor(ErrBusy), Ask{Data: 50 * mb}); !errors.Is(err, ErrBusy) {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				waited, came := make(chan error, 1), make(chan error, 1)
				go func() { waited <- waiting.Take(ctx, Ask{Data: 60 * mb}) }()
				synctest.Wait()
				time.Sleep(time.Second)
				go func() { came <- take(t, newcomer, 10*mb, 0) }()
				synctest.Wait()
				select {
				case err := <-came:
					t.Fatalf("the new run did not wait: %v", err)
				default:
				}
				end(cancel, waiting)
				synctest.Wait()
				select {
				case err := <-came:
					if err != nil {
						t.Errorf("the new run got %v", err)
					}
				default:
					t.Error("the new run still waits")
				}
				over.Close()
				newcomer.Close()
				<-waited
				waiting.Close()
				pool.idle(t)
			})
		})
	}
}

func cancelledFor(cause error) context.Context {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	return ctx
}

// Many runs of which few fit, each turned away as often as it takes: all of them end,
// and nearly none begins more than twice. The queue is as the engine has it.
func TestRunsThatStartAgainAllEnd(t *testing.T) {
	for _, steps := range []int{1, 3} {
		synctest.Test(t, func(t *testing.T) {
			const runs, places = 60, 8
			pool := New(128*mb, false)
			free, ended, again := make(chan struct{}, places), make(chan struct{}), make(chan struct{}, 1000*runs)
			for range places {
				free <- struct{}{}
			}
			play := func(run *Account) error {
				defer run.Close()
				for step := range steps {
					time.Sleep(100 * time.Millisecond)
					if err := run.Need(t.Context(), Ask{Data: 11 * mb, Save: 35 * mb}); err != nil {
						return err
					}
					time.Sleep(50 * time.Millisecond)
					if err := run.Need(t.Context(), Ask{Save: min(int64(step+2)*35*mb, 70*mb)}); err != nil {
						return err
					}
				}
				time.Sleep(200 * time.Millisecond)
				return nil
			}
			began := time.Now()
			for number := range runs {
				go func() {
					id := string(rune('A' + number))
					<-free
					first, need := time.Time{}, int64(0)
					for {
						run := pool.Account()
						run.Run(id)
						if need > 0 && run.GoOn(Ask{}, need) != nil {
							run.Close()
							free <- struct{}{}
							room := make(chan struct{})
							pool.WhenRoom(id, need, first, func() { close(room) })
							<-room
							<-free
							continue
						}
						if play(run) == nil {
							break
						}
						again <- struct{}{}
						if first.IsZero() {
							first = time.Now()
						}
						need = max(need, run.Missed())
						if time.Since(began) > 10*time.Minute {
							break
						}
					}
					free <- struct{}{}
					ended <- struct{}{}
				}()
			}
			for range runs {
				<-ended
			}
			t.Logf("%d steps: %d runs took %s and began again %d times", steps, runs, time.Since(began), len(again))
			if took := time.Since(began); took > 5*time.Minute || len(again) > 2*runs {
				t.Errorf("%d steps: %d runs took %s and began again %d times", steps, runs, took, len(again))
			}
			pool.idle(t)
		})
	}
}

// A run that is refused before it said what it takes to save what it holds needs that
// all the same: let in for what it holds alone, ten would begin where three have room.
func TestARefusedRunNeedsRoomToSaveWhatItHolds(t *testing.T) {
	for name, test := range map[string]struct{ holds, said, want int64 }{
		"it did not say":       {10 * mb, 0, 40 * mb},
		"it said more":         {10 * mb, 60 * mb, 70 * mb},
		"half is enough":       {30 * mb, 0, 64 * mb},
		"it holds more itself": {90 * mb, 0, 98 * mb},
	} {
		t.Run(name, func(t *testing.T) {
			pool := New(128*mb, false)
			run, other := pool.Account(), pool.Account()
			defer run.Close()
			defer other.Close()
			if err := take(t, run, test.holds, 0); err != nil {
				t.Fatal(err)
			}
			if err := take(t, other, 128*mb-test.holds-pool.batch(), 0); err != nil {
				t.Fatal(err)
			}
			now, cancel := context.WithTimeout(t.Context(), 0)
			defer cancel()
			if err := run.Need(now, Ask{Data: 1, Save: test.said}); !errors.Is(err, ErrBusy) {
				t.Fatalf("error = %v, want it refused", err)
			}
			if missed := run.Missed() / mb; missed != test.want/mb {
				t.Errorf("it needs %d MB to go through, want %d", missed, test.want/mb)
			}
		})
	}
}

package runmemory

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const mb = 1 << 20

// idle checks that nothing is held, saved or waited for.
func (pool *Pool) idle(t *testing.T) {
	t.Helper()
	if pool.data != 0 || pool.saving != 0 || len(pool.large) != 0 || len(pool.asking) != 0 || len(pool.savers) != 0 {
		t.Errorf("left behind: data %d, saving %d, large runs %d, waiting %d and %d", pool.data, pool.saving, len(pool.large), len(pool.asking), len(pool.savers))
	}
}

// take asks for data with t's context.
func take(t *testing.T, account *Account, data, save int64) error {
	t.Helper()
	return account.Take(t.Context(), Ask{Data: data, Save: save})
}

func TestARunMayTakeWhatThereIsAndNoMore(t *testing.T) {
	pool := New(100*mb, false)
	run := pool.Account()
	if err := take(t, run, 60*mb, 40*mb); err != nil {
		t.Fatalf("all there is: error = %v", err)
	}
	run.Save(40 * mb)()
	var tooMuch *TooMuch
	if err := take(t, run, 10*mb, 0); !errors.As(err, &tooMuch) || tooMuch.Need != 110*mb || tooMuch.Limit != 100*mb {
		t.Fatalf("more than there is: error = %v, want it refused with 110 of 100 MB", err)
	}
	if text := tooMuch.Error(); !strings.Contains(text, "110 MB") || !strings.Contains(text, "100 MB") || !strings.Contains(text, Setting) {
		t.Errorf("the message = %q", text)
	}
	// What it lets go of makes room for what it takes.
	if err := run.Take(t.Context(), Ask{Data: 60 * mb, Back: 60 * mb}); err != nil || run.Data() != 60*mb {
		t.Errorf("one for the other: error = %v, holds %d", err, run.Data())
	}
	run.Close()
	pool.idle(t)
}

func TestSmallRunsNeitherAskNorWait(t *testing.T) {
	pool := New(100*mb, false)
	large := pool.Account()
	if err := take(t, large, 90*mb, 0); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for range 100 {
		small := pool.Account()
		if err := small.Take(cancelled, Ask{Data: mb}); err != nil || small.Large() {
			t.Fatalf("a small run: error = %v, large = %v", err, small.Large())
		}
	}
	large.Close()
	pool.idle(t)
	var none *Account
	if err := none.Take(cancelled, Ask{Data: 1000 * mb}); err != nil || none.Large() {
		t.Errorf("without a pool: error = %v, large = %v", err, none.Large())
	}
	none.Give(1)
	none.Hold(1)
	none.Save(1)()
	none.Close()
}

func TestALargeRunWaitsForTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, false)
		first, second, third := pool.Account(), pool.Account(), pool.Account()
		if err := take(t, first, 40*mb, 40*mb); err != nil {
			t.Fatal(err)
		}
		took := make(chan error, 1)
		go func() { took <- take(t, second, 50*mb, 0) }()
		synctest.Wait()
		select {
		case err := <-took:
			t.Fatalf("the second run went on beside the first: %v", err)
		default:
		}
		// A waiting run can be cancelled, and leaves nothing behind. One whose
		// step has no more time is told what it waited for.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := third.Take(ctx, Ask{Data: 90 * mb}); !errors.Is(err, ErrBusy) {
			t.Fatalf("a wait beyond the time of the step: error = %v", err)
		}
		gone, leave := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, leave)
		if err := third.Take(gone, Ask{Data: 90 * mb}); !errors.Is(err, context.Canceled) {
			t.Fatalf("a cancelled wait: error = %v", err)
		}
		first.Close()
		if err := <-took; err != nil {
			t.Fatalf("the second run was not let on: %v", err)
		}
		// Nor does it wait for ever for one that never ends.
		began := time.Now()
		if err := take(t, third, 90*mb, 0); !errors.Is(err, ErrBusy) || time.Since(began) != longestWait {
			t.Fatalf("beside one that never ends: error = %v after %s", err, time.Since(began))
		}
		second.Close()
		pool.idle(t)
	})
}

// A run that goes on was let in before, so it is not told that it is too large. It
// goes on once it is alone, and until then somebody is told when to look again.
func TestARunThatGoesOnIsNeverTooMuch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, false)
		first, second, body := pool.Account(), pool.Account(), pool.Body("a", nil)
		if err := take(t, first, 40*mb, 0); err != nil {
			t.Fatal(err)
		}
		if err := body.Read(t.Context(), 12*mb); err != nil {
			t.Fatal(err)
		}
		if err := second.GoOn(Ask{Data: 150 * mb}, 160*mb); !errors.Is(err, ErrBusy) || second.Data() != 0 {
			t.Fatalf("beside another it was given %d MB, %v", second.Data()>>20, err)
		}
		room := make(chan struct{}, 2)
		pool.WhenRoom("goes on", 160*mb, time.Now(), func() { room <- struct{}{} })
		synctest.Wait()
		if len(room) != 0 {
			t.Fatal("there is no room yet")
		}
		first.Close()
		synctest.Wait()
		if len(room) != 1 {
			t.Fatalf("it was told %d times that there is room, want once", len(room))
		}
		if err := second.GoOn(Ask{Data: 150 * mb}, 160*mb); err != nil || second.Data() != 150*mb {
			t.Fatalf("alone it was given %d MB, %v", second.Data()>>20, err)
		}
		if err := second.GoOn(Ask{Data: 20 * mb, Back: 150 * mb}, 60*mb); err != nil || second.Data() != 20*mb {
			t.Fatalf("for less it has %d MB, %v", second.Data()>>20, err)
		}
		// What it is expected to take is kept for it.
		if err := first.Start(5 * mb); !errors.Is(err, ErrBusy) {
			t.Fatalf("a run that takes 30 MB beside 60 and a body got %v", err)
		}
		second.Close()
		body.Close()
		pool.idle(t)
	})
}

// Runs that each wait for what the others hold would wait for good.
func TestRunsDoNotWaitForEachOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, false)
		first, second, newcomer := pool.Account(), pool.Account(), pool.Account()
		if err := errors.Join(take(t, first, 40*mb, 0), take(t, second, 40*mb, 0)); err != nil {
			t.Fatal(err)
		}
		took, came := make(chan error, 1), make(chan error, 1)
		go func() { took <- take(t, first, 20*mb, 0) }()
		synctest.Wait()
		go func() { came <- take(t, newcomer, 60*mb, 0) }()
		synctest.Wait()
		began := time.Now()
		if err := take(t, second, 20*mb, 0); !errors.Is(err, ErrBusy) || time.Since(began) != 0 {
			t.Fatalf("error = %v after %s, want ErrBusy at once", err, time.Since(began))
		}
		// Which fails that run, and lets the others on. One that holds nothing
		// is not refused: that would help nobody.
		second.Close()
		if err := <-took; err != nil {
			t.Fatalf("the first run was not let on: %v", err)
		}
		first.Close()
		if err := <-came; err != nil {
			t.Fatalf("the newcomer was refused: %v", err)
		}
		newcomer.Close()
	})
}

// One run ends, and what it held is enough for one of two that wait. The other
// waits on, and neither is refused.
func TestWhoIsGivenMemoryDoesNotWaitAnyMore(t *testing.T) {
	for range 300 {
		synctest.Test(t, func(t *testing.T) {
			pool := New(100*mb, true)
			ending, large, larger := pool.Account(), pool.Account(), pool.Account()
			if err := errors.Join(take(t, ending, 40*mb, 0), take(t, large, 20*mb, 0), take(t, larger, 20*mb, 0)); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 2)
			for run, more := range map[*Account]int64{larger: 70 * mb, large: 30 * mb} {
				go func() {
					err := take(t, run, more, 0)
					time.Sleep(time.Millisecond)
					run.Close()
					done <- err
				}()
			}
			synctest.Wait()
			ending.Close()
			if err := errors.Join(<-done, <-done); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Data is only given while the largest save that is still to come fits, so that
// a save waits for no more than other saves.
func TestThereIsAlwaysRoomToSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, false)
		saver, other := pool.Account(), pool.Account()
		if err := take(t, saver, 20*mb, 60*mb); err != nil {
			t.Fatal(err)
		}
		if err := other.TryTake(Ask{Data: 21 * mb}); !errors.Is(err, ErrBusy) {
			t.Fatalf("data where a save has to fit: error = %v, want ErrBusy", err)
		}
		if err := other.TryTake(Ask{Data: 20 * mb}); err != nil {
			t.Fatalf("data beside it: error = %v", err)
		}
		began := time.Now()
		first := saver.Save(60 * mb)
		go func() {
			time.Sleep(time.Second)
			first()
		}()
		other.Save(10 * mb)()
		if waited := time.Since(began); waited != time.Second {
			t.Errorf("the second save waited %s, want until the first was over", waited)
		}
		// One that nobody foresaw goes ahead, a little later.
		began = time.Now()
		other.Save(70 * mb)()
		if waited := time.Since(began); waited != saveWait {
			t.Errorf("a save that does not fit waited %s, want %s", waited, saveWait)
		}
		saver.Close()
		other.Close()
		pool.idle(t)
	})
}

// A save that finds no room, because of data that was there without being asked
// for, has nothing to wait for when all the others wait.
func TestASaveDoesNotWaitForRunsThatWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, true)
		saver, other := pool.Account(), pool.Account()
		if err := errors.Join(take(t, saver, 30*mb, 20*mb), take(t, other, 40*mb, 0)); err != nil {
			t.Fatal(err)
		}
		saver.Hold(20 * mb)
		waited := make(chan error)
		go func() { waited <- other.Take(t.Context(), Ask{Data: 20 * mb}) }()
		synctest.Wait()
		began := time.Now()
		done := saver.Save(20 * mb)
		if took := time.Since(began); took != 0 {
			t.Errorf("it waited %s, though nobody would have given anything back", took)
		}
		done()
		saver.Close()
		if err := <-waited; err != nil {
			t.Error(err)
		}
		other.Close()
		pool.idle(t)
	})
}

// player does what a run of the engine does with its account, in a random order.
type player struct {
	*testing.T
	*rand.Rand
	run *Account
	// rows are saved by a goroutine of their own while the run goes on, as the
	// trace writer does.
	rows chan int64
	// careless runs save what they did not foresee, and hold what they did not
	// ask for.
	careless bool
	// places are for the scripts of all runs, fewer than there are runs.
	places chan struct{}
	// most is the size of its largest output.
	most    int64
	refused *atomic.Int64
	// letIn is how many runs were let in for much. The little that they hold beside
	// it is counted too, though they do not ask for it.
	letIn *atomic.Int64
}

func (player player) work() { time.Sleep(time.Duration(player.IntN(1000)) * time.Millisecond) }

// step is one node: it gathers, perhaps in several places at once, and puts out.
func (player player) step(ctx context.Context) error {
	ctx, step := Begin(ctx, player.run)
	defer step.End()
	places := player.IntN(4)
	gathered := make(chan error, places)
	for range places {
		size, pause := player.Int64N(player.most/4), time.Duration(player.IntN(300))*time.Millisecond
		go func() {
			var err error
			for range 3 {
				if err = Gather(ctx, size/3); err != nil {
					break
				}
				time.Sleep(pause)
			}
			gathered <- err
		}()
	}
	var refused error
	for range places {
		refused = errors.Join(refused, <-gathered)
	}
	if refused != nil {
		return refused
	}
	player.work()
	if player.IntN(3) == 0 {
		if err := player.script(ctx); err != nil {
			return err
		}
	}
	data := player.Int64N(player.most)
	if player.IntN(3) > 0 {
		data /= 20
	}
	saving := player.run.Saving(data/2, data)
	if player.careless && player.IntN(4) == 0 {
		player.run.Hold(data)
		player.rows <- saving
		return nil
	}
	if err := player.run.Take(ctx, Ask{Data: data, Back: step.Handed(), Save: saving}); err != nil {
		return err
	}
	player.rows <- saving
	return nil
}

// script is a step's script. It is handed the input, sometimes asks for more of
// it, and answers with something that is read.
func (player player) script(ctx context.Context) error {
	back, err := Borrow(ctx, player.Int64N(6*player.most))
	if err != nil {
		return err
	}
	defer back()
	player.places <- struct{}{}
	defer func() { <-player.places }()
	ctx = InPlace(ctx, func() func() {
		<-player.places
		return func() { player.places <- struct{}{} }
	})
	player.work()
	if player.IntN(3) == 0 {
		if _, err := Borrow(ctx, player.Int64N(3*player.most)); err != nil {
			return err
		}
		player.work()
	}
	if player.IntN(3) == 0 {
		// It downloads something.
		if err := Gather(ctx, player.Int64N(player.most/2)); err != nil {
			return err
		}
		player.work()
	}
	if player.careless {
		defer Holds(ctx, player.Int64N(player.most/2))()
	}
	back()
	return Gather(ctx, player.Int64N(player.most/2))
}

// getIn is the start of a run that was turned away before: it begins once there is
// room for what it needs, which is made for it after a while, as the engine does.
func (player player) getIn() {
	pool, most, began := player.run.pool, player.Int64N(player.run.pool.limit), time.Now()
	id := began.String() + strconv.Itoa(player.Int())
	player.run.Run(id)
	player.letIn.Add(1)
	for player.run.GoOn(Ask{}, most) != nil {
		time.Sleep(50 * time.Millisecond)
		pool.mu.Lock()
		others := pool.madeFor != ""
		pool.mu.Unlock()
		if !others && time.Since(began) > 30*time.Second {
			pool.MakeRoom(id, most)
			defer pool.MakeRoom("", 0)
		}
	}
}

func (player player) play(ctx context.Context) {
	defer player.run.Close()
	if player.IntN(4) == 0 {
		player.getIn()
	}
	written := make(chan struct{})
	go func() {
		defer close(written)
		for size := range player.rows {
			done := player.run.Save(size)
			time.Sleep(time.Duration(size/mb+1) * time.Millisecond)
			done()
		}
	}()
	var err error
	for range 1 + player.IntN(8) {
		if err = player.step(ctx); err != nil && player.IntN(3) > 0 {
			break
		}
	}
	if err != nil {
		player.refused.Add(1)
		// The row of the step that failed, with its input if there is room.
		if saving := player.run.Saving(player.Int64N(player.most), 0); player.run.Take(ctx, Ask{Save: saving}) == nil {
			player.rows <- saving
		}
	} else if text := player.Int64N(player.most); player.IntN(2) == 0 && player.run.Take(ctx, Ask{Data: text, Save: 2 * text}) == nil {
		// It pauses, once its rows are saved.
		defer func() {
			done := player.run.Save(2 * text)
			player.work()
			done()
		}()
	}
	close(player.rows)
	<-written
}

// Whatever runs do at once, each of them ends, and none has to wait until a
// limit on waiting ends it.
func TestEveryWaitEnds(t *testing.T) {
	const never = 3 * time.Hour
	for _, test := range []struct {
		name     string
		careless bool
		saveWait time.Duration
	}{
		{"as the engine asks", false, never},
		{"with saves nobody foresaw", true, saveWait},
	} {
		t.Run(test.name, func(t *testing.T) {
			defer func(longest, save time.Duration) { longestWait, saveWait = longest, save }(longestWait, saveWait)
			longestWait, saveWait = never, test.saveWait
			seeds := 400
			if testing.Short() {
				seeds = 50
			}
			ran, refused := 0, atomic.Int64{}
			for seed := range seeds {
				synctest.Test(t, func(t *testing.T) {
					random := rand.New(rand.NewPCG(uint64(seed), 2))
					pool := New(64*mb, seed%2 == 0)
					began, letIn := time.Now(), atomic.Int64{}
					var runs sync.WaitGroup
					if testing.Verbose() {
						t.Logf("seed %d", seed)
					}
					over, places := make(chan struct{}), make(chan struct{}, 1+random.IntN(3))
					var readers sync.WaitGroup
					for range random.IntN(6) {
						reads := rand.New(rand.NewPCG(random.Uint64(), 5))
						readers.Go(func() { readOn(reads, pool, over) })
					}
					for range 1 + random.IntN(12) {
						ran++
						run := pool.Account()
						ctx := With(t.Context(), run)
						if random.IntN(6) == 0 {
							var cancel func()
							ctx, cancel = context.WithTimeout(ctx, time.Duration(random.IntN(3000))*time.Millisecond)
							defer cancel()
						}
						one := player{T: t, Rand: rand.New(rand.NewPCG(random.Uint64(), 3)), run: run, rows: make(chan int64, 100),
							careless: test.careless, places: places, most: []int64{3 * mb, 12 * mb, 40 * mb}[random.IntN(3)], refused: &refused, letIn: &letIn}
						start := time.Duration(random.IntN(2000)) * time.Millisecond
						runs.Go(func() {
							time.Sleep(start)
							one.play(ctx)
						})
					}
					if !test.careless {
						stop, stopped := make(chan struct{}), make(chan struct{})
						defer func() {
							close(stop)
							<-stopped
						}()
						go func() {
							defer close(stopped)
							for {
								select {
								case <-stop:
									return
								default:
								}
								if taken := pool.Taken(); taken > pool.limit+letIn.Load()*small {
									t.Errorf("seed %d: %d MB are taken of 64", seed, taken/mb)
									return
								}
								time.Sleep(20 * time.Millisecond)
							}
						}()
					}
					runs.Wait()
					close(over)
					readers.Wait()
					if took := time.Since(began); took > time.Hour {
						t.Errorf("seed %d: the runs took %s: somebody waited for a limit", seed, took)
					}
					pool.idle(t)
				})
			}
			t.Logf("%d runs, %d refused", ran, refused.Load())
			if refused.Load() == 0 || refused.Load() > int64(ran)*2/3 {
				t.Errorf("%d of %d runs were refused: the runs of this test say nothing", refused.Load(), ran)
			}
		})
	}
}

func TestATextIsCountedOnce(t *testing.T) {
	text := strings.Repeat("x", mb)
	item := func(more string) workflow.NodeOutput {
		return workflow.NodeOutput{{{JSON: map[string]any{"text": text, "more": more}}}}
	}
	var data Data
	if fresh, _ := data.Add(item("a")); fresh < mb || fresh > mb+1000 {
		t.Errorf("the first step's data = %d bytes, want the text's", fresh)
	}
	if fresh, whole := data.Add(item("b")); fresh > 1000 || whole < mb {
		t.Errorf("the same text in the next step = %d bytes more and %d in all, want next to none and the text's", fresh, whole)
	}
	other := workflow.NodeOutput{{{JSON: map[string]any{"text": strings.Repeat("y", mb)}}}}
	data.Add(other)
	data.Forget()
	if fresh, _ := data.Add(other); fresh < mb {
		t.Errorf("a text that was not kept = %d bytes more, want all of it", fresh)
	}
}

func TestWhatAStepGathersIsGivenBack(t *testing.T) {
	pool := New(100*mb, false)
	run := pool.Account()
	ctx, step := Begin(With(t.Context(), run), run)
	for range 9 {
		if err := Gather(ctx, 10*mb); err != nil {
			t.Fatal(err)
		}
	}
	var tooMuch *TooMuch
	if err := Gather(ctx, 11*mb); !errors.As(err, &tooMuch) {
		t.Errorf("error = %v, want too much", err)
	}
	step.End()
	if pool.Taken() != 0 {
		t.Errorf("taken = %d after the step, want nothing", pool.Taken())
	}
	if err := Gather(t.Context(), 1000*mb); err != nil {
		t.Errorf("outside a step: %v", err)
	}
}

// Rows of small values take several times their text. The estimate is within
// half of what the runtime says, and never far below.
// Unpacked is asked for before a text is read, so what it says must be about
// what the text then takes.
func TestUnpackedIsAboutWhatATextTakesOnceRead(t *testing.T) {
	const count = 20000
	for name, entry := range map[string]string{
		"nothing":     `{}`,
		"few fields":  `{"id":7,"name":"row, {7}","ok":true}`,
		"many fields": `{"a":1,"b":2,"c":3,"d":4,"e":5,"f":6,"g":7,"h":8,"i":9,"j":10,"k":11,"l":12}`,
		"numbers":     `1`,
		"lists":       `[1,2,3,4,5,6,7,8]`,
		"texts":       `"` + strings.Repeat("y\\\"[", 100) + `"`,
	} {
		text := "[" + strings.Repeat(entry+",", count) + entry + "]"
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		var read any
		if err := json.Unmarshal([]byte(text), &read); err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(read)
		estimate, real := Unpacked(text)+int64(len(text)), int64(after.HeapAlloc)-int64(before.HeapAlloc)
		t.Logf("%s: %d estimated, %d taken", name, estimate/count, real/count)
		if estimate*10 < real*7 || estimate*10 > real*25 {
			t.Errorf("%s: %d bytes estimated and %d taken", name, estimate, real)
		}
	}
	if Unpacked(`]}},,"`) != 0 {
		t.Error("a text that is no JSON counts for something")
	}
}

func TestAFileMapIsCountedOnce(t *testing.T) {
	const rows = 1000
	files := func() map[string]workflow.BinaryRef { return map[string]workflow.BinaryRef{"data": {ID: "1"}} }
	items := func(files func() map[string]workflow.BinaryRef) workflow.NodeOutput {
		made := make([]workflow.Item, rows)
		for index := range made {
			made[index].Binary = files()
		}
		return workflow.NodeOutput{made}
	}
	bare, _ := new(Data).Add(items(func() map[string]workflow.BinaryRef { return nil }))
	shared := files()
	same := items(func() map[string]workflow.BinaryRef { return shared })
	var data Data
	if fresh, whole := data.Add(same); fresh != bare+FilesOf(1) || whole != bare+rows*FilesOf(1) {
		t.Errorf("rows that share a map take %d bytes, and %d with one each, want %d and %d", fresh, whole, bare+FilesOf(1), bare+rows*FilesOf(1))
	}
	if fresh, _ := data.Add(same); fresh != bare {
		t.Errorf("the rows of the next step take %d bytes more, want %d", fresh, bare)
	}
	if fresh, _ := data.Add(items(files)); fresh != bare+rows*FilesOf(1) {
		t.Errorf("rows with a map each take %d bytes, want %d", fresh, bare+rows*FilesOf(1))
	}
}

func TestAddIsAboutWhatIsTaken(t *testing.T) {
	measure := func(make func() []workflow.Item) (estimate, real int64) {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		items := make()
		runtime.GC()
		runtime.ReadMemStats(&after)
		var data Data
		estimate, _ = data.Add(workflow.NodeOutput{items})
		runtime.KeepAlive(items)
		return estimate, int64(after.HeapAlloc) - int64(before.HeapAlloc)
	}
	names := strings.Split("a b c d e f g h i j k l m n o p q r s t u v w x y z A B C D E F G H I J K L M N", " ")
	rows := func(text string) func() []workflow.Item {
		return func() []workflow.Item {
			items := make([]workflow.Item, 20000)
			for index := range items {
				if json.Unmarshal([]byte(text), &items[index].JSON) == nil {
					continue
				}
				items[index] = workflow.Item{JSON: map[string]any{"n": 1.0}, Binary: map[string]workflow.BinaryRef{}}
				for file := range max(len(text), 1) {
					items[index].Binary[names[file]] = workflow.BinaryRef{}
				}
			}
			return items
		}
	}
	for name, text := range map[string]string{
		"few fields":   `{"id":7,"name":"row 7","ok":true}`,
		"many fields":  `{"a":1,"b":2,"c":3,"d":4,"e":5,"f":6,"g":7,"h":8,"i":9,"j":10,"k":11,"l":12}`,
		"a list":       `{"list":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16]}`,
		"texts":        `{"text":"` + strings.Repeat("y", 500) + `"}`,
		"a file":       ``,
		"twelve files": strings.Repeat("f", 12),
		"forty files":  strings.Repeat("f", 40),
	} {
		estimate, real := measure(rows(text))
		t.Logf("%s: %d estimated, %d taken", name, estimate/20000, real/20000)
		if estimate*10 < real*7 || estimate*10 > real*20 {
			t.Errorf("%s: %d bytes estimated and %d taken", name, estimate, real)
		}
	}
}

func TestTextOfIsAboutTheLengthOfTheJSON(t *testing.T) {
	for _, value := range []map[string]any{
		{"text": strings.Repeat("plain ", 1000)}, {"text": strings.Repeat("\x01", 1000)}, {"text": strings.Repeat(`"\<é`+"\n", 1000)},
		{"list": []any{strings.Repeat("a", 500), true, nil, map[string]any{"deep": strings.Repeat("b", 500)}}},
	} {
		text, _ := json.Marshal(value)
		if got := TextOf(value); got < int64(len(text)) || got > int64(len(text))+50 {
			t.Errorf("TextOf = %d for %d bytes", got, len(text))
		}
	}
}

// A value that holds itself, which a script can make, is counted as far as it
// can be written, and not for ever.
// What is set aside for a save before a run goes on has only part of the origins in
// it. With all of them a run that goes through alone would be refused.
func TestRoomAndOriginsAreTheWholeText(t *testing.T) {
	items := make([]workflow.Item, 1000)
	file := map[string]workflow.BinaryRef{"data": {ID: "1", FileName: "rows.csv"}}
	for index := range items {
		items[index] = workflow.Item{JSON: map[string]any{"id": float64(index)}, Binary: file, Paired: &workflow.PairedItem{SourceNodeID: "rows", SourcePort: "main", ItemIndex: index,
			Parent: &workflow.PairedItem{SourceNodeID: "hook"}, From: []workflow.ItemRef{{NodeID: "rows", Port: "main", Index: index}}}}
	}
	room, origins, text := Room(items), Origins(items), Text(items)
	if room+origins != text {
		t.Errorf("%d and %d are not the %d of the whole text", room, origins, text)
	}
	if room > text*2/3 {
		t.Errorf("%d is set aside for a text of %d", room, text)
	}
}

func TestAnEndlessValueIsNotCountedForEver(t *testing.T) {
	t.Parallel()
	endless := map[string]any{"text": "x"}
	endless["left"], endless["right"] = endless, []any{endless}
	if size, text := Size(endless), TextOf(endless); size <= 0 || text <= 0 {
		t.Fatalf("size %d, text %d", size, text)
	}
}

// What a node makes in types of its own counts too.
func TestOtherTypesAreCounted(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 100<<10)
	for name, value := range map[string]any{
		"names": []string{long, long}, "bytes": []byte(long + long), "rows": []map[string]any{{"a": long, "b": long}},
		"struct": struct{ A, B string }{long, long}, "pointer": &struct{ A []any }{[]any{long, long}},
	} {
		if size, text := Size(value), TextOf(value); size < 200<<10 || size > 210<<10 || text != size {
			t.Errorf("%s: size %d, text %d, want about %d", name, size, text, 200<<10)
		}
	}
}

// readOn reads finished runs one after the other until over.
func readOn(random *rand.Rand, pool *Pool, over chan struct{}) {
	for {
		reader := pool.Reader()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if reader.Take(ctx, Ask{Data: random.Int64N(50 * mb)}) == nil {
			time.Sleep(time.Duration(random.IntN(2000)) * time.Millisecond)
			reader.Keep(random.Int64N(10 * mb))
			time.Sleep(time.Duration(random.IntN(2000)) * time.Millisecond)
		}
		reader.Close()
		cancel()
		select {
		case <-over:
			return
		default:
		}
	}
}

// Whoever reads runs back all the time takes turns with the others who do, and
// not with the runs: a run that waits has the memory of those who read when it
// came, and no later one is let in before it.
func TestRunsComeBeforeReaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool, over := New(100*mb, false), make(chan struct{})
		var readers sync.WaitGroup
		reads := atomic.Int64{}
		for range 8 {
			readers.Go(func() {
				for {
					select {
					case <-over:
						return
					default:
					}
					reader := pool.Reader()
					if reader.Take(t.Context(), Ask{Data: 30 * mb}) == nil {
						time.Sleep(time.Second)
						reads.Add(1)
					}
					reader.Close()
				}
			})
		}
		time.Sleep(5500 * time.Millisecond)
		for range 3 {
			run, began := pool.Account(), time.Now()
			if err := take(t, run, 60*mb, 20*mb); err != nil {
				t.Fatal(err)
			}
			if waited := time.Since(began); waited > time.Second {
				t.Errorf("the run waited %s for those who read", waited)
			}
			run.Close()
			time.Sleep(1300 * time.Millisecond)
		}
		if reads.Load() < 15 {
			t.Errorf("only %d reads, with room for three at once", reads.Load())
		}
		// While runs wait for runs, whoever fits beside them can read.
		first, second := pool.Account(), pool.Account()
		if err := take(t, first, 50*mb, 0); err != nil {
			t.Fatal(err)
		}
		close(over)
		readers.Wait()
		took := make(chan error, 1)
		go func() { took <- take(t, second, 60*mb, 0) }()
		synctest.Wait()
		small, large := pool.Reader(), pool.Reader()
		if !first.Wanted() || !small.Wanted() {
			t.Error("nobody is said to wait")
		}
		if err := take(t, small, 20*mb, 0); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := large.Take(ctx, Ask{Data: 20 * mb}); !errors.Is(err, ErrBusy) {
			t.Errorf("a reader in the way of the run that waits: %v", err)
		}
		first.Close()
		if err := <-took; err != nil {
			t.Error(err)
		}
		if first.Wanted() {
			t.Error("somebody is said to wait")
		}
		small.Close()
		second.Close()
		pool.idle(t)
	})
}

// An error workflow has nothing to do with how much the failed run holds, but
// for one thing: that is not given back while it waits.
func TestAnErrorWorkflowHasAnAccountOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, false)
		failed, other := pool.Account(), pool.Account()
		for account, data := range map[*Account]int64{failed: 40 * mb, other: 50 * mb} {
			if err := take(t, account, data, 0); err != nil {
				t.Fatal(err)
			}
		}
		if err := failed.Need(t.Context(), Ask{Data: 200 * mb}); err == nil {
			t.Fatal("the run had more than there is")
		}
		alert, began := failed.ForErrorWorkflow(), time.Now()
		if err := errors.Join(take(t, alert, 1000, 2000), alert.TurnedAway()); err != nil || time.Since(began) > 0 {
			t.Errorf("a small one: %v after %s", err, time.Since(began))
		}
		// A large one waits like any run. Once all wait, the last is refused.
		took := make(chan error, 1)
		go func() { took <- take(t, alert, 30*mb, 0) }()
		time.Sleep(time.Second)
		if err := take(t, other, 40*mb, 0); !errors.Is(err, ErrBusy) || time.Since(began) > 2*time.Second {
			t.Errorf("the last to wait: %v after %s", err, time.Since(began))
		}
		other.Close()
		if err := <-took; err != nil {
			t.Errorf("the error workflow beside nobody: %v", err)
		}
		alert.Close()
		failed.Close()
		pool.idle(t)
	})
}

// A loan is an estimate. A run that is alone gets less of it counted where there
// is no room, and beside others it waits like any other.
func TestALoanWaitsForOthersAndNeverForItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, true)
		run := pool.Account()
		ctx, step := Begin(t.Context(), run)
		if err := run.Take(ctx, Ask{Data: 30 * mb, Save: 20 * mb}); err != nil {
			t.Fatal(err)
		}
		back, err := Borrow(ctx, 400*mb)
		if err != nil || run.Data() != 80*mb {
			t.Fatalf("alone it got %d MB in all with error %v, want 80 beside what its save takes", run.Data()/mb, err)
		}
		again, err := Borrow(ctx, 400*mb)
		if err != nil || run.Data() != 80*mb {
			t.Fatalf("a second one: %d MB, %v, want no more to be counted", run.Data()/mb, err)
		}
		again()

		other := pool.Account()
		otherCtx, otherStep := Begin(t.Context(), other)
		waited := make(chan time.Duration)
		began := time.Now()
		var left, returned atomic.Bool
		go func() {
			_, err := Borrow(InPlace(otherCtx, func() func() {
				left.Store(true)
				return func() { returned.Store(true) }
			}), 40*mb)
			if err != nil {
				t.Error(err)
			}
			waited <- time.Since(began)
		}()
		time.Sleep(time.Second)
		if !left.Load() || returned.Load() {
			t.Errorf("while it waits: the place was left %t and taken again %t, want it left", left.Load(), returned.Load())
		}
		back()
		back()
		if took := <-waited; took != time.Second || !returned.Load() {
			t.Errorf("the other waited %s and has its place %t, want until the loan was given back", took, returned.Load())
		}
		if run.Data() != 30*mb || other.Data() != 40*mb {
			t.Errorf("they hold %d and %d MB, want 30 and 40", run.Data()/mb, other.Data()/mb)
		}
		done := Holds(ctx, 60*mb)
		if run.Data() != 90*mb {
			t.Errorf("with what it has anyway it holds %d MB, want 90", run.Data()/mb)
		}
		done()
		step.End()
		otherStep.End()
		run.Close()
		other.Close()
		pool.idle(t)
	})
}

// What a run needs for sure comes before what it borrowed. Alone it is never
// refused for its own estimate, and beside others it waits for them.
func TestALoanGivesWayToWhatTheRunNeeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, true)
		run, other := pool.Account(), pool.Account()
		ctx, step := Begin(t.Context(), run)
		if err := run.Take(ctx, Ask{Data: 30 * mb, Save: 20 * mb}); err != nil {
			t.Fatal(err)
		}
		back, err := Borrow(ctx, 400*mb)
		if err != nil {
			t.Fatal(err)
		}
		if err := Gather(ctx, 35*mb); err != nil {
			t.Fatalf("alone, with room for it but for the loan: %v", err)
		}
		if run.Data() != 80*mb {
			t.Errorf("it holds %d MB, want 80 with a loan of 15", run.Data()/mb)
		}
		var tooMuch *TooMuch
		if err := Gather(ctx, 16*mb); !errors.As(err, &tooMuch) {
			t.Errorf("more than there is without the loan: %v, want too much", err)
		}
		back()
		if run.Data() != 65*mb {
			t.Errorf("without the loan it holds %d MB, want 65", run.Data()/mb)
		}

		// One step waits for the others with what it needs, and another step of
		// the run borrows all there is meanwhile.
		if err := other.Take(t.Context(), Ask{Data: 10 * mb}); err != nil {
			t.Fatal(err)
		}
		needed := make(chan error)
		go func() { needed <- Gather(ctx, 14*mb) }()
		synctest.Wait()
		if back, err = Borrow(ctx, 5*mb); err != nil {
			t.Fatal(err)
		}
		other.Close()
		if err := <-needed; err != nil {
			t.Errorf("beside a loan of another step: %v", err)
		}
		if taken := step.Handed(); taken != 49*mb || run.Data() != 79*mb {
			t.Errorf("the step hands %d MB over and the run holds %d, want 49 and 79", taken/mb, run.Data()/mb)
		}
		back()
		if run.Data() != 79*mb {
			t.Errorf("the loan was given back twice: %d MB", run.Data()/mb)
		}
		run.Close()
		pool.idle(t)
	})
}

// What a step borrowed becomes what it keeps, without a second ask that would wait
// for others who do the same. A small run that borrowed is small again.
func TestALoanBecomesTheResult(t *testing.T) {
	pool := New(100*mb, true)
	account := pool.Account()
	ctx, step := Begin(With(t.Context(), account), account)
	settle, err := Lend(ctx, 60*mb)
	if err != nil {
		t.Fatal(err)
	}
	other := pool.Account()
	other.Hold(30 * mb)
	if kept := settle(40 * mb); kept != 40*mb || pool.Taken() != 70*mb {
		t.Errorf("the result has %d MB of the loan, and %d MB are taken", kept/mb, pool.Taken()/mb)
	}
	if kept := settle(40 * mb); kept != 0 || pool.Taken() != 70*mb {
		t.Errorf("the second time it has %d MB of it, and %d MB are taken", kept/mb, pool.Taken()/mb)
	}
	step.End()
	if pool.Taken() != 30*mb {
		t.Errorf("%d MB are taken after the step", pool.Taken()/mb)
	}

	ctx, step = Begin(ctx, account)
	settle, err = Lend(ctx, 60*mb)
	if err != nil {
		t.Fatal(err)
	}
	if kept := settle(80 * mb); kept != 60*mb {
		t.Errorf("a larger result has %d MB of the loan", kept/mb)
	}
	step.End()
	ctx, step = Begin(ctx, account)
	if _, err = Lend(ctx, 60*mb); err != nil {
		t.Fatal(err)
	}
	step.End() // Which ends the loan too.
	if account.Data() != 0 || account.Large() {
		t.Errorf("the run holds %d MB after its loans, and is large: %v", account.Data()/mb, account.Large())
	}
	other.Close()
	pool.idle(t)
}

// What was measured with a script that reads its input: about 0.8 KB for each
// field of small rows, and three to six times a long text, one of them here.
func TestInScriptIsAboutWhatAScriptTakes(t *testing.T) {
	for name, test := range map[string]struct {
		json        string
		least, most int64
	}{
		"small row":   {`{"id":1,"name":"n1","city":"Bandung","ok":true,"price":2,"tag":"abc","note":null,"x":1}`, 3300, 6000},
		"nested row":  {`{"id":1,"a":{"b":"x","c":[1,2,3]},"d":{"e":{"f":"y"}},"g":[{"h":1},{"h":2}]}`, 8000, 12000},
		"a long text": {`{"text":"` + strings.Repeat("x", mb) + `"}`, 4 * mb, 7 * mb},
	} {
		var value map[string]any
		if err := json.Unmarshal([]byte(test.json), &value); err != nil {
			t.Fatal(err)
		}
		if got := InScript(value); got < test.least || got > test.most {
			t.Errorf("%s: %d bytes, want between %d and %d", name, got, test.least, test.most)
		}
	}
	endless := map[string]any{}
	endless["again"], endless["and again"] = endless, endless
	InScript(endless)
}

// A script's slot is taken inside of a run's place. Who waits gives both up, and
// has the place again before it asks for the slot, so that whoever has a slot
// has a place too.
func TestAPlaceInsideOfAnotherIsLeftWithIt(t *testing.T) {
	var order []string
	place := func(name string) func() func() {
		return func() func() {
			order = append(order, "leave "+name)
			return func() { order = append(order, "back in "+name) }
		}
	}
	pool := New(100*mb, true)
	held, waits := pool.Account(), pool.Account()
	if err := take(t, held, 90*mb, 0); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(20*time.Millisecond, held.Close)
	if err := waits.Take(InPlace(InPlace(t.Context(), place("run")), place("script")), Ask{Data: 50 * mb}); err != nil {
		t.Fatal(err)
	}
	waits.Close()
	if want := []string{"leave script", "leave run", "back in run", "back in script"}; !slices.Equal(order, want) {
		t.Errorf("order = %q, want %q", order, want)
	}
}

// How large a map is depends on when it grows, so it is measured.
func TestMapOfIsWhatAMapTakes(t *testing.T) {
	names := make([]string, 200)
	for index := range names {
		names[index] = strings.Repeat("n", index+1)
	}
	for _, fields := range []int{1, 7, 8, 9, 14, 15, 28, 29, 56, 57, 112, 200} {
		const maps = 300
		kept := make([]map[string]any, maps)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for index := range kept {
			kept[index] = make(map[string]any, fields)
			for _, name := range names[:fields] {
				kept[index][name] = nil
			}
		}
		runtime.ReadMemStats(&after)
		took := float64(after.TotalAlloc-before.TotalAlloc) / maps
		if counted := float64(MapOf(fields)); counted < 0.9*took || counted > 1.3*took {
			t.Errorf("a map with %d fields: %.0f bytes are counted, and it takes %.0f", fields, counted, took)
		}
		runtime.KeepAlive(kept)
	}
}

// What runs may not have any more is let through for who cannot do without it, as long as
// the server has what it takes.
func TestWhatTheServerHasIsForWhoCannotDoWithout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(60*mb, false).In(100 * mb)
		run, other := pool.Account(), pool.Account()
		save := func(account *Account, bytes int64) error {
			return account.Need(t.Context(), Ask{Save: bytes, Spare: BesideSave})
		}
		run.Hold(50 * mb)
		if err := save(run, 24*mb); err != nil {
			t.Errorf("74 of 74 MB: %v", err)
		}
		if err := save(run, 25*mb); !Refused(err) || errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "the server has 100 MB") || strings.Contains(err.Error(), Setting) {
			t.Errorf("75 of 74 MB: %v, want one that names the server's memory", err)
		}
		if err := run.Need(t.Context(), Ask{Data: 8 * mb}); !Refused(err) {
			t.Errorf("who does not say so has more than runs may take: %v", err)
		}
		// Such a save holds up no other run that has data.
		if err := other.TryTake(Ask{Data: 2 * mb}); err != nil {
			t.Errorf("another run beside it: %v", err)
		}
		other.Give(2 * mb)
		run.Close()
		run = pool.Account()
		run.Hold(45 * mb)
		// What the run saves itself is no other run's.
		saved := run.Save(20 * mb)
		if err := save(run, 24*mb); err != nil {
			t.Errorf("beside a save of its own: %v", err)
		}
		saved()
		// Another run's data is waited for.
		other.Hold(10 * mb)
		asked := make(chan error, 1)
		go func() { asked <- run.Need(t.Context(), Ask{Data: 5 * mb, Save: 15 * mb, Spare: BesideSave}) }()
		synctest.Wait()
		select {
		case err := <-asked:
			t.Errorf("84 of 74 MB, 10 of them another run's: %v, want it to wait", err)
		default:
		}
		other.Close()
		if err := <-asked; err != nil {
			t.Errorf("once the other run is over: %v", err)
		}
		run.Close()
		pool.idle(t)
		free := New(60*mb, false).Account()
		free.Hold(50 * mb)
		if err := errors.Join(save(free, 500*mb), save(nil, 500*mb)); err != nil {
			t.Errorf("where nothing ends the server: %v", err)
		}
	})
}

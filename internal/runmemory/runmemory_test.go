package runmemory

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const mb = 1 << 20

func TestARunMayTakeWhatThereIsAndNoMore(t *testing.T) {
	pool := New(100*mb, false)
	run := pool.Account()
	if err := run.Take(t.Context(), 60*mb, 40*mb); err != nil {
		t.Fatalf("Take(all of it) error = %v", err)
	}
	run.Give(0, 40*mb)
	var tooMuch *TooMuch
	if err := run.Take(t.Context(), 30*mb, 20*mb); !errors.As(err, &tooMuch) || tooMuch.Need != 110*mb || tooMuch.Limit != 100*mb {
		t.Fatalf("Take(more than there is) error = %v, want it refused with 110 of 100 MB", err)
	} else if !strings.Contains(err.Error(), "110 MB") || !strings.Contains(err.Error(), "100 MB") || !strings.Contains(err.Error(), Setting) {
		t.Errorf("error = %v, want both sizes and the setting", err)
	}
	if got := pool.Taken(); got != 60*mb {
		t.Errorf("taken = %d, want what the run holds", got)
	}
	run.Close()
	if got := pool.Taken(); got != 0 {
		t.Errorf("taken = %d after the run, want nothing", got)
	}
}

func TestSmallRunsNeitherAskNorWait(t *testing.T) {
	pool := New(100*mb, false)
	large := pool.Account()
	if err := large.Take(t.Context(), 100*mb, 0); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel() // so that waiting would show
	for range 200 {
		small := pool.Account()
		if err := small.Take(cancelled, mb, 0); err != nil {
			t.Fatalf("a small run was held up: %v", err)
		}
	}
	if got := pool.Taken(); got != 100*mb {
		t.Errorf("taken = %d, want the large run's", got)
	}
	var none *Account
	if err := none.Take(cancelled, 1000*mb, 0); err != nil || none.Large() {
		t.Errorf("without a pool: error = %v, large = %v", err, none.Large())
	}
	none.Give(1, 1)
	none.Hold(1, 1)
	none.Close()
}

func TestALargeRunWaitsForTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, false)
		first, second, third := pool.Account(), pool.Account(), pool.Account()
		if err := first.Take(t.Context(), 40*mb, 40*mb); err != nil {
			t.Fatal(err)
		}
		took := make(chan error, 1)
		go func() { took <- second.Take(t.Context(), 50*mb, 0) }()
		synctest.Wait()
		select {
		case err := <-took:
			t.Fatalf("the second run went on beside the first: %v", err)
		default:
		}
		// A waiting run can be cancelled, and leaves nothing behind.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := third.Take(ctx, 90*mb, 0); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a cancelled wait: error = %v", err)
		}
		first.Give(0, 40*mb)
		if err := <-took; err != nil {
			t.Fatalf("the second run was not let on: %v", err)
		}
		first.Close()
		second.Close()
		if pool.taken != 0 || pool.saving != 0 || pool.large != 0 || pool.waiting != 0 {
			t.Errorf("left behind: taken %d, saving %d, large %d, waiting %d", pool.taken, pool.saving, pool.large, pool.waiting)
		}
	})
}

// Two runs that each wait for what the other holds would wait for good.
func TestRunsDoNotWaitForEachOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New(100*mb, false)
		first, second := pool.Account(), pool.Account()
		if err := errors.Join(first.Take(t.Context(), 45*mb, 0), second.Take(t.Context(), 45*mb, 0)); err != nil {
			t.Fatal(err)
		}
		took := make(chan error, 1)
		go func() { took <- first.Take(t.Context(), 20*mb, 0) }()
		synctest.Wait()
		if err := second.Take(t.Context(), 20*mb, 0); !errors.Is(err, ErrBusy) {
			t.Fatalf("error = %v, want ErrBusy", err)
		}
		// Which fails that run, and lets the other on.
		second.Close()
		if err := <-took; err != nil {
			t.Fatalf("the first run was not let on: %v", err)
		}
	})
}

// Whatever runs do at once, nothing is lost and nobody is left waiting.
func TestThePoolAddsUp(t *testing.T) {
	pool := New(64*mb, false)
	var runs sync.WaitGroup
	for index := range 24 {
		runs.Go(func() {
			random := rand.New(rand.NewPCG(uint64(index), 1))
			for range 200 {
				run := pool.Account()
				var steps sync.WaitGroup
				for range 1 + random.IntN(3) {
					sizes := []int64{random.Int64N(12 * mb), random.Int64N(12 * mb), random.Int64N(3 * mb)}
					steps.Go(func() {
						for _, size := range sizes {
							ctx, cancel := context.WithTimeout(t.Context(), time.Duration(size%5)*time.Millisecond)
							if err := run.Take(ctx, size, size/2); err == nil {
								runtime.Gosched()
								run.Give(size/3, size/2)
							}
							cancel()
						}
					})
				}
				steps.Wait()
				run.Close()
			}
		})
	}
	runs.Wait()
	if pool.taken != 0 || pool.saving != 0 || pool.large != 0 || pool.waiting != 0 {
		t.Errorf("left behind: taken %d, saving %d, large %d, waiting %d", pool.taken, pool.saving, pool.large, pool.waiting)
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
	rows := func(text string) func() []workflow.Item {
		return func() []workflow.Item {
			items := make([]workflow.Item, 20000)
			for index := range items {
				_ = json.Unmarshal([]byte(text), &items[index].JSON)
			}
			return items
		}
	}
	for name, text := range map[string]string{
		"few fields":  `{"id":7,"name":"row 7","ok":true}`,
		"many fields": `{"a":1,"b":2,"c":3,"d":4,"e":5,"f":6,"g":7,"h":8,"i":9,"j":10,"k":11,"l":12}`,
		"a list":      `{"list":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16]}`,
		"texts":       `{"text":"` + strings.Repeat("y", 500) + `"}`,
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

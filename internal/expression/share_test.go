package expression

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests are for a server of 16 GiB, whatever machine they run on.
func init() {
	share := shareOf(11_469<<20, 0)
	server = func() *serverShare { return share }
}

func TestTheShareFollowsTheServer(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ heapMB, configuredMB, expressionMB, valueMB, places int }{
		"nobody knows":           {0, 0, 128, 256, 4},
		"a container of 128 MiB": {90, 0, 8, 16, 1},
		"a container of 512 MiB": {358, 0, 32, 64, 1},
		"the operator's own":     {358, 100, 100, 200, 1},
		"a small one, set":       {11_469, 16, 16, 32, 89},
		"a machine of 16 GiB":    {11_469, 0, 128, 256, 11},
	} {
		share := shareOf(int64(test.heapMB)<<20, test.configuredMB<<20)
		if got := [3]int{share.expression >> 20, share.value() >> 20, cap(share.places)}; got != [3]int{test.expressionMB, test.valueMB, test.places} {
			t.Errorf("%s: %v MiB, MiB and places, want %+v", name, got, test)
		}
	}
	if limit := heapLimit(); limit < 0 || limit > 0 && limit < 64<<20 {
		t.Errorf("this machine lets the heap grow to %d bytes", limit)
	}
}

// The time of a node ends its expressions, also one after the other.
func TestAnExpressionEndsWithItsNode(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	rows := make([]any, 10_000)
	for index := range rows {
		rows[index] = float64(index)
	}
	ctx := Context{JSON: map[string]any{"rows": rows, "text": strings.Repeat("x", 1<<20)}, Done: done}
	if got, err := Evaluate("{{ $json.rows.length }}", ctx); err != nil || got != 10_000.0 {
		t.Fatalf("while there is time: %v, %v", got, err)
	}
	started := time.Now()
	time.AfterFunc(20*time.Millisecond, func() { close(done) })
	for range 100 {
		_, err := Evaluate("{{ $json.rows.map(r => $json.text.match('a+b|x?y') ? 1 : 2).length }}", ctx)
		if err == nil {
			t.Fatal("it went on")
		}
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("a hundred items took %s after the end", took)
	}
	if _, err := Evaluate("{{ $json.rows.length }}", ctx); err != ErrStopped {
		t.Errorf("after the end: %v", err)
	}
}

// Only so many may hold much at a time. The others wait, and a small expression
// never does.
func TestLargeExpressionsTakeTurns(t *testing.T) {
	const small, large = "{{ 'x'.repeat(1000).length }}", "{{ ['x'].map(x => x.repeat(16000000))[0].length }}"
	places := server().places
	for range cap(places) {
		places <- struct{}{}
	}
	if got, err := Evaluate(small, Context{}); err != nil || got != 1_000.0 {
		t.Errorf("a small one beside them: %v, %v", got, err)
	}
	done := make(chan struct{})
	time.AfterFunc(20*time.Millisecond, func() { close(done) })
	if _, err := Evaluate(large, Context{Done: done}); err != ErrStopped {
		t.Errorf("a large one that waits until its time is up: %v", err)
	}
	answered := make(chan error)
	go func() {
		_, err := Evaluate(large, Context{})
		answered <- err
	}()
	select {
	case err := <-answered:
		t.Errorf("a large one did not wait: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	for range cap(places) {
		<-places
	}
	if err := <-answered; err != nil {
		t.Errorf("a large one after its turn came: %v", err)
	}
	// Whatever way one ends, it gives its place back.
	rows := Context{JSON: map[string]any{"rows": make([]any, 60)}}
	for _, body := range []string{large, "a " + large + large, "{{ $json.rows.reduce((a, b) => a + a, 'x') }}", "{{ $json.rows.slice(0, 20).reduce((a, b) => [a, a], 1) }}"} {
		_, _ = Evaluate(body, rows)
		_, _ = FillSlots(body, true, nil, rows)
		if len(places) != 0 {
			t.Fatalf("%s: %d places are still taken", body, len(places))
		}
	}
}

// The results of a node's items add up, each of them small enough. Who made
// little is not stopped for what others made.
func TestResultsStopWhenTheServerIsFull(t *testing.T) {
	share, real := server(), heapInUse
	defer func() { heapInUse = real }()
	run := func(template string, most int) (items int, err error) {
		ctx := Context{Lists: &Lists{}}
		for ; items < most && err == nil; items++ {
			_, err = Evaluate(template, ctx)
		}
		return items, err
	}
	const megabytes = 16
	eighth := int(share.heap / 8 / (megabytes * 1_000_000))
	for _, template := range []string{"{{ 'x'.repeat(16000000) }}", "a {{ 'x'.repeat(16000000) }}"} {
		heapInUse = func() int64 { return share.heap / 2 }
		if items, err := run(template, 2*eighth); err != nil {
			t.Errorf("%s: with room it stopped after %d items: %v", template, items, err)
		}
		heapInUse = func() int64 { return share.heap }
		if items, err := run(template, 2*eighth); err == nil || !strings.Contains(err.Error(), "nearly out of memory") || items < eighth {
			t.Errorf("%s: without room it stopped after %d of %d items: %v", template, items, 2*eighth, err)
		}
		if items, err := run(template, eighth/2); err != nil {
			t.Errorf("%s: a node that made little stopped after %d items: %v", template, items, err)
		}
	}
	// What was garbage since the last collection does not count.
	collected := false
	heapInUse = func() int64 {
		if collected = !collected; collected {
			return share.heap
		}
		return share.heap / 4
	}
	if share.full() {
		t.Error("the server is full of garbage")
	}
	if got := real(); got <= 0 || got > 1<<40 {
		t.Errorf("the heap in use is %d bytes", got)
	}
}

// While large expressions fill every place, one after the other, small ones take
// no longer than alone.
func TestSmallExpressionsDoNotWait(t *testing.T) {
	stop, done := make(chan struct{}), sync.WaitGroup{}
	for range 2 * cap(server().places) {
		done.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = Evaluate("{{ ['x'].map(x => x.repeat(9000000))[0].length }}", Context{})
				}
			}
		})
	}
	slowest := time.Duration(0)
	for range 500 {
		started := time.Now()
		if _, err := Evaluate("{{ $json.a + 1 }} {{ 'x'.repeat(100000).length }}", Context{JSON: map[string]any{"a": 1.0}}); err != nil {
			t.Fatal(err)
		}
		slowest = max(slowest, time.Since(started))
	}
	close(stop)
	done.Wait()
	if slowest > 2*time.Second {
		t.Errorf("the slowest small one took %s", slowest)
	}
}

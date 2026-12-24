package expression

import (
	"strings"
	"testing"
	"time"
)

func TestTheShareFollowsTheServer(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ heapMB, expressionMB, valueMB, places int }{
		"nobody knows":           {0, 128, 256, 4},
		"a container of 128 MiB": {90, 8, 16, 1},
		"a container of 512 MiB": {358, 32, 64, 1},
		"a machine of 16 GiB":    {11_469, 128, 256, 11},
	} {
		share := shareOf(int64(test.heapMB) << 20)
		if got := [3]int{share.expression >> 20, share.value() >> 20, cap(share.places)}; got != [3]int{test.expressionMB, test.valueMB, test.places} {
			t.Errorf("%s: %v MiB, MiB and places, want %+v", name, got, test)
		}
	}
	if server().heap == 0 {
		t.Log("this machine does not say how much memory it has")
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
	if _, err := Evaluate("{{ $json.rows.length }}", ctx); err != errStopped {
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
	if _, err := Evaluate(large, Context{Done: done}); err != errStopped {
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

// The results of a node's items add up, each of them small enough.
func TestResultsStopWhenTheServerIsFull(t *testing.T) {
	share := server()
	if share.heap == 0 {
		t.Skip("this machine does not say how much memory it has")
	}
	real := heapInUse
	defer func() { heapInUse = real }()
	run := func(template string) (items int, err error) {
		ctx := Context{Lists: &Lists{}}
		for ; items < 300 && err == nil; items++ {
			_, err = Evaluate(template, ctx)
		}
		return items, err
	}
	for _, template := range []string{"{{ 'x'.repeat(1000000) }}", "a {{ 'x'.repeat(1000000) }}"} {
		heapInUse = func() int64 { return share.heap / 2 }
		if items, err := run(template); err != nil {
			t.Errorf("%s: with room it stopped after %d items: %v", template, items, err)
		}
		heapInUse = func() int64 { return share.heap }
		if items, err := run(template); err == nil || !strings.Contains(err.Error(), "nearly out of memory") || items < 5 {
			t.Errorf("%s: without room it stopped after %d items: %v", template, items, err)
		}
	}
	if items, err := run("{{ 'x'.repeat(100) }}"); err != nil {
		t.Errorf("small results stopped after %d items: %v", items, err)
	}
	if got := real(); got <= 0 || got > 1<<40 {
		t.Errorf("the heap in use is %d bytes", got)
	}
}

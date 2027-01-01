package jsworker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const mb = 1 << 20

// manyRows are a few MB as text and thirty once they are read.
var manyRows = "return " + rowsOf(80000)

// texts are items of 1 MB each.
func texts(count int) []workflow.Item {
	items := make([]workflow.Item, count)
	for index := range items {
		items[index].JSON = map[string]any{"text": strings.Repeat("x", mb)}
	}
	return items
}

// largeRun is the context of a step of a run that holds bytes.
func largeRun(t *testing.T, memory *runmemory.Pool, bytes int64) (context.Context, *runmemory.Account) {
	t.Helper()
	account := memory.Account()
	if err := account.Take(t.Context(), runmemory.Ask{Data: bytes}); err != nil {
		t.Fatal(err)
	}
	ctx, step := runmemory.Begin(t.Context(), account)
	t.Cleanup(func() {
		step.End()
		account.Close()
	})
	return ctx, account
}

func taken(memory *runmemory.Pool) int64 { return memory.Taken() / mb }

func until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for began := time.Now(); !done(); time.Sleep(time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatalf("%s did not come", what)
		}
	}
}

// What a script is handed counts before it gets its place, and is given back
// when it is over. While it waits, small scripts have all places.
func TestAScriptWaitsForTheMemoryOfItsInput(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 1})
	memory := runmemory.New(100*mb, true)
	_, other := largeRun(t, memory, 70*mb)
	ctx, _ := largeRun(t, memory, 4*mb)

	handed := make(chan error, 1)
	go func() {
		result, err := pool.Run(ctx, jsrun.Task{Source: "return [{ json: { count: items.length } }]", Items: texts(4)})
		if err == nil && result.Items[0].JSON["count"] != float64(4) {
			err = errors.New("it did not get its items")
		}
		handed <- err
	}()
	until(t, "the wait", other.Wanted)
	small := func() error {
		_, err := pool.Run(t.Context(), jsrun.Task{Source: "return items", Items: []workflow.Item{{JSON: map[string]any{"a": 1}}}})
		return err
	}
	if err := small(); err != nil {
		t.Errorf("a small script beside it: %v", err)
	}
	select {
	case err := <-handed:
		t.Fatalf("it did not wait for the memory: %v", err)
	default:
	}
	other.Close()
	if err := <-handed; err != nil {
		t.Fatal(err)
	}
	if left := taken(memory); left != 4 {
		t.Errorf("%d MB are taken after the script, want the 4 of the run", left)
	}
}

// One that is over and waits for the memory to read its result has no place
// either: the run that holds that memory may need the place to go on.
func TestAScriptLeavesItsPlaceWhileItsResultWaits(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 1})
	memory := runmemory.New(100*mb, true)
	holding, other := largeRun(t, memory, 65*mb)
	ctx, _ := largeRun(t, memory, 2*mb)

	made := make(chan error, 1)
	go func() {
		_, err := pool.Run(ctx, jsrun.Task{Source: manyRows})
		made <- err
	}()
	until(t, "the wait for the result", other.Wanted)
	if _, err := pool.Run(holding, jsrun.Task{Source: "return items"}); err != nil {
		t.Fatalf("the run that holds the memory: %v", err)
	}
	other.Close()
	if err := <-made; err != nil {
		t.Fatal(err)
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.workers != len(pool.idle) || pool.workers > 1 || pool.running.count() != 0 {
		t.Errorf("%d workers, %d of them idle, %d places taken, want at most the one there is a place for", pool.workers, len(pool.idle), pool.running.count())
	}
}

// The items of another node come to a script when it asks for them, and count
// until it is over. It does not wait for long, because it keeps its process.
func TestAScriptAsksForTheItemsOfAnotherNode(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 1})
	memory := runmemory.New(100*mb, true)
	_, other := largeRun(t, memory, 70*mb)
	ctx, _ := largeRun(t, memory, 4*mb)
	task := jsrun.Task{
		Source: `return [{ json: { count: $("big").all().length + $("big").all().length } }]`,
		Limits: jsrun.Limits{Timeout: 2 * time.Second},
		Roots: jsrun.Roots{Node: func(string) (jsrun.NodeView, bool) {
			var view jsrun.NodeView
			for _, item := range texts(4) {
				view.Items = append(view.Items, item.JSON)
			}
			return view, true
		}},
	}
	if _, err := pool.Run(ctx, task); !errors.Is(err, runmemory.ErrBusy) {
		t.Fatalf("with no room for them: %v, want the error that says so", err)
	}
	other.Close()
	result, err := pool.Run(ctx, task)
	if err != nil || result.Items[0].JSON["count"] != float64(8) {
		t.Fatalf("with room: %v, %v", result.Items, err)
	}
	if left := taken(memory); left != 4 {
		t.Errorf("%d MB are taken after the script, want the 4 of the run", left)
	}
}

// While it waits for them its place is another script's, which may have it for longer
// than the code may take. That is no time of the code's.
func TestTheWaitForTheItemsOfAnotherNodeIsNotTheCodesTime(t *testing.T) {
	gojaOnly(t, "V8 cannot stop the time of code that waits")
	pool := newTestPool(t, Options{MaxConcurrent: 1})
	memory := runmemory.New(100*mb, true)
	_, other := largeRun(t, memory, 70*mb)
	ctx, _ := largeRun(t, memory, 4*mb)
	const limit = time.Second
	run := func(source string) error {
		_, err := pool.Run(ctx, jsrun.Task{
			Source: source,
			Limits: jsrun.Limits{Timeout: limit},
			Roots: jsrun.Roots{Node: func(string) (view jsrun.NodeView, found bool) {
				for _, item := range texts(4) {
					view.Items = append(view.Items, item.JSON)
				}
				return view, true
			}},
		})
		return err
	}
	for source, want := range map[string]error{
		`return [{ json: { count: $("big").all().length } }]`: nil,
		`$("big").all(); for (;;) {}`:                         jsrun.ErrTimeLimit,
	} {
		over := make(chan error, 1)
		go func() { over <- run(source) }()
		until(t, "the wait", other.Wanted)
		beside := pool.newPlace(t.Context(), "")
		beside.take()
		other.Hold(-70 * mb)
		time.Sleep(limit + limit/5)
		select {
		case err := <-over:
			t.Fatalf("%s: over without its place: %v", source, err)
		default:
		}
		beside.done()
		if err := <-over; !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", source, err, want)
		}
		other.Hold(70 * mb)
	}
}

// The estimate for its input fills all there is for a run that is alone. What it
// needs for its result has room all the same.
func TestTheEstimateRefusesNothingToARunThatIsAlone(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 1})
	host := func(string) (jsrun.NodeView, bool) {
		var view jsrun.NodeView
		for _, item := range texts(8) {
			view.Items = append(view.Items, item.JSON)
		}
		return view, true
	}
	for name, task := range map[string]jsrun.Task{
		"many rows of its input":      {Source: `return items.map((item) => ({ json: { length: item.json.text.length } })).concat(` + rowsOf(20000) + `)`, Items: texts(8)},
		"many rows of another node's": {Source: `return $("big").all().slice(0, 1).map(() => ({ json: { a: 1 } })).concat(` + rowsOf(20000) + `)`, Roots: jsrun.Roots{Node: host}},
	} {
		ctx, _ := largeRun(t, runmemory.New(60*mb, true), 16*mb)
		if _, err := pool.Run(ctx, task); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func rowsOf(count int) string {
	return fmt.Sprintf(`Array.from({ length: %d }, () => ({ json: { a: 1 } }))`, count)
}

// A run that is cancelled while it waits gives nothing back twice.
func TestACancelledWaitLeavesNoPlaceBehind(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 1})
	memory := runmemory.New(100*mb, true)
	_, other := largeRun(t, memory, 65*mb)
	ctx, _ := largeRun(t, memory, 2*mb)
	ctx, cancel := context.WithCancel(ctx)
	made := make(chan error, 1)
	go func() {
		_, err := pool.Run(ctx, jsrun.Task{Source: manyRows})
		made <- err
	}()
	until(t, "the wait for the result", other.Wanted)
	cancel()
	if err := <-made; !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want the cancellation", err)
	}
	if pool.running.count() != 0 {
		t.Errorf("%d places are still taken", pool.running.count())
	}
	if _, err := pool.Run(t.Context(), jsrun.Task{Source: "return items"}); err != nil {
		t.Errorf("the next script: %v", err)
	}
}

package jsworker

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// hoard keeps well over 100 MB for a while.
const hoard = `
const kept = [];
for (let index = 0; index < 12; index++) kept.push(new Array(1000000).fill(index));
const until = Date.now() + 500;
while (Date.now() < until) {}
return [{ json: { kept: kept.length } }];`

// The script that holds the most goes before the container is full, which would
// end the server. A small one beside it goes on, and so does the next one.
func TestTheLargestScriptGoesBeforeTheContainerIsFull(t *testing.T) {
	gojaOnly(t, "the sizes are its; both are watched alike")
	pool := newTestPool(t, Options{MaxConcurrent: 2, HeapCeiling: 1 << 30})
	run := func(source string) error {
		_, err := pool.Run(context.Background(), jsrun.Task{Source: source, Limits: jsrun.Limits{Timeout: 20 * time.Second}})
		return err
	}
	if err := run(hoard); err != nil {
		t.Fatalf("with room for it: %v", err)
	}

	runmemory.Container(130 << 20)
	t.Cleanup(func() { runmemory.Container(0) })
	small := make(chan error, 1)
	go func() {
		small <- run(`const until = Date.now() + 500; while (Date.now() < until) {} return items`)
	}()
	err := run(hoard)
	if !errors.Is(err, jsrun.ErrMemoryLimit) || !strings.Contains(err.Error(), "nearly filled the server's memory") {
		t.Errorf("in a container it nearly fills: %v, want it stopped, saying why", err)
	}
	if err := <-small; err != nil {
		t.Errorf("the small script beside it: %v", err)
	}
	if err := run("return items"); err != nil {
		t.Errorf("the script after it: %v", err)
	}
}

// A worker waits for its next job for minutes, and does not keep what a large
// one took.
func TestAWorkerGivesBackWhatALargeJobTook(t *testing.T) {
	gojaOnly(t, "a Node.js worker that holds most of its limit is replaced")
	pool := newTestPool(t, Options{HeapCeiling: 1 << 30})
	if _, err := pool.Run(context.Background(), jsrun.Task{Source: hoard, Limits: jsrun.Limits{Timeout: 20 * time.Second}}); err != nil {
		t.Fatal(err)
	}
	if held := residentMemory(pool.cmds[0].Process.Pid) >> 20; held > 100 {
		t.Errorf("it holds %d MB after a large job", held)
	}
}

// Workers that only wait for the next job go when large runs need the memory:
// the kernel would end them first, and with them the container where it ends all
// of it at once.
func TestIdleWorkersGiveWayToLargeRuns(t *testing.T) {
	pool := newTestPool(t, Options{MaxConcurrent: 2})
	run := func() {
		t.Helper()
		if _, err := pool.Run(context.Background(), jsrun.Task{Source: "return items", Limits: jsrun.Limits{Timeout: 20 * time.Second}}); err != nil {
			t.Fatal(err)
		}
	}
	idle := func() int {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		return len(pool.idle)
	}
	run()
	if idle() != 1 {
		t.Fatalf("%d workers are kept, want one", idle())
	}
	runmemory.Container(1000 << 20)
	t.Cleanup(func() { runmemory.Container(0) })
	large := runmemory.New(600<<20, true).Account()
	if err := large.Take(t.Context(), runmemory.Ask{Data: 400 << 20}); err != nil {
		t.Fatal(err)
	}
	for began := time.Now(); idle() > 0; time.Sleep(time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatal("the idle worker is still there")
		}
	}
	run()
	if idle() != 0 {
		t.Error("a worker is kept beside a large run")
	}
	large.Close()
	run()
	if idle() != 1 {
		t.Errorf("%d workers are kept after the large run, want one", idle())
	}
}

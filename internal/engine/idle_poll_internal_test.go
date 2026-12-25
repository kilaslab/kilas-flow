package engine

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// looksFor counts how often a worker is woken for that long.
func looksFor(service *Service, during time.Duration, each func()) int {
	looks := 0
	deadline := time.After(during + time.Millisecond)
	for {
		select {
		case <-service.wake:
			looks++
			each()
		case <-deadline:
			return looks
		}
	}
}

func pollingService() *Service {
	return &Service{pollInterval: 100 * time.Millisecond, wake: make(chan struct{}, 1), hurry: make(chan struct{}, 1)}
}

// A pool looks at the queue a fixed number of times per interval while there is
// news, however many workers it has, and a small pool no more often than it did.
func TestPollQueuePaceDoesNotGrowWithThePool(t *testing.T) {
	t.Parallel()
	for workers, want := range map[int]int{1: 10, 2: 20, 4: 40, 32: 40} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			service := pollingService()
			service.news.Store(true)
			go service.pollQueue(ctx, workers)
			looks := looksFor(service, time.Second, func() { service.news.Store(true) })
			cancel()
			if looks != want {
				t.Errorf("%d workers: %d looks a second, want %d", workers, looks, want)
			}
		})
	}
}

// With nothing to find the looks come further apart, step by step, and a wake
// brings the pace back at once.
func TestAnIdleServerLooksAtItsQueueLessOften(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		service := pollingService()
		go service.pollQueue(ctx, 10)
		nothing := func() {}
		if looks := looksFor(service, 200*time.Millisecond, nothing); looks < 4 {
			t.Errorf("%d looks in the first 200 ms, want most of the 8 of a busy server", looks)
		}
		looksFor(service, 5*time.Second, nothing)
		if looks := looksFor(service, 10*time.Second, nothing); looks != 40 {
			t.Errorf("%d looks in 10 idle seconds, want 40", looks)
		}
		service.Wake()
		// The wake itself, and then the looks of a busy server for what came with it.
		if looks := looksFor(service, 100*time.Millisecond, func() { service.news.Store(true) }); looks != 5 {
			t.Errorf("%d looks in the 100 ms after a wake, want 5", looks)
		}
	})
}

// While a run is under way the pace stays, however long nothing is found.
func TestABusyServerLooksAtItsQueueAsOftenAsEver(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		service := pollingService()
		service.active = map[string]context.CancelFunc{"exec_1": func() {}}
		go service.pollQueue(ctx, 10)
		nothing := func() {}
		looksFor(service, 5*time.Second, nothing)
		if looks := looksFor(service, time.Second, nothing); looks != 40 {
			t.Errorf("%d looks a second beside a run, want 40", looks)
		}
		service.activeMu.Lock()
		clear(service.active)
		service.activeMu.Unlock()
		looksFor(service, 5*time.Second, nothing)
		if looks := looksFor(service, 10*time.Second, nothing); looks != 40 {
			t.Errorf("%d looks in 10 seconds after it, want 40", looks)
		}
	})
}

// An interval longer than the slowest look stays as it is set.
func TestALongPollIntervalIsKept(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		service := pollingService()
		service.pollInterval = 4 * time.Second
		go service.pollQueue(ctx, 10)
		if looks := looksFor(service, 20*time.Second, func() {}); looks != 20 {
			t.Errorf("%d looks in 20 seconds, want 20", looks)
		}
	})
}

// The terminal flush stores only the rows the live writer did not.
func TestTheFlushSkipsWhatTheLiveWriterStored(t *testing.T) {
	t.Parallel()
	runs := []NodeRun{{NodeID: "a"}, {NodeID: "b"}, {NodeID: "c"}}
	flushed := func(seqBase int, trace *traceWriter) []int {
		store := &heldStore{entered: make(chan struct{}), release: make(chan struct{})}
		close(store.release)
		service := &Service{executions: store}
		record := execution.Record{ID: "exec_1", TenantID: "t"}
		if err := service.flushRows(t.Context(), repository.TenantScope{ID: "t"}, record, nil, seqBase, runs, trace); err != nil {
			t.Fatal(err)
		}
		return slices.Concat(store.batches...)
	}
	if rows := flushed(10, &traceWriter{written: map[int]bool{11: true, 13: true}}); !slices.Equal(rows, []int{12}) {
		t.Fatalf("stored %v, want only b under sequence 12", rows)
	}
	if rows := flushed(0, nil); !slices.Equal(rows, []int{1, 2, 3}) {
		t.Fatalf("without a live writer stored %v, want all three", rows)
	}
}

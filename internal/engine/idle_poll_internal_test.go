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

// An idle pool looks at the queue a fixed number of times per interval,
// however many workers it has, and a small pool no more often than it did.
func TestPollQueuePaceDoesNotGrowWithThePool(t *testing.T) {
	t.Parallel()
	for workers, want := range map[int]int{1: 10, 2: 20, 4: 40, 32: 40} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			service := &Service{pollInterval: 100 * time.Millisecond, wake: make(chan struct{}, 1)}
			go service.pollQueue(ctx, workers)
			looks := 0
			deadline := time.After(time.Second + time.Millisecond)
			for done := false; !done; {
				select {
				case <-service.wake:
					looks++
				case <-deadline:
					done = true
				}
			}
			cancel()
			if looks != want {
				t.Errorf("%d workers: %d looks a second, want %d", workers, looks, want)
			}
		})
	}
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

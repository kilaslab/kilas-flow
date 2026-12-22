package engine

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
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

// The terminal flush renders only the rows the live writer did not store.
func TestUnwrittenRowsSkipsWhatTheLiveWriterStored(t *testing.T) {
	t.Parallel()
	service := &Service{}
	runs := []NodeRun{{NodeID: "a"}, {NodeID: "b"}, {NodeID: "c"}}
	writer := &traceWriter{written: map[int]bool{11: true, 13: true}}
	rows, err := service.unwrittenRows(execution.Record{ID: "exec_1", TenantID: "t"}, nil, 10, runs, writer)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].run.NodeID != "b" || rows[0].run.Sequence != 12 {
		t.Fatalf("rows = %+v, want only b under sequence 12", rows)
	}
	rows, err = service.unwrittenRows(execution.Record{ID: "exec_1", TenantID: "t"}, nil, 0, runs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[2].run.Sequence != 3 {
		t.Fatalf("rows without a live writer = %+v, want all three", rows)
	}
}

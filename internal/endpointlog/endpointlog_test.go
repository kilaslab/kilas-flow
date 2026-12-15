package endpointlog_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/endpointlog"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// sink keeps every batch it is given; fail makes the next writes fail; gate
// holds writes until it is closed.
type sink struct {
	mu      sync.Mutex
	batches [][]repository.EndpointRequest
	fail    bool
	gate    chan struct{}
	entered chan struct{}
}

func (s *sink) RecordEndpointRequests(ctx context.Context, requests []repository.EndpointRequest) error {
	if s.gate != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-s.gate
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errors.New("database is gone")
	}
	s.batches = append(s.batches, append([]repository.EndpointRequest(nil), requests...))
	return nil
}

func (s *sink) sizes() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	sizes := make([]int, len(s.batches))
	for i, batch := range s.batches {
		sizes[i] = len(batch)
	}
	return sizes
}

func (s *sink) total() int {
	total := 0
	for _, size := range s.sizes() {
		total += size
	}
	return total
}

func request(status int) repository.EndpointRequest {
	return repository.EndpointRequest{TenantID: "t", Method: "GET", Pattern: "/v1/x", Status: status}
}

// A full batch is written at once, without waiting for the tick; what is left
// is written on Close.
func TestAFullBatchIsWrittenWithoutWaiting(t *testing.T) {
	out := &sink{}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 16, BatchSize: 3, Interval: time.Hour})
	go writer.Run(context.Background())
	for range 4 {
		writer.Record(request(200))
	}
	deadline := time.Now().Add(2 * time.Second)
	for out.total() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := out.sizes(); len(got) != 1 || got[0] != 3 {
		t.Fatalf("before Close, batches = %v, want one of 3", got)
	}
	writer.Close()
	if got := out.sizes(); len(got) != 2 || got[1] != 1 {
		t.Fatalf("after Close, batches = %v, want [3 1]", got)
	}
	if writer.Dropped() != 0 || writer.Failed() != 0 {
		t.Errorf("dropped %d, failed %d, want none", writer.Dropped(), writer.Failed())
	}
}

// A slow database never makes Record wait: rows past the queue are dropped
// and counted.
func TestAFullQueueDropsRatherThanBlocks(t *testing.T) {
	out := &sink{gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 2, BatchSize: 1, Interval: time.Hour})
	go writer.Run(context.Background())
	writer.Record(request(200))
	<-out.entered // the writer is stuck in the database with that row

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for range 10 {
			writer.Record(request(500))
		}
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("Record blocked on a full queue")
	}
	if writer.Dropped() != 8 {
		t.Errorf("dropped = %d, want 8 (10 offered, 2 queued)", writer.Dropped())
	}
	close(out.gate)
	writer.Close()
	if out.total() != 3 {
		t.Errorf("written = %d, want 3", out.total())
	}
}

// A failed write loses that batch, counts it and leaves the writer running.
func TestAFailedWriteIsCountedAndTheWriterGoesOn(t *testing.T) {
	out := &sink{fail: true}
	writer := endpointlog.New(out, endpointlog.Options{BatchSize: 2, Interval: time.Hour})
	go writer.Run(context.Background())
	writer.Record(request(200))
	writer.Record(request(200))
	deadline := time.Now().Add(2 * time.Second)
	for writer.Failed() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if writer.Failed() != 2 {
		t.Fatalf("failed = %d, want 2", writer.Failed())
	}
	out.mu.Lock()
	out.fail = false
	out.mu.Unlock()
	writer.Record(request(201))
	writer.Close()
	if out.total() != 1 {
		t.Errorf("after the database came back, written = %d, want 1", out.total())
	}
}

// When the server's context ends, what is queued is still written, in batches,
// with a context of its own.
func TestShutdownWritesWhatIsQueued(t *testing.T) {
	out := &sink{}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 32, BatchSize: 4, Interval: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	// Queued before Run starts, so all ten are waiting when ctx ends.
	for range 10 {
		writer.Record(request(200))
	}
	cancel()
	writer.Run(ctx)
	if out.total() != 10 {
		t.Fatalf("written = %d (%v), want 10", out.total(), out.sizes())
	}
	for _, size := range out.sizes() {
		if size > 4 {
			t.Errorf("a shutdown batch held %d rows, past the batch size", size)
		}
	}
	writer.Close() // after Run returned, Close does not hang
}

// The tick writes a part batch.
func TestTheTickWritesAPartBatch(t *testing.T) {
	out := &sink{}
	writer := endpointlog.New(out, endpointlog.Options{BatchSize: 100, Interval: 10 * time.Millisecond})
	go writer.Run(context.Background())
	defer writer.Close()
	writer.Record(request(200))
	deadline := time.Now().Add(2 * time.Second)
	for out.total() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if out.total() != 1 {
		t.Fatal("the tick did not write the waiting row")
	}
}

type pruner struct {
	mu      sync.Mutex
	cutoffs []time.Time
	batch   int
}

func (p *pruner) PruneEndpointRequests(ctx context.Context, before time.Time, batch int) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cutoffs = append(p.cutoffs, before)
	p.batch = batch
	return 0, nil
}

// Sweep prunes at once, at seven days before now, and stops with ctx.
func TestSweepPrunesPastTheRetentionWindow(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	p := &pruner{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		endpointlog.Sweep(ctx, p, time.Hour, nil, func() time.Time { return now })
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		n := len(p.cutoffs)
		p.mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Sweep did not stop with its context")
	}
	if len(p.cutoffs) != 1 || !p.cutoffs[0].Equal(now.Add(-7*24*time.Hour)) || p.batch <= 0 {
		t.Errorf("cutoffs = %v batch = %d, want one at %v", p.cutoffs, p.batch, now.Add(-7*24*time.Hour))
	}
}

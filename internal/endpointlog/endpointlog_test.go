package endpointlog_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/endpointlog"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// sink keeps every batch it is given; fail makes the next writes fail, and
// lost makes them fail after they were stored; refuse is a pattern the database
// does not take; gate holds writes until it is closed.
type sink struct {
	mu      sync.Mutex
	batches [][]repository.EndpointRequest
	gaps    map[string]int64
	fail    bool
	lost    bool
	refuse  string
	gate    chan struct{}
	entered chan struct{}
}

func (s *sink) set(change func(*sink)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

func (s *sink) EndpointRequestRecorded(_ context.Context, request repository.EndpointRequest) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return false, errors.New("database is gone")
	}
	for _, batch := range s.batches {
		if slices.Contains(batch, request) {
			return true, nil
		}
	}
	return false, nil
}

func (s *sink) RecordEndpointRequestGaps(_ context.Context, gaps []repository.EndpointRequestGap) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errors.New("database is gone")
	}
	if s.gaps == nil {
		s.gaps = map[string]int64{}
	}
	for _, gap := range gaps {
		s.gaps[gap.TenantID+gap.At.Format(" 15:04")] += gap.Requests
	}
	return nil
}

func eventually(t *testing.T, what string, reached func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !reached(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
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
	for _, request := range requests {
		if s.refuse != "" && request.Pattern == s.refuse {
			return fmt.Errorf("insert: %w", gorm.ErrCheckConstraintViolated)
		}
	}
	s.batches = append(s.batches, append([]repository.EndpointRequest(nil), requests...))
	if s.lost {
		s.lost = false
		return errors.New("connection reset before the answer")
	}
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
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 2, BatchSize: 1, Interval: time.Hour, TenantShare: 2})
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
	// The row being written still has its place: it is in memory until the
	// database has it.
	if writer.Dropped() != 9 {
		t.Errorf("dropped = %d, want 9 (10 offered, room for 1 beside the one being written)", writer.Dropped())
	}
	close(out.gate)
	writer.Close()
	if out.total() != 2 {
		t.Errorf("written = %d, want 2", out.total())
	}
	if len(out.gaps) != 1 || out.gaps["t 00:00"] != 9 {
		t.Errorf("gaps = %v, want the 9 dropped told of", out.gaps)
	}
}

// A database that is away loses nothing: the rows wait, in their order, and are
// stored once when it is back, also where the write that failed had gone through.
func TestRowsWaitForADatabaseThatIsAway(t *testing.T) {
	for _, lost := range []bool{false, true} {
		out := &sink{fail: !lost, lost: lost}
		writer := endpointlog.New(out, endpointlog.Options{BatchSize: 2, Interval: 5 * time.Millisecond})
		go writer.Run(context.Background())
		for status := range 5 {
			writer.Record(request(status))
		}
		time.Sleep(20 * time.Millisecond)
		writer.Record(request(5))
		out.set(func(out *sink) { out.fail = false })
		eventually(t, "the rows are stored", func() bool { return out.total() >= 6 })
		writer.Close()
		var stored []int
		for _, batch := range out.batches {
			for _, row := range batch {
				stored = append(stored, row.Status)
			}
		}
		if !slices.Equal(stored, []int{0, 1, 2, 3, 4, 5}) || writer.Dropped() != 0 || writer.Failed() != 0 || len(out.gaps) != 0 {
			t.Errorf("answer lost %v: stored %v, dropped %d, failed %d, gaps %v; want each row once", lost, stored, writer.Dropped(), writer.Failed(), out.gaps)
		}
	}
}

// A row the database refuses is lost alone, and told of.
func TestARefusedRowDoesNotTakeTheOthersWithIt(t *testing.T) {
	out := &sink{refuse: "/bad"}
	writer := endpointlog.New(out, endpointlog.Options{BatchSize: 8, Interval: time.Hour})
	for status := range 20 {
		row := request(status)
		if status == 11 {
			row.Pattern = "/bad"
		}
		writer.Record(row)
	}
	go writer.Run(context.Background())
	writer.Close()
	if out.total() != 19 || writer.Failed() != 1 || out.gaps["t 00:00"] != 1 {
		t.Errorf("stored %d, failed %d, gaps %v; want 19, 1 and the one told of", out.total(), writer.Failed(), out.gaps)
	}
}

// While the writer is behind it moves more with each write.
func TestTheWriterCatchesUpWithLargerWrites(t *testing.T) {
	out := &sink{gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	writer := endpointlog.New(out, endpointlog.Options{BatchSize: 5, Interval: time.Hour, TenantShare: 100})
	go writer.Run(context.Background())
	for range 5 {
		writer.Record(request(200))
	}
	<-out.entered
	for range 52 {
		writer.Record(request(200))
	}
	close(out.gate)
	writer.Close()
	if got := out.sizes(); out.total() != 57 || !slices.Equal(got[:3], []int{5, 20, 20}) {
		t.Errorf("writes = %v, want 5 and then up to 20 at a time", got)
	}
}

// What is left out is counted by tenant and minute, and the count waits for a
// database that is away as the rows do.
func TestWhatIsLeftOutIsToldPerTenantAndMinute(t *testing.T) {
	out := &sink{fail: true}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 8, BatchSize: 1, Interval: 5 * time.Millisecond, TenantShare: 2})
	go writer.Run(context.Background())
	noon := time.Date(2026, 12, 23, 12, 0, 30, 0, time.UTC)
	for minute, count := range map[int]int{0: 5, 1: 3} {
		for range count {
			writer.Record(repository.EndpointRequest{TenantID: "a", At: noon.Add(time.Duration(minute) * time.Minute)})
		}
	}
	for range 3 {
		writer.Record(repository.EndpointRequest{TenantID: "b", At: noon})
	}
	out.set(func(out *sink) { out.fail = false })
	eventually(t, "the counts are stored", func() bool {
		var told int64
		out.set(func(out *sink) { told = out.gaps["a 12:00"] + out.gaps["a 12:01"] + out.gaps["b 12:00"] })
		return told == 7
	})
	writer.Close()
	if writer.Dropped() != 7 || out.gaps["b 12:00"] != 1 || out.total() != 4 {
		t.Errorf("dropped %d, gaps %v, stored %d; want 7, one of b's and 4", writer.Dropped(), out.gaps, out.total())
	}
}

// A database that never answers does not hold the shutdown up for long, and
// Record does not wait for it either.
func TestCloseGivesUpOnADatabaseThatStaysAway(t *testing.T) {
	out := &sink{fail: true}
	writer := endpointlog.New(out, endpointlog.Options{BatchSize: 2, Interval: 5 * time.Millisecond})
	go writer.Run(context.Background())
	for range 7 {
		writer.Record(request(200))
	}
	began := time.Now()
	writer.Close()
	if took := time.Since(began); took > 8*time.Second {
		t.Errorf("Close took %v", took)
	}
	if writer.Failed() != 7 {
		t.Errorf("failed = %d, want the 7 that were not written", writer.Failed())
	}
}

// Every row of many callers at once is stored, while the writer writes.
func TestNothingIsLostUnderConcurrentCallers(t *testing.T) {
	out := &sink{}
	writer := endpointlog.New(out, endpointlog.Options{BatchSize: 50, Interval: time.Millisecond})
	go writer.Run(context.Background())
	var callers sync.WaitGroup
	for caller := range 8 {
		callers.Go(func() {
			for number := range 5000 {
				writer.Record(repository.EndpointRequest{TenantID: fmt.Sprint(caller % 4), Status: caller, DurationMS: int64(number)})
			}
		})
	}
	callers.Wait()
	writer.Close()
	seen := map[repository.EndpointRequest]bool{}
	for _, batch := range out.batches {
		for _, row := range batch {
			seen[row] = true
		}
	}
	if len(seen) != 40000 || out.total() != 40000 || writer.Dropped() != 0 {
		t.Errorf("stored %d rows, %d of them different, dropped %d; want 40000 once each", out.total(), len(seen), writer.Dropped())
	}
}

// The server's shutdown signal does not stop the writer: requests answered
// after it, while the server finishes the ones in flight, are still written,
// with a context of their own, and Close writes what is left in batches.
func TestShutdownStillWritesRequestsAnsweredAfterTheSignal(t *testing.T) {
	out := &sink{}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 32, BatchSize: 4, Interval: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the signal came before any row
	go writer.Run(ctx)
	for range 3 {
		writer.Record(request(200))
	}
	deadline := time.Now().Add(2 * time.Second)
	for out.total() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if out.total() != 3 || writer.Failed() != 0 {
		t.Fatalf("after the signal, written = %d failed = %d, want 3 and 0", out.total(), writer.Failed())
	}
	for range 7 {
		writer.Record(request(200))
	}
	writer.Close()
	if out.total() != 10 || writer.Failed() != 0 {
		t.Fatalf("written = %d (%v) failed = %d, want 10", out.total(), out.sizes(), writer.Failed())
	}
	for _, size := range out.sizes() {
		if size > 4 {
			t.Errorf("a batch held %d rows, past the batch size", size)
		}
	}
	writer.Close() // a second Close does not hang
}

// One tenant's flood fills only its share of the queue; another tenant's
// rows still get in.
func TestOneTenantCannotFillTheQueue(t *testing.T) {
	out := &sink{gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 8, BatchSize: 1, Interval: time.Hour})
	go writer.Run(context.Background())
	writer.Record(request(200))
	<-out.entered // the writer is held in the database
	for range 100 {
		writer.Record(repository.EndpointRequest{TenantID: "flood", Status: 429})
	}
	if writer.Dropped() != 98 {
		t.Fatalf("dropped = %d, want 98: the flood holds a quarter of 8", writer.Dropped())
	}
	writer.Record(repository.EndpointRequest{TenantID: "quiet", Status: 200})
	if writer.Dropped() != 98 {
		t.Fatalf("the quiet tenant's row was dropped")
	}
	close(out.gate)
	writer.Close()
	quiet := 0
	for _, batch := range out.batches {
		for _, row := range batch {
			if row.TenantID == "quiet" {
				quiet++
			}
		}
	}
	if quiet != 1 || out.total() != 4 {
		t.Errorf("written %d rows, %d of the quiet tenant; want 4 and 1", out.total(), quiet)
	}
	// Once written, the flood's share is free again.
	for range 2 {
		writer.Record(repository.EndpointRequest{TenantID: "flood", Status: 429})
	}
	if writer.Dropped() != 98 {
		t.Errorf("the flood's share did not come back after its rows were written")
	}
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

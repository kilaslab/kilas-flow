package endpointlog_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/endpointlog"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// sink keeps every batch it is given, and as PostgreSQL does it numbers rows and
// stores none twice; fail makes the next writes fail, and lost makes them fail
// after they were stored; refuse is a pattern the database does not take; slow
// is the size from which a write never ends in time; gate holds writes until it
// is closed; perWrite is what it says one write should take.
type sink struct {
	mu       sync.Mutex
	batches  [][]repository.EndpointRequest
	stored   map[int64]bool
	numbered int64
	gaps     map[string]int64
	order    []string
	fail     bool
	lost     bool
	refuse   string
	slow     int
	tried    []int
	perWrite int
	gate     chan struct{}
	entered  chan struct{}
}

func (s *sink) set(change func(*sink)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

func (s *sink) EndpointRequestsPerWrite() int {
	if s.perWrite > 0 {
		return s.perWrite
	}
	return 2000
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
	s.order = append(s.order, "gaps")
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
	s.tried = append(s.tried, len(requests))
	if s.fail {
		return errors.New("database is gone")
	}
	if s.slow > 0 && len(requests) >= s.slow {
		s.mu.Unlock()
		<-ctx.Done()
		s.mu.Lock()
		return ctx.Err()
	}
	for _, request := range requests {
		if s.refuse != "" && request.Pattern == s.refuse {
			return fmt.Errorf("insert: %w", gorm.ErrCheckConstraintViolated)
		}
	}
	if s.stored == nil {
		s.stored = map[int64]bool{}
	}
	var batch []repository.EndpointRequest
	for index := range requests {
		if requests[index].ID == 0 {
			s.numbered++
			requests[index].ID = s.numbered
		}
		if !s.stored[requests[index].ID] {
			s.stored[requests[index].ID] = true
			batch = append(batch, requests[index])
		}
	}
	s.batches = append(s.batches, batch)
	s.order = append(s.order, "rows")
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
	out := &sink{perWrite: 20, gate: make(chan struct{}), entered: make(chan struct{}, 1)}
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

// A database that never answers, or never ends a write, does not hold the
// shutdown up for long, and the rows it did not take are told of if it takes
// that.
func TestCloseGivesUpOnADatabaseThatStaysAway(t *testing.T) {
	for name, test := range map[string]struct {
		out  *sink
		told int64
	}{"away": {&sink{fail: true}, 0}, "too slow": {&sink{slow: 1}, 7}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			writer := endpointlog.New(test.out, endpointlog.Options{BatchSize: 2, Interval: 5 * time.Millisecond})
			go writer.Run(context.Background())
			for range 7 {
				writer.Record(request(200))
			}
			began := time.Now()
			writer.Close()
			if took := time.Since(began); took > endpointlog.CloseTimeout+time.Second/2 {
				t.Errorf("Close took %v", took)
			}
			if writer.Failed() != 7 || test.out.gaps["t 00:00"] != test.told {
				t.Errorf("failed = %d, gaps %v; want the 7 that were not written, and %d told of", writer.Failed(), test.out.gaps, test.told)
			}
		})
	}
}

// A write that takes too long is tried again with half the rows, so rows and
// counts are stored on a database that is too slow for a large one.
func TestAWriteThatNeverEndsInTimeIsMadeSmaller(t *testing.T) {
	out := &sink{perWrite: 40, slow: 11}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 60, TenantShare: 60, BatchSize: 10, Interval: time.Millisecond, WriteTimeout: 30 * time.Millisecond})
	for range 65 {
		writer.Record(request(200))
	}
	go writer.Run(context.Background())
	eventually(t, "the rows are stored", func() bool { return out.total() == 60 })
	eventually(t, "the 5 left out are told of", func() bool {
		var told int64
		out.set(func(out *sink) { told = out.gaps["t 00:00"] })
		return told == 5
	})
	out.set(func(out *sink) {
		if !slices.Equal(out.tried[:3], []int{40, 20, 10}) {
			t.Errorf("writes tried = %v, want 40, 20 and then 10", out.tried)
		}
		// Before the rows: that they fail is no reason to keep quiet.
		if out.order[0] != "gaps" {
			t.Errorf("order = %v, want the count of what was left out stored while the rows failed", out.order)
		}
		// Fast again, it goes back to large writes.
		out.slow, out.tried = 0, nil
	})
	for range 3 {
		stored := out.total()
		for range 50 {
			writer.Record(request(200))
		}
		eventually(t, "the next rows are stored", func() bool { return out.total() == stored+50 })
	}
	writer.Close()
	if slices.Max(out.tried) < 20 {
		t.Errorf("writes = %v, want them to grow again", out.tried)
	}
}

// At a stop what was left out before is told of first: should the server be
// killed over the rows, that much is known.
func TestCloseTellsWhatWasLeftOutBeforeItWritesTheRows(t *testing.T) {
	out := &sink{perWrite: 4}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 8, TenantShare: 8, BatchSize: 100, Interval: time.Hour})
	for range 11 {
		writer.Record(request(200))
	}
	go writer.Run(context.Background())
	writer.Close()
	if !slices.Equal(out.order, []string{"gaps", "rows", "rows"}) {
		t.Errorf("order = %v, want the count first", out.order)
	}
	if out.gaps["t 00:00"] != 3 || out.total() != 8 {
		t.Errorf("stored %d, gaps %v; want 8 and the 3 left out", out.total(), out.gaps)
	}
}

// The server's shutdown and then the log's have to end before the container is
// killed.
func TestTheContainerOutlastsTheServerAndTheLog(t *testing.T) {
	compose, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	said := regexp.MustCompile(`(?m)^    stop_grace_period: (\S+)$`).FindSubmatch(compose)
	if said == nil {
		t.Fatal("compose.yaml sets no stop_grace_period")
	}
	grace, err := time.ParseDuration(string(said[1]))
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := config.Load(filepath.Join(t.TempDir(), "absent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if needed := defaults.Server.ShutdownTimeout + endpointlog.CloseTimeout; grace <= needed {
		t.Errorf("stop_grace_period %v is not above the %v a stop may take", grace, needed)
	}
}

// A request answered after Close cannot be written. It is counted, and the
// server's log says so once.
func TestARequestAfterCloseIsCounted(t *testing.T) {
	out := &sink{}
	var said strings.Builder
	writer := endpointlog.New(out, endpointlog.Options{Logger: slog.New(slog.NewTextHandler(&said, nil))})
	go writer.Run(context.Background())
	writer.Close()
	for range 3 {
		writer.Record(request(200))
	}
	if writer.Dropped() != 3 || out.total() != 0 {
		t.Errorf("dropped %d, stored %d; want the 3 counted", writer.Dropped(), out.total())
	}
	if strings.Count(said.String(), "after the shutdown") != 1 {
		t.Errorf("the log says %q, want it told once", said.String())
	}
}

// With too many minutes to keep apart, a workspace's newest count moves along
// with the time: nothing is lost, and what is missing now is not told of as
// missing hours ago.
func TestTooManyMinutesMoveOnWithTheTime(t *testing.T) {
	out := &sink{fail: true}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 1, TenantShare: 1, Interval: time.Hour})
	noon := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	writer.Record(repository.EndpointRequest{TenantID: "queued", At: noon})
	const tenants, minutes = 101, 180
	for minute := range minutes {
		for tenant := range tenants {
			writer.Record(repository.EndpointRequest{TenantID: fmt.Sprint(tenant), At: noon.Add(time.Duration(minute) * time.Minute)})
		}
	}
	out.fail = false
	go writer.Run(context.Background())
	writer.Close()
	perTenant, lastHour := map[string]int64{}, map[string]int64{}
	for key, count := range out.gaps {
		tenant, minute, _ := strings.Cut(key, " ")
		perTenant[tenant] += count
		if minute >= "14:00" {
			lastHour[tenant] += count
		}
	}
	if len(out.gaps) > 10_000 {
		t.Errorf("%d minutes were kept, want no more than 10,000", len(out.gaps))
	}
	for tenant := range tenants {
		if name := fmt.Sprint(tenant); perTenant[name] != minutes || lastHour[name] < 60 {
			t.Fatalf("tenant %s: %d told of, %d in the last hour; want %d and at least 60", name, perTenant[name], lastHour[name], minutes)
		}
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
			row.ID = 0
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
	out := &sink{perWrite: 4}
	writer := endpointlog.New(out, endpointlog.Options{Capacity: 64, BatchSize: 4, Interval: 10 * time.Millisecond})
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
	// The three may still count towards their tenant's share, a quarter of the queue.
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
	eventually(t, "the rows are written", func() bool { return out.total() == 4 })
	// Once written, the flood's share is free again.
	eventually(t, "the flood's share is free", func() bool {
		dropped := writer.Dropped()
		writer.Record(repository.EndpointRequest{TenantID: "flood", Status: 429})
		return writer.Dropped() == dropped
	})
	writer.Close()
	quiet := 0
	for _, batch := range out.batches {
		for _, row := range batch {
			if row.TenantID == "quiet" {
				quiet++
			}
		}
	}
	if quiet != 1 || out.total() != 5 {
		t.Errorf("written %d rows, %d of the quiet tenant; want 5 and 1", out.total(), quiet)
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

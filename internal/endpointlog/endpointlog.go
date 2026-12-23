// Package endpointlog writes the API endpoint request log off the request
// path.
//
// A request is recorded after its answer is written, and the write to the
// database must not add to the caller's latency or fail the request. So
// Record only puts the row in memory; one goroutine writes the rows in
// batches, larger ones while it is behind. Rows stay in memory until the
// database has them, so a database that is away for some seconds costs none.
//
// That memory has a bound, and an endpoint that answers is worth more than a
// complete log of it: past the bound rows are left out. How many, of which
// tenant and in which minute is written beside the log, so whoever reads the
// log is told instead of taking it for whole.
//
// Every tenant's public URLs can be called by anyone, so one tenant's flood
// must not crowd the others out of the log: each tenant may hold at most a
// share of the queue at once, and its rows past that share are left out.
package endpointlog

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// Defaults for a Writer.
const (
	// DefaultCapacity is how many rows wait for the database at most. A row is
	// about 250 bytes, whatever its caller sent, so this is some 30 MB. A
	// tenant's quarter of it is five seconds of 6,000 requests each.
	DefaultCapacity = 1 << 17
	// DefaultBatchSize keeps one write to some 25 milliseconds on SQLite,
	// where everything else that writes waits for it.
	DefaultBatchSize = 500
	DefaultInterval  = time.Second
	// Retention is how long a request stays in the log.
	Retention = 7 * 24 * time.Hour
)

const (
	// catchUpBatches is how many batches one write takes while the writer is
	// behind. On a busy database the wait for a turn is most of a write's time,
	// so what is behind has to move more with each turn.
	catchUpBatches = 4
	writeTimeout   = 10 * time.Second
	retryPause     = time.Second
	// closeTimeout bounds what Close spends on the rows left, and gapsTimeout
	// what it spends on counting those it could not write.
	closeTimeout = 5 * time.Second
	gapsTimeout  = 2 * time.Second
	// maxGaps is how many tenants' minutes are counted apart while the
	// database is away. Past it they are counted by the hour.
	maxGaps = 10_000
)

// Sink is where the log is written.
type Sink interface {
	// RecordEndpointRequests stores all the rows or none.
	RecordEndpointRequests(ctx context.Context, requests []repository.EndpointRequest) error
	// EndpointRequestRecorded reports whether a row is stored: a write whose
	// answer was lost may have gone through.
	EndpointRequestRecorded(ctx context.Context, request repository.EndpointRequest) (bool, error)
	// RecordEndpointRequestGaps adds to the count of rows that were left out.
	RecordEndpointRequestGaps(ctx context.Context, gaps []repository.EndpointRequestGap) error
}

// Options shapes a Writer. Zero values take the defaults.
type Options struct {
	Capacity  int
	BatchSize int
	Interval  time.Duration
	// TenantShare is how many queued rows one tenant may hold at once;
	// zero means a quarter of Capacity.
	TenantShare int
	Logger      *slog.Logger
}

// Writer queues requests and writes them in batches.
type Writer struct {
	sink      Sink
	capacity  int
	batchSize int
	interval  time.Duration
	logger    *slog.Logger
	share     int

	mu sync.Mutex
	// batches are the rows to write, oldest first. All but the last are full,
	// so adding a row never copies those that wait.
	batches [][]repository.EndpointRequest
	queued  int
	pending map[string]int
	gaps    map[gap]int64
	dropped int64
	failed  int64
	// unsure is how many rows the last write sent when it failed, until it is
	// known whether they were stored. Only Run's goroutine reads it.
	unsure int

	kick     chan struct{}
	stopOnce sync.Once
	stop     chan struct{}
	done     chan struct{}
	// limit is what every write runs under; it ends when Close may not wait
	// any longer.
	limit  context.Context
	giveUp context.CancelFunc
}

// gap is one tenant's minute with rows left out.
type gap struct {
	tenant string
	at     time.Time
}

// New builds a Writer. Start it with Run.
func New(sink Sink, options Options) *Writer {
	if options.Capacity <= 0 {
		options.Capacity = DefaultCapacity
	}
	if options.BatchSize <= 0 {
		options.BatchSize = DefaultBatchSize
	}
	if options.Interval <= 0 {
		options.Interval = DefaultInterval
	}
	if options.TenantShare <= 0 {
		options.TenantShare = max(options.Capacity/4, 1)
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	limit, giveUp := context.WithCancel(context.Background())
	return &Writer{
		sink: sink, capacity: options.Capacity, batchSize: options.BatchSize, interval: options.Interval,
		logger: options.Logger, share: options.TenantShare, pending: map[string]int{}, gaps: map[gap]int64{},
		kick: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
		limit: limit, giveUp: giveUp,
	}
}

// Record queues one request. It never waits for the database: with the queue
// full, or its tenant already holding its share of it, the row is left out and
// counted.
func (writer *Writer) Record(request repository.EndpointRequest) {
	// These two are cut from what the caller sent, and would keep all of it in
	// memory while the row waits: a request line can be a megabyte.
	request.Method, request.KeyPrefix = strings.Clone(request.Method), strings.Clone(request.KeyPrefix)
	writer.mu.Lock()
	if writer.queued >= writer.capacity || writer.pending[request.TenantID] >= writer.share {
		writer.dropped++
		writer.missed(request)
		writer.mu.Unlock()
		return
	}
	last := len(writer.batches) - 1
	if last < 0 || len(writer.batches[last]) == cap(writer.batches[last]) {
		writer.batches = append(writer.batches, make([]repository.EndpointRequest, 0, writer.batchSize))
		last++
	}
	writer.batches[last] = append(writer.batches[last], request)
	writer.queued++
	writer.pending[request.TenantID]++
	full := len(writer.batches[last]) == cap(writer.batches[last])
	writer.mu.Unlock()
	if full {
		writer.wake()
	}
}

// missed counts a row that will not be in the log. The caller holds the lock.
func (writer *Writer) missed(request repository.EndpointRequest) {
	key := gap{request.TenantID, request.At.UTC().Truncate(time.Minute)}
	if _, counted := writer.gaps[key]; !counted && len(writer.gaps) >= maxGaps {
		key.at = key.at.Truncate(time.Hour)
	}
	writer.gaps[key]++
}

// Dropped is how many requests were not logged because the queue was full.
func (writer *Writer) Dropped() int64 {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.dropped
}

// Failed is how many requests the database would not take.
func (writer *Writer) Failed() int64 {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.failed
}

// Run writes batches until Close is called, then writes what is still queued
// and returns.
//
// It does not stop when ctx ends: ctx is the server's shutdown signal, and
// the server goes on answering the requests in flight after it, whose rows
// must still be written. Close, deferred until the server has stopped, ends
// Run. ctx's values are kept, its cancellation is not.
func (writer *Writer) Run(ctx context.Context) {
	defer close(writer.done)
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(writer.limit, cancel)()
	ticker := time.NewTicker(writer.interval)
	defer ticker.Stop()
	for {
		tick := false
		select {
		case <-writer.kick:
		case <-ticker.C:
			tick = true
		case <-writer.stop:
			writer.finish(ctx)
			return
		}
		reached := writer.flush(ctx, false)
		if reached && tick {
			// Once: under steady traffic there is always another begun batch.
			if reached = writer.flush(ctx, true); reached {
				writer.recordGaps(ctx)
			}
		}
		if reached {
			continue
		}
		// Nothing is given up for a database that is away: the queue fills.
		pause := time.NewTimer(retryPause)
		select {
		case <-pause.C:
		case <-writer.stop:
		}
		pause.Stop()
		writer.wake()
	}
}

// flush writes the full batches or, with rest set, one write of whatever there
// is, and reports whether the database took them.
func (writer *Writer) flush(ctx context.Context, rest bool) bool {
	for since := time.Now(); ; {
		rows := writer.next(rest)
		if len(rows) == 0 {
			return true
		}
		if !writer.write(ctx, rows) {
			return false
		}
		if rest {
			return true
		}
		// A flood can keep the writer here for as long as it lasts, which is
		// when there are gaps to tell of.
		if time.Since(since) >= writer.interval {
			writer.recordGaps(ctx)
			since = time.Now()
		}
	}
}

// next is what one write takes: full batches, several while the writer is
// behind, and with rest set also the last one as far as it is filled. The rows
// stay queued until they are settled.
func (writer *Writer) next(rest bool) []repository.EndpointRequest {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	count := min(len(writer.batches), catchUpBatches)
	if last := count - 1; last >= 0 && len(writer.batches[last]) < cap(writer.batches[last]) {
		if rest {
			// Cut to what is read here: a row added meanwhile begins a batch of
			// its own.
			writer.batches[last] = writer.batches[last][:len(writer.batches[last]):len(writer.batches[last])]
		} else {
			count--
		}
	}
	if count == 1 {
		return writer.batches[0]
	}
	var rows []repository.EndpointRequest
	for _, batch := range writer.batches[:max(count, 0)] {
		rows = append(rows, batch...)
	}
	return rows
}

// settle takes rows the writer is done with off the queue. They are its oldest.
func (writer *Writer) settle(rows []repository.EndpointRequest) {
	held := map[string]int{}
	for _, row := range rows {
		held[row.TenantID]++
	}
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.queued -= len(rows)
	for tenant, count := range held {
		if writer.pending[tenant] -= count; writer.pending[tenant] <= 0 {
			delete(writer.pending, tenant)
		}
	}
	for left := len(rows); left > 0; {
		first := writer.batches[0]
		if len(first) > left {
			writer.batches[0] = first[left:]
			return
		}
		left -= len(first)
		writer.batches[0] = nil
		writer.batches = writer.batches[1:]
	}
}

// write stores rows in order and settles them, and reports false when the
// database could not be reached, or has no room, for the rest. Rows it refuses
// are narrowed down to the one it will not take, so that one cannot keep the
// others out.
func (writer *Writer) write(ctx context.Context, rows []repository.EndpointRequest) bool {
	if writer.unsure > 0 {
		// The last write failed without a word on whether it went through.
		limited, cancel := context.WithTimeout(ctx, writeTimeout)
		stored, err := writer.sink.EndpointRequestRecorded(limited, rows[0])
		cancel()
		if err != nil {
			return false
		}
		sent := rows[:min(writer.unsure, len(rows))]
		writer.unsure = 0
		if stored {
			writer.settle(sent)
			if rows = rows[len(sent):]; len(rows) == 0 {
				return true
			}
		}
	}
	limited, cancel := context.WithTimeout(ctx, writeTimeout)
	err := writer.sink.RecordEndpointRequests(limited, rows)
	cancel()
	if err == nil {
		writer.settle(rows)
		return true
	}
	if !database.RowRefused(err) {
		writer.unsure = len(rows)
		writer.logger.Warn("endpoint requests could not be logged yet", "count", len(rows), "error", err)
		return false
	}
	if len(rows) == 1 {
		writer.logger.Warn("an endpoint request was not logged", "tenant", rows[0].TenantID, "workflow", rows[0].WorkflowID, "error", err)
		writer.mu.Lock()
		writer.failed++
		writer.missed(rows[0])
		writer.mu.Unlock()
		writer.settle(rows)
		return true
	}
	middle := len(rows) / 2
	return writer.write(ctx, rows[:middle]) && writer.write(ctx, rows[middle:])
}

// recordGaps adds what was left out since the last time to what the log's
// readers are told. A count whose write failed is kept for the next one. Should
// that write have gone through all the same, it is counted twice: the number is
// there to say that rows are missing, and saying none would be the worse error.
func (writer *Writer) recordGaps(ctx context.Context) {
	writer.mu.Lock()
	counted := writer.gaps
	if len(counted) == 0 {
		writer.mu.Unlock()
		return
	}
	writer.gaps = map[gap]int64{}
	writer.mu.Unlock()

	var total int64
	gaps := make([]repository.EndpointRequestGap, 0, len(counted))
	for key, requests := range counted {
		gaps = append(gaps, repository.EndpointRequestGap{TenantID: key.tenant, At: key.at, Requests: requests})
		total += requests
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	if err := writer.sink.RecordEndpointRequestGaps(ctx, gaps); err != nil {
		writer.logger.Warn("the number of endpoint requests left out of the log could not be written yet", "count", total, "error", err)
		writer.mu.Lock()
		defer writer.mu.Unlock()
		for key, requests := range counted {
			writer.gaps[key] += requests
		}
		return
	}
	writer.logger.Warn("endpoint requests were left out of the log", "count", total)
}

// finish writes what is queued for as long as Close may wait, and counts the
// rest as left out.
func (writer *Writer) finish(ctx context.Context) {
	for ctx.Err() == nil {
		rows := writer.next(true)
		if len(rows) == 0 {
			break
		}
		if !writer.write(ctx, rows) {
			select {
			case <-time.After(retryPause / 10):
			case <-ctx.Done():
			}
		}
	}
	writer.mu.Lock()
	left := writer.queued
	for _, batch := range writer.batches {
		for _, row := range batch {
			writer.missed(row)
		}
	}
	writer.failed += int64(left)
	writer.batches, writer.queued, writer.pending = nil, 0, map[string]int{}
	writer.mu.Unlock()
	if left > 0 {
		writer.logger.Warn("endpoint requests were not logged at shutdown", "count", left)
	}
	// Under a limit of its own: the rows may have used up theirs.
	ctx, cancel := context.WithTimeout(context.Background(), gapsTimeout)
	defer cancel()
	writer.recordGaps(ctx)
}

func (writer *Writer) wake() {
	select {
	case writer.kick <- struct{}{}:
	default:
	}
}

// Close stops Run after it has written what is queued, and waits for it, some
// seconds at the most.
func (writer *Writer) Close() {
	writer.stopOnce.Do(func() {
		close(writer.stop)
		time.AfterFunc(closeTimeout, writer.giveUp)
	})
	<-writer.done
}

// Pruner is what Sweep deletes from.
type Pruner interface {
	PruneEndpointRequests(ctx context.Context, before time.Time, batch int) (int64, error)
}

// Sweep deletes requests older than the retention window every interval
// until ctx ends. The first sweep runs at once.
func Sweep(ctx context.Context, pruner Pruner, interval time.Duration, logger *slog.Logger, now func() time.Time) {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if deleted, err := pruner.PruneEndpointRequests(ctx, now().Add(-Retention), 1000); err != nil {
			if ctx.Err() == nil {
				logger.Warn("endpoint request log sweep failed", "error", err)
			}
		} else if deleted > 0 {
			logger.Info("endpoint request log swept", "deleted", deleted)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

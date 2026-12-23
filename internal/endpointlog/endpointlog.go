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
	"errors"
	"log/slog"
	"slices"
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
	// DefaultBatchSize is how many rows are written without waiting for the
	// interval. While the writer is behind, one write takes as many as the
	// database is good for: Sink.EndpointRequestsPerWrite.
	DefaultBatchSize = 500
	DefaultInterval  = time.Second
	// DefaultWriteTimeout is how long one write may take.
	DefaultWriteTimeout = 10 * time.Second
	// Retention is how long a request stays in the log.
	Retention = 7 * 24 * time.Hour
)

const (
	retryPause = time.Second
	// CloseTimeout is the longest Close takes. The server's own shutdown, 15
	// seconds unless configured, comes before it, and the container is killed 20
	// seconds after the signal (stop_grace_period in compose.yaml).
	CloseTimeout = 4 * time.Second
	// gapsTimeout is what Close spends on a write of what was left out, once
	// before the rows and once after them.
	gapsTimeout = time.Second
	// maxGaps is how many tenants' minutes are counted apart while the database
	// is away.
	maxGaps = 10_000
)

// Sink is where the log is written.
type Sink interface {
	// RecordEndpointRequests stores all the rows or none. It may number the rows
	// it is given. A write whose answer was lost may have gone through, or still
	// do so later: given again, with their numbers, its rows are stored once.
	RecordEndpointRequests(ctx context.Context, requests []repository.EndpointRequest) error
	// EndpointRequestsPerWrite is the most rows one write should take.
	EndpointRequestsPerWrite() int
	// RecordEndpointRequestGaps adds to the count of rows that were left out:
	// all of the counts or none.
	RecordEndpointRequestGaps(ctx context.Context, gaps []repository.EndpointRequestGap) error
}

// Options shapes a Writer. Zero values take the defaults.
type Options struct {
	Capacity  int
	BatchSize int
	Interval  time.Duration
	// TenantShare is how many queued rows one tenant may hold at once;
	// zero means a quarter of Capacity.
	TenantShare  int
	WriteTimeout time.Duration
	Logger       *slog.Logger
}

// Writer queues requests and writes them in batches.
type Writer struct {
	sink         Sink
	capacity     int
	batchSize    int
	interval     time.Duration
	writeTimeout time.Duration
	logger       *slog.Logger
	share        int

	mu sync.Mutex
	// batches are the rows that wait, oldest first. All but the last are full,
	// so adding a row never copies those that wait.
	batches [][]repository.EndpointRequest
	// queued and pending count the rows in hand as well: they are in memory
	// until the database has them.
	queued  int
	pending map[string]int
	gaps    map[gap]int64
	// newest is each tenant's latest minute in gaps.
	newest  map[string]time.Time
	dropped int64
	failed  int64
	// closed is set when nothing is written any more, and told once a request
	// after that was logged as lost.
	closed bool
	told   bool

	// hand holds the oldest rows, taken off batches to be written, until the
	// database has them, and perWrite is how many of them one write takes. Only
	// Run's goroutine uses them.
	hand     []repository.EndpointRequest
	perWrite int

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
	if options.WriteTimeout <= 0 {
		options.WriteTimeout = DefaultWriteTimeout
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
		writeTimeout: options.WriteTimeout, logger: options.Logger, share: options.TenantShare,
		pending: map[string]int{}, gaps: map[gap]int64{}, newest: map[string]time.Time{},
		perWrite: sink.EndpointRequestsPerWrite(),
		kick:     make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
		limit: limit, giveUp: giveUp,
	}
}

// Record queues one request. It never waits for the database: with the queue
// full, or its tenant already holding its share of it, the row is left out and
// counted. So is a request answered after Close, by a caller the server's
// shutdown did not wait for.
func (writer *Writer) Record(request repository.EndpointRequest) {
	// These two are cut from what the caller sent, and would keep all of it in
	// memory while the row waits: a request line can be a megabyte.
	request.Method, request.KeyPrefix = strings.Clone(request.Method), strings.Clone(request.KeyPrefix)
	writer.mu.Lock()
	if writer.closed {
		writer.dropped++
		tell := !writer.told
		writer.told = true
		writer.mu.Unlock()
		if tell {
			writer.logger.Warn("requests are still being answered after the shutdown, and are not in the endpoint request log")
		}
		return
	}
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
	writer.addGap(request.TenantID, request.At.UTC().Truncate(time.Minute), 1)
}

// addGap adds to the count of a tenant's minute. With too many minutes counted
// the tenant's newest count moves on to the minute of the new one. It then says
// too much of that minute, but the figures of the last hour never say too
// little. The caller holds the lock.
func (writer *Writer) addGap(tenant string, minute time.Time, requests int64) {
	newest, known := writer.newest[tenant]
	if _, counted := writer.gaps[gap{tenant, minute}]; !counted && known && len(writer.gaps) >= maxGaps {
		if minute.After(newest) {
			requests += writer.gaps[gap{tenant, newest}]
			delete(writer.gaps, gap{tenant, newest})
		} else {
			minute = newest
		}
	}
	writer.gaps[gap{tenant, minute}] += requests
	if !known || minute.After(newest) {
		writer.newest[tenant] = minute
	}
}

// Dropped is how many requests were not logged because the queue was full or
// the writer closed.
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
			reached = writer.flush(ctx, true)
		}
		if tick || !reached {
			// Also when the rows fail: they may be what the database is too slow
			// for.
			writer.recordGaps(ctx)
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
// is, and reports whether the database took them. Once Close is called it leaves
// the rest to finish.
func (writer *Writer) flush(ctx context.Context, rest bool) bool {
	for since := time.Now(); ; {
		select {
		case <-writer.stop:
			return true
		default:
		}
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

// next is what one write takes of the rows in hand. With none in hand it takes
// full batches, as many as go into one write, and with rest set also the last
// one as far as it is filled.
func (writer *Writer) next(rest bool) []repository.EndpointRequest {
	if len(writer.hand) == 0 {
		writer.hand = writer.take(rest)
	}
	return writer.hand[:min(len(writer.hand), writer.perWrite)]
}

// take moves rows from the queue to the writer's hand.
func (writer *Writer) take(rest bool) []repository.EndpointRequest {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	count := min(len(writer.batches), max(writer.sink.EndpointRequestsPerWrite()/writer.batchSize, 1))
	if last := count - 1; !rest && last >= 0 && len(writer.batches[last]) < cap(writer.batches[last]) {
		count--
	}
	if count <= 0 {
		return nil
	}
	rows := slices.Concat(writer.batches[:count]...)
	clear(writer.batches[:count])
	writer.batches = writer.batches[count:]
	return rows
}

// settle takes the first of the rows in hand off the queue: the writer is done
// with them.
func (writer *Writer) settle(rows []repository.EndpointRequest) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.queued -= len(rows)
	for _, row := range rows {
		if writer.pending[row.TenantID]--; writer.pending[row.TenantID] <= 0 {
			delete(writer.pending, row.TenantID)
		}
	}
	writer.hand = writer.hand[len(rows):]
}

// write stores the first of the rows in hand, in order, and settles them. It
// reports false when the database could not be reached, or has no room, for the
// rest. Rows it refuses are narrowed down to the one it will not take, so that
// one cannot keep the others out.
func (writer *Writer) write(ctx context.Context, rows []repository.EndpointRequest) bool {
	began := time.Now()
	limited, cancel := context.WithTimeout(ctx, writer.writeTimeout)
	err := writer.sink.RecordEndpointRequests(limited, rows)
	slow := errors.Is(limited.Err(), context.DeadlineExceeded)
	cancel()
	if err == nil {
		writer.settle(rows)
		if time.Since(began) < writer.writeTimeout/4 {
			writer.perWrite = min(writer.perWrite*2, writer.sink.EndpointRequestsPerWrite())
		}
		return true
	}
	if !database.RowRefused(err) {
		if slow {
			// As many again might take as long again, for ever.
			writer.perWrite = max(len(rows)/2, 1)
		}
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
	writer.gaps, writer.newest = map[gap]int64{}, map[string]time.Time{}
	writer.mu.Unlock()

	var total int64
	gaps := make([]repository.EndpointRequestGap, 0, len(counted))
	for key, requests := range counted {
		gaps = append(gaps, repository.EndpointRequestGap{TenantID: key.tenant, At: key.at, Requests: requests})
		total += requests
	}
	ctx, cancel := context.WithTimeout(ctx, writer.writeTimeout)
	defer cancel()
	if err := writer.sink.RecordEndpointRequestGaps(ctx, gaps); err != nil {
		writer.logger.Warn("the number of endpoint requests left out of the log could not be written yet", "count", total, "error", err)
		writer.mu.Lock()
		defer writer.mu.Unlock()
		for key, requests := range counted {
			writer.addGap(key.tenant, key.at, requests)
		}
		return
	}
	writer.logger.Warn("endpoint requests were left out of the log", "count", total)
}

// finish writes what is queued for as long as Close may wait, and counts the
// rest as left out. What was left out before goes first: it is one small write,
// and a server that is killed over the rows has told of it.
func (writer *Writer) finish(ctx context.Context) {
	limited, cancel := context.WithTimeout(ctx, gapsTimeout)
	writer.recordGaps(limited)
	cancel()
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
	writer.closed = true
	left := writer.queued
	for _, batch := range append(writer.batches, writer.hand) {
		for _, row := range batch {
			writer.missed(row)
		}
	}
	writer.failed += int64(left)
	writer.batches, writer.hand, writer.queued, writer.pending = nil, nil, 0, map[string]int{}
	writer.mu.Unlock()
	if left > 0 {
		writer.logger.Warn("endpoint requests were not logged at shutdown", "count", left)
	}
	// Under a limit of its own: the rows may have used up theirs.
	limited, cancel = context.WithTimeout(context.Background(), gapsTimeout)
	defer cancel()
	writer.recordGaps(limited)
}

func (writer *Writer) wake() {
	select {
	case writer.kick <- struct{}{}:
	default:
	}
}

// Close stops Run after it has written what is queued, and waits for it,
// CloseTimeout at the most.
func (writer *Writer) Close() {
	writer.stopOnce.Do(func() {
		close(writer.stop)
		time.AfterFunc(CloseTimeout-gapsTimeout, writer.giveUp)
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

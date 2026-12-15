// Package endpointlog writes the API endpoint request log off the request
// path.
//
// A request is recorded after its answer is written, and the write to the
// database must not add to the caller's latency or fail the request. So
// Record only puts the row on a bounded queue; one goroutine writes the queue
// in batches. When the database falls behind and the queue is full, rows are
// dropped and counted rather than held: the log is a monitoring aid, and an
// endpoint that answers is worth more than a complete log of it.
//
// Every tenant's public URLs can be called by anyone, so one tenant's flood
// must not crowd the others out of the log: each tenant may hold at most a
// share of the queue at once, and its rows past that share are dropped.
package endpointlog

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// Defaults for a Writer.
const (
	DefaultCapacity  = 4096
	DefaultBatchSize = 200
	DefaultInterval  = time.Second
	// Retention is how long a request stays in the log.
	Retention = 7 * 24 * time.Hour
)

// Sink is where batches are written.
type Sink interface {
	RecordEndpointRequests(ctx context.Context, requests []repository.EndpointRequest) error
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
	queue     chan repository.EndpointRequest
	batchSize int
	interval  time.Duration
	logger    *slog.Logger

	share   int
	mu      sync.Mutex
	pending map[string]int

	dropped atomic.Int64
	failed  atomic.Int64

	stopOnce sync.Once
	stop     chan struct{}
	done     chan struct{}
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
	return &Writer{
		sink: sink, queue: make(chan repository.EndpointRequest, options.Capacity),
		batchSize: options.BatchSize, interval: options.Interval, logger: options.Logger,
		share: options.TenantShare, pending: map[string]int{},
		stop: make(chan struct{}), done: make(chan struct{}),
	}
}

// Record queues one request. It never blocks: a full queue, or a tenant
// already holding its share of it, drops the row.
func (writer *Writer) Record(request repository.EndpointRequest) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.pending[request.TenantID] >= writer.share {
		writer.dropped.Add(1)
		return
	}
	select {
	case writer.queue <- request:
		writer.pending[request.TenantID]++
	default:
		writer.dropped.Add(1)
	}
}

// taken notes that a row left the queue.
func (writer *Writer) taken(request repository.EndpointRequest) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.pending[request.TenantID] <= 1 {
		delete(writer.pending, request.TenantID)
		return
	}
	writer.pending[request.TenantID]--
}

// Dropped is how many requests were not logged because the queue was full.
func (writer *Writer) Dropped() int64 { return writer.dropped.Load() }

// Failed is how many requests were lost to a failed database write.
func (writer *Writer) Failed() int64 { return writer.failed.Load() }

// Run writes batches until Close is called, then writes what is still queued
// and returns.
//
// It does not stop when ctx ends: ctx is the server's shutdown signal, and
// the server goes on answering the requests in flight after it, whose rows
// must still be written. Close, deferred until the server has stopped, ends
// Run. ctx's values are kept, its cancellation is not.
func (writer *Writer) Run(ctx context.Context) {
	defer close(writer.done)
	ctx = context.WithoutCancel(ctx)
	ticker := time.NewTicker(writer.interval)
	defer ticker.Stop()
	batch := make([]repository.EndpointRequest, 0, writer.batchSize)
	var lastDropped int64
	flush := func(ctx context.Context) {
		if len(batch) > 0 {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := writer.sink.RecordEndpointRequests(ctx, batch)
			cancel()
			if err != nil {
				writer.failed.Add(int64(len(batch)))
				writer.logger.Warn("endpoint requests were not logged", "count", len(batch), "error", err)
			}
			batch = batch[:0]
		}
		// Said once per tick at most, with the number since the last time.
		if dropped := writer.dropped.Load(); dropped != lastDropped {
			writer.logger.Warn("endpoint request log queue was full; requests were not logged",
				"dropped", dropped-lastDropped)
			lastDropped = dropped
		}
	}
	for {
		select {
		case request := <-writer.queue:
			writer.taken(request)
			batch = append(batch, request)
			if len(batch) >= writer.batchSize {
				flush(ctx)
			}
		case <-ticker.C:
			flush(ctx)
		case <-writer.stop:
			writer.drain(batch)
			return
		}
	}
}

// drain writes what is batched and queued, with a context of its own: the
// one Run was given may be the one that just ended.
func (writer *Writer) drain(batch []repository.EndpointRequest) {
queued:
	for {
		select {
		case request := <-writer.queue:
			writer.taken(request)
			batch = append(batch, request)
		default:
			break queued
		}
	}
	if len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for start := 0; start < len(batch); start += writer.batchSize {
		end := min(start+writer.batchSize, len(batch))
		if err := writer.sink.RecordEndpointRequests(ctx, batch[start:end]); err != nil {
			writer.failed.Add(int64(end - start))
			writer.logger.Warn("endpoint requests were not logged at shutdown", "count", end-start, "error", err)
		}
	}
}

// Close stops Run after it has written what is queued, and waits for it.
func (writer *Writer) Close() {
	writer.stopOnce.Do(func() { close(writer.stop) })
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

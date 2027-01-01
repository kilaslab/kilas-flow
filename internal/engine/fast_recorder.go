package engine

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

const (
	// fastFlushEvery is the longest a finished fast run waits to be written,
	// and with it about how much a crash can lose.
	fastFlushEvery = 200 * time.Millisecond
	// fastBatchRuns ends a wait early, and bounds one write.
	fastBatchRuns = 250
	// fastBatchBytes does the same for large runs. What is written is held a
	// second and a third time while it is sent, so a batch of many large runs
	// took several times the memory they do.
	fastBatchBytes = 2 << 20
	// fastBacklogBytes and fastBacklogRuns bound what may wait in memory for a
	// slow database. Past either, a finished run keeps its place until there
	// is room, so new requests are refused and no record is dropped.
	fastBacklogBytes = 64 << 20
	fastBacklogRuns  = 10_000
	// fastStoredRuns bounds the ones among them that have a row already. A crash has
	// those run again, and with them what they did, so they are few: a run past that
	// keeps its place until others are written.
	fastStoredRuns   = 50
	fastRetryPause   = time.Second
	fastWriteTimeout = 30 * time.Second
)

// finishedRunStore is the half of a store that writes runs that already ended
// (repository.GORMExecutionStore.RecordFinished).
type finishedRunStore interface {
	RecordFinished(context.Context, []repository.FinishedRun) error
}

// fastRecorder writes finished fast runs, many in one transaction.
type fastRecorder struct {
	store finishedRunStore
	// healthy reports whether the database answers, which tells a run that
	// cannot be written from a database that cannot be reached.
	healthy func(context.Context) bool
	log     *slog.Logger
	// refused, if set, is told of a run the database would not take.
	refused func(repository.FinishedRun, error)

	mu      sync.Mutex
	room    sync.Cond
	pending []pendingRun
	// writing is how many of the first in pending are being written. Each may have
	// its row already.
	writing int
	// prompt is how many of them were stored while they ran. They are written
	// at once, with whatever waits beside them: until then a crash would have
	// them run again.
	prompt int
	bytes  int
	// settled counts the runs that left pending, and wanted is the count a
	// reader of the history waits for.
	settled, wanted uint64
	closed          bool
	kick            chan struct{}
	stop            chan struct{}
	ended           chan struct{}
	// limit is what every write runs under; it ends when close may not wait
	// any longer.
	limit  context.Context
	giveUp context.CancelFunc
	// most is how many bytes may wait, fastBacklogBytes at the most.
	most int
}

type pendingRun struct {
	run  repository.FinishedRun
	size int
	// written is closed once the run is stored, or given up on. Nil when
	// nobody waits for it.
	written chan struct{}
	// done, if set, is called once the run is stored, or given up on.
	done func()
}

func newFastRecorder(store finishedRunStore, healthy func(context.Context) bool, log *slog.Logger, memory *runmemory.Pool) *fastRecorder {
	limit, giveUp := context.WithCancel(context.Background())
	recorder := &fastRecorder{
		store: store, healthy: healthy, log: log, limit: limit, giveUp: giveUp,
		kick: make(chan struct{}, 1), stop: make(chan struct{}), ended: make(chan struct{}),
		most: fastBacklogBytes,
	}
	if limit := memory.Limit(); limit > 0 {
		// The runs in it are small ones, whose data nobody counts.
		recorder.most = int(min(fastBacklogBytes, limit/8))
	}
	recorder.room.L = &recorder.mu
	go recorder.work()
	return recorder
}

// add hands a run over and waits for room when the backlog is full. With now
// set it returns once the run is stored. Neither wait goes on past ctx, which
// ends when a shutdown may wait no longer: the run is in the backlog then, and
// close writes it or counts it as lost.
func (recorder *fastRecorder) add(ctx context.Context, run repository.FinishedRun, now bool) {
	recorder.addThen(ctx, run, now, nil, nil)
}

// addThen is add with something to do once the run is stored, or given up on,
// and reports whether that is so by now. It is not known without now set.
// taken, if set, is called once the run is in the backlog: until then its
// caller holds a place, which bounds how many wait for room.
func (recorder *fastRecorder) addThen(ctx context.Context, run repository.FinishedRun, now bool, taken, done func()) bool {
	entry := pendingRun{run: run, size: sizeOf(run), done: done}
	if now {
		entry.written = make(chan struct{})
	}
	defer context.AfterFunc(ctx, func() {
		recorder.mu.Lock()
		defer recorder.mu.Unlock()
		recorder.room.Broadcast()
	})()
	recorder.mu.Lock()
	// A withdrawal holds nothing, and a sender waits for its no.
	for !recorder.closed && !run.Withdrawn && ctx.Err() == nil && (len(recorder.pending) >= fastBacklogRuns ||
		(entry.prompt() && recorder.prompt >= fastStoredRuns) ||
		(recorder.bytes > 0 && recorder.bytes+entry.size > recorder.most)) {
		recorder.room.Wait()
	}
	recorder.pending = append(recorder.pending, entry)
	recorder.bytes += entry.size
	if entry.prompt() {
		recorder.prompt++
	}
	full := len(recorder.pending) >= fastBatchRuns || recorder.bytes >= fastBatchBytes || entry.prompt()
	recorder.mu.Unlock()
	if full || now {
		recorder.wake()
	}
	if taken != nil {
		taken()
	}
	if now {
		select {
		case <-entry.written:
			return true
		case <-recorder.ended:
		case <-ctx.Done():
		}
	}
	return false
}

func (entry pendingRun) prompt() bool { return entry.run.Record.LeaseOwner != "" }

func (recorder *fastRecorder) wake() {
	select {
	case recorder.kick <- struct{}{}:
	default:
	}
}

// close writes what is left, within ctx, and reports how many runs it could
// not. Every run must have been handed over before.
func (recorder *fastRecorder) close(ctx context.Context) int {
	recorder.mu.Lock()
	if !recorder.closed {
		recorder.closed = true
		close(recorder.stop)
	}
	recorder.room.Broadcast()
	recorder.mu.Unlock()
	select {
	case <-recorder.ended:
	case <-ctx.Done():
	}
	recorder.giveUp()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return len(recorder.pending)
}

func (recorder *fastRecorder) work() {
	defer close(recorder.ended)
	ticker := time.NewTicker(fastFlushEvery)
	defer ticker.Stop()
	for {
		stopping := false
		select {
		case <-ticker.C:
		case <-recorder.kick:
		case <-recorder.stop:
			stopping = true
		}
		for recorder.flush() {
		}
		if stopping {
			return
		}
	}
}

// flush writes one batch and reports whether there may be another. The batch
// stays in the backlog until it is stored, so what a full backlog holds is
// what a crash would lose.
func (recorder *fastRecorder) flush() bool {
	recorder.mu.Lock()
	batch := recorder.nextBatch()
	closed := recorder.closed
	limit := recorder.limit
	if len(batch) == 0 || limit.Err() != nil {
		recorder.mu.Unlock()
		return false
	}
	recorder.writing = len(batch)
	recorder.mu.Unlock()
	settled, reached := recorder.write(limit, batch)
	recorder.mu.Lock()
	for _, entry := range batch[:settled] {
		recorder.bytes -= entry.size
		if entry.prompt() {
			recorder.prompt--
		}
		if entry.written != nil {
			close(entry.written)
		}
	}
	rest, prompt, large := len(recorder.pending)-settled, recorder.prompt > 0, recorder.bytes >= fastBatchBytes
	// A new slice, so the written runs' payloads are not kept alive by the
	// array behind it.
	recorder.pending = append(make([]pendingRun, 0, rest), recorder.pending[settled:]...)
	recorder.settled += uint64(settled)
	recorder.writing = 0
	prompt = prompt || recorder.settled < recorder.wanted
	recorder.room.Broadcast()
	recorder.mu.Unlock()
	for _, entry := range batch[:settled] {
		if entry.done != nil {
			entry.done()
		}
	}
	if reached {
		return rest >= fastBatchRuns || large || prompt || (closed && rest > 0)
	}
	// The database is away or its disk is full. Nothing is dropped for that: the backlog fills,
	// and new requests are turned away while it is full.
	pause := time.NewTimer(fastRetryPause)
	defer pause.Stop()
	if closed {
		pause.Reset(fastRetryPause / 10)
		select {
		case <-pause.C:
		case <-limit.Done():
		}
		return true
	}
	select {
	case <-pause.C:
		return true
	case <-recorder.stop:
		return true
	}
}

// nextBatch is what one write takes: as many of the oldest runs as its bounds
// allow, and always one. The caller holds the lock.
func (recorder *fastRecorder) nextBatch() []pendingRun {
	bytes := 0
	for index, entry := range recorder.pending {
		if bytes += entry.size; index > 0 && (index == fastBatchRuns || bytes > fastBatchBytes) {
			return recorder.pending[:index]
		}
	}
	return recorder.pending
}

// write stores runs in order and reports how many it is done with, and false
// when the database could not be reached, or has no room, for the rest. A run the database
// refuses (its workflow was deleted meanwhile) is logged and passed over, so
// it cannot hold back the runs beside it.
func (recorder *fastRecorder) write(limit context.Context, batch []pendingRun) (int, bool) {
	runs := make([]repository.FinishedRun, len(batch))
	for index, entry := range batch {
		runs[index] = entry.run
	}
	ctx, cancel := context.WithTimeout(limit, fastWriteTimeout)
	err := recorder.store.RecordFinished(ctx, runs)
	cancel()
	if err == nil {
		return len(batch), true
	}
	// A full disk refuses the batch and still answers reads. Part of the batch
	// may fit, so it is split; a run that does not fit alone waits for room.
	full := database.OutOfSpace(err)
	if limit.Err() != nil || (full && len(batch) == 1) || (!full && !recorder.healthy(limit)) {
		recorder.log.Warn("finished runs of fast endpoints could not be written yet", "runs", len(batch), "error", err)
		return 0, false
	}
	if len(batch) == 1 {
		// Once more: a deadlock is refused too, and is over by now.
		ctx, cancel := context.WithTimeout(limit, fastWriteTimeout)
		defer cancel()
		if err = recorder.store.RecordFinished(ctx, runs); err == nil {
			return 1, true
		}
		if recorder.refused != nil {
			recorder.refused(runs[0], err)
		}
		run := batch[0].run.Record
		recorder.log.Error("a finished run of a fast endpoint could not be written",
			"execution", run.ID, "workflow", run.WorkflowID, "tenant", run.TenantID, "error", err)
		return 1, true
	}
	middle := len(batch) / 2
	first, reached := recorder.write(limit, batch[:middle])
	if !reached {
		return first, false
	}
	second, reached := recorder.write(limit, batch[middle:])
	return first + second, reached
}

// sizeOf is about what a run holds in memory.
func sizeOf(run repository.FinishedRun) int {
	size := 1024 + len(run.Record.Input) + len(run.Record.Output) + len(run.Record.Error) + len(run.Record.StaticData)
	for _, node := range run.NodeRuns {
		size += 512 + len(node.Input) + len(node.Output) + len(node.Error) + len(node.Response) + len(node.Console) + len(node.AILog)
	}
	return size
}

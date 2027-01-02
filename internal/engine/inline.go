package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// An inline run is a run somebody waits for, executed by the process that took
// the request instead of by the next free worker.
//
// It is as durable as a queued run, at a fraction of the statements. A run that
// has only computed and read can be lost: its caller gets no answer and asks
// again. So it starts in memory, and is stored right before the first node that
// may do more than that (see effects.go), as a run this process has claimed,
// under a lease. From there on it is an ordinary running execution: if the
// process dies its lease runs out and a worker executes it again, from the
// start, which is what happens to a queued run whose worker died. Its outcome
// is written when it ends, together with what else ended at that moment.
//
// It takes one of the process's places for runs, which it shares with the
// workers, so the server never runs more at once than it was told to. When
// none comes free, or the run may have to be parked, it is queued as before.
// The steps of a run that takes longer than inlineQuiet are stored and
// announced as they happen, so it can be followed and cancelled like any other.

// ErrNotInline is returned for a run that has to be queued. Nothing ran.
var ErrNotInline = errors.New("this run has to be queued")

// ErrNotStored ends a run that would have had an effect next, and refuses one
// that was to be stored first. Nothing was changed.
var ErrNotStored = errors.New("the run could not be stored, so it did not go on")

const (
	// inlineQuiet is how long a run may go on before it is shown.
	inlineQuiet = time.Second
	// inlineStoreRuns bounds how many runs are stored in one statement.
	inlineStoreRuns = 100
	// inlineStoreTimeout bounds that statement, and the look for what became
	// of it. A sender waits for both.
	inlineStoreTimeout = 5 * time.Second
	// workersPlace is whom a worker's place is held for. No tenant has that ID.
	workersPlace = "\x00workers"
)

// inlineStore is the half of a store inline runs need.
type inlineStore interface {
	finishedRunStore
	StoreRunning(ctx context.Context, records []execution.Record, leaseUntil time.Time) (outdated map[string]bool, err error)
	RenewRunning(ctx context.Context, owner string, executionIDs []string, leaseUntil time.Time) (map[string]bool, error)
	HeldRunning(ctx context.Context, owner string, executionIDs []string) (map[string]bool, error)
}

// InlineOptions configures the inline runs of one process.
type InlineOptions struct {
	// Concurrency is how many runs the process may execute at once, its
	// workers' included.
	Concurrency int
	// Wait is how long a request waits for a place before its run is queued;
	// zero is DefaultFastWait.
	Wait time.Duration
	// TenantConcurrency is the tenant's own cap on runs at once; zero is none.
	// A tenant with one has its runs queued: the cap holds across processes,
	// and the queue is where that is counted.
	TenantConcurrency func(ctx context.Context, tenantID string) int
	// Changes is told of every change to a credential or variable, which is
	// used from the next run on then.
	Changes *freshcache.Changes
}

type inlineRuns struct {
	options     InlineOptions
	recorder    *fastRecorder
	leases      *inlineLeases
	variables   *freshcache.Cache[map[string]any]
	credentials *freshcache.Cache[Credential]
	// unstored counts the runs that are in memory only.
	unstored atomic.Int64
}

// EnableInline lets this process execute inline runs. Call it once, before
// Start and the first request, in a process that also runs workers.
func (service *Service) EnableInline(options InlineOptions) error {
	store, ok := service.executions.(inlineStore)
	if !ok {
		return fmt.Errorf("this execution store cannot keep inline runs")
	}
	if options.Concurrency <= 0 {
		return fmt.Errorf("inline runs need a number of places")
	}
	if options.Wait <= 0 {
		options.Wait = DefaultFastWait
	}
	owner, err := workflow.NewID("inline")
	if err != nil {
		return err
	}
	inline := &inlineRuns{
		options:     options,
		recorder:    newFastRecorder(store, service.storeAnswers, service.log, service.memory),
		leases:      newInlineLeases(store, service.workerID+"/"+owner, service.leaseDurationOrDefault(), service.pollIntervalOrDefault(), service.log.Debug),
		variables:   freshcache.New[map[string]any](fastCacheTime, fastCacheEntries).Following(options.Changes),
		credentials: freshcache.New[Credential](fastCacheTime, fastCacheEntries).Following(options.Changes),
	}
	inline.recorder.refused = service.failRefused
	service.inline, service.places = inline, newFastSlots(options.Concurrency)
	service.places.maxOut = service.waitingRuns
	service.places.longerLine(longestWait, service.lifecycle.drainBegun())
	return nil
}

// InlineEnabled reports whether this process executes inline runs.
func (service *Service) InlineEnabled() bool { return service != nil && service.inline != nil }

// inlineRun is one run on its way.
type inlineRun struct {
	*FastRun
	service *Service
	cancel  context.CancelFunc
	trace   *traceWriter

	mu     sync.Mutex
	record execution.Record
	// accepted is set where the caller did not wait for how it ends.
	accepted bool
	// stored is set once the run has a row; its record names the lease then.
	stored bool
	// notStored is why it has none, once something waited for one: the run is
	// over then, whatever its nodes make of the error.
	notStored error
	// placeless is set while it is stored and has no place: it has not started yet.
	placeless bool
	// room is what was reserved for it in the line.
	room int
	// acted is set once it may have had an effect, which must not happen twice.
	acted atomic.Bool
	// counted has the metrics told once that it started.
	counted sync.Once
}

// count tells the metrics of a run that was taken.
func (run *inlineRun) count() {
	if metrics := run.service.metrics; metrics != nil {
		run.counted.Do(func() { metrics.ExecutionStarted(run.record.TenantID, string(run.record.Trigger)) })
	}
}

// StartInline starts binding's workflow on payload in this process. ctx bounds
// only the wait for a place and the reads before the run. ErrNotInline means
// the run has to be queued instead.
//
// accepted is for a caller that is answered as soon as the run is taken, and
// does not ask again: the run is stored before this returns. With no place free it
// waits for one after that, and goes to the queue if its turn is not near. With too
// many that wait like that the caller waits for a moment before it is answered.
func (service *Service) StartInline(ctx context.Context, binding repository.WebhookBinding, payload Payload, accepted bool) (*FastRun, error) {
	inline := service.inline
	if inline == nil {
		return nil, ErrNotInline
	}
	if limit := inline.options.TenantConcurrency; limit != nil && limit(ctx, binding.TenantID) > 0 {
		return nil, ErrNotInline
	}
	record := execution.Record{
		TenantID: binding.TenantID, WorkflowID: binding.WorkflowID, WorkflowVersionID: binding.WorkflowVersionID,
		Status: execution.StatusRunning, Trigger: execution.TriggerWebhook, TriggerNodeID: binding.NodeID,
		Input: payload.Text,
	}
	version, err := service.cachedVersion(ctx, record)
	if err != nil {
		return nil, err
	}
	if version.mayPause(binding.NodeID) {
		return nil, ErrNotInline
	}
	runCtx, finish, ok := service.lifecycle.enter(&service.workers)
	if !ok {
		return nil, ErrStopping
	}
	// Where its turn is near, a request may wait for longer than it may take to be
	// accepted: that is how long the database has.
	line, wait := context.WithoutCancel(ctx), inline.options.Wait
	if accepted {
		line, wait = ctx, 0
	}
	var place *runPlace
	err = service.places.acquire(line, binding.TenantID, binding.WorkflowID, 0, wait)
	room := 0
	if accepted && errors.Is(err, ErrFastBusy) && service.places.roomy() {
		// One with more input goes to the queue, where that is not in memory.
		if input := 2*len(record.Input) + int(runmemory.Unpacked(record.Input)); input <= answeredInput {
			if room = service.places.reserve(binding.WorkflowID, input); room == 0 {
				err = service.places.acquireBriefly(ctx, binding.TenantID, binding.WorkflowID, inline.options.Wait)
			}
		}
	}
	placeless := room > 0
	switch {
	case err == nil:
		place = service.places.placeOf(binding.TenantID, binding.WorkflowID)
		place.text = len(record.Input)
	case placeless:
	default:
		finish()
		if errors.Is(err, ErrFastBusy) {
			err = ErrNotInline
		}
		return nil, err
	}
	release := func() {
		switch {
		case place != nil:
			place.free()
		case placeless:
			service.places.unreserve(room)
		}
		finish()
	}
	record.StartedAt = service.clock().UTC()
	resume, err := service.mintResumeURLs()
	if err == nil {
		record.ID, err = workflow.NewID("exec")
	}
	if err != nil {
		release()
		return nil, err
	}
	account, handed := payload.account(service)
	if !handed {
		release()
		return nil, ErrNotInline
	}
	run := &inlineRun{service: service, record: record, accepted: accepted, placeless: placeless, room: room,
		FastRun: &FastRun{ID: record.ID, payload: payload, answered: make(chan struct{}), done: make(chan struct{})}}
	service.inline.unstored.Add(1)
	runCtx = storesUntil(runCtx, nil)
	cancellable, cancel := context.WithCancel(runmemory.With(runCtx, account))
	run.cancel = cancel
	if accepted {
		if err := run.store(ctx); err != nil {
			defer release()
			service.inline.unstored.Add(-1)
			cancel()
			run.refuse(runCtx, err)
			account.Close()
			return nil, err
		}
	}
	if !run.stored {
		service.unwritten.add(run.FastRun, record.TenantID)
	}
	service.months.started(record.TenantID)
	over := func() {
		account.Close()
		release()
	}
	work := func() { run.work(runmemory.With(runCtx, account), cancellable, version, resume, place, over) }
	if !placeless {
		go work()
		return run.FastRun, nil
	}
	go func() {
		// The room in the line goes back with the wait for a place.
		placeless = false
		if place = run.awaitPlace(runCtx, cancellable, version); place == nil {
			over()
			return
		}
		work()
	}()
	return run.FastRun, nil
}

// awaitPlace is the place of a run that was stored without one. Where its turn does not
// come soon, or the server stops, it goes to the queue and has none. One that is
// cancelled meanwhile, which ends cancellable and not ctx, is over.
func (run *inlineRun) awaitPlace(ctx, cancellable context.Context, version fastVersion) *runPlace {
	service, record := run.service, run.current()
	if service.places.acquireAnswered(cancellable, record.TenantID, record.WorkflowID, run.room, service.inline.options.Wait) == nil {
		place := service.places.placeOf(record.TenantID, record.WorkflowID)
		place.text = len(record.Input)
		run.count()
		return place
	}
	cancelled := func() {
		run.cancel()
		run.settle(ctx, version, Result{}, context.Canceled, nil)
	}
	if cancellable.Err() != nil && ctx.Err() == nil {
		cancelled()
		return nil
	}
	// Before it is queued: a worker here may have it at once.
	run.letGo()
	store, done := context.WithTimeout(context.WithoutCancel(ctx), inlineStoreTimeout)
	defer done()
	back, err := service.executions.PutBack(store, repository.TenantScope{ID: record.TenantID}, record)
	if err == nil && !back {
		// It was cancelled just now, or is another process's, which this leaves alone.
		cancelled()
		return nil
	}
	if err != nil {
		// It is a worker's once its lease has run out.
		service.log.Warn("a run that waited for a place could not be queued yet", "execution", run.ID, "error", err)
	}
	run.cancel()
	run.parked = true
	close(run.done)
	return nil
}

// store gives the run its row and its lease, if it has none yet. It must
// succeed before the run has any effect.
func (run *inlineRun) store(ctx context.Context) error {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.storeLocked(ctx)
}

// beforeEffects is store for a node that is about to have an effect. When it
// fails the run is over: a node can catch the error or carry on past it, and
// the caller would be told that all is well.
func (run *inlineRun) beforeEffects(ctx context.Context) error {
	run.mu.Lock()
	defer run.mu.Unlock()
	err := run.storeLocked(ctx)
	if err == nil {
		run.acted.Store(true)
	}
	if err != nil && ctx.Err() == nil && run.notStored == nil {
		run.notStored = err
		run.cancel()
	}
	return err
}

func (run *inlineRun) storeLocked(ctx context.Context) error {
	if run.stored || run.notStored != nil {
		return run.notStored
	}
	leases := run.service.inline.leases
	record := run.record
	record.LeaseOwner = leases.owner
	if err := leases.store(ctx, record); err != nil {
		return fmt.Errorf("%w: %w", ErrNotStored, err)
	}
	leases.hold(record.ID, run.cancel)
	run.service.inline.unstored.Add(-1)
	run.record, run.stored = record, true
	run.service.unwritten.handedOver(run.FastRun)
	if !run.placeless {
		run.count()
	}
	run.service.activeMu.Lock()
	run.service.active[record.ID] = run.cancel
	run.service.activeMu.Unlock()
	return nil
}

// current is the run's record as it stands, for a reader beside store.
func (run *inlineRun) current() execution.Record {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.record
}

// refusal is why the run was ended before it could be stored, if it was.
func (run *inlineRun) refusal() error {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.notStored
}

func (run *inlineRun) isStored() bool {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.stored
}

// leave has a worker begin the run once its lease has run out. A caller that still
// waits is answered from the row.
func (run *inlineRun) leave() {
	run.letGo()
	run.parked = true
	close(run.done)
}

// letGo ends what store began.
func (run *inlineRun) letGo() {
	run.service.activeMu.Lock()
	delete(run.service.active, run.ID)
	run.service.activeMu.Unlock()
	run.service.inline.leases.drop(run.ID)
}

// show stores the run and has its steps written and announced from here on.
func (run *inlineRun) show(ctx context.Context) bool {
	if err := run.store(ctx); err != nil {
		run.service.log.Warn("a run that takes longer could not be shown", "execution", run.ID, "error", err)
		return false
	}
	run.service.publish(events.Event{
		TenantID: run.record.TenantID, ExecutionID: run.ID, WorkflowID: run.record.WorkflowID,
		Type: events.ExecutionStarted, Status: execution.StatusRunning,
	})
	run.trace.release(run.record)
	return true
}

// work executes the run and hands its outcome over to be written.
func (run *inlineRun) work(ctx, cancellable context.Context, version fastVersion, resume resumeURLs, place *runPlace, release func()) {
	defer release()
	growStack(0)
	ctx = place.with(ctx)
	service := run.service
	defer service.unwritten.handedOver(run.FastRun)
	defer func() {
		if !run.stored {
			service.inline.unstored.Add(-1)
		}
	}()
	defer run.cancel()
	// Counted from here: what it took to store the run is not the workflow's.
	runCtx, endBudget := service.runBudget(cancellable, version.document)
	defer endBudget()
	runCtx = place.during(runCtx)
	run.trace = service.newTraceWriter(runCtx, repository.TenantScope{ID: run.record.TenantID}, run.record, version.document, version.nodeTypes, 0)
	run.trace.held = true
	shown := make(chan bool, 1)
	timer := time.AfterFunc(inlineQuiet, func() {
		visible := false
		defer func() { shown <- visible }()
		_ = panics.Catch(service.log, "showing a run", func() error {
			visible = run.show(runCtx)
			return nil
		}, "execution", run.ID)
	})
	defer service.rescue(run.FastRun, run.record, func(record execution.Record) {
		run.count()
		if !run.stored {
			service.inline.recorder.addThen(ctx, repository.FinishedRun{Record: record, Keep: true}, false, nil, nil)
			return
		}
		defer run.letGo()
		run.fail(ctx, version)
	})

	result, runErr, returned := Result{}, errRunPanicked, false
	// Deferred, because a node can end its goroutine, which no recover stops.
	defer func() {
		if !returned {
			service.logEnded(run.record)
		}
		visible := !timer.Stop() && <-shown
		run.end(ctx, runCtx, version, result, runErr, resume, visible, place)
	}()
	result, runErr = run.execute(runCtx, version, resume)
	returned = true
}

// growStack gives a new goroutine the stack that a run takes, while there is hardly
// anything on the one it has. Otherwise it grows step by step, and is copied each time.
//
//go:noinline
func growStack(at int) byte {
	var room [16 << 10]byte
	return room[at]
}

// fail settles the run's row when its outcome cannot be written there. Left
// running it would be executed again.
func (run *inlineRun) fail(ctx context.Context, version fastVersion) {
	_, _ = run.service.failPersist(context.WithoutCancel(ctx), repository.TenantScope{ID: run.record.TenantID}, run.record, &version.document, errRunPanicked)
}

// end settles the run in the way that suits who has seen it.
func (run *inlineRun) end(ctx, runCtx context.Context, version fastVersion, result Result, runErr error, resume resumeURLs, visible bool, place *runPlace) {
	place.ran(runmemory.From(runCtx).Large())
	if refused := run.refusal(); refused != nil {
		result, runErr = Result{}, refused
	}
	if record := run.current(); hasNotBegun(record, runErr) {
		if run.isStored() {
			run.trace.drain()
			run.cancel()
			run.leave()
			return
		}
		runErr = fmt.Errorf("%w: %w", ErrNotStored, runErr)
	}
	if run.accepted && run.isStored() && run.service.leftToNext(ctx, run.record, runErr, &run.acted) {
		run.trace.drain()
		run.cancel()
		if over, err := run.service.leaveToNext(context.WithoutCancel(ctx), run.current()); over || err != nil {
			if err != nil {
				run.service.log.Error("a run could not be put back into the queue as the server stopped", "execution", run.ID, "error", err)
			}
			run.leave()
			return
		}
	}
	var suspended *SuspendError
	if !visible && errors.As(runErr, &suspended) {
		// Nothing in the workflow said it would wait. It is parked like a
		// queued run, which it has to be first.
		if visible = run.show(context.WithoutCancel(ctx)); !visible {
			runErr = fmt.Errorf("%w: %w", ErrNotStored, errUnconfirmed)
		}
	}
	if !visible && result.memory.much() {
		// Written step by step, as a worker's run is: all of it in one write
		// would take several times the memory.
		visible = run.show(context.WithoutCancel(ctx))
	}
	if visible {
		if runErr == nil || errorWorkflowID(version.document) == "" {
			place.over(result.memory.large())
			ctx = storesUntil(ctx, place.goAway)
		}
		run.trace.drain()
		run.settleShown(ctx, version, result, runErr, resume)
		return
	}
	run.cancel()
	run.settle(ctx, version, result, runErr, place)
}

func (run *inlineRun) execute(ctx context.Context, version fastVersion, resume resumeURLs) (result Result, err error) {
	service, record := run.service, run.current()
	defer service.recoverRun(record, &err)
	if version.refused != nil {
		return Result{}, version.refused
	}
	item, counted, err := run.payload.input(ctx)
	// The request may hold the run for long after its memory was given back.
	run.payload = Payload{}
	if err != nil {
		return Result{}, err
	}
	request := service.newRequest(record, version.document, []string{record.WorkflowID}, resume, run.trace)
	if err := service.beforeSteps(ctx, record, func() (err error) {
		request.Vars, err = service.inline.variables.Get(ctx, rememberedVariables(record.TenantID, request.Execution.FromStaging), func(ctx context.Context) (map[string]any, error) {
			return service.variablesFor(ctx, record.TenantID, request.Execution.FromStaging)
		})
		return err
	}); err != nil {
		return Result{}, err
	}
	request.Input, request.inputCounted, request.TriggerNodeID = item, counted, record.TriggerNodeID
	request.Credentials = &fastCredentials{next: request.Credentials, cache: service.inline.credentials, tenant: record.TenantID, staging: request.Execution.Staging}
	request.BeforeEffects, request.ReportsFailure = run.beforeEffects, errorWorkflowID(version.document) != ""
	watch := request.Events
	request.Events = func(event NodeEvent) {
		if event.Name == ResponseEventName {
			// Whoever waits for it waits here, not in another process.
			if run.refusal() == nil {
				run.respond(event.Detail)
			}
			return
		}
		watch(event)
	}
	if service.binaries != nil {
		request.Binaries = &askingBinaries{BinaryStore: binary.For(service.binaries, record.TenantID, record.ID), ask: func() error { return run.beforeEffects(ctx) }}
	}
	prepared, err := version.prepared(record.TriggerNodeID)
	if err != nil {
		return Result{}, err
	}
	return service.runner.RunPrepared(ctx, prepared, request)
}

// settle hands over the outcome of a run nobody was shown.
func (run *inlineRun) settle(ctx context.Context, version fastVersion, result Result, runErr error, place *runPlace) {
	service := run.service
	outcome := service.outcomeOf(run.record, version, result, runErr, run.stored || !run.hasAnswered(), false)
	defer outcome.saved()
	finished := outcome.finished
	if !finished.Keep && (run.stored || outcome.reports) {
		// It has a row already, or needs one for its error workflow to link to.
		discard := outcome.record.FinishedAt.Add(service.unsavedGrace)
		finished.Keep, finished.DiscardAfter = true, &discard
	}
	run.FastRun.record = outcome.record
	if run.stored {
		run.settleStored(ctx, version, result, runErr, outcome, finished, place)
		return
	}
	if errors.Is(runErr, ErrNotStored) && !run.hasAnswered() {
		run.refused, run.replaced = true, errors.Is(runErr, ErrReplaced)
		close(run.done)
		run.refuse(ctx, runErr)
		return
	}
	run.count()
	if !outcome.reports {
		close(run.done)
	}
	// One with much data keeps its place and its memory until it is written.
	service.inline.recorder.addThen(ctx, finished, outcome.reports || result.memory.large(), nil, nil)
	service.unwritten.handedOver(run.FastRun)
	if outcome.reports {
		// The caller hears of a failure that somebody is told about once it is
		// written.
		close(run.done)
	}
	run.follow(ctx, version, result, runErr, outcome)
}

// refuse gives up on a run that could not be stored, which its caller is told.
// The database can have failed in its answer only, so the row there may be is
// taken back: left there it would run for nobody.
func (run *inlineRun) refuse(ctx context.Context, cause error) {
	service, record := run.service, run.record
	if errors.Is(cause, ErrReplaced) {
		return
	}
	service.log.Error("a run did not go on because it could not be stored", "execution", run.ID, "workflow", record.WorkflowID, "error", cause)
	if !errors.Is(cause, errUnconfirmed) {
		return
	}
	record.LeaseOwner, record.Input = service.inline.leases.owner, nil
	service.inline.recorder.addThen(ctx, repository.FinishedRun{Record: record, Withdrawn: true}, false, nil, nil)
}

// settleStored writes the outcome of a run that has a row, and only then acts
// on it. The row says how the run ended: it may have been cancelled as it did,
// and may be another worker's by now.
func (run *inlineRun) settleStored(ctx context.Context, version fastVersion, result Result, runErr error, outcome runOutcome, finished repository.FinishedRun, place *runPlace) {
	var status execution.Status
	finished.Settled = &status
	finished.Record.StaticData = run.service.leftStaticData(outcome.record, result.StaticData)
	var taken func()
	if place != nil && !outcome.reports && finished.Record.StaticData == nil && (!run.accepted || !run.acted.Load()) {
		// Nothing of the workflow runs any more, so the next run need not wait
		// for the write, only for this one to have room in the backlog. Unless
		// that run is to find what this one leaves, or this one sent or changed
		// something: it does so again if the server dies before the write, and
		// with their callers answered many more would wait for theirs.
		taken = place.free
	}
	if !run.service.inline.recorder.addThen(ctx, finished, true, taken, run.letGo) || status == "" {
		// Not this process's to tell. A caller still waiting is answered from
		// the row, by whoever ends it.
		run.parked = true
		close(run.done)
		return
	}
	if status != outcome.record.Status {
		run.parked = true
		outcome.record.Status, outcome.reports = status, false
	}
	close(run.done)
	run.follow(ctx, version, result, runErr, outcome)
}

// follow is what comes after a run's outcome. A run that was not stored has
// left no static data: that is asked for as an effect is.
func (run *inlineRun) follow(ctx context.Context, version fastVersion, result Result, runErr error, outcome runOutcome) {
	// It is written, and an error workflow asks for memory of its own.
	outcome.saved()
	service, record := run.service, outcome.record
	if run.stored {
		// It was to be seen as running, so whoever looks hears that it ended.
		data := map[execution.Status]json.RawMessage{execution.StatusSucceeded: record.Output, execution.StatusFailed: record.Error}[record.Status]
		service.settled(context.WithoutCancel(ctx), record, version.document.Name, data)
	} else {
		service.logTerminal(context.WithoutCancel(ctx), record, version.document.Name)
	}
	if outcome.reports {
		service.runErrorWorkflow(ctx, repository.TenantScope{ID: record.TenantID}, record, version.document, result, outcome.code, runErr)
	}
}

// settleShown ends a run that was followed as a worker ends one.
func (run *inlineRun) settleShown(ctx context.Context, version fastVersion, result Result, runErr error, resume resumeURLs) {
	defer run.letGo()
	service := run.service
	told := result
	unasked := run.accepted || run.hasAnswered()
	if unasked {
		// Nobody reads how it ended here, so its data need not be made JSON once
		// more: it is when the rows are written.
		told.Output, told.NodeRuns = nil, nil
	}
	outcome := service.outcomeOf(run.record, version, told, runErr, !unasked, true)
	defer outcome.saved()
	run.FastRun.record = outcome.record
	defer close(run.done)
	var suspended *SuspendError
	// Where there is no memory to answer from this copy, the caller is answered
	// from the rows, as after a pause. They say how the run ended.
	run.parked = errors.As(runErr, &suspended) || outcome.unread
	err := panics.Catch(service.log, "settling a run", func() error {
		_, err := service.settleRun(ctx, run.record, version.document, version.nodeTypes, 0, result, runErr, resume, run.trace)
		return err
	}, "execution", run.ID, "workflow", run.record.WorkflowID)
	if errors.Is(err, panics.ErrStopped) {
		run.fail(ctx, version)
	} else if err != nil {
		service.log.Error("an inline run could not be settled", "execution", run.ID, "error", err)
	}
}

// failRefused settles a stored run whose outcome the database would not take,
// as failPersist does: left running it would be executed again, side effects
// included, to fail at the same write.
func (service *Service) failRefused(run repository.FinishedRun, cause error) {
	record := run.Record
	if record.LeaseOwner == "" || run.Withdrawn {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), fastWriteTimeout)
	defer cancel()
	_, _ = service.failPersist(ctx, repository.TenantScope{ID: record.TenantID}, record, nil, cause)
}

// askingBinaries stores the run before its first file.
type askingBinaries struct {
	BinaryStore
	ask func() error
}

func (binaries *askingBinaries) Put(name, mediaType string, body io.Reader) (workflow.BinaryRef, error) {
	if err := binaries.ask(); err != nil {
		return workflow.BinaryRef{}, err
	}
	return binaries.BinaryStore.Put(name, mediaType, body)
}

// inlineLeases stores inline runs and keeps their leases, for all of the
// process's runs together: they share one owner.
type inlineLeases struct {
	runs  inlineStore
	owner string
	lease time.Duration
	poll  time.Duration
	debug func(string, ...any)

	mu   sync.Mutex
	held map[string]heldRun
	// until is when the oldest lease runs out, by the wall clock.
	until   time.Time
	waiting []*storing
	busy    bool
	watched bool
}

type heldRun struct {
	since  time.Time
	cancel context.CancelFunc
}

type storing struct {
	record execution.Record
	done   chan error
}

func newInlineLeases(runs inlineStore, owner string, lease, poll time.Duration, debug func(string, ...any)) *inlineLeases {
	return &inlineLeases{runs: runs, owner: owner, lease: lease, poll: poll, debug: debug, held: map[string]heldRun{}}
}

// store writes a run's row beside those of the runs that ask at the same time.
// It is done or it is not by the time store returns, whatever became of ctx.
func (leases *inlineLeases) store(ctx context.Context, record execution.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entry := &storing{record: record, done: make(chan error, 1)}
	leases.mu.Lock()
	leases.waiting = append(leases.waiting, entry)
	if !leases.busy {
		leases.busy = true
		go leases.write()
	}
	leases.mu.Unlock()
	select {
	case err := <-entry.done:
		return err
	case <-ctx.Done():
	}
	leases.mu.Lock()
	before := len(leases.waiting)
	leases.waiting = slices.DeleteFunc(leases.waiting, func(other *storing) bool { return other == entry })
	begun := len(leases.waiting) == before
	leases.mu.Unlock()
	if begun {
		return <-entry.done
	}
	return ctx.Err()
}

// ErrReplaced is a run of a version that is not the active one any more, or of
// a workflow that was switched off or deleted: a deployment came in between.
// The queue does not take it either.
var ErrReplaced = errors.New("the workflow is no longer active in this version")

// errUnconfirmed is a run of which nobody knows whether it was stored.
var errUnconfirmed = errors.New("whether it was stored is not known")

func (leases *inlineLeases) write() {
	for {
		leases.mu.Lock()
		batch := leases.waiting[:min(len(leases.waiting), inlineStoreRuns)]
		leases.waiting = slices.Clone(leases.waiting[len(batch):])
		leases.busy = len(batch) > 0
		leases.mu.Unlock()
		if len(batch) == 0 {
			return
		}
		records := make([]execution.Record, len(batch))
		for index, entry := range batch {
			records[index] = entry.record
		}
		answers := leases.insert(records)
		for index, entry := range batch {
			entry.done <- answers[index]
		}
	}
}

// insert stores runs together, and says for each why it is not stored. When the
// database refuses the data of one, each is tried alone; when it is slow, full
// or away, that would only have their senders wait in line.
func (leases *inlineLeases) insert(records []execution.Record) []error {
	answers := make([]error, len(records))
	ctx, cancel := context.WithTimeout(context.Background(), inlineStoreTimeout)
	outdated, err := leases.runs.StoreRunning(ctx, records, time.Now().Add(leases.lease))
	cancel()
	if err != nil && len(records) > 1 && database.RowRefused(err) {
		for index := range records {
			answers[index] = leases.insert(records[index : index+1])[0]
		}
		return answers
	}
	var held map[string]bool
	if err != nil {
		if held = leases.confirm(records); held == nil {
			err = fmt.Errorf("%w: %w", errUnconfirmed, err)
		}
	}
	for index, record := range records {
		_, stored := held[record.ID]
		switch {
		case outdated[record.ID]:
			answers[index] = ErrReplaced
		case !stored:
			answers[index] = err
		}
	}
	return answers
}

// confirm asks which of the runs are stored after all: an insert can have
// succeeded with only its answer lost. It returns nil when that cannot be
// known.
func (leases *inlineLeases) confirm(records []execution.Record) map[string]bool {
	ids := make([]string, len(records))
	for index, record := range records {
		ids[index] = record.ID
	}
	ctx, cancel := context.WithTimeout(context.Background(), inlineStoreTimeout)
	defer cancel()
	held, err := leases.runs.HeldRunning(ctx, leases.owner, ids)
	if err != nil {
		return nil
	}
	return held
}

func (leases *inlineLeases) hold(executionID string, cancel context.CancelFunc) {
	leases.mu.Lock()
	defer leases.mu.Unlock()
	if len(leases.held) == 0 {
		leases.until = time.Now().Add(leases.lease)
	}
	leases.held[executionID] = heldRun{since: time.Now(), cancel: cancel}
	if !leases.watched {
		leases.watched = true
		go leases.watch()
	}
}

func (leases *inlineLeases) drop(executionID string) {
	leases.mu.Lock()
	defer leases.mu.Unlock()
	delete(leases.held, executionID)
}

// watch renews the leases and notices cancellations, while any run is held.
// Most runs are over before it looks for the first time.
func (leases *inlineLeases) watch() {
	ticker := time.NewTicker(leases.poll)
	defer ticker.Stop()
	for range ticker.C {
		leases.mu.Lock()
		if len(leases.held) == 0 {
			leases.watched = false
			leases.mu.Unlock()
			return
		}
		ids := leases.olderThan(leases.poll)
		overdue := time.Until(leases.until.Round(0)) < leases.lease*2/3
		leases.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var err error
		if overdue {
			err = leases.renew(ctx)
		} else if len(ids) > 0 {
			var held map[string]bool
			if held, err = leases.runs.HeldRunning(ctx, leases.owner, ids); err == nil {
				leases.settle(ids, held)
			}
		}
		cancel()
		if err != nil {
			leases.debug("the leases of inline runs could not be checked", "error", err)
		}
	}
}

// olderThan is the runs held for at least age. The caller holds the lock.
func (leases *inlineLeases) olderThan(age time.Duration) []string {
	var ids []string
	for id, run := range leases.held {
		if time.Since(run.since) >= age {
			ids = append(ids, id)
		}
	}
	return ids
}

func (leases *inlineLeases) renew(ctx context.Context) error {
	leases.mu.Lock()
	before := time.Now()
	ids := slices.Collect(maps.Keys(leases.held))
	leases.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	until := before.Add(leases.lease)
	held, err := leases.runs.RenewRunning(ctx, leases.owner, ids, until)
	if err != nil {
		return err
	}
	leases.mu.Lock()
	leases.until = until
	leases.mu.Unlock()
	leases.settle(ids, held)
	return nil
}

// renewOverdue is renewOverdueLeases for the inline runs.
func (leases *inlineLeases) renewOverdue(ctx context.Context) error {
	leases.mu.Lock()
	overdue := len(leases.held) > 0 && time.Until(leases.until.Round(0)) < leases.lease/2
	leases.mu.Unlock()
	if !overdue {
		return nil
	}
	if err := leases.renew(ctx); err != nil {
		return fmt.Errorf("renew the leases of inline runs: %w", err)
	}
	return nil
}

// settle stops the runs that are to be cancelled, and those another worker
// has: every node one of them still executed would happen twice.
func (leases *inlineLeases) settle(ids []string, held map[string]bool) {
	leases.mu.Lock()
	defer leases.mu.Unlock()
	for _, id := range ids {
		cancelling, mine := held[id]
		if run, running := leases.held[id]; running && (cancelling || !mine) {
			run.cancel()
		}
	}
}

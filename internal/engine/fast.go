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
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A fast run is an API endpoint's run that this process executes at once,
// while the caller waits, instead of queueing it.
//
// A queued run is written before it starts and after every step, so another
// worker can take it over. That is what makes it survive a crash, and it is
// some fifty statements around a workflow that may send one. A fast run gives
// that up: it starts from a compiled workflow in memory, answers, and is
// written once, after it ended, together with the runs that ended beside it.
// If the process dies, the requests in flight are lost and so is what had not
// been written yet (fastFlushEvery). The author chooses it for each endpoint.
//
// Everything that protects the server or another tenant is what it is for a
// queued run: the request went through the same gates, the nodes run under the
// same limits, sandbox, egress policy and tenant-scoped credentials, and the
// run counts toward the tenant's concurrency and usage.

// ErrStopping is returned for a run this process no longer starts, because it
// is shutting down. Nothing ran.
var ErrStopping = errors.New("this server is shutting down")

// errFastWait is what a fast run that reaches a pause fails with. Activation
// refuses the nodes that always pause; this is for one that does so only for
// some input.
var errFastWait = errors.New("this node waits, which a fast endpoint cannot do: its run is never parked. Set the API Endpoint's Execution to Durable")

const (
	// DefaultFastConcurrency is how many fast runs one process executes at once.
	DefaultFastConcurrency = 32
	// DefaultFastWait is how long a request may wait for a place.
	DefaultFastWait = time.Second
	// fastCacheTime is how old a compiled workflow, the variables and the
	// credentials of a fast run may be before they are read again; a change is
	// in use within twice that. A new version of the workflow is used at once
	// whatever this says: its ID is part of what is asked for.
	fastCacheTime = time.Second
	// fastCacheEntries bounds each cache; a full one starts over.
	fastCacheEntries = 1000
)

// FastOptions configures the fast runs of one process.
type FastOptions struct {
	// Concurrency is how many run at once; zero is DefaultFastConcurrency.
	Concurrency int
	// Wait is how long a request waits for a place; zero is DefaultFastWait.
	Wait time.Duration
	// TenantConcurrency is the tenant's own cap on runs at once; zero is none.
	TenantConcurrency func(ctx context.Context, tenantID string) int
	// Changes is InlineOptions.Changes.
	Changes *freshcache.Changes
}

// fastRuns is a process's side of fast endpoints.
type fastRuns struct {
	options     FastOptions
	slots       *fastSlots
	recorder    *fastRecorder
	variables   *freshcache.Cache[map[string]any]
	credentials *freshcache.Cache[Credential]
	running     atomic.Int64
}

type fastVersion struct {
	document  workflow.Document
	ir        workflow.IR
	nodeTypes map[string]string
	saving    workflow.ExecutionSaving
	// pauses is whether a node of it may park a run; see mayPause.
	pauses bool
	// refused is why the version does not compile any more: a node that was
	// removed, or that the tenant may no longer use. Its runs fail with it.
	refused error
	// plans has it ready to run.
	plans *preparedVersions
	// bytes is about what it takes in memory.
	bytes int64
}

// mayPause is whether a run that starts at a trigger may be parked. A workflow
// with several triggers is kept once, so this is asked for each run.
func (version fastVersion) mayPause(triggerNodeID string) bool {
	return version.pauses && workflow.MayPause(version.ir, triggerNodeID)
}

// What a step and a connection of a compiled workflow take beside what the author
// wrote in them.
const (
	compiledStep       = 3 << 10
	compiledConnection = 300
)

// newVersion is document as it runs: ir and refused are what came of compiling it.
func newVersion(document workflow.Document, ir workflow.IR, refused error) fastVersion {
	types := make(map[string]string, len(document.Nodes))
	// The steps to run have their own maps and lists, and share their texts with
	// the document.
	steps := make([]workflow.Item, 0, 2*len(document.Nodes))
	for _, node := range document.Nodes {
		types[node.ID] = node.Type
		steps = append(steps, workflow.Item{JSON: node.Parameters}, workflow.Item{JSON: node.Settings})
	}
	return fastVersion{
		document: document, ir: ir, nodeTypes: types, refused: refused, plans: &preparedVersions{},
		pauses: workflow.HasPauses(ir), saving: workflow.ReadExecutionSaving(document.Settings),
		bytes: runmemory.Size(document) + runmemory.Copied(steps) +
			int64(len(document.Nodes))*compiledStep + int64(len(document.Connections))*compiledConnection +
			preparedBytes(ir),
	}
}

// Payload is what a run starts from: the item its trigger made, as the text
// that is stored. Item is that text read back, if the caller has it already,
// and is the run's from then on. Nil has the engine read it, which for a large
// body took as long as reading the request did.
type Payload struct {
	Text json.RawMessage
	Item map[string]any
	// Body is the memory of the two, which is the run's once it has started. Nil
	// for a small one.
	Body *runmemory.Body
	// counted is set once the run has it.
	counted bool
}

func (payload Payload) item() (workflow.Item, error) {
	if payload.Item != nil {
		return workflow.Item{JSON: payload.Item}, nil
	}
	return inputItem(payload.Text)
}

// FastRun is a fast run a request waits for.
type FastRun struct {
	ID       string
	payload  Payload
	answered chan struct{}
	answer   json.RawMessage
	once     sync.Once
	done     chan struct{}
	record   execution.Record
	parked   bool
	refused  bool
	replaced bool
	// place is set for a fast run that leaves its place while it waits for a service.
	place *runPlace
}

// Answered is closed when a Respond to Webhook node answered the caller, with
// Answer, which may be long before the run ends.
func (run *FastRun) Answered() <-chan struct{} { return run.answered }

// Answer is what the node answered. Read it once Answered is closed.
func (run *FastRun) Answer() json.RawMessage { return run.answer }

// Done is closed when the run has ended.
func (run *FastRun) Done() <-chan struct{} { return run.done }

// Record is the ended run with its node runs. Read it once Done is closed.
func (run *FastRun) Record() execution.Record { return run.record }

// Parked reports that the run did not end but waits for something, and is the
// queue's from here on. Read it once Done is closed. A fast run never is.
func (run *FastRun) Parked() bool { return run.parked }

// Refused reports that the run could not be stored when it had to be, so it did
// not go on. It changed nothing and has no record, like a request the queue
// did not take. Read it once Done is closed.
func (run *FastRun) Refused() bool { return run.refused }

// Replaced reports that it was refused because its version is not the active one
// any more: the same request can be run on the one that is. Read it once Done
// is closed.
func (run *FastRun) Replaced() bool { return run.replaced }

// EnableFast lets this process execute fast runs. Call it once, before the
// first request, in a process that also runs workers; without it StartFast
// reports that the run has to be queued.
func (service *Service) EnableFast(options FastOptions) error {
	store, ok := service.executions.(finishedRunStore)
	if !ok {
		return fmt.Errorf("this execution store cannot record finished runs")
	}
	if options.Concurrency <= 0 {
		options.Concurrency = DefaultFastConcurrency
	}
	if options.Wait <= 0 {
		options.Wait = DefaultFastWait
	}
	service.fast = &fastRuns{
		options: options, slots: newFastSlots(options.Concurrency),
		recorder:    newFastRecorder(store, service.storeAnswers, service.log, service.memory),
		variables:   freshcache.New[map[string]any](fastCacheTime, fastCacheEntries).Following(options.Changes),
		credentials: freshcache.New[Credential](fastCacheTime, fastCacheEntries).Following(options.Changes),
	}
	service.fast.slots.maxOut = service.waitingRuns
	service.fast.slots.longerLine(longestWaitFast, service.lifecycle.drainBegun())
	return nil
}

// FastEnabled reports whether this process executes fast runs.
func (service *Service) FastEnabled() bool { return service != nil && service.fast != nil }

// storeAnswers asks the database something small.
func (service *Service) storeAnswers(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, _, err := service.executions.ExecutionState(ctx, repository.TenantScope{ID: "-"}, "-")
	return err == nil || errors.Is(err, repository.ErrNotFound)
}

// StartFast starts binding's workflow on payload in this process. ctx bounds
// only the wait for a place and the reads before the run; the run itself goes
// on whatever becomes of the caller, as a queued one does.
func (service *Service) StartFast(ctx context.Context, binding repository.WebhookBinding, payload Payload) (*FastRun, error) {
	fast := service.fast
	if fast == nil {
		return nil, fmt.Errorf("fast runs are not enabled in this process")
	}
	runCtx, finish, ok := service.lifecycle.enter(&service.workers)
	if !ok {
		return nil, ErrStopping
	}
	limit := 0
	if fast.options.TenantConcurrency != nil {
		limit = fast.options.TenantConcurrency(ctx, binding.TenantID)
	}
	if err := fast.slots.acquire(ctx, binding.TenantID, binding.WorkflowID, limit, fast.options.Wait); err != nil {
		finish()
		return nil, err
	}
	place := fast.slots.placeOf(binding.TenantID, binding.WorkflowID)
	place.text = len(payload.Text)
	release := func() {
		place.free()
		finish()
	}
	record := execution.Record{
		TenantID: binding.TenantID, WorkflowID: binding.WorkflowID, WorkflowVersionID: binding.WorkflowVersionID,
		Status: execution.StatusRunning, Trigger: execution.TriggerWebhook, TriggerNodeID: binding.NodeID,
		Input: payload.Text, StartedAt: service.clock().UTC(),
	}
	version, err := service.cachedVersion(ctx, record)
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
		return nil, ErrFastBusy
	}
	run := &FastRun{ID: record.ID, payload: payload, answered: make(chan struct{}), done: make(chan struct{})}
	if service.metrics != nil {
		service.metrics.ExecutionStarted(record.TenantID, string(record.Trigger))
	}
	service.unwritten.add(run, record.TenantID)
	service.months.started(record.TenantID)
	if limit <= 0 {
		// Of a tenant that may have so many runs at once each counts, waiting or not.
		run.place = place
	}
	go service.runFast(place.with(runmemory.With(runCtx, account)), run, record, version, func() {
		account.Close()
		release()
	})
	return run, nil
}

// cachedVersion is the version record runs, compiled, from memory when it was
// read a moment ago.
func (service *Service) cachedVersion(ctx context.Context, record execution.Record) (fastVersion, error) {
	return service.versions.Get(ctx, record.TenantID+"\x00"+record.WorkflowVersionID, func(ctx context.Context) (fastVersion, error) {
		document, err := service.executions.RanDocument(ctx, repository.TenantScope{ID: record.TenantID}, record)
		if err != nil {
			if !errors.Is(err, repository.ErrNotFound) {
				err = fmt.Errorf("%w: %w", repository.ErrUnavailable, err)
			}
			return fastVersion{}, fmt.Errorf("read the workflow: %w", err)
		}
		ir, refused := service.compile(record, document)
		return newVersion(document, ir, refused), nil
	})
}

// runFast executes a run to its end and hands its record over to be written.
func (service *Service) runFast(ctx context.Context, run *FastRun, record execution.Record, version fastVersion, release func()) {
	defer release()
	defer service.unwritten.handedOver(run)
	service.fast.running.Add(1)
	defer service.fast.running.Add(-1)
	defer service.rescue(run, record, func(record execution.Record) {
		service.fast.recorder.add(ctx, repository.FinishedRun{Record: record, Keep: true}, false)
	})

	left := &leftBehind{}
	result, runErr, returned := Result{}, errRunPanicked, false
	// Deferred, because a node can end its goroutine, which no recover stops.
	defer func() {
		if !returned {
			service.logEnded(record)
		}
		service.settleFast(ctx, run, record, version, result, runErr, left)
	}()
	result, runErr = service.executeFast(ctx, run, record, version, left)
	returned = true
}

// settleFast tells the caller how the run ended and hands its record over.
func (service *Service) settleFast(ctx context.Context, run *FastRun, record execution.Record, version fastVersion, result Result, runErr error, left *leftBehind) {
	outcome := service.outcomeOf(record, version, result, runErr, !run.hasAnswered(), false)
	record, finished := outcome.record, outcome.finished
	if finished.Keep {
		finished.CustomData = left.customData
	} else if outcome.reports || left.stored.Load() {
		// What the run stored is deleted with its row, and its error workflow
		// links to it, so it gets one, for as long as any other run that is
		// not kept.
		discard := record.FinishedAt.Add(service.unsavedGrace)
		finished.Keep, finished.DiscardAfter, finished.CustomData = true, &discard, left.customData
	}
	// What follows settles the run and must happen even when a shutdown has
	// ended ctx, as in runOnce.
	settle := context.WithoutCancel(ctx)
	// Before a caller without a Respond node is answered, so that its next
	// request finds what this one remembered.
	service.saveStaticData(settle, record, result.StaticData)
	run.record = record
	close(run.done)

	// A full backlog holds this run, and with it its place, until the database
	// has caught up. An error workflow reads the run it reports, so that one
	// is written first.
	service.fast.recorder.add(ctx, finished, outcome.reports || result.memory.large())
	outcome.saved()
	service.unwritten.handedOver(run)
	service.logTerminal(settle, record, version.document.Name)
	if outcome.reports {
		service.runErrorWorkflow(ctx, repository.TenantScope{ID: record.TenantID}, record, version.document, result, outcome.code, runErr)
	}
}

// runOutcome is how a run ended, as it is told and as it is written.
type runOutcome struct {
	record   execution.Record
	finished repository.FinishedRun
	// code is the error code of a run that failed.
	code string
	// reports is whether its error workflow is told.
	reports bool
	// saved is called once the run is written.
	saved func()
	// unread is set where there was no memory for the record's data.
	unread bool
}

// outcomeOf is the outcome of a run that this process executed, whose node
// runs are written with it. rows asks for them even if the run is not kept:
// they are what a caller without a Respond node is answered from.
//
// stored says that the run is written step by step, so that only the caller
// needs them.
func (service *Service) outcomeOf(record execution.Record, version fastVersion, result Result, runErr error, rows, stored bool) runOutcome {
	outcome := runOutcome{}
	finishedAt := service.clock().UTC()
	record.FinishedAt = &finishedAt
	encoder := &execution.ItemEncoder{}
	// A node produced something JSON cannot carry, such as a NaN. The run
	// fails as failPersist fails a queued one, with no error workflow.
	unstorable := func(cause error) {
		record.Status, record.Output, outcome.reports = execution.StatusFailed, json.RawMessage("null"), false
		record.Error = structuredError("execution.persist_failed", cause)
	}
	saved, refused := result.memory.whole(result, rows || !stored, !stored)
	outcome.saved = saved
	if refused != nil {
		outcome.unread = true
		// The steps are kept without their data, and so say how far it got. They
		// are the caller's as well, who may still have to store them.
		result.NodeRuns = slices.Clone(result.NodeRuns)
		for index := range result.NodeRuns {
			result.NodeRuns[index].Input, result.NodeRuns[index].Output = nil, nil
		}
		unstorable(refused)
	} else if runErr != nil {
		record.Status, outcome.code = failureOf(result, runErr)
		record.Error = structuredError(outcome.code, runErr)
		outcome.reports = record.Status == execution.StatusFailed && errorWorkflowID(version.document) != ""
	} else if output, err := encoded(service, record, "encoding a run's output", func() (execution.Redacted, error) {
		return encoder.Outputs(result.Output)
	}); err != nil {
		unstorable(fmt.Errorf("marshal execution output: %w", err))
	} else {
		record.Status = execution.StatusSucceeded
		record.SetRedactedOutput(output)
		record.Error = json.RawMessage("null")
	}
	finished := repository.FinishedRun{Keep: keepsRun(record, version.saving), Nodes: len(result.NodeRuns)}
	if rows || (finished.Keep || outcome.reports) && !stored {
		record.NodeRuns = make([]execution.NodeRun, 0, len(result.NodeRuns))
		for index := range result.NodeRuns {
			built, err := encoded(service, record, "encoding a node's items", func() ([]traceRow, error) {
				return service.traceRows(record, version.nodeTypes, index, result.NodeRuns[index:index+1], encoder)
			})
			if err != nil {
				// The other nodes are stored without it, as a run saved step by
				// step has them by then.
				unstorable(err)
				finished.Nodes--
				finished.Keep = true
				continue
			}
			record.NodeRuns = append(record.NodeRuns, built[0].run)
		}
	} else {
		for _, node := range result.NodeRuns {
			if len(node.AILog) > 0 {
				finished.AILogs = append(finished.AILogs, node.AILog)
			}
		}
	}
	finished.Record, finished.NodeRuns = record, record.NodeRuns
	outcome.record, outcome.finished = record, finished
	return outcome
}

// encoded is what a node put out as JSON. A value writes itself, by a method
// of its type, and what a custom node has there may panic: that is an output
// that cannot be stored, like any other.
func encoded[Value any](service *Service, record execution.Record, doing string, encode func() (Value, error)) (value Value, err error) {
	defer func() {
		if panicked := recover(); panicked != nil {
			panics.Log(service.log, doing, panicked, "execution", record.ID, "workflow", record.WorkflowID)
			err = errRunPanicked
		}
	}()
	return encode()
}

// recoverRun turns a panic into the failure of the run it happened in, which
// no lease would have another worker find.
func (service *Service) recoverRun(record execution.Record, err *error) {
	if value := recover(); value != nil {
		panics.Log(service.log, "a run", value, "execution", record.ID, "workflow", record.WorkflowID)
		*err = errRunPanicked
	}
}

func (service *Service) logEnded(record execution.Record) {
	service.log.Error("a node ended the goroutine of its run", "execution", record.ID, "workflow", record.WorkflowID)
}

// rescue is the last resort of a run's goroutine, deferred by it. A panic on
// the way to the outcome would end the process; it fails the run instead. If
// nobody was told how the run ended, its caller is, and write is given the
// record to keep.
func (service *Service) rescue(run *FastRun, record execution.Record, write func(execution.Record)) {
	value := recover()
	if value == nil {
		return
	}
	panics.Log(service.log, "settling a run", value, "execution", record.ID, "workflow", record.WorkflowID)
	select {
	case <-run.done:
		return
	default:
	}
	finishedAt := time.Now().UTC()
	record.Status, record.Output, record.FinishedAt = execution.StatusFailed, json.RawMessage("null"), &finishedAt
	record.Error = structuredError("execution.persist_failed", errRunPanicked)
	run.record = record
	close(run.done)
	_ = panics.Catch(service.log, "writing a run", func() error {
		write(record)
		return nil
	}, "execution", record.ID)
}

// executeFast runs the graph. A panic fails the run it happened in: there is
// no lease here for another worker to find it by.
func (service *Service) executeFast(ctx context.Context, run *FastRun, record execution.Record, version fastVersion, left *leftBehind) (result Result, err error) {
	defer service.recoverRun(record, &err)
	if version.refused != nil {
		return Result{}, version.refused
	}
	runCtx, cancel := service.runBudget(ctx, version.document)
	defer cancel()
	if run.place != nil {
		runCtx = run.place.serves(runCtx)
	}
	item, counted, err := run.payload.input(runCtx)
	// The request may hold the run for long after its memory was given back.
	run.payload = Payload{}
	if err != nil {
		return Result{}, err
	}
	request := service.newRequest(record, version.document, []string{record.WorkflowID}, resumeURLs{}, nil)
	if request.Vars, err = service.fast.variables.Get(runCtx, rememberedVariables(record.TenantID, request.Execution.FromStaging), func(ctx context.Context) (map[string]any, error) {
		return service.variablesFor(ctx, record.TenantID, request.Execution.FromStaging)
	}); err != nil {
		return Result{}, err
	}
	request.Input, request.inputCounted, request.TriggerNodeID = item, counted, record.TriggerNodeID
	request.Credentials = &fastCredentials{next: request.Credentials, cache: service.fast.credentials, tenant: record.TenantID, staging: request.Execution.Staging}
	// Nobody can follow a run that has no record yet, so its events go
	// nowhere, but for the answer the caller waits for.
	request.Events = func(event NodeEvent) {
		if event.Name == ResponseEventName {
			run.respond(event.Detail)
		}
	}
	if service.metrics != nil {
		request.NodeRunSink = func(_ int, node NodeRun) {
			if !node.FinishedAt.IsZero() {
				service.metrics.NodeRun(record.TenantID, version.nodeTypes[node.NodeID], node.FinishedAt.Sub(node.StartedAt))
			}
		}
	}
	if service.binaries != nil {
		request.Binaries = &watchedBinaries{BinaryStore: binary.For(service.binaries, record.TenantID, record.ID), left: left}
	}
	if request.CustomData != nil {
		request.CustomData = left
	}
	request.Workflows = &watchedWorkflows{Service: service, left: left}
	prepared, err := version.prepared(record.TriggerNodeID)
	if err != nil {
		return Result{}, err
	}
	result, err = service.runner.RunPrepared(runCtx, prepared, request)
	var suspended *SuspendError
	if err != nil && errors.As(err, &suspended) {
		err = errFastWait
	}
	return result, err
}

// failureOf is the status and code a run that ended with err settles with.
func failureOf(result Result, err error) (execution.Status, string) {
	if overTime(err) {
		return execution.StatusFailed, "execution.timeout"
	}
	if errors.Is(err, context.Canceled) {
		return execution.StatusCancelled, "execution.cancelled"
	}
	for _, run := range result.NodeRuns {
		if run.ErrorCode == "execution.timeout" {
			return execution.StatusFailed, "execution.timeout"
		}
	}
	return execution.StatusFailed, "execution.failed"
}

func (run *FastRun) respond(detail json.RawMessage) {
	run.once.Do(func() {
		run.answer = append(json.RawMessage(nil), detail...)
		close(run.answered)
	})
}

func (run *FastRun) hasAnswered() bool {
	select {
	case <-run.answered:
		return true
	default:
		return false
	}
}

// leftBehind is what a run stored under its ID beside its record.
type leftBehind struct {
	// stored is set once something is in storage already, which only deleting
	// the run's row takes away again.
	stored atomic.Bool
	mu     sync.Mutex
	// customData waits for the row, which does not exist while the run goes on.
	customData map[string]string
}

// MergeCustomData makes the run's own memory the store its Execution Data
// nodes write to.
func (left *leftBehind) MergeCustomData(_ context.Context, _ repository.TenantScope, _ string, values map[string]string) (map[string]string, error) {
	left.mu.Lock()
	defer left.mu.Unlock()
	if left.customData == nil {
		left.customData = map[string]string{}
	}
	if err := repository.MergeCustomDataInto(left.customData, values); err != nil {
		return nil, err
	}
	return maps.Clone(left.customData), nil
}

type watchedBinaries struct {
	BinaryStore
	left *leftBehind
}

func (watched *watchedBinaries) Put(name, mediaType string, body io.Reader) (workflow.BinaryRef, error) {
	watched.left.stored.Store(true)
	return watched.BinaryStore.Put(name, mediaType, body)
}

// watchedWorkflows is the service, with everything else a node may ask it for.
type watchedWorkflows struct {
	*Service
	left *leftBehind
}

func (watched *watchedWorkflows) InvokeWorkflow(ctx context.Context, parent ExecutionContext, call WorkflowCall) (WorkflowCallResult, error) {
	// The child's record names this run as its caller. A detached one stands on
	// its own.
	if !call.Detach {
		watched.left.stored.Store(true)
	}
	return watched.Service.InvokeWorkflow(ctx, parent, call)
}

// fastCredentials remembers a resolved credential for fastCacheTime.
type fastCredentials struct {
	next   CredentialResolver
	cache  *freshcache.Cache[Credential]
	tenant string
	// staging is the run's scope. Which credential it is comes before what is
	// remembered of it, or a run could be handed one that its scope refuses.
	staging *workflow.StagingScope
}

func (resolver *fastCredentials) ResolveCredential(ctx context.Context, credentialID string) (Credential, error) {
	credentialID, err := resolver.staging.Credential(credentialID)
	if err != nil {
		return Credential{}, err
	}
	credential, err := resolver.cache.Get(ctx, resolver.tenant+"\x00"+credentialID, func(ctx context.Context) (Credential, error) {
		return resolver.next.ResolveCredential(ctx, credentialID)
	})
	// Two runs share what was read; a node may write into what it is handed.
	credential.Fields = maps.Clone(credential.Fields)
	return credential, err
}

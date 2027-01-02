package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ExecutionStore is the persistence seam used by the durable runtime service.
// Implementations own transactions and ORM details; engine depends only on
// these repository-shaped operations.
type ExecutionStore interface {
	ClaimNext(context.Context, string, time.Time) (execution.Record, workflow.Document, bool, error)
	// ClaimNextOf is ClaimNext among some of the runs, and PutBack undoes a claim,
	// with what the run left in its trace since. It reports false when the run is not
	// the worker's any more, or is being cancelled.
	ClaimNextOf(context.Context, string, time.Time, repository.ClaimOf) (execution.Record, workflow.Document, bool, error)
	PutBack(context.Context, repository.TenantScope, execution.Record) (bool, error)
	QueueTriggered(context.Context, repository.TenantScope, string, string, execution.Trigger, string, json.RawMessage) (execution.Record, error)
	// QueueTriggeredAs is QueueTriggered under an execution ID the caller
	// already stored files under.
	QueueTriggeredAs(context.Context, repository.TenantScope, string, string, string, execution.Trigger, string, json.RawMessage) (execution.Record, error)
	// QueueClaimed is QueueTriggeredAs that settles the delivery's claim in the
	// same transaction.
	QueueClaimed(context.Context, repository.TenantScope, repository.QueuedClaim, string, string, string, execution.Trigger, string, json.RawMessage) (execution.Record, error)
	Get(context.Context, repository.TenantScope, string) (execution.Record, error)
	// RanDocument reads the document an execution ran, which a partial run
	// compares its own against before reusing that execution's outputs.
	RanDocument(context.Context, repository.TenantScope, execution.Record) (workflow.Document, error)
	UpdateRuntime(context.Context, repository.TenantScope, execution.Record) (execution.Record, error)
	CreateNodeRun(context.Context, repository.TenantScope, execution.NodeRun) (execution.NodeRun, error)
	// CreateNodeRuns appends a whole completed trace in one transaction,
	// giving a row whose run index the runner left unset the next free one
	// instead of failing the write.
	CreateNodeRuns(context.Context, repository.TenantScope, []execution.NodeRun) ([]execution.NodeRun, error)
	// LoadData reads one text of a run, as the input that a claim left out.
	LoadData(ctx context.Context, tenant repository.TenantScope, executionID, nodeRunID string, text repository.RunData, size int64) ([]byte, error)
	// ExtendLease renews the fenced lease of a running execution. False means
	// this worker no longer holds it.
	ExtendLease(context.Context, repository.TenantScope, string, string, time.Time) (bool, error)
	// ExecutionState reads one execution's status and whether cancellation has
	// been requested, without loading its trace.
	ExecutionState(context.Context, repository.TenantScope, string) (execution.Status, bool, error)
	Cancel(context.Context, repository.TenantScope, string) (execution.Record, error)
	// StartChild creates a sub-workflow execution that is already running and
	// already claimed, and returns the document it is pinned to.
	StartChild(context.Context, repository.TenantScope, repository.ChildExecution) (execution.Record, workflow.Document, error)
	// ActiveDocument reads the document a sub-workflow call to the workflow
	// would run, without starting one.
	ActiveDocument(context.Context, repository.TenantScope, string) (workflow.Document, error)
	// AnnotateFailure merges fields into a failed execution's error object,
	// keeping any key the error already carries.
	AnnotateFailure(context.Context, repository.TenantScope, string, map[string]any) error
	// SuspendExecution parks a running execution as waiting, holding the
	// checkpoint a resumed run continues from.
	SuspendExecution(context.Context, repository.TenantScope, repository.SuspendWaitParams) (repository.Wait, execution.Record, error)
	// FindWaitByToken loads a wait by its token hash for the info surface.
	FindWaitByToken(context.Context, string) (repository.Wait, error)
	// FindActiveWait returns the unconsumed wait holding an execution, if any.
	FindActiveWait(context.Context, repository.TenantScope, string) (repository.Wait, error)
	// FindLastWaitOfMode returns the latest wait of one mode an execution
	// made, consumed or not.
	FindLastWaitOfMode(context.Context, repository.TenantScope, string, string) (repository.Wait, error)
	// ResumeWait consumes one token and re-queues its execution.
	ResumeWait(context.Context, string, string, json.RawMessage, time.Time) (repository.Wait, execution.Record, error)
	// SettleExpiredWait consumes one expired wait the sweeper reaped.
	SettleExpiredWait(context.Context, uint, repository.ExpiredResolution, time.Time) (repository.Wait, execution.Record, error)
	// LoadResumeState returns the wait a re-queued run resumes from, without
	// its checkpoint.
	LoadResumeState(context.Context, repository.TenantScope, string) (repository.Wait, error)
	// ListExpiredWaits returns unconsumed waits past their deadline that come
	// after another, without their checkpoints.
	ListExpiredWaits(context.Context, time.Time, repository.Wait, int) ([]repository.Wait, error)
	// WaitCheckpointBytes is how long one wait's checkpoint is, and
	// WaitCheckpoint reads it.
	WaitCheckpointBytes(context.Context, uint) (int64, error)
	WaitCheckpoint(context.Context, uint) (json.RawMessage, error)
}

// StaticDataStore keeps each workflow's static data: the JSON document
// n8n's $getWorkflowStaticData reads and writes, which a workflow keeps from
// one run to the next.
type StaticDataStore interface {
	// LoadStaticData returns the workflow's document, or nil when it has none.
	LoadStaticData(context.Context, repository.TenantScope, string) (json.RawMessage, error)
	SaveStaticData(context.Context, repository.TenantScope, string, json.RawMessage) error
}

// CredentialStore resolves a stored credential for the tenant that owns the
// running execution.
type CredentialStore interface {
	Resolve(context.Context, repository.TenantScope, string) (credentials.Record, map[string]string, error)
}

// ServiceDeps configures one local durable execution worker.
type ServiceDeps struct {
	// Binaries stores item payloads. Nil leaves a node that needs one failing
	// with a clear message rather than silently dropping an attachment.
	Binaries    binary.Store
	Executions  ExecutionStore
	Catalog     workflow.Catalog
	Runner      *Runner
	Credentials CredentialStore
	// StaticData keeps each workflow's static data between runs. Nil keeps
	// it only for the length of one execution.
	StaticData StaticDataStore
	// Dedupe keeps what Remove Duplicates nodes saw in earlier executions.
	// Nil leaves such a node failing with a message that says why.
	Dedupe DedupeStore
	// CustomData keeps the key/value pairs Execution Data nodes save on their
	// executions. Nil leaves such a node failing with a message that says why.
	CustomData CustomDataStore
	// EventStreams is where Send Event nodes publish, and what the callers of
	// an event stream listen to. With RelaySend it reaches every process. Nil
	// leaves such a node failing with a message that says why.
	EventStreams *eventstream.Hub
	// WorkflowManager lists, reads, activates and deactivates the tenant's
	// workflows for the KilasFlow node, through the API's activation path.
	// Nil leaves such a node failing with a message that says why.
	WorkflowManager WorkflowManager
	// Events receives standardized execution events. It is optional: delivery
	// must never be a prerequisite for durable persistence or for a run to
	// succeed, so a nil broker simply publishes nothing.
	Events *events.Broker
	// Metrics receives the execution and node-run series the operator's
	// scraper reads. Nil is the documented off state: no series is collected
	// and nothing about a run changes. A nil *metrics.Registry must not be
	// boxed into this interface — see the composition root, which passes
	// either the registry or a nil interface.
	Metrics metrics.Observer
	// Environment is the allowlisted `$env` map. The service never reads the
	// process environment itself, so what a workflow can see is decided once,
	// at composition.
	Environment map[string]string
	// Variables supplies each tenant's `$vars` map, read once at the start of
	// every execution. Nil leaves `$vars` empty, which is what a build with
	// no variable store has always done.
	Variables      VariableSource
	WorkerID       string
	DefaultTimeout time.Duration
	// Memory is what the data of large runs may take. Nil sets no limit.
	Memory *runmemory.Pool
	// CompiledMemory is what the compiled workflows that are kept between runs
	// may take, in bytes. Zero sets no limit.
	CompiledMemory int64
	// MaxTimeout caps the timeout a workflow asks for in its own settings
	// (settings.executionTimeout, n8n's own EXECUTIONS_TIMEOUT_MAX). Zero
	// applies no ceiling of its own: a workflow that names a timeout gets it,
	// and one that names none still gets DefaultTimeout.
	//
	// The default timeout is a budget for one run, not a policy about how long
	// a workflow may take: an imported workflow that says it needs five minutes
	// was being killed at sixty seconds, which is a workflow that fails
	// everywhere it used to work.
	MaxTimeout time.Duration
	// DefaultTimezone is the instance's IANA zone (n8n's GENERIC_TIMEZONE).
	// A workflow that names no zone — or carries n8n's DEFAULT sentinel —
	// reads its clock in it, both for its schedules and for `$now`, `$today`
	// and DateTime.local() inside expressions. Empty means UTC, which is what
	// an unnamed zone has always meant here.
	DefaultTimezone string
	// LeaseDuration is how long a claim is held before another worker may
	// treat the execution as abandoned. It is deliberately not the run
	// timeout: the lease is renewed by a heartbeat while the worker holds it,
	// so it only has to be longer than the interval between two renewals, and
	// a run that takes its full timeout — or a trace that lands just after
	// it — no longer outlives its own claim. Non-positive is one minute
	// (defaultLeaseDuration).
	LeaseDuration time.Duration
	// SubworkflowTriggerType is the node type a called workflow starts from.
	// Empty leaves a sub-workflow call starting from every root, which is what
	// a workflow written before the trigger existed still needs.
	SubworkflowTriggerType string
	// ErrorTriggerType is the node type an error workflow starts from, for the
	// workflow named by settings.errorWorkflow. Empty leaves an error workflow
	// starting from every root, which is what it would otherwise do when the
	// error workflow also carries a webhook or a schedule.
	ErrorTriggerType string
	// PollInterval bounds idle latency when no wake arrives. Non-positive
	// keeps the 100 ms default. An idle server looks less often, at most
	// slowestLook apart, and that stays the fallback under every watcher: a
	// dropped notification costs latency, never a stuck execution.
	PollInterval time.Duration
	// SweepInterval is how often expired waits settle. Non-positive keeps
	// one minute. There is no knob to disable it: without the sweep a
	// forgotten approval would stay suspended forever.
	SweepInterval time.Duration
	// RelayPrefix keys the cross-process LISTEN/NOTIFY channels for live
	// execution events and cancellation interrupts (see
	// ExecutionEventsChannel). Empty matches a database with no table
	// prefix, which is what every existing install has.
	RelayPrefix string
	// RelaySend delivers payloads to listening processes, each of them and in
	// their order (repository.Notifier is one). Nil
	// disables cross-process notifications: the local broker and the local
	// active map keep working, and the durable row stays the source of
	// truth. It must be fast and must never fail a run — publish and Cancel
	// log a delivery error and continue — because the row was already
	// written before the notice is sent.
	RelaySend func(channel string, payloads []string) error
	// PublicBaseURL prefixes the resume links handed to waiting executions
	// (server.public_url). Empty renders path-only links, which is all a
	// same-origin dashboard and approval page need.
	PublicBaseURL string
	// Logger receives the failures a worker cannot act on but nobody should
	// have to guess at. Optional: an unset logger falls back to the default
	// rather than becoming a nil dereference, because a service that refused
	// to start over a missing logger would be worse than a quiet one.
	Logger *slog.Logger
	// ExecutionLogLevel is how much of the terminal-execution log line is
	// written: "info" (the default) writes one line per terminal execution,
	// "warn" only for failed ones, "off" none. A failed run is always logged at
	// WARN and any other terminal status at INFO, so this chooses which lines
	// appear, not what level they carry. Wired from log.execution_level.
	ExecutionLogLevel string
	// UnsavedGrace is how long a finished run its workflow's save settings say
	// not to keep stays readable before it is deleted (see applySaving).
	// Non-positive takes DefaultUnsavedGrace.
	UnsavedGrace time.Duration
	// MaxQueuedPerTenant makes AdmitWebhook refuse with
	// execution.ErrTenantQueueFull once a tenant has this many executions
	// queued (execution.max_queued_per_tenant). Non-positive turns it off.
	// It needs an ExecutionStore that can count one tenant's queue; one that
	// cannot is never refused.
	MaxQueuedPerTenant int
	// RunsPerMonth is how many runs a month a tenant may have, 0 for any number
	// (limits.maxExecutionsPerMonth). Nil gives no tenant a limit. See AdmitMonth.
	RunsPerMonth func(ctx context.Context, tenantID string) int
	// WaitingRuns is how many runs with little data may wait for another service beside
	// those that work. With 0 each keeps its place while it waits.
	WaitingRuns int
}

// tenantQueueCounter counts one tenant's queued executions, for the webhook
// queue bound. The GORM store implements it; a store that does not is not
// bounded.
type tenantQueueCounter interface {
	QueuedFor(context.Context, repository.TenantScope) (int64, error)
}

// Service claims queued execution records and persists their deterministic
// runtime results. It is deliberately transport-independent.
type Service struct {
	// timezones is TriggerContext of each workflow version a trigger asked about.
	timezones *freshcache.Cache[expression.WorkflowContext]
	// versions are the workflows that ran a moment ago, compiled.
	versions *freshcache.Cache[fastVersion]

	executions             ExecutionStore
	binaries               binary.Store
	catalog                workflow.Catalog
	runner                 *Runner
	credentials            CredentialStore
	staticData             StaticDataStore
	dedupe                 DedupeStore
	eventStreams           *eventstream.Hub
	customData             CustomDataStore
	workflowManager        WorkflowManager
	events                 *events.Broker
	metrics                metrics.Observer
	environment            map[string]string
	variables              VariableSource
	workerID               string
	defaultTimeout         time.Duration
	heads                  checkpointHeads
	memory                 *runmemory.Pool
	leaseDuration          time.Duration
	pollInterval           time.Duration
	sweepInterval          time.Duration
	maxTimeout             time.Duration
	defaultTimezone        string
	relayPrefix            string
	relaySend              func(channel string, payloads []string) error
	relay                  eventRelay
	own                    ownRuns
	publicBaseURL          string
	subworkflowTriggerType string
	errorTriggerType       string
	// now reads the clock the wait deadlines are validated, swept and armed
	// against. Production leaves it nil for the wall clock; tests set it
	// through the unexported seam in export_test.go so they move time
	// instead of racing it. See Service.clock.
	now        func() time.Time
	activeMu   sync.Mutex
	active     map[string]context.CancelFunc
	waitTimers waitTimers
	// heartbeats are the leases this process is renewing now, which it must
	// not take over from itself; see renewOverdueLeases.
	heartbeatsMu sync.Mutex
	heartbeats   map[*leaseHeartbeat]struct{}
	workers      sync.WaitGroup
	startOnce    sync.Once
	wake         chan struct{}
	// news is set with every wake, slowed while the queue is looked at less often than
	// that asks for, and hurry then ends the pause. See pollQueue.
	news, slowed atomic.Bool
	hurry        chan struct{}
	// shortage is set while a run waits in the queue for memory.
	shortage shortage
	// awaited are the queued runs that a request to this process waits for.
	awaited awaitedRuns
	// turnedAway has the runs that found no memory once they had begun.
	turnedAway turnedAway
	// settling has a place for each timer that settles its wait right now.
	settling chan struct{}
	// largeWait is set while a wait takes its turn (see settleInTurn).
	largeWait atomic.Bool
	// endingWaits has room for the one that empties the wait of an ended run (see endLastWait).
	endingWaits chan struct{}
	// claimFailures says which failed looks for work are logged as errors.
	claimFailures seldom
	log           *slog.Logger
	// lifecycle holds the two contexts Start derives for its workers and the
	// switch Drain throws on them; see drainLifecycle.
	lifecycle drainLifecycle
	// fast is this process's side of fast endpoints; nil where every run is
	// queued. See EnableFast.
	fast *fastRuns
	// inline is set by EnableInline.
	inline *inlineRuns
	// places are those of the runs that work at once, or nil where only the number of
	// workers bounds them.
	places *fastSlots
	// waitingRuns is ServiceDeps.WaitingRuns.
	waitingRuns int
	standIns    standIns
	unwritten   unwrittenRuns
	// executionLogLevel is the normalized ServiceDeps.ExecutionLogLevel.
	executionLogLevel string
	// capacity is the worker pool size Start was given, for the metrics
	// gauge that reports it. Zero until Start runs.
	capacity int
	// unsavedGrace is ServiceDeps.UnsavedGrace with its default applied.
	unsavedGrace time.Duration
	// maxQueuedPerTenant bounds one tenant's queue for webhook deliveries.
	maxQueuedPerTenant int64
	// runsPerMonth is each tenant's limit, and months what is known of those that
	// have one.
	runsPerMonth func(ctx context.Context, tenantID string) int
	months       monthlyRuns
}

func NewService(deps ServiceDeps) (*Service, error) {
	if deps.Executions == nil || deps.Catalog == nil || deps.Runner == nil || deps.WorkerID == "" {
		return nil, fmt.Errorf("engine executions, catalog, runner, and worker ID are required")
	}
	if deps.DefaultTimeout <= 0 {
		return nil, fmt.Errorf("engine default timeout must be positive")
	}
	environment := make(map[string]string, len(deps.Environment))
	for key, value := range deps.Environment {
		environment[key] = value
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	// The tick stays the fallback under every watcher: a dropped LISTEN/NOTIFY
	// costs latency, never a stuck execution. Non-positive keeps the stock
	// 100 ms / 1 min so a caller that never heard of the knobs gets them.
	pollInterval := deps.PollInterval
	if pollInterval <= 0 {
		pollInterval = 100 * time.Millisecond
	}
	sweepInterval := deps.SweepInterval
	if sweepInterval <= 0 {
		sweepInterval = time.Minute
	}
	unsavedGrace := deps.UnsavedGrace
	if unsavedGrace <= 0 {
		unsavedGrace = DefaultUnsavedGrace
	}
	service := &Service{
		endingWaits:       make(chan struct{}, 1),
		metrics:           deps.Metrics,
		log:               logger,
		executionLogLevel: normalizeExecutionLogLevel(deps.ExecutionLogLevel),
		executions:        deps.Executions,
		binaries:          deps.Binaries,
		catalog:           deps.Catalog,
		runner:            deps.Runner,
		credentials:       deps.Credentials,
		staticData:        deps.StaticData,
		dedupe:            deps.Dedupe,
		eventStreams:      deps.EventStreams,
		customData:        deps.CustomData,
		workflowManager:   deps.WorkflowManager,
		events:            deps.Events,
		environment:       environment,
		variables:         deps.Variables,
		workerID:          deps.WorkerID,
		defaultTimeout:    deps.DefaultTimeout,
		memory:            deps.Memory,
		leaseDuration:     deps.LeaseDuration,
		pollInterval:      pollInterval,
		sweepInterval:     sweepInterval,
		maxTimeout:        deps.MaxTimeout,
		defaultTimezone:   strings.TrimSpace(deps.DefaultTimezone),
		timezones:         freshcache.New[expression.WorkflowContext](timezoneCacheTime, timezoneCacheEntries),
		versions: freshcache.New[fastVersion](fastCacheTime, fastCacheEntries).
			Holding(deps.CompiledMemory, func(version fastVersion) int64 { return version.bytes }),
		relayPrefix:            deps.RelayPrefix,
		relaySend:              deps.RelaySend,
		publicBaseURL:          strings.TrimSuffix(deps.PublicBaseURL, "/"),
		subworkflowTriggerType: deps.SubworkflowTriggerType,
		errorTriggerType:       deps.ErrorTriggerType,
		active:                 make(map[string]context.CancelFunc),
		wake:                   make(chan struct{}, 1),
		hurry:                  make(chan struct{}, 1),
		settling:               make(chan struct{}, settledAtOnce),
		unsavedGrace:           unsavedGrace,
		maxQueuedPerTenant:     int64(deps.MaxQueuedPerTenant),
		runsPerMonth:           deps.RunsPerMonth,
		waitingRuns:            deps.WaitingRuns,
	}
	if service.eventStreams != nil && service.relaySend != nil {
		service.eventStreams.RelayThrough(func(payloads []string) error {
			return service.relaySend(EventStreamsChannel(service.relayPrefix), payloads)
		})
	}
	service.watchCrashSettlements()
	return service, nil
}

// DiscardBinaries removes the payloads one execution wrote.
//
// A binary store with no deletion path is a disk-full incident with a delay
// fuse. Execution retention does not exist yet — nothing in this codebase
// removes an execution row — so this is the single call the pruner in
// FEAT-5fv8gf makes once it does, rather than a directory tree it has to
// reverse-engineer. It is scoped like every other tenant-facing operation, so a
// prune that gets the tenant wrong removes nothing instead of the wrong thing.
func (service *Service) DiscardBinaries(tenantID, executionID string) error {
	if service.binaries == nil {
		return nil
	}
	return service.binaries.DeleteExecution(binary.Scope{TenantID: tenantID, ExecutionID: executionID})
}

// RunOnce claims and completes at most one queued execution. It is exported so
// the application worker loop and deterministic integration tests share the
// exact same processing path.
func (service *Service) RunOnce(ctx context.Context) (bool, error) {
	return service.runOnce(ctx, ctx, service.workerID, anyRun, service.shortage.claimOf())
}

// Get reads the durable execution record and its deterministic node-run log. A
// run this process has just answered is written down first.
func (service *Service) Get(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error) {
	record, err := service.executions.Get(ctx, tenant, executionID)
	if errors.Is(err, repository.ErrNotFound) {
		service.CatchUp(ctx, tenant.ID)
		return service.executions.Get(ctx, tenant, executionID)
	}
	return record, err
}

// outlineReader is the narrow read of a run without its data. The GORM store
// implements it.
type outlineReader interface {
	GetOutline(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
}

// GetOutline is Get without what the run and its steps took in and gave out. A
// store without the narrow read answers from the whole record.
func (service *Service) GetOutline(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error) {
	outliner, ok := service.executions.(outlineReader)
	if !ok {
		record, err := service.Get(ctx, tenant, executionID)
		return record.Outline(), err
	}
	record, err := outliner.GetOutline(ctx, tenant, executionID)
	if errors.Is(err, repository.ErrNotFound) {
		service.CatchUp(ctx, tenant.ID)
		return outliner.GetOutline(ctx, tenant, executionID)
	}
	return record, err
}

// ExecutionState reads one execution's status and nothing else: no node runs,
// no payloads. It exists for the callers that poll a run they did not start —
// a cancellation watcher, a webhook waiting to answer its trigger — because
// reading the whole record ten times a second re-reads every payload the run
// has written, which is the largest row in the database read for the smallest
// fact in it.
//
// It is deliberately a thin delegation so a caller holding this service, and
// not the store, can still ask the light question.
func (service *Service) ExecutionState(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Status, bool, error) {
	return service.executions.ExecutionState(ctx, tenant, executionID)
}

// nodeResponseReader is the narrow read of the node runs that carry a
// response. The GORM store implements it.
type nodeResponseReader interface {
	NodeResponsesAfter(ctx context.Context, tenant repository.TenantScope, executionID string, afterSequence int) ([]execution.NodeRun, error)
}

// ChatMessagesAfter reads the node runs of an execution after a sequence that
// carry a response, with only their node, sequence, status and response: the
// poll of a chat answered by Respond to Chat nodes. A store without the narrow
// read answers from the whole record.
func (service *Service) ChatMessagesAfter(ctx context.Context, tenant repository.TenantScope, executionID string, afterSequence int) ([]execution.NodeRun, error) {
	if reader, ok := service.executions.(nodeResponseReader); ok {
		return reader.NodeResponsesAfter(ctx, tenant, executionID, afterSequence)
	}
	record, err := service.executions.Get(ctx, tenant, executionID)
	if err != nil {
		return nil, err
	}
	runs := make([]execution.NodeRun, 0, len(record.NodeRuns))
	for _, run := range record.NodeRuns {
		if run.Sequence > afterSequence && len(run.Response) > 0 {
			runs = append(runs, run)
		}
	}
	return runs, nil
}

// runOnce claims one execution under claimCtx and runs it under ctx. They are
// one context for a single RunOnce; a pool passes its claim context, so a drain
// that begins while a worker is between its check and its claim fails that
// claim rather than starting a run the drain has already promised not to take.
//
// what is what its place is for (see acquireWorkers), and of which runs it claims.
func (service *Service) runOnce(claimCtx, ctx context.Context, workerID, what string, of repository.ClaimOf) (worked bool, err error) {
	var place *runPlace
	if service.places != nil {
		// A worker's run and an inline one share the process's places. The wait for
		// one can be long, so it comes before the leases are looked at.
		if err := service.places.acquireWorkers(claimCtx, what); err != nil {
			return false, err
		}
		switch what {
		case smallRuns:
			// Which those are may have changed while it waited.
			of = service.smallRuns()
		case othersRun:
			of = service.shortage.claimOf()
			of.NotFor = service.places.tenantsAtWork()
		}
		place = service.places.workerPlace(what)
		defer place.free()
	}
	// The lease is not the run timeout. It used to be the same number, which
	// made the claim an assertion about how long the run would take: a run that
	// used its whole timeout, or a trace written just after it, outlived the
	// claim, and another worker reclaimed the execution while this one was
	// still persisting its result — the same workflow, twice, from one trigger
	// (BUG-1tj5wy). The lease is now renewed by a heartbeat for as long as this
	// worker holds the execution, so it only has to outlive the interval
	// between two renewals.
	if err := service.renewOverdueLeases(claimCtx); err != nil {
		return false, err
	}
	leaseUntil := time.Now().Add(service.leaseDurationOrDefault())
	claim := service.executions.ClaimNext
	of, over := service.sooner(of)
	if !of.Any() {
		claim = func(ctx context.Context, workerID string, leaseUntil time.Time) (execution.Record, workflow.Document, bool, error) {
			return service.executions.ClaimNextOf(ctx, workerID, leaseUntil, of)
		}
	}
	record, document, claimed, err := claim(claimCtx, workerID, leaseUntil.UTC())
	over(record.TenantID, record.ID)
	if err != nil || !claimed {
		return claimed, err
	}
	if place != nil {
		place.claimed(record.TenantID, record.WorkflowID)
		place.text, place.document = len(record.Input)+int(record.InputLeftOut), &document
		place.standIn = service.standIn
	}
	defer func() {
		if value := recover(); value != nil {
			// Outside the graph, which guarded covers. Left running, the
			// execution would be claimed again when its lease runs out, do
			// everything once more, and panic at the same place.
			panics.Log(service.log, "a worker", value, "execution", record.ID, "workflow", record.WorkflowID)
			worked, err = service.failPersist(context.WithoutCancel(ctx), repository.TenantScope{ID: record.TenantID}, record, &document, errRunPanicked)
		}
	}()
	// Where there was one there may be more: a burst queued faster than wakes
	// are taken leaves a single token, and another process's burst leaves none.
	service.Wake()
	tenant := repository.TenantScope{ID: record.TenantID}
	// From here on the execution is this worker's, and it must end in a
	// terminal write or a suspension whatever happens to ctx. A cancellation
	// that lands between the claim and the run — Drain closing its window,
	// the caller's context ending — used to fail the resume-state read below
	// and return with the row running and the lease held, so the execution
	// sat until the lease expired. The reads before the run are detached
	// instead; the run itself still starts on ctx, so a cancelled ctx stops it
	// before its first node and the write below records it cancelled with the
	// lease released.
	claimedCtx := context.WithoutCancel(ctx)
	account := service.memory.Account()
	defer account.Close()
	giveInput := account.Input(record.Input)
	defer func() { giveInput() }()
	ctx = place.with(storesUntil(runmemory.With(ctx, account), nil))
	cancelled := func() (bool, error) {
		now := time.Now().UTC()
		record.Status = execution.StatusCancelled
		record.Output = json.RawMessage("null")
		record.Error = structuredError("execution.cancelled", errors.New("execution cancellation was recovered after its worker lease expired"))
		record.FinishedAt = &now
		recovered, err := service.executions.UpdateRuntime(claimedCtx, tenant, record)
		if err != nil {
			return true, err
		}
		service.logTerminal(claimedCtx, recovered, document.Name)
		service.applySaving(claimedCtx, recovered, &document)
		service.endLastWait(claimedCtx, recovered)
		return true, nil
	}
	if record.Status == execution.StatusCancelling {
		return cancelled()
	}
	// A re-queued wait carries its checkpoint beside the execution row. Fresh
	// executions have no wait rows and read as not-found, which simply means
	// a fresh run. Anything else fails the claim loudly rather than running
	// the graph from the start and firing every non-idempotent node twice.
	//
	// Reading it, and its data, can take longer than the lease. So the lease is
	// renewed from here until this worker has settled the execution: through the
	// run, and through the trace write that used to fall outside the lease. Losing
	// the fence ends the run. The execution has been reclaimed, so it is somebody
	// else's work now, and every node this one still executed would be a side effect
	// performed twice.
	fence, lost := context.WithCancel(context.Background())
	defer lost()
	heartbeat := service.startLeaseHeartbeat(ctx, tenant, record, leaseUntil, lost)
	defer heartbeat.Stop()
	resumeState, err := service.loadResumeState(claimedCtx, tenant, record.ID)
	if err != nil {
		return true, err
	}
	admitted, need, err := service.admit(runmemory.With(claimedCtx, account), record, resumeState)
	if errors.Is(err, errNotNow) {
		heartbeat.Stop()
		became, err := service.putBack(claimedCtx, record, need, account)
		if err != nil || became != toBeCancelled {
			return true, err
		}
		return cancelled()
	}
	if err != nil {
		// Not the run's failure: it is tried again when the lease runs out.
		return true, err
	}
	// A database that took most of the lease to answer the claim, or these reads, may
	// have given the run to another worker since. The first step waits until that is
	// known.
	if held, err := heartbeat.confirm(ctx); !held {
		return true, err
	}
	service.shortage.done(record.ID)
	if admitted.text != nil {
		record.Input, record.InputLeftOut, admitted.text = admitted.text, 0, nil
		giveInput = account.Input(record.Input)
	}
	// The claim is the one moment queue latency is knowable: StartedAt is the
	// queue time, and this is the first instant a worker began it.
	if service.metrics != nil {
		service.metrics.ExecutionClaimed(record.TenantID, string(record.Trigger), time.Since(record.StartedAt))
	}
	seqBase := 0
	if resumeState != nil {
		seqBase = resumeState.RunCount
	}
	// Minted before the graph runs so a workflow can compose its own resume
	// link before suspending. A run that never suspends discards its token.
	resume, err := service.mintResumeURLs()
	if err != nil {
		return true, err
	}
	// Resolved once, before the graph runs: the live writer and the terminal
	// flush both need each node's type to project its output for the trace.
	nodeTypes := make(map[string]string, len(document.Nodes))
	for _, node := range document.Nodes {
		nodeTypes[node.ID] = node.Type
	}
	started := events.Event{
		TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
		Type: events.ExecutionStarted, Status: execution.StatusRunning,
	}
	if record.Recovered || !service.turnedAway.of(record.ID).first.IsZero() {
		// Said on the event so a live consumer that showed the dead worker's
		// output as it streamed knows that output is about to come again. The same
		// goes for a run that was turned away.
		started.Data = events.RecoveredStartData()
	}
	service.publish(started)
	if service.metrics != nil {
		service.metrics.ExecutionStarted(record.TenantID, string(record.Trigger))
	}
	runCtx, cancel := service.runBudget(ctx, document)
	runCtx = place.during(runCtx)
	service.activeMu.Lock()
	service.active[record.ID] = cancel
	service.activeMu.Unlock()
	defer context.AfterFunc(fence, cancel)()
	// Cross-process cancellation floor. Cancel persists cancelling in the
	// row; a holder in another process finds it here and interrupts the run
	// between nodes (see the runner's ctx check), without waiting for the
	// lease to expire. WatchCancellations is only the low-latency path: a
	// dropped notification costs up to one poll interval, never a stuck
	// run, because this poll stays even once the notification works.
	stopPoll := make(chan struct{})
	defer close(stopPoll)
	go service.pollCancellation(runCtx, cancel, tenant, record.ID, stopPoll)
	// Live progress: every node row the runner appends is persisted and
	// published as it happens, so a run that takes minutes is readable while it
	// runs instead of appearing all at once when it ends. The writer is best
	// effort by design — the terminal flush below writes the same rows from the
	// result in memory — so a failure here costs a live update, never a trace.
	trace := service.newTraceWriter(runCtx, tenant, record, document, nodeTypes, seqBase)
	trace.acted = new(atomic.Bool)
	account.Again(func() bool { return !trace.acted.Load() && service.turnedAway.may(record.ID) })
	result, runErr := service.guarded(record, func() (Result, error) {
		if resumeState != nil {
			return service.resumeRun(runCtx, record, document, []string{record.WorkflowID}, resumeState, admitted, resume, trace)
		}
		return service.run(runCtx, record, document, admitted, resume, trace)
	})
	if record.LastWait = (execution.EndedWait{ID: trace.over, Left: trace.overTo}); resumeState != nil && trace.over == 0 {
		defer service.endLastWait(claimedCtx, record)
	}
	// Before the run's context ends, which the writer writes under, and before
	// anything asks which rows it stored: the suspend and the flush below write
	// the rest, and the outcome must not be announced ahead of the nodes that
	// led to it.
	place.ran(account.Large())
	if runErr == nil || errorWorkflowID(document) == "" {
		place.over(account.Large())
		ctx = storesUntil(ctx, place.goAway)
	}
	trace.drain()
	service.activeMu.Lock()
	delete(service.active, record.ID)
	service.activeMu.Unlock()
	cancel()
	if hasNotBegun(record, runErr) {
		return true, runErr
	}
	if service.startsAgain(ctx, record, runErr, trace.acted) {
		heartbeat.Stop()
		became, err := service.putBack(claimedCtx, record, service.turnedAway.of(record.ID).need, account)
		if err != nil {
			return true, err
		}
		if became == queuedAgain {
			service.wentBack(record)
			return true, nil
		}
		if became == anothers {
			service.turnedAway.over(record.ID)
			return true, nil
		}
		runErr = fmt.Errorf("the run was cancelled while it waited for memory: %w", context.Canceled)
	}
	service.turnedAway.over(record.ID)
	if service.leftToNext(ctx, record, runErr, trace.acted) {
		heartbeat.Stop()
		if over, err := service.leaveToNext(claimedCtx, record); over || err != nil {
			return true, err
		}
	}
	return service.settleRun(ctx, record, document, nodeTypes, seqBase, result, runErr, resume, trace)
}

// guarded runs an execution on a goroutine of its own, so that nothing its
// nodes do ends the worker or its caller: not a panic outside them (one inside
// is the node's error, see executeNode), nor a runtime.Goexit, which no recover
// stops.
func (service *Service) guarded(record execution.Record, run func() (Result, error)) (Result, error) {
	var result Result
	err, ended := errRunPanicked, false
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if value := recover(); value != nil {
				panics.Log(service.log, "a run", value, "execution", record.ID, "workflow", record.WorkflowID)
			} else if !ended {
				service.log.Error("a node ended the goroutine of its run", "execution", record.ID, "workflow", record.WorkflowID)
			}
		}()
		result, err = run()
		ended = true
	}()
	<-done
	return result, err
}

// settleRun writes how a run this process holds ended, or parks it: its trace,
// its outcome, and what follows from it.
func (service *Service) settleRun(ctx context.Context, record execution.Record, document workflow.Document, nodeTypes map[string]string, seqBase int,
	result Result, runErr error, resume resumeURLs, trace *traceWriter) (bool, error) {
	tenant := repository.TenantScope{ID: record.TenantID}
	// The terminal writes below must not use ctx. When Drain's window closes,
	// ctx is cancelled, and a cancelled context fails the very writes that
	// settle the run — leaving the execution running with its lease held
	// until expiry instead of terminal with its lease released. Detaching
	// costs nothing when ctx is live and saves the lease on the one path
	// where it matters.
	persistCtx := context.WithoutCancel(ctx)
	// Suspension is neither success nor failure: the trace produced so far
	// persists, the wait row holds the checkpoint, and the worker is free.
	var suspended *SuspendError
	if runErr != nil && errors.As(runErr, &suspended) {
		parked, err := service.suspend(persistCtx, tenant, record, document, result, suspended, seqBase, resume, trace)
		if errors.Is(err, repository.ErrRunCancelled) {
			return true, service.cancelledBeforeItWaits(persistCtx, tenant, record, &document, suspended, seqBase+len(result.NodeRuns)+1)
		}
		if err != nil {
			// An invalid suspension (no mode, no deadline, no checkpoint)
			// fails the run like any other error rather than parking an
			// execution nobody can resume.
			if !parked {
				runErr = err
			} else {
				return true, err
			}
		} else {
			return true, nil
		}
	}
	if err := service.flushRows(persistCtx, tenant, record, nodeTypes, seqBase, result.NodeRuns, trace); err != nil {
		return service.failPersist(persistCtx, tenant, record, &document, err)
	}
	finishedAt := time.Now().UTC()
	if runErr != nil {
		status, code := failureOf(result, runErr)
		record.Status = status
		record.Error = structuredError(code, runErr)
		record.FinishedAt = &finishedAt
		record.StaticData = service.leftStaticData(record, result.StaticData)
		updated, updateErr := service.storeEnd(persistCtx, tenant, record)
		if updateErr != nil {
			return true, updateErr
		}
		service.settled(persistCtx, updated, document.Name, updated.Error)
		// The workflow named by settings.errorWorkflow, if any. Started after
		// the failed execution is terminal, so the error workflow reads a
		// settled record, and never for a cancellation: n8n does not treat a
		// user stopping a run as a failure to report.
		//
		// It runs inline, in this worker, so it runs under ctx and not under
		// persistCtx: it is work the pool holds, and Drain closing its window
		// or the pool's hard stop must reach it like any run. Under the
		// detached context it could not be cancelled at all, and a drain
		// returned at its deadline with the error workflow still running
		// under a lease. Its own writes detach where they must.
		if updated.Status == execution.StatusFailed {
			service.runErrorWorkflow(ctx, tenant, record, document, result, code, runErr)
		}
		// Last, after every in-process reader of the result has had it: the
		// live event above, the error workflow (which ran inline, from the
		// result in memory) and the usage the terminal write metered.
		service.applySaving(persistCtx, updated, &document)
		return true, nil
	}
	saved := saveLarge(persistCtx, 0, outputsText(result.Output))
	defer saved()
	// The writer has ended, and its encoder has the last nodes' items already.
	output, err := trace.encoder.Outputs(result.Output)
	if err != nil {
		// A node produced something JSON cannot carry — a NaN, an infinity, a
		// channel — and the result cannot be persisted. Terminal, like a failed
		// trace write: left running it would be reclaimed and the whole graph
		// run again, side effects included, to fail at the same marshal.
		return service.failPersist(persistCtx, tenant, record, &document, fmt.Errorf("marshal execution output: %w", err))
	}
	record.Status = execution.StatusSucceeded
	record.SetRedactedOutput(output)
	record.Error = json.RawMessage("null")
	record.FinishedAt = &finishedAt
	record.StaticData = service.leftStaticData(record, result.StaticData)
	updated, err := service.storeEnd(persistCtx, tenant, record)
	saved()
	if err != nil {
		return true, err
	}
	service.settled(persistCtx, updated, document.Name, updated.Output)
	service.applySaving(persistCtx, updated, &document)
	return true, nil
}

// defaultLeaseDuration is how long a claim lasts without a renewal, and so how
// long the runs of a worker that died wait for another one. It is renewed every
// third of it, which leaves a worker that is alive forty seconds of a database
// that does not answer, or of a machine too busy to run it, before anyone else
// may take its runs. How long a run may take has no part in it: twice the run
// timeout, which it used to be, only made a crash cost four minutes.
const defaultLeaseDuration = time.Minute

func (service *Service) leaseDurationOrDefault() time.Duration {
	if service.leaseDuration > 0 {
		return service.leaseDuration
	}
	return defaultLeaseDuration
}

// leaseHeartbeat renews one worker's claim for as long as the worker holds it.
type leaseHeartbeat struct {
	service     *Service
	tenant      repository.TenantScope
	executionID string
	owner       string
	stop        chan struct{}
	done        chan struct{}
	stopOnce    sync.Once
	// mu is held across a renewal, so a stopped heartbeat has none under way.
	mu      sync.Mutex
	stopped bool
	// until is the wall-clock time the lease last renewed runs out.
	until time.Time
	// lost runs once, when a renewal finds the execution is another worker's.
	lost func()
}

// startLeaseHeartbeat renews one execution's lease until Stop is called.
//
// It is the difference between a lease that means "this worker was predicted
// to need this long" and one that means "this worker is still here". A worker
// that dies stops renewing, so its execution is reclaimed exactly as before
// once the lease runs out; a worker that is alive but slower than its lease —
// a long run, a slow trace write, a database that paused — keeps its claim and
// no second worker starts the same graph (BUG-1tj5wy).
//
// until is when the lease runs out that the claim wrote. A database that was
// slow to answer the claim has used up some of it, and all of it may have to be
// renewed at once.
//
// lostFence runs when the renewal finds the execution is no longer this
// worker's: it has been reclaimed or settled, so stopping the run is what keeps
// its side effects from happening twice. The last renewal is deliberately not
// required to succeed — a lease is allowed to expire while the worker finishes
// a write it has already started, and the writes themselves are fenced.
func (service *Service) startLeaseHeartbeat(ctx context.Context, tenant repository.TenantScope, record execution.Record, until time.Time, lostFence func()) *leaseHeartbeat {
	lease := service.leaseDurationOrDefault()
	interval := lease / 3
	if interval < 10*time.Millisecond {
		interval = 10 * time.Millisecond
	}
	beat := &leaseHeartbeat{
		service: service, tenant: tenant, executionID: record.ID, owner: record.LeaseOwner,
		stop: make(chan struct{}), done: make(chan struct{}), until: until, lost: lostFence,
	}
	service.heartbeatsMu.Lock()
	if service.heartbeats == nil {
		service.heartbeats = make(map[*leaseHeartbeat]struct{})
	}
	service.heartbeats[beat] = struct{}{}
	service.heartbeatsMu.Unlock()
	// Detached from the run's own cancellation on purpose: cancelling a run
	// (shutdown, a cancel request) still ends in a terminal write under this
	// lease, and that write must not race a claim that has just expired.
	heartbeatCtx, stopHeartbeat := context.WithCancel(context.WithoutCancel(ctx))
	go func() {
		defer close(beat.done)
		defer stopHeartbeat()
		next := time.NewTimer(min(interval, time.Until(until)-(lease-interval)))
		defer next.Stop()
		for {
			select {
			case <-beat.stop:
				return
			case <-next.C:
			}
			held, err := beat.renew(heartbeatCtx, false)
			if err != nil {
				// Two thirds of the lease are left when the first renewal
				// fails, so it is tried again well before the next one is due.
				// A database that is unreachable for longer than the lease has
				// a louder problem than this line.
				service.log.Debug("execution lease renewal failed", "execution", record.ID, "error", err)
				next.Reset(interval / 4)
				continue
			}
			if !held {
				return
			}
			next.Reset(interval)
		}
	}()
	return beat
}

// renew extends the lease by its whole length from now; with onlyOverdue it
// does so only when less than half of it is left. False means this worker no
// longer holds the execution, which ends the heartbeat and stops the run.
func (beat *leaseHeartbeat) renew(ctx context.Context, onlyOverdue bool) (bool, error) {
	beat.mu.Lock()
	defer beat.mu.Unlock()
	lease := beat.service.leaseDurationOrDefault()
	// Round(0) compares wall-clock times, which is what the row holds: the
	// monotonic clock may have seen none of the hour a laptop slept.
	left := beat.until.Round(0).Sub(time.Now().Round(0))
	if beat.stopped {
		return false, nil
	}
	if onlyOverdue && left > lease/2 {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	until := time.Now().Add(lease)
	held, err := beat.service.executions.ExtendLease(ctx, beat.tenant, beat.executionID, beat.owner, until.UTC())
	switch {
	case err != nil:
		return false, err
	case held:
		beat.until = until
	default:
		beat.stopped = true
		if beat.lost != nil {
			beat.lost()
		}
	}
	return held, nil
}

// confirm renews the lease if less than half of it is left, however long that takes,
// and reports whether the execution is still this worker's. Nothing of it may have run
// yet: giving it up would cost it one of its attempts, and going on without knowing
// could do it twice.
func (beat *leaseHeartbeat) confirm(ctx context.Context) (bool, error) {
	for {
		held, err := beat.renew(context.WithoutCancel(ctx), true)
		if err == nil || ctx.Err() != nil {
			return held, err
		}
		beat.service.log.Debug("execution lease renewal failed", "execution", beat.executionID, "error", err)
		select {
		case <-ctx.Done():
		case <-time.After(beat.service.leaseDurationOrDefault() / 12):
		}
	}
}

// renewOverdueLeases renews the leases of this process that its heartbeats
// have fallen behind on, before the process looks for expired ones.
//
// A process that was not running for a while (a laptop asleep, a paused
// container or virtual machine) comes back with every lease it holds expired
// and every worker ready to go on. The heartbeats and the claims then race,
// and a claim that wins takes over a run that is going on in the same process:
// its steps happen twice, side by side. A renewal lands every third of a
// lease, so one with less than half left is late and nothing else.
func (service *Service) renewOverdueLeases(ctx context.Context) error {
	service.heartbeatsMu.Lock()
	beats := make([]*leaseHeartbeat, 0, len(service.heartbeats))
	for beat := range service.heartbeats {
		beats = append(beats, beat)
	}
	service.heartbeatsMu.Unlock()
	for _, beat := range beats {
		if _, err := beat.renew(ctx, true); err != nil {
			return fmt.Errorf("renew the lease of a running execution: %w", err)
		}
	}
	if service.inline != nil {
		return service.inline.leases.renewOverdue(ctx)
	}
	return nil
}

// Stop ends the heartbeat and waits for it to return, so no renewal can be
// issued after the caller has settled the execution.
func (beat *leaseHeartbeat) Stop() {
	if beat == nil {
		return
	}
	beat.stopOnce.Do(func() { close(beat.stop) })
	<-beat.done
	beat.mu.Lock()
	beat.stopped = true
	beat.mu.Unlock()
	beat.service.heartbeatsMu.Lock()
	delete(beat.service.heartbeats, beat)
	beat.service.heartbeatsMu.Unlock()
}

// traceRow is one durable node-run row beside the live event that announces it.
//
// Built together because they carry the same status: publishing from the row
// after the write is what guarantees a subscriber never sees a state the record
// does not already hold, and computing the status twice is how the two drifted
// apart in the first place.
type traceRow struct {
	run   execution.NodeRun
	event events.Event
}

// traceRows renders one run's node results into the rows and events to persist.
//
// RunIndex is passed through as the runner recorded it. The runner leaves it
// unset on the rows it writes for something other than a run — skipped, failed,
// retried, tolerated by continueOnFail — so a node inside a loop produces
// several rows with the same (node, attempt, run_index). Stamping a counter
// here would depend on this loop seeing every row of the execution, which is
// not true of a resumed run or of a trace written in segments; the store owns
// the key instead, where the whole trace is in scope (CreateNodeRuns).
func (service *Service) traceRows(record execution.Record, nodeTypes map[string]string, seqBase int, runs []NodeRun, encoder *execution.ItemEncoder) ([]traceRow, error) {
	rows := make([]traceRow, 0, len(runs))
	for sequence, run := range runs {
		var stored execution.NodeRun
		if err := encodeTrace(&stored, encoder, nodeTypes[run.NodeID], run); err != nil {
			return nil, err
		}
		_, redactedOutput := stored.Redacted()
		status := execution.StatusSucceeded
		if run.Skipped {
			// A pruned branch is neither a success nor a failure. Recording it
			// as succeeded would make an untaken arm look like one that ran and
			// happened to produce nothing.
			status = execution.StatusSkipped
		}
		if run.Pinned {
			// A pinned node never ran; its pinned items were fed as its output.
			status = execution.StatusPinned
		}
		if run.Reused {
			// Not run either: an earlier run's output was fed as this node's.
			status = execution.StatusReused
		}
		var errorPayload json.RawMessage
		if run.Error != nil {
			status = execution.StatusFailed
			if errors.Is(run.Error, context.Canceled) {
				status = execution.StatusCancelled
				if run.ErrorCode == "" || run.ErrorCode == "node.failed" {
					run.ErrorCode = "execution.cancelled"
				}
			}
			errorPayload = structuredError(run.ErrorCode, run.Error)
		}
		startedAt, finishedAt := service.runTimes(run)
		sequenceNumber := seqBase + sequence + 1
		eventType := events.NodeCompleted
		// A skipped node reached a terminal state without failing. Publishing
		// node.failed for it would light a pruned branch up as an error on the
		// live canvas; the node-run record carries the skipped status, which is
		// what a reader needs to tell the two apart. A pinned node never ran
		// either, and is not a failure for the same reason.
		if status != execution.StatusSucceeded && status != execution.StatusSkipped && status != execution.StatusPinned && status != execution.StatusReused {
			eventType = events.NodeFailed
		}
		stored.TenantID, stored.ExecutionID, stored.NodeID = record.TenantID, record.ID, run.NodeID
		stored.Attempt, stored.RunIndex, stored.Sequence = attemptOf(run), run.RunIndex, sequenceNumber
		stored.Status, stored.Error = status, errorPayload
		stored.Response, stored.Console, stored.AILog = run.Response, run.Console, run.AILog
		stored.StartedAt, stored.FinishedAt, stored.LeaseOwner = startedAt, finishedAt, record.LeaseOwner
		rows = append(rows, traceRow{
			run: stored,
			event: events.Event{
				TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
				NodeID: run.NodeID, Type: eventType, Status: status, Sequence: sequenceNumber, RunIndex: run.RunIndex,
				Data: stored.Output, Redacted: redactedOutput,
			},
		})
	}
	return rows, nil
}

// flushRows stores the rows the live writer has not already stored, and
// announces them.
//
// The store would recognise the others and skip them, but only after each had
// been encoded, redacted and sent through a transaction a second time, which
// for a run over many items was as much work as running it.
//
// One transaction for the whole trace. Written row by row this was a round trip
// per node inside the window where the lease had to survive, and the write of
// row 40 of 100 could already have outlived the claim. Idempotent by row
// identity too, so a run whose trace was partly written before a crash cannot
// collide with itself here (BUG-hfhzq6). Only a trace of much data is stored in
// parts, as the live writer stores it, because all of it at once is the run's
// data a few times over.
func (service *Service) flushRows(ctx context.Context, tenant repository.TenantScope, record execution.Record, nodeTypes map[string]string, seqBase int, runs []NodeRun, trace *traceWriter) error {
	encoder := &execution.ItemEncoder{}
	if trace != nil {
		encoder = &trace.encoder // its goroutine has ended: see drain
	}
	for index := 0; index < len(runs); {
		next, err := service.flushSome(ctx, tenant, record, nodeTypes, seqBase, runs, index, trace, encoder)
		if err != nil {
			return err
		}
		index = next
	}
	return nil
}

// flushSome is flushRows for about traceBatchBytes, from the row at index on. It
// answers where the rest starts.
func (service *Service) flushSome(ctx context.Context, tenant repository.TenantScope, record execution.Record, nodeTypes map[string]string, seqBase int, runs []NodeRun, index int, trace *traceWriter, encoder *execution.ItemEncoder) (int, error) {
	bytes, batch, end := 0, newRowBatch(ctx), index
	for end < len(runs) && (trace.wrote(seqBase+end+1) || batch.add(runs[end])) {
		end++
	}
	defer batch.save()()
	var stored []execution.NodeRun
	announce := make(map[int]events.Event)
	for ; index < end && bytes < traceBatchBytes; index++ {
		if trace.wrote(seqBase + index + 1) {
			continue
		}
		rendered, err := service.traceRows(record, nodeTypes, seqBase+index, runs[index:index+1], encoder)
		if err != nil {
			return 0, err
		}
		row := rendered[0]
		bytes += rowBytes(row.run)
		stored = append(stored, row.run)
		announce[row.run.Sequence] = row.event
	}
	var created []execution.NodeRun
	if err := service.untilStored(ctx, record, func() (err error) {
		created, err = service.executions.CreateNodeRuns(ctx, tenant, stored)
		return err
	}); err != nil {
		return 0, fmt.Errorf("persist execution trace: %w", err)
	}
	// Only the rows this write added are announced: a row the live writer
	// already persisted — and already published — comes back as a duplicate and
	// stays silent, so one node is never published twice. Keyed by sequence,
	// because a repaired run index is not the index the row arrived with.
	for _, row := range created {
		if event, known := announce[row.Sequence]; known && !trace.announced(row.Sequence) {
			service.publish(event)
		}
	}
	return index, nil
}

func rowBytes(row execution.NodeRun) int {
	return len(row.Input) + len(row.Output) + len(row.Error) + len(row.Response) + len(row.Console) + len(row.AILog)
}

// runTimes is when one node run started and finished, as the runner stamped
// them on the row.
//
// The row used to be stamped here instead, with the time it was rendered as
// both its start and its finish, so every node read 0 ms however long it ran.
// A row the runner did not stamp (a run refused before it reached the graph)
// is given the render time, the closest the service knows.
func (service *Service) runTimes(run NodeRun) (time.Time, *time.Time) {
	finishedAt := run.FinishedAt
	if finishedAt.IsZero() {
		finishedAt = service.clock()
	}
	finishedAt = finishedAt.UTC()
	startedAt := run.StartedAt.UTC()
	if run.StartedAt.IsZero() || startedAt.After(finishedAt) {
		startedAt = finishedAt
	}
	return startedAt, &finishedAt
}

// traceWriter persists a run's node rows while the graph is still running.
//
// The runner appends a row per completed node and hands each one over through
// Request.NodeRunSink as it happens; without a writer those rows reach storage
// only in the terminal flush, so a run that takes minutes shows nothing at all
// until it ends and a failure at the end shows nothing even then. The writer
// writes the row and publishes its event at once, which is what makes the
// canvas and the execution page follow a long run.
//
// The graph does not wait for that write. A goroutine takes every row handed
// over so far and stores them together, so a slow node still has its
// predecessor's row stored while it works, and a fast loop pays one round trip
// for the rows that gathered during the last one instead of one each. Nothing
// a recovery reads depends on the difference: a run whose worker died starts
// over from its trigger, or from the checkpoint of its last wait, and suspend
// drains the writer before it takes that checkpoint. A dead worker's trace can
// end before the node it died in, by no more than the steps that may queue
// (traceQueueSteps): a run that gets further ahead of its database waits.
//
// Best effort, deliberately: the terminal flush writes, from the result in
// memory, every row the writer did not manage to persist (a cancelled run
// context, a transient database error). A row it did persist is left out of the
// flush, and the flush is idempotent by row identity besides, so none is written
// or published twice. A failure here
// therefore costs a live update, never the trace.
//
// A workflow whose settings say saveExecutionProgress: false (FEAT-5xp08w)
// gets a writer that publishes each row without persisting it: the live view
// still follows the run from the events, and the rows reach storage once, in
// the terminal flush or in the suspend that parks the run on a wait — the
// checkpoint a resume needs is never optional. Persisting cannot be turned off
// where another process reads the rows: with the PostgreSQL relay configured,
// an event crosses processes as identifiers only and the browser's server and
// a webhook boundary answering from a Respond to Webhook node both read the
// row it names, so there the setting is honoured as "always save progress".
type traceWriter struct {
	service   *Service
	ctx       context.Context
	tenant    repository.TenantScope
	record    execution.Record
	nodeTypes map[string]string
	seqBase   int
	// persist writes each row as it arrives; false only publishes it.
	persist bool
	mu      sync.Mutex
	// queue is what the runner handed over and nobody has taken yet, in
	// order, and idle is closed when the goroutine working it off has ended.
	// It is nil while none runs.
	queue []traceStep
	// room is signalled when the queue has been taken, for a run waiting to
	// hand over more than fits.
	room sync.Cond
	// held keeps what is handed over waiting, until release: an inline run
	// has no row to write beside yet, and most end before anybody could look.
	held bool
	// stored is the record the rows are written beside, when it is not the one
	// the run began with. It is set while nothing works the queue off.
	stored *execution.Record
	// encoder belongs to that goroutine, two of which never run at once, and
	// once drained to whoever settles the run.
	encoder execution.ItemEncoder
	drained bool
	// spared ends the offer to let go of what it keeps (see spareEncoded).
	spared    func()
	idle      chan struct{}
	written   map[int]bool
	published map[int]bool
	// acted is set once the run did something that must not happen twice. It is nil
	// where a run does not start again (see startsAgain).
	acted *atomic.Bool
	// over is the wait this part of the run went on from, and overTo what is left of its
	// checkpoint once the run waits again (see leftWhenOver).
	over   uint
	overTo []byte
}

// traceStep is one thing handed over: an event to announce, such as a node
// about to run or a model's next words, or the row of a node that ran, which
// is stored and then announced. All go through one queue, so a subscriber
// reads them in the order they happened.
type traceStep struct {
	event *events.Event
	index int
	run   NodeRun
	at    time.Time
}

// traceQueueSteps is how far a run may get ahead of its database.
const traceQueueSteps = 1000

// One write takes at most this many rows and about this much encoded data, so
// a run that outpaces its database does not build one enormous statement.
const (
	traceBatchRows  = 50
	traceBatchBytes = 4 << 20
)

func (service *Service) newTraceWriter(ctx context.Context, tenant repository.TenantScope, record execution.Record, document workflow.Document, nodeTypes map[string]string, seqBase int) *traceWriter {
	persist := ProgressPersisted(document, service.relaySend != nil)
	return &traceWriter{
		service: service, ctx: ctx, tenant: tenant, record: record,
		nodeTypes: nodeTypes, seqBase: seqBase, persist: persist,
		written: make(map[int]bool), published: make(map[int]bool),
	}
}

// RespondToChatNodeType is the Respond to Chat node's type. The chat that
// node answers reads its messages from the stored node runs while the run
// works, so a workflow that has one saves its progress as it goes.
const RespondToChatNodeType = "kilasflow.respondToChat"

// ProgressPersisted reports whether a run of document writes each node row
// as it happens: when its settings ask for it (saveExecutionProgress, on by
// default), when another process reads the rows (relay), and when it has a
// Respond to Chat node, whose chat reads the rows for the messages it sent
// and would otherwise see none until the run paused or ended.
func ProgressPersisted(document workflow.Document, relay bool) bool {
	if relay || workflow.ReadExecutionSaving(document.Settings).Progress {
		return true
	}
	for _, node := range document.Nodes {
		if node.Type == RespondToChatNodeType {
			return true
		}
	}
	return false
}

// sink takes over one row the runner has just appended.
func (writer *traceWriter) sink(index int, run NodeRun) {
	if writer == nil {
		return
	}
	// Observed before the persistence the method is named for: a live row that
	// cannot be written is still a node that ran, and a duration histogram
	// that silently dropped every failed write would read as faster than
	// reality.
	if writer.service.metrics != nil && !run.FinishedAt.IsZero() {
		writer.service.metrics.NodeRun(writer.record.TenantID,
			writer.nodeTypes[run.NodeID], run.FinishedAt.Sub(run.StartedAt))
	}
	writer.enqueue(traceStep{index: index, run: run, at: time.Now().UTC()})
}

// start publishes a node the runner is about to execute.
//
// The other half of live progress, and the half a reader notices: without it a
// node lights up only when it finishes, so a graph with one slow step looks
// frozen for as long as that step takes. The event carries no sequence and no
// data — nothing about the node is known yet beyond that it is running — which
// is why the reader keys it by node ID.
func (writer *traceWriter) start(nodeID string) {
	if writer == nil || nodeID == "" {
		return
	}
	writer.enqueue(traceStep{event: &events.Event{
		TenantID: writer.record.TenantID, ExecutionID: writer.record.ID, WorkflowID: writer.record.WorkflowID,
		NodeID: nodeID, Type: events.NodeStarted, Status: execution.StatusRunning, At: time.Now().UTC(),
	}})
}

// emit announces what a node reports while it runs, after everything that
// happened before it. The answer to a webhook's caller is the exception: it
// goes out at once, because someone is waiting for it, not reading along.
func (writer *traceWriter) emit(service *Service, event events.Event) {
	if writer == nil || event.Type == events.Type(ResponseEventName) {
		service.publish(event)
		return
	}
	event.At = time.Now().UTC()
	writer.enqueue(traceStep{event: &event})
}

func (writer *traceWriter) enqueue(step traceStep) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.room.L = &writer.mu
	for len(writer.queue) >= traceQueueSteps && !writer.held {
		writer.room.Wait()
	}
	writer.queue = append(writer.queue, step)
	writer.startWork()
}

// startWork has the queue worked off, unless it is held or that is under way.
// The caller holds the lock.
func (writer *traceWriter) startWork() {
	if writer.idle == nil && !writer.held && len(writer.queue) > 0 {
		writer.idle = make(chan struct{})
		go writer.work()
	}
}

// release ends the holding, now that the run is stored as record: what waited
// is written and announced now, and the rest as it happens.
func (writer *traceWriter) release(record execution.Record) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.stored = &record
	writer.room.L = &writer.mu
	writer.held = false
	writer.startWork()
}

// work stores and announces what is queued until nothing is.
func (writer *traceWriter) work() {
	for {
		writer.mu.Lock()
		steps := writer.queue
		writer.queue = nil
		writer.room.Broadcast()
		if len(steps) == 0 {
			close(writer.idle)
			writer.idle = nil
			writer.mu.Unlock()
			return
		}
		writer.mu.Unlock()
		for len(steps) > 0 {
			// Rows a panic kept from being stored are left to the flush at the
			// end of the run, whose panic fails the run.
			taken := len(steps)
			_ = panics.Catch(writer.service.log, "storing live progress", func() error {
				taken = writer.store(steps)
				return nil
			}, "execution", writer.record.ID)
			steps = steps[taken:]
		}
	}
}

// drain waits until everything handed over is stored and announced, or has
// failed to be. The run is over by then, so nothing more is handed over, and
// wrote and announced give their final answer.
func (writer *traceWriter) drain() {
	if writer == nil {
		return
	}
	writer.mu.Lock()
	idle := writer.idle
	writer.mu.Unlock()
	if idle != nil {
		<-idle
	}
	if writer.spared != nil {
		writer.spared()
	}
	// A call to letGo may be on its way already.
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.drained = true
}

// spareEncoded lets go of what the encoder keeps of a large run for the next
// row, which is up to encoderHeldBytes, once memory is short. Nobody counts it,
// because it can go at any time.
func (writer *traceWriter) spareEncoded(account *runmemory.Account) {
	if runmemory.Short() {
		writer.encoder.Forget()
	} else if writer.spared == nil && account.Large() {
		writer.spared = runmemory.Spare(writer.letGo)
	}
}

// letGo has the encoder forget what it keeps, unless somebody works with it.
// While rows are stored, the next look at Short comes soon.
func (writer *traceWriter) letGo() {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.idle == nil && !writer.drained {
		writer.encoder.Forget()
	}
}

// announcement is an event of a batch, with the sequence of the row that has
// to be stored first, or 0 where there is none.
type announcement struct {
	event    events.Event
	sequence int
}

// store persists and publishes one batch from the front of steps, and returns
// how many of them it dealt with.
func (writer *traceWriter) store(steps []traceStep) int {
	record := writer.record
	if writer.stored != nil {
		record = *writer.stored
	}
	taken, bytes := 0, 0
	announce := make([]announcement, 0, len(steps))
	runs := make([]execution.NodeRun, 0, min(len(steps), traceBatchRows))
	batch, rowsOf := newRowBatch(writer.ctx), 0
	for rowsOf < len(steps) && batch.rows < traceBatchRows && (steps[rowsOf].event != nil || batch.add(steps[rowsOf].run)) {
		rowsOf++
	}
	steps = steps[:rowsOf]
	defer writer.spareEncoded(batch.account)
	defer batch.save()()
	for taken < len(steps) && len(runs) < traceBatchRows && bytes < traceBatchBytes {
		step := steps[taken]
		taken++
		if step.event != nil {
			announce = append(announce, announcement{event: *step.event})
			continue
		}
		rows, err := writer.service.traceRows(record, writer.nodeTypes, writer.seqBase+step.index, []NodeRun{step.run}, &writer.encoder)
		if err != nil {
			writer.service.log.Debug("live progress row could not be rendered", "execution", writer.record.ID, "node", step.run.NodeID, "error", err)
			continue
		}
		runs = append(runs, rows[0].run)
		rows[0].event.At = step.at
		row := rows[0].run
		announce = append(announce, announcement{event: rows[0].event, sequence: row.Sequence})
		bytes += rowBytes(row)
	}
	stored := writer.persist
	if writer.persist && len(runs) > 0 {
		if _, err := writer.service.executions.CreateNodeRuns(writer.ctx, writer.tenant, runs); err != nil {
			writer.service.log.Debug("live progress rows could not be persisted", "execution", writer.record.ID, "rows", len(runs), "error", err)
			stored = false
		}
	}
	published := make([]events.Event, 0, len(announce))
	for _, next := range announce {
		if next.sequence != 0 {
			if writer.persist && !stored {
				continue
			}
			writer.mu.Lock()
			if stored {
				writer.written[next.sequence] = true
			}
			writer.published[next.sequence] = true
			writer.mu.Unlock()
		}
		published = append(published, next.event)
	}
	writer.service.publish(published...)
	return taken
}

// wrote reports whether the live writer already persisted the row for one
// sequence. The suspend path asks before it writes a segment the runner has
// already handed over, so a suspension neither writes the same row twice nor
// publishes an event a subscriber has seen.
func (writer *traceWriter) wrote(sequence int) bool {
	if writer == nil {
		return false
	}
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.written[sequence]
}

// announced reports whether the live writer already published the event for
// one sequence. It differs from wrote only when progress is not persisted:
// the row is then written later, by the flush or the suspend, and must not be
// announced a second time when it is.
func (writer *traceWriter) announced(sequence int) bool {
	if writer == nil {
		return false
	}
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.published[sequence]
}

// failPersist settles an execution whose trace could not be written.
//
// Leaving it running is what made a broken trace expensive instead of visible:
// the row kept its lease, the lease expired, the next worker reclaimed the
// execution, deleted the trace and ran the whole graph — side effects included
// — only to fail at the same write. That is how one collision on a run index
// became a workflow that never stopped running (BUG-hfhzq6). Terminal, with the
// reason on the record, is the same failure reported once.
func (service *Service) failPersist(ctx context.Context, tenant repository.TenantScope, record execution.Record, document *workflow.Document, cause error) (bool, error) {
	now := time.Now().UTC()
	record.Status = execution.StatusFailed
	record.Output = json.RawMessage("null")
	record.Error = structuredError("execution.persist_failed", cause)
	record.FinishedAt = &now
	updated, err := service.storeEnd(ctx, tenant, record)
	if err != nil {
		// The fence is gone as well — the row was reclaimed or settled
		// elsewhere — so there is nothing left to mark, and the original cause
		// is the one worth reporting.
		return true, cause
	}
	name := ""
	if document != nil {
		name = document.Name
	}
	service.settled(ctx, updated, name, updated.Error)
	service.applySaving(ctx, updated, document)
	return true, cause
}

// Start launches a bounded worker pool. Every worker claims records from the
// durable repository, so queued work is shared across processes pointing at
// the same database — not tied to an HTTP request goroutine or to one
// process — and remains recoverable after a restart. A claim stamps a fenced
// lease owner, so of any number of workers racing for one execution exactly
// one wins. It also starts the expired-wait sweeper, so a forgotten approval
// resolves instead of staying suspended forever.
//
// ctx is the pool's hard stop: when it ends the workers stop claiming and every
// run they hold is cancelled at once. A graceful stop is Drain, which stops the
// claiming first and lets the runs in flight finish inside its window; a
// process shutting down on a signal should call Drain rather than end ctx.
func (service *Service) Start(ctx context.Context, maxConcurrent int) error {
	if maxConcurrent < 1 {
		return fmt.Errorf("engine max concurrent executions must be positive")
	}
	service.startOnce.Do(func() {
		service.capacity = maxConcurrent
		if service.places == nil && service.waitingRuns > 0 {
			service.places = newFastSlots(maxConcurrent)
			service.places.maxOut = service.waitingRuns
		}
		claimCtx, runCtx := service.lifecycle.start(ctx)
		if store, ok := service.executions.(interface{ ServeWorkers(time.Duration) }); ok {
			store.ServeWorkers(service.leaseDurationOrDefault())
		}
		for index := 1; index <= maxConcurrent; index++ {
			workerID := fmt.Sprintf("%s-%d", service.workerID, index)
			service.workers.Add(1)
			go func() {
				defer service.workers.Done()
				service.worker(claimCtx, runCtx, workerID, nil)
			}()
		}
		go service.pollQueue(claimCtx, maxConcurrent)
		if service.places != nil {
			service.workers.Add(1)
			go func() {
				defer service.workers.Done()
				service.extraWorker(claimCtx, runCtx, "small", smallRuns)
			}()
			service.workers.Add(1)
			go func() {
				defer service.workers.Done()
				service.extraWorker(claimCtx, runCtx, "others", othersRun)
			}()
		}
		if service.memory != nil {
			service.workers.Add(1)
			go func() {
				defer service.workers.Done()
				service.makeRoom(claimCtx, runCtx)
			}()
		}
		// The sweep re-queues and fails waits: new work for the pool, which a
		// draining process has stopped taking, so it ends with the claiming.
		go service.sweepLoop(claimCtx)
	})
	return nil
}

// drainSettleMargin caps the part of Drain's window kept back for settling the
// runs it has to cancel.
//
// Cancelling a run is not the end of it: the node has to notice, the trace is
// written in one transaction, the terminal status lands, and the lease is
// released. That is a few milliseconds on SQLite and on a healthy PostgreSQL,
// and two seconds is room for a slow network round trip several times over.
// A shorter window keeps a quarter of itself instead, so a small
// server.shutdown_timeout still leaves most of itself to the runs and never all
// of it.
const drainSettleMargin = 2 * time.Second

// drainGrace is how long Drain lets the runs in flight keep going before it
// cancels them: the time left before ctx's deadline, less min(drainSettleMargin,
// a quarter of it). Zero means cancel at once — a deadline already passed, which
// is what server.shutdown_timeout: 0 hands Drain. ok is false when ctx has no
// deadline, in which case the runs keep going until ctx itself ends.
func drainGrace(ctx context.Context, now time.Time) (time.Duration, bool) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0, false
	}
	remaining := deadline.Sub(now)
	if remaining <= 0 {
		return 0, true
	}
	margin := min(remaining/4, drainSettleMargin)
	return remaining - margin, true
}

// Drain stops the pool gracefully and waits for it, bounded by ctx.
//
// The workers stop claiming the moment it is called, so a queued execution
// stays queued for another process, and idle workers return at once. The runs
// already executing keep going: a rolling restart used to cancel whatever this
// process held at the first instant of the shutdown window, including a 200 ms
// HTTP call that would have finished in time. They are cancelled only when the
// window closes — ctx's deadline less the settle margin (see drainGrace) — or
// when ctx ends without a deadline.
//
// A run cancelled here is settled exactly as before: written as cancelled with
// its lease released, never left for a lease expiry to reclaim. Without that,
// shutdown is a lie the database tells on the next restart: the process exits
// with a run still in flight, the row stays `running`, the lease expires, and
// the workflow runs again from its trigger — every payment, message and API
// call it had already made happening a second time, with the final history
// showing one clean run. Waiting for the workers is what lets each of them
// settle its execution and release its lease before the process goes away,
// which is also why the terminal writes in runOnce deliberately do not use the
// cancelled context.
//
// The bound matters as much as the wait: a worker stuck in a node that ignores
// cancellation must not hold shutdown open forever. When ctx expires Drain
// returns its error, the caller exits anyway, and the lease expiry reclaims
// whatever was left — the same recovery as a crash, which is the honest floor.
func (service *Service) Drain(ctx context.Context) error {
	service.lifecycle.stopClaiming()
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.workers.Wait()
		// The runs have ended; what is left is to write them.
		if service.fast != nil {
			if lost := service.fast.recorder.close(ctx); lost > 0 {
				service.log.Error("the server stopped before the records of fast endpoints' last runs were written", "runs", lost)
			}
		}
		if service.inline != nil {
			if lost := service.inline.recorder.close(ctx); lost > 0 {
				service.log.Error("the server stopped before the outcomes of the last runs were written", "runs", lost)
			}
		}
		// How the last runs ended is told to the other processes before the
		// database closes.
		service.relay.wait(ctx)
	}()
	var windowClosed <-chan time.Time
	if grace, bounded := drainGrace(ctx, time.Now()); bounded {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		windowClosed = timer.C
	}
	select {
	case <-done:
		return nil
	case <-windowClosed:
	case <-ctx.Done():
	}
	service.lifecycle.cancelRuns()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		// Both may be ready when the last settlement lands as the deadline
		// passes; the settled pool is the answer that is true.
		select {
		case <-done:
			return nil
		default:
		}
		return ctx.Err()
	}
}

// drainLifecycle is the pair of contexts a started pool runs under and the
// switch Drain throws on them.
//
// claim ends when the pool must stop taking work: Drain begins, or Start's ctx
// ends. run is the parent of every run the pool's workers execute, and ends
// only when those runs must stop: Drain's window closes, or Start's ctx ends.
// Two contexts rather than one is the whole graceful drain — the signal that
// used to cancel both at once now ends only the first.
type drainLifecycle struct {
	mu       sync.Mutex
	stopped  bool
	claim    context.CancelFunc
	run      context.CancelFunc
	claimCtx context.Context
	runCtx   context.Context
	draining chan struct{}
}

// start derives the claim and run contexts from Start's ctx. A Drain that
// already ran leaves the claim context ended, so a pool started afterwards
// takes nothing.
func (lifecycle *drainLifecycle) start(ctx context.Context) (context.Context, context.Context) {
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	claimCtx, stopClaiming := context.WithCancel(ctx)
	runCtx, cancelRuns := context.WithCancel(ctx)
	lifecycle.claim = stopClaiming
	lifecycle.run = cancelRuns
	lifecycle.claimCtx, lifecycle.runCtx = claimCtx, runCtx
	if lifecycle.stopped {
		stopClaiming()
	}
	return claimCtx, runCtx
}

// enter admits one fast run: it is counted in group and runs under the pool's
// run context, so Drain waits for it and cancels it like a worker's run. ok is
// false once a drain has begun or before Start.
func (lifecycle *drainLifecycle) enter(group *sync.WaitGroup) (ctx context.Context, leave func(), ok bool) {
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	if lifecycle.stopped || lifecycle.runCtx == nil {
		return nil, nil, false
	}
	group.Add(1)
	return lifecycle.runCtx, group.Done, true
}

// stopClaiming ends the claim context and marks the drain begun. Idempotent.
func (lifecycle *drainLifecycle) stopClaiming() {
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	if lifecycle.stopped {
		return
	}
	lifecycle.stopped = true
	if lifecycle.claim != nil {
		lifecycle.claim()
	}
	if lifecycle.draining == nil {
		lifecycle.draining = make(chan struct{})
	}
	close(lifecycle.draining)
}

// cancelRuns ends the run context: every run the pool holds is cancelled and
// settles as cancelled. Idempotent, and a no-op before Start.
func (lifecycle *drainLifecycle) cancelRuns() {
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	if lifecycle.run != nil {
		lifecycle.run()
	}
}

// drainBegun is closed once Drain has stopped the claiming.
func (lifecycle *drainLifecycle) drainBegun() <-chan struct{} {
	lifecycle.mu.Lock()
	defer lifecycle.mu.Unlock()
	if lifecycle.draining == nil {
		lifecycle.draining = make(chan struct{})
	}
	return lifecycle.draining
}

// worker claims and runs executions until claimCtx ends. The claim is gated on
// claimCtx and the run executes under runCtx, so a drain that ends claimCtx
// lets the run this worker is in finish before the worker returns. It returns before it
// looks for another run as well, once leaves says so.
func (service *Service) worker(claimCtx, runCtx context.Context, workerID string, leaves func() bool) {
	for {
		if claimCtx.Err() != nil {
			return
		}
		if leaves != nil && leaves() {
			// It may have been woken for a run.
			service.wakeOne()
			return
		}
		worked, err := service.runOnce(claimCtx, runCtx, workerID, anyRun, service.shortage.claimOf())
		service.logIteration(claimCtx, workerID, worked, err)
		if worked {
			continue
		}
		select {
		case <-claimCtx.Done():
			return
		case <-service.wake:
		}
	}
}

// logIteration says what went wrong in one round of a worker.
func (service *Service) logIteration(claimCtx context.Context, workerID string, worked bool, err error) {
	// Logged rather than discarded. This error was assigned to _, and the
	// silence is what let a PostgreSQL type mismatch repeat every
	// customer's workflow once a minute without a line anywhere at any
	// severity: the write of the terminal status was rejected, the lease
	// expired, the row was reclaimed, and the whole thing ran again.
	//
	// Not fatal, and not a reason to stop the worker: a failure to record
	// one execution's outcome must not stop the others from running. The
	// point is only that it stops being invisible — during a shutdown
	// too, where a settlement that failed is the line an operator needs.
	// A claim the stop itself interrupted is not a failure and stays quiet.
	if err != nil && (claimCtx.Err() == nil || !errors.Is(err, context.Canceled)) {
		// A database that is away fails every look for work, many times a
		// second.
		level := slog.LevelError
		if !worked && !service.claimFailures.due(err.Error(), time.Now()) {
			level = slog.LevelDebug
		}
		service.log.Log(context.Background(), level, "worker iteration failed", "worker", workerID, "error", err)
	}
}

// extraWorker is a worker beside the others, which begins one run at a time where they
// can't.
//
// One is for smallRuns, for the time in which large runs wait for memory. The others get
// none of the places that those left, and may all be busy with such a run, so a small
// one in the queue would wait as long as they do. This one begins on such a place. It does not keep large runs from their turn: it begins only
// where they could not, and when a small run gives its place back, the other workers are
// asked first.
//
// The other is for othersRun, for the time in which long runs of some tenants have all
// places.
func (service *Service) extraWorker(claimCtx, runCtx context.Context, name, what string) {
	workerID := service.workerID + "-" + name
	for claimCtx.Err() == nil {
		worked, err := service.runOnce(claimCtx, runCtx, workerID, what, repository.ClaimOf{})
		service.logIteration(claimCtx, workerID, worked, err)
		if worked {
			continue
		}
		// The wakes are for the others.
		select {
		case <-claimCtx.Done():
		case <-time.After(service.pollIntervalOrDefault()):
		}
	}
}

// smallRuns is which runs are small as far as is known: they start with little, their
// workflow had no large run lately, and they were not put back.
func (service *Service) smallRuns() repository.ClaimOf {
	of := service.shortage.claimOf()
	of.Text, of.NotOf = lightRun, service.places.large()
	return of
}

// idlePollsPerInterval is how many times one process looks at the queue in a poll
// interval, once its pool has that many workers.
//
// Every idle worker used to look for itself, so a pool of 32 asked an empty
// queue 320 times a second, and that was most of what an idle server cost its
// database. Work queued in this process wakes a worker at once; the poll finds
// what another process queued, and four looks per interval keep that wait as
// short as a pool of four had it.
//
// With nothing to find the looks come further and further apart, down to one in
// slowestLook, which costs an idle server a tenth. Every wake and every run found
// brings the pace back.
const (
	idlePollsPerInterval = 4
	slowestLook          = 250 * time.Millisecond
)

// pollQueue wakes one idle worker, again and again, until claimCtx ends. With
// every worker busy the wake waits for the first to come free, which looks at
// the queue again anyway.
func (service *Service) pollQueue(claimCtx context.Context, workers int) {
	fastest := max(service.pollIntervalOrDefault()/time.Duration(min(max(workers, 1), idlePollsPerInterval)), time.Millisecond)
	pause := fastest
	timer := time.NewTimer(pause)
	defer timer.Stop()
	for {
		select {
		case <-claimCtx.Done():
			return
		case <-service.hurry:
			pause = fastest
		case <-timer.C:
			if service.news.Swap(false) {
				pause = fastest
			} else {
				pause = max(min(pause+pause/4, slowestLook), fastest)
			}
			service.wakeOne()
		}
		service.slowed.Store(pause > fastest)
		timer.Reset(pause)
	}
}

// pollIntervalOrDefault is the pool's idle wait. NewService already defaults
// it, so the guard here is only for a Service built before the field existed.
func (service *Service) pollIntervalOrDefault() time.Duration {
	if service.pollInterval <= 0 {
		return 100 * time.Millisecond
	}
	return service.pollInterval
}

// pollCancellation watches the durable row for a cancellation request and
// interrupts the run holding it. It is the floor under WatchCancellations:
// the notice arrives in milliseconds when the listener is healthy, and this
// poll finds the same row within one tick when it is not. Poll errors are
// best effort — the next tick retries — so a blip costs latency, never a
// stuck run, and the watcher exits with the run it guards.
//
// It reads one execution's status and nothing else. Reading the whole record
// meant loading every node-run payload this execution had written, ten times a
// second, for an answer that is one small column — which is the largest,
// dumbest reader of the biggest rows in the database.
func (service *Service) pollCancellation(runCtx context.Context, cancel context.CancelFunc, tenant repository.TenantScope, executionID string, stop <-chan struct{}) {
	pause := time.NewTimer(service.cancellationPause())
	defer pause.Stop()
	for {
		select {
		case <-runCtx.Done():
			return
		case <-stop:
			return
		case <-pause.C:
		}
		pause.Reset(service.cancellationPause())
		pollCtx, stopPoll := context.WithTimeout(context.Background(), 5*time.Second)
		_, cancelling, err := service.executions.ExecutionState(pollCtx, tenant, executionID)
		stopPoll()
		if err != nil {
			continue
		}
		if cancelling {
			cancel()
			return
		}
	}
}

// cancellationPause is the time between two looks of a run for its cancellation. Hundreds
// may wait for other services at once, and together they look no more often than
// cancellationLooks do.
func (service *Service) cancellationPause() time.Duration {
	service.activeMu.Lock()
	runs := len(service.active)
	service.activeMu.Unlock()
	return service.pollIntervalOrDefault() * time.Duration(max(runs, cancellationLooks)) / cancellationLooks
}

const cancellationLooks = 32

// publish delivers a standardized event when a broker is configured, and
// relays its identifiers to listening processes when a relay is configured.
//
// It is deliberately fire and forget: the caller has already persisted the
// state the event describes, so a dropped event costs a live update, never
// correctness.
func (service *Service) publish(published ...events.Event) {
	if service.events != nil {
		for _, event := range published {
			service.events.Publish(event)
		}
	}
	service.notifyEvents(published)
}

// Events exposes the broker so the API can open live feeds without reaching
// through the service for unrelated state.
func (service *Service) Events() *events.Broker {
	return service.events
}

// Wake asks idle workers to poll immediately after an API queues work.
func (service *Service) Wake() {
	service.news.Store(true)
	service.wakeOne()
	if service.slowed.Load() {
		// More may have come than the one that is woken takes.
		select {
		case service.hurry <- struct{}{}:
		default:
		}
	}
}

func (service *Service) wakeOne() {
	select {
	case service.wake <- struct{}{}:
	default:
	}
}

// InFlight reports how many executions this process is running right now.
//
// For the metrics gauge that reads against the worker pool's size: both are
// per-process numbers, so a scrape of each process says how close that
// process is to its own ceiling.
func (service *Service) InFlight() int {
	service.activeMu.Lock()
	defer service.activeMu.Unlock()
	running := len(service.active)
	if service.fast != nil {
		running += int(service.fast.running.Load())
	}
	if service.inline != nil {
		running += int(service.inline.unstored.Load())
	}
	return running
}

// Capacity reports the worker pool size Start was given, zero before Start.
// The counterpart of InFlight for the same gauge family.
func (service *Service) Capacity() int {
	return service.capacity
}

func (service *Service) run(ctx context.Context, record execution.Record, document workflow.Document, admitted admission, resume resumeURLs, trace *traceWriter) (Result, error) {
	return service.runWithStack(ctx, record, document, []string{record.WorkflowID}, &admitted, resume, trace, nil)
}

// compile turns a stored document into a plan under the catalogue the
// execution's tenant may see. It is the one place the engine compiles, so
// every path that reaches a run — manual, webhook, schedule, sub-workflow,
// error workflow, resumed wait — is gated by the same question: may this
// tenant use these nodes.
//
// Pinned data replays in a manual run only. Every other run — webhook,
// schedule, poll, host event, sub-workflow, error workflow, and the retry of
// one of those — compiles the document without its pins and executes the
// node, which is what n8n's production executions do.
//
// Every run here is of a version already let in — by activation, or by the
// manual run's own queueing — so it compiles as an admitted version
// (workflow.CompileAdmitted): a required field left blank is not refused here
// when it was not refused there, and an active workflow saved before blanks
// counted as missing keeps running.
func (service *Service) compile(record execution.Record, document workflow.Document) (workflow.IR, error) {
	if record.Trigger != execution.TriggerManual {
		return workflow.CompileAdmittedUnpinned(document, workflow.CatalogFor(service.catalog, record.TenantID))
	}
	if record.DestinationNodeID != "" {
		return workflow.CompileAdmittedUpTo(document, workflow.CatalogFor(service.catalog, record.TenantID), workflow.StopAt{
			NodeID: record.DestinationNodeID, Exclusive: record.DestinationMode == execution.DestinationExclusive,
		})
	}
	return workflow.CompileAdmitted(document, workflow.CatalogFor(service.catalog, record.TenantID))
}

// runWithStack is run with the call chain that reached this execution.
//
// A top-level run's stack is just itself; a sub-workflow's carries every
// workflow above it, which is what lets the next call refuse a cycle by name.
// Its claims are those of the run that called it, as the two start again together.
func (service *Service) runWithStack(ctx context.Context, record execution.Record, document workflow.Document, stack []string, admitted *admission, resume resumeURLs, trace *traceWriter, claims *runClaims) (Result, error) {
	ir, err := service.compile(record, document)
	if err != nil {
		return Result{}, err
	}
	item, counted, err := admitted.item(ctx, record.Input)
	if err != nil {
		return Result{}, err
	}
	request := service.newRequest(record, document, stack, resume, trace)
	request.Credentials = patientCredentials{service, request.Credentials}
	if err := service.readFor(ctx, record, document, &request); err != nil {
		return Result{}, err
	}
	request.Input, request.inputCounted = item, counted
	request.TriggerNodeID = record.TriggerNodeID
	if claims != nil {
		request.Execution.claims = claims
	}
	return service.runner.Run(ctx, ir, request)
}

// readFor has the request carry what is read of the database before the first step.
func (service *Service) readFor(ctx context.Context, record execution.Record, document workflow.Document, request *Request) error {
	read := func() (err error) {
		if request.Vars, err = service.variablesFor(ctx, record.TenantID, request.Execution.FromStaging); err != nil {
			return err
		}
		// A partial run that suspended resumes as the same partial run: the graph
		// its checkpoint was taken in is the narrowed one.
		request.Partial, err = service.partialFor(ctx, record, document)
		return err
	}
	if len(request.Execution.Stack) > 1 {
		// A called run can't begin later on its own: a step of its caller waits for it.
		return service.untilAnswered(ctx, lostOrPassing, read)
	}
	return service.beforeSteps(ctx, record, read)
}

// patientCredentials is what the steps of a stored run have for its credentials. They
// wait for a database that is away, as the run does with what it has done.
type patientCredentials struct {
	service *Service
	next    CredentialResolver
}

func (resolver patientCredentials) ResolveCredential(ctx context.Context, credentialID string) (credential Credential, err error) {
	// A connection that was lost may be the one to a service that renews a token.
	err = resolver.service.untilAnswered(ctx, database.Passing, func() (err error) {
		credential, err = resolver.next.ResolveCredential(ctx, credentialID)
		return err
	})
	return credential, err
}

// tenantCredentials binds credential resolution to the tenant that owns the
// running execution, so a workflow can never name a credential from another
// tenant even if it guesses the ID.
// NewTenantCredentials builds a resolver confined to one tenant.
//
// Exported so a webhook lifecycle hook resolves secrets through exactly the
// same tenant-scoped path an executor does, rather than a parallel one that
// could quietly miss the scoping.
func NewTenantCredentials(store CredentialStore, tenant repository.TenantScope) CredentialResolver {
	return &tenantCredentials{store: store, tenant: tenant}
}

type tenantCredentials struct {
	store  CredentialStore
	tenant repository.TenantScope
	// staging is the scope of a run on staging. Its document names staging's own
	// credentials already; this refuses any other.
	staging *workflow.StagingScope
}

// missingCredentialError is a node naming a credential this tenant no longer
// has — almost always one deleted after the workflow was activated. The
// caller wraps it with the node's name, so the run error says which node and
// which credential, and what to do. It still unwraps to the store's
// ErrNotFound for anything that classifies by it.
type missingCredentialError struct {
	id    string
	cause error
}

func (err *missingCredentialError) Error() string {
	return fmt.Sprintf("credential %q no longer exists in this workspace: attach another credential to this node", err.id)
}

func (err *missingCredentialError) Unwrap() error { return err.cause }

// TriggerProblem is what a trigger that polls or consumes shows of this error.
func (err *missingCredentialError) TriggerProblem() triggerproblem.Code {
	return triggerproblem.CredentialMissing
}

func (resolver *tenantCredentials) ResolveCredential(ctx context.Context, credentialID string) (Credential, error) {
	if resolver == nil || resolver.store == nil {
		return Credential{}, fmt.Errorf("credential storage is not configured")
	}
	credentialID, err := resolver.staging.Credential(credentialID)
	if err != nil {
		return Credential{}, err
	}
	record, fields, err := resolver.store.Resolve(ctx, resolver.tenant, credentialID)
	if errors.Is(err, repository.ErrNotFound) {
		return Credential{}, &missingCredentialError{id: credentialID, cause: err}
	}
	if err != nil {
		// A token that could not be fetched because the network failed says so
		// itself. Any other failure is the credential's own.
		problem := triggerproblem.Of(err)
		if problem == triggerproblem.Other {
			problem = triggerproblem.CredentialUnusable
		}
		return Credential{}, triggerproblem.As(problem, fmt.Errorf("resolve credential: %w", err))
	}
	return Credential{
		ID: record.ID, Name: record.Name, Type: record.Type,
		Fields: fields, AllowedDomains: record.AllowedDomains,
	}, nil
}

// QueueWebhook persists a queued execution for a resolved webhook binding and
// wakes an idle worker.
//
// The trigger surface goes through the same durable queue as a manual run, so
// a webhook cannot bypass lifecycle, validation, or execution-record rules.
func (service *Service) QueueWebhook(ctx context.Context, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error) {
	executionID, err := workflow.NewID("exec")
	if err != nil {
		return execution.Record{}, err
	}
	record, err := service.QueueWebhookClaimed(ctx, executionID, repository.QueuedClaim{}, binding, payload)
	if err != nil && ctx.Err() != nil {
		// The time may have run out after the run was stored. Only here is it known
		// under which ID.
		look, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if stored, readErr := service.GetOutline(look, repository.TenantScope{ID: binding.TenantID}, executionID); readErr == nil {
			service.Wake()
			return stored, nil
		}
		return execution.Record{}, fmt.Errorf("%w: %w", context.Cause(ctx), err)
	}
	return record, err
}

// QueueWebhookClaimed is QueueWebhook under an execution ID the caller minted
// and named in the delivery's claim. A second call with the same ID fails,
// which is what lets the webhook boundary try again when it cannot know
// whether the first one arrived.
func (service *Service) QueueWebhookClaimed(ctx context.Context, executionID string, claim repository.QueuedClaim, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error) {
	// The binding already names the node that owns this path, so the run starts
	// from that webhook alone — a workflow with a nightly schedule beside it
	// must not fire the schedule on a delivery.
	record, err := service.queueClaimed(ctx,
		repository.TenantScope{ID: binding.TenantID}, claim, executionID, binding.WorkflowID, binding.WorkflowVersionID,
		execution.TriggerWebhook, binding.NodeID, payload)
	if err != nil {
		return execution.Record{}, err
	}
	// Whoever sent it waits for the run, maybe for long, and needs no text of it.
	record.Input = nil
	return record, nil
}

// QueueWebhookFiles is QueueWebhook for a chat message that brought files.
//
// The files are stored under the execution before it is queued, and its input
// names them (chatfiles.Key), so their contents are in binary storage and never
// in the execution record. payload is the message without them, a JSON object.
func (service *Service) QueueWebhookFiles(ctx context.Context, binding repository.WebhookBinding, payload json.RawMessage, files []chatfiles.File) (execution.Record, error) {
	if service.binaries == nil {
		return execution.Record{}, binary.ErrNotConfigured
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
		return execution.Record{}, fmt.Errorf("a message with files must be a JSON object")
	}
	var record execution.Record
	err := chatfiles.Queue(ctx, service.binaries, binding.TenantID,
		func(scope binary.Scope) (json.RawMessage, error) {
			entries, err := chatfiles.Store(service.binaries, scope, files)
			if err != nil {
				return nil, err
			}
			if fields[chatfiles.Key], err = json.Marshal(entries); err != nil {
				return nil, err
			}
			return json.Marshal(fields)
		},
		func(executionID string, input json.RawMessage) (err error) {
			record, err = service.queueTriggeredAs(ctx,
				repository.TenantScope{ID: binding.TenantID}, executionID, binding.WorkflowID, binding.WorkflowVersionID,
				execution.TriggerWebhook, binding.NodeID, input)
			return err
		})
	if err != nil {
		return execution.Record{}, err
	}
	return record, nil
}

// AdmitWebhook reports execution.ErrTenantQueueFull once tenantID has
// maxQueuedPerTenant executions waiting. The HTTP webhook boundary asks it
// before taking a delivery: that surface is the one a party outside the
// deployment can drive, and its sender can retry. A trigger that consumes from
// a message broker asks it too and waits, because what it has not taken stays
// with the broker (see package consumer). QueueWebhook itself is not
// bounded, because it also takes Telegram's polled updates, whose offset has
// already moved on, and a schedule or poll item refused there would simply
// be lost.
func (service *Service) AdmitWebhook(ctx context.Context, tenantID string) error {
	if service.maxQueuedPerTenant <= 0 {
		return nil
	}
	counter, ok := service.executions.(tenantQueueCounter)
	if !ok {
		return nil
	}
	queued, err := counter.QueuedFor(ctx, repository.TenantScope{ID: tenantID})
	if err != nil {
		return err
	}
	if queued >= service.maxQueuedPerTenant {
		return fmt.Errorf("%w (%d queued, the limit is %d)", execution.ErrTenantQueueFull, queued, service.maxQueuedPerTenant)
	}
	return nil
}

// QueueScheduled persists a queued execution for a due schedule. It answers with
// an *execution.MonthlyLimitError for a tenant that has used its runs for the
// month: this time is passed over, and nothing is made up for later.
func (service *Service) QueueScheduled(ctx context.Context, tenantID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error) {
	if err := service.AdmitMonth(ctx, tenantID); err != nil {
		return execution.Record{}, err
	}
	record, err := service.queueTriggered(ctx,
		repository.TenantScope{ID: tenantID}, workflowID, versionID,
		execution.TriggerSchedule, triggerNodeID, payload)
	if err != nil {
		return execution.Record{}, err
	}
	return record, nil
}

// QueuePolled persists a queued execution for one item of a poll, under the ID the
// poller gave it. An item that is queued already stays as it is.
func (service *Service) QueuePolled(ctx context.Context, executionID, tenantID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) error {
	_, err := service.queueTriggeredAs(ctx,
		repository.TenantScope{ID: tenantID}, executionID, workflowID, versionID,
		execution.TriggerPoll, triggerNodeID, payload)
	if errors.Is(err, repository.ErrAlreadyQueued) {
		return nil
	}
	return err
}

// QueueConsumed persists a queued execution for one message a consuming
// trigger received, under the ID the caller minted and with the claim that
// names it, if any.
func (service *Service) QueueConsumed(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error) {
	record, err := service.queueClaimed(ctx, tenant, claim, executionID, workflowID, versionID,
		execution.TriggerQueue, triggerNodeID, payload)
	if err != nil {
		return execution.Record{}, err
	}
	return record, nil
}

// QueueHostEvent persists a queued execution for one published host event.
//
// The fan-out lives in internal/hostevents; this is the one queue step it
// lands on, shaped like the schedule and poll steps so every triggered path
// into the durable queue reads the same. The caller mints the execution's ID,
// as for QueueWebhookClaimed.
func (service *Service) QueueHostEvent(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error) {
	record, err := service.queueClaimed(ctx, tenant, claim, executionID, workflowID, versionID,
		execution.TriggerHostEvent, triggerNodeID, payload)
	if err != nil {
		return execution.Record{}, err
	}
	return record, nil
}

// QueueTool persists a queued execution for one call of a published tool.
func (service *Service) QueueTool(ctx context.Context, tenant repository.TenantScope, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error) {
	record, err := service.queueTriggered(ctx, tenant, workflowID, versionID,
		execution.TriggerTool, triggerNodeID, payload)
	if err != nil {
		return execution.Record{}, err
	}
	return record, nil
}

// Cancel requests durable cancellation, interrupts the matching in-process
// worker immediately when it is currently running on this instance, and
// relays the interrupt to the process holding the lease when it runs
// elsewhere. The row is the floor: a holder that misses the notice still
// finds cancelling on its next status poll and stops between nodes.
func (service *Service) Cancel(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error) {
	// Read before the cancel lands so a repeated request for a run that is
	// already cancelled re-announces it, as it always has, without writing a
	// second terminal line for one execution.
	before, _, beforeErr := service.executions.ExecutionState(ctx, tenant, executionID)
	record, err := service.executions.Cancel(ctx, tenant, executionID)
	if err != nil {
		return execution.Record{}, err
	}
	if record.Status == execution.StatusCancelling {
		service.activeMu.Lock()
		cancel := service.active[executionID]
		service.activeMu.Unlock()
		if cancel != nil {
			cancel()
		}
		service.notifyCancel(record.TenantID, record.ID)
	}
	if record.Status == execution.StatusCancelled {
		// A waiting run was stopped on its wait node, and the store recorded
		// that node as cancelled. Announce the row before the execution's own
		// event, so an open page stops showing the node as waiting: the live
		// feed last said "waiting" about it, and nothing else would correct
		// that until a reload.
		for _, run := range record.NodeRuns {
			if run.Status != execution.StatusCancelled {
				continue
			}
			service.publish(events.Event{
				TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
				NodeID: run.NodeID, Type: events.NodeFailed, Status: run.Status, Sequence: run.Sequence, RunIndex: run.RunIndex,
			})
		}
		// Queued work is cancelled without ever being claimed, so no worker
		// will publish a terminal event for it.
		firstTime := beforeErr != nil || before != execution.StatusCancelled
		service.announce(ctx, record, "", nil, firstTime)
		// A queued or waiting run this call ended: no worker settles it, so
		// its save settings are applied here. A repeated cancel of a run that
		// was already cancelled marks nothing twice.
		if firstTime {
			service.applySaving(ctx, record, nil)
			service.endLastWait(ctx, record)
		}
	}
	return record, nil
}

// CheckRunInput refuses a run input that no run could start from, so the
// request that carries it is told rather than the run it would have queued.
func CheckRunInput(payload json.RawMessage) error {
	_, err := inputItem(payload)
	return err
}

// inputItem reads a run's input as the item its trigger emits. An item is a
// JSON object, so nothing else can be one; no input at all is an empty item.
func inputItem(payload json.RawMessage) (workflow.Item, error) {
	if len(payload) == 0 || string(payload) == "null" {
		return workflow.Item{JSON: map[string]any{}}, nil
	}
	var input map[string]any
	if err := decodeItems(payload, &input); err != nil {
		if kind := jsonKind(payload); json.Valid(payload) && kind != "object" {
			return workflow.Item{}, fmt.Errorf(`the run input must be a JSON object, such as {"name": "Ada"}, but it is a JSON %s`, kind)
		}
		return workflow.Item{}, fmt.Errorf("the run input could not be read as a JSON object: %w", err)
	}
	if input == nil {
		input = map[string]any{}
	}
	return workflow.Item{JSON: input}, nil
}

func structuredError(code string, err error) json.RawMessage {
	payload, marshalErr := json.Marshal(map[string]string{"code": code, "message": err.Error()})
	if marshalErr != nil {
		return json.RawMessage(`{"code":"execution.failed","message":"execution failed"}`)
	}
	return payload
}

// attemptOf is the attempt number a node run belongs to.
//
// The persistence layer has carried an Attempt column with a unique index on
// (execution, node, attempt) since V1 and the service wrote 1 into every row,
// so a retried node would have collided with itself the moment retries existed.
// A run recorded before attempts were tracked reports 0; treating that as the
// first attempt keeps those rows valid.
func attemptOf(run NodeRun) int {
	if run.Attempt < 1 {
		return 1
	}
	return run.Attempt
}

// runErrorWorkflow starts the workflow a failed run names as its error
// workflow, if it names one.
//
// n8n's settings.errorWorkflow: a workflow carries the ID of another workflow
// to run when it fails, and that workflow starts from an Error Trigger with the
// error. It runs the error workflow's latest revision whether or not it is
// active, as n8n does: an alerting workflow somebody saved and never activated
// was skipped, and the only trace of that was this function's log line.
//
// Best effort and logged, deliberately: an error workflow that cannot be
// started — it was deleted, it fails itself — must not change
// the outcome of the execution that already failed, and it must not turn a
// failed execution into a worker that reports an error nobody can act on.
func (service *Service) runErrorWorkflow(ctx context.Context, tenant repository.TenantScope, record execution.Record, document workflow.Document, result Result, code string, runErr error) {
	target := errorWorkflowID(document)
	if target == "" {
		return
	}
	// ctx bounds the error workflow's run; the notes on the failed execution
	// are writes about a run that has already settled, and must land even
	// when ctx ended while the error workflow ran.
	noteCtx := context.WithoutCancel(ctx)
	if target == record.WorkflowID {
		// A workflow naming itself would recurse: the error run fails, which
		// starts the error run again. Refused here rather than left to the call
		// stack, because this is a configuration mistake worth naming.
		service.log.Warn("error workflow names its own workflow; not starting it",
			"execution", record.ID, "workflow", record.WorkflowID)
		service.noteErrorWorkflow(noteCtx, tenant, record.ID, map[string]any{
			"errorWorkflowId": target, "errorWorkflowError": "the error workflow names its own workflow, so it was not started",
		})
		return
	}
	placeAgain(ctx)
	item := errorWorkflowItem(record, document, result, code, runErr, service.publicBaseURL)
	if service.errorTriggerType == "" {
		service.log.Warn("no error trigger type is configured; the error workflow starts from every root",
			"execution", record.ID, "errorWorkflow", target)
	}
	account := runmemory.From(ctx).ForErrorWorkflow()
	defer account.Close()
	invoked, err := service.invokeWorkflow(runmemory.With(ctx, account), ExecutionContext{
		ID: record.ID, Mode: string(record.Trigger), Test: record.Test, TenantID: record.TenantID,
		WorkflowID: record.WorkflowID, Stack: []string{record.WorkflowID}, FromStaging: record.FromStaging,
	}, WorkflowCall{WorkflowID: target, Items: []workflow.Item{item}}, service.errorTriggerSelector, true)
	// The failed execution names what its failure started — the run, or why
	// there is none — where its page shows the error. The child's parent link
	// answers the question from the other side only.
	note := map[string]any{"errorWorkflowId": target}
	if invoked.ExecutionID != "" {
		note["errorExecutionId"] = invoked.ExecutionID
	}
	if err != nil {
		note["errorWorkflowError"] = err.Error()
	}
	service.noteErrorWorkflow(noteCtx, tenant, record.ID, note)
	if err != nil {
		service.log.Error("error workflow failed", "execution", record.ID, "errorWorkflow", target, "error", err)
		return
	}
	service.log.Info("error workflow started", "execution", record.ID, "errorWorkflow", target, "errorExecution", invoked.ExecutionID)
}

// noteErrorWorkflow records on a failed execution what its error workflow did.
// Logged rather than returned, like the error workflow itself: the execution
// has already failed, and a note that cannot be written must not change that.
func (service *Service) noteErrorWorkflow(ctx context.Context, tenant repository.TenantScope, executionID string, fields map[string]any) {
	if err := service.executions.AnnotateFailure(ctx, tenant, executionID, fields); err != nil {
		service.log.Error("record error workflow on the failed execution", "execution", executionID, "error", err)
	}
}

// errorTriggerSelector names the node an error workflow starts from.
func (service *Service) errorTriggerSelector(document workflow.Document) string {
	if service.errorTriggerType == "" {
		return ""
	}
	for _, node := range document.Nodes {
		if node.Type == service.errorTriggerType {
			return node.ID
		}
	}
	return ""
}

// errorWorkflowID reads the workflow named in the document's settings.
//
// The setting is n8n's, and it is a workflow ID rather than a name: the
// imported documents carry exactly that, and resolving a name would make the
// error workflow a workflow somebody can rename into silence.
func errorWorkflowID(document workflow.Document) string {
	declared, _ := document.Settings[errorWorkflowSetting].(string)
	return strings.TrimSpace(declared)
}

// errorWorkflowSetting names the document setting holding the error workflow.
const errorWorkflowSetting = "errorWorkflow"

// errorWorkflowItem builds the item an Error Trigger receives.
//
// The shape is n8n's, because the workflow on the other side is usually one
// imported from n8n and reads `{{ $json.execution.error.message }}`,
// `{{ $json.execution.id }}` and `{{ $json.workflow.name }}`. Renaming or
// flattening those keys would make every imported error workflow silently
// report nothing, which is worse than a failure it cannot report.
//
// lastNodeExecuted is the node's name, as n8n's is: an alert prints it, and an
// ID is a handle nobody reading the alert knows. url links to the failed run's
// page under the public base URL, path-only when none is configured, like the
// resume links. stack is the message and the node it was raised in: a Go
// failure carries no JavaScript stack, and an error workflow reading
// `error.stack` must not get undefined.
func errorWorkflowItem(record execution.Record, document workflow.Document, result Result, code string, runErr error, publicBaseURL string) workflow.Item {
	message := "the workflow failed"
	if runErr != nil {
		message = runErr.Error()
	}
	errorDetail := map[string]any{"message": message, "stack": message, "code": code, "timestamp": time.Now().UTC().Format(time.RFC3339)}
	lastNode := ""
	for _, run := range result.NodeRuns {
		if run.Error == nil {
			continue
		}
		lastNode = run.NodeID
		for _, node := range document.Nodes {
			if node.ID == run.NodeID {
				lastNode = node.Name
				errorDetail["node"] = map[string]any{"id": node.ID, "name": node.Name, "type": node.Type}
				errorDetail["stack"] = fmt.Sprintf("%s\n    at %s (%s)", message, node.Name, node.Type)
				break
			}
		}
	}
	// Both modes report how the failed execution was started: the error run is
	// a consequence of that trigger, and an error workflow that branches on
	// "was this a webhook or a schedule" is reading the run that failed.
	return workflow.Item{JSON: map[string]any{
		"execution": map[string]any{
			"id":               record.ID,
			"url":              publicBaseURL + ExecutionPath(record.ID),
			"mode":             string(record.Trigger),
			"lastNodeExecuted": lastNode,
			"error":            errorDetail,
		},
		"workflow": map[string]any{"id": record.WorkflowID, "name": document.Name},
		"trigger":  map[string]any{"mode": string(record.Trigger)},
	}}
}

// ExecutionPath is the dashboard page of one execution.
func ExecutionPath(executionID string) string {
	return "/executions/" + executionID
}

// MaxWorkflowCallDepth bounds how deep a chain of sub-workflow calls may go.
//
// A limit beside the cycle check rather than instead of it. The stack refuses a
// workflow that calls itself, directly or through others, but a chain of
// distinct workflows a hundred deep is still a runaway — and every level of it
// holds the caller's goroutine and its stack frame.
const MaxWorkflowCallDepth = 16

// InvokeWorkflow runs another workflow of the same tenant, inline.
//
// Inline, in the calling worker's goroutine, is the whole design. The obvious
// alternative — write a queued child record and let the worker pool pick it up
// while the parent blocks waiting for it — deadlocks the moment the call depth
// reaches the pool size. That pool defaults to ten, so ten nested calls would
// hang the entire installation with no error anywhere: every worker waiting on
// a child no worker is left to run.
//
// The child still gets a durable execution record, with the parent's ID on it,
// so the chain is visible in history and in the events stream. It is created
// already running and already claimed, because a queued one would be visible to
// ClaimNext and could be run a second time in parallel with this one.
//
// A detached call (WorkflowCall.Detach) is the exception, and safe because
// nobody waits for it: it is queued, and a worker runs it when one is free.
func (service *Service) InvokeWorkflow(ctx context.Context, parent ExecutionContext, call WorkflowCall) (WorkflowCallResult, error) {
	target, err := parent.Staging.Workflow(strings.TrimSpace(call.WorkflowID))
	if err != nil {
		return WorkflowCallResult{}, err
	}
	call.WorkflowID = target
	if call.Detach {
		return service.queueWorkflow(ctx, parent, call)
	}
	return service.invokeWorkflow(ctx, parent, call, service.subworkflowTrigger, false)
}

// invokeWorkflow runs another workflow inline, starting from the root the
// selector names.
//
// The selector is the caller's: a sub-workflow call starts from the workflow's
// own sub-workflow trigger, while an error workflow starts from its Error
// Trigger, and both must be confined to that branch — a workflow carrying a
// webhook beside the trigger it was called for must not also post to it.
//
// latestRevision runs the workflow's latest revision, active or not, which is
// what an error workflow runs; a called sub-workflow runs its active one.
func (service *Service) invokeWorkflow(ctx context.Context, parent ExecutionContext, call WorkflowCall, selectTrigger func(workflow.Document) string, latestRevision bool) (WorkflowCallResult, error) {
	if service == nil || service.executions == nil {
		return WorkflowCallResult{}, fmt.Errorf("this runtime cannot run sub-workflows")
	}
	target := strings.TrimSpace(call.WorkflowID)
	if target == "" {
		return WorkflowCallResult{}, fmt.Errorf("a sub-workflow call needs a workflow to run")
	}
	if err := checkCallStack(parent.Stack, target); err != nil {
		return WorkflowCallResult{}, err
	}

	tenant := repository.TenantScope{ID: parent.TenantID}
	handed, err := handOver(ctx, call)
	if err != nil {
		return WorkflowCallResult{}, err
	}
	input, _, err := callInput(call.Items)
	if err != nil {
		handed()
		return WorkflowCallResult{}, fmt.Errorf("encode sub-workflow input: %w", err)
	}
	executionID, err := workflow.NewID("exec")
	if err != nil {
		handed()
		return WorkflowCallResult{}, err
	}
	var leaseUntil time.Time
	var record execution.Record
	var document workflow.Document
	err = service.startWithFiles(parent.TenantID, parent.ID, executionID, false, call.Items, func() error {
		return service.untilAnswered(ctx, lostOrPassing, func() (err error) {
			leaseUntil = time.Now().Add(service.leaseDurationOrDefault())
			record, document, err = service.executions.StartChild(ctx, tenant, repository.ChildExecution{
				ExecutionID: executionID, WorkflowID: target, ParentExecutionID: parent.ID,
				Input: input, SelectTrigger: selectTrigger, LatestRevision: latestRevision,
				LeaseOwner: service.workerID, LeaseUntil: leaseUntil.UTC(),
				Test: parent.Test, FromStaging: parent.FromStaging,
			})
			return err
		})
	})
	handed()
	if err != nil {
		return WorkflowCallResult{}, err
	}
	defer runmemory.From(ctx).Input(record.Input)()
	// A child runs inline in this goroutine but is still a durable execution
	// with a lease of its own, and a workflow whose executionTimeout is longer
	// than the lease would otherwise outlive its own claim mid-call and be
	// reclaimed by a worker that runs it in parallel with this one. Renewed the
	// way a top-level run is, for the run and the trace write after it. No
	// cancellation on a lost fence: this goroutine has no cancel of its own to
	// call — the caller's context belongs to the parent — and the child's
	// writes are fenced by the lease, so a stolen child cannot write over its
	// successor's trace either way.
	heartbeat := service.startLeaseHeartbeat(ctx, tenant, record, leaseUntil, nil)
	defer heartbeat.Stop()
	service.publish(events.Event{
		TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
		Type: events.ExecutionStarted, Status: execution.StatusRunning,
	})

	// No live-progress writer for a child: its trace is written by persistChild
	// with its own sequencing once the call returns, so there is no window to
	// fill, and publishing a child's nodes onto the parent's live feed from
	// here would attribute them to the wrong execution.
	result, runErr := service.guarded(record, func() (Result, error) {
		ctx := calledWithin(ctx)
		if seconds, set := settingNumber(document.Settings[ExecutionTimeoutSetting]); set && seconds != 0 {
			// Within the caller's budget, which is all that bounds one that sets none.
			budget, cancel := service.runBudget(ctx, document)
			defer cancel()
			ctx = budget
		}
		return service.runWithStack(ctx, record, document, append(append([]string(nil), parent.Stack...), target), nil, resumeURLs{}, nil, parent.claims)
	})
	// What the caller is handed counts as the output of the node that called.
	defer result.memory.release()
	var suspended *SuspendError
	if runErr != nil && errors.As(runErr, &suspended) {
		runErr = refuseSuspendInChild(target, suspended)
	}
	// Like runOnce's terminal writes: the caller's context may already be
	// cancelled (shutdown, or the parent's own cancellation), and the child's
	// record must still settle rather than stay running with a held lease.
	settleCtx := context.WithoutCancel(ctx)
	if _, err := service.guarded(record, func() (Result, error) {
		return Result{}, service.persistChild(settleCtx, tenant, record, &document, result, runErr)
	}); err != nil {
		// The child is a durable execution with a lease of its own, so one
		// that cannot be stored is settled the way a top-level run is: left
		// running, a reclaim would run the child's graph — and its side
		// effects — a second time to fail at the same write. The cause is
		// returned, so the node that called it fails with the same reason.
		_, _ = service.failPersist(settleCtx, tenant, record, &document, err)
		return WorkflowCallResult{}, err
	}
	if runErr != nil {
		return WorkflowCallResult{ExecutionID: record.ID}, &SubworkflowError{WorkflowID: target, Err: runErr}
	}
	if !call.Wait {
		return WorkflowCallResult{ExecutionID: record.ID}, nil
	}
	ended := result.Output
	if len(ended) == 0 {
		ended = lastOutput(result.NodeRuns)
	}
	items := terminalItems(ended)
	if err := service.shareFiles(parent.TenantID, record.ID, parent.ID, items); err != nil {
		return WorkflowCallResult{ExecutionID: record.ID}, err
	}
	return WorkflowCallResult{ExecutionID: record.ID, Items: items}, nil
}

// queueWorkflow queues another workflow of the same tenant as a run of its own.
//
// Its call chain starts afresh, so only a workflow that queues itself, or one
// still waiting for it, is refused by the chain. What bounds the rest, two that
// keep queueing each other or one that queues a run for each of a million
// items, is the tenant's queue: once it is full the call fails, which this
// caller, unlike a schedule, can see and retry.
func (service *Service) queueWorkflow(ctx context.Context, parent ExecutionContext, call WorkflowCall) (WorkflowCallResult, error) {
	if service == nil || service.executions == nil {
		return WorkflowCallResult{}, fmt.Errorf("this runtime cannot run sub-workflows")
	}
	target := strings.TrimSpace(call.WorkflowID)
	if target == "" {
		return WorkflowCallResult{}, fmt.Errorf("a sub-workflow call needs a workflow to run")
	}
	if err := checkCallStack(parent.Stack, target); err != nil {
		return WorkflowCallResult{}, err
	}
	if err := service.AdmitWebhook(ctx, parent.TenantID); err != nil {
		return WorkflowCallResult{}, fmt.Errorf("start the sub-workflow in the background: %w", err)
	}
	handed, err := handOver(ctx, call)
	if err != nil {
		return WorkflowCallResult{}, err
	}
	defer handed()
	input, named, err := callInput(call.Items)
	if err != nil {
		return WorkflowCallResult{}, fmt.Errorf("encode sub-workflow input: %w", err)
	}
	executionID, err := detachedExecutionID(parent.ID, target, call.Key, named)
	if err != nil {
		return WorkflowCallResult{}, err
	}
	err = service.startWithFiles(parent.TenantID, parent.ID, executionID, true, call.Items, func() error {
		_, err := service.queueOwn(executionID, func() (execution.Record, error) {
			record, _, err := service.executions.StartChild(ctx, repository.TenantScope{ID: parent.TenantID}, repository.ChildExecution{
				ExecutionID: executionID, WorkflowID: target, ParentExecutionID: parent.ID, ParentWorkflowID: parent.WorkflowID,
				Input: input, SelectTrigger: service.subworkflowTrigger, Test: parent.Test, FromStaging: parent.FromStaging, Queued: true,
			})
			return record, err
		})
		return err
	})
	if err != nil {
		return WorkflowCallResult{}, err
	}
	return WorkflowCallResult{ExecutionID: executionID}, nil
}

// detachedExecutionID names a background run after the call that asks for it, so
// a node that runs again, because the server died under it or because it is
// retried, finds the runs it already queued instead of queueing them twice. The
// input is part of the name: a second pass that has different items for the same
// places loses none of them. A call without a key gets an ID of its own.
func detachedExecutionID(callerID, target, key string, input []byte) (string, error) {
	if key == "" || callerID == "" {
		return workflow.NewID("exec")
	}
	hash := sha256.New()
	for _, part := range []string{callerID, target, key} {
		fmt.Fprintf(hash, "%d:%s", len(part), part)
	}
	hash.Write(input)
	sum := hash.Sum(nil)
	return fmt.Sprintf("exec_%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16]), nil
}

// checkCallStack refuses a cycle, and then a chain that is merely too long.
func checkCallStack(stack []string, target string) error {
	for index, workflowID := range stack {
		if workflowID != target {
			continue
		}
		// The cycle is printed as the path that reached it, so the author can
		// see which call to remove rather than being told a number.
		return fmt.Errorf("sub-workflow call would repeat workflow %q: %s → %s",
			target, strings.Join(stack[index:], " → "), target)
	}
	if len(stack) >= MaxWorkflowCallDepth {
		return fmt.Errorf("sub-workflow calls are nested %d deep, which is the limit; the chain is %s → %s",
			len(stack), strings.Join(stack, " → "), target)
	}
	return nil
}

// persistChild writes the child's node runs and its terminal state. Its caller
// settles a child it fails for.
func (service *Service) persistChild(ctx context.Context, tenant repository.TenantScope, record execution.Record, document *workflow.Document, result Result, runErr error) error {
	// One transaction, like the top-level trace: a sub-workflow is a whole
	// execution and its child lease has to survive its trace write too. Much
	// data is stored in parts here as well (see flushRows).
	rows := make([]execution.NodeRun, 0, len(result.NodeRuns))
	encoder := &execution.ItemEncoder{}
	bytes, end, saved := 0, 0, func() {}
	defer func() { saved() }()
	store := func() error {
		err := service.untilStored(ctx, record, func() error {
			_, err := service.executions.CreateNodeRuns(ctx, tenant, rows)
			return err
		})
		saved()
		rows, bytes = rows[:0:0], 0
		if err != nil {
			return fmt.Errorf("persist sub-workflow trace: %w", err)
		}
		return nil
	}
	for sequence, run := range result.NodeRuns {
		if bytes >= traceBatchBytes || sequence == end {
			if err := store(); err != nil {
				return err
			}
			batch := newRowBatch(ctx)
			for end = sequence; end < len(result.NodeRuns) && batch.add(result.NodeRuns[end]); {
				end++
			}
			saved = batch.save()
		}
		var stored execution.NodeRun
		if err := encodeTrace(&stored, encoder, "", run); err != nil {
			return err
		}
		status := execution.StatusSucceeded
		if run.Skipped {
			status = execution.StatusSkipped
		}
		if run.Pinned {
			status = execution.StatusPinned
		}
		if run.Reused {
			// Not run either: an earlier run's output was fed as this node's.
			status = execution.StatusReused
		}
		var errorPayload json.RawMessage
		if run.Error != nil {
			status = execution.StatusFailed
			errorPayload = structuredError(run.ErrorCode, run.Error)
		}
		startedAt, finishedAt := service.runTimes(run)
		stored.TenantID, stored.ExecutionID, stored.NodeID = record.TenantID, record.ID, run.NodeID
		stored.Attempt, stored.RunIndex, stored.Sequence = attemptOf(run), run.RunIndex, sequence+1
		stored.Status, stored.Error = status, errorPayload
		stored.Response, stored.Console, stored.AILog = run.Response, run.Console, run.AILog
		stored.StartedAt, stored.FinishedAt, stored.LeaseOwner = startedAt, finishedAt, record.LeaseOwner
		rows, bytes = append(rows, stored), bytes+rowBytes(stored)
	}
	if err := store(); err != nil {
		return err
	}

	finishedAt := time.Now().UTC()
	record.FinishedAt = &finishedAt
	if runErr != nil {
		status, code := failureOf(result, runErr)
		record.Status, record.Error = status, structuredError(code, runErr)
	} else {
		defer saveLarge(ctx, 0, outputsText(result.Output))()
		output, err := encoder.Outputs(result.Output)
		if err != nil {
			return fmt.Errorf("marshal sub-workflow output: %w", err)
		}
		record.Status = execution.StatusSucceeded
		record.SetRedactedOutput(output)
		record.Error = json.RawMessage("null")
	}
	record.StaticData = service.leftStaticData(record, result.StaticData)
	updated, err := service.storeEnd(ctx, tenant, record)
	if err != nil {
		return err
	}
	service.settled(ctx, updated, document.Name, updated.Output)
	// The child's own settings decide whether it is kept, as n8n's do for a
	// sub-workflow run. Marking it costs the caller nothing: the parent holds
	// the child's items in memory (the return below), not in this row, and the
	// row stays readable for the grace period either way.
	service.applySaving(ctx, updated, document)
	return nil
}

// subworkflowTrigger names the node a called workflow starts from.
//
// A workflow may carry a webhook or a schedule beside its sub-workflow trigger,
// and a call that started from every root would fire those too — a sub-workflow
// invoked once would post to whatever its webhook branch posts to. Naming the
// node is what confines the call to the branch that was meant for it.
//
// A workflow with no sub-workflow trigger returns "", which starts every root:
// that is what makes any existing workflow callable without being edited first.
func (service *Service) subworkflowTrigger(document workflow.Document) string {
	if service.subworkflowTriggerType == "" {
		return ""
	}
	for _, node := range document.Nodes {
		if node.Type == service.subworkflowTriggerType {
			return node.ID
		}
	}
	return ""
}

// SubworkflowTrigger reads the trigger a call to another workflow of the
// caller's tenant would start from, on the revision that call would run.
//
// The same tenant clause and the same active revision as InvokeWorkflow, so a
// caller is described exactly the target it would reach, and a target it could
// not call reports the same not-found.
func (service *Service) SubworkflowTrigger(ctx context.Context, parent ExecutionContext, workflowID string) (workflow.Node, bool, error) {
	if service == nil || service.executions == nil {
		return workflow.Node{}, false, fmt.Errorf("this runtime cannot run sub-workflows")
	}
	workflowID, err := parent.Staging.Workflow(strings.TrimSpace(workflowID))
	if err != nil {
		return workflow.Node{}, false, err
	}
	document, err := service.executions.ActiveDocument(ctx, repository.TenantScope{ID: parent.TenantID}, workflowID)
	if err != nil {
		return workflow.Node{}, false, err
	}
	trigger := service.subworkflowTrigger(document)
	if trigger == "" {
		return workflow.Node{}, false, nil
	}
	for _, node := range document.Nodes {
		if node.ID == trigger {
			return node, true, nil
		}
	}
	return workflow.Node{}, false, nil
}

// itemsJSON renders items for the child's trigger input.
func itemsJSON(items []workflow.Item) []any {
	rendered := make([]any, 0, len(items))
	for _, item := range items {
		json := item.JSON
		if json == nil {
			json = map[string]any{}
		}
		rendered = append(rendered, json)
	}
	return rendered
}

// lastOutput is what a run without an end put out last: every node of it leads on, as
// when its last one is a Loop Over Items with nothing connected to done.
func lastOutput(runs []NodeRun) map[string]workflow.NodeOutput {
	for index := len(runs) - 1; index >= 0; index-- {
		if !runs[index].Skipped {
			return map[string]workflow.NodeOutput{runs[index].NodeID: runs[index].Output}
		}
	}
	return nil
}

// terminalItems flattens a child's output into the items the caller receives.
//
// Every terminal node's first port, in the map's order — which is why the
// Execute Workflow node's own documentation says a sub-workflow should end in
// one branch. Making that a rule enforced here would refuse graphs that are
// perfectly valid and simply return more than the caller expected.
//
// The items leave their lineage behind. A stamp names a node of the child's run
// by ID, and IDs are unique only within one workflow: Duplicate keeps them, and
// an import or a hand-written document reuses readable ones. Handed back, a
// stamp the child wrote under "fan" was read as naming the caller's own "fan",
// and `$('X').item` then paired with whichever of X's items sat at the child's
// index. With no lineage of their own, the items are stamped by the caller's
// runner as the call node's output, which is what they are in the caller.
func terminalItems(output map[string]workflow.NodeOutput) []workflow.Item {
	names := make([]string, 0, len(output))
	for name := range output {
		names = append(names, name)
	}
	// Sorted, so a sub-workflow with two terminal branches returns its items in
	// the same order on every run rather than in Go's map order.
	sort.Strings(names)
	items := make([]workflow.Item, 0, 8)
	for _, name := range names {
		for _, port := range output[name] {
			for _, item := range port {
				// A copy, so the child's recorded output keeps its own lineage.
				item.Paired = nil
				items = append(items, item)
			}
		}
	}
	return items
}

// ExecutionTimeoutSetting is the document setting holding a workflow's own run
// budget in seconds, under n8n's name for it so an imported workflow keeps
// meaning what it meant. A negative value is n8n's "no execution timeout".
const ExecutionTimeoutSetting = "executionTimeout"

// runBudget bounds one run by the budget its workflow asked for.
//
// Every execution used to get the instance's default timeout whatever the
// workflow said, so an imported workflow declaring five minutes died at sixty
// seconds on the first slow call. The workflow's own setting wins, capped by
// the instance ceiling when one is configured — which is n8n's own precedence
// (settings.executionTimeout against EXECUTIONS_TIMEOUT_MAX). A workflow that
// names nothing still gets the instance default, so the bound is never absent
// by accident.
func (service *Service) runBudget(ctx context.Context, document workflow.Document) (context.Context, context.CancelFunc) {
	seconds, found := settingNumber(document.Settings[ExecutionTimeoutSetting])
	if !found || seconds == 0 {
		return withRunLimit(ctx, service.defaultTimeout, service.isHighest(service.defaultTimeout))
	}
	if seconds < 0 {
		// No timeout at all, which is what n8n's default install runs with.
		// Nothing is left unbounded by it: the run still ends on cancellation,
		// on a node's own timeout, and on the worker lease's fence.
		return context.WithCancel(ctx)
	}
	budget := time.Duration(seconds * float64(time.Second))
	if service.maxTimeout > 0 && budget > service.maxTimeout {
		budget = service.maxTimeout
	}
	return withRunLimit(ctx, budget, service.isHighest(budget))
}

// staticDataFor is an execution's handle on its workflow's static data,
// loaded from the store the first time a node asks for it.
func (service *Service) staticDataFor(record execution.Record) *StaticData {
	if service.staticData == nil {
		return NewStaticData(nil)
	}
	tenant := repository.TenantScope{ID: record.TenantID}
	data := NewStaticData(func(ctx context.Context) (json.RawMessage, error) {
		return service.staticData.LoadStaticData(ctx, tenant, record.WorkflowID)
	})
	data.own = !savesStaticData(record)
	return data
}

// savesStaticData reports whether a run leaves what it changed in the
// workflow's static data. Not a manual run, which is how a workflow is tested
// from the editor, nor a test run of any trigger: the retry of a real run as a
// trial must not move the cursor the next real run reads.
func savesStaticData(record execution.Record) bool {
	return record.Trigger != execution.TriggerManual && !record.Test
}

// changedStaticData is the document to save for a run, nil when it changed
// nothing or is one that savesStaticData leaves out.
func (service *Service) changedStaticData(record execution.Record, data *StaticData) json.RawMessage {
	if service.staticData == nil || data == nil || !savesStaticData(record) {
		return nil
	}
	document, _ := data.Changed()
	return document
}

// leftStaticData is what a run that ends leaves, by n8n's rule: whenever the
// execution ends having changed it, whether it succeeded or failed, and never
// for a cancelled run. A sub-workflow's own run is not a manual one, whoever
// started its caller, and a retry runs under its original's trigger.
//
// It is stored in one transaction with the end, or with the wait of a run that
// parks (see suspend): whoever sees that the run is over finds what it left.
func (service *Service) leftStaticData(record execution.Record, data *StaticData) json.RawMessage {
	if record.Status != execution.StatusSucceeded && record.Status != execution.StatusFailed {
		return nil
	}
	return service.changedStaticData(record, data)
}

// saveStaticData stores it for a run whose caller is answered before its end is
// stored. A save that fails is logged: the run is over already.
func (service *Service) saveStaticData(ctx context.Context, record execution.Record, data *StaticData) {
	document := service.leftStaticData(record, data)
	if document == nil {
		return
	}
	if err := service.staticData.SaveStaticData(ctx, repository.TenantScope{ID: record.TenantID}, record.WorkflowID, document); err != nil {
		service.log.Error("the workflow static data could not be saved", "workflowId", record.WorkflowID, "executionId", record.ID, "error", err)
	}
}

package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kilaslab/kilas-flow/internal/atcommit"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/pgpayload"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ExecutionRepository is the persistence seam for the graph engine. Payloads
// entering this interface are redaction-ready; transport data is never stored
// implicitly by GORM.
type ExecutionRepository interface {
	Create(context.Context, TenantScope, execution.Record) (execution.Record, error)
	QueueManualLatest(context.Context, TenantScope, string, workflow.Catalog, string, json.RawMessage) (execution.Record, error)
	// QueueManualVersion is the same manual run pinned to one named revision
	// instead of the newest one, so a caller can run a revision history has
	// moved past — `run --revision`, and the retry of a finished execution.
	QueueManualVersion(context.Context, TenantScope, string, string, workflow.Catalog, string, json.RawMessage) (execution.Record, error)
	// QueueManualRun is the general manual run: any of the above, optionally
	// stopping at a destination node, optionally of a draft that was never
	// saved. The two calls above are this one with nothing optional named.
	QueueManualRun(context.Context, TenantScope, workflow.Catalog, ManualRun) (execution.Record, error)
	// RanDocument reads the document an execution ran: its revision's, or
	// the unsaved draft it was queued with.
	RanDocument(context.Context, TenantScope, execution.Record) (workflow.Document, error)
	// QueueRetry queues a finished execution again: its workflow, trigger
	// node and input, under the trigger it ran under, and records which
	// execution it retries. The revision is the one the original ran, or the
	// workflow's latest when the options ask for it.
	QueueRetry(context.Context, TenantScope, execution.Record, RetryOptions, workflow.Catalog) (execution.Record, error)
	QueueTriggered(context.Context, TenantScope, string, string, execution.Trigger, string, json.RawMessage) (execution.Record, error)
	Get(context.Context, TenantScope, string) (execution.Record, error)
	List(context.Context, TenantScope, ExecutionFilter) (ExecutionPage, error)
	CreateNodeRun(context.Context, TenantScope, execution.NodeRun) (execution.NodeRun, error)
	// Ancestry returns an execution's chain of parent executions, nearest
	// first, for a sub-workflow run.
	Ancestry(context.Context, TenantScope, string) ([]execution.Record, error)
}

// DefaultExecutionPageSize and MaxExecutionPageSize bound a history listing so
// a client cannot ask for an unbounded scan of a long-lived workspace.
const (
	DefaultExecutionPageSize = 25
	MaxExecutionPageSize     = 100
)

// MaxExecutionReclaims bounds how many times an expired worker lease may hand
// the same execution to another worker.
//
// Reclaiming is recovery, not a retry policy: a worker that died mid-run leaves
// work nobody else can finish, and its successor clears the partial trace and
// runs the graph. It is bounded because the same mechanism silently becomes a
// loop when the reason the worker died is the execution itself — a trace that
// cannot be persisted (BUG-hfhzq6), a node that exhausts memory, a crash on one
// item. Each pass repeats whatever side effects the graph already performed,
// once per lease period, for ever, and the run never reaches a terminal state.
//
// Past the cap the execution is settled as crashed instead: a failed record an
// operator can see and deliberately re-queue, rather than a queue entry that is
// quietly run again every minute.
//
// A worker that dies takes all its runs with it, and only one of them need be
// the reason. So the last attempts are made one after another (mayTryOnceMore):
// the run that kills its worker does so with none of the others' last attempts
// beside it. Runs that have more attempts left do go on beside it, and lose one.
// A suspension sets the count back to zero, since what the run did before it is
// stored and never done again.
const MaxExecutionReclaims = 2

// lastAttemptHold is for how long one run's last attempt keeps the others from
// theirs. A run that brings its worker down has mostly done so by then; one that
// simply takes hours must not keep the others from finishing.
const lastAttemptHold = 5 * time.Minute

// claimScanLimit bounds how many poisoned rows one claim call settles before it
// returns empty-handed, so a backlog of crashed executions drains a few per
// claim instead of inside one unbounded transaction.
const claimScanLimit = 8

// claimQuotaSkipLimit bounds how many tenants one claim call passes over
// because they are at their limits.maxConcurrentExecutions (or another claim
// is deciding for them right now) before it returns empty-handed. Each skip
// excludes a whole tenant from the rest of the scan, so it takes this many
// capped tenants, each with a backlog older than every claimable run, for a
// claim to come back with nothing; the worker's next poll scans again.
const claimQuotaSkipLimit = 32

// nodeRunKey is the identity of one trace row: the uniqueness the
// uidx_node_runs_attempt index enforces, in Go.
type nodeRunKey struct {
	nodeID   string
	attempt  int
	runIndex int
}

// ExecutionFilter narrows an execution history listing. The zero value lists
// the newest executions across every workflow in the tenant.
type ExecutionFilter struct {
	// WorkflowID lists the runs of one workflow, on both its sides.
	WorkflowID string
	// Environment keeps the runs of one side: EnvironmentProduction or
	// EnvironmentStaging. Empty keeps both.
	Environment string
	Statuses    []execution.Status
	Trigger     execution.Trigger
	// StartedAfter and StartedBefore bound the listing by when a run started:
	// at or after the first, strictly before the second. A zero time leaves
	// that side open.
	StartedAfter  time.Time
	StartedBefore time.Time
	// CustomData keeps only executions whose custom data satisfies every
	// match: what their workflow saved about them with an Execution Data node.
	CustomData []CustomDataMatch
	Limit      int
	// Cursor continues a previous listing. It is opaque to callers; only List
	// may construct one.
	Cursor string
}

// ExecutionPage is one page of execution summaries. Records carry no node-run
// trace: a history list must not load every payload it will never show.
type ExecutionPage struct {
	Records    []execution.Record
	NextCursor string
}

// GORMExecutionStore is the GORM implementation of ExecutionRepository.
type GORMExecutionStore struct {
	db *gorm.DB
	// crashSettled is told about each execution ClaimNext ended as crashed,
	// after the claim transaction committed. Nil until a service registers.
	crashSettled atomic.Pointer[func(execution.Record)]
	// outbox routes the execution.completed and execution.failed events a
	// terminal transition writes in its own transaction. Nil writes none.
	outbox atomic.Pointer[OutboxRouter]
	// leases decides when a claim may take over a run whose lease has ended.
	leases leaseClock
	// wakes announces queued executions to the other processes.
	wakes wakeNotices
}

// WithOutbox registers the router that decides which settled executions
// write an outbound event, and where it goes. The event row is written in the
// transaction that settles the execution, so a committed outcome always has
// its event and a rolled-back one never does.
func (store *GORMExecutionStore) WithOutbox(router OutboxRouter) *GORMExecutionStore {
	if router == nil {
		store.outbox.Store(nil)
		return store
	}
	store.outbox.Store(&router)
	return store
}

// outboxRouter is the registered router, or nil.
func (store *GORMExecutionStore) outboxRouter() OutboxRouter {
	if router := store.outbox.Load(); router != nil {
		return *router
	}
	return nil
}

// OnCrashSettled registers the function ClaimNext calls with every execution it
// settles as crashed (see settleCrashedExecution).
//
// Such a row is failed inside the claim transaction and skipped, so the engine
// never holds it: without this, the one terminal transition that happens in the
// store would leave no trace in the server log. The record is the one persisted
// (failed, or cancelled if its caller repeats it, error code
// execution.crashed). The function runs on the claiming goroutine after the
// transaction has committed, so it may read the store, and it must not block
// or fail the claim.
func (store *GORMExecutionStore) OnCrashSettled(settled func(execution.Record)) {
	if settled == nil {
		store.crashSettled.Store(nil)
		return
	}
	store.crashSettled.Store(&settled)
}

var _ ExecutionRepository = (*GORMExecutionStore)(nil)

// NewExecutionStore constructs the durable execution persistence boundary.
func NewExecutionStore(db *gorm.DB) *GORMExecutionStore {
	return &GORMExecutionStore{db: db}
}

// QueueManualLatest validates the latest workflow revision and persists a
// queued manual execution while holding the workflow row lock. Keeping those
// actions together prevents a concurrent draft save from making the queued
// execution point at a revision that was already superseded when it persisted.
//
// triggerNodeID names the trigger this run starts from, for a workflow that
// declares several. Empty is the documented default: every root runs, which is
// what a manual run of a single-trigger workflow has always meant. A named node
// is checked against the revision being pinned here, so a choice that cannot
// start a run is refused while the caller is still there to read why instead of
// being discovered by a worker as a run that did the wrong thing.
func (store *GORMExecutionStore) QueueManualLatest(ctx context.Context, tenant TenantScope, workflowID string, catalog workflow.Catalog, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	// The revision is deliberately unnamed: queueManual resolves the workflow's
	// latest one inside its own transaction.
	return store.queueManual(ctx, tenant, execution.TriggerManual, catalog, ManualRun{WorkflowID: workflowID, TriggerNodeID: triggerNodeID, Input: input})
}

// QueueManualVersion validates one named revision and persists a queued manual
// execution pinned to it.
//
// It is the same run as QueueManualLatest with the revision chosen rather than
// resolved, sharing that call's transaction, catalogue check and start-node
// check: a second body here would be a second place for "may this tenant run
// this graph" to be answered, and the two would drift.
//
// A version that is not this workflow's, or not this tenant's, reads as
// missing rather than as forbidden — the caller learns nothing about a revision
// it did not name.
func (store *GORMExecutionStore) QueueManualVersion(ctx context.Context, tenant TenantScope, workflowID, versionID string, catalog workflow.Catalog, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	if strings.TrimSpace(versionID) == "" {
		return execution.Record{}, fmt.Errorf("workflow version ID is required")
	}
	return store.queueManual(ctx, tenant, execution.TriggerManual, catalog, ManualRun{WorkflowID: workflowID, VersionID: versionID, TriggerNodeID: triggerNodeID, Input: input})
}

// QueueManualRun queues the manual run the request describes. See ManualRun
// for what each field asks, and queueManual for the transaction they share.
func (store *GORMExecutionStore) QueueManualRun(ctx context.Context, tenant TenantScope, catalog workflow.Catalog, run ManualRun) (execution.Record, error) {
	return store.queueManual(ctx, tenant, execution.TriggerManual, catalog, run)
}

// QueueRetry queues a finished execution again: the revision it ran, from the
// trigger node it started at, with its input, under the trigger it ran
// under. A retry of a webhook run is a webhook run again, not a test from
// the editor, which is what decides whether it keeps the workflow's static
// data; a retry of a manual run is still a manual one, and so is a retry of
// a sub-workflow run whose caller waited for it, which nothing calls now. One
// started in the background never had a caller to wait for it, so its retry does
// what it did: a pinned node runs instead of replaying its pin. It shares
// queueManual's transaction and checks, as QueueManualVersion does.
//
// With RetryOptions.CurrentRevision the same input runs on the workflow's
// latest revision instead — the retry a person makes after fixing the workflow.
// The latest revision is resolved inside queueManual's transaction, exactly as
// a manual run resolves it, and the original's trigger node must still be able
// to start a run there or the retry is refused rather than started elsewhere.
//
// Either way the new execution records the one it retries (RetryOf).
func (store *GORMExecutionStore) QueueRetry(ctx context.Context, tenant TenantScope, original execution.Record, options RetryOptions, catalog workflow.Catalog) (execution.Record, error) {
	versionID := original.WorkflowVersionID
	if options.CurrentRevision {
		versionID = options.CheckedRevision
	} else if strings.TrimSpace(versionID) == "" {
		return execution.Record{}, fmt.Errorf("workflow version ID is required")
	}
	trigger := original.Trigger
	// A sub-workflow run with a parent, an error workflow's included, is
	// retried by nobody's node: it runs as a manual run rather than as an
	// orphan sub-workflow run.
	if trigger == "" || trigger == execution.TriggerSubworkflow && original.ParentExecutionID != "" {
		trigger = execution.TriggerManual
	}
	// A partial run, or a run of an unsaved draft, is retried as the run it
	// was: the same destination, the same earlier run to build on, the same
	// document. Without this a retry of a draft would run the saved revision
	// beside it, which is a different graph.
	run := ManualRun{
		WorkflowID: original.WorkflowID, VersionID: versionID,
		TriggerNodeID: original.TriggerNodeID, Input: original.Input,
		retryOfExecution: original.ID, executionID: options.ExecutionID,
	}
	plan, err := findExecutionPlan(store.db.WithContext(ctx), tenant.ID, original.ID)
	if err != nil {
		return execution.Record{}, err
	}
	switch {
	case plan == nil:
	case options.CurrentRevision:
		// The caller asked for the saved workflow as it stands now, so the
		// original's unsaved draft is exactly what must not run, and the
		// earlier run it built on belongs to another graph. The destination
		// is kept: a retry of "execute this step" stays that step, resolved
		// afresh against the current revision, and is refused there if the
		// node is gone rather than widened into a whole run.
		run.DestinationNodeID = plan.DestinationNodeID
		run.Exclusive = plan.DestinationMode == execution.DestinationExclusive
	default:
		if run.Draft, err = plan.draftDocument(); err != nil {
			return execution.Record{}, err
		}
		run.DestinationNodeID = plan.DestinationNodeID
		run.Exclusive = plan.DestinationMode == execution.DestinationExclusive
		run.retryOf = plan
	}
	// A retry of a test run is a test run too, whichever revision it runs:
	// it repeats the trial, it does not promote it to real traffic.
	run.Test = options.Test || plan != nil && plan.Test
	run.FromStaging = plan != nil && plan.FromStaging
	return store.queueManual(ctx, tenant, trigger, catalog, run)
}

// RetryOptions chooses what a retry runs.
type RetryOptions struct {
	// CurrentRevision runs the workflow's latest revision instead of the one
	// the original execution ran.
	CurrentRevision bool
	// CheckedRevision is the ID of the revision that was the latest when a
	// confined caller's request was checked. With CurrentRevision the retry
	// runs that one, and empty takes the latest.
	CheckedRevision string
	// ExecutionID is the new execution's ID, for a caller that stored files
	// under it first. Empty mints one.
	ExecutionID string
	// Test makes the retry a test run, whatever the original was.
	Test bool
}

// queueManual is the one manual-run body: it holds the workflow row lock, pins
// the revision the run will execute, compiles it under the caller's catalogue
// and persists the queued execution.
//
// Keeping those actions in one transaction prevents a concurrent draft save
// from making the queued execution point at a revision that was already
// superseded when it persisted. An empty versionID means "the workflow's latest
// revision", which is what a manual run means; a named one is only accepted
// when it belongs to this workflow under this tenant.
//
// triggerNodeID names the trigger this run starts from, for a workflow that
// declares several. Empty is the documented default: every root runs, which is
// what a manual run of a single-trigger workflow has always meant. A named node
// is checked against the revision being pinned here, so a choice that cannot
// start a run is refused while the caller is still there to read why instead of
// being discovered by a worker as a run that did the wrong thing.
func (store *GORMExecutionStore) queueManual(ctx context.Context, tenant TenantScope, trigger execution.Trigger, catalog workflow.Catalog, run ManualRun) (execution.Record, error) {
	if err := tenant.validate(); err != nil {
		return execution.Record{}, err
	}
	workflowID, versionID, triggerNodeID, input := run.WorkflowID, run.VersionID, run.TriggerNodeID, run.Input
	if run.Draft != nil && versionID != "" && run.retryOf == nil {
		return execution.Record{}, fmt.Errorf("a draft run names no revision: the draft is the document")
	}
	if workflowID == "" {
		return execution.Record{}, fmt.Errorf("workflow ID is required")
	}
	if _, staging := workflow.ProductionID(workflowID); staging && run.retryOfExecution == "" {
		// Staging answers requests and nothing else starts it.
		return execution.Record{}, fmt.Errorf("%w: workflow", ErrNotFound)
	}
	if catalog == nil {
		return execution.Record{}, fmt.Errorf("workflow catalog is required for manual run")
	}
	inputPayload, err := triggerPayload(input)
	if err != nil {
		return execution.Record{}, fmt.Errorf("execution input: %w", err)
	}
	executionID := run.executionID
	if executionID == "" {
		if executionID, err = workflow.NewID("exec"); err != nil {
			return execution.Record{}, err
		}
	}
	startedAt := time.Now().UTC()
	actor := ActorFrom(ctx)

	var record execution.Record
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var parent workflowModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).
			First(&parent).Error; err != nil {
			return mapNotFound(err, "workflow")
		}

		var version workflowVersionModel
		if versionID == "" {
			if err := tx.Where("tenant_id = ? AND workflow_id = ? AND revision = ?", tenant.ID, workflowID, parent.LatestRevision).
				First(&version).Error; err != nil {
				return mapNotFound(err, "workflow version")
			}
		} else {
			if err := tx.Where("tenant_id = ? AND id = ?", tenant.ID, versionID).First(&version).Error; err != nil {
				return mapNotFound(err, "workflow version")
			}
			if version.WorkflowID != parent.ID {
				return fmt.Errorf("%w: workflow version", ErrNotFound)
			}
		}
		storedVersion, err := versionFromModel(version)
		if err != nil {
			return err
		}
		// The document this run executes: the revision's, or the caller's
		// unsaved draft. A draft is compiled here exactly as a revision is,
		// under the same catalogue, and it is held to this workflow by taking
		// the workflow's id whatever the caller wrote in it.
		document := storedVersion.Document
		if run.Draft != nil {
			document = *run.Draft
			document.ID = parent.ID
			// As saving the draft would.
			workflow.CarryOldResults(&document, storedVersion.Document)
		}
		// Only a manual run replays pinned data. A retry of a webhook or
		// schedule run stays that kind of run, and executes its nodes.
		//
		// A manual run is checked as a version on its way in, with a person
		// at the editor to read why it is refused: a required field left
		// blank refuses it. A retry of a production run re-runs a version
		// activation already let in, so it keeps that version's rule
		// (workflow.CompileAdmitted): only an absent field refuses it.
		var ir workflow.IR
		if trigger == execution.TriggerManual && run.DestinationNodeID != "" {
			ir, err = workflow.CompileUpTo(document, catalog, workflow.StopAt{NodeID: run.DestinationNodeID, Exclusive: run.Exclusive})
		} else if trigger == execution.TriggerManual {
			ir, err = workflow.Compile(document, catalog)
		} else {
			ir, err = workflow.CompileAdmittedUnpinned(document, catalog)
		}
		if err != nil {
			return err
		}
		if triggerNodeID != "" {
			if err := manualStartProblem(ir, triggerNodeID); err != nil {
				return err
			}
		}
		var previous *executionModel
		if run.DestinationNodeID != "" && run.retryOf == nil {
			if previous, err = runToBuildOn(tx, tenant, parent.ID); err != nil {
				return err
			}
			// A retry starts as the run it retries did, on whichever revision.
			if run.retryOfExecution == "" && execution.NoInput(inputPayload) {
				triggerNodeID, inputPayload = stepStart(ir, previous, run, inputPayload)
			}
		}
		plan, err := newExecutionPlan(tx, tenant, executionID, ir, document, run, previous)
		if err != nil {
			return err
		}

		model := executionModel{
			ID:                executionID,
			TenantID:          tenant.ID,
			WorkflowID:        parent.ID,
			WorkflowVersionID: version.ID,
			Status:            string(execution.StatusQueued),
			Trigger:           string(trigger),
			TriggerNodeID:     triggerNodeID,
			RetryOf:           run.retryOfExecution,
			Input:             inputPayload,
			Output:            []byte("null"),
			Error:             []byte("null"),
			StartedAt:         startedAt,
			// Who asked for this run, as the API boundary tagged the context.
			// An untagged context records nobody rather than a guess.
			ActorKind:  actor.Kind,
			ActorLabel: actor.Label,
			ActorKeyID: actor.KeyID,
			ActorID:    actor.ID,
		}
		if err := tx.Create(&model).Error; err != nil {
			return fmt.Errorf("create execution: %w", err)
		}
		if plan != nil {
			if err := tx.Create(plan).Error; err != nil {
				return fmt.Errorf("create execution plan: %w", err)
			}
		}
		record = executionFromModel(model)
		plan.describe(&record)
		if run.retryOfExecution != "" {
			if record.CustomData, err = copyStartCustomData(tx, tenant.ID, run.retryOfExecution, executionID); err != nil {
				return err
			}
		}
		return atcommit.Run(ctx, tx, record)
	})
	if err != nil {
		return execution.Record{}, err
	}
	store.wakes.executionQueued(store.db, tenant.ID, executionID)
	return record, nil
}

// manualStartProblem refuses a manual run that names a node it cannot start
// from.
//
// The runner takes any node ID and runs the subgraph below it, so a node in the
// middle of the graph would be seeded with an empty input and the nodes above
// it would simply not run — a run that reports success and does something the
// caller did not ask for. A disabled trigger is refused for the same reason the
// runner refuses it: the author switched it off.
func manualStartProblem(ir workflow.IR, triggerNodeID string) error {
	invalid := func(message string) error {
		return &workflow.ValidationErrors{Issues: []workflow.ValidationError{{
			Code: workflow.ErrorInvalidTopology, Path: "/triggerNodeId",
			NodeID: triggerNodeID, Message: message,
		}}}
	}
	known := false
	for _, node := range ir.Nodes {
		if node.ID != triggerNodeID {
			continue
		}
		known = true
		if node.Disabled {
			return invalid(fmt.Sprintf("node %q is disabled, so it cannot start a run", triggerNodeID))
		}
		break
	}
	if !known {
		return invalid(fmt.Sprintf("this workflow has no node %q to start the run from", triggerNodeID))
	}
	for _, edge := range ir.Edges {
		if edge.Target.NodeID == triggerNodeID {
			return invalid(fmt.Sprintf("node %q is fed by %q, so a run cannot start from it; name a trigger node instead",
				triggerNodeID, edge.Source.NodeID))
		}
	}
	return nil
}

// QueueTriggered persists a queued execution against one pinned revision.
//
// Webhooks and schedules run the *active* revision, not the latest draft: an
// endpoint that silently started running unsaved work the moment someone typed
// in the editor would be indefensible. The caller supplies the version its
// binding or schedule was activated against.
func (store *GORMExecutionStore) QueueTriggered(ctx context.Context, tenant TenantScope, workflowID, versionID string, trigger execution.Trigger, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	executionID, err := workflow.NewID("exec")
	if err != nil {
		return execution.Record{}, err
	}
	return store.QueueTriggeredAs(ctx, tenant, executionID, workflowID, versionID, trigger, triggerNodeID, input)
}

// QueueTriggeredAs is QueueTriggered under an execution ID the caller minted,
// because it stored files under that ID before the execution existed (see
// package chatfiles).
func (store *GORMExecutionStore) QueueTriggeredAs(ctx context.Context, tenant TenantScope, executionID, workflowID, versionID string, trigger execution.Trigger, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	return store.QueueClaimed(ctx, tenant, QueuedClaim{}, executionID, workflowID, versionID, trigger, triggerNodeID, input)
}

// QueueClaimed is QueueTriggeredAs for a delivery that holds a claim naming
// executionID as pending. Both are written or neither is: a claim that no
// longer names it is answered with ErrClaimLost.
//
// For a consumed message the claim is taken here, and only under its trigger's
// lease: without that the answer is ErrLeaseLost, and for a message that has a
// run already ErrAlreadyQueued, and so does one with the ID of a run there is.
func (store *GORMExecutionStore) QueueClaimed(ctx context.Context, tenant TenantScope, claim QueuedClaim, executionID, workflowID, versionID string, trigger execution.Trigger, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	if err := tenant.validate(); err != nil {
		return execution.Record{}, err
	}
	if executionID == "" {
		return execution.Record{}, fmt.Errorf("execution ID is required")
	}
	if workflowID == "" || versionID == "" {
		return execution.Record{}, fmt.Errorf("workflow ID and version ID are required")
	}
	if trigger == "" {
		return execution.Record{}, fmt.Errorf("execution trigger is required")
	}
	inputPayload, err := triggerPayload(input)
	if err != nil {
		return execution.Record{}, fmt.Errorf("execution input: %w", err)
	}

	model := executionModel{
		ID: executionID, TenantID: tenant.ID, WorkflowID: workflowID, WorkflowVersionID: versionID,
		Status: string(execution.StatusQueued), Trigger: string(trigger), TriggerNodeID: triggerNodeID,
		Input: inputPayload, Output: []byte("null"), Error: []byte("null"), StartedAt: time.Now().UTC(),
	}
	var record execution.Record
	committing := false
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Re-reading the workflow inside the transaction is what stops a
		// deactivation racing a queued trigger into an execution nobody wanted.
		var parent workflowModel
		if err := claim.Lease.lockWorkflow(tx).Where("tenant_id = ? AND id = ? AND active = ?", tenant.ID, workflowID, true).First(&parent).Error; err != nil {
			return mapNotFound(err, "active workflow")
		}
		if parent.ActiveVersionID == nil || *parent.ActiveVersionID != versionID {
			return fmt.Errorf("%w: workflow version is no longer active", ErrNotFound)
		}
		if err := claim.take(tx, tenant.ID, executionID); err != nil {
			return err
		}
		if err := tx.Create(&model).Error; errors.Is(err, gorm.ErrDuplicatedKey) {
			return fmt.Errorf("%w: %w", ErrAlreadyQueued, err)
		} else if err != nil {
			return err
		}
		if err := claim.settle(tx, tenant.ID, workflowID, executionID); err != nil {
			return err
		}
		record = executionFromModel(model)
		if record.CustomData, err = createStartCustomData(ctx, tx, tenant.ID, executionID); err != nil {
			return err
		}
		err := atcommit.Run(ctx, tx, record)
		committing = err == nil
		return err
	})
	if err != nil {
		if ConnectionLost(err) && (!committing || pgconn.SafeToRetry(err)) {
			// Without a commit nothing is queued. One that found the connection closed
			// was not sent. One whose answer was lost may be done.
			err = fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		return execution.Record{}, err
	}
	store.wakes.executionQueued(store.db, tenant.ID, executionID)
	return record, nil
}

// Create persists an execution only when the requested workflow revision exists
// under the caller's tenant and belongs to the supplied workflow identity.
func (store *GORMExecutionStore) Create(ctx context.Context, tenant TenantScope, record execution.Record) (execution.Record, error) {
	if err := tenant.validate(); err != nil {
		return execution.Record{}, err
	}
	if err := validateExecution(record); err != nil {
		return execution.Record{}, err
	}
	if record.ID == "" {
		id, err := workflow.NewID("exec")
		if err != nil {
			return execution.Record{}, err
		}
		record.ID = id
	}
	if record.StartedAt.IsZero() {
		record.StartedAt = time.Now().UTC()
	}

	// The execution's own input is the trigger payload; its output and error
	// are produced by nodes and can hold resolved credentials.
	input, err := triggerPayload(record.Input)
	if err != nil {
		return execution.Record{}, fmt.Errorf("execution input: %w", err)
	}
	output, err := payload(record.Output)
	if err != nil {
		return execution.Record{}, fmt.Errorf("execution output: %w", err)
	}
	errorPayload, err := payload(record.Error)
	if err != nil {
		return execution.Record{}, fmt.Errorf("execution error: %w", err)
	}

	model := executionModel{
		ID:                record.ID,
		TenantID:          tenant.ID,
		WorkflowID:        record.WorkflowID,
		WorkflowVersionID: record.WorkflowVersionID,
		Status:            string(record.Status),
		Trigger:           string(record.Trigger),
		TriggerNodeID:     record.TriggerNodeID,
		ParentExecutionID: record.ParentExecutionID,
		Input:             input,
		Output:            output,
		Error:             errorPayload,
		StartedAt:         record.StartedAt,
		FinishedAt:        record.FinishedAt,
	}
	if err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var parent workflowModel
		if err := tx.Where("tenant_id = ? AND id = ?", tenant.ID, record.WorkflowID).First(&parent).Error; err != nil {
			return mapNotFound(err, "workflow")
		}
		var version workflowVersionModel
		if err := tx.Where("tenant_id = ? AND id = ?", tenant.ID, record.WorkflowVersionID).First(&version).Error; err != nil {
			return mapNotFound(err, "workflow version")
		}
		if version.WorkflowID != record.WorkflowID {
			return fmt.Errorf("%w: workflow version", ErrNotFound)
		}
		if err := tx.Create(&model).Error; err != nil {
			return fmt.Errorf("create execution: %w", err)
		}
		return nil
	}); err != nil {
		return execution.Record{}, err
	}
	store.wakes.executionQueued(store.db, tenant.ID, record.ID)
	return executionFromModel(model), nil
}

// Get loads one execution and its node runs under the requested tenant scope.
func (store *GORMExecutionStore) Get(ctx context.Context, tenant TenantScope, executionID string) (execution.Record, error) {
	return store.read(ctx, tenant, executionID, nil, "*")
}

// outlineNodeRunColumns are a node run without what it took in and gave out.
var outlineNodeRunColumns = append([]string{"error"}, settledNodeRunColumns...)

// GetOutline is Get without the data: which steps ran, how each ended and what
// went wrong. A run's data can be megabytes, and it is not read here.
func (store *GORMExecutionStore) GetOutline(ctx context.Context, tenant TenantScope, executionID string) (execution.Record, error) {
	return store.read(ctx, tenant, executionID, []string{"Input", "Output"}, outlineNodeRunColumns...)
}

// settledNodeRunColumns are what a reader of a run that has just ended needs
// of its trace: which node ended how. The payloads stay in the database; on a
// run over many items they are megabytes, and the worker that wrote them a
// moment ago holds them in memory already.
var settledNodeRunColumns = []string{"id", "tenant_id", "execution_id", "node_id", "attempt", "run_index", "sequence", "status", "started_at", "finished_at"}

// read loads one execution, without the columns named in omit, and the given
// columns of its node runs.
func (store *GORMExecutionStore) read(ctx context.Context, tenant TenantScope, executionID string, omit []string, nodeRunColumns ...string) (execution.Record, error) {
	if err := tenant.validate(); err != nil {
		return execution.Record{}, err
	}
	var model executionModel
	if err := store.db.WithContext(ctx).Omit(omit...).Where("tenant_id = ? AND id = ?", tenant.ID, executionID).First(&model).Error; err != nil {
		return execution.Record{}, mapNotFound(err, "execution")
	}
	var nodeModels []executionNodeRunModel
	if err := store.db.WithContext(ctx).Select(nodeRunColumns).
		Where("tenant_id = ? AND execution_id = ?", tenant.ID, executionID).
		Order("sequence ASC, attempt ASC").Find(&nodeModels).Error; err != nil {
		return execution.Record{}, fmt.Errorf("list execution node runs: %w", err)
	}
	record := executionFromModel(model)
	record.NodeRuns = make([]execution.NodeRun, 0, len(nodeModels))
	for _, nodeModel := range nodeModels {
		record.NodeRuns = append(record.NodeRuns, nodeRunFromModel(nodeModel))
	}
	plan, err := findExecutionPlan(store.db.WithContext(ctx), tenant.ID, executionID)
	if err != nil {
		return execution.Record{}, err
	}
	plan.describe(&record)
	customData, err := loadExecutionCustomData(store.db.WithContext(ctx), tenant.ID, []string{executionID})
	if err != nil {
		return execution.Record{}, err
	}
	record.CustomData = customData[executionID]
	return record, nil
}

// QueueDepth counts the executions waiting for a worker, across every tenant:
// the queue is shared, and the operator's question is how deep it is, not
// whose work is in it. For the metrics gauge, read at scrape time.
func (store *GORMExecutionStore) QueueDepth(ctx context.Context) (int64, error) {
	var depth int64
	if err := store.db.WithContext(ctx).Model(&executionModel{}).
		Where("status = ?", string(execution.StatusQueued)).
		Count(&depth).Error; err != nil {
		return 0, fmt.Errorf("count queued executions: %w", err)
	}
	return depth, nil
}

// List returns one page of execution summaries, newest first,
// without their input and output.
//
// Pagination is keyset rather than offset based: the cursor pins the last
// (started_at, id) pair seen, so an execution created while a user pages
// through history cannot shift rows onto a page they already read.
func (store *GORMExecutionStore) List(ctx context.Context, tenant TenantScope, filter ExecutionFilter) (ExecutionPage, error) {
	if err := tenant.validate(); err != nil {
		return ExecutionPage{}, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultExecutionPageSize
	}
	if limit > MaxExecutionPageSize {
		limit = MaxExecutionPageSize
	}

	query := store.db.WithContext(ctx).Model(&executionModel{}).Where("tenant_id = ?", tenant.ID)
	if filter.WorkflowID != "" {
		switch filter.Environment {
		case EnvironmentProduction:
			query = query.Where("workflow_id = ?", filter.WorkflowID)
		case EnvironmentStaging:
			query = query.Where("workflow_id = ?", workflow.StagingID(filter.WorkflowID))
		default:
			query = query.Where("workflow_id IN ?", []string{filter.WorkflowID, workflow.StagingID(filter.WorkflowID)})
		}
	} else if filter.Environment != "" {
		query = query.Where(requestsOf(filter.Environment == EnvironmentStaging))
	}
	if len(filter.Statuses) > 0 {
		statuses := make([]string, 0, len(filter.Statuses))
		for _, status := range filter.Statuses {
			statuses = append(statuses, string(status))
		}
		query = query.Where("status IN ?", statuses)
	}
	if filter.Trigger != "" {
		query = query.Where("trigger = ?", string(filter.Trigger))
	}
	if !filter.StartedAfter.IsZero() {
		query = query.Where("started_at >= ?", filter.StartedAfter.UTC())
	}
	if !filter.StartedBefore.IsZero() {
		query = query.Where("started_at < ?", filter.StartedBefore.UTC())
	}
	if len(filter.CustomData) > 0 {
		narrowed, err := whereCustomDataMatches(store.db.WithContext(ctx), query, tenant.ID, filter.CustomData)
		if err != nil {
			return ExecutionPage{}, err
		}
		query = narrowed
	}
	if filter.Cursor != "" {
		startedAt, id, err := decodeExecutionCursor(filter.Cursor)
		if err != nil {
			return ExecutionPage{}, err
		}
		query = query.Where("(started_at < ?) OR (started_at = ? AND id < ?)", startedAt, startedAt, id)
	}

	// Read one extra row to learn whether another page exists without a
	// second COUNT query over the same predicate. A summary has no payloads, and
	// a page of runs over many items is more of them than a server can hold.
	var models []executionModel
	if err := query.Omit("input", "output").Order("started_at DESC, id DESC").Limit(limit + 1).Find(&models).Error; err != nil {
		return ExecutionPage{}, fmt.Errorf("list executions: %w", err)
	}

	page := ExecutionPage{Records: make([]execution.Record, 0, limit)}
	if len(models) > limit {
		last := models[limit-1]
		page.NextCursor = encodeExecutionCursor(last.StartedAt, last.ID)
		models = models[:limit]
	}
	ids := make([]string, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	customData, err := loadExecutionCustomData(store.db.WithContext(ctx), tenant.ID, ids)
	if err != nil {
		return ExecutionPage{}, err
	}
	for _, model := range models {
		record := executionFromModel(model)
		record.CustomData = customData[model.ID]
		page.Records = append(page.Records, record)
	}
	return page, nil
}

func encodeExecutionCursor(startedAt time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(startedAt.UTC().Format(time.RFC3339Nano) + "\x00" + id))
}

func decodeExecutionCursor(cursor string) (time.Time, string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("%w: execution cursor is malformed", ErrInvalidCursor)
	}
	timestamp, id, found := strings.Cut(string(decoded), "\x00")
	if !found || id == "" {
		return time.Time{}, "", fmt.Errorf("%w: execution cursor is malformed", ErrInvalidCursor)
	}
	startedAt, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("%w: execution cursor is malformed", ErrInvalidCursor)
	}
	return startedAt.UTC(), id, nil
}

// ClaimNext atomically assigns the oldest queued execution to one local
// worker and returns the immutable document pinned by that record. A lease is
// persisted with the claim so a later worker can recover abandoned work.
//
// A queued run whose tenant already has limits.maxConcurrentExecutions runs
// holding a worker is passed over, not failed: it stays queued, the scan moves
// on to the oldest run of any other tenant, and a later claim takes it once
// one of the tenant's runs has finished. So one tenant at its quota cannot
// hold the shared pool. The check runs inside this transaction under a
// per-tenant lock (see lockTenantQuota), so it holds across every worker
// process. A tenant with no quota costs one primary-key read of its settings
// per claimed run and nothing else.
func (store *GORMExecutionStore) ClaimNext(ctx context.Context, workerID string, leaseUntil time.Time) (execution.Record, workflow.Document, bool, error) {
	return store.ClaimNextOf(ctx, workerID, leaseUntil, ClaimOf{})
}

// ClaimOf is which runs a claim looks at. Those it leaves out stay where they are in
// the queue. One that is being cancelled is always looked at: it needs nothing.
type ClaimOf struct {
	// Only is the one run to claim, if it is set.
	Only string
	// OneOf are the runs to claim one of, if there are any. Where Sooner answers it, one of
	// them goes before the oldest run of its tenant although another tenant has one that
	// waited longer: whoever answers so lets that oldest run have its turn in between.
	OneOf []string
	// Except are runs that are left out.
	Except []string
	// NotOf are workflows whose runs are left out.
	NotOf []string
	// NotFor are tenants whose queued runs are left out. A run of theirs whose worker
	// died is not.
	NotFor []string
	// Text leaves out those with more bytes than that of input, or of what they go on
	// with after a wait. 0 is without an end.
	Text int64
	// QueuedBy leaves out those that were queued after it, if it is set.
	QueuedBy time.Time
	// Sooner is asked which runs of a tenant go before its oldest queued one, if it is set.
	Sooner func(oldest QueuedRun) (of ClaimOf, some bool)
}

// QueuedRun is a run in the queue, since when.
type QueuedRun struct {
	ID, TenantID, WorkflowID string
	Since                    time.Time
}

// Any reports whether it is any run.
func (of ClaimOf) Any() bool {
	return of.Only == "" && len(of.OneOf) == 0 && len(of.Except) == 0 && len(of.NotOf) == 0 && len(of.NotFor) == 0 && of.Text == 0 && of.QueuedBy.IsZero() && of.Sooner == nil
}

func (of ClaimOf) scope(query *gorm.DB) *gorm.DB {
	if of.Only != "" {
		query = query.Where("id = ?", of.Only)
	}
	if len(of.OneOf) > 0 {
		query = query.Where("id IN ?", of.OneOf)
	}
	if len(of.Except) > 0 {
		query = query.Where("(id NOT IN ? OR status = ?)", of.Except, string(execution.StatusCancelling))
	}
	if len(of.NotOf) > 0 {
		query = query.Where("(workflow_id NOT IN ? OR status = ?)", of.NotOf, string(execution.StatusCancelling))
	}
	if !of.QueuedBy.IsZero() {
		query = query.Where("started_at <= ?", of.QueuedBy)
	}
	if of.Text > 0 {
		query = query.Where("("+lightRun(query)+" OR status = ?)", of.Text, of.Text, string(execution.StatusCancelling))
	}
	return query
}

// notQueued is the tenants whose queued runs are left out, with those of a claim.
func (of ClaimOf) notQueued(excluded []string) []string {
	return slices.Concat(excluded, of.NotFor)
}

// PutBack undoes a claim whose run has not begun: it is queued again, where it was.
// It reports false for a run that is not this worker's any more, or is being
// cancelled. A run that was taken over from another worker stays one, with the
// attempt that this claim took given back.
func (store *GORMExecutionStore) PutBack(ctx context.Context, tenant TenantScope, record execution.Record) (bool, error) {
	if err := tenant.validate(); err != nil {
		return false, err
	}
	back := map[string]any{"status": string(execution.StatusQueued), "lease_owner": "", "lease_expires_at": nil}
	if record.Recovered {
		back = map[string]any{"lease_expires_at": time.Now().UTC(), "reclaim_count": gorm.Expr("reclaim_count - 1")}
	}
	put := false
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&executionModel{}).
			Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status = ?", tenant.ID, record.ID, record.LeaseOwner, string(execution.StatusRunning)).
			Updates(back)
		if put = result.RowsAffected > 0; result.Error != nil || !put {
			return result.Error
		}
		return clearAttempt(tx, tenant.ID, record.ID)
	})
	if err != nil {
		return false, fmt.Errorf("put an execution back: %w", err)
	}
	if put {
		store.wakes.executionQueued(store.db, tenant.ID, record.ID)
	}
	return put, nil
}

// clearAttempt deletes what an attempt left in the trace of a run that starts again.
// The runs before the suspension that it continues from stay: they are not part of
// the attempt, and nothing would write them again.
func clearAttempt(tx *gorm.DB, tenantID, executionID string) error {
	if err := tx.Where("tenant_id = ? AND execution_id = ? AND sequence > COALESCE((?), 0)", tenantID, executionID,
		resumedWait(tx, tenantID, executionID).Select("run_count").Limit(1),
	).Delete(&executionNodeRunModel{}).Error; err != nil {
		return fmt.Errorf("clear abandoned execution trace: %w", err)
	}
	return nil
}

// ClaimNextOf is ClaimNext among some of the runs.
func (store *GORMExecutionStore) ClaimNextOf(ctx context.Context, workerID string, leaseUntil time.Time, of ClaimOf) (execution.Record, workflow.Document, bool, error) {
	if workerID == "" || leaseUntil.IsZero() {
		return execution.Record{}, workflow.Document{}, false, fmt.Errorf("worker ID and lease expiry are required")
	}
	leaseUntil = leaseUntil.UTC()
	leaseID, err := workflow.NewID("lease")
	if err != nil {
		return execution.Record{}, workflow.Document{}, false, err
	}
	leaseOwner := workerID + "/" + leaseID
	var claimed executionModel
	var claimedPlan *executionPlanModel
	var document workflow.Document
	found := false
	recovered := false
	now := time.Now().UTC()
	// expired is the instant a lease must have ended by to be taken over: now,
	// except just after the wall clock was stepped forward (see leaseClock).
	expired := store.leases.expiry(now, time.Since(monotonicStart), leaseUntil.Sub(now))
	// Most claims of a quiet instance find nothing: the poll, and the looks a
	// queued run sets off beyond the one that takes it. Those end here, after
	// one statement. A run queued a moment later sends its own wake.
	//
	// It has a deadline, because a connection that hangs would hold the worker
	// for as long as the network takes to notice, and says as much as a refusal.
	lookCtx, cancel := context.WithTimeout(ctx, claimLookTimeout)
	waiting, err := claimWorkWaiting(store.db.WithContext(lookCtx), expired)
	late := err != nil && ctx.Err() == nil && lookCtx.Err() != nil
	cancel()
	switch {
	case late:
		// A database that is always this slow still has queued runs to give,
		// only nothing to take over. If it does not answer at all, the claim
		// ends with half of the lease it would write.
		store.leases.failed(ctx, leaseUntil.Sub(now))
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, leaseUntil.Sub(now)/2)
		defer stop()
	case err != nil:
		store.leases.failed(ctx, leaseUntil.Sub(now))
		return execution.Record{}, workflow.Document{}, false, err
	default:
		store.leases.read(leaseUntil.Sub(now))
	}
	quiet, unsure := store.leases.quiet()
	if !waiting && !unsure {
		return execution.Record{}, workflow.Document{}, false, nil
	}
	if quiet {
		// This very answer may be the first after an outage. A queued run can
		// be had all the same, and the look for one, which locks what it finds,
		// tells whether the database takes changes.
		expired = time.Time{}
	}
	var settledCrashed []execution.Record
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A loop rather than one candidate: a row past its reclaim cap is
		// settled here and then leaves the predicate, so the scan has to move
		// on to the next one. Returning empty-handed instead would leave the
		// crashed row first in the order and every later claim of every worker
		// would settle it again and claim nothing — a busy queue that looks
		// idle.
		// excluded holds the tenants this call has passed over for their
		// concurrency quota. A call waits for a tenant's quota lock only while
		// it holds no other quota lock and has written nothing (no crashed
		// row settled), so all it holds while it waits are candidate rows,
		// which every other claimer skips: no wait can close a cycle. Past
		// that it only tries for a lock, and a tenant whose lock is taken is
		// passed over for this call.
		var excluded []string
		quotaLocked := false
		// lastAttempts is false once this call has found another run's last
		// attempt under way: it then looks past every run that waits for it.
		lastAttempts := true
		for scans, quotaSkips := 0, 0; scans < claimScanLimit && quotaSkips < claimQuotaSkipLimit; {
			// SKIP LOCKED fans contending workers out over distinct rows instead
			// of racing them all for the oldest one. The glebarez SQLite driver
			// drops clause.Locking silently ("SQLite3 does not support row-level
			// locking"), so on SQLite this is a plain SELECT and correctness
			// rests on the conditional UPDATE below; on PostgreSQL the lock is
			// real. Either way the UPDATE re-applies the whole predicate and a
			// lost race reads as RowsAffected == 0, never as a double claim.
			//
			// A waiting execution is excluded by the status allowlist in both the
			// SELECT and the UPDATE: suspending releases the lease, so without
			// this a suspended run would read as a crashed one and be reclaimed
			// mid-wait.
			// First appends its own primary-key ordering, so each statement the
			// server receives ends ORDER BY started_at ASC, id ASC,
			// "executions"."id" LIMIT 1 — any EXPLAIN evidence must use that
			// spelling (see nextClaimCandidate).
			//
			// Fair claiming narrows the queued half of the claim to one
			// tenant, the least loaded (fairClaimTenant); a reclaim of any
			// tenant stays in it, oldest first as before, because its run
			// already holds a slot. When every queued row of that tenant is
			// locked by another claim, the global oldest-first select runs
			// instead, so a claim never comes back empty while work is waiting.
			preferred, fair, err := fairClaimTenant(tx, of.notQueued(excluded))
			if err != nil {
				return err
			}
			candidate, ok, err := nextClaimCandidate(tx, preferred, fair, excluded, expired, lastAttempts, of)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			reclaimingExpiredLease := candidate.Status == string(execution.StatusRunning)
			called := false
			if reclaimingExpiredLease {
				if called, err = calledRun(tx, candidate); err != nil {
					return err
				}
			}
			if called {
				scans++
				crashed, err := settleCalledExecution(tx, store.outboxRouter(), candidate, now, expired)
				if err != nil {
					return err
				}
				if crashed != nil {
					settledCrashed = append(settledCrashed, *crashed)
				}
				continue
			}
			if reclaimingExpiredLease && candidate.ReclaimCount+1 > MaxExecutionReclaims {
				scans++
				crashed, err := settleCrashedExecution(tx, store.outboxRouter(), candidate, now, expired)
				if err != nil {
					return err
				}
				if crashed != nil {
					settledCrashed = append(settledCrashed, *crashed)
				}
				continue
			}
			// Only a queued run takes a new slot. A reclaim (running or
			// cancelling past its lease) is a run that already holds one: its
			// dead worker's row is still counted, and holding it back would
			// leave the slot taken by a run nobody is running. One that waited
			// for another's last attempt gave its slot up meanwhile.
			lastAttempt := reclaimingExpiredLease && candidate.ReclaimCount == MaxExecutionReclaims-1
			if candidate.Status == string(execution.StatusQueued) || lastAttempt {
				admitted, err := admitUnderConcurrencyQuota(tx, candidate.TenantID, !quotaLocked && len(settledCrashed) == 0, expired)
				if err != nil {
					return err
				}
				quotaLocked = quotaLocked || admitted.locked
				if !admitted.ok {
					excluded = append(excluded, candidate.TenantID)
					quotaSkips++
					continue
				}
			}
			if lastAttempt {
				if lastAttempts, err = mayTryOnceMore(tx, expired); err != nil {
					return err
				}
				if !lastAttempts {
					continue
				}
			}
			scans++
			nextStatus := execution.StatusRunning
			if candidate.Status == string(execution.StatusCancelling) {
				nextStatus = execution.StatusCancelling
			}
			claim := map[string]any{
				"status":           string(nextStatus),
				"lease_owner":      leaseOwner,
				"lease_expires_at": leaseUntil,
			}
			if reclaimingExpiredLease {
				claim["reclaim_count"] = gorm.Expr("reclaim_count + 1")
				claim["reclaimed_at"] = now
			}
			result := tx.Model(&executionModel{}).
				Where("id = ? AND tenant_id = ? AND (status = ? OR ((status = ? OR status = ?) AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?))",
					candidate.ID, candidate.TenantID, string(execution.StatusQueued), string(execution.StatusRunning), string(execution.StatusCancelling), expired).
				Updates(claim)
			if result.Error != nil {
				return fmt.Errorf("claim execution: %w", result.Error)
			}
			if result.RowsAffected == 0 {
				// Another worker claimed it between the SELECT and the UPDATE.
				// Its lease is now in the future, so the next candidate is a
				// different row, not this one again.
				continue
			}
			if reclaimingExpiredLease {
				// Node runs are written after the in-memory graph has completed. A
				// process can die between individual trace writes, leaving a partial
				// attempt that would otherwise conflict with the recovered attempt's
				// (execution, sequence) and (execution, node, attempt) keys.
				if err := clearAttempt(tx, candidate.TenantID, candidate.ID); err != nil {
					return err
				}
			}
			candidate.Status = string(nextStatus)
			candidate.LeaseOwner = leaseOwner
			candidate.LeaseExpiresAt = &leaseUntil
			if reclaimingExpiredLease {
				candidate.ReclaimCount++
			}

			loaded, plan, unreadable, err := loadClaimed(tx, candidate)
			if err != nil {
				return err
			}
			if unreadable != nil {
				// It would be first in the queue again for the next claim, and no
				// run behind it would ever have its turn.
				failed, err := settleUnreadableExecution(tx, store.outboxRouter(), candidate, now, unreadable)
				if err != nil {
					return err
				}
				if failed != nil {
					settledCrashed = append(settledCrashed, *failed)
				}
				continue
			}
			claimed, claimedPlan, document, found = candidate, plan, loaded, true
			recovered = reclaimingExpiredLease
			return nil
		}
		return nil
	})
	if err != nil {
		store.leases.failed(ctx, leaseUntil.Sub(now))
		if found && ctx.Err() != nil {
			// The server stops, and the claim may be stored all the same. Left so,
			// the run would wait for its lease to run out.
			back, cancel := context.WithTimeout(context.WithoutCancel(ctx), claimLookTimeout)
			defer cancel()
			_, _ = store.PutBack(back, TenantScope{ID: claimed.TenantID}, execution.Record{ID: claimed.ID, LeaseOwner: leaseOwner, Recovered: recovered})
		}
		return execution.Record{}, workflow.Document{}, false, err
	}
	store.leases.wrote(leaseUntil.Sub(now))
	// Only after the commit: a rolled-back transaction settled nothing.
	if report := store.crashSettled.Load(); report != nil {
		for _, record := range settledCrashed {
			(*report)(record)
		}
	}
	if !found {
		return execution.Record{}, workflow.Document{}, false, nil
	}
	record := executionFromModel(claimed)
	claimedPlan.describe(&record)
	record.Recovered = recovered
	return record, document, true, nil
}

// settleCrashedExecution ends an execution whose lease expired more times than
// MaxExecutionReclaims allows, without running its graph again.
//
// The partial trace is deliberately kept: it is the only record of what the
// abandoned attempts did, and it is what an operator reads before deciding to
// re-queue. The row is terminal and its lease is released, so it leaves the
// claim predicate for good — the difference between one crashed execution and
// a worker that re-runs it for ever.
//
// It returns the record as persisted, or nil when no row changed (another
// worker settled or claimed it first), so the caller can report exactly the
// executions this call ended.
func settleCrashedExecution(tx *gorm.DB, router OutboxRouter, candidate executionModel, now, expired time.Time) (*execution.Record, error) {
	message := fmt.Sprintf("execution was abandoned by its worker %d times and is not being run again; re-queue it to try once more", candidate.ReclaimCount)
	return settleAs(tx, router, candidate, abandoned(tx, expired), now, execution.StatusFailed, "execution.crashed", message)
}

// settleCalledExecution ends a called run whose worker died, and its caller's with it:
// the caller had it in its own goroutine. The caller begins again and calls anew, so a
// worker that took this one over too would do everything in it twice. That repairs it,
// so it ends as cancelled, which alarms nobody.
func settleCalledExecution(tx *gorm.DB, router OutboxRouter, candidate executionModel, now, expired time.Time) (*execution.Record, error) {
	return settleAs(tx, router, candidate, abandoned(tx, expired), now, execution.StatusCancelled, "execution.crashed",
		"the server stopped during this run; the run that called it begins again and starts it anew, unless it is over")
}

// abandoned is the condition of a run whose worker is gone.
func abandoned(tx *gorm.DB, expired time.Time) *gorm.DB {
	return tx.Where("status = ? AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?", string(execution.StatusRunning), expired)
}

// calledRun reports whether another run waits, or waited, for the result of this one.
// The run of an error workflow has a parent too, but one that had ended before.
func calledRun(tx *gorm.DB, candidate executionModel) (bool, error) {
	if candidate.ParentExecutionID == "" {
		return false, nil
	}
	var callers int64
	if err := tx.Model(&executionModel{}).
		Where("tenant_id = ? AND id = ? AND (finished_at IS NULL OR finished_at > ?)", candidate.TenantID, candidate.ParentExecutionID, candidate.StartedAt).
		Count(&callers).Error; err != nil {
		return false, fmt.Errorf("read the calling execution: %w", err)
	}
	return callers > 0, nil
}

// loadClaimed reads what a claimed run executes. unreadable is a fault of the
// stored run itself, which every later claim of it would meet again.
func loadClaimed(tx *gorm.DB, candidate executionModel) (document workflow.Document, plan *executionPlanModel, unreadable, err error) {
	var version workflowVersionModel
	if err := tx.Where("tenant_id = ? AND id = ?", candidate.TenantID, candidate.WorkflowVersionID).First(&version).Error; err != nil {
		if err = mapNotFound(err, "workflow version"); errors.Is(err, ErrNotFound) {
			return document, nil, err, nil
		}
		return document, nil, nil, err
	}
	stored, unreadable := versionFromModel(version)
	if unreadable != nil {
		return document, nil, unreadable, nil
	}
	// A partial run's plan, and the draft a run of an unsaved canvas executes
	// instead of the revision beside it.
	if plan, err = findExecutionPlan(tx, candidate.TenantID, candidate.ID); err != nil {
		return document, nil, nil, err
	}
	draft, unreadable := plan.draftDocument()
	if draft != nil {
		return *draft, plan, unreadable, nil
	}
	return stored.Document, plan, unreadable, nil
}

// settleUnreadableExecution ends a run this call has just claimed and cannot
// read.
func settleUnreadableExecution(tx *gorm.DB, router OutboxRouter, candidate executionModel, now time.Time, cause error) (*execution.Record, error) {
	return settleAs(tx, router, candidate, tx.Where("lease_owner = ?", candidate.LeaseOwner), now, execution.StatusFailed,
		"execution.unreadable", "the stored workflow of this execution cannot be read: "+cause.Error())
}

func settleAs(tx *gorm.DB, router OutboxRouter, candidate executionModel, still *gorm.DB, now time.Time, status execution.Status, code, message string) (*execution.Record, error) {
	errorPayload, err := json.Marshal(map[string]string{"code": code, "message": message})
	if err != nil {
		return nil, err
	}
	result := tx.Model(&executionModel{}).
		Where("id = ? AND tenant_id = ?", candidate.ID, candidate.TenantID).Where(still).
		Updates(map[string]any{
			"status":           string(status),
			"output":           []byte("null"),
			"error":            []byte(errorPayload),
			"finished_at":      &now,
			"lease_owner":      "",
			"lease_expires_at": nil,
		})
	if result.Error != nil {
		return nil, fmt.Errorf("settle execution: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return nil, nil
	}
	if err := enqueueExecutionOutcome(tx, router, candidate.TenantID, candidate.ID, now); err != nil {
		return nil, err
	}
	if err := recordUsage(tx, candidate.TenantID, candidate.ID); err != nil {
		return nil, err
	}
	candidate.Status = string(status)
	candidate.Output = []byte("null")
	candidate.Error = errorPayload
	candidate.FinishedAt = &now
	candidate.LeaseOwner = ""
	candidate.LeaseExpiresAt = nil
	record := executionFromModel(candidate)
	return &record, nil
}

// ExtendLease renews the fenced lease of one running execution.
//
// It is the heartbeat under the lease. A lease long enough to cover the longest
// run is a lease that keeps crashed work invisible for that long, and a lease
// as short as the run timeout expires while the worker is still persisting the
// trace it just produced — which is how the same execution came to be run twice
// (BUG-1tj5wy). Renewing the lease while the worker is alive makes the lease
// mean "this worker is still here" rather than "this worker was predicted to
// need this long", and leaves recovery of a genuinely dead worker to the same
// expiry it always used.
//
// The update carries the lease owner and the two live statuses, so it is a
// no-op — false, not an error — for a lease this worker no longer holds: a row
// whose lease was reclaimed, or one already settled. The caller decides what a
// lost fence means; the repository only reports it.
func (store *GORMExecutionStore) ExtendLease(ctx context.Context, tenant TenantScope, executionID, leaseOwner string, leaseUntil time.Time) (bool, error) {
	if err := tenant.validate(); err != nil {
		return false, err
	}
	if executionID == "" || leaseOwner == "" || leaseUntil.IsZero() {
		return false, fmt.Errorf("execution ID, lease owner, and lease expiry are required")
	}
	result := store.db.WithContext(ctx).Model(&executionModel{}).
		Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status IN ?",
			tenant.ID, executionID, leaseOwner, []string{string(execution.StatusRunning), string(execution.StatusCancelling)}).
		Update("lease_expires_at", leaseUntil.UTC())
	if result.Error != nil {
		store.leases.failed(ctx, 0)
		return false, fmt.Errorf("extend execution lease: %w", result.Error)
	}
	store.leases.wrote(0)
	return result.RowsAffected > 0, nil
}

// ExecutionState reads the status of one execution, and nothing else.
//
// The poll a running worker keeps to notice cancellation asks one question
// several times a second. Get answers it by loading the record and its whole
// node-run trace, which is a payload read per tick per running execution and
// grows with the trace the run is producing. This is the same question asked as
// a single-column read.
//
// The second return reports whether cancellation has been requested or already
// taken effect, which is the only part of the answer the poll acts on.
func (store *GORMExecutionStore) ExecutionState(ctx context.Context, tenant TenantScope, executionID string) (execution.Status, bool, error) {
	if err := tenant.validate(); err != nil {
		return "", false, err
	}
	if executionID == "" {
		return "", false, fmt.Errorf("execution ID is required")
	}
	var state struct{ Status string }
	if err := store.db.WithContext(ctx).Model(&executionModel{}).
		Select("status").
		Where("tenant_id = ? AND id = ?", tenant.ID, executionID).
		First(&state).Error; err != nil {
		return "", false, mapNotFound(err, "execution")
	}
	status := execution.Status(state.Status)
	return status, status == execution.StatusCancelling || status == execution.StatusCancelled, nil
}

// NodeResponsesAfter reads the node runs of one execution after a sequence
// that carry a response (a Respond to Webhook or Respond to Chat node's), in
// sequence order, with only their node, sequence, status and response: the
// read a chat answered by Respond to Chat nodes polls while its run works,
// which would otherwise load every node run's input and output once a second
// per open conversation.
func (store *GORMExecutionStore) NodeResponsesAfter(ctx context.Context, tenant TenantScope, executionID string, afterSequence int) ([]execution.NodeRun, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	if executionID == "" {
		return nil, fmt.Errorf("execution ID is required")
	}
	var rows []struct {
		NodeID   string
		Sequence int
		Status   string
		Response []byte
	}
	if err := store.db.WithContext(ctx).Model(&executionNodeRunModel{}).
		Select("node_id", "sequence", "status", "response").
		Where("tenant_id = ? AND execution_id = ? AND sequence > ? AND response IS NOT NULL", tenant.ID, executionID, afterSequence).
		Order("sequence ASC").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read node responses: %w", err)
	}
	runs := make([]execution.NodeRun, 0, len(rows))
	for _, row := range rows {
		runs = append(runs, execution.NodeRun{
			TenantID: tenant.ID, ExecutionID: executionID, NodeID: row.NodeID, Sequence: row.Sequence,
			Status: execution.Status(row.Status), Response: append(json.RawMessage(nil), row.Response...),
		})
	}
	return runs, nil
}

// UpdateRuntime writes a claimed execution's outcome and releases its lease.
//
// The record it returns is the one it was given, as it ended. Only that of a run that did
// not succeed is read back with its node runs, without their payloads (see
// settledNodeRunColumns), to say where it stopped.
func (store *GORMExecutionStore) UpdateRuntime(ctx context.Context, tenant TenantScope, record execution.Record) (execution.Record, error) {
	if err := tenant.validate(); err != nil {
		return execution.Record{}, err
	}
	if record.ID == "" || record.Status == "" || record.LeaseOwner == "" {
		return execution.Record{}, fmt.Errorf("execution ID, status, and lease owner are required")
	}
	output, err := payloadOnce(record.Output, record.RedactedOutput())
	if err != nil {
		return execution.Record{}, fmt.Errorf("execution output: %w", err)
	}
	errorPayload, err := payload(record.Error)
	if err != nil {
		return execution.Record{}, fmt.Errorf("execution error: %w", err)
	}
	cancellationError := []byte(`{"code":"execution.cancelled","message":"execution cancellation was accepted before completion"}`)

	// Two updates rather than one carrying a CASE, and the reason is a defect
	// this shape caused rather than a preference. The CASE branches were all
	// untyped placeholders, which PostgreSQL types as `text`; assigning that
	// into the `bytea` output and error columns is refused during parse
	// analysis, so the *whole* UPDATE was rejected and status, finished_at and
	// the lease columns were never written either. SQLite's type affinity
	// accepted the identical statement, so the tier people run in production
	// was the only one that broke: every execution stayed `running`, its lease
	// expired, and the workflow ran again, once a minute, for ever.
	//
	// Written as two statements because each placeholder then lands directly
	// in the column it belongs to and the driver types it from that column.
	// At most one of them matches: an execution's status is either running or
	// cancelling, never both. Running is tried first because it nearly always
	// is, and because a cancel request only ever turns running into
	// cancelling, so one that lands between the two is caught by the second.
	var affected int64
	// before is set for a run that ended so before: the answer to that write was lost
	// on its way, and this is the same once more.
	var before int64
	succeeded := false
	store.readWaitAhead(ctx, record.LastWait.ID)
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		finished := tx.Model(&executionModel{}).
			Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status = ?",
				tenant.ID, record.ID, record.LeaseOwner, string(execution.StatusRunning)).
			Updates(map[string]any{
				"status":           string(record.Status),
				"output":           output,
				"error":            errorPayload,
				"finished_at":      record.FinishedAt,
				"lease_owner":      "",
				"lease_expires_at": nil,
			})
		if finished.Error != nil {
			return finished.Error
		}
		affected = finished.RowsAffected
		if affected == 0 {
			cancelled := tx.Model(&executionModel{}).
				Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status = ?",
					tenant.ID, record.ID, record.LeaseOwner, string(execution.StatusCancelling)).
				Updates(map[string]any{
					"status":           string(execution.StatusCancelled),
					"output":           []byte("null"),
					"error":            cancellationError,
					"finished_at":      record.FinishedAt,
					"lease_owner":      "",
					"lease_expires_at": nil,
				})
			if cancelled.Error != nil {
				return cancelled.Error
			}
			if affected = cancelled.RowsAffected; affected > 0 {
				if err := endWait(tx, tenant.ID, record.ID, record.LastWait); err != nil {
					return err
				}
			} else {
				return tx.Model(&executionModel{}).Where("tenant_id = ? AND id = ? AND lease_owner = '' AND finished_at = ?", tenant.ID, record.ID, record.FinishedAt).
					Count(&before).Error
			}
			// The cancellation won the race; the reported outcome is discarded
			// deliberately, which is what the CASE was expressing. The run is
			// still metered: it ran, and its node runs are already stored.
			record.SetRedactedOutput(execution.Redacted{})
			output, errorPayload = []byte("null"), cancellationError
			return recordUsage(tx, tenant.ID, record.ID)
		}
		succeeded = record.Status == execution.StatusSucceeded
		if err := endWait(tx, tenant.ID, record.ID, record.LastWait); err != nil {
			return err
		}
		// In this transaction, so the outcome and its event commit together:
		// a worker that dies after the commit leaves the event for any
		// dispatcher, and one that dies before it leaves neither.
		if err := enqueueExecutionOutcome(tx, store.outboxRouter(), tenant.ID, record.ID, time.Now()); err != nil {
			return err
		}
		if record.StaticData != nil {
			if err := saveStaticData(tx, tenant.ID, record.WorkflowID, record.StaticData); err != nil {
				return err
			}
		}
		return recordUsage(tx, tenant.ID, record.ID)
	})
	if err != nil {
		return execution.Record{}, fmt.Errorf("update execution runtime state: %w", err)
	}
	if affected == 0 && before == 0 {
		return execution.Record{}, ErrNotFound
	}
	if before > 0 {
		return store.Get(ctx, tenant, record.ID)
	}
	settled := record
	if succeeded {
		settled.LeaseOwner, settled.StaticData, settled.LastWait = "", nil, execution.EndedWait{}
	} else if settled, err = store.read(ctx, tenant, record.ID, []string{"Input", "Output", "Error"}, settledNodeRunColumns...); err != nil {
		return execution.Record{}, err
	}
	// The payloads as just stored; the input never changes after creation.
	settled.Input, settled.Error = record.Input, errorPayload
	if already := record.RedactedOutput(); already.Is(output) {
		settled.SetRedactedOutput(already)
	} else {
		settled.Output = output
	}
	return settled, nil
}

// Cancel persists a cancellation request. Queued work becomes terminal before
// any worker can claim it; running work enters cancelling so its local worker
// can observe the request and write the final cancelled state. The record comes
// without its output and the data of its node runs.
func (store *GORMExecutionStore) Cancel(ctx context.Context, tenant TenantScope, executionID string) (execution.Record, error) {
	if err := tenant.validate(); err != nil {
		return execution.Record{}, err
	}
	if executionID == "" {
		return execution.Record{}, fmt.Errorf("execution ID is required")
	}
	// A worker may claim the run or put it back between the read and the write. Then
	// nothing is written, and the run is looked at again.
	for tries := 1; ; tries++ {
		record, moved, err := store.cancel(ctx, tenant, executionID)
		if err != nil || !moved || tries == cancelTries {
			return record, err
		}
	}
}

// cancelTries is how often a run is looked at that changes all the while.
const cancelTries = 10

// cancel is one try of Cancel. moved is set when the run had another status by the
// time it was written.
func (store *GORMExecutionStore) cancel(ctx context.Context, tenant TenantScope, executionID string) (record execution.Record, moved bool, err error) {
	withoutOutput := []string{"output"}
	var model executionModel
	if err := store.db.WithContext(ctx).Omit(withoutOutput...).Where("tenant_id = ? AND id = ?", tenant.ID, executionID).First(&model).Error; err != nil {
		return execution.Record{}, false, mapNotFound(err, "execution")
	}
	now := time.Now().UTC()
	updates := map[string]any{}
	switch execution.Status(model.Status) {
	// A waiting execution holds no worker and no lease, so cancellation
	// completes it at once like a queued one: entering cancelling would wait
	// for a worker that does not exist to observe the request. Unlike a queued
	// one it stopped on a node, which cancelWaiting records.
	case execution.StatusWaiting:
		if err := store.cancelWaiting(ctx, tenant, executionID, now); err != nil {
			return execution.Record{}, false, err
		}
		record, err := store.read(ctx, tenant, executionID, withoutOutput, settledNodeRunColumns...)
		// Waiting again: it was answered meanwhile, and got to its next wait.
		return record, record.Status == execution.StatusQueued || record.Status == execution.StatusRunning || record.Status == execution.StatusWaiting, err
	case execution.StatusQueued:
		updates["status"] = string(execution.StatusCancelled)
		updates["finished_at"] = &now
		updates["lease_owner"] = ""
		updates["lease_expires_at"] = nil
	case execution.StatusRunning:
		updates["status"] = string(execution.StatusCancelling)
		updates["cancellation_requested_at"] = &now
	case execution.StatusCancelling, execution.StatusCancelled, execution.StatusSucceeded, execution.StatusFailed:
		return executionFromModel(model), false, nil
	default:
		return execution.Record{}, false, fmt.Errorf("execution %q has unsupported status %q", executionID, model.Status)
	}
	// The status the row was read in is part of the guard, so a worker that
	// claimed a queued run between the read and this write is not overwritten,
	// and a queued run that this call made terminal is metered exactly once.
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updated := tx.Model(&executionModel{}).
			Where("tenant_id = ? AND id = ? AND status = ?", tenant.ID, executionID, model.Status).Updates(updates)
		if updated.Error != nil {
			return updated.Error
		}
		moved = updated.RowsAffected == 0
		if moved || updates["status"] != string(execution.StatusCancelled) {
			return nil
		}
		return recordUsage(tx, tenant.ID, executionID)
	})
	if err != nil {
		return execution.Record{}, false, fmt.Errorf("cancel execution: %w", err)
	}
	record, err = store.read(ctx, tenant, executionID, withoutOutput, settledNodeRunColumns...)
	return record, moved, err
}

// waitCancelledError is the node-run error a wait cancelled in place carries,
// spelled with the code the runner gives a node its cancellation interrupted.
var waitCancelledError = []byte(`{"code":"execution.cancelled","message":"execution was cancelled while this node waited"}`)

// cancelWaiting completes a waiting execution as cancelled and settles the
// wait that held it, in one transaction.
//
// The suspended node is where the run stopped, so it gets a cancelled trace
// row: the runner never recorded one (a suspended node has not finished), and
// without it a reloaded inspector found nothing for the node and read it as
// "Not reached" beside a cancelled execution. The wait is consumed too, so its
// token is spent and the sweeper, which lists unconsumed waits past their
// deadline, stops visiting a run that is already over.
//
// The status guard makes a race with a resume harmless: whichever of the two
// moves the execution out of waiting first wins, and the loser changes nothing.
func (store *GORMExecutionStore) cancelWaiting(ctx context.Context, tenant TenantScope, executionID string, now time.Time) error {
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cancelled := tx.Model(&executionModel{}).
			Where("tenant_id = ? AND id = ? AND status = ?", tenant.ID, executionID, string(execution.StatusWaiting)).
			Updates(map[string]any{
				"status":           string(execution.StatusCancelled),
				"finished_at":      &now,
				"lease_owner":      "",
				"lease_expires_at": nil,
			})
		if cancelled.Error != nil {
			return fmt.Errorf("cancel execution: %w", cancelled.Error)
		}
		if cancelled.RowsAffected == 0 {
			return nil
		}
		var wait executionWaitModel
		err := tx.Omit("checkpoint").
			Where("tenant_id = ? AND execution_id = ? AND consumed_at IS NULL", tenant.ID, executionID).
			Order("id DESC").First(&wait).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return recordUsage(tx, tenant.ID, executionID)
		}
		if err != nil {
			return fmt.Errorf("lookup suspended wait: %w", err)
		}
		rewritten, err := rewriting(tx, wait.ID)
		if err != nil {
			return err
		}
		defer rewritten()
		if err := tx.Model(&executionWaitModel{}).Where("id = ? AND consumed_at IS NULL", wait.ID).
			Updates(map[string]any{
				"consumed_at": &now, "outcome": WaitOutcomeCancelled,
				"resume_token": "", "updated_at": now,
			}).Error; err != nil {
			return fmt.Errorf("settle cancelled wait: %w", err)
		}
		var held executionWaitModel
		if err := tx.Select("checkpoint").Where("id = ?", wait.ID).Take(&held).Error; err != nil {
			return fmt.Errorf("read cancelled wait: %w", err)
		}
		taken, err := existingNodeRuns(tx, tenant.ID, executionID)
		if err != nil {
			return err
		}
		// After every row already stored: the wait's RunCount is where the
		// resumed segment would have started, and the stored maximum covers a
		// trace that outgrew it. The row is the next try of the run the wait
		// interrupted, or of the node's next free one where the checkpoint does
		// not say, so a wait inside a loop does not collide with its earlier
		// iterations.
		sequence := wait.RunCount
		attempt, runIndex := 1, 0
		suspended, known := suspendedRun(held.Checkpoint)
		for key, stored := range taken {
			if stored > sequence {
				sequence = stored
			}
			if key.nodeID != wait.NodeID {
				continue
			}
			if known && key.runIndex == suspended {
				attempt = max(attempt, key.attempt+1)
			}
			if !known && key.attempt == 1 {
				runIndex = max(runIndex, key.runIndex+1)
			}
		}
		if known {
			runIndex = suspended
		}
		id, err := workflow.NewID("run")
		if err != nil {
			return err
		}
		row := executionNodeRunModel{
			ID: id, TenantID: tenant.ID, ExecutionID: executionID, NodeID: wait.NodeID,
			Attempt: attempt, RunIndex: runIndex, Sequence: sequence + 1,
			Status: string(execution.StatusCancelled),
			Input:  []byte("null"), Output: []byte("null"),
			Error:     append([]byte(nil), waitCancelledError...),
			StartedAt: wait.CreatedAt, FinishedAt: &now,
		}
		if row.AILog, err = suspendedCallLog(held.Checkpoint); err != nil {
			return err
		}
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("record cancelled wait node: %w", err)
		}
		return recordUsage(tx, tenant.ID, executionID)
	})
}

// suspendedRun is which run of its node a wait interrupted, and whether the
// checkpoint says so.
func suspendedRun(checkpoint []byte) (int, bool) {
	var kept struct {
		SuspendRun *int `json:"suspendRun"`
	}
	if json.Unmarshal(checkpoint, &kept) != nil || kept.SuspendRun == nil || *kept.SuspendRun < 0 {
		return 0, false
	}
	return *kept.SuspendRun, true
}

// suspendedCallLog is what a suspended node had logged of its model and tool
// calls. A node that waits has no row yet, so without it a run cancelled there
// would show none of the calls it made and meter none of them.
func suspendedCallLog(checkpoint []byte) ([]byte, error) {
	var kept struct {
		Captured struct {
			AILog json.RawMessage `json:"aiLog"`
		} `json:"captured"`
		Partial struct {
			AILog json.RawMessage `json:"aiLog"`
		} `json:"partial"`
	}
	if json.Unmarshal(checkpoint, &kept) != nil {
		return nil, nil
	}
	log := kept.Captured.AILog
	if len(log) == 0 {
		log = kept.Partial.AILog
	}
	if len(log) == 0 {
		return nil, nil
	}
	return payload(log)
}

// CreateNodeRun appends a node attempt only to an execution visible to the
// current tenant.
//
// One row is the batch of one: the collision handling that keeps a loop trace
// writable (see CreateNodeRuns) applies to the suspend path and the incremental
// writers too, so a caller cannot append a row that the same run has already
// recorded.
func (store *GORMExecutionStore) CreateNodeRun(ctx context.Context, tenant TenantScope, nodeRun execution.NodeRun) (execution.NodeRun, error) {
	stored, err := store.CreateNodeRuns(ctx, tenant, []execution.NodeRun{nodeRun})
	if err != nil {
		return execution.NodeRun{}, err
	}
	if len(stored) == 0 {
		// Already stored under this exact key and sequence: the caller's own
		// row, as it is in the table, rather than an empty answer.
		return nodeRun, nil
	}
	return stored[0], nil
}

// CreateNodeRuns appends a batch of node attempts to one execution in a single
// transaction, and returns them as stored.
//
// One transaction rather than one per row, because the trace is written after
// the graph has finished: a hundred-iteration loop is a hundred round trips in
// the window where the worker must still hold its lease, and the wall time of
// that window is what used to push a run past its lease and hand it to a second
// worker (BUG-1tj5wy).
//
// The batch is also where the trace's keys are made unique. The runner stamps
// RunIndex on a row that ran, failed tries included, and leaves it 0 on the
// rows it records for a node it skipped. A node inside a loop therefore
// produces several rows with the same
// (execution, node, attempt, run_index), which uidx_node_runs_attempt refuses,
// and the run never reaches a terminal state: the write fails, the execution
// stays running, and the next lease holder re-runs the graph and hits the same
// collision for ever (BUG-hfhzq6).
//
// So a row whose key is taken is given the next free index instead of being
// refused — the row is real, its node ran (or was pruned) a second time, and
// only its index was missing. A row whose key is taken *and* whose sequence
// matches the stored row is the same row written twice, which is what an
// incremental writer followed by this batch produces; it is skipped rather than
// duplicated, which is what makes this write idempotent.
func (store *GORMExecutionStore) CreateNodeRuns(ctx context.Context, tenant TenantScope, nodeRuns []execution.NodeRun) ([]execution.NodeRun, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	if len(nodeRuns) == 0 {
		return nil, nil
	}
	// One execution and one lease per batch: the fence below is checked once,
	// so a batch naming a second lease owner would smuggle rows past it.
	executionID, leaseOwner := nodeRuns[0].ExecutionID, nodeRuns[0].LeaseOwner
	for _, nodeRun := range nodeRuns {
		if nodeRun.ExecutionID != executionID || nodeRun.LeaseOwner != leaseOwner {
			return nil, fmt.Errorf("a node run batch must belong to one execution and one lease owner")
		}
	}
	models := make([]executionNodeRunModel, 0, len(nodeRuns))
	var created []executionNodeRunModel
	for _, nodeRun := range nodeRuns {
		if nodeRun.LeaseOwner == "" {
			return nil, fmt.Errorf("node run lease owner is required")
		}
		model, err := nodeRunModel(tenant, nodeRun)
		if err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	if len(models) <= nodeRunInsertRows {
		appended, err := storeNodeRuns(store.db.WithContext(ctx), tenant.ID, executionID, leaseOwner, models)
		if err == nil {
			if !appended {
				return nil, mapNotFound(gorm.ErrRecordNotFound, "execution")
			}
			stored := make([]execution.NodeRun, 0, len(models))
			for index := range models {
				stored = append(stored, nodeRunFromModel(models[index]))
			}
			return stored, nil
		}
		if !errors.Is(err, gorm.ErrDuplicatedKey) {
			return nil, fmt.Errorf("create execution node runs: %w", err)
		}
	}
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Only the fence is asked here, once per node of a run that saves its
		// progress, so the run's input and output stay in the database.
		var parent executionModel
		if err := tx.Select("id").Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status IN (?, ?)", tenant.ID, executionID, leaseOwner, string(execution.StatusRunning), string(execution.StatusCancelling)).First(&parent).Error; err != nil {
			return mapNotFound(err, "execution")
		}
		taken, err := existingNodeRuns(tx, tenant.ID, executionID)
		if err != nil {
			return err
		}
		// The stored keys are read once for the whole batch. Repairing from the
		// in-memory keys alone would be enough for a fresh trace and wrong for a
		// resumed one, whose first segment is already in the table.
		created = make([]executionNodeRunModel, 0, len(models))
		for index := range models {
			key := nodeRunKey{models[index].NodeID, models[index].Attempt, models[index].RunIndex}
			// Walk the key forward until it is either free — the missing index
			// this row needs — or turns out to be this very row, already
			// stored under a later index because an earlier call repaired it.
			alreadyStored := false
			for {
				storedSequence, collides := taken[key]
				if !collides {
					break
				}
				if storedSequence == models[index].Sequence {
					alreadyStored = true
					break
				}
				models[index].RunIndex++
				key = nodeRunKey{models[index].NodeID, models[index].Attempt, models[index].RunIndex}
			}
			if alreadyStored {
				continue
			}
			taken[key] = models[index].Sequence
			created = append(created, models[index])
		}
		if len(created) == 0 {
			return nil
		}
		if err := tx.CreateInBatches(&created, insertRows(tx)).Error; err != nil {
			return fmt.Errorf("create execution node runs: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Only the rows this call created, in the caller's sequence order, each
	// carrying the run index it was stored under. A row that was already
	// stored under the same key and sequence is not returned: it is not this
	// call's row to announce, which is what lets an incremental writer publish
	// the rows it persisted and the flush publish only the ones it added
	// itself.
	stored := make([]execution.NodeRun, 0, len(created))
	for index := range created {
		stored = append(stored, nodeRunFromModel(created[index]))
	}
	return stored, nil
}

// nodeRunInsertRows is the most rows one statement inserts. A statement takes
// 65,535 parameters on PostgreSQL and 32,766 on SQLite, and a row is 16, so a
// long loop's whole trace does not fit in one.
const nodeRunInsertRows = 500

// sqliteInsertRows is the same for SQLite. Its driver looks for each parameter
// among all of the statement's, so 500 rows in one statement took a hundred
// times as long to bind as they do in short ones, and most of the time to store.
const sqliteInsertRows = 16

func insertRows(db *gorm.DB) int {
	if db.Name() == "postgres" {
		return nodeRunInsertRows
	}
	return sqliteInsertRows
}

// largeNodeRun is how much text of a row goes to PostgreSQL in two parts.
const largeNodeRun = 8 << 20

// storeNodeRuns is appendNodeRuns that saves a large row's output after its
// input, in one transaction, on PostgreSQL. The driver holds what it sends three
// times over, so in one statement the two took twice the memory. SQLite writes
// a row whole whatever changes in it, and would gain nothing.
func storeNodeRuns(db *gorm.DB, tenantID, executionID, leaseOwner string, models []executionNodeRunModel) (bool, error) {
	later := map[int][]byte{}
	if db.Name() == "postgres" {
		for index := range models {
			if len(models[index].Input)+len(models[index].Output) > largeNodeRun && len(models[index].Input) > 0 {
				later[index] = models[index].Output
			}
		}
	}
	if rows := insertRows(db); len(models) > rows {
		// All of them or none, as with one statement.
		held := true
		err := db.Transaction(func(tx *gorm.DB) (err error) {
			for part := range slices.Chunk(models, rows) {
				if held, err = appendNodeRuns(tx, tenantID, executionID, leaseOwner, part); err != nil || !held {
					return err
				}
			}
			return nil
		})
		return held && err == nil, err
	}
	if len(later) == 0 {
		return appendNodeRuns(db, tenantID, executionID, leaseOwner, models)
	}
	first := slices.Clone(models)
	for index := range later {
		first[index].Output = []byte("null")
	}
	appended := false
	err := db.Transaction(func(tx *gorm.DB) (err error) {
		if appended, err = appendNodeRuns(tx, tenantID, executionID, leaseOwner, first); err != nil || !appended {
			return err
		}
		for index, output := range later {
			if err := tx.Model(&executionNodeRunModel{}).Where("tenant_id = ? AND id = ?", tenantID, models[index].ID).
				UpdateColumn("output", output).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return appended && err == nil, err
}

// appendNodeRuns inserts rows whose keys are all free, in one statement that
// also checks the lease, and reports whether the lease held. A key that is
// taken fails it whole with gorm.ErrDuplicatedKey, and nothing is stored.
//
// Nearly every write is this case, and it runs once or more in every run that
// saves its progress. Reading the stored keys first took five round trips, and
// made a loop's trace cost the square of its length.
func appendNodeRuns(db *gorm.DB, tenantID, executionID, leaseOwner string, models []executionNodeRunModel) (bool, error) {
	runs, err := quotedTable(db, &executionNodeRunModel{})
	if err != nil {
		return false, err
	}
	executions, err := quotedTable(db, &executionModel{})
	if err != nil {
		return false, err
	}
	postgres := db.Name() == "postgres"
	fresh := "VALUES "
	arguments := []any{tenantID, executionID, leaseOwner, string(execution.StatusRunning), string(execution.StatusCancelling)}
	if postgres {
		columns := nodeRunColumns(models)
		arrays := make([]string, len(columns))
		for index, column := range columns {
			arrays[index] = "$" + strconv.Itoa(len(arguments)+1) + "::" + column.kind + "[]"
			arguments = append(arguments, column.values)
		}
		fresh = "SELECT * FROM unnest(" + strings.Join(arrays, ", ") + ")"
	} else {
		const row = "(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
		fresh += row + strings.Repeat(", "+row, len(models)-1)
		for _, model := range models {
			arguments = append(arguments, model.ID, model.TenantID, model.ExecutionID, model.NodeID, model.RunIndex, model.Attempt,
				model.Sequence, model.Status, model.Input, model.Output, model.Error, model.Response, model.Console, model.AILog,
				model.StartedAt, model.FinishedAt)
		}
	}
	held := "tenant_id = ? AND id = ? AND lease_owner = ? AND status IN (?, ?)"
	if postgres {
		held = "tenant_id = $1 AND id = $2 AND lease_owner = $3 AND status IN ($4, $5)"
	}
	statement := "WITH held AS (SELECT 1 AS yes FROM " + executions + " WHERE " + held + ") " +
		"INSERT INTO " + runs + " (id, tenant_id, execution_id, node_id, run_index, attempt, sequence, status, input, output, error, response, console, ai_log, started_at, finished_at) " +
		"SELECT fresh.* FROM (" + fresh + ") AS fresh WHERE EXISTS (SELECT 1 FROM held)"
	if !postgres {
		result := db.Exec(statement, arguments...)
		return result.RowsAffected > 0, result.Error
	}
	// Past GORM, which would spread an array over one parameter per element.
	result, err := db.Statement.ConnPool.ExecContext(db.Statement.Context, statement, arguments...)
	if err != nil {
		if translator, ok := db.Dialector.(gorm.ErrorTranslator); ok {
			err = translator.Translate(err)
		}
		return false, err
	}
	inserted, err := result.RowsAffected()
	return inserted > 0, err
}

// nodeRunColumn is one column of several rows, as a PostgreSQL array.
type nodeRunColumn struct {
	kind   string
	values any
}

// nodeRunColumns turns rows into their columns, in the order appendNodeRuns
// names them. As arrays the statement reads the same however many rows it
// inserts, so the server parses and plans it once, and not anew for the
// hundreds of parameters of each batch.
func nodeRunColumns(models []executionNodeRunModel) []nodeRunColumn {
	return []nodeRunColumn{
		{"varchar", column(models, func(model *executionNodeRunModel) string { return model.ID })},
		{"varchar", column(models, func(model *executionNodeRunModel) string { return model.TenantID })},
		{"varchar", column(models, func(model *executionNodeRunModel) string { return model.ExecutionID })},
		{"varchar", column(models, func(model *executionNodeRunModel) string { return model.NodeID })},
		{"bigint", column(models, func(model *executionNodeRunModel) int64 { return int64(model.RunIndex) })},
		{"bigint", column(models, func(model *executionNodeRunModel) int64 { return int64(model.Attempt) })},
		{"bigint", column(models, func(model *executionNodeRunModel) int64 { return int64(model.Sequence) })},
		{"varchar", column(models, func(model *executionNodeRunModel) string { return model.Status })},
		{"bytea", pgpayload.Array(column(models, func(model *executionNodeRunModel) []byte { return model.Input }))},
		{"bytea", pgpayload.Array(column(models, func(model *executionNodeRunModel) []byte { return model.Output }))},
		{"bytea", column(models, func(model *executionNodeRunModel) []byte { return model.Error })},
		{"bytea", column(models, func(model *executionNodeRunModel) []byte { return model.Response })},
		{"bytea", column(models, func(model *executionNodeRunModel) []byte { return model.Console })},
		{"bytea", column(models, func(model *executionNodeRunModel) []byte { return model.AILog })},
		{"timestamptz", column(models, func(model *executionNodeRunModel) time.Time { return model.StartedAt })},
		{"timestamptz", column(models, func(model *executionNodeRunModel) *time.Time { return model.FinishedAt })},
	}
}

func column[Model, Value any](models []Model, read func(*Model) Value) []Value {
	values := make([]Value, len(models))
	for index := range models {
		values[index] = read(&models[index])
	}
	return values
}

// quotedTable is a model's table name, prefix included, for a raw statement.
func quotedTable(db *gorm.DB, model any) (string, error) {
	statement := &gorm.Statement{DB: db}
	if err := statement.Parse(model); err != nil {
		return "", err
	}
	return statement.Quote(statement.Schema.Table), nil
}

// existingNodeRuns reads the identity of every trace row already stored for one
// execution: node, attempt, run index and the sequence that distinguishes a row
// from a duplicate of itself.
func existingNodeRuns(tx *gorm.DB, tenantID, executionID string) (map[nodeRunKey]int, error) {
	var rows []executionNodeRunModel
	if err := tx.Model(&executionNodeRunModel{}).
		Select("node_id", "attempt", "run_index", "sequence").
		Where("tenant_id = ? AND execution_id = ?", tenantID, executionID).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read execution trace keys: %w", err)
	}
	taken := make(map[nodeRunKey]int, len(rows))
	for _, row := range rows {
		taken[nodeRunKey{row.NodeID, row.Attempt, row.RunIndex}] = row.Sequence
	}
	return taken, nil
}

// nodeRunModel validates one node run on its way to durable storage, mints the
// identifier and start time a caller left unset, and encodes the three payload
// columns through the redacting payload path.
func nodeRunModel(tenant TenantScope, nodeRun execution.NodeRun) (executionNodeRunModel, error) {
	if err := validateNodeRun(nodeRun); err != nil {
		return executionNodeRunModel{}, err
	}
	if nodeRun.ID == "" {
		id, err := workflow.NewID("run")
		if err != nil {
			return executionNodeRunModel{}, err
		}
		nodeRun.ID = id
	}
	if nodeRun.StartedAt.IsZero() {
		nodeRun.StartedAt = time.Now().UTC()
	}
	redactedInput, redactedOutput := nodeRun.Redacted()
	input, err := payloadOnce(nodeRun.Input, redactedInput)
	if err != nil {
		return executionNodeRunModel{}, fmt.Errorf("node run input: %w", err)
	}
	output, err := payloadOnce(nodeRun.Output, redactedOutput)
	if err != nil {
		return executionNodeRunModel{}, fmt.Errorf("node run output: %w", err)
	}
	errorPayload, err := payload(nodeRun.Error)
	if err != nil {
		return executionNodeRunModel{}, fmt.Errorf("node run error: %w", err)
	}
	// A node that answered nobody stores NULL rather than an empty body: the
	// two are different answers, and only one of them means "this node replied
	// to the caller".
	var response []byte
	if len(nodeRun.Response) > 0 {
		// As it is: this is what the caller is sent, and a caller waiting in
		// another process is answered from this row. Redacted here, a cookie or
		// a token the workflow hands out arrived as "[redacted]". The surfaces
		// that show a run redact it (execution.RedactResponse).
		response, err = triggerPayload(nodeRun.Response)
		if err != nil {
			return executionNodeRunModel{}, fmt.Errorf("node run response: %w", err)
		}
	}
	// Console output is stored the same way: NULL for a node that printed
	// nothing, never an empty console it did not print.
	var console []byte
	if len(nodeRun.Console) > 0 {
		console, err = payload(nodeRun.Console)
		if err != nil {
			return executionNodeRunModel{}, fmt.Errorf("node run console: %w", err)
		}
	}
	// The call log likewise: NULL for a node that called no model.
	var aiLog []byte
	if len(nodeRun.AILog) > 0 {
		aiLog, err = payload(nodeRun.AILog)
		if err != nil {
			return executionNodeRunModel{}, fmt.Errorf("node run AI log: %w", err)
		}
	}
	return executionNodeRunModel{
		ID:          nodeRun.ID,
		TenantID:    tenant.ID,
		ExecutionID: nodeRun.ExecutionID,
		NodeID:      nodeRun.NodeID,
		Attempt:     nodeRun.Attempt,
		RunIndex:    nodeRun.RunIndex,
		Sequence:    nodeRun.Sequence,
		Status:      string(nodeRun.Status),
		Input:       input,
		Output:      output,
		Error:       errorPayload,
		Response:    response,
		Console:     console,
		AILog:       aiLog,
		StartedAt:   nodeRun.StartedAt,
		FinishedAt:  nodeRun.FinishedAt,
	}, nil
}

func validateExecution(record execution.Record) error {
	if record.WorkflowID == "" || record.WorkflowVersionID == "" {
		return fmt.Errorf("execution workflow and workflow version are required")
	}
	if record.Status == "" || record.Trigger == "" {
		return fmt.Errorf("execution status and trigger are required")
	}
	return nil
}

func validateNodeRun(nodeRun execution.NodeRun) error {
	if nodeRun.ExecutionID == "" || nodeRun.NodeID == "" {
		return fmt.Errorf("node run execution and node are required")
	}
	if nodeRun.Attempt < 1 || nodeRun.Sequence < 1 {
		return fmt.Errorf("node run attempt and sequence must be positive")
	}
	if nodeRun.Status == "" {
		return fmt.Errorf("node run status is required")
	}
	return nil
}

// payload normalizes a durable JSON column and strips credential material on
// the way in. Redacting here rather than at each call site means every write
// path — manual queue, create, runtime update, node-run trace — is covered by
// construction, so a new caller cannot forget it.
// payload validates and redacts a value on its way into durable storage.
//
// This is where credentials the runtime resolved actually appear — a node's
// input holds the header the HTTP node was handed, a node's output holds what
// came back — so redaction belongs here and the guarantee that a credential is
// never readable in a stored record depends on it.
func payload(value json.RawMessage) ([]byte, error) {
	encoded, err := triggerPayload(value)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), execution.Redact(encoded)...), nil
}

// payloadOnce is payload for a text the engine may have redacted, and so
// checked, as it wrote it.
func payloadOnce(value json.RawMessage, already execution.Redacted) ([]byte, error) {
	if already.Is(value) {
		return value, nil
	}
	return payload(value)
}

// triggerPayload validates a trigger input on its way into durable storage.
//
// The value is stored exactly as it arrived, headers included. A trigger input
// is the caller's own data and the stored record IS the input the run executes
// on — the runner rehydrates it with inputItem(record.Input) — so redacting on
// write does not protect storage, it changes what the tenant's workflow sees:
// an imported workflow checking its own `headers['x-api-key']`, or reading a
// cookie, then takes the rejection branch on every call (BUG-cq4yk3, ruled).
//
// Protection lives at the read surfaces instead. Every path that serves a
// record back — the API boundary and the live feed — passes it through
// execution.Redact, which normalises header names and redacts credential keys,
// and the node-run trace goes through payload(), which redacts whole values.
// What storage holds is what the workflow runs on; what a reader, a dump or a
// support export is served is redacted by those surfaces. A database dump does
// carry the caller's headers now, which is why the operator note about
// protecting backups exists beside this.
func triggerPayload(value json.RawMessage) (json.RawMessage, error) {
	if len(value) == 0 {
		return json.RawMessage("null"), nil
	}
	if !json.Valid(value) {
		return nil, fmt.Errorf("must be valid JSON")
	}
	return value, nil
}

// ChildExecution is a sub-workflow call, as durable storage needs it.
type ChildExecution struct {
	WorkflowID        string
	ParentExecutionID string
	// TriggerNodeID names the sub-workflow trigger the child starts from, so a
	// child carrying a webhook beside its sub-workflow trigger does not also
	// run the webhook.
	TriggerNodeID string
	Input         json.RawMessage
	// SelectTrigger picks the trigger node from the document, once storage has
	// resolved which version the child is pinned to.
	//
	// A function rather than a node type, so this package stays free of node
	// knowledge — the same seam WebhookExtractor uses, and for the same reason.
	SelectTrigger func(workflow.Document) string
	// LatestRevision runs the workflow's latest revision whether or not it is
	// active, instead of its active one. An error workflow's: n8n runs a
	// workflow that starts from an Error Trigger without it being published,
	// while a called sub-workflow has to be active.
	LatestRevision bool
	// LeaseOwner and LeaseUntil are the caller's own. A child is created
	// already claimed rather than queued: it runs inline in the parent's
	// goroutine, so a worker picking it up would run it a second time.
	LeaseOwner string
	LeaseUntil time.Time
	// Test carries the parent's test mark onto the child, recorded on the
	// child's plan so its own page and API read it too.
	Test bool
	// FromStaging is recorded there too: the call came from a run on staging.
	FromStaging bool
	// Queued leaves the run to whichever worker claims it instead of the
	// caller. It is then a run of its own, with no parent: it takes one of the
	// tenant's slots, may wait, and outlives its caller. Who asked for it is
	// kept as its actor. ParentWorkflowID names the caller's workflow there.
	Queued           bool
	ParentWorkflowID string
	// ExecutionID is the new run's ID, for a caller that has to know it before
	// it is stored. Empty mints one. A queued run whose ID is stored already is
	// that run, and nothing new is started.
	ExecutionID string
}

// StartChild creates an execution that is already running and already claimed.
//
// Deliberately not QueueTriggered plus an update. A queued record is visible to
// ClaimNext the instant it commits, so a worker could claim the child between
// the two statements and run it in parallel with the parent's own inline run —
// the same workflow, twice, from one call.
//
// It returns the document as well, so the caller does not need a second read
// that could see a different version than the one the record is pinned to.
func (store *GORMExecutionStore) StartChild(ctx context.Context, tenant TenantScope, call ChildExecution) (execution.Record, workflow.Document, error) {
	if err := tenant.validate(); err != nil {
		return execution.Record{}, workflow.Document{}, err
	}
	if call.WorkflowID == "" || call.ParentExecutionID == "" || call.LeaseOwner == "" && !call.Queued {
		return execution.Record{}, workflow.Document{}, fmt.Errorf("a sub-workflow call needs a workflow, a parent execution and a lease owner")
	}
	inputPayload, err := triggerPayload(call.Input)
	if err != nil {
		return execution.Record{}, workflow.Document{}, fmt.Errorf("sub-workflow input: %w", err)
	}
	executionID, err := workflow.NewID("exec")
	if err != nil {
		return execution.Record{}, workflow.Document{}, err
	}
	leaseUntil := call.LeaseUntil.UTC()

	model := executionModel{
		ID: executionID, TenantID: tenant.ID, WorkflowID: call.WorkflowID,
		Status: string(execution.StatusRunning), Trigger: string(execution.TriggerSubworkflow),
		TriggerNodeID: call.TriggerNodeID, ParentExecutionID: call.ParentExecutionID,
		Input: inputPayload, Output: []byte("null"), Error: []byte("null"),
		StartedAt: time.Now().UTC(), LeaseOwner: call.LeaseOwner, LeaseExpiresAt: &leaseUntil,
	}
	if call.ExecutionID != "" {
		model.ID = call.ExecutionID
	}
	if call.Queued {
		model.Status, model.ParentExecutionID, model.LeaseOwner, model.LeaseExpiresAt = string(execution.StatusQueued), "", "", nil
		model.ActorKind, model.ActorID = ActorKindWorkflow, call.ParentExecutionID
	}
	var document workflow.Document
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// An error workflow runs its latest revision whether or not it is
		// active (BUG-p334yw); every other call runs the active one.
		var version workflow.Version
		var err error
		if call.LatestRevision {
			version, err = latestCallableVersion(tx, tenant, call.WorkflowID)
		} else {
			version, err = activeCallableVersion(tx, tenant, call.WorkflowID)
		}
		if err != nil {
			return err
		}
		document = version.Document
		model.WorkflowVersionID = version.ID
		if call.SelectTrigger != nil {
			model.TriggerNodeID = call.SelectTrigger(document)
		}
		if call.Queued {
			// The name the caller has now; a workflow deleted since has none.
			if err := tx.Model(&workflowModel{}).Where("tenant_id = ? AND id = ?", tenant.ID, call.ParentWorkflowID).
				Limit(1).Pluck("name", &model.ActorLabel).Error; err != nil {
				return fmt.Errorf("read the calling workflow: %w", err)
			}
		}
		if err := tx.Create(&model).Error; err != nil {
			return err
		}
		if !call.Test && !call.FromStaging {
			return nil
		}
		return tx.Create(&executionPlanModel{ExecutionID: model.ID, TenantID: tenant.ID, Test: call.Test, FromStaging: call.FromStaging}).Error
	})
	if call.Queued && errors.Is(err, gorm.ErrDuplicatedKey) {
		return executionFromModel(model), document, nil
	}
	if call.ExecutionID != "" && errors.Is(err, gorm.ErrDuplicatedKey) {
		// Begun by the caller before, whose connection was gone when the answer came. It
		// has to be the caller's still: with its lease over it can be a worker's.
		held, heldErr := store.ExtendLease(ctx, tenant, model.ID, call.LeaseOwner, leaseUntil)
		if err = heldErr; err == nil && !held {
			err = fmt.Errorf("sub-workflow run %s went to another worker while the database was away", model.ID)
		}
		if err == nil {
			document, err = store.begunWith(ctx, tenant, &model, document)
		}
	}
	if err != nil {
		return execution.Record{}, workflow.Document{}, err
	}
	if call.Queued {
		store.wakes.executionQueued(store.db, tenant.ID, model.ID)
	}
	record := executionFromModel(model)
	record.Test, record.FromStaging = call.Test, call.FromStaging
	return record, document, nil
}

// begunWith is the document a called run was stored with, where it is not the one at hand:
// the workflow may have been published anew since.
func (store *GORMExecutionStore) begunWith(ctx context.Context, tenant TenantScope, model *executionModel, document workflow.Document) (workflow.Document, error) {
	var begun executionModel
	if err := store.db.WithContext(ctx).Select("workflow_version_id", "trigger_node_id").
		Where("tenant_id = ? AND id = ?", tenant.ID, model.ID).Take(&begun).Error; err != nil {
		return document, mapNotFound(err, "execution")
	}
	if begun.WorkflowVersionID == model.WorkflowVersionID {
		return document, nil
	}
	model.WorkflowVersionID, model.TriggerNodeID = begun.WorkflowVersionID, begun.TriggerNodeID
	return store.RanDocument(ctx, tenant, executionFromModel(*model))
}

// ActiveDocument reads the document a sub-workflow call to the workflow would
// run, without starting one: the same lookup StartChild makes, so a caller is
// described the revision it would reach and refused the target it would be
// refused.
func (store *GORMExecutionStore) ActiveDocument(ctx context.Context, tenant TenantScope, workflowID string) (workflow.Document, error) {
	if err := tenant.validate(); err != nil {
		return workflow.Document{}, err
	}
	if workflowID == "" {
		return workflow.Document{}, fmt.Errorf("a sub-workflow call needs a workflow")
	}
	version, err := activeCallableVersion(store.db.WithContext(ctx), tenant, workflowID)
	if err != nil {
		return workflow.Document{}, err
	}
	return version.Document, nil
}

// activeCallableVersion loads the revision a sub-workflow call to the workflow
// runs: its active one, and only while it is active.
func activeCallableVersion(tx *gorm.DB, tenant TenantScope, workflowID string) (workflow.Version, error) {
	// The tenant clause is the isolation boundary: a workflow ID from
	// another tenant simply does not exist here, so a call naming one is
	// refused as "not found" rather than reaching across.
	var parent workflowModel
	if err := ofProduction(tx).Where("tenant_id = ? AND id = ? AND active = ?", tenant.ID, workflowID, true).First(&parent).Error; err != nil {
		return workflow.Version{}, mapNotFound(err, "active workflow")
	}
	if parent.ActiveVersionID == nil {
		return workflow.Version{}, fmt.Errorf("%w: workflow has no active revision", ErrNotFound)
	}
	var versionModel workflowVersionModel
	if err := tx.Where("tenant_id = ? AND workflow_id = ? AND id = ?", tenant.ID, workflowID, *parent.ActiveVersionID).
		First(&versionModel).Error; err != nil {
		return workflow.Version{}, mapNotFound(err, "workflow version")
	}
	return versionFromModel(versionModel)
}

// latestCallableVersion loads a workflow's latest revision, active or not:
// what an error workflow runs. The tenant clause is the isolation boundary, as
// in activeCallableVersion.
func latestCallableVersion(tx *gorm.DB, tenant TenantScope, workflowID string) (workflow.Version, error) {
	var parent workflowModel
	if err := ofProduction(tx).Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).First(&parent).Error; err != nil {
		return workflow.Version{}, mapNotFound(err, "workflow")
	}
	var versionModel workflowVersionModel
	if err := tx.Where("tenant_id = ? AND workflow_id = ? AND revision = ?", tenant.ID, workflowID, parent.LatestRevision).
		First(&versionModel).Error; err != nil {
		return workflow.Version{}, mapNotFound(err, "workflow version")
	}
	return versionFromModel(versionModel)
}

// AnnotateFailure merges fields into a failed execution's error object.
//
// For what happened because the run failed, after it was already terminal: the
// error workflow it started, or why that could not start. The error object is
// where the execution page and the API already show a failure's details, so a
// note there needs no column of its own. Only a failed execution is touched,
// and a key the run's own error already carries is kept, so a note can never
// overwrite the failure it is about.
func (store *GORMExecutionStore) AnnotateFailure(ctx context.Context, tenant TenantScope, executionID string, fields map[string]any) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model executionModel
		if err := tx.Where("tenant_id = ? AND id = ? AND status = ?", tenant.ID, executionID, string(execution.StatusFailed)).
			First(&model).Error; err != nil {
			return mapNotFound(err, "failed execution")
		}
		current := map[string]any{}
		if len(model.Error) > 0 && string(model.Error) != "null" {
			if err := json.Unmarshal(model.Error, &current); err != nil {
				return fmt.Errorf("execution error is not an object: %w", err)
			}
		}
		for key, value := range fields {
			if _, taken := current[key]; !taken {
				current[key] = value
			}
		}
		encoded, err := json.Marshal(current)
		if err != nil {
			return fmt.Errorf("encode execution error: %w", err)
		}
		return tx.Model(&executionModel{}).
			Where("tenant_id = ? AND id = ? AND status = ?", tenant.ID, executionID, string(execution.StatusFailed)).
			Update("error", encoded).Error
	})
}

// Ancestry returns an execution's chain of parents, nearest first.
//
// Bounded, because the data is a linked list and a corrupted row could make it
// a ring. The bound is generous relative to the call-depth limit the engine
// enforces, so a legitimate chain is never truncated.
func (store *GORMExecutionStore) Ancestry(ctx context.Context, tenant TenantScope, executionID string) ([]execution.Record, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	chain := make([]execution.Record, 0, 4)
	current := executionID
	for depth := 0; depth < maximumAncestryDepth && current != ""; depth++ {
		var model executionModel
		if err := store.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant.ID, current).First(&model).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return chain, nil
			}
			return nil, fmt.Errorf("read execution ancestry: %w", err)
		}
		if model.ParentExecutionID == "" {
			return chain, nil
		}
		var parent executionModel
		if err := store.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant.ID, model.ParentExecutionID).First(&parent).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return chain, nil
			}
			return nil, fmt.Errorf("read execution ancestry: %w", err)
		}
		chain = append(chain, executionFromModel(parent))
		current = parent.ID
	}
	return chain, nil
}

// maximumAncestryDepth bounds the walk above.
const maximumAncestryDepth = 64

func executionFromModel(model executionModel) execution.Record {
	return execution.Record{
		ID:                      model.ID,
		TenantID:                model.TenantID,
		WorkflowID:              model.WorkflowID,
		WorkflowVersionID:       model.WorkflowVersionID,
		Status:                  execution.Status(model.Status),
		Trigger:                 execution.Trigger(model.Trigger),
		TriggerNodeID:           model.TriggerNodeID,
		ParentExecutionID:       model.ParentExecutionID,
		RetryOf:                 model.RetryOf,
		Input:                   ownBytes(model.Input),
		InputLeftOut:            model.InputLeftOut,
		Output:                  ownBytes(model.Output),
		Error:                   ownBytes(model.Error),
		StartedAt:               model.StartedAt,
		FinishedAt:              model.FinishedAt,
		CancellationRequestedAt: model.CancellationRequestedAt,
		LeaseOwner:              model.LeaseOwner,
		ActorKind:               model.ActorKind,
		ActorLabel:              model.ActorLabel,
		ActorKeyID:              model.ActorKeyID,
		ActorID:                 model.ActorID,
	}
}

func nodeRunFromModel(model executionNodeRunModel) execution.NodeRun {
	return execution.NodeRun{
		ID:          model.ID,
		TenantID:    model.TenantID,
		ExecutionID: model.ExecutionID,
		NodeID:      model.NodeID,
		Attempt:     model.Attempt,
		RunIndex:    model.RunIndex,
		Sequence:    model.Sequence,
		Status:      execution.Status(model.Status),
		Input:       ownBytes(model.Input),
		Output:      ownBytes(model.Output),
		Error:       ownBytes(model.Error),
		Response:    ownBytes(model.Response),
		Console:     ownBytes(model.Console),
		AILog:       ownBytes(model.AILog),
		StartedAt:   model.StartedAt,
		FinishedAt:  model.FinishedAt,
	}
}

// ownBytes is a column's text for whoever reads the row, or nil when it is
// empty. A row is read into a model made for it, so its text is not copied: a
// run's data may be a good part of what the server has.
func ownBytes(text []byte) json.RawMessage {
	if len(text) == 0 {
		return nil
	}
	return text
}

// nextClaimCandidate locks and returns the row ClaimNext should take next:
// the older, by started_at then id, of a queued run and a run whose lease has
// run out. The queued run is the preferred tenant's when fair is set; when
// that tenant has none to give and no lease has run out either, it is the
// oldest queued run of any tenant, so a claim never comes back empty while
// work is waiting. That is the order the single claim query used to give.
//
// Each half is its own query, so each reads its own index: a queued run the
// partial idx_executions_queued_tenant (or idx_executions_status_started for
// any tenant), an expired lease the runs in progress. One query with an OR
// across both halves made PostgreSQL read every execution the tenant ever had,
// finished ones included, and sort them — a claim that cost more the longer
// the install ran.
//
// Only the row taken is locked. The oldest expired lease is first read
// without a lock, and a queued run is looked for only before it; a second
// locked row would sit out every other claimer until this transaction ends,
// and could leave one of them empty-handed with work waiting.
func nextClaimCandidate(tx *gorm.DB, preferred string, fair bool, excluded []string, now time.Time, lastAttempts bool, of ClaimOf) (executionModel, bool, error) {
	notQueued := of.notQueued(excluded)
	first := func(query *gorm.DB) (executionModel, bool, error) { return firstCandidate(of.scope(query)) }
	head, haveHead, err := first(claimExpiredQuery(tx, excluded, now, false, lastAttempts))
	if err != nil {
		return executionModel{}, false, err
	}
	beforeHead := func(query *gorm.DB) *gorm.DB {
		if !haveHead {
			return query
		}
		return query.Where("(started_at < ? OR (started_at = ? AND id < ?))", head.StartedAt, head.StartedAt, head.ID)
	}
	// A queued run older than every expired lease: the preferred tenant's
	// when fair claiming picked one, any tenant's otherwise.
	tenant := ""
	if fair {
		tenant = preferred
	}
	if queued, ok, err := first(beforeHead(claimQueuedQuery(tx, tenant, notQueued))); err != nil || ok {
		if ok && fair && of.Sooner != nil {
			if sooner, goes, err := soonerThan(queued, tx, notQueued, of, beforeHead); err != nil || goes {
				return sooner, goes, err
			}
		}
		return queued, ok, err
	}
	// An expired lease, locked now. It need not be the row read above:
	// another claim may hold that one.
	if haveHead {
		if expired, ok, err := first(claimExpiredQuery(tx, excluded, now, true, lastAttempts)); err != nil || ok {
			return expired, ok, err
		}
	}
	// Nothing older is free, so any queued run: the preferred tenant's newer
	// ones when an expired lease stood before them, then any tenant's.
	if fair && haveHead {
		if queued, ok, err := first(claimQueuedQuery(tx, preferred, notQueued)); err != nil || ok {
			return queued, ok, err
		}
	}
	return first(claimQueuedQuery(tx, "", notQueued))
}

// firstCandidate is the first run that query finds, without much of its input.
func firstCandidate(query *gorm.DB) (executionModel, bool, error) {
	var row candidateRow
	err := withoutMuchInput(query).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return executionModel{}, false, nil
	}
	if err != nil {
		return executionModel{}, false, fmt.Errorf("find an execution to claim: %w", err)
	}
	row.Execution.InputLeftOut = row.InputLeftOut
	return row.Execution, true, nil
}

// claimedInput is how much input is read with the run that a worker claims. A worker
// looks at several runs until it has one, all workers do at once, and none of them has
// asked for memory by then.
const claimedInput = 256 << 10

type candidateRow struct {
	Execution    executionModel `gorm:"embedded"`
	InputLeftOut int64
}

// withoutMuchInput leaves out an input with more than that, and says how much it is
// (see execution.Record.InputLeftOut).
func withoutMuchInput(query *gorm.DB) *gorm.DB {
	query = query.Model(&executionModel{})
	if err := query.Statement.Parse(&executionModel{}); err != nil {
		_ = query.AddError(err)
		return query
	}
	columns := make([]string, 0, len(query.Statement.Schema.DBNames)+1)
	for _, column := range query.Statement.Schema.DBNames {
		if column != "input" {
			columns = append(columns, query.Statement.Quote(column))
		}
	}
	return query.Select(strings.Join(columns, ", ")+", CASE WHEN LENGTH(input) <= ? THEN input END AS input, CASE WHEN LENGTH(input) <= ? THEN 0 ELSE LENGTH(input) END AS input_left_out",
		claimedInput, claimedInput)
}

// lightRun is the condition of a run with little data to begin with. Its values are
// how many bytes that is, for its input and for what it goes on with after a wait.
func lightRun(db *gorm.DB) string {
	quote := func(table string) string { return db.Statement.Quote(db.NamingStrategy.TableName(table)) }
	return fmt.Sprintf(`LENGTH(input) <= ? AND NOT EXISTS (SELECT 1 FROM %[2]s AS wait
WHERE wait.tenant_id = %[1]s.tenant_id AND wait.execution_id = %[1]s.id AND wait.consumed_at IS NOT NULL
AND LENGTH(wait.checkpoint) + COALESCE(LENGTH(wait.resume_output), 0) > ?)`, quote("executions"), quote("execution_waits"))
}

// claimWorkWaiting reports whether there is anything a claim could take: a
// queued run, or one in progress whose lease has run out. It locks nothing and
// decides nothing; it is asked before a claim opens its transaction, which
// otherwise costs six statements to learn that there is no work.
func claimWorkWaiting(db *gorm.DB, now time.Time) (bool, error) {
	var waiting bool
	if err := claimWorkWaitingQuery(db, now).Scan(&waiting).Error; err != nil {
		return false, fmt.Errorf("look for an execution to claim: %w", err)
	}
	return waiting, nil
}

// claimWorkWaitingQuery reads the first entry of idx_executions_status_started.
// Asked as a plain EXISTS, PostgreSQL may scan the table instead, trusting
// statistics from a moment when the queue was long.
func claimWorkWaitingQuery(db *gorm.DB, now time.Time) *gorm.DB {
	executions := db.Statement.Quote(db.NamingStrategy.TableName("executions"))
	return db.Raw(fmt.Sprintf(`SELECT (SELECT started_at FROM %[1]s WHERE status = %[2]s ORDER BY started_at LIMIT 1) IS NOT NULL
OR EXISTS (SELECT 1 FROM %[1]s WHERE %[3]s)`,
		executions, statusLiteral(execution.StatusQueued), expiredLease(db)), leaseArguments(now)...)
}

// claimOrdered is the base of both halves of the claim: the excluded tenants
// left out, oldest first, and with lock set the row locked FOR UPDATE SKIP
// LOCKED.
func claimOrdered(tx *gorm.DB, excluded []string, lock bool) *gorm.DB {
	query := tx
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE", Options: clause.LockingOptionsSkipLocked})
	}
	if len(excluded) > 0 {
		query = query.Where("tenant_id NOT IN ?", excluded)
	}
	return query.Order("started_at ASC, id ASC")
}

// claimQueuedQuery selects the oldest queued run, of tenantID when it is set
// and of any tenant otherwise, locked. The status is a literal so the planner
// can match the partial idx_executions_queued_tenant.
func claimQueuedQuery(tx *gorm.DB, tenantID string, excluded []string) *gorm.DB {
	query := claimOrdered(tx, excluded, true).Where("status = " + statusLiteral(execution.StatusQueued))
	if tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	return query
}

// claimExpiredQuery selects the oldest run in progress whose lease has run
// out (a worker died holding it), locked when lock is set. Without lastAttempts
// it leaves out those with one attempt left.
func claimExpiredQuery(tx *gorm.DB, excluded []string, now time.Time, lock, lastAttempts bool) *gorm.DB {
	query := claimOrdered(tx, excluded, lock).Where(expiredLease(tx), leaseArguments(now)...)
	if !lastAttempts {
		query = query.Where("NOT (" + oneAttemptLeft + ")")
	}
	return query
}

// oneAttemptLeft is a run that was cut off as often as it may be without being
// given up, and that waits for a worker.
var oneAttemptLeft = fmt.Sprintf("status = %s AND reclaim_count = %d", statusLiteral(execution.StatusRunning), MaxExecutionReclaims-1)

// expiredLease is the condition of a run in progress that may be taken over;
// leaseArguments are its values. A run with one attempt left is passed over
// while another one makes its last.
//
// That is asked last, for rows that passed everything else, so a claim with no
// crashed run to look at does no more than before.
func expiredLease(db *gorm.DB) string {
	return fmt.Sprintf(`status IN (%s, %s) AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?
AND (NOT (%s) OR NOT EXISTS (%s))`,
		statusLiteral(execution.StatusRunning), statusLiteral(execution.StatusCancelling), oneAttemptLeft, lastAttemptUnderWay(db))
}

func leaseArguments(now time.Time) []any {
	return []any{now, now, now.Add(-lastAttemptHold)}
}

// lastAttemptUnderWay selects the runs that make their last attempt and began
// it recently. Its values are the time and the time lastAttemptHold ago. A
// worker that died with one counts until the lease it held has run out.
func lastAttemptUnderWay(db *gorm.DB) string {
	return fmt.Sprintf(`SELECT 1 FROM %s AS attempt
WHERE attempt.status = %s AND attempt.lease_expires_at > ? AND attempt.reclaim_count = %d AND attempt.reclaimed_at > ?`,
		db.Statement.Quote(db.NamingStrategy.TableName("executions")), statusLiteral(execution.StatusRunning), MaxExecutionReclaims)
}

// mayTryOnceMore asks again whether no other run makes its last attempt, for a
// claim that is about to begin one. The claim's own query cannot settle that:
// on PostgreSQL several claims read at once, each locks a row of its own, and
// none sees what the others are about to write. So the first takes a lock until
// its transaction ends, and the question is a new statement after it, which
// sees what the holder before it committed (as in lockTenantQuota). A claim that
// does not get the lock leaves the run for later.
func mayTryOnceMore(tx *gorm.DB, now time.Time) (bool, error) {
	if taken, err := lockTenantQuota(tx, lockLastAttempt, "", false); err != nil || !taken {
		return false, err
	}
	var underWay bool
	if err := tx.Raw("SELECT EXISTS ("+lastAttemptUnderWay(tx)+")", now, now.Add(-lastAttemptHold)).Scan(&underWay).Error; err != nil {
		return false, fmt.Errorf("look for another run's last attempt: %w", err)
	}
	return !underWay, nil
}

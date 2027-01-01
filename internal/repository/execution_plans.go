package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ManualRun describes one manual run to queue.
//
// The zero value beside a workflow ID is the run KilasFlow has always had: the
// latest revision, from every trigger, whole. Each other field narrows it.
type ManualRun struct {
	WorkflowID string
	// VersionID names the revision to run. Empty runs the latest one.
	VersionID string
	// TriggerNodeID names the trigger to start from. Empty runs every one.
	TriggerNodeID string
	Input         json.RawMessage
	// DestinationNodeID makes the run partial: only this node and what it
	// needs run, and a node whose output from the workflow's last manual run
	// still holds is not run again. The editor's "Execute step".
	DestinationNodeID string
	// Exclusive stops the partial run before the destination: "execute
	// previous nodes".
	Exclusive bool
	// Draft is a document to run instead of a saved revision: the editor's
	// unsaved canvas. No revision is created, and the draft lives only as long
	// as the execution it was queued for. The caller has already held it to
	// everything a save would be held to; this layer compiles it under the
	// tenant's catalogue like any revision.
	Draft *workflow.Document
	// Test marks the run as a trial: every pack request it makes carries
	// X-KilasFlow-Execution-Test: true and expressions read $execution.test,
	// so a host API can answer without touching live data.
	Test bool
	// FromStaging marks the run as one that a run on staging started.
	FromStaging bool

	// retryOf is the plan of the execution being retried, whose choice of an
	// earlier run to build on the retry keeps rather than resolving again.
	retryOf *executionPlanModel
	// executionID is RetryOptions.ExecutionID.
	executionID string
	// retryOfExecution is the execution this run retries, recorded on the new
	// execution as RetryOf. Empty for every run that is not a retry.
	retryOfExecution string
}

// executionPlanModel is how one manual run departs from "run the revision
// whole" (migration 000036): a destination node, the earlier run it may reuse
// outputs from, and the unsaved draft it runs instead of its revision.
//
// It is a table of its own rather than columns on executions because the
// draft is a whole workflow document, and every history listing reads the
// execution row. Most executions have no row here.
//
// Like workflow_tags it is not in Models(): the drift test compares Models()
// with the migration baseline, and this table is created by a later migration.
// There is no foreign key; the two paths that delete executions (retention and
// the tenant purge) delete these rows with them.
type executionPlanModel struct {
	ExecutionID       string `gorm:"primaryKey;size:64"`
	TenantID          string `gorm:"not null;size:64"`
	DestinationNodeID string `gorm:"not null;size:64;default:''"`
	DestinationMode   string `gorm:"not null;size:16;default:''"`
	ReuseExecutionID  string `gorm:"not null;size:64;default:''"`
	// DraftDefinition is the canonical JSON of the draft the run executes.
	// NULL for a run of a saved revision.
	DraftDefinition []byte
	// Test is the caller's mark that the run is a trial (FEAT-mh4e8g).
	Test bool `gorm:"not null;default:false"`
	// FromStaging marks a run that a run on staging started (000074).
	FromStaging bool `gorm:"not null;default:false"`
}

func (executionPlanModel) TableName(namer schema.Namer) string {
	return namer.TableName("execution_plans")
}

// describe copies the plan's public half onto the execution record. A nil
// plan is the ordinary run and leaves the record as it is.
func (plan *executionPlanModel) describe(record *execution.Record) {
	if plan == nil {
		return
	}
	record.DestinationNodeID = plan.DestinationNodeID
	record.DestinationMode = plan.DestinationMode
	record.ReusedExecutionID = plan.ReuseExecutionID
	record.Draft = len(plan.DraftDefinition) > 0
	record.Test = plan.Test
	record.FromStaging = plan.FromStaging
}

// draftDocument decodes the draft the plan carries, or returns nil when the
// run is of a saved revision.
func (plan *executionPlanModel) draftDocument() (*workflow.Document, error) {
	if plan == nil || len(plan.DraftDefinition) == 0 {
		return nil, nil
	}
	var draft workflow.Document
	if err := json.Unmarshal(plan.DraftDefinition, &draft); err != nil {
		return nil, fmt.Errorf("decode the draft execution %q runs: %w", plan.ExecutionID, err)
	}
	// One stored before 0.2.0 says nothing of its results.
	workflow.KeepOldResults(&draft)
	return &draft, nil
}

// findExecutionPlan reads one execution's plan, or nil when it has none. The
// tenant clause is the isolation boundary, as everywhere in this package.
func findExecutionPlan(tx *gorm.DB, tenantID, executionID string) (*executionPlanModel, error) {
	var plans []executionPlanModel
	if err := tx.Where("tenant_id = ? AND execution_id = ?", tenantID, executionID).Limit(1).Find(&plans).Error; err != nil {
		return nil, fmt.Errorf("read execution plan: %w", err)
	}
	if len(plans) == 0 {
		return nil, nil
	}
	return &plans[0], nil
}

// newExecutionPlan builds the plan row for a manual run being queued, inside
// the queueing transaction, or returns nil for a run that needs none.
//
// The destination is checked here, against the graph the run will execute,
// for the reason manualStartProblem checks the trigger: a refusal the caller
// can read beats a run a worker discovers it cannot do.
//
// The run to build on is previous (runToBuildOn), chosen now and recorded: which
// outputs of it still hold is the engine's question when the run starts, but
// which run was meant is decided while the caller is looking at it.
func newExecutionPlan(tx *gorm.DB, tenant TenantScope, executionID string, ir workflow.IR, document workflow.Document, run ManualRun, previous *executionModel) (*executionPlanModel, error) {
	if run.DestinationNodeID == "" && run.Draft == nil && !run.Test && !run.FromStaging {
		return nil, nil
	}
	plan := &executionPlanModel{ExecutionID: executionID, TenantID: tenant.ID, Test: run.Test, FromStaging: run.FromStaging}
	if run.Draft != nil {
		if err := nodeIDProblems(tx, onlyRun(document, ir), nil); err != nil {
			return nil, err
		}
		workflow.SayNewResults(&document)
		definition, err := json.Marshal(document)
		if err != nil {
			return nil, fmt.Errorf("marshal draft workflow document: %w", err)
		}
		plan.DraftDefinition = definition
	}
	if run.DestinationNodeID == "" {
		return plan, nil
	}
	if err := manualDestinationProblem(ir, run.DestinationNodeID, run.Exclusive); err != nil {
		return nil, err
	}
	plan.DestinationNodeID = run.DestinationNodeID
	plan.DestinationMode = execution.DestinationInclusive
	if run.Exclusive {
		plan.DestinationMode = execution.DestinationExclusive
	}
	if run.retryOf != nil {
		plan.ReuseExecutionID = run.retryOf.ReuseExecutionID
		return plan, nil
	}
	if previous != nil {
		plan.ReuseExecutionID = previous.ID
	}
	return plan, nil
}

// runToBuildOn is the workflow's most recent finished manual run in this tenant,
// or nil when it has none.
func runToBuildOn(tx *gorm.DB, tenant TenantScope, workflowID string) (*executionModel, error) {
	var previous []executionModel
	if err := tx.Select("id", "trigger_node_id", "input").
		Where("tenant_id = ? AND workflow_id = ? AND trigger = ? AND status IN ?", tenant.ID, workflowID,
			string(execution.TriggerManual),
			[]string{string(execution.StatusSucceeded), string(execution.StatusFailed), string(execution.StatusCancelled)}).
		Order("started_at DESC, id DESC").Limit(1).Find(&previous).Error; err != nil {
		return nil, fmt.Errorf("find the run to build on: %w", err)
	}
	if len(previous) == 0 {
		return nil, nil
	}
	return &previous[0], nil
}

// stepStart is where a run of one step that names no input starts, and with
// what: as the run it builds on did. Its caller asks for the step, not for a new
// start.
//
// The trigger is the earlier run's when the caller names none. Starting from
// every trigger instead would find nothing of that run to reuse. A trigger that
// is gone, cannot start a run any more or does not lead to the step is not
// taken over, and every trigger the step needs starts it, as in any run.
//
// The input comes with the trigger, for the one that has to run again: it was
// edited since, or its stored output is not what it emitted (a header with a
// token in it is stored redacted). Without its input it would answer with an
// empty item, and the step would run on that. An input no trigger can start with
// failed that run, and would fail every step run after it.
func stepStart(ir workflow.IR, previous *executionModel, run ManualRun, input json.RawMessage) (string, json.RawMessage) {
	if previous == nil {
		return run.TriggerNodeID, input
	}
	start := run.TriggerNodeID
	if start == "" && previous.TriggerNodeID != "" && manualStartProblem(ir, previous.TriggerNodeID) == nil {
		if _, leads := ir.ReachFrom(previous.TriggerNodeID)[run.DestinationNodeID]; leads {
			start = previous.TriggerNodeID
		}
	}
	if start != previous.TriggerNodeID || !startsRun(previous.Input) {
		return start, input
	}
	return start, json.RawMessage(previous.Input)
}

// startsRun reports an input a trigger emits something of: an object with a field.
func startsRun(input json.RawMessage) bool {
	return !execution.NoInput(input) && bytes.HasPrefix(bytes.TrimSpace(input), []byte("{"))
}

// manualDestinationProblem refuses a partial run that names a node it cannot
// stop at: one the graph does not have, one that is switched off, a sticky
// note, or, for "execute previous nodes", a node nothing delivers items to.
func manualDestinationProblem(ir workflow.IR, destinationNodeID string, exclusive bool) error {
	invalid := func(message string) error {
		return &workflow.ValidationErrors{Issues: []workflow.ValidationError{{
			Code: workflow.ErrorInvalidTopology, Path: "/destinationNodeId",
			NodeID: destinationNodeID, Message: message,
		}}}
	}
	var destination *workflow.IRNode
	for index := range ir.Nodes {
		if ir.Nodes[index].ID == destinationNodeID {
			destination = &ir.Nodes[index]
			break
		}
	}
	switch {
	case destination == nil:
		return invalid(fmt.Sprintf("this workflow has no node %q to run up to", destinationNodeID))
	case destination.Disabled:
		return invalid(fmt.Sprintf("node %q is disabled, so a run cannot stop at it", destinationNodeID))
	case len(destination.Definition.Inputs) == 0 && len(destination.Definition.Outputs) == 0:
		return invalid(fmt.Sprintf("node %q is a note, not a step, so a run cannot stop at it", destinationNodeID))
	}
	if !exclusive {
		return nil
	}
	for _, edge := range ir.Edges {
		if edge.Target.NodeID == destinationNodeID && edge.Kind == workflow.ConnectionMain {
			return nil
		}
	}
	return invalid(fmt.Sprintf("node %q has no previous nodes to execute", destinationNodeID))
}

// RanDocument reads the document an execution ran.
//
// For almost every execution that is its revision's. A run of an unsaved
// draft ran a document no revision holds, kept beside the execution; reading
// the revision instead would show, check or re-run a graph that did not run.
func (store *GORMExecutionStore) RanDocument(ctx context.Context, tenant TenantScope, record execution.Record) (workflow.Document, error) {
	if err := tenant.validate(); err != nil {
		return workflow.Document{}, err
	}
	db := store.db.WithContext(ctx)
	plan, err := findExecutionPlan(db, tenant.ID, record.ID)
	if err != nil {
		return workflow.Document{}, err
	}
	if draft, err := plan.draftDocument(); err != nil {
		return workflow.Document{}, err
	} else if draft != nil {
		return *draft, nil
	}
	var version workflowVersionModel
	if err := db.Where("tenant_id = ? AND workflow_id = ? AND id = ?", tenant.ID, record.WorkflowID, record.WorkflowVersionID).
		First(&version).Error; err != nil {
		return workflow.Document{}, mapNotFound(err, "workflow version")
	}
	stored, err := versionFromModel(version)
	if err != nil {
		return workflow.Document{}, err
	}
	return stored.Document, nil
}

// onlyRun leaves out what the plan of a run has no step for, such as a note.
func onlyRun(document workflow.Document, ir workflow.IR) workflow.Document {
	steps := make(map[string]bool, len(ir.Nodes))
	for _, step := range ir.Nodes {
		steps[step.ID] = true
	}
	document.Nodes = slices.Clone(document.Nodes)
	for index := range document.Nodes {
		if !steps[document.Nodes[index].ID] {
			document.Nodes[index].ID = ""
		}
	}
	return document
}

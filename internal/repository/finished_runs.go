package repository

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// FinishedRun is a run that ended in the process that took its request. It is
// first stored now, or was stored while it ran if its record names a lease
// (StoreRunning).
type FinishedRun struct {
	Record   execution.Record
	NodeRuns []execution.NodeRun
	// CustomData is what the run saved about itself, as MergeCustomDataInto
	// left it.
	CustomData map[string]string
	// Keep stores the run. A run its workflow's settings do not keep is
	// metered and announced and leaves no row.
	Keep bool
	// DiscardAfter is when a stored run may be deleted, for one that is not to
	// be kept but left something a deletion has to take with it, such as a
	// file. Nil for every other run.
	DiscardAfter *time.Time
	// Nodes is how many node runs the usage ledger counts. NodeRuns may be
	// empty for a run that is not stored; its AI call logs are metered from
	// AILogs then.
	Nodes  int
	AILogs []json.RawMessage
	// Settled, if set, is told the status a run that was stored while it ran
	// ended with, once that is written: its own, or cancelled if somebody asked
	// for that first. It stays as it is when the run is another worker's by now.
	Settled *execution.Status
	// Withdrawn is a run whose sender was told that it was not taken, because
	// storing it failed, or seemed to: the answer can be lost after the row was
	// written. It has done nothing, so the row goes, unless another worker has
	// it by now, and nothing is counted or announced.
	Withdrawn bool
}

type workflowKey struct{ tenantID, workflowID string }

func (key workflowKey) compare(other workflowKey) int {
	return cmp.Or(cmp.Compare(key.tenantID, other.tenantID), cmp.Compare(key.workflowID, other.workflowID))
}

// WritesSideBySide reports whether two calls of RecordFinished get more done at
// the same time than one after the other. SQLite takes one write at a time.
func (store *GORMExecutionStore) WritesSideBySide() bool { return store.db.Name() == "postgres" }

// RecordFinished stores runs that already ended, in one transaction: their
// rows, their usage and their notifications, each as UpdateRuntime writes them
// for a queued run. All of them are written or none.
//
// A run that is already stored is passed over, usage included, so a write
// whose answer was lost can be sent again. So is one stored while it ran whose
// lease another worker has by now: the outcome is that worker's to write. A run
// that is not kept leaves nothing to recognise it by, and is then counted and
// announced twice.
func (store *GORMExecutionStore) RecordFinished(ctx context.Context, runs []FinishedRun) error {
	var executions []executionModel
	var nodeRuns []executionNodeRunModel
	var customData []executionCustomDataModel
	usage := newUsageBatch()
	runs, withdrawn := splitWithdrawn(runs)
	outcomes := make([]executionModel, 0, len(runs))
	left := map[workflowKey]json.RawMessage{}
	ids := make([]string, 0, len(runs))
	for _, run := range runs {
		if run.Keep && run.Record.LeaseOwner == "" {
			ids = append(ids, run.Record.ID)
		}
	}
	var settled, before map[string]string
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := withdraw(tx, withdrawn); err != nil {
			return err
		}
		stored := map[string]bool{}
		if len(ids) > 0 {
			var found []string
			if err := tx.Model(&executionModel{}).Where("id IN ?", ids).Pluck("id", &found).Error; err != nil {
				return fmt.Errorf("find stored runs: %w", err)
			}
			for _, id := range found {
				stored[id] = true
			}
		}
		models := make([]executionModel, len(runs))
		var running []executionModel
		var owners []string
		for index, run := range runs {
			var err error
			if models[index], err = finishedExecutionModel(run); err != nil {
				return err
			}
			if run.Record.LeaseOwner != "" {
				running, owners = append(running, models[index]), append(owners, run.Record.LeaseOwner)
			}
		}
		if len(running) > 0 {
			var err error
			if settled, err = settleRunning(tx, running, owners); err != nil {
				return fmt.Errorf("settle running executions: %w", err)
			}
			if before, err = settledBefore(tx, running, settled); err != nil {
				return fmt.Errorf("find settled executions: %w", err)
			}
		}
		for index, run := range runs {
			model := models[index]
			ran := run.Record.LeaseOwner != ""
			if stored[model.ID] && !ran {
				continue
			}
			if ran {
				status, held := settled[model.ID]
				if !held {
					continue
				}
				model.Status = status
			}
			outcomes = append(outcomes, model)
			if run.Record.StaticData != nil && execution.Status(model.Status) != execution.StatusCancelled {
				left[workflowKey{model.TenantID, model.WorkflowID}] = run.Record.StaticData
			}
			logs := run.AILogs
			for _, nodeRun := range run.NodeRuns {
				if len(nodeRun.AILog) > 0 {
					logs = append(logs, nodeRun.AILog)
				}
			}
			usage.add(model, int64(run.Nodes), logs)
			if !run.Keep {
				continue
			}
			if !ran {
				executions = append(executions, model)
			}
			customData = append(customData, customDataRows(model.TenantID, model.ID, run.CustomData)...)
			rows, err := finishedNodeRunModels(run)
			if err != nil {
				return err
			}
			nodeRuns = append(nodeRuns, rows...)
		}
		if len(executions) > 0 {
			if err := insertExecutions(tx, executions); err != nil {
				return fmt.Errorf("store finished runs: %w", err)
			}
		}
		if len(nodeRuns) > 0 {
			if err := insertNodeRuns(tx, nodeRuns); err != nil {
				return fmt.Errorf("store the node runs of finished runs: %w", err)
			}
		}
		if len(customData) > 0 {
			if err := tx.CreateInBatches(&customData, nodeRunInsertRows).Error; err != nil {
				return fmt.Errorf("store the custom data of finished runs: %w", err)
			}
		}
		if router := store.outboxRouter(); router != nil {
			now := time.Now()
			settings := map[string][]byte{}
			for _, model := range outcomes {
				document, read := settings[model.TenantID]
				if !read {
					var err error
					if document, err = outboundSettings(tx, model.TenantID); err != nil {
						return err
					}
					settings[model.TenantID] = document
				}
				if err := enqueueOutcome(tx, router, document, model, now); err != nil {
					return err
				}
			}
		}
		// In the order of their keys, so that two batches wait for each other in
		// one direction only.
		for _, key := range slices.SortedFunc(maps.Keys(left), workflowKey.compare) {
			if err := saveStaticData(tx, key.tenantID, key.workflowID, left[key]); err != nil {
				return err
			}
		}
		// Last, as in recordUsage: the row a tenant's runs add to is locked
		// until this commits.
		return usage.write(tx)
	})
	if err != nil {
		return err
	}
	for _, run := range runs {
		status, held := settled[run.Record.ID]
		if !held {
			status, held = before[run.Record.ID]
		}
		if held && run.Settled != nil {
			*run.Settled = execution.Status(status)
		}
	}
	return nil
}

// settledBefore finds the runs that an earlier call settled whose answer from
// the database was lost: ended, at the very time they are to end now. All of
// their rows were written then. Without it they would pass for another
// process's, and what follows a run's end would be left out.
func settledBefore(tx *gorm.DB, models []executionModel, settled map[string]string) (map[string]string, error) {
	ended := map[string]*time.Time{}
	ids := []string{}
	for _, model := range models {
		if _, held := settled[model.ID]; !held {
			ids = append(ids, model.ID)
			ended[model.ID] = model.FinishedAt
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var rows []executionModel
	if err := tx.Select("id", "status", "finished_at").Where("id IN ? AND lease_owner = '' AND finished_at IS NOT NULL", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	found := map[string]string{}
	for _, row := range rows {
		// PostgreSQL keeps microseconds.
		if at := ended[row.ID]; at != nil && row.FinishedAt.Sub(*at).Abs() <= time.Microsecond {
			found[row.ID] = row.Status
		}
	}
	return found, nil
}

func splitWithdrawn(runs []FinishedRun) (finished, withdrawn []FinishedRun) {
	if !slices.ContainsFunc(runs, func(run FinishedRun) bool { return run.Withdrawn }) {
		return runs, nil
	}
	for _, run := range runs {
		if run.Withdrawn {
			withdrawn = append(withdrawn, run)
		} else {
			finished = append(finished, run)
		}
	}
	return finished, withdrawn
}

func withdraw(tx *gorm.DB, runs []FinishedRun) error {
	for _, run := range runs {
		if run.Record.LeaseOwner == "" {
			return fmt.Errorf("run %s cannot be withdrawn: it names no lease", run.Record.ID)
		}
		if err := tx.Where("id = ? AND tenant_id = ? AND lease_owner = ? AND status IN ?", run.Record.ID, run.Record.TenantID, run.Record.LeaseOwner,
			[]string{string(execution.StatusRunning), string(execution.StatusCancelling)}).Delete(&executionModel{}).Error; err != nil {
			return fmt.Errorf("withdraw run %s: %w", run.Record.ID, err)
		}
	}
	return nil
}

func finishedExecutionModel(run FinishedRun) (executionModel, error) {
	record := run.Record
	switch record.Status {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
	default:
		return executionModel{}, fmt.Errorf("run %s has not ended: it is %s", record.ID, record.Status)
	}
	if record.ID == "" || record.TenantID == "" || record.WorkflowID == "" || record.WorkflowVersionID == "" || record.FinishedAt == nil {
		return executionModel{}, fmt.Errorf("a finished run needs an ID, a tenant, a workflow, a version and an end")
	}
	input, err := triggerPayload(record.Input)
	if err != nil {
		return executionModel{}, fmt.Errorf("execution input: %w", err)
	}
	output, err := payloadOnce(record.Output, record.RedactedOutput())
	if err != nil {
		return executionModel{}, fmt.Errorf("execution output: %w", err)
	}
	errorPayload, err := payload(record.Error)
	if err != nil {
		return executionModel{}, fmt.Errorf("execution error: %w", err)
	}
	return executionModel{
		ID: record.ID, TenantID: record.TenantID, WorkflowID: record.WorkflowID, WorkflowVersionID: record.WorkflowVersionID,
		Status: string(record.Status), Trigger: string(record.Trigger), TriggerNodeID: record.TriggerNodeID,
		Input: input, Output: output, Error: errorPayload, StartedAt: record.StartedAt, FinishedAt: record.FinishedAt,
		DiscardAfter: run.DiscardAfter,
	}, nil
}

// finishedNodeRunModels gives a row whose run index the runner left unset the
// next free one, as CreateNodeRuns does.
func finishedNodeRunModels(run FinishedRun) ([]executionNodeRunModel, error) {
	models := make([]executionNodeRunModel, 0, len(run.NodeRuns))
	taken := make(map[nodeRunKey]bool, len(run.NodeRuns))
	for _, nodeRun := range run.NodeRuns {
		model, err := nodeRunModel(TenantScope{ID: run.Record.TenantID}, nodeRun)
		if err != nil {
			return nil, err
		}
		for taken[nodeRunKey{model.NodeID, model.Attempt, model.RunIndex}] {
			model.RunIndex++
		}
		taken[nodeRunKey{model.NodeID, model.Attempt, model.RunIndex}] = true
		models = append(models, model)
	}
	return models, nil
}

// usageBatch adds up the ledger rows of many runs, so each row is written once.
type usageBatch struct {
	days   map[[4]string]*usageDayModel
	models map[[3]string]*usageModelDayModel
}

func newUsageBatch() *usageBatch {
	return &usageBatch{days: map[[4]string]*usageDayModel{}, models: map[[3]string]*usageModelDayModel{}}
}

func (batch *usageBatch) add(model executionModel, nodeRuns int64, logs []json.RawMessage) {
	day, byModel := usageOf(model, nodeRuns, logs)
	key := [4]string{day.TenantID, day.Day, day.Trigger, day.Status}
	if row := batch.days[key]; row != nil {
		row.Executions += day.Executions
		row.DurationMs += day.DurationMs
		row.NodeRuns += day.NodeRuns
	} else {
		batch.days[key] = &day
	}
	for _, calls := range byModel {
		key := [3]string{calls.TenantID, calls.Day, calls.Model}
		row := batch.models[key]
		if row == nil {
			batch.models[key] = calls
			continue
		}
		row.Calls += calls.Calls
		row.PromptTokens += calls.PromptTokens
		row.CompletionTokens += calls.CompletionTokens
		row.TotalTokens += calls.TotalTokens
	}
}

// write adds the rows to the stored ledger, in a stable order so that two
// writers cannot take the same row locks in opposite order.
func (batch *usageBatch) write(tx *gorm.DB) error {
	days := make([]*usageDayModel, 0, len(batch.days))
	for _, row := range batch.days {
		days = append(days, row)
	}
	sort.Slice(days, func(left, right int) bool {
		a, b := days[left], days[right]
		return a.TenantID+"\x00"+a.Day+"\x00"+a.Trigger+"\x00"+a.Status < b.TenantID+"\x00"+b.Day+"\x00"+b.Trigger+"\x00"+b.Status
	})
	models := make([]*usageModelDayModel, 0, len(batch.models))
	for _, row := range batch.models {
		models = append(models, row)
	}
	sort.Slice(models, func(left, right int) bool {
		a, b := models[left], models[right]
		return a.TenantID+"\x00"+a.Day+"\x00"+a.Model < b.TenantID+"\x00"+b.Day+"\x00"+b.Model
	})
	for _, row := range days {
		if err := upsertUsageDay(tx, *row); err != nil {
			return err
		}
	}
	for _, row := range models {
		if err := upsertUsageModelDay(tx, *row); err != nil {
			return err
		}
	}
	return nil
}

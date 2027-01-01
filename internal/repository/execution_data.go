package repository

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A run's data may be a good part of what the server has: its input and output,
// and those of every node run. What is here reads a run without it, says how
// much there is, and reads it a piece at a time.

// RunData names one text of a run's data.
type RunData string

// The texts of an execution and of its node runs. An execution has the first
// two only.
const (
	RunInput    RunData = "input"
	RunOutput   RunData = "output"
	RunResponse RunData = "response"
	RunError    RunData = "error"
	RunConsole  RunData = "console"
	RunAILog    RunData = "ai_log"
)

// DataSizes is how many bytes each text of a run is.
type DataSizes struct {
	Input, Output int64
	// NodeRuns are in the order of the trace.
	NodeRuns []NodeRunSizes
}

// NodeRunSizes is how many bytes the texts of one node run are.
type NodeRunSizes struct {
	ID                                             string
	Input, Output, Response, Error, Console, AILog int64
}

// Total is all of them together.
func (sizes NodeRunSizes) Total() int64 {
	return sizes.Input + sizes.Output + sizes.Response + sizes.Error + sizes.Console + sizes.AILog
}

// Total is all of them together.
func (sizes DataSizes) Total() int64 {
	total := sizes.Input + sizes.Output
	for _, run := range sizes.NodeRuns {
		total += run.Total()
	}
	return total
}

// Largest is the largest text of all.
func (sizes DataSizes) Largest() int64 {
	largest := max(sizes.Input, sizes.Output)
	for _, run := range sizes.NodeRuns {
		largest = max(largest, run.Input, run.Output, run.Response, run.Error, run.Console, run.AILog)
	}
	return largest
}

// GetHead is Get without the data: the execution without its input and output,
// and of each node run only which one it was and how it ended.
func (store *GORMExecutionStore) GetHead(ctx context.Context, tenant TenantScope, executionID string) (execution.Record, error) {
	return store.read(ctx, tenant, executionID, []string{"input", "output"}, settledNodeRunColumns...)
}

// UndoneRetries are the retries of any of the executions that ended without success.
// Nothing indexes them by what they retry, so it reads those of the one workflow:
// for a step that a retry takes once, not for a list.
func (store *GORMExecutionStore) UndoneRetries(ctx context.Context, tenant TenantScope, workflowID string, executionIDs []string) (retries []string, err error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	if err := store.db.WithContext(ctx).Model(&executionModel{}).
		Where("tenant_id = ? AND workflow_id = ? AND retry_of IN ? AND status IN ?", tenant.ID, workflowID, executionIDs,
			[]string{string(execution.StatusFailed), string(execution.StatusCancelled)}).
		Pluck("id", &retries).Error; err != nil {
		return nil, fmt.Errorf("read the retries of an execution: %w", err)
	}
	return retries, nil
}

// DataTotal is how many bytes a run's data is, in one short query: every read of
// a run asks for it.
func (store *GORMExecutionStore) DataTotal(ctx context.Context, tenant TenantScope, executionID string) (int64, error) {
	if err := tenant.validate(); err != nil {
		return 0, err
	}
	var total []int64
	db := store.db.WithContext(ctx)
	if err := db.Model(&executionModel{}).
		Select("COALESCE(LENGTH(input), 0) + COALESCE(LENGTH(output), 0) + COALESCE((?), 0)", db.Model(&executionNodeRunModel{}).
			Select("SUM(COALESCE(LENGTH(input), 0) + COALESCE(LENGTH(output), 0) + COALESCE(LENGTH(response), 0) + "+
				"COALESCE(LENGTH(error), 0) + COALESCE(LENGTH(console), 0) + COALESCE(LENGTH(ai_log), 0))").
			Where("tenant_id = ? AND execution_id = ?", tenant.ID, executionID)).
		Where("tenant_id = ? AND id = ?", tenant.ID, executionID).Limit(1).
		Scan(&total).Error; err != nil {
		return 0, fmt.Errorf("measure execution: %w", err)
	}
	if len(total) == 0 {
		return 0, fmt.Errorf("%w: execution", ErrNotFound)
	}
	return total[0], nil
}

// DataSizes measures a run's data without reading it.
func (store *GORMExecutionStore) DataSizes(ctx context.Context, tenant TenantScope, executionID string) (DataSizes, error) {
	if err := tenant.validate(); err != nil {
		return DataSizes{}, err
	}
	var own struct{ Input, Output int64 }
	db := store.db.WithContext(ctx)
	found := db.Model(&executionModel{}).Select("LENGTH(input) AS input", "LENGTH(output) AS output").
		Where("tenant_id = ? AND id = ?", tenant.ID, executionID).Limit(1).
		Scan(&own)
	if found.Error != nil {
		return DataSizes{}, fmt.Errorf("measure execution: %w", found.Error)
	}
	if found.RowsAffected == 0 {
		return DataSizes{}, fmt.Errorf("%w: execution", ErrNotFound)
	}
	sizes := DataSizes{Input: own.Input, Output: own.Output}
	if err := db.Model(&executionNodeRunModel{}).
		Select("id", "LENGTH(input) AS input", "LENGTH(output) AS output", "COALESCE(LENGTH(response), 0) AS response",
			"LENGTH(error) AS error", "COALESCE(LENGTH(console), 0) AS console", "COALESCE(LENGTH(ai_log), 0) AS ai_log").
		Where("tenant_id = ? AND execution_id = ?", tenant.ID, executionID).
		Order("sequence ASC, attempt ASC").Scan(&sizes.NodeRuns).Error; err != nil {
		return DataSizes{}, fmt.Errorf("measure execution node runs: %w", err)
	}
	return sizes, nil
}

// LoadNodeRuns reads some node runs of an execution, in the order of the trace,
// without the texts named in omit.
func (store *GORMExecutionStore) LoadNodeRuns(ctx context.Context, tenant TenantScope, executionID string, nodeRunIDs []string, omit ...RunData) ([]execution.NodeRun, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	columns := make([]string, 0, len(omit))
	for _, text := range omit {
		columns = append(columns, string(text))
	}
	var models []executionNodeRunModel
	if err := store.db.WithContext(ctx).Omit(columns...).
		Where("tenant_id = ? AND execution_id = ? AND id IN ?", tenant.ID, executionID, nodeRunIDs).
		Order("sequence ASC, attempt ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("read execution node runs: %w", err)
	}
	if len(models) != len(nodeRunIDs) {
		return nil, fmt.Errorf("%w: execution node run", ErrNotFound)
	}
	runs := make([]execution.NodeRun, 0, len(models))
	for _, model := range models {
		runs = append(runs, nodeRunFromModel(model))
	}
	return runs, nil
}

// LoadData reads one text of an execution, or of one of its node runs. size is
// how long it is, as far as the caller knows.
func (store *GORMExecutionStore) LoadData(ctx context.Context, tenant TenantScope, executionID, nodeRunID string, text RunData, size int64) ([]byte, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	switch text {
	case RunInput, RunOutput, RunResponse, RunError, RunConsole, RunAILog:
	default:
		return nil, fmt.Errorf("a run has no %q", text)
	}
	db := store.db.WithContext(ctx)
	var rows *gorm.DB
	if nodeRunID == "" {
		rows = db.Model(&executionModel{}).Where("tenant_id = ? AND id = ?", tenant.ID, executionID)
	} else {
		rows = db.Model(&executionNodeRunModel{}).Where("tenant_id = ? AND execution_id = ? AND id = ?", tenant.ID, executionID, nodeRunID)
	}
	if db.Name() == "sqlite" {
		defer runmemory.Elsewhere(size)()
	}
	var data [][]byte
	if err := rows.Limit(1).Pluck(string(text), &data).Error; err != nil {
		return nil, fmt.Errorf("read execution %s: %w", text, err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: execution", ErrNotFound)
	}
	return ownBytes(data[0]), nil
}

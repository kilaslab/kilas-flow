package repository

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/pgpayload"
)

// An inline run executes in the process that took its request, without passing
// the queue. It is stored as a run that process has claimed: running, under a
// lease. If the process dies the lease runs out, and any worker claims the run
// and executes it again, as it does for a queued run whose worker died.

// StoreRunning stores runs a process is about to go on with, in one statement.
// Each names the owner the process holds it as. A run whose version is not its
// workflow's active one any more is left out and named, as QueueClaimed refuses
// it: the deployment that replaced it is meant to be the last word. All the
// others are stored or, with an error, none.
func (store *GORMExecutionStore) StoreRunning(ctx context.Context, records []execution.Record, leaseUntil time.Time) (outdated map[string]bool, err error) {
	until := leaseUntil.UTC()
	models := make([]executionModel, 0, len(records))
	for _, record := range records {
		if record.ID == "" || record.TenantID == "" || record.WorkflowID == "" || record.WorkflowVersionID == "" || record.Trigger == "" {
			return nil, fmt.Errorf("a running execution needs an ID, a tenant, a workflow, a version and a trigger")
		}
		if record.LeaseOwner == "" || leaseUntil.IsZero() {
			return nil, fmt.Errorf("a running execution needs a lease")
		}
		input, err := triggerPayload(record.Input)
		if err != nil {
			return nil, fmt.Errorf("execution input: %w", err)
		}
		models = append(models, executionModel{
			ID: record.ID, TenantID: record.TenantID, WorkflowID: record.WorkflowID, WorkflowVersionID: record.WorkflowVersionID,
			Status: string(execution.StatusRunning), Trigger: string(record.Trigger), TriggerNodeID: record.TriggerNodeID,
			Input: input, Output: []byte("null"), Error: []byte("null"), StartedAt: record.StartedAt,
			LeaseOwner: record.LeaseOwner, LeaseExpiresAt: &until,
		})
	}
	db := store.db.WithContext(ctx)
	taken := make([]string, 0, len(models))
	if db.Name() == "postgres" {
		taken, err = insertActive(db, models)
	} else {
		err = db.Transaction(func(tx *gorm.DB) error {
			ids := make([]string, len(models))
			for index, model := range models {
				ids[index] = model.WorkflowID
			}
			var parents []workflowModel
			if err := tx.Select("id", "tenant_id", "active_version_id").Where("id IN ? AND active = ?", ids, true).Find(&parents).Error; err != nil {
				return err
			}
			current := make(map[string]bool, len(parents))
			for _, parent := range parents {
				if parent.ActiveVersionID != nil {
					current[parent.TenantID+"/"+parent.ID+"/"+*parent.ActiveVersionID] = true
				}
			}
			active := make([]executionModel, 0, len(models))
			for _, model := range models {
				if current[model.TenantID+"/"+model.WorkflowID+"/"+model.WorkflowVersionID] {
					active, taken = append(active, model), append(taken, model.ID)
				}
			}
			return insertExecutions(tx, active)
		})
	}
	if err != nil {
		return nil, fmt.Errorf("store running executions: %w", err)
	}
	if len(taken) == len(models) {
		return nil, nil
	}
	outdated = make(map[string]bool, len(models)-len(taken))
	for _, model := range models {
		if !slices.Contains(taken, model.ID) {
			outdated[model.ID] = true
		}
	}
	return outdated, nil
}

// insertActive is insertExecutions for the runs whose version is active, in one
// statement of PostgreSQL's, and returns their IDs.
func insertActive(db *gorm.DB, models []executionModel) ([]string, error) {
	table, err := quotedTable(db, &executionModel{})
	if err != nil {
		return nil, err
	}
	workflows, err := quotedTable(db, &workflowModel{})
	if err != nil {
		return nil, err
	}
	from, arguments := unnested(executionColumns(models))
	rows, err := db.Statement.ConnPool.QueryContext(db.Statement.Context, "INSERT INTO "+table+" ("+executionColumnNames+") SELECT run.* FROM "+from+
		" AS run("+executionColumnNames+") JOIN "+workflows+` AS parent ON parent.id = run.workflow_id AND parent.tenant_id = run.tenant_id
		AND parent.active AND parent.active_version_id = run.workflow_version_id AND parent.deleted_at IS NULL RETURNING id`, arguments...)
	if err != nil {
		return nil, translated(db, err)
	}
	defer rows.Close()
	taken := make([]string, 0, len(models))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		taken = append(taken, id)
	}
	return taken, translated(db, rows.Err())
}

// translated is err as GORM reports it, for a statement sent past it.
func translated(db *gorm.DB, err error) error {
	if translator, ok := db.Dialector.(gorm.ErrorTranslator); ok && err != nil {
		return translator.Translate(err)
	}
	return err
}

// settleRunning ends runs StoreRunning stored, and returns the status each of
// them has now: the one it ended with, or cancelled if somebody asked for that
// while it ran. A run that is missing is no longer this process's.
func settleRunning(tx *gorm.DB, models []executionModel, owners []string) (map[string]string, error) {
	settled := make(map[string]string, len(models))
	table, err := quotedTable(tx, &executionModel{})
	if err != nil {
		return nil, err
	}
	const cancelled = `{"code":"execution.cancelled","message":"execution cancellation was accepted before completion"}`
	if tx.Name() != "postgres" {
		statement := "UPDATE " + table + ` SET output = CASE WHEN status = 'cancelling' THEN CAST('null' AS BLOB) ELSE ? END,
			error = CASE WHEN status = 'cancelling' THEN CAST(? AS BLOB) ELSE ? END, finished_at = ?, discard_after = ?,
			lease_owner = '', lease_expires_at = NULL, status = CASE WHEN status = 'cancelling' THEN 'cancelled' ELSE ? END
			WHERE id = ? AND tenant_id = ? AND lease_owner = ? AND status IN ('running', 'cancelling') RETURNING status`
		for index, model := range models {
			var status string
			result := tx.Raw(statement, model.Output, cancelled, model.Error, model.FinishedAt, model.DiscardAfter, model.Status,
				model.ID, model.TenantID, owners[index]).Scan(&status)
			if result.Error != nil {
				return nil, result.Error
			}
			if status != "" {
				settled[model.ID] = status
			}
		}
		return settled, nil
	}
	columns := []nodeRunColumn{
		{"varchar", column(models, func(model *executionModel) string { return model.ID })},
		{"varchar", column(models, func(model *executionModel) string { return model.TenantID })},
		{"varchar", owners},
		{"varchar", column(models, func(model *executionModel) string { return model.Status })},
		{"bytea", column(models, func(model *executionModel) []byte { return model.Output })},
		{"bytea", column(models, func(model *executionModel) []byte { return model.Error })},
		{"timestamptz", column(models, func(model *executionModel) *time.Time { return model.FinishedAt })},
		{"timestamptz", column(models, func(model *executionModel) *time.Time { return model.DiscardAfter })},
	}
	from, arguments := unnested(columns)
	statement := "UPDATE " + table + ` AS run SET
		status = CASE WHEN run.status = 'cancelling' THEN 'cancelled' ELSE ended.status END,
		output = CASE WHEN run.status = 'cancelling' THEN 'null'::bytea ELSE ended.output END,
		error = CASE WHEN run.status = 'cancelling' THEN '` + cancelled + `'::bytea ELSE ended.error END,
		finished_at = ended.finished_at, discard_after = ended.discard_after, lease_owner = '', lease_expires_at = NULL
		FROM ` + from + ` AS ended(id, tenant_id, lease_owner, status, output, error, finished_at, discard_after)
		WHERE run.id = ended.id AND run.tenant_id = ended.tenant_id AND run.lease_owner = ended.lease_owner
		AND run.status IN ('running', 'cancelling') RETURNING run.id, run.status`
	rows, err := tx.Statement.ConnPool.QueryContext(tx.Statement.Context, statement, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			return nil, err
		}
		settled[id] = status
	}
	return settled, rows.Err()
}

// RenewRunning extends the leases owner holds on the runs named, and returns
// the ones it still holds, with whether each is to be cancelled.
func (store *GORMExecutionStore) RenewRunning(ctx context.Context, owner string, executionIDs []string, leaseUntil time.Time) (map[string]bool, error) {
	db := store.db.WithContext(ctx)
	if err := db.Model(&executionModel{}).
		Where("id IN ? AND lease_owner = ? AND status IN ?", executionIDs, owner,
			[]string{string(execution.StatusRunning), string(execution.StatusCancelling)}).
		Update("lease_expires_at", leaseUntil.UTC()).Error; err != nil {
		store.leases.failed(ctx, time.Until(leaseUntil))
		return nil, fmt.Errorf("extend execution leases: %w", err)
	}
	store.leases.answered(0)
	return store.HeldRunning(ctx, owner, executionIDs)
}

// HeldRunning returns the runs named that owner still holds, with whether each
// is to be cancelled.
func (store *GORMExecutionStore) HeldRunning(ctx context.Context, owner string, executionIDs []string) (map[string]bool, error) {
	var rows []struct{ ID, Status string }
	if err := store.db.WithContext(ctx).Model(&executionModel{}).Select("id", "status").
		Where("id IN ? AND lease_owner = ? AND status IN ?", executionIDs, owner,
			[]string{string(execution.StatusRunning), string(execution.StatusCancelling)}).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read running executions: %w", err)
	}
	held := make(map[string]bool, len(rows))
	for _, row := range rows {
		held[row.ID] = row.Status == string(execution.StatusCancelling)
	}
	return held, nil
}

// unnested is columns as a PostgreSQL row source, with its arguments.
func unnested(columns []nodeRunColumn) (string, []any) {
	arrays := make([]string, len(columns))
	arguments := make([]any, len(columns))
	for index, column := range columns {
		arrays[index] = "$" + strconv.Itoa(index+1) + "::" + column.kind + "[]"
		arguments[index] = column.values
		if payloads, ok := column.values.([][]byte); ok {
			arguments[index] = pgpayload.Array(payloads)
		}
	}
	return "unnest(" + strings.Join(arrays, ", ") + ")", arguments
}

// insertExecutions adds runs that have no parent, actor or earlier attempt. As
// arrays the statement reads the same however many there are, so PostgreSQL
// plans it once.
func insertExecutions(db *gorm.DB, models []executionModel) error {
	if len(models) == 0 {
		return nil
	}
	if db.Name() != "postgres" {
		return db.Omit("Workflow", "WorkflowVersion").CreateInBatches(&models, nodeRunInsertRows).Error
	}
	return insertUnnested(db, &executionModel{}, executionColumnNames, executionColumns(models))
}

const executionColumnNames = "id, tenant_id, workflow_id, workflow_version_id, status, trigger, trigger_node_id, input, output, error, started_at, finished_at, lease_owner, lease_expires_at, discard_after"

func executionColumns(models []executionModel) []nodeRunColumn {
	return []nodeRunColumn{
		{"varchar", column(models, func(model *executionModel) string { return model.ID })},
		{"varchar", column(models, func(model *executionModel) string { return model.TenantID })},
		{"varchar", column(models, func(model *executionModel) string { return model.WorkflowID })},
		{"varchar", column(models, func(model *executionModel) string { return model.WorkflowVersionID })},
		{"varchar", column(models, func(model *executionModel) string { return model.Status })},
		{"varchar", column(models, func(model *executionModel) string { return model.Trigger })},
		{"varchar", column(models, func(model *executionModel) string { return model.TriggerNodeID })},
		{"bytea", column(models, func(model *executionModel) []byte { return model.Input })},
		{"bytea", column(models, func(model *executionModel) []byte { return model.Output })},
		{"bytea", column(models, func(model *executionModel) []byte { return model.Error })},
		{"timestamptz", column(models, func(model *executionModel) time.Time { return model.StartedAt })},
		{"timestamptz", column(models, func(model *executionModel) *time.Time { return model.FinishedAt })},
		{"varchar", column(models, func(model *executionModel) string { return model.LeaseOwner })},
		{"timestamptz", column(models, func(model *executionModel) *time.Time { return model.LeaseExpiresAt })},
		{"timestamptz", column(models, func(model *executionModel) *time.Time { return model.DiscardAfter })},
	}
}

func insertNodeRuns(db *gorm.DB, models []executionNodeRunModel) error {
	if len(models) == 0 {
		return nil
	}
	if db.Name() != "postgres" {
		return db.Omit("Execution").CreateInBatches(&models, nodeRunInsertRows).Error
	}
	return insertUnnested(db, &executionNodeRunModel{},
		"id, tenant_id, execution_id, node_id, run_index, attempt, sequence, status, input, output, error, response, console, ai_log, started_at, finished_at",
		nodeRunColumns(models))
}

func insertUnnested(db *gorm.DB, model any, names string, columns []nodeRunColumn) error {
	table, err := quotedTable(db, model)
	if err != nil {
		return err
	}
	from, arguments := unnested(columns)
	// Past GORM, which would spread an array over one parameter per element.
	_, err = db.Statement.ConnPool.ExecContext(db.Statement.Context, "INSERT INTO "+table+" ("+names+") SELECT * FROM "+from, arguments...)
	return translated(db, err)
}

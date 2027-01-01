package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// OverviewFailureLimit is how many recent failures an overview carries.
const OverviewFailureLimit = 5

// Overview is one tenant's dashboard summary: how much there is of each
// thing, and how the executions that started since a moment have gone.
type Overview struct {
	Workflows, ActiveWorkflows int64
	Schedules, ActiveSchedules int64
	Credentials                int64
	// Since is the start of the execution window.
	Since time.Time
	// Executions counts the window's executions by status. A status with no
	// execution has no entry.
	Executions map[execution.Status]int64
	// RecentFailures are the window's newest failed executions, newest first.
	RecentFailures []OverviewFailure
}

// OverviewFailure is one failed execution, with the name of its workflow so a
// summary does not need a second listing to say what failed.
type OverviewFailure struct {
	ID           string
	WorkflowID   string
	WorkflowName string
	Trigger      execution.Trigger
	StartedAt    time.Time
	FinishedAt   *time.Time
	// Error is the recorded failure as it is stored: JSON, not yet redacted.
	Error []byte
}

// OverviewRepository reads a tenant's dashboard summary.
type OverviewRepository interface {
	Overview(ctx context.Context, tenant TenantScope, since time.Time) (Overview, error)
}

// GORMOverviewStore is the GORM implementation of OverviewRepository.
type GORMOverviewStore struct {
	db *gorm.DB
}

var _ OverviewRepository = (*GORMOverviewStore)(nil)

// NewOverviewStore constructs the dashboard summary reader.
func NewOverviewStore(db *gorm.DB) *GORMOverviewStore {
	return &GORMOverviewStore{db: db}
}

// Overview counts the tenant's workflows, schedules and credentials, and the
// executions that started at or after `since`.
//
// Every query starts from `tenant_id = ?` and is an aggregate, so nothing is
// paged, and of a run's payloads only the error of the few failures listed is
// read. The three inventory counts each walk one
// tenant's rows of a small table. The two execution queries are bounded by the
// window rather than by the tenant's history: both range over
// idx_executions_tenant_started from `since`, so their cost follows how many
// executions the tenant started in the window, however long it has been
// running. That bound is why the failures are the window's and not "the last
// five ever": without it a tenant that never fails would be scanned to its
// first execution looking for one.
func (store *GORMOverviewStore) Overview(ctx context.Context, tenant TenantScope, since time.Time) (Overview, error) {
	if err := tenant.validate(); err != nil {
		return Overview{}, err
	}
	db := store.db.WithContext(ctx)
	overview := Overview{Since: since, Executions: map[execution.Status]int64{}}

	var err error
	if overview.Workflows, overview.ActiveWorkflows, err = countActive(ofProduction(db.Model(&workflowModel{})), tenant); err != nil {
		return Overview{}, fmt.Errorf("count workflows: %w", err)
	}
	if overview.Schedules, overview.ActiveSchedules, err = countActive(db.Model(&scheduleModel{}), tenant); err != nil {
		return Overview{}, fmt.Errorf("count schedules: %w", err)
	}
	if err := db.Model(&credentialModel{}).Where("tenant_id = ?", tenant.ID).Count(&overview.Credentials).Error; err != nil {
		return Overview{}, fmt.Errorf("count credentials: %w", err)
	}

	var statuses []struct {
		Status string
		Total  int64
	}
	if err := db.Model(&executionModel{}).Select("status, COUNT(*) AS total").
		Where("tenant_id = ? AND started_at >= ?", tenant.ID, since).Where(runsInProduction).
		Group("status").Scan(&statuses).Error; err != nil {
		return Overview{}, fmt.Errorf("count executions: %w", err)
	}
	for _, row := range statuses {
		overview.Executions[execution.Status(row.Status)] = row.Total
	}
	if overview.Executions[execution.StatusFailed] == 0 {
		return overview, nil
	}

	var failed []executionModel
	if err := db.Model(&executionModel{}).
		Select("id", "workflow_id", "trigger", "started_at", "finished_at", "error").
		Where("tenant_id = ? AND started_at >= ? AND status = ?", tenant.ID, since, string(execution.StatusFailed)).Where(runsInProduction).
		Order("started_at DESC, id DESC").Limit(OverviewFailureLimit).Find(&failed).Error; err != nil {
		return Overview{}, fmt.Errorf("list recent failures: %w", err)
	}
	workflowIDs := make([]string, 0, len(failed))
	for _, model := range failed {
		workflowIDs = append(workflowIDs, model.WorkflowID)
	}
	// The tenant predicate is repeated on the name lookup: an execution row
	// is this tenant's, and its workflow's name must be read as this tenant's
	// too rather than by id alone.
	var named []workflowModel
	if err := db.Model(&workflowModel{}).Select("id", "name").
		Where("tenant_id = ? AND id IN ?", tenant.ID, workflowIDs).Find(&named).Error; err != nil {
		return Overview{}, fmt.Errorf("name failed workflows: %w", err)
	}
	workflowNames := make(map[string]string, len(named))
	for _, model := range named {
		workflowNames[model.ID] = model.Name
	}
	for _, model := range failed {
		overview.RecentFailures = append(overview.RecentFailures, OverviewFailure{
			ID: model.ID, WorkflowID: model.WorkflowID, WorkflowName: workflowNames[model.WorkflowID],
			Trigger: execution.Trigger(model.Trigger), StartedAt: model.StartedAt, FinishedAt: model.FinishedAt,
			Error: model.Error,
		})
	}
	return overview, nil
}

// countActive counts one tenant's rows of a table with an `active` column, and
// how many of them are active, in one grouped query.
func countActive(query *gorm.DB, tenant TenantScope) (total, active int64, err error) {
	var groups []struct {
		Active bool
		Total  int64
	}
	if err := query.Select("active, COUNT(*) AS total").Where("tenant_id = ?", tenant.ID).
		Group("active").Scan(&groups).Error; err != nil {
		return 0, 0, err
	}
	for _, group := range groups {
		total += group.Total
		if group.Active {
			active = group.Total
		}
	}
	return total, active, nil
}

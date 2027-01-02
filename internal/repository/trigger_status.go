package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// TriggerStatus is how one trigger of an active workflow is doing: one that
// polls, or one that holds a subscription open.
type TriggerStatus struct {
	NodeID   string
	NodeType string
	// Consumes says the trigger holds a subscription open instead of polling.
	Consumes bool
	// Live says a process has the lease of a consuming trigger now. Without one
	// ConnectedAt and Problem are what a process that is gone left behind.
	Live bool
	// Place counts the workspace's consuming triggers, oldest first and from 1;
	// see ConsumerRow. It is 0 for one that polls.
	Place int
	// Problem is what is wrong, since ProblemSince.
	Problem      triggerproblem.Code
	ProblemSince *time.Time
	// ConnectedAt is when the subscription that stands was opened.
	ConnectedAt *time.Time
	// LastPollAt is when the last poll that succeeded ended, and NextPollAt when
	// the next one is due.
	LastPollAt *time.Time
	NextPollAt *time.Time
}

// TriggerStatusReader reads how triggers are doing.
type TriggerStatusReader interface {
	// TriggerStatuses lists the polling and consuming triggers of a workflow,
	// oldest first. It is empty for one that is not active or has none.
	TriggerStatuses(ctx context.Context, tenant TenantScope, workflowID string) ([]TriggerStatus, error)
	// FailingTriggers counts, for each of the workflows that has some, the
	// triggers that do not work because of a problem, or because the workspace
	// has more consuming ones than perTenant allows. 0 allows any number.
	FailingTriggers(ctx context.Context, tenant TenantScope, workflowIDs []string, perTenant int) (map[string]int, error)
}

var _ TriggerStatusReader = (*GORMPollCursorStore)(nil)

// TriggerStatuses implements TriggerStatusReader.
func (store *GORMPollCursorStore) TriggerStatuses(ctx context.Context, tenant TenantScope, workflowID string) ([]TriggerStatus, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	db := store.db.WithContext(ctx)
	var rows []pollCursorModel
	if err := activeTriggers(db, tenant).Where("workflow_id = ?", workflowID).
		Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list trigger states: %w", err)
	}
	places := map[string]int{}
	now, err := leaseTime(db)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.NextPollAt != nil {
			continue
		}
		var placed []ConsumerRow
		if err := db.Table("(?) AS placed", consumerRows(db)).
			Where("tenant_id = ? AND workflow_id = ?", tenant.ID, workflowID).Scan(&placed).Error; err != nil {
			return nil, fmt.Errorf("read the places of consumers: %w", err)
		}
		for _, consumer := range placed {
			places[consumer.ID] = consumer.Place
		}
		break
	}
	statuses := make([]TriggerStatus, 0, len(rows))
	for _, row := range rows {
		statuses = append(statuses, TriggerStatus{
			NodeID: row.NodeID, NodeType: row.NodeType, Consumes: row.NextPollAt == nil,
			Live:  row.NextPollAt == nil && row.LeaseOwner != "" && row.LeaseUntil != nil && !row.LeaseUntil.Before(now),
			Place: places[row.ID], Problem: triggerproblem.Code(row.Problem), ProblemSince: row.ProblemSince,
			ConnectedAt: row.ConnectedAt, LastPollAt: row.LastPollAt, NextPollAt: row.NextPollAt,
		})
	}
	polling, err := pollerStates(db, tenant, []string{workflowID}, now)
	if err != nil {
		return nil, err
	}
	for _, row := range polling {
		statuses = append(statuses, row.status())
	}
	return statuses, nil
}

// FailingTriggers implements TriggerStatusReader.
func (store *GORMPollCursorStore) FailingTriggers(ctx context.Context, tenant TenantScope, workflowIDs []string, perTenant int) (map[string]int, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	failing := map[string]int{}
	if len(workflowIDs) == 0 {
		return failing, nil
	}
	db := store.db.WithContext(ctx)
	now, err := leaseTime(db)
	if err != nil {
		return nil, err
	}
	type count struct {
		WorkflowID string
		Triggers   int
	}
	var counted, waiting []count
	if err := activeTriggers(db, tenant).Select("workflow_id, COUNT(*) AS triggers").
		Where("workflow_id IN ? AND problem <> ''", workflowIDs).
		Where("next_poll_at IS NOT NULL OR (connected_at IS NULL AND lease_owner <> '' AND lease_until >= ?)", now).
		Group("workflow_id").Scan(&counted).Error; err != nil {
		return nil, fmt.Errorf("count failing triggers: %w", err)
	}
	if perTenant > 0 {
		// Numbering them all is worth it only where some can be over.
		var consuming int64
		if err := db.Model(&pollCursorModel{}).Where("tenant_id = ? AND next_poll_at IS NULL", tenant.ID).Count(&consuming).Error; err != nil {
			return nil, fmt.Errorf("count consuming triggers: %w", err)
		}
		if consuming > int64(perTenant) {
			// One that a server still holds works, whatever its place.
			held := db.Session(&gorm.Session{NewDB: true}).Model(&pollCursorModel{}).Select("id").
				Where("tenant_id = ? AND lease_owner <> '' AND lease_until >= ?", tenant.ID, now)
			if err := db.Table("(?) AS placed", consumerRows(db)).Select("workflow_id, COUNT(*) AS triggers").
				Where("tenant_id = ? AND workflow_id IN ? AND place > ? AND id NOT IN (?)", tenant.ID, workflowIDs, perTenant, held).
				Group("workflow_id").Scan(&waiting).Error; err != nil {
				return nil, fmt.Errorf("count triggers over the limit: %w", err)
			}
		}
	}
	for _, workflow := range append(counted, waiting...) {
		failing[workflow.WorkflowID] += workflow.Triggers
	}
	polling, err := pollerStates(db, tenant, workflowIDs, now)
	if err != nil {
		return nil, err
	}
	for _, row := range polling {
		if row.status().Problem != triggerproblem.None {
			failing[row.WorkflowID]++
		}
	}
	return failing, nil
}

// activeTriggers selects the rows of a tenant's workflows that are active. The
// row of one that was deactivated goes with it, except in the moment between.
func activeTriggers(db *gorm.DB, tenant TenantScope) *gorm.DB {
	return db.Model(&pollCursorModel{}).Where("tenant_id = ? AND workflow_id IN (?)", tenant.ID, activeWorkflows(db, tenant))
}

func activeWorkflows(db *gorm.DB, tenant TenantScope) *gorm.DB {
	return db.Session(&gorm.Session{NewDB: true}).Model(&workflowModel{}).Select("id").
		Where("tenant_id = ? AND active = ?", tenant.ID, true)
}

// problemColumns are the columns that say a trigger has a problem, or none. How
// long it has had it is kept while it stays the same one.
func problemColumns(problem triggerproblem.Code, now time.Time) map[string]any {
	if problem == triggerproblem.None {
		return map[string]any{"problem": "", "problem_since": nil}
	}
	return map[string]any{
		"problem":       string(problem),
		"problem_since": gorm.Expr("CASE WHEN problem = ? THEN COALESCE(problem_since, ?) ELSE ? END", string(problem), now, now),
	}
}

// stateColumns are the columns that hold a consumer's state. A subscription that
// still stands keeps the time it was opened.
func stateColumns(state ConsumerState, now time.Time) map[string]any {
	columns := problemColumns(state.Problem, now)
	columns["connected_at"] = nil
	if state.Connected {
		columns["connected_at"] = gorm.Expr("COALESCE(connected_at, ?)", now)
	}
	return columns
}

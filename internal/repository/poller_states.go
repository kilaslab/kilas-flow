package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// How a trigger is doing that asks its service from within the process, as a
// Telegram Trigger that polls does. Like its lease (see LeaseTriggers) it is a row
// of webhook_deliveries on the trigger's route, under a name no sender gives a
// delivery. What the trigger does stands in place of the execution, and the row was
// created when that began.

// pollerState is the delivery ID that a route's state is kept under.
const pollerState = "state of the process that polls"

// PollerStateLasts is how long a state counts that nobody reported again.
const PollerStateLasts = 3 * time.Minute

const (
	pollerStarting  = "starting"
	pollerConnected = "connected"
	pollerProblem   = "problem:"
)

func (state ConsumerState) pollerText() string {
	switch {
	case state.Problem != triggerproblem.None:
		return pollerProblem + string(state.Problem)
	case state.Connected:
		return pollerConnected
	}
	return pollerStarting
}

// ReportPoller says how the trigger of a route is doing. It counts for
// PollerStateLasts.
func (store *GORMWorkflowStore) ReportPoller(ctx context.Context, tenantID, route string, state ConsumerState) error {
	if tenantID == "" {
		return ErrTenantRequired
	}
	if route == "" {
		return errors.New("the state of a trigger needs its route")
	}
	db := store.db.WithContext(ctx)
	now, err := leaseTime(db)
	if err != nil {
		return err
	}
	table := db.NamingStrategy.TableName("webhook_deliveries")
	if err := db.Exec("INSERT INTO "+table+" (tenant_id, route, delivery_id, execution_id, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)"+
		" ON CONFLICT (route, delivery_id) DO UPDATE SET tenant_id = excluded.tenant_id, expires_at = excluded.expires_at,"+
		" created_at = CASE WHEN "+table+".execution_id = excluded.execution_id THEN "+table+".created_at ELSE excluded.created_at END,"+
		" execution_id = excluded.execution_id",
		tenantID, route, pollerState, state.pollerText(), now.Add(PollerStateLasts), now).Error; err != nil {
		return fmt.Errorf("store the state of a trigger: %w", err)
	}
	return nil
}

// ForgetPoller deletes the state of a trigger that polls no more.
func (store *GORMWorkflowStore) ForgetPoller(ctx context.Context, tenantID, route string) error {
	if tenantID == "" {
		return ErrTenantRequired
	}
	if err := store.db.WithContext(ctx).Where("tenant_id = ? AND route = ? AND delivery_id = ?", tenantID, route, pollerState).
		Delete(&webhookDeliveryModel{}).Error; err != nil {
		return fmt.Errorf("delete the state of a trigger: %w", err)
	}
	return nil
}

type pollerStateRow struct {
	WorkflowID string
	NodeID     string
	NodeType   string
	State      string
	Since      time.Time
}

// pollerStates are the states that count now, of the triggers of a tenant's active
// workflows.
func pollerStates(db *gorm.DB, tenant TenantScope, workflowIDs []string, now time.Time) ([]pollerStateRow, error) {
	deliveries, bindings := db.NamingStrategy.TableName("webhook_deliveries"), db.NamingStrategy.TableName("webhook_bindings")
	var rows []pollerStateRow
	if err := db.Table(deliveries+" AS states").
		Select("bindings.workflow_id, bindings.node_id, bindings.node_type, states.execution_id AS state, states.created_at AS since").
		Joins("JOIN "+bindings+" AS bindings ON bindings.route = states.route AND bindings.tenant_id = states.tenant_id").
		Where("states.tenant_id = ? AND states.delivery_id = ? AND states.expires_at >= ?", tenant.ID, pollerState, now).
		Where("bindings.workflow_id IN (?)", activeWorkflows(db, tenant).Where("id IN ?", workflowIDs)).
		Order("states.id ASC").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("read the states of triggers: %w", err)
	}
	return rows, nil
}

// status is a state as a trigger that holds a connection open has it: the next
// call always waits at the service.
func (row pollerStateRow) status() TriggerStatus {
	status := TriggerStatus{NodeID: row.NodeID, NodeType: row.NodeType, Consumes: true, Live: true}
	since := row.Since
	if problem, failing := strings.CutPrefix(row.State, pollerProblem); failing {
		status.Problem, status.ProblemSince = triggerproblem.Code(problem), &since
	} else if row.State == pollerConnected {
		status.ConnectedAt = &since
	}
	return status
}

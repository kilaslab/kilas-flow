package repository

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/execution"
)

// openStatuses are those of a run that the usage ledger does not have yet.
var openStatuses = []execution.Status{
	execution.StatusQueued, execution.StatusRunning, execution.StatusWaiting, execution.StatusCancelling,
}

// RunsInMonth counts the tenant's runs that count towards its month
// (execution.Trigger.CountsTowardsMonth): those the usage ledger has for the
// month, which are the ones that ended in it, and those that began in it and
// have not ended. So a run is one of the month it begins in until it ends, and
// from then on of the month it ended in, which is where GET /usage has it.
func (store *GORMExecutionStore) RunsInMonth(ctx context.Context, tenant TenantScope, month time.Time) (int64, error) {
	if err := tenant.validate(); err != nil {
		return 0, err
	}
	var total int64
	if err := runsInMonthQuery(store.db.WithContext(ctx), tenant.ID, month).Scan(&total).Error; err != nil {
		return 0, fmt.Errorf("count the tenant's runs of the month: %w", err)
	}
	return total, nil
}

// runsInMonthQuery is the statement RunsInMonth runs, apart so that a test can
// ask for its plan. It is one statement, so that a run that ends meanwhile is in
// one of the two places and not in both or neither.
func runsInMonthQuery(tx *gorm.DB, tenantID string, month time.Time) *gorm.DB {
	start, next := execution.MonthOf(month)
	table := func(name string) string { return tx.Statement.Quote(tx.NamingStrategy.TableName(name)) }
	uncounted := []string{string(execution.TriggerManual), string(execution.TriggerSubworkflow)}
	const days = ` WHERE tenant_id = ? AND day >= ? AND day < ? AND "trigger" NOT IN ?`
	parts := make([]string, 0, 2+len(openStatuses))
	args := make([]any, 0, 16)
	for _, ledger := range []string{"usage_days", "usage_day_shares"} {
		parts = append(parts, "(SELECT COALESCE(SUM(executions), 0) FROM "+table(ledger)+days+")")
		args = append(args, tenantID, start.Format(UsageDayLayout), next.Format(UsageDayLayout), uncounted)
	}
	// One look for each status, so that each reads the few runs in it and none of
	// the tenant's history. SQLite would take the tenant's index and read every run
	// of the month: the plus keeps it from that. The queued ones have an index of
	// their own that begins with the tenant.
	for _, status := range openStatuses {
		tenant := "tenant_id"
		if status != execution.StatusQueued && tx.Name() == "sqlite" {
			tenant = "+tenant_id"
		}
		parts = append(parts, "(SELECT COUNT(*) FROM "+table("executions")+" WHERE status = "+statusLiteral(status)+
			" AND started_at >= ? AND "+tenant+` = ? AND "trigger" NOT IN ?)`)
		args = append(args, start, tenantID, uncounted)
	}
	return tx.Raw("SELECT "+strings.Join(parts, " + "), args...)
}

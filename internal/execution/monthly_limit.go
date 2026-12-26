package execution

import (
	"fmt"
	"time"
)

// MonthlyRuns is how many runs a tenant has used of those its plan has for the
// month (limits.maxExecutionsPerMonth).
type MonthlyRuns struct {
	Limit int64
	Used  int64
	// ResetsAt is when the next month begins, in UTC.
	ResetsAt time.Time
}

// MonthlyLimitError refuses to start a run because its tenant has used all of
// them. Nothing was started. Runs under way go on, and so do those a person
// starts by hand.
type MonthlyLimitError struct{ MonthlyRuns }

func (refused *MonthlyLimitError) Error() string {
	return fmt.Sprintf("this workspace has used its %d runs for this month; its workflows start again on %s",
		refused.Limit, refused.ResetsAt.Format("2 January 2006 (UTC)"))
}

// CountsTowardsMonth reports whether a run started this way is one of the
// tenant's runs for the month. A run somebody starts by hand is not, and
// neither is one that another run started: it belongs to that run.
func (trigger Trigger) CountsTowardsMonth() bool {
	return trigger != TriggerManual && trigger != TriggerSubworkflow
}

// MonthOf is the UTC month that now is in: its first moment, and the first of
// the month after it.
func MonthOf(now time.Time) (start, next time.Time) {
	now = now.UTC()
	start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(0, 1, 0)
}

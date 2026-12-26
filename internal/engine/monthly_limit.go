package engine

import (
	"context"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A tenant may have so many runs a month (limits.maxExecutionsPerMonth). Every
// way a run starts by itself asks AdmitMonth first and starts nothing past the
// limit. What it does then is its own matter: a webhook or a call of the API is
// refused, a schedule passes over this time, and a poll or a broker's consumer
// leaves what there is where it is.
//
// The runs are counted in the database every few seconds, and those this process
// started since are added. Other processes start some too, so close to the limit
// they are counted more often: once this one started a quarter of what was left.
// The limit is soft all the same, by the runs that begin while they are counted. A
// tenant never gets fewer runs than it may have: only a count refuses, and never
// the runs added to one.

// monthCountedFor is how long a count is used before the runs are counted again.
const monthCountedFor = 5 * time.Second

// monthCountedPart is the part of the runs that were left, as 1 in so many, that
// this process starts before they are counted again.
const monthCountedPart = 4

// monthForgottenAfter is how long a tenant is known that starts nothing.
const monthForgottenAfter = time.Hour

// monthRunCounter counts a tenant's runs of a month. The GORM store implements
// it; with a store that does not there is no limit.
type monthRunCounter interface {
	RunsInMonth(ctx context.Context, tenant repository.TenantScope, month time.Time) (int64, error)
}

// monthlyRuns has what is known of the tenants that have a limit.
type monthlyRuns struct {
	mu      sync.Mutex
	tenants map[string]*tenantMonth
	swept   time.Time
}

// tenantMonth is one tenant's runs of the month that begins at start.
type tenantMonth struct {
	// seen is when somebody asked last. The lock of monthlyRuns guards it.
	seen time.Time

	// counting is held by who counts, so that a tenant's runs are counted once at
	// a time. mu guards what follows, and never waits for the database.
	counting sync.Mutex
	mu       sync.Mutex
	start    time.Time
	asked    time.Time
	counted  int64
	// since is what this process started after the runs were counted.
	since int64
	// told is the month it was logged for that the tenant's runs are used up.
	told time.Time
}

// enough says whether what is known at now answers for a tenant with limit, and
// whether it is a count of this month at all, however old.
func (month *tenantMonth) enough(start, now time.Time, limit int64) (answers, known bool) {
	month.mu.Lock()
	defer month.mu.Unlock()
	if !month.start.Equal(start) {
		month.start, month.asked, month.counted, month.since = start, time.Time{}, 0, 0
	}
	left := limit - month.counted
	fresh := !month.asked.IsZero() && now.Sub(month.asked) < monthCountedFor
	return fresh && (left <= 0 || month.since < (left+monthCountedPart-1)/monthCountedPart), !month.asked.IsZero() && month.since < left
}

// of is what is known of a tenant, which starts out empty.
func (months *monthlyRuns) of(tenantID string, now time.Time) *tenantMonth {
	months.mu.Lock()
	defer months.mu.Unlock()
	if months.tenants == nil {
		months.tenants = map[string]*tenantMonth{}
	}
	if now.Sub(months.swept) > monthForgottenAfter {
		months.swept = now
		for id, month := range months.tenants {
			if now.Sub(month.seen) > monthForgottenAfter {
				delete(months.tenants, id)
			}
		}
	}
	month := months.tenants[tenantID]
	if month == nil {
		month = &tenantMonth{}
		months.tenants[tenantID] = month
	}
	month.seen = now
	return month
}

// started adds a run this process started, if it is known how many there are.
func (months *monthlyRuns) started(tenantID string) {
	months.mu.Lock()
	month := months.tenants[tenantID]
	months.mu.Unlock()
	if month == nil {
		return
	}
	month.mu.Lock()
	month.since++
	month.mu.Unlock()
}

// AdmitMonth answers with an *execution.MonthlyLimitError once tenantID has used
// its runs for the month, and otherwise with nil. When they cannot be counted the
// last count stands, and without one there is no limit: a tenant does not lose
// runs to a database that was busy.
func (service *Service) AdmitMonth(ctx context.Context, tenantID string) error {
	limit := service.monthlyLimit(ctx, tenantID)
	if limit <= 0 {
		return nil
	}
	now := service.clock()
	start, next := execution.MonthOf(now)
	month := service.months.of(tenantID, now)
	if answers, known := month.enough(start, now, limit); !answers {
		// While one counts again, the others go by the last count unless they
		// would be refused.
		if !known {
			month.counting.Lock()
		} else if !month.counting.TryLock() {
			return nil
		}
		if answers, _ := month.enough(start, now, limit); !answers {
			service.countMonth(ctx, tenantID, month, now)
		}
		month.counting.Unlock()
	}
	month.mu.Lock()
	defer month.mu.Unlock()
	if month.counted < limit {
		return nil
	}
	if !month.told.Equal(start) {
		month.told = start
		service.log.Warn("a workspace has used its runs for the month; its workflows start again next month, or once its limit is raised",
			"tenant", tenantID, "limit", limit, "used", month.counted, "until", next, "setting", "limits.maxExecutionsPerMonth")
	}
	return &execution.MonthlyLimitError{MonthlyRuns: execution.MonthlyRuns{Limit: limit, Used: month.counted, ResetsAt: next}}
}

// countMonth counts the tenant's runs. Those this process starts meanwhile stay
// added, whether or not they are in the count.
func (service *Service) countMonth(ctx context.Context, tenantID string, month *tenantMonth, now time.Time) {
	month.mu.Lock()
	before := month.since
	month.mu.Unlock()
	counted, err := service.executions.(monthRunCounter).RunsInMonth(ctx, repository.TenantScope{ID: tenantID}, now)
	month.mu.Lock()
	defer month.mu.Unlock()
	switch {
	case err == nil:
		month.asked, month.counted, month.since = now, counted, month.since-before
	case ctx.Err() == nil:
		month.asked = now
		service.log.Warn("a workspace's runs of the month could not be counted; the last count stands", "tenant", tenantID, "error", err)
	}
	// Otherwise the caller left, and whoever asks next counts.
}

// NoteRunOfMonth adds a run that counts towards the tenant's month and that this
// Service did not start itself.
func (service *Service) NoteRunOfMonth(tenantID string) { service.months.started(tenantID) }

// monthlyLimit is how many runs a month the tenant may have, 0 for any number.
func (service *Service) monthlyLimit(ctx context.Context, tenantID string) int64 {
	if service.runsPerMonth == nil {
		return 0
	}
	if _, counts := service.executions.(monthRunCounter); !counts {
		return 0
	}
	return int64(service.runsPerMonth(ctx, tenantID))
}

// MonthlyRuns is how many of its runs of this month the tenant has used, counted
// now, and nil for a tenant without a limit.
func (service *Service) MonthlyRuns(ctx context.Context, tenantID string) (*execution.MonthlyRuns, error) {
	limit := service.monthlyLimit(ctx, tenantID)
	if limit <= 0 {
		return nil, nil
	}
	now := service.clock()
	used, err := service.executions.(monthRunCounter).RunsInMonth(ctx, repository.TenantScope{ID: tenantID}, now)
	if err != nil {
		return nil, err
	}
	_, next := execution.MonthOf(now)
	return &execution.MonthlyRuns{Limit: limit, Used: used, ResetsAt: next}, nil
}

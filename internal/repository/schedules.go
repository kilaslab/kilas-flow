package repository

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ErrNeverFires reports a cron expression with no future occurrence — a
// calendar date that never exists, such as "0 0 31 2 *" (February 31st).
// robfig/cron searches five years ahead before giving up and returns the zero
// time rather than an error, and it lives here (not in the scheduler package,
// which imports this one) so ClaimDue can tell it apart from a genuine
// failure without an import cycle.
var ErrNeverFires = errors.New("this cron never fires")

// Schedule is one cron schedule bound to a workflow.
type Schedule struct {
	ID         string
	TenantID   string
	WorkflowID string
	NodeID     string
	// IntervalIndex names which of the trigger node's intervals this row is.
	IntervalIndex int
	Cron          string
	// Timezone is the IANA zone the cron is read in. Empty means UTC.
	Timezone string
	// Every is 2 or more for a rule that leaves out some of what its expression
	// matches, which no cron can say: it runs in one of that many weeks, days,
	// months or hours, counted from its last run. See CountedIn.
	Every     int
	Active    bool
	LastRunAt *time.Time
	NextRunAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ScheduleTrigger is one interval of one Schedule Trigger node, as an
// activation needs to store it.
//
// One of these per interval rather than one per node: a rule holding "every
// weekday at 09:00 and again at 17:00" is two rows, which keeps ClaimDue's
// transactional claim exactly as it was — one row, one NextRunAt, one advance.
type ScheduleTrigger struct {
	NodeID        string
	IntervalIndex int
	Cron          string
	// Timezone is the IANA zone the cron is read in. Empty means UTC.
	Timezone string
	// Every is how many of what the cron counts in lie between two runs; 0 and 1
	// are all of them.
	Every int
}

// ScheduleExtractor pulls the schedule triggers out of a document.
//
// Injected for the same reason WebhookExtractor is: the repository stays free
// of node-type knowledge, while the rows still land inside the activation
// transaction, so there is never a moment where a workflow is active and its
// schedule does not exist.
type ScheduleExtractor func(workflow.Document) []ScheduleTrigger

// DueSchedule pairs a due schedule with the workflow revision it must run.
type DueSchedule struct {
	Schedule          Schedule
	WorkflowVersionID string
}

// ScheduleRepository persists cron schedules and hands out due work.
type ScheduleRepository interface {
	Create(context.Context, TenantScope, Schedule) (Schedule, error)
	Update(context.Context, TenantScope, string, Schedule) (Schedule, error)
	List(context.Context, TenantScope) ([]Schedule, error)
	// ListPage is the bounded listing the API serves, so one request cannot
	// return every schedule a tenant owns.
	ListPage(context.Context, TenantScope, ScheduleFilter) (SchedulePage, error)
	Delete(context.Context, TenantScope, string) error
	// ClaimDue atomically claims schedules due at or before now and advances
	// their next run, so one due time produces exactly one execution.
	ClaimDue(ctx context.Context, now time.Time, next func(cron string, after time.Time) (time.Time, error)) ([]DueSchedule, error)
}

// GORMScheduleStore is the GORM implementation of ScheduleRepository.
type GORMScheduleStore struct {
	db      *gorm.DB
	extract ScheduleExtractor
	next    func(string, time.Time) (time.Time, error)
}

var _ ScheduleRepository = (*GORMScheduleStore)(nil)

// NewScheduleStore constructs the schedule persistence boundary.
func NewScheduleStore(db *gorm.DB) *GORMScheduleStore {
	return &GORMScheduleStore{db: db}
}

// WithTriggers lets the store read the rule of a row that was written before
// rows said what their rule leaves out, and find the next run of such a rule
// when it is updated. Without it such a row goes on running every week.
func (store *GORMScheduleStore) WithTriggers(extract ScheduleExtractor, next func(string, time.Time) (time.Time, error)) *GORMScheduleStore {
	store.extract, store.next = extract, next
	return store
}

// Create stores a schedule and computes its first due time.
func (store *GORMScheduleStore) Create(ctx context.Context, tenant TenantScope, schedule Schedule) (Schedule, error) {
	if err := tenant.validate(); err != nil {
		return Schedule{}, err
	}
	if schedule.WorkflowID == "" || strings.TrimSpace(schedule.Cron) == "" {
		return Schedule{}, fmt.Errorf("schedule workflow and cron expression are required")
	}
	id, err := workflow.NewID("sched")
	if err != nil {
		return Schedule{}, err
	}
	now := time.Now().UTC()
	model := scheduleModel{
		ID: id, TenantID: tenant.ID, WorkflowID: schedule.WorkflowID, NodeID: schedule.NodeID,
		IntervalIndex: schedule.IntervalIndex,
		Cron:          strings.TrimSpace(schedule.Cron), Timezone: strings.TrimSpace(schedule.Timezone),
		Every:  leavesNoneOut,
		Active: schedule.Active, NextRunAt: schedule.NextRunAt, CreatedAt: now, UpdatedAt: now,
	}
	if err := store.db.WithContext(ctx).Create(&model).Error; err != nil {
		return Schedule{}, fmt.Errorf("create schedule: %w", err)
	}
	return scheduleFromModel(model), nil
}

// Update replaces a schedule's cron, activation, and next due time.
func (store *GORMScheduleStore) Update(ctx context.Context, tenant TenantScope, scheduleID string, schedule Schedule) (Schedule, error) {
	if err := tenant.validate(); err != nil {
		return Schedule{}, err
	}
	var model scheduleModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant.ID, scheduleID).First(&model).Error; err != nil {
		return Schedule{}, mapNotFound(err, "schedule")
	}
	if cron := strings.TrimSpace(schedule.Cron); cron != "" {
		if cron != model.Cron && cron != scheduleSpec(model.Cron, model.Timezone) {
			// Another rule than the one whose runs were counted.
			model.Every = leavesNoneOut
		}
		model.Cron = cron
	}
	model.Timezone = strings.TrimSpace(schedule.Timezone)
	model.Active = schedule.Active
	model.NextRunAt = schedule.NextRunAt
	model.UpdatedAt = time.Now().UTC()
	if model.Every > leavesNoneOut && model.NextRunAt != nil && store.next != nil {
		// The caller knows the expression, not what is left out of it.
		counted, err := nextCounted(store.next, scheduleSpec(model.Cron, model.Timezone), model.Every, model.LastRunAt, model.UpdatedAt)
		if err != nil {
			return Schedule{}, fmt.Errorf("update schedule: %w", err)
		}
		model.NextRunAt = &counted
	}
	if err := store.db.WithContext(ctx).Save(&model).Error; err != nil {
		return Schedule{}, fmt.Errorf("update schedule: %w", err)
	}
	return scheduleFromModel(model), nil
}

// List returns every schedule in the tenant.
//
// Unbounded on purpose, and kept for the in-process callers that genuinely want
// the whole set — the scheduler's own tests list the table to assert what
// activation and deletion wrote. The HTTP listing is ListPage: a request from a
// browser must not be able to ask for every row a tenant owns (BUG-fv5fer).
func (store *GORMScheduleStore) List(ctx context.Context, tenant TenantScope) ([]Schedule, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	var models []scheduleModel
	if err := store.db.WithContext(ctx).Where("tenant_id = ?", tenant.ID).Order("created_at ASC, id ASC").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	schedules := make([]Schedule, 0, len(models))
	for _, model := range models {
		schedules = append(schedules, scheduleFromModel(model))
	}
	return schedules, nil
}

// DefaultSchedulePageSize and MaxSchedulePageSize bound the schedules listing.
const (
	DefaultSchedulePageSize = 100
	MaxSchedulePageSize     = 500
)

// ScheduleFilter narrows a schedule listing. The zero value returns the first
// page.
type ScheduleFilter struct {
	Limit int
	// Cursor continues a previous listing. It is opaque to callers; only
	// ListPage may construct one.
	Cursor string
}

// SchedulePage is one page of schedules in creation order with the cursor for
// the next.
type SchedulePage struct {
	Schedules  []Schedule
	NextCursor string
}

// ListPage returns one page of schedules, oldest first.
//
// The order is the one List has always used — created_at ascending, the order a
// person reads a list they built over time — with id as the tiebreaker, because
// several schedules are created inside the same millisecond when a workflow is
// activated with several intervals and the dashboard still has to page through
// them without repeating or skipping a row.
func (store *GORMScheduleStore) ListPage(ctx context.Context, tenant TenantScope, filter ScheduleFilter) (SchedulePage, error) {
	if err := tenant.validate(); err != nil {
		return SchedulePage{}, err
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultSchedulePageSize
	}
	if limit > MaxSchedulePageSize {
		limit = MaxSchedulePageSize
	}

	query := store.db.WithContext(ctx).Model(&scheduleModel{}).Where("tenant_id = ?", tenant.ID)
	if filter.Cursor != "" {
		createdAt, id, err := decodeScheduleCursor(filter.Cursor)
		if err != nil {
			return SchedulePage{}, err
		}
		query = query.Where("(created_at > ?) OR (created_at = ? AND id > ?)", createdAt, createdAt, id)
	}

	// Read one extra row to learn whether another page exists without a second
	// COUNT over the same predicate.
	var models []scheduleModel
	if err := query.Order("created_at ASC, id ASC").Limit(limit + 1).Find(&models).Error; err != nil {
		return SchedulePage{}, fmt.Errorf("list schedules: %w", err)
	}

	page := SchedulePage{Schedules: make([]Schedule, 0, limit)}
	if len(models) > limit {
		last := models[limit-1]
		page.NextCursor = encodeScheduleCursor(last.CreatedAt, last.ID)
		models = models[:limit]
	}
	for _, model := range models {
		page.Schedules = append(page.Schedules, scheduleFromModel(model))
	}
	return page, nil
}

// encodeScheduleCursor pins the last (created_at, id) pair seen, keeping the
// zone the row was read in.
//
// The zone is carried rather than normalised to UTC because created_at is
// stamped by Create with time.Now() — local — and the SQLite driver renders a
// bound time.Time with that value's own offset. A UTC cursor would bind
// "2026-09-20 00:38:17Z" against a stored "2026-09-20 07:38:17+07:00" and match
// nothing, so the second page would come back empty (BUG-fv5fer, the same trap
// the workflow listing hit). This way the bound value is the text the column
// holds, which is what ORDER BY itself compares.
func encodeScheduleCursor(createdAt time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdAt.Format(time.RFC3339Nano) + "\x00" + id))
}

// decodeScheduleCursor inverts encodeScheduleCursor. A cursor this store did
// not issue is ErrInvalidCursor, which the API answers as a 400 rather than
// paging from a position nobody handed out.
func decodeScheduleCursor(cursor string) (time.Time, string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("%w: schedule cursor is malformed", ErrInvalidCursor)
	}
	timestamp, id, found := strings.Cut(string(decoded), "\x00")
	if !found || id == "" {
		return time.Time{}, "", fmt.Errorf("%w: schedule cursor is malformed", ErrInvalidCursor)
	}
	createdAt, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("%w: schedule cursor is malformed", ErrInvalidCursor)
	}
	return createdAt, id, nil
}

// Delete removes a schedule.
func (store *GORMScheduleStore) Delete(ctx context.Context, tenant TenantScope, scheduleID string) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	result := store.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant.ID, scheduleID).Delete(&scheduleModel{})
	if result.Error != nil {
		return fmt.Errorf("delete schedule: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w: schedule", ErrNotFound)
	}
	return nil
}

// maximumCatchUpSteps bounds how far ClaimDue will skip forward over
// occurrences that are already past.
//
// A bound rather than a loop to completion: a one-second schedule and a week of
// downtime is six hundred thousand steps. Past it the next occurrence is counted
// from now, as the poller does.
const maximumCatchUpSteps = 512

// dueAfter is when a schedule that was due at dueAt runs next.
//
// It skips past anything already in the past. A schedule finer than the
// scheduler's tick, or one whose process was down for a day, would otherwise
// accumulate a backlog and spend hours firing stale occurrences — which is never
// what "every five minutes" meant. One run now, then the ordinary cadence.
func dueAfter(next func(string, time.Time) (time.Time, error), spec string, dueAt, now time.Time) (time.Time, error) {
	following, err := next(spec, dueAt)
	for guard := 0; err == nil && guard < maximumCatchUpSteps && !following.After(now); guard++ {
		following, err = next(spec, following)
	}
	if err == nil && !following.After(now) {
		// Left in the past, it would be due again on the next tick, and one
		// outage would start a run for every 512 it skipped.
		following, err = next(spec, now)
	}
	return following, err
}

// ClaimDue advances every due schedule and returns what to run.
//
// A schedule whose next run can't be counted stays as it is, and the error says
// which. The others are claimed and returned beside that error.
//
// The read, the due check, and the advance all happen inside one transaction
// holding a row lock, so a due time fires exactly once even if two ticks
// overlap. The next run is computed from the due time rather than from now, so
// a slow tick cannot make a schedule drift later and later.
//
// The row lock reaches PostgreSQL as FOR UPDATE and never reaches SQLite at
// all: the glebarez driver drops clause.Locking silently, so there this is a
// plain SELECT and overlapping ticks are serialized by the single-writer
// SQLite pool database.Open configures instead.
//
// A tenant gets no more than SchedulesPerClaim of them, and its others stay due for
// the next claim. Whoever claims queues the runs one after another, so without a
// bound one workflow with ten thousand intervals held up everybody's schedules for
// minutes.
func (store *GORMScheduleStore) ClaimDue(ctx context.Context, now time.Time, next func(string, time.Time) (time.Time, error)) ([]DueSchedule, error) {
	if next == nil {
		return nil, fmt.Errorf("schedule next-run function is required")
	}
	now = now.UTC()
	claimed := make([]DueSchedule, 0, 4)
	var failed []error

	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var models []scheduleModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("active = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now).
			Order("next_run_at ASC, id ASC").Find(&models).Error; err != nil {
			return fmt.Errorf("find due schedules: %w", err)
		}
		// deactivate clears a schedule's due time so it stops being claimed.
		// Three unrelated discoveries all end here: the workflow it belongs to
		// is gone, its stored due time is the zero value, or its cron has no
		// occurrence left to compute. Each caller keeps its own wrap message,
		// since the three are different findings even though the repair is
		// identical.
		deactivate := func(scheduleID string) error {
			return tx.Model(&scheduleModel{}).Where("id = ?", scheduleID).
				Updates(map[string]any{"active": false, "next_run_at": nil, "updated_at": now}).Error
		}
		ofTenant := map[string]int{}
		for _, model := range models {
			if ofTenant[model.TenantID] == SchedulesPerClaim {
				continue
			}
			var err error
			var parent workflowModel
			if err := tx.Where("tenant_id = ? AND id = ? AND active = ?", model.TenantID, model.WorkflowID, true).First(&parent).Error; err != nil {
				// The workflow was deactivated or deleted. Deactivate the
				// schedule rather than retrying a run that can never succeed.
				if err := deactivate(model.ID); err != nil {
					return fmt.Errorf("deactivate orphaned schedule: %w", err)
				}
				continue
			}
			dueAt := *model.NextRunAt
			if dueAt.IsZero() {
				// A row written before Next refused an impossible cron: the
				// zero time always satisfied "due", which is how BUG-g7ffj1
				// fired on every tick. Repairing it here needs no migration —
				// the next claim to see the row fixes it.
				if err := deactivate(model.ID); err != nil {
					return fmt.Errorf("deactivate schedule %q with a zero due time: %w", model.ID, err)
				}
				continue
			}
			// The zone is applied here rather than stored in the expression,
			// so `0 9 * * *` still reads back as the user wrote it while
			// meaning nine in the morning where they are.
			spec := scheduleSpec(model.Cron, model.Timezone)
			learned := model.Every == everyUnknown
			if learned {
				if model.Every, err = store.everyOf(tx, model, parent); err != nil {
					return err
				}
			}
			// A due time to leave out is moved on from without a run. It was written
			// before the row knew what its rule leaves out.
			leftOut := learned && leavesOut(spec, model.Every, model.LastRunAt, dueAt)
			counted := &dueAt
			if leftOut {
				counted = model.LastRunAt
			}
			next := func(spec string, after time.Time) (time.Time, error) {
				return nextCounted(next, spec, model.Every, counted, after)
			}
			following, err := dueAfter(next, spec, dueAt, now)
			if errors.Is(err, ErrNeverFires) {
				// The cron matched dueAt but has no occurrence after it — the
				// same "never fires" fact Next now refuses at save time, just
				// discovered late for a row that predates that refusal. One
				// bad row must not abort every other schedule's claim, so it
				// is repaired and skipped rather than returned as an error.
				if err := deactivate(model.ID); err != nil {
					return fmt.Errorf("deactivate schedule %q that will never fire again: %w", model.ID, err)
				}
				continue
			}
			if err != nil {
				// What can't be counted, such as a zone that this machine does not
				// know, is this schedule's trouble. The others go on.
				failed = append(failed, fmt.Errorf("schedule %q cron: %w", model.ID, err))
				continue
			}
			if err := tx.Model(&scheduleModel{}).Where("id = ?", model.ID).
				Updates(map[string]any{"weeks": model.Every, "last_run_at": counted, "next_run_at": following, "updated_at": now}).Error; err != nil {
				return fmt.Errorf("advance schedule: %w", err)
			}
			if leftOut {
				continue
			}
			model.LastRunAt = &dueAt
			model.NextRunAt = &following
			versionID := ""
			if parent.ActiveVersionID != nil {
				versionID = *parent.ActiveVersionID
			}
			ofTenant[model.TenantID]++
			claimed = append(claimed, DueSchedule{Schedule: scheduleFromModel(model), WorkflowVersionID: versionID})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, errors.Join(failed...)
}

// syncSchedules makes a workflow's schedule rows match its document.
//
// Rows are replaced rather than reconciled in place. A schedule's identity is
// its node and interval index, and both can move when a rule is edited — an
// interval deleted from the middle renumbers everything after it — so matching
// old rows to new ones would be guesswork. A re-activated schedule starts from
// its next occurrence, which is the same answer a user gets from any cron daemon
// after a restart.
//
// The one thing carried over is when a rule that leaves runs out last ran.
// Without it every publish would begin the count again, and a payment made this
// Monday would be made again the next.
//
// owned holds the triggers whose rows go: those of the version that was live
// until now, and this one's that are switched off. A schedule made over the API
// belongs to neither and stays.
func syncSchedules(tx *gorm.DB, tenantID, workflowID string, document workflow.Document, triggers, owned []ScheduleTrigger, next func(string, time.Time) (time.Time, error)) error {
	lastRuns, err := lastRunsByUnit(tx, tenantID, workflowID)
	if err != nil {
		return err
	}
	nodeIDs := make([]string, 0, len(document.Nodes))
	for _, node := range document.Nodes {
		nodeIDs = append(nodeIDs, node.ID)
	}
	// Also what an earlier version left behind: a rule that leaves runs out,
	// which the API can't make, and a row of a node that is gone.
	leftBehind := tx.Where("weeks > ?", leavesNoneOut).Or(tx.Where("node_id <> '' AND node_id NOT IN ?", nodeIDs))
	if err := removeSchedules(tx, tenantID, workflowID,
		tx.Where("node_id IN ?", triggerNodes(triggers, owned)).Or(leftBehind)); err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, trigger := range triggers {
		if strings.TrimSpace(trigger.Cron) == "" {
			continue
		}
		every := max(trigger.Every, leavesNoneOut)
		var lastRunAt *time.Time
		if every > leavesNoneOut {
			lastRunAt = lastRuns[scheduleKey{trigger.NodeID, trigger.IntervalIndex, CountedIn(trigger.Cron)}]
		}
		firstRun, err := nextCounted(next, scheduleSpec(trigger.Cron, trigger.Timezone), every, lastRunAt, now)
		if err != nil {
			return fmt.Errorf("schedule for node %q: %w", trigger.NodeID, err)
		}
		id, err := workflow.NewID("sched")
		if err != nil {
			return err
		}
		row := scheduleModel{
			ID: id, TenantID: tenantID, WorkflowID: workflowID, NodeID: trigger.NodeID,
			IntervalIndex: trigger.IntervalIndex, Cron: trigger.Cron, Timezone: trigger.Timezone, Every: every,
			Active: true, LastRunAt: lastRunAt, NextRunAt: &firstRun, CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("create schedule for node %q: %w", trigger.NodeID, err)
		}
	}
	return nil
}

// MaxWorkflowSchedules is how many times of their own the Schedule Triggers of one
// workflow may hold together. Each is a row that is claimed, run and moved on by
// itself, so a generated workflow with thousands would keep the queue to itself.
const MaxWorkflowSchedules = 100

// scheduleLimitProblem refuses a workflow with more schedules than that. live is
// what the version that is on now has: one that is over already may go on, with no
// more than it has.
func scheduleLimitProblem(document workflow.Document, triggers, live []ScheduleTrigger) error {
	if len(triggers) <= max(MaxWorkflowSchedules, len(live)) {
		return nil
	}
	last := triggers[len(triggers)-1].NodeID
	problem := workflow.ValidationError{
		Code: workflow.ErrorInvalidConfig, Path: "/nodes", NodeID: last,
		Message: fmt.Sprintf("this workflow has %d schedule intervals and may have %d: use fewer, or one cron expression for several times", len(triggers), MaxWorkflowSchedules),
	}
	for index, node := range document.Nodes {
		if node.ID == last {
			problem.Path = fmt.Sprintf("/nodes/%d/parameters/rule", index)
		}
	}
	return &workflow.ValidationErrors{Issues: []workflow.ValidationError{problem}}
}

// removeSchedules drops a workflow's rows that match.
func removeSchedules(tx *gorm.DB, tenantID, workflowID string, which *gorm.DB) error {
	if err := tx.Where("tenant_id = ? AND workflow_id = ?", tenantID, workflowID).Where(which).
		Delete(&scheduleModel{}).Error; err != nil {
		return fmt.Errorf("clear schedules: %w", err)
	}
	return nil
}

func triggerNodes(lists ...[]ScheduleTrigger) []string {
	nodeIDs := []string{}
	for _, triggers := range lists {
		for _, trigger := range triggers {
			nodeIDs = append(nodeIDs, trigger.NodeID)
		}
	}
	return nodeIDs
}

// pauseSchedules takes the schedules of a workflow's own triggers away while it
// is off.
//
// A rule that leaves runs out keeps its row, switched off, when it has run:
// switching the workflow off and on again must not make it run early.
func pauseSchedules(tx *gorm.DB, tenantID, workflowID string, triggers []ScheduleTrigger) error {
	for _, trigger := range triggers {
		if trigger.Every <= leavesNoneOut {
			continue
		}
		// The row may be from before rows knew what their rule leaves out.
		if err := tx.Model(&scheduleModel{}).
			Where("tenant_id = ? AND workflow_id = ? AND node_id = ? AND interval_index = ?", tenantID, workflowID, trigger.NodeID, trigger.IntervalIndex).
			Update("weeks", trigger.Every).Error; err != nil {
			return fmt.Errorf("pause schedules: %w", err)
		}
	}
	if err := tx.Model(&scheduleModel{}).
		Where("tenant_id = ? AND workflow_id = ? AND weeks > ? AND last_run_at IS NOT NULL", tenantID, workflowID, leavesNoneOut).
		Updates(map[string]any{"active": false, "next_run_at": nil, "updated_at": time.Now().UTC()}).Error; err != nil {
		return fmt.Errorf("pause schedules: %w", err)
	}
	return removeSchedules(tx, tenantID, workflowID,
		tx.Where("node_id IN ? AND (weeks <= ? OR last_run_at IS NULL)", triggerNodes(triggers), leavesNoneOut))
}

// SchedulesPerClaim is how many due schedules of one tenant ClaimDue takes at once.
const SchedulesPerClaim = 50

func scheduleFromModel(model scheduleModel) Schedule {
	return Schedule{
		ID: model.ID, TenantID: model.TenantID, WorkflowID: model.WorkflowID, NodeID: model.NodeID,
		IntervalIndex: model.IntervalIndex, Cron: model.Cron, Timezone: model.Timezone, Every: model.Every,
		Active: model.Active, LastRunAt: model.LastRunAt, NextRunAt: model.NextRunAt,
		CreatedAt: model.CreatedAt, UpdatedAt: model.UpdatedAt,
	}
}

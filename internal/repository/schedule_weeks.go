package repository

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What scheduleModel.Weeks says besides a number of weeks to count in.
const (
	// weeksUnknown is a row from before the column. Its rule may leave weeks
	// out, so the document is read once to find out.
	weeksUnknown = 0
	everyWeek    = 1
)

// scheduleSpec is an expression with the zone it is read in, as the scheduler's
// Next takes it. A zone the expression already names stays.
func scheduleSpec(cron, zone string) string {
	if zone == "" {
		return cron
	}
	return "TZ=" + zone + " " + cron
}

// specZone is the zone a spec names in front, and UTC without one.
func specZone(spec string) *time.Location {
	first, _, _ := strings.Cut(strings.TrimSpace(spec), " ")
	for _, prefix := range []string{"TZ=", "CRON_TZ="} {
		if name, named := strings.CutPrefix(first, prefix); named {
			if zone, err := time.LoadLocation(name); err == nil {
				return zone
			}
		}
	}
	return time.UTC
}

// weekOf numbers the week an instant lies in on a clock in zone. Weeks begin on
// Sunday, as the weekdays of a rule do.
func weekOf(at time.Time, zone *time.Location) int {
	year, month, day := at.In(zone).Date()
	days := int(time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix() / (24 * 60 * 60))
	// Day 3 is Sunday 4 January 1970.
	return (days - 3 + 7) / 7
}

// leavesOut reports a due time in a week the rule leaves out. A rule that has
// never run leaves out none: its first week is the one the others count from.
func leavesOut(spec string, weeks int, lastRunAt *time.Time, dueAt time.Time) bool {
	if weeks <= everyWeek || lastRunAt == nil {
		return false
	}
	zone := specZone(spec)
	return (weekOf(dueAt, zone)-weekOf(*lastRunAt, zone))%weeks != 0
}

// nextInWeeks is next for a rule that runs in one week of weeks, counted from
// the week of lastRunAt. Every day the rule names in such a week is a run.
func nextInWeeks(next func(string, time.Time) (time.Time, error), spec string, weeks int, lastRunAt *time.Time, after time.Time) (time.Time, error) {
	candidate, err := next(spec, after)
	// Once from the week that was found to the week that counts. The second turn
	// is for an expression that has no run in that one.
	for attempt := 0; err == nil && attempt < 2 && leavesOut(spec, weeks, lastRunAt, candidate); attempt++ {
		zone := specZone(spec)
		behind := (weekOf(candidate, zone) - weekOf(*lastRunAt, zone)) % weeks
		if behind < 0 {
			behind += weeks
		}
		local := candidate.In(zone)
		sunday := time.Date(local.Year(), local.Month(), local.Day()-int(local.Weekday())+7*(weeks-behind), 0, 0, 0, 0, zone)
		candidate, err = next(spec, sunday.Add(-time.Nanosecond))
	}
	return candidate, err
}

// weeksOf finds how many weeks the rule of a row from before the column asks
// for. Until then "every 2 weeks" ran every week.
func (store *GORMScheduleStore) weeksOf(tx *gorm.DB, model scheduleModel, parent workflowModel) (int, error) {
	// Only a rule in weeks leaves weeks out, and it always names its days, so
	// the document of a schedule that names none need not be read.
	if store.extract == nil || parent.ActiveVersionID == nil || !namesWeekdays(model.Cron) {
		return everyWeek, nil
	}
	var version workflowVersionModel
	err := tx.Where("tenant_id = ? AND id = ?", model.TenantID, *parent.ActiveVersionID).First(&version).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return everyWeek, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read the rule of schedule %q: %w", model.ID, err)
	}
	stored, err := versionFromModel(version)
	if err != nil {
		// Its run will say what is wrong with the document. Here it must not hold
		// up every other schedule that is due.
		return everyWeek, nil
	}
	for _, trigger := range store.extract(stored.Document) {
		if trigger.NodeID == model.NodeID && trigger.IntervalIndex == model.IntervalIndex && trigger.Cron == model.Cron {
			return max(trigger.Weeks, everyWeek), nil
		}
	}
	return everyWeek, nil
}

// namesWeekdays reports an expression whose last field, the days of the week,
// is not `*`.
func namesWeekdays(cron string) bool {
	fields := strings.Fields(cron)
	return len(fields) > 0 && fields[len(fields)-1] != "*"
}

type scheduleKey struct {
	nodeID        string
	intervalIndex int
}

// weeklyLastRuns is when each of a workflow's weekly rules last ran. A daily
// rule that becomes "every 2 weeks" counts from its next run instead: that it
// ran this morning says nothing about which Monday was meant.
func weeklyLastRuns(tx *gorm.DB, tenantID, workflowID string) (map[scheduleKey]*time.Time, error) {
	var rows []scheduleModel
	if err := tx.Where("tenant_id = ? AND workflow_id = ? AND last_run_at IS NOT NULL", tenantID, workflowID).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read schedules: %w", err)
	}
	lastRuns := make(map[scheduleKey]*time.Time, len(rows))
	for _, row := range rows {
		if namesWeekdays(row.Cron) {
			lastRuns[scheduleKey{row.NodeID, row.IntervalIndex}] = row.LastRunAt
		}
	}
	return lastRuns, nil
}

// switchedOn is a document with every step on, to find the triggers among those
// that are off.
func switchedOn(document workflow.Document) workflow.Document {
	document.Nodes = slices.Clone(document.Nodes)
	for index := range document.Nodes {
		document.Nodes[index].Disabled = false
	}
	return document
}

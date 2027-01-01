package repository

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What scheduleModel.Every says besides a number to count in.
const (
	// everyUnknown is a row from before the column. Its rule may leave runs out,
	// so the document is read once to find out.
	everyUnknown  = 0
	leavesNoneOut = 1
)

// ScheduleUnit is what lies between two runs of a rule such as "every 2 weeks".
type ScheduleUnit string

const (
	CountsWeeks  ScheduleUnit = "weeks"
	CountsDays   ScheduleUnit = "days"
	CountsMonths ScheduleUnit = "months"
	CountsHours  ScheduleUnit = "hours"
	// CountsMinutes is for a number of minutes that doesn't go evenly into an hour.
	CountsMinutes ScheduleUnit = "minutes"
)

// CountedIn reads off an expression what its rule counts. A rule in weeks always
// names its weekdays, and the others have `*/N` in the field of their unit, or a
// star where the rule is every one.
func CountedIn(cron string) ScheduleUnit {
	fields := strings.Fields(cron)
	if len(fields) < 5 {
		return ""
	}
	fields = fields[len(fields)-5:]
	star := func(field int) bool { return strings.HasPrefix(fields[field], "*") }
	switch {
	case fields[4] != "*":
		return CountsWeeks
	case !star(2):
		return CountsMonths
	case !star(1):
		return CountsDays
	case !star(0):
		return CountsHours
	case strings.HasPrefix(fields[0], "*/"):
		return CountsMinutes
	}
	return ""
}

// everyOne is the expression with a star for its `*/N`: each day, month, hour or minute
// that the rule chooses from. The calendar can't count them for it, because `*/2` begins
// again on the first of a month.
func everyOne(spec string) string {
	fields := strings.Fields(spec)
	for index, field := range fields {
		if strings.HasPrefix(field, "*/") {
			fields[index] = "*"
		}
	}
	return strings.Join(fields, " ")
}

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
	// Day 3 is Sunday 4 January 1970.
	return (dayOf(at, zone) - 3 + 7) / 7
}

// dayOf numbers the day an instant lies in on a clock in zone.
func dayOf(at time.Time, zone *time.Location) int {
	year, month, day := at.In(zone).Date()
	return int(time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix() / (24 * 60 * 60))
}

// unitsBetween is how many weeks, days, months, hours or minutes lie between two instants on
// a clock in zone. Weeks begin on Sunday, and days at midnight.
func unitsBetween(unit ScheduleUnit, from, to time.Time, zone *time.Location) int {
	switch unit {
	case CountsWeeks:
		return weekOf(to, zone) - weekOf(from, zone)
	case CountsDays:
		return dayOf(to, zone) - dayOf(from, zone)
	case CountsMonths:
		from, to = from.In(zone), to.In(zone)
		return 12*(to.Year()-from.Year()) + int(to.Month()) - int(from.Month())
	case CountsMinutes:
		return int(math.Round(to.Sub(from).Minutes()))
	default:
		return int(math.Round(to.Sub(from).Hours()))
	}
}

// leavesOut reports a due time in a week, a day, a month, an hour or a minute the rule
// leaves out. A rule that has never run leaves out none: its first run is the one the others
// count from.
func leavesOut(spec string, every int, lastRunAt *time.Time, dueAt time.Time) bool {
	if every <= leavesNoneOut || lastRunAt == nil {
		return false
	}
	unit := CountedIn(spec)
	between := unitsBetween(unit, *lastRunAt, dueAt, specZone(spec))
	// Only a week has several runs. A rule in days that ran at nine and is changed
	// to eleven has run today.
	return between%every != 0 || between == 0 && unit != CountsWeeks
}

// nextCounted is next for a rule that runs in one of so many weeks, days, months, hours
// or minutes, counted from lastRunAt. Every day a rule in weeks names is a run.
func nextCounted(next func(string, time.Time) (time.Time, error), spec string, every int, lastRunAt *time.Time, after time.Time) (time.Time, error) {
	if every <= leavesNoneOut {
		return next(spec, after)
	}
	unit, zone := CountedIn(spec), specZone(spec)
	rule := spec
	spec = everyOne(spec)
	candidate, err := next(spec, after)
	// Once from the one that was found to the one that counts. The second turn is
	// for an expression that has no run in that one.
	for attempt := 0; err == nil && attempt < 2 && leavesOut(rule, every, lastRunAt, candidate); attempt++ {
		ahead := every - unitsBetween(unit, *lastRunAt, candidate, zone)%every
		if ahead > every {
			ahead -= every
		}
		local := candidate.In(zone)
		var begins time.Time
		switch unit {
		case CountsWeeks:
			begins = time.Date(local.Year(), local.Month(), local.Day()-int(local.Weekday())+7*ahead, 0, 0, 0, 0, zone)
		case CountsDays:
			begins = time.Date(local.Year(), local.Month(), local.Day()+ahead, 0, 0, 0, 0, zone)
		case CountsMonths:
			// A month without the day of the rule is passed over, and the next one
			// that has it is the run. Looking for one of the months that count could
			// take years: every fifth from a 31st is a short one six times over.
			return next(spec, time.Date(local.Year(), local.Month()+time.Month(ahead), 1, 0, 0, 0, 0, zone).Add(-time.Nanosecond))
		case CountsMinutes:
			begins = candidate.Add(time.Duration(ahead) * time.Minute)
		default:
			begins = candidate.Add(time.Duration(ahead)*time.Hour - time.Minute)
		}
		candidate, err = next(spec, begins.Add(-time.Nanosecond))
	}
	return candidate, err
}

// everyOf finds what the rule of a row from before the column asks for. Until then
// "every 2 weeks" ran every week, and "every 2 days" began again on the first.
func (store *GORMScheduleStore) everyOf(tx *gorm.DB, model scheduleModel, parent workflowModel) (int, error) {
	// The document of a schedule that names no weekday and has no `*/N` need not be
	// read: nothing is left out.
	if store.extract == nil || parent.ActiveVersionID == nil || CountedIn(model.Cron) != CountsWeeks && !strings.Contains(model.Cron, "*/") {
		return leavesNoneOut, nil
	}
	var version workflowVersionModel
	err := tx.Where("tenant_id = ? AND id = ?", model.TenantID, *parent.ActiveVersionID).First(&version).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return leavesNoneOut, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read the rule of schedule %q: %w", model.ID, err)
	}
	stored, err := versionFromModel(version)
	if err != nil {
		// Its run will say what is wrong with the document. Here it must not hold
		// up every other schedule that is due.
		return leavesNoneOut, nil
	}
	for _, trigger := range store.extract(stored.Document) {
		if trigger.NodeID == model.NodeID && trigger.IntervalIndex == model.IntervalIndex && trigger.Cron == model.Cron {
			return max(trigger.Every, leavesNoneOut), nil
		}
	}
	return leavesNoneOut, nil
}

type scheduleKey struct {
	nodeID        string
	intervalIndex int
	unit          ScheduleUnit
}

// lastRunsByUnit is when each of a workflow's rules last ran. A daily rule that becomes
// "every 2 weeks" counts from its next run instead: that it ran this morning says
// nothing about which Monday was meant.
func lastRunsByUnit(tx *gorm.DB, tenantID, workflowID string) (map[scheduleKey]*time.Time, error) {
	var rows []scheduleModel
	if err := tx.Where("tenant_id = ? AND workflow_id = ? AND last_run_at IS NOT NULL", tenantID, workflowID).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read schedules: %w", err)
	}
	lastRuns := make(map[scheduleKey]*time.Time, len(rows))
	for _, row := range rows {
		lastRuns[scheduleKey{row.NodeID, row.IntervalIndex, CountedIn(row.Cron)}] = row.LastRunAt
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

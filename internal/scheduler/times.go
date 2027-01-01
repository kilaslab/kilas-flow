package scheduler

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The modes of n8n's trigger times: the list a polling trigger keeps under
// `pollTimes.item` and the legacy Cron node under `triggerTimes.item`.
const (
	ModeEveryMinute = "everyMinute"
	ModeEveryHour   = "everyHour"
	ModeEveryDay    = "everyDay"
	ModeEveryWeek   = "everyWeek"
	ModeEveryMonth  = "everyMonth"
	ModeEveryX      = "everyX"
	ModeCustom      = "custom"
)

// What a trigger time means by a field it leaves out. n8n omits a field held at
// its default when it saves a workflow, so these are what an imported time ran
// with, and the editor's form shows the same ones.
const (
	DefaultTimeHour       = 14
	DefaultTimeWeekday    = 1
	DefaultTimeDayOfMonth = 1
	DefaultTimeValue      = 2
	DefaultTimeUnit       = "hours"
)

// ReadTriggerTime decodes one trigger time into a schedule interval. A time
// with no mode is every day.
//
// It refuses what it cannot read rather than guessing: an unknown mode or an
// hour that is not a number has no next occurrence anybody asked for. The
// ranges are Interval.Validate's to judge.
func ReadTriggerTime(fields map[string]any) (Interval, error) {
	var err error
	number := func(key string, fallback int) int {
		value, readErr := fixedNumber(fields, key, fallback)
		if readErr != nil && err == nil {
			err = readErr
		}
		return value
	}
	interval := Interval{}
	mode := strings.TrimSpace(text(fields["mode"]))
	switch strings.ToLower(mode) {
	case "everyminute":
		interval.Field = FieldMinutes
		interval.MinutesInterval = 1
	case "everyhour":
		interval.Field = FieldHours
		interval.HoursInterval = 1
		interval.TriggerAtMinute = number("minute", 0)
	case "", "everyday":
		interval.Field = FieldDays
		interval.DaysInterval = 1
		interval.TriggerAtHour = number("hour", DefaultTimeHour)
		interval.TriggerAtMinute = number("minute", 0)
	case "everyweek":
		interval.Field = FieldWeeks
		interval.WeeksInterval = 1
		interval.TriggerAtDay = []int{number("weekday", DefaultTimeWeekday)}
		interval.TriggerAtHour = number("hour", DefaultTimeHour)
		interval.TriggerAtMinute = number("minute", 0)
	case "everymonth":
		interval.Field = FieldMonths
		interval.MonthsInterval = 1
		interval.TriggerAtDayOfMonth = number("dayOfMonth", DefaultTimeDayOfMonth)
		interval.TriggerAtHour = number("hour", DefaultTimeHour)
		interval.TriggerAtMinute = number("minute", 0)
	case "everyx":
		value := number("value", DefaultTimeValue)
		switch unit := timeUnit(fields, DefaultTimeUnit); unit {
		case "minutes":
			interval.Field, interval.MinutesInterval = FieldMinutes, value
		case "hours":
			interval.Field, interval.HoursInterval = FieldHours, value
		default:
			return Interval{}, fmt.Errorf("unit %q is not known: use minutes or hours", unit)
		}
	case "custom":
		interval.Field = FieldCronExpression
		interval.Expression = strings.TrimSpace(text(fields["cronExpression"]))
	default:
		return Interval{}, fmt.Errorf("mode %q is not known: use %s", mode, strings.Join([]string{
			ModeEveryMinute, ModeEveryHour, ModeEveryDay, ModeEveryWeek, ModeEveryMonth, ModeEveryX,
		}, ", ")+" or "+ModeCustom)
	}
	if err != nil {
		return Interval{}, err
	}
	return interval, nil
}

func timeUnit(fields map[string]any, fallback string) string {
	unit := strings.ToLower(strings.TrimSpace(text(fields["unit"])))
	switch unit {
	case "":
		return fallback
	case "second", "minute", "hour":
		return unit + "s"
	}
	return unit
}

// fixedNumber reads a whole number a trigger needs before any run exists, so
// an expression or a fraction is refused instead of read as zero: "hour 0" is
// a real time, and not the one the author wrote.
func fixedNumber(fields map[string]any, key string, fallback int) (int, error) {
	switch value := fields[key].(type) {
	case nil:
		return fallback, nil
	case int:
		return value, nil
	case float64:
		if value == math.Trunc(value) && math.Abs(value) < 1<<53 {
			return int(value), nil
		}
	case string:
		if strings.TrimSpace(value) == "" {
			return fallback, nil
		}
		if number, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			return number, nil
		}
	}
	return 0, fmt.Errorf("%s must be a whole number, not %v", key, fields[key])
}

const (
	// MinimumPollSeconds is the shortest "every N seconds" a poll keeps.
	MinimumPollSeconds = 15
	// maximumPollInterval is a year: past it an interval says nothing useful,
	// and far past it a duration overflows.
	maximumPollInterval = 366 * 24 * time.Hour
)

// PollTimes is when a polling trigger looks: its rules, in the workflow's zone.
//
// Times of day and cron expressions are calendar schedules, read by the same
// Interval, parser and Next a Schedule Trigger uses. Every minute and every X
// count from the last poll instead, as they always have: that keeps values cron
// cannot say (every 90 minutes) and does not make every such poll on the server
// land on the same second.
type PollTimes struct {
	every []time.Duration
	crons []string
	zone  string
}

// ReadPollTimes reads a trigger's `pollTimes` parameter. None at all is every
// minute, n8n's default.
//
// The error names every rule that cannot run, and is what refuses an
// activation. The times beside it are still usable: the rules that are valid,
// or formerInterval when none is. That is what a workflow activated before
// invalid rules were refused goes on polling with, because the alternative is a
// trigger that stops with nobody watching.
func ReadPollTimes(parameters map[string]any, zone string) (PollTimes, error) {
	times := PollTimes{zone: zone}
	entries, shapeOK := pollTimeEntries(parameters["pollTimes"])
	var problems []string
	if !shapeOK {
		problems = append(problems, `pollTimes must be {"item": [...]}, a list of poll times`)
	}
	for index, entry := range entries {
		if err := times.add(entry); err != nil {
			problems = append(problems, fmt.Sprintf("poll time %d: %v", index+1, err))
		}
	}
	if len(times.every) == 0 && len(times.crons) == 0 {
		times.every = []time.Duration{time.Minute}
		if len(entries) > 0 {
			times.every[0] = formerInterval(entries[0])
		}
	}
	if len(problems) > 0 {
		return times, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return times, nil
}

// formerInterval is how often a trigger whose first rule is this one polled
// before rules that cannot run were refused.
func formerInterval(entry any) time.Duration {
	fields, _ := entry.(map[string]any)
	switch strings.ToLower(strings.TrimSpace(text(fields["mode"]))) {
	case "everyhour":
		return time.Hour
	case "everyx", "everyxminutes":
		unit := time.Minute
		switch timeUnit(fields, "minutes") {
		case "hours":
			unit = time.Hour
		case "seconds":
			return MinimumPollSeconds * time.Second
		}
		value, err := duration(fields, "value", DefaultTimeValue)
		if err != nil || value < 1 {
			return unit
		}
		if value <= float64(maximumPollInterval/unit) {
			return time.Duration(value) * unit
		}
	}
	return time.Minute
}

func pollTimeEntries(value any) ([]any, bool) {
	if value == nil || value == "" {
		return nil, true
	}
	if list, ok := value.([]any); ok && len(list) == 0 {
		return nil, true
	}
	collection, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	if entries, named := collection["item"]; entries == nil {
		return nil, named || len(collection) == 0
	}
	entries, ok := collection["item"].([]any)
	return entries, ok
}

func (times *PollTimes) add(entry any) error {
	fields, ok := entry.(map[string]any)
	if !ok {
		return fmt.Errorf("it must be an object with a mode")
	}
	switch strings.ToLower(strings.TrimSpace(text(fields["mode"]))) {
	case "everyminute":
		times.every = append(times.every, time.Minute)
		return nil
	case "everyx":
		return times.addEveryX(fields, timeUnit(fields, DefaultTimeUnit))
	case "everyxminutes":
		// Not one of n8n's modes, but one this server has always read.
		return times.addEveryX(fields, timeUnit(fields, "minutes"))
	}
	interval, err := ReadTriggerTime(fields)
	if err != nil {
		return err
	}
	if err := interval.Validate(); err != nil {
		return err
	}
	spec, err := interval.Cron()
	if err != nil {
		return err
	}
	times.crons = append(times.crons, spec)
	return nil
}

func (times *PollTimes) addEveryX(fields map[string]any, unitName string) error {
	value, err := duration(fields, "value", DefaultTimeValue)
	if err != nil {
		return err
	}
	unit, shortest := time.Duration(0), time.Minute
	switch unitName {
	case "seconds":
		// Not one of n8n's units, but one this server has always read.
		unit, shortest = time.Second, MinimumPollSeconds*time.Second
	case "minutes":
		unit = time.Minute
	case "hours":
		unit = time.Hour
	default:
		return fmt.Errorf("unit %q is not known: use minutes or hours", unitName)
	}
	if value <= 0 || value > float64(maximumPollInterval/unit) {
		return fmt.Errorf("value must be more than 0 and at most a year, not %v", value)
	}
	times.every = append(times.every, max(time.Duration(value*float64(unit)), shortest))
	return nil
}

// duration reads how many units an "every X" waits. Unlike a time of day it may
// be a fraction: half an hour is a wait like any other.
func duration(fields map[string]any, key string, fallback float64) (float64, error) {
	switch value := fields[key].(type) {
	case nil:
		return fallback, nil
	case int:
		return float64(value), nil
	case float64:
		return value, nil
	case string:
		if strings.TrimSpace(value) == "" {
			return fallback, nil
		}
		if number, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil && !math.IsNaN(number) {
			return number, nil
		}
	}
	return 0, fmt.Errorf("%s must be a number, not %v", key, fields[key])
}

// Interval is the shortest "every N" among the rules, or a minute when they
// are all calendar times. The cursor row keeps it as how soon to look again
// when the document that holds the rules cannot be read.
func (times PollTimes) Interval() time.Duration {
	if len(times.every) == 0 {
		return time.Minute
	}
	shortest := times.every[0]
	for _, every := range times.every[1:] {
		shortest = min(shortest, every)
	}
	return shortest
}

// Next is the earliest time any rule asks for after a poll that was due at due
// and ran at now. It is always after now, so days the server spent switched off
// are one late poll and not one for each time missed.
//
// A calendar rule is walked from due rather than from now because that is what
// lets Next see that 01:30 has already had its poll on the night the clocks go
// back and 01:30 comes round again.
func (times PollTimes) Next(due, now time.Time) time.Time {
	return times.NextFrom(now, due, now)
}

// NextFrom is Next for a poller that looks at intervals, and so runs a poll some
// time after it was due. Every minute and every X count from the moment it gives
// as from, and not from now.
func (times PollTimes) NextFrom(from, due, now time.Time) time.Time {
	var next time.Time
	sooner := func(candidate time.Time) {
		if next.IsZero() || candidate.Before(next) {
			next = candidate
		}
	}
	for _, every := range times.every {
		if following := from.Add(every); following.After(now) {
			sooner(following)
		} else {
			sooner(now.Add(every))
		}
	}
	for _, spec := range times.crons {
		if following, err := nextAfterRun(times.inZone(spec), due, now); err == nil {
			sooner(following)
		}
	}
	if next.IsZero() {
		// Every rule was validated when it was read, so this is a cron whose
		// last occurrence has passed. Looking again beats never looking.
		return now.Add(time.Minute)
	}
	return next.UTC()
}

// inZone leaves an expression that names its own zone as it is.
func (times PollTimes) inZone(spec string) string {
	if stripZonePrefix(spec) != strings.TrimSpace(spec) {
		return spec
	}
	return InZone(spec, times.zone)
}

// nextAfterRun is a schedule's first occurrence after now, reached from the
// one that was due.
func nextAfterRun(spec string, due, now time.Time) (time.Time, error) {
	following := due
	if following.After(now) {
		following = now
	}
	for range maximumSkippedRuns {
		next, err := Next(spec, following)
		if err != nil {
			return time.Time{}, err
		}
		if next.After(now) {
			return next, nil
		}
		following = next
	}
	return Next(spec, now)
}

// maximumSkippedRuns bounds how many missed occurrences are walked one by one;
// past it the walk starts again from now.
const maximumSkippedRuns = 512

// Reschedule is when a trigger that already has a cursor polls next once its
// workflow is published again, possibly with other poll times.
//
// The plan it had stands when it comes first. It may be a poll that is due and
// has not run yet, a retry, the rest of a backlog, or an "every N" that a
// workflow republished every hour would otherwise never reach; and a poll too
// many finds nothing, where one put off for a month is missed.
func (times PollTimes) Reschedule(planned, now time.Time) time.Time {
	return earlier(planned, times.Next(now, now))
}

func earlier(left, right time.Time) time.Time {
	if right.Before(left) {
		return right
	}
	return left
}

// WorkflowZone is the zone a document's times are read in: its own timezone
// setting, or the instance's when it names none (or n8n's DEFAULT). Empty is
// UTC. A zone this server cannot load counts as not named, for the reason
// DefaultTimezone gives.
func WorkflowZone(document workflow.Document, instanceZone string) string {
	for _, zone := range []string{documentTimezone(document), strings.TrimSpace(instanceZone)} {
		if namesNoZone(zone) {
			continue
		}
		if _, err := time.LoadLocation(zone); err == nil {
			return zone
		}
	}
	return ""
}

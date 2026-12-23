package scheduler_test

import (
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/scheduler"
)

func pollTimes(items ...any) map[string]any {
	return map[string]any{"pollTimes": map[string]any{"item": items}}
}

type fields = map[string]any

func TestPollTimesNextForEveryMode(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 23, 10, 20, 30, 0, time.UTC) // a Wednesday
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"no poll times":            {map[string]any{}, "2026-12-23 10:21:30"},
		"an empty collection":      {map[string]any{"pollTimes": map[string]any{}}, "2026-12-23 10:21:30"},
		"an empty list":            {pollTimes(), "2026-12-23 10:21:30"},
		"a list, empty":            {map[string]any{"pollTimes": []any{}}, "2026-12-23 10:21:30"},
		"no list at all":           {map[string]any{"pollTimes": map[string]any{"item": nil}}, "2026-12-23 10:21:30"},
		"every minute":             {pollTimes(fields{"mode": "everyMinute"}), "2026-12-23 10:21:30"},
		"every hour":               {pollTimes(fields{"mode": "everyHour"}), "2026-12-23 11:00:00"},
		"every hour at a minute":   {pollTimes(fields{"mode": "everyHour", "minute": 45.0}), "2026-12-23 10:45:00"},
		"every day":                {pollTimes(fields{"mode": "everyDay", "hour": 9.0, "minute": 5.0}), "2026-12-24 09:05:00"},
		"every day, later today":   {pollTimes(fields{"mode": "everyDay", "hour": "17"}), "2026-12-23 17:00:00"},
		"every day at midnight":    {pollTimes(fields{"mode": "everyDay", "hour": 0.0}), "2026-12-24 00:00:00"},
		"n8n's default hour":       {pollTimes(fields{"mode": "everyDay"}), "2026-12-23 14:00:00"},
		"n8n's default mode":       {pollTimes(fields{"hour": 11.0}), "2026-12-23 11:00:00"},
		"every week":               {pollTimes(fields{"mode": "everyWeek", "weekday": "5", "hour": 8.0}), "2026-12-25 08:00:00"},
		"every week on Sunday":     {pollTimes(fields{"mode": "everyWeek", "weekday": 0.0, "hour": 8.0}), "2026-12-27 08:00:00"},
		"n8n's default weekday":    {pollTimes(fields{"mode": "everyWeek"}), "2026-12-28 14:00:00"},
		"every month":              {pollTimes(fields{"mode": "everyMonth", "dayOfMonth": 15.0, "hour": 6.0}), "2027-01-15 06:00:00"},
		"every month on the 31st":  {pollTimes(fields{"mode": "everyMonth", "dayOfMonth": 31.0, "hour": 6.0}), "2026-12-31 06:00:00"},
		"every X minutes":          {pollTimes(fields{"mode": "everyX", "unit": "minutes", "value": 90.0}), "2026-12-23 11:50:30"},
		"every X hours":            {pollTimes(fields{"mode": "everyX", "unit": "hours", "value": 48.0}), "2026-12-25 10:20:30"},
		"every X, n8n's defaults":  {pollTimes(fields{"mode": "everyX"}), "2026-12-23 12:20:30"},
		"every X seconds, floored": {pollTimes(fields{"mode": "everyX", "unit": "seconds", "value": 1.0}), "2026-12-23 10:20:45"},
		"everyXMinutes":            {pollTimes(fields{"mode": "everyXMinutes", "value": 30.0}), "2026-12-23 10:50:30"},
		"half an hour":             {pollTimes(fields{"mode": "everyX", "unit": "hours", "value": 0.5}), "2026-12-23 10:50:30"},
		"an hour and a half":       {pollTimes(fields{"mode": "everyX", "unit": "hours", "value": "1.5"}), "2026-12-23 11:50:30"},
		"never under a minute":     {pollTimes(fields{"mode": "everyX", "unit": "minutes", "value": 0.2}), "2026-12-23 10:21:30"},
		"custom":                   {pollTimes(fields{"mode": "custom", "cronExpression": "30 7 * * 1-5"}), "2026-12-24 07:30:00"},
		"custom with seconds":      {pollTimes(fields{"mode": "custom", "cronExpression": "30 8 4 * * *"}), "2026-12-24 04:08:30"},
		"custom with its own zone": {pollTimes(fields{"mode": "custom", "cronExpression": "TZ=Asia/Jakarta 0 18 * * *"}), "2026-12-23 11:00:00"},
		"the earliest of several": {pollTimes(fields{"mode": "everyDay", "hour": 9.0},
			fields{"mode": "everyX", "unit": "hours", "value": 6.0}, fields{"mode": "custom", "cronExpression": "0 12 * * *"}), "2026-12-23 12:00:00"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			times, err := scheduler.ReadPollTimes(test.parameters, "")
			if err != nil {
				t.Fatalf("ReadPollTimes() error = %v", err)
			}
			if got := times.Next(now, now).Format("2006-01-02 15:04:05"); got != test.want {
				t.Errorf("Next() = %s, want %s", got, test.want)
			}
		})
	}
}

// A rule that cannot run is refused by number and reason. The times beside the
// error still poll: the valid rules, or as often as before without one.
func TestReadPollTimesRefusesWhatCannotRun(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 23, 10, 20, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"an unknown mode":            {pollTimes(fields{"mode": "cron"}), `poll time 1: mode "cron" is not known: use everyMinute, everyHour, everyDay, everyWeek, everyMonth, everyX or custom`},
		"an hour out of range":       {pollTimes(fields{"mode": "everyDay", "hour": 24.0}), "poll time 1: the trigger hour must be in range 0-23"},
		"a minute out of range":      {pollTimes(fields{"mode": "everyHour", "minute": 60.0}), "minute must be in range 0-59"},
		"a weekday out of range":     {pollTimes(fields{"mode": "everyWeek", "weekday": 7.0}), "weekday must be in range 0-6"},
		"day zero":                   {pollTimes(fields{"mode": "everyMonth", "dayOfMonth": 0.0}), "day of the month must be in range 1-31"},
		"an expression":              {pollTimes(fields{"mode": "everyDay", "hour": "={{ $json.hour }}"}), "hour must be a whole number"},
		"half an hour":               {pollTimes(fields{"mode": "everyDay", "hour": 9.5}), "hour must be a whole number, not 9.5"},
		"an every that is no number": {pollTimes(fields{"mode": "everyX", "unit": "minutes", "value": "={{ 5 }}"}), "value must be a number"},
		"every zero minutes":         {pollTimes(fields{"mode": "everyX", "unit": "minutes", "value": 0.0}), "value must be more than 0"},
		"more than a duration has":   {pollTimes(fields{"mode": "everyX", "unit": "hours", "value": 1e12}), "at most a year"},
		"an unknown unit":            {pollTimes(fields{"mode": "everyX", "unit": "days", "value": 1.0}), `unit "days" is not known`},
		"custom without a cron":      {pollTimes(fields{"mode": "custom"}), "needs a cron expression"},
		"a cron that does not parse": {pollTimes(fields{"mode": "custom", "cronExpression": "every day"}), "invalid cron expression"},
		"a cron that never fires":    {pollTimes(fields{"mode": "custom", "cronExpression": "0 0 31 2 *"}), "never fires"},
		"a rule that is no object":   {pollTimes("everyDay"), "must be an object"},
		"a list in place of item":    {map[string]any{"pollTimes": []any{fields{"mode": "everyDay"}}}, `pollTimes must be {"item": [...]}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			times, err := scheduler.ReadPollTimes(test.parameters, "")
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("ReadPollTimes() error = %v, want it to say %q", err, test.want)
			}
			if got := times.Next(now, now); !got.After(now) || got.After(now.Add(time.Hour)) {
				t.Errorf("Next() = %s, want it to keep polling", got)
			}
		})
	}

	mixed, err := scheduler.ReadPollTimes(pollTimes(fields{"mode": "everyDay", "hour": 9.0}, fields{"mode": "nope"}), "")
	if err == nil || !strings.Contains(err.Error(), "poll time 2") {
		t.Errorf("ReadPollTimes() error = %v, want the second rule named", err)
	}
	if got := mixed.Next(now, now); got.Hour() != 9 {
		t.Errorf("Next() = %s, want the valid rule's 09:00", got)
	}
}

func TestReschedulingAPolledTrigger(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 23, 10, 20, 0, 0, time.UTC)
	daily := pollTimes(fields{"mode": "everyDay", "hour": 9.0})
	twoHours := pollTimes(fields{"mode": "everyX", "unit": "hours", "value": 2.0})
	for name, test := range map[string]struct {
		parameters    map[string]any
		planned, want time.Time
	}{
		"a poll that is due stays due":       {daily, now.Add(-time.Second), now.Add(-time.Second)},
		"a pending retry stays":              {daily, now.Add(5 * time.Minute), now.Add(5 * time.Minute)},
		"a later plan gives way to a time":   {daily, now.AddDate(0, 1, 0), time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)},
		"a later plan gives way to an every": {twoHours, now.AddDate(0, 1, 0), now.Add(2 * time.Hour)},
		"publishing does not delay an every": {twoHours, now.Add(time.Minute), now.Add(time.Minute)},
	} {
		times, err := scheduler.ReadPollTimes(test.parameters, "")
		if err != nil {
			t.Fatalf("%s: ReadPollTimes() error = %v", name, err)
		}
		if got := times.Reschedule(test.planned, now); !got.Equal(test.want) {
			t.Errorf("%s: Reschedule() = %s, want %s", name, got, test.want)
		}
	}
}

// A version activated while anything passed goes on as often as it did when its
// only rule cannot run, not every minute.
func TestARefusedRuleKeepsItsFormerInterval(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 23, 10, 20, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		rule fields
		want time.Duration
	}{
		"every hour at minute 75":  {fields{"mode": "everyHour", "minute": 75.0}, time.Hour},
		"every zero hours":         {fields{"mode": "everyX", "unit": "hours", "value": 0.0}, time.Hour},
		"every zero, no unit":      {fields{"mode": "everyX", "value": 0.0}, time.Minute},
		"every expression hours":   {fields{"mode": "everyX", "unit": "hours", "value": "={{ 6 }}"}, time.Hour},
		"every 5 of an odd unit":   {fields{"mode": "everyX", "unit": "days", "value": 5.0}, 5 * time.Minute},
		"more than a duration has": {fields{"mode": "everyX", "unit": "hours", "value": 1e300}, time.Minute},
		"an unknown mode":          {fields{"mode": "cron", "value": 30.0}, time.Minute},
	} {
		times, err := scheduler.ReadPollTimes(pollTimes(test.rule), "")
		if err == nil {
			t.Errorf("%s: ReadPollTimes() accepted it", name)
		}
		if got := times.Next(now, now); !got.Equal(now.Add(test.want)) || times.Interval() != test.want {
			t.Errorf("%s: Next() = %s, Interval() = %s, want %s from now", name, got, times.Interval(), test.want)
		}
	}
}

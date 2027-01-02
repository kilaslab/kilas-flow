package scheduler

import (
	"testing"
	"time"
)

// Around every change of the clocks, a schedule runs when a clock that is looked at each
// minute shows its time. One that is pinned to an hour runs only when the clock first
// does, and when it jumps over the time. The zones are
// those that change by half an hour, by two, at midnight, on other days each year or
// for good, and some that most people live in.
func TestAScheduleAgreesWithAClockLookedAtEachMinute(t *testing.T) {
	for _, name := range []string{"Australia/Lord_Howe", "Antarctica/Troll", "Asia/Beirut", "Africa/Cairo", "Africa/Casablanca",
		"America/Havana", "America/Santiago", "America/Asuncion", "America/Nuuk", "Asia/Gaza", "Atlantic/Azores", "Pacific/Chatham",
		"Pacific/Apia", "Europe/London", "America/New_York", "America/St_Johns", "Asia/Jakarta"} {
		if wrong := disagreements(t, name, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)); len(wrong) > 0 {
			t.Errorf("%s: %d times, first %s", name, len(wrong), wrong[0])
		}
	}
}

var schedules = []string{"0 0 * * *", "30 2 * * *", "15 0,2,23 * * *", "*/20 1-3 * * *", "45 1 * * 0", "0 3 29-31 * *",
	"15 * * * *", "*/10 * * * *", "0 */3 * * *", "45 */2 * * *", "0 * * * 0"}

func disagreements(t *testing.T, name string, from, to time.Time) (wrong []string) {
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	reading := func(at time.Time) time.Time {
		_, offset := at.In(zone).Zone()
		return at.UTC().Add(time.Duration(offset) * time.Second)
	}
	for at := from; ; {
		_, change := at.In(zone).ZoneBounds()
		if change.IsZero() || change.After(to) {
			return wrong
		}
		at = change
		begin, end := change.UTC().Add(-50*time.Hour).Truncate(time.Hour), change.UTC().Add(50*time.Hour)
		for _, expression := range schedules {
			fields, err := parser.Parse(expression)
			if err != nil {
				t.Fatal(err)
			}
			wanted := func(reading time.Time) bool { return fields.Next(reading.Add(-time.Second)).Equal(reading) }
			var clock []time.Time
			latest := reading(begin)
			for minute := begin.Add(time.Minute); minute.Before(end); minute = minute.Add(time.Minute) {
				now, runs := reading(minute), false
				if !pinnedToAnHour(expression) {
					runs, latest = wanted(now), now
				}
				for latest.Before(now) {
					latest = latest.Add(time.Minute)
					runs = wanted(latest) || runs
				}
				if runs {
					clock = append(clock, minute)
				}
			}
			after := begin
			for _, want := range clock {
				got, err := Next("TZ="+name+" "+expression, after)
				if err != nil {
					t.Fatal(err)
				}
				if !got.Equal(want) {
					wrong = append(wrong, expression+" after "+after.In(zone).String()+" runs at "+got.In(zone).String()+", want "+want.In(zone).String())
				}
				after = want
			}
		}
	}
}

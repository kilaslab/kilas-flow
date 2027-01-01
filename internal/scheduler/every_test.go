package scheduler_test

import (
	"testing"
	"time"
)

func everyUnit(field string, count int, more map[string]any) map[string]any {
	interval := map[string]any{"field": field, field + "Interval": float64(count), "triggerAtHour": float64(9), "triggerAtMinute": float64(30)}
	for key, value := range more {
		interval[key] = value
	}
	return interval
}

func daysApart(from, to time.Time) int {
	day := func(at time.Time) time.Time { return time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC) }
	return int(day(to).Sub(day(from)).Hours() / 24)
}

// "Every 2 days" began again on the first of each month: the 31st was followed by
// the 1st.
func TestEveryNDaysDoesNotBeginAgainWithTheMonth(t *testing.T) {
	// New York changes its clocks twice in the year that is walked through.
	for _, zone := range []string{"Asia/Jakarta", "America/New_York"} {
		for _, days := range []int{1, 2, 3, 10, 31} {
			setup := newWeeklyFixture(t, zone, everyUnit("days", days, nil))
			if first := time.Until(*setup.row(t).NextRunAt); first > 25*time.Hour {
				t.Fatalf("%s, every %d days: the first run is %s away, want it at the next half past nine", zone, days, first)
			}
			last, _ := setup.fire(t)
			for range 370/days + 1 {
				at, ran := setup.fire(t)
				if !ran || daysApart(last, at) != days || at.Format("15:04") != "09:30" {
					t.Fatalf("%s, every %d days: ran = %v at %s after %s", zone, days, ran, at, last)
				}
				last = at
			}
		}
	}
}

func TestEveryNHoursAndMonthsAreAsFarApartAsTheySay(t *testing.T) {
	// Five hours don't fit into a day, and six do: those stay where they were.
	for hours, apart := range map[int]func(time.Time) bool{
		5: func(time.Time) bool { return true }, 6: func(at time.Time) bool { return at.Hour()%6 == 0 },
	} {
		setup := newWeeklyFixture(t, "Asia/Jakarta", everyUnit("hours", hours, nil))
		last, _ := setup.fire(t)
		for range 60 {
			at, ran := setup.fire(t)
			if !ran || at.Sub(last) != time.Duration(hours)*time.Hour || at.Minute() != 30 || !apart(at) {
				t.Fatalf("every %d hours: ran = %v at %s after %s", hours, ran, at, last)
			}
			last = at
		}
	}
	// 45 minutes ran at :00 and :45, a quarter of an hour apart every other time.
	for minutes, clock := range map[int]bool{45: false, 7: false, 15: true} {
		setup := newWeeklyFixture(t, "Asia/Kolkata", everyUnit("minutes", minutes, nil))
		last, _ := setup.fire(t)
		for range 40 {
			at, ran := setup.fire(t)
			if !ran || at.Sub(last) != time.Duration(minutes)*time.Minute || at.Second() != 0 || clock && at.Minute()%minutes != 0 {
				t.Fatalf("every %d minutes: ran = %v at %s after %s", minutes, ran, at, last)
			}
			last = at
		}
	}
	for months, calendar := range map[int]bool{3: true, 5: false, 13: false} {
		setup := newWeeklyFixture(t, "Asia/Jakarta", everyUnit("months", months, map[string]any{"triggerAtDayOfMonth": float64(15)}))
		last, _ := setup.fire(t)
		for range 12 {
			at, ran := setup.fire(t)
			between := 12*(at.Year()-last.Year()) + int(at.Month()) - int(last.Month())
			if !ran || between != months || at.Day() != 15 || calendar && int(at.Month())%months != 1 {
				t.Fatalf("every %d months: ran = %v at %s after %s", months, ran, at, last)
			}
			last = at
		}
	}
}

// A short month has no 31st. The run is in the next one that has.
func TestEveryFiveMonthsOnThe31stPassesOverAShortMonth(t *testing.T) {
	setup := newWeeklyFixture(t, "UTC", everyUnit("months", 5, map[string]any{"triggerAtDayOfMonth": float64(31)}))
	last, _ := setup.fire(t)
	for range 12 {
		at, ran := setup.fire(t)
		between := 12*(at.Year()-last.Year()) + int(at.Month()) - int(last.Month())
		if !ran || at.Day() != 31 || between < 5 || between > 6 {
			t.Fatalf("ran = %v at %s, %d months after %s", ran, at, between, last)
		}
		last = at
	}
}

func TestPublishingAgainKeepsTheCountOfDays(t *testing.T) {
	setup := newWeeklyFixture(t, "UTC", everyUnit("days", 2, nil))
	// A run half an hour ago, so that whatever the hour is now, the next one is the
	// day after tomorrow.
	now := time.Now().UTC()
	last := now.Add(-30 * time.Minute)
	for name, again := range map[string]func(){
		"published again": func() {},
		"switched off and on": func() {
			if _, err := setup.workflows.Deactivate(t.Context(), setup.tenant, setup.id); err != nil {
				t.Fatal(err)
			}
		},
		"at another hour": func() {
			setup.edit(t, scheduleDocument("Payroll", "UTC", everyUnit("days", 2, map[string]any{"triggerAtHour": float64(23), "triggerAtMinute": float64(59)})))
		},
		"from before rows knew": func() { setup.set(t, map[string]any{"weeks": 0}) },
	} {
		setup.set(t, map[string]any{"last_run_at": last})
		again()
		setup.publish(t)
		if row := setup.row(t); row.NextRunAt == nil || daysApart(last, *row.NextRunAt) != 2 {
			t.Errorf("%s: after a run on %s the next is %v", name, last, row.NextRunAt)
		}
	}
}

// A row of 0.1.0 says nothing of its rule, and is due on the first after the 31st.
func TestARowFromBeforeLearnsItsDaysWhenItComesDue(t *testing.T) {
	first := time.Date(2030, time.August, 1, 9, 30, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		interval map[string]any
		runs     bool
		next     time.Time
	}{
		"every 2 days":         {everyUnit("days", 2, nil), false, first.AddDate(0, 0, 1)},
		"every day":            {everyUnit("days", 1, nil), true, first.AddDate(0, 0, 1)},
		"a cron with its step": {map[string]any{"field": "cronExpression", "expression": "30 9 */2 * *"}, true, first.AddDate(0, 0, 2)},
	} {
		setup := newWeeklyFixture(t, "UTC", test.interval)
		setup.set(t, map[string]any{"weeks": 0, "last_run_at": first.AddDate(0, 0, -1), "next_run_at": first})
		if _, ran := setup.fire(t); ran != test.runs {
			t.Errorf("%s: started a run on the 1st = %v, want %v", name, ran, test.runs)
		}
		if row := setup.row(t); !row.NextRunAt.Equal(test.next) {
			t.Errorf("%s: the next run is %s, want %s", name, row.NextRunAt, test.next)
		}
	}
}

func TestAServerThatWasOffKeepsTheCountOfDays(t *testing.T) {
	setup := newWeeklyFixture(t, "Asia/Jakarta", everyUnit("days", 3, nil))
	first, _ := setup.fire(t)
	setup.clock.Advance(10*24*time.Hour + time.Hour)
	if queued, err := setup.service.Tick(t.Context()); err != nil || queued != 1 {
		t.Fatalf("Tick() after the outage = %d, %v, want one late run", queued, err)
	}
	if next := setup.row(t).NextRunAt.In(setup.zone); daysApart(first, next) != 12 {
		t.Fatalf("the next run is %s, want it 12 days after %s", next, first)
	}
}

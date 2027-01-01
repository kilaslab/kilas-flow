package scheduler_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// weeklyFixture is a published workflow with one Schedule Trigger, its
// scheduler, and a clock that jumps from one due time to the next.
type weeklyFixture struct {
	db        *gorm.DB
	workflows *repository.GORMWorkflowStore
	schedules *repository.GORMScheduleStore
	registry  *node.Registry
	tenant    repository.TenantScope
	id        string
	zone      *time.Location
	clock     *fixedClock
	service   *scheduler.Service
	runs      []queuedRun
}

func newWeeklyFixture(t *testing.T, zone string, interval map[string]any) *weeklyFixture {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "weeks.db")}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	extract := scheduler.Extract(nodes.ScheduleType)
	setup := &weeklyFixture{
		db:        db.DB,
		workflows: repository.NewWorkflowStore(db.DB).WithSchedules(extract, scheduler.Next),
		schedules: repository.NewScheduleStore(db.DB).WithTriggers(extract, scheduler.Next),
		registry:  node.NewRegistry(), tenant: repository.TenantScope{ID: "tenant-a"},
		zone: location, clock: &fixedClock{now: time.Now().UTC()},
	}
	if err := nodes.RegisterAll(setup.registry); err != nil {
		t.Fatal(err)
	}
	stored, err := setup.workflows.SaveDraft(t.Context(), setup.tenant, scheduleDocument("Payroll", zone, interval))
	if err != nil {
		t.Fatal(err)
	}
	setup.id = stored.ID
	setup.service = newService(t, setup.schedules, setup.clock, &setup.runs)
	setup.publish(t)
	return setup
}

func (setup *weeklyFixture) publish(t *testing.T) {
	t.Helper()
	if _, err := setup.workflows.Activate(t.Context(), setup.tenant, setup.id, setup.registry); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
}

func (setup *weeklyFixture) edit(t *testing.T, document workflow.Document) {
	t.Helper()
	document.ID = setup.id
	if _, err := setup.workflows.SaveDraft(t.Context(), setup.tenant, document); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
}

func (setup *weeklyFixture) row(t *testing.T) repository.Schedule {
	t.Helper()
	rows, err := setup.schedules.List(t.Context(), setup.tenant)
	if err != nil || len(rows) != 1 {
		t.Fatalf("List() = %#v, %v, want one row", rows, err)
	}
	return rows[0]
}

// fire jumps to the next due time and reports when that is and whether it
// started a run.
func (setup *weeklyFixture) fire(t *testing.T) (time.Time, bool) {
	t.Helper()
	due := setup.row(t).NextRunAt
	if due == nil {
		t.Fatal("the schedule has no due time")
	}
	setup.clock.Advance(due.Sub(setup.clock.Now()))
	queued, err := setup.service.Tick(t.Context())
	if err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	return due.In(setup.zone), queued == 1
}

// set writes columns the way another version of the server left them.
func (setup *weeklyFixture) set(t *testing.T, columns map[string]any) {
	t.Helper()
	if err := setup.db.Table("schedules").Where("workflow_id = ?", setup.id).Updates(columns).Error; err != nil {
		t.Fatal(err)
	}
}

func sundayOf(at time.Time) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day()-int(at.Weekday()), 0, 0, 0, 0, time.UTC)
}

func weeksApart(t *testing.T, from, to time.Time) int {
	t.Helper()
	return int(sundayOf(to).Sub(sundayOf(from)).Hours() / (24 * 7))
}

func every(weeks int, days ...any) map[string]any {
	return map[string]any{"field": "weeks", "weeksInterval": float64(weeks), "triggerAtDay": days,
		"triggerAtHour": float64(9), "triggerAtMinute": float64(30)}
}

func TestEveryNWeeksLeavesTheWeeksBetweenOut(t *testing.T) {
	// New York changes its clocks twice in the year that is walked through, and
	// half past nine has to stay half past nine.
	for _, zone := range []string{"Asia/Jakarta", "America/New_York"} {
		for _, weeks := range []int{1, 2, 3, 8} {
			setup := newWeeklyFixture(t, zone, every(weeks, float64(1)))
			last, ran := setup.fire(t)
			if !ran {
				t.Fatalf("%s: the first day asked for started nothing", zone)
			}
			for range 52/weeks + 2 {
				at, ran := setup.fire(t)
				if !ran {
					t.Fatalf("%s, every %d weeks: %s was due and started nothing", zone, weeks, at)
				}
				if apart := weeksApart(t, last, at); apart != weeks || at.Weekday() != time.Monday || at.Format("15:04") != "09:30" {
					t.Fatalf("%s, every %d weeks: ran at %s, %d weeks after %s", zone, weeks, at, apart, last)
				}
				last = at
			}
		}
	}
}

func TestEveryDayOfAWeekThatCountsIsARun(t *testing.T) {
	setup := newWeeklyFixture(t, "Asia/Jakarta", every(2, float64(0), float64(3), float64(6)))
	// Up to the end of the first week, which may have begun in its middle.
	last, _ := setup.fire(t)
	for last.Weekday() != time.Saturday {
		last, _ = setup.fire(t)
	}
	for round := range 4 {
		for position, day := range []time.Weekday{time.Sunday, time.Wednesday, time.Saturday} {
			at, ran := setup.fire(t)
			want := 2
			if position > 0 {
				want = 0
			}
			if !ran || at.Weekday() != day || weeksApart(t, last, at) != want {
				t.Fatalf("round %d: ran = %v at %s after %s, want the %s %d weeks on", round, ran, at, last, day, want)
			}
			last = at
		}
	}
}

func TestPublishingAgainKeepsTheCountOfWeeks(t *testing.T) {
	for name, again := range map[string]func(*testing.T, *weeklyFixture){
		"published again": func(t *testing.T, setup *weeklyFixture) { setup.publish(t) },
		"switched off and on": func(t *testing.T, setup *weeklyFixture) {
			if _, err := setup.workflows.Deactivate(t.Context(), setup.tenant, setup.id); err != nil {
				t.Fatal(err)
			}
			if row := setup.row(t); row.Active || row.NextRunAt != nil {
				t.Fatalf("the schedule of a workflow that is off = %#v, want it off with no due time", row)
			}
			setup.publish(t)
		},
		"from before rows knew their weeks": func(t *testing.T, setup *weeklyFixture) {
			setup.set(t, map[string]any{"weeks": 0})
			if _, err := setup.workflows.Deactivate(t.Context(), setup.tenant, setup.id); err != nil {
				t.Fatal(err)
			}
			setup.publish(t)
		},
		"at another hour": func(t *testing.T, setup *weeklyFixture) {
			later := every(2, float64(0), float64(1), float64(2), float64(3), float64(4), float64(5), float64(6))
			later["triggerAtHour"] = float64(11)
			setup.edit(t, scheduleDocument("Payroll", "UTC", later))
			setup.publish(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newWeeklyFixture(t, "UTC", every(2, float64(0), float64(1), float64(2), float64(3), float64(4), float64(5), float64(6)))
			// A publish counts from the real clock, so the last run has to lie
			// before it: in the week before this one, so that this is a week off.
			last := sundayOf(time.Now().UTC()).Add(-24 * time.Hour)
			setup.set(t, map[string]any{"last_run_at": last})
			again(t, setup)
			if row := setup.row(t); row.NextRunAt == nil || weeksApart(t, last, *row.NextRunAt) != 2 {
				t.Fatalf("after a run on %s the next is %v, want it in the week after next", last, row.NextRunAt)
			}
		})
	}
}

func TestADailyRuleThatBecomesEveryTwoWeeksStartsWithItsNextDay(t *testing.T) {
	setup := newWeeklyFixture(t, "UTC", map[string]any{"field": "days", "triggerAtHour": float64(9)})
	last := sundayOf(time.Now().UTC()).Add(-24 * time.Hour)
	setup.set(t, map[string]any{"last_run_at": last})
	setup.edit(t, scheduleDocument("Payroll", "UTC", every(2, float64(0), float64(1), float64(2), float64(3), float64(4), float64(5), float64(6))))
	setup.publish(t)
	if next := *setup.row(t).NextRunAt; time.Until(next) > 24*time.Hour {
		t.Fatalf("the next run is %s, want the next day asked for", next)
	}
}

// A workflow that was published before this was fixed has a row that says
// nothing of its weeks, and is due every week.
func TestARowFromBeforeLearnsItsWeeksWhenItComesDue(t *testing.T) {
	for name, test := range map[string]struct {
		interval map[string]any
		lastRun  time.Duration
		runs     bool
		apart    int
	}{
		"a week to leave out":     {every(2, float64(1)), -7 * 24 * time.Hour, false, 1},
		"a week that counts":      {every(2, float64(1)), -14 * 24 * time.Hour, true, 2},
		"every week stays so":     {every(1, float64(1)), -7 * 24 * time.Hour, true, 1},
		"a cron with its own day": {map[string]any{"field": "cronExpression", "expression": "30 9 * * 1"}, -7 * 24 * time.Hour, true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newWeeklyFixture(t, "Asia/Jakarta", test.interval)
			due := *setup.row(t).NextRunAt
			last := due.Add(test.lastRun)
			setup.set(t, map[string]any{"weeks": 0, "last_run_at": last})
			if _, ran := setup.fire(t); ran != test.runs {
				t.Fatalf("started a run = %v, want %v", ran, test.runs)
			}
			row := setup.row(t)
			if row.Every == 0 {
				t.Fatal("the row still says nothing of its weeks")
			}
			if apart := weeksApart(t, due, *row.NextRunAt); apart != test.apart {
				t.Fatalf("the next run is %d weeks on, want %d", apart, test.apart)
			}
			if !test.runs && !row.LastRunAt.Equal(last) {
				t.Fatalf("a week left out moved the last run from %s to %s", last, row.LastRunAt)
			}
		})
	}
}

func TestAServerThatWasOffKeepsTheCountOfWeeks(t *testing.T) {
	setup := newWeeklyFixture(t, "Asia/Jakarta", every(2, float64(1)))
	first, _ := setup.fire(t)
	// Off over the next run, and over the two after that.
	setup.clock.Advance(7 * 7 * 24 * time.Hour)
	if queued, err := setup.service.Tick(t.Context()); err != nil || queued != 1 {
		t.Fatalf("Tick() after the outage = %d, %v, want one late run", queued, err)
	}
	if next := setup.row(t).NextRunAt.In(setup.zone); weeksApart(t, first, next) != 8 {
		t.Fatalf("the next run is %s, %d weeks after %s, want 8", next, weeksApart(t, first, next), first)
	}
}

func TestAnUpdateOverTheAPIKeepsTheWeeksOfTheSameRule(t *testing.T) {
	for cron, want := range map[string]int{"TZ=Asia/Jakarta 30 9 * * 1": 2, "0 * * * *": 1} {
		setup := newWeeklyFixture(t, "Asia/Jakarta", every(2, float64(1)))
		// The first run was last week, so the coming Monday is left out.
		last := setup.row(t).NextRunAt.Add(-7 * 24 * time.Hour)
		setup.set(t, map[string]any{"last_run_at": last})
		next, err := scheduler.Next(cron, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		updated, err := setup.schedules.Update(t.Context(), setup.tenant, setup.row(t).ID, repository.Schedule{Cron: cron, Active: true, NextRunAt: &next})
		if err != nil || updated.Every != want {
			t.Fatalf("Update(%q) = %d weeks, %v, want %d", cron, updated.Every, err, want)
		}
		if want == 2 {
			next = last.Add(14 * 24 * time.Hour)
		}
		if !updated.NextRunAt.Equal(next) {
			t.Errorf("Update(%q) is due at %s, want %s", cron, updated.NextRunAt, next)
		}
	}
}

// The number is a person's, and a next run has to be a date that the database
// can store and read back.
func TestTheNumberOfWeeksHasALimit(t *testing.T) {
	for weeks, fits := range map[int]bool{1: true, 1000: true, 1001: false, 500_000: false, 1e17: false} {
		interval := scheduler.ReadRule(map[string]any{"interval": []any{every(weeks, float64(1))}})[0]
		if err := interval.Validate(); (err == nil) != fits {
			t.Errorf("%d weeks: Validate() = %v, want it accepted = %v", weeks, err, fits)
		}
		if got := interval.Every(); got > 1000 {
			t.Errorf("%d weeks are counted as %d", weeks, got)
		}
	}
	setup := newWeeklyFixture(t, "Asia/Jakarta", every(1000, float64(1)))
	first, _ := setup.fire(t)
	if next := setup.row(t).NextRunAt.In(setup.zone); weeksApart(t, first, next) != 1000 {
		t.Errorf("the run after %s is %s, want it 1000 weeks on", first, next)
	}
	setup.edit(t, scheduleDocument("Payroll", "Asia/Jakarta", every(1001, float64(1))))
	if _, err := setup.workflows.Activate(t.Context(), setup.tenant, setup.id, setup.registry); err == nil {
		t.Error("1001 weeks were published")
	}
}

func TestAScheduleThatCannotBeCountedDoesNotHoldUpTheOthers(t *testing.T) {
	setup := newWeeklyFixture(t, "UTC", map[string]any{"field": "days", "triggerAtHour": float64(9)})
	due := *setup.row(t).NextRunAt
	earlier := due.Add(-time.Hour)
	for _, cron := range []string{"TZ=Mars/Olympus 0 9 * * *", "every day"} {
		if _, err := setup.schedules.Create(t.Context(), setup.tenant, repository.Schedule{
			WorkflowID: setup.id, Cron: cron, Active: true, NextRunAt: &earlier,
		}); err != nil {
			t.Fatal(err)
		}
	}
	setup.clock.Advance(due.Sub(setup.clock.Now()))
	if queued, err := setup.service.Tick(t.Context()); err != nil || queued != 1 {
		t.Fatalf("Tick() = %d, %v, want the schedule that can be counted to run", queued, err)
	}
	if _, err := setup.service.Tick(t.Context()); err == nil {
		t.Error("nothing says that two schedules can't be counted")
	}
}

// A trigger that was switched off under a server that left its schedule behind.
func TestPublishingTakesAwayTheScheduleOfATriggerThatIsOff(t *testing.T) {
	setup := newWeeklyFixture(t, "UTC", map[string]any{"field": "hours"})
	document := twoTriggers("n1", "n2")
	document.Nodes[0].Disabled = true
	setup.edit(t, document)
	setup.publish(t)
	next := time.Now().UTC().Add(time.Hour)
	if _, err := setup.schedules.Create(t.Context(), setup.tenant, repository.Schedule{WorkflowID: setup.id, NodeID: "n1", Cron: "0 * * * *", Active: true, NextRunAt: &next}); err != nil {
		t.Fatal(err)
	}
	setup.publish(t)
	if row := setup.row(t); row.NodeID != "n2" {
		t.Errorf("the schedule left is of %q, want only the one that is on", row.NodeID)
	}
}

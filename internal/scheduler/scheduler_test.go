package scheduler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// fixedClock makes every scheduler test deterministic: nothing sleeps, and a
// due time is reached by moving the clock rather than by waiting.
type fixedClock struct {
	mu  sync.Mutex
	now time.Time
}

func (clock *fixedClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *fixedClock) Advance(by time.Duration) {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	clock.now = clock.now.Add(by)
}

type queuedRun struct {
	tenantID   string
	workflowID string
	versionID  string
	// triggerNodeID says which schedule trigger fired. A workflow may declare
	// several triggers and only this one is running.
	triggerNodeID string
}

func TestNextComputesTheFollowingFireTimeInUTC(t *testing.T) {
	t.Parallel()

	after := time.Date(2026, 9, 5, 10, 30, 0, 0, time.UTC)
	next, err := scheduler.Next("0 * * * *", after)
	if err != nil {
		t.Fatalf("Next() error = %v", err)
	}
	if want := time.Date(2026, 9, 5, 11, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Errorf("Next() = %s, want %s", next, want)
	}

	daily, err := scheduler.Next("30 2 * * *", after)
	if err != nil {
		t.Fatalf("Next() daily error = %v", err)
	}
	if want := time.Date(2026, 9, 6, 2, 30, 0, 0, time.UTC); !daily.Equal(want) {
		t.Errorf("Next() daily = %s, want %s", daily, want)
	}
}

func TestValidateRejectsUnusableExpressions(t *testing.T) {
	t.Parallel()

	// "0 0 31 2 *" parses fine — February 31st is a syntactically ordinary
	// date — but never occurs on any calendar, so it belongs beside the
	// syntax errors: both are expressions Validate must refuse.
	for _, expression := range []string{"", "not cron", "* * * *", "99 * * * *", "@every 1s", "0 0 31 2 *"} {
		if err := scheduler.Validate(expression); err == nil {
			t.Errorf("Validate(%q) accepted an unusable expression", expression)
		}
	}
	for _, expression := range []string{"0 * * * *", "*/15 * * * *", "0 9 * * 1-5"} {
		if err := scheduler.Validate(expression); err != nil {
			t.Errorf("Validate(%q) = %v, want accepted", expression, err)
		}
	}
}

// TestNextRefusesACronWithNoFutureOccurrence is BUG-g7ffj1: robfig/cron
// searches five years ahead before giving up on a date that never exists —
// February 31st among them — and returns the zero time rather than an error.
// Treating that zero as a real due time is what made an impossible cron fire
// on every scheduler tick.
func TestNextRefusesACronWithNoFutureOccurrence(t *testing.T) {
	t.Parallel()

	after := time.Date(2026, 9, 5, 10, 30, 0, 0, time.UTC)
	for _, expression := range []string{
		"0 0 31 2 *",   // a specific hour: through the DST-guarded path
		"*/5 * 31 2 *", // every five minutes: through the plain path
	} {
		if _, err := scheduler.Next(expression, after); !errors.Is(err, scheduler.ErrNeverFires) {
			t.Errorf("Next(%q) error = %v, want ErrNeverFires", expression, err)
		}
	}
}

func TestTickFiresADueScheduleExactlyOncePerDueTime(t *testing.T) {
	setup := newScheduleFixture(t)
	store, tenant, active := setup.schedules, setup.tenant, setup.workflow

	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	clock := &fixedClock{now: start}
	next, _ := scheduler.Next("0 * * * *", start)
	if _, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, Cron: "0 * * * *", Active: true, NextRunAt: &next,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var runs []queuedRun
	service := newService(t, store, clock, &runs)

	// Nothing is due yet.
	if queued, err := service.Tick(context.Background()); err != nil || queued != 0 {
		t.Fatalf("Tick() before due = (%d, %v), want (0, nil)", queued, err)
	}

	clock.Advance(time.Hour)
	if queued, err := service.Tick(context.Background()); err != nil || queued != 1 {
		t.Fatalf("Tick() at due = (%d, %v), want (1, nil)", queued, err)
	}

	// Ticking again at the same time must not re-fire: the claim advanced the
	// due time inside the same transaction that read it.
	if queued, err := service.Tick(context.Background()); err != nil || queued != 0 {
		t.Fatalf("Tick() repeated = (%d, %v), want (0, nil)", queued, err)
	}

	if len(runs) != 1 || runs[0].workflowID != active.ID {
		t.Fatalf("queued runs = %#v, want exactly one for the scheduled workflow", runs)
	}
	if runs[0].versionID == "" {
		t.Error("a scheduled run was queued without pinning the active revision")
	}

	schedules, err := store.List(context.Background(), tenant)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if schedules[0].LastRunAt == nil || !schedules[0].LastRunAt.Equal(start.Add(time.Hour)) {
		t.Errorf("lastRunAt = %v, want the due time", schedules[0].LastRunAt)
	}
	if schedules[0].NextRunAt == nil || !schedules[0].NextRunAt.Equal(start.Add(2*time.Hour)) {
		t.Errorf("nextRunAt = %v, want the following hour", schedules[0].NextRunAt)
	}
}

func TestTickAdvancesFromTheDueTimeSoASlowTickDoesNotDrift(t *testing.T) {
	setup := newScheduleFixture(t)
	store, tenant, active := setup.schedules, setup.tenant, setup.workflow

	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	due := start.Add(time.Hour)
	clock := &fixedClock{now: start}
	if _, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, Cron: "0 * * * *", Active: true, NextRunAt: &due,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var runs []queuedRun
	service := newService(t, store, clock, &runs)

	// The tick arrives 40 minutes late. The next run must still be the top of
	// the following hour, not 40 minutes past it.
	clock.Advance(100 * time.Minute)
	if _, err := service.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	schedules, _ := store.List(context.Background(), tenant)
	if want := start.Add(2 * time.Hour); schedules[0].NextRunAt == nil || !schedules[0].NextRunAt.Equal(want) {
		t.Errorf("nextRunAt = %v, want %s with no drift", schedules[0].NextRunAt, want)
	}
}

func TestTickIgnoresInactiveSchedules(t *testing.T) {
	setup := newScheduleFixture(t)
	store, tenant, active := setup.schedules, setup.tenant, setup.workflow

	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	due := start.Add(-time.Hour)
	if _, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, Cron: "0 * * * *", Active: false, NextRunAt: &due,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var runs []queuedRun
	service := newService(t, store, &fixedClock{now: start}, &runs)

	if queued, err := service.Tick(context.Background()); err != nil || queued != 0 {
		t.Fatalf("Tick() = (%d, %v), want an inactive schedule to be skipped", queued, err)
	}
}

func TestTickDeactivatesAScheduleWhoseWorkflowIsNoLongerActive(t *testing.T) {
	setup := newScheduleFixture(t)
	store, tenant, active := setup.schedules, setup.tenant, setup.workflow
	workflows := setup.workflows

	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	due := start.Add(-time.Minute)
	if _, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, Cron: "0 * * * *", Active: true, NextRunAt: &due,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := workflows.Deactivate(context.Background(), tenant, active.ID); err != nil {
		t.Fatalf("Deactivate() error = %v", err)
	}

	var runs []queuedRun
	service := newService(t, store, &fixedClock{now: start}, &runs)

	if queued, err := service.Tick(context.Background()); err != nil || queued != 0 {
		t.Fatalf("Tick() = (%d, %v), want no run for a deactivated workflow", queued, err)
	}
	// Leaving it due would make every tick retry work that can never succeed.
	schedules, _ := store.List(context.Background(), tenant)
	if schedules[0].Active || schedules[0].NextRunAt != nil {
		t.Errorf("schedule = %#v, want it deactivated with no due time", schedules[0])
	}
}

// TestTickRepairsAnImpossibleCronRatherThanFiringItAndDoesNotBlockOthers is
// BUG-g7ffj1's regression test at the claim level. Two rows simulate the ways
// an unfireable schedule reaches ClaimDue: one with the zero time a pre-fix
// Next used to store as nextRunAt, and one whose stored due time is real but
// whose cron — "0 0 31 2 *", February 31st — has no occurrence after it. A
// next() error used to abort the whole claim transaction, so this also proves
// a bad row cannot stop a healthy schedule beside it from firing.
func TestTickRepairsAnImpossibleCronRatherThanFiringItAndDoesNotBlockOthers(t *testing.T) {
	setup := newScheduleFixture(t)
	store, tenant, active := setup.schedules, setup.tenant, setup.workflow

	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)

	zero := time.Time{}
	if _, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, NodeID: "never-zero", Cron: "0 0 31 2 *", Active: true, NextRunAt: &zero,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	stale := start.Add(-time.Minute)
	if _, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, NodeID: "never-stale", Cron: "0 0 31 2 *", Active: true, NextRunAt: &stale,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if _, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, NodeID: "healthy", Cron: "0 * * * *", Active: true, NextRunAt: &start,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var runs []queuedRun
	service := newService(t, store, &fixedClock{now: start}, &runs)

	queued, err := service.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick() error = %v, want the impossible crons repaired rather than the tick aborted", err)
	}
	if queued != 1 || len(runs) != 1 || runs[0].triggerNodeID != "healthy" {
		t.Fatalf("Tick() queued %#v, want exactly the healthy schedule", runs)
	}

	schedules, err := store.List(context.Background(), tenant)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	for _, row := range schedules {
		if row.NodeID == "healthy" {
			continue
		}
		if row.Active || row.NextRunAt != nil {
			t.Errorf("schedule %q = %#v, want it deactivated with no due time", row.NodeID, row)
		}
	}
}

func TestNewRejectsAnIncompleteConfiguration(t *testing.T) {
	t.Parallel()

	if _, err := scheduler.New(scheduler.Options{}); err == nil {
		t.Error("New() accepted a scheduler with no store or queue")
	}
}

func newService(t *testing.T, store repository.ScheduleRepository, clock scheduler.Clock, runs *[]queuedRun) *scheduler.Service {
	t.Helper()
	service, err := scheduler.New(scheduler.Options{
		Schedules: store,
		Clock:     clock,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Queue: func(_ context.Context, tenantID, workflowID, versionID, triggerNodeID string, _ json.RawMessage) error {
			*runs = append(*runs, queuedRun{tenantID: tenantID, workflowID: workflowID, versionID: versionID, triggerNodeID: triggerNodeID})
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return service
}

// fixture is everything a scheduler test needs to reach the same database the
// schedule store writes to.
type fixture struct {
	schedules *repository.GORMScheduleStore
	workflows *repository.GORMWorkflowStore
	tenant    repository.TenantScope
	workflow  workflow.StoredWorkflow
}

// newScheduleFixture builds a migrated database holding one active workflow a
// schedule can legally target.
func newScheduleFixture(t *testing.T) fixture {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "scheduler.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	tenant := repository.TenantScope{ID: "tenant-a"}
	workflows := repository.NewWorkflowStore(db.DB)
	stored, err := workflows.SaveDraft(context.Background(), tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          "Scheduled",
		Nodes: []workflow.Node{{
			ID: "n1", Name: "Schedule", Type: nodes.ScheduleType, TypeVersion: workflow.V(1),
			Position: workflow.Position{}, Parameters: map[string]any{"cron": "0 * * * *"},
		}},
		Connections: []workflow.Connection{},
		Settings:    map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	active, err := workflows.Activate(context.Background(), tenant, stored.ID, registry)
	if err != nil {
		t.Fatalf("Activate() error = %v", err)
	}

	return fixture{
		schedules: repository.NewScheduleStore(db.DB),
		workflows: workflows,
		tenant:    tenant,
		workflow:  active,
	}
}

// TestScheduleQueuesItsOwnTriggerNode proves the scheduler names the node that
// fired. Without it a workflow carrying a webhook beside a nightly schedule
// would run the webhook too on every due tick.
func TestScheduleQueuesItsOwnTriggerNode(t *testing.T) {
	setup := newScheduleFixture(t)
	store, tenant, active := setup.schedules, setup.tenant, setup.workflow

	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	clock := &fixedClock{now: start}
	next, _ := scheduler.Next("0 * * * *", start)
	created, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, NodeID: "nightly-cron", Cron: "0 * * * *", Active: true, NextRunAt: &next,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var runs []queuedRun
	service := newService(t, store, clock, &runs)
	clock.Advance(time.Hour)
	if queued, err := service.Tick(context.Background()); err != nil || queued != 1 {
		t.Fatalf("Tick() = (%d, %v), want (1, nil)", queued, err)
	}

	if len(runs) != 1 {
		t.Fatalf("queued %d runs, want 1", len(runs))
	}
	if runs[0].triggerNodeID != created.NodeID {
		t.Errorf("triggerNodeID = %q, want %q — the run must start from the schedule that fired", runs[0].triggerNodeID, created.NodeID)
	}
}

// scheduleDocument is a workflow whose only node is a Schedule Trigger with the
// given rule.
func scheduleDocument(name string, timezone string, intervals ...map[string]any) workflow.Document {
	entries := make([]any, 0, len(intervals))
	for _, interval := range intervals {
		entries = append(entries, interval)
	}
	settings := map[string]any{}
	if timezone != "" {
		settings["timezone"] = timezone
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          name,
		Nodes: []workflow.Node{{
			ID: "n1", Name: "Schedule", Type: nodes.ScheduleType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"rule": map[string]any{"interval": entries}},
		}},
		Connections: []workflow.Connection{},
		Settings:    settings,
	}
}

// TestActivatingAWorkflowCreatesItsScheduleRows is the change that makes an
// imported schedule-driven workflow work at all.
//
// Before it, activation synced webhook bindings and nothing else, so a Schedule
// Trigger activated cleanly and then never fired: a row existed only if somebody
// called POST /api/v1/schedules by hand.
func TestActivatingAWorkflowCreatesItsScheduleRows(t *testing.T) {
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "activation.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	tenant := repository.TenantScope{ID: "tenant-a"}
	workflows := repository.NewWorkflowStore(db.DB).
		WithSchedules(scheduler.Extract(nodes.ScheduleType), scheduler.Next)
	schedules := repository.NewScheduleStore(db.DB)
	ctx := context.Background()

	// Two intervals on one node: "every weekday at 09:00 and again at 17:00".
	stored, err := workflows.SaveDraft(ctx, tenant, scheduleDocument("Twice daily", "Asia/Jakarta",
		map[string]any{"field": "days", "triggerAtHour": float64(9)},
		map[string]any{"field": "days", "triggerAtHour": float64(17)},
	))
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if rows, _ := schedules.List(ctx, tenant); len(rows) != 0 {
		t.Fatalf("a draft created %d schedule rows, want none until it is activated", len(rows))
	}

	if _, err := workflows.Activate(ctx, tenant, stored.ID, registry); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	rows, err := schedules.List(ctx, tenant)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("activation created %d rows, want one per interval", len(rows))
	}
	crons := map[string]bool{}
	for _, row := range rows {
		crons[row.Cron] = true
		if !row.Active || row.NextRunAt == nil {
			t.Errorf("row %#v is not due to run", row)
		}
		if row.Timezone != "Asia/Jakarta" {
			t.Errorf("row timezone = %q, want the workflow's", row.Timezone)
		}
	}
	if !crons["0 9 * * *"] || !crons["0 17 * * *"] {
		t.Errorf("crons = %#v, want both intervals", crons)
	}

	// Editing the rule and re-activating replaces the rows rather than adding
	// to them; a rule edited down to one interval must not leave the other
	// firing forever.
	edited := scheduleDocument("Twice daily", "Asia/Jakarta",
		map[string]any{"field": "hours", "hoursInterval": float64(6)})
	edited.ID = stored.ID
	if _, err := workflows.SaveDraft(ctx, tenant, edited); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if _, err := workflows.Activate(ctx, tenant, stored.ID, registry); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	rows, _ = schedules.List(ctx, tenant)
	if len(rows) != 1 || rows[0].Cron != "0 */6 * * *" {
		t.Fatalf("rows after the edit = %#v, want only the new interval", rows)
	}

	// Deactivating takes them away in the same commit, so nothing fires for a
	// workflow that is off.
	if _, err := workflows.Deactivate(ctx, tenant, stored.ID); err != nil {
		t.Fatalf("Deactivate() error = %v", err)
	}
	if rows, _ = schedules.List(ctx, tenant); len(rows) != 0 {
		t.Fatalf("rows after deactivation = %#v, want none", rows)
	}
}

// TestASchedulePastDueSkipsForwardRatherThanBuildingABacklog covers the case a
// process restart creates.
func TestASchedulePastDueSkipsForwardRatherThanBuildingABacklog(t *testing.T) {
	setup := newScheduleFixture(t)
	store, tenant, active := setup.schedules, setup.tenant, setup.workflow

	// Due a day ago, on an hourly schedule: twenty-four occurrences went by
	// while nothing was running. Firing all of them would spend the next
	// twenty-four ticks running yesterday's work.
	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	due := start.Add(-24 * time.Hour)
	if _, err := store.Create(context.Background(), tenant, repository.Schedule{
		WorkflowID: active.ID, NodeID: "n1", Cron: "0 * * * *", Active: true, NextRunAt: &due,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	clock := &fixedClock{now: start}
	var runs []queuedRun
	service := newService(t, store, clock, &runs)
	if queued, err := service.Tick(context.Background()); err != nil || queued != 1 {
		t.Fatalf("Tick() = (%d, %v), want the one missed run, not a backlog", queued, err)
	}

	rows, err := store.List(context.Background(), tenant)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(rows) != 1 || rows[0].NextRunAt == nil {
		t.Fatalf("rows = %#v, want one still-scheduled row", rows)
	}
	// The next run is ahead of now, not still a day behind.
	if !rows[0].NextRunAt.After(start) {
		t.Errorf("next run = %s, want a time after %s", rows[0].NextRunAt, start)
	}
	if queued, _ := service.Tick(context.Background()); queued != 0 {
		t.Errorf("a second tick queued %d more runs, so the backlog survived", queued)
	}
}

// However long the outage, a schedule that came due fires once. One of every
// minute that was off for three days fired nine times, once a tick, because the
// skipping gave up after 512 steps and left the next run in the past.
func TestALongOutageFiresAFrequentScheduleOnce(t *testing.T) {
	setup := newScheduleFixture(t)
	start := time.Date(2026, 9, 5, 10, 0, 7, 0, time.UTC)
	due := start.Add(-72 * time.Hour).Truncate(time.Minute)
	if _, err := setup.schedules.Create(context.Background(), setup.tenant, repository.Schedule{
		WorkflowID: setup.workflow.ID, NodeID: "n1", Cron: "* * * * *", Active: true, NextRunAt: &due,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	clock := &fixedClock{now: start}
	var runs []queuedRun
	service := newService(t, setup.schedules, clock, &runs)
	for range 4 {
		if _, err := service.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
	}
	if len(runs) != 1 {
		t.Errorf("fired %d times after the outage, want once", len(runs))
	}
	clock.now = start.Add(time.Minute)
	if queued, err := service.Tick(context.Background()); err != nil || queued != 1 {
		t.Errorf("a minute later Tick() = (%d, %v), want the usual run", queued, err)
	}
}

// A workflow that names no zone runs in the instance's zone, not in UTC.
//
// n8n keeps the zone on the workflow and resolves the DEFAULT sentinel — what
// most exports carry — to the instance's GENERIC_TIMEZONE. This installation
// had no instance zone at all, so every imported "every day at 09:00" fired at
// 09:00 UTC, which in Jakarta is four in the afternoon. Silent, and wrong for
// everyone who does not live in Greenwich.
func TestAnUnnamedWorkflowTimezoneResolvesToTheInstanceZone(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	daily := map[string]any{"field": "days", "triggerAtHour": float64(9)}
	extract := scheduler.DefaultTimezone(scheduler.Extract(nodes.ScheduleType), "Asia/Jakarta")

	// Absent, and n8n's own DEFAULT sentinel, mean the same thing.
	for _, named := range []string{"", "DEFAULT", " default "} {
		rows := extract(scheduleDocument("Daily", named, daily))
		if len(rows) != 1 {
			t.Fatalf("extract(%q) returned %d rows, want one", named, len(rows))
		}
		if rows[0].Timezone != "Asia/Jakarta" {
			t.Errorf("timezone for %q = %q, want the instance zone", named, rows[0].Timezone)
		}
	}

	// An author's own zone is left exactly as written: the instance zone is a
	// default, not an override.
	rows := extract(scheduleDocument("Daily", "America/New_York", daily))
	if rows[0].Timezone != "America/New_York" {
		t.Errorf("timezone = %q, want the workflow's own", rows[0].Timezone)
	}

	// And the resolved zone is the one the schedule is actually evaluated in:
	// nine in Jakarta is two in the morning UTC.
	jakarta := extract(scheduleDocument("Daily", "", daily))
	spec := scheduler.InZone(jakarta[0].Cron, jakarta[0].Timezone)
	next, err := scheduler.Next(spec, time.Date(2026, time.September, 5, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Next() error = %v", err)
	}
	if want := time.Date(2026, time.September, 5, 2, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Errorf("next run = %s, want %s (09:00 in Jakarta)", next, want)
	}

	// No instance zone configured: nothing is relabelled, and an unnamed zone
	// keeps meaning UTC.
	plain := scheduler.DefaultTimezone(scheduler.Extract(nodes.ScheduleType), "")
	if rows := plain(scheduleDocument("Daily", "DEFAULT", daily)); rows[0].Timezone != "" {
		t.Errorf("timezone without an instance default = %q, want it left unnamed", rows[0].Timezone)
	}

	// A zone that does not load is never written into the row: robfig refuses a
	// TZ= naming a zone it cannot load, so an operator's typo would stop the
	// schedule firing altogether instead of merely mislabelling it.
	broken := scheduler.DefaultTimezone(scheduler.Extract(nodes.ScheduleType), "Mars/Olympus")
	rows = broken(scheduleDocument("Daily", "", daily))
	if rows[0].Timezone != "" {
		t.Errorf("timezone for an unresolvable instance zone = %q, want it left unnamed", rows[0].Timezone)
	}
	if _, err := scheduler.Next(scheduler.InZone(rows[0].Cron, rows[0].Timezone), time.Now().UTC()); err != nil {
		t.Errorf("Next() error = %v, want a schedule that still fires", err)
	}
}

// The schedule dialog's preview (FEAT-3t112f) reads its sentence and its times
// from this package, so both are pinned here beside Next: the words come from
// the parsed schedule, which is why three spellings of one set of weekdays
// read as one sentence.
// A rule that is counted from its last run has `*/N` in its expression, which
// read by itself lists the 1st, the 3rd and the 5th.
func TestDescribeEverySaysWhatIsCounted(t *testing.T) {
	for _, testCase := range []struct {
		cron   string
		every  int
		unit   string
		en, id string
	}{
		{"0 9 */2 * *", 2, "days", "At 09:00, every 2 days", "Pukul 09.00, setiap 2 hari"},
		{"0 9 31 */5 *", 5, "months", "At 09:00, on day 31, every 5 months", "Pukul 09.00, tanggal 31, setiap 5 bulan"},
		{"0 9 * * 1", 2, "weeks", "At 09:00, Monday, every 2 weeks", "Pukul 09.00, Senin, setiap 2 minggu"},
		{"0 */5 * * *", 5, "hours", "Every 5 hours at :00", "Setiap 5 jam pada menit 00"},
		{"*/45 * * * *", 45, "minutes", "Every 45 minutes", "Setiap 45 menit"},
		{"0 9 * * *", 1, "days", "At 09:00, every day", "Pukul 09.00, setiap hari"},
	} {
		for locale, want := range map[string]string{"en": testCase.en, "id": testCase.id} {
			if got, err := scheduler.DescribeEvery(testCase.cron, testCase.every, testCase.unit, locale); err != nil || got != want {
				t.Errorf("DescribeEvery(%q, %d, %q, %q) = %q, %v, want %q", testCase.cron, testCase.every, testCase.unit, locale, got, err, want)
			}
		}
	}
}

func TestDescribeReadsTheParsedScheduleBackInWords(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		cron, locale, want string
	}{
		{"* * * * *", "en", "Every minute"},
		{"*/5 * * * *", "en", "Every 5 minutes"},
		{"0 * * * *", "en", "Every hour at :00"},
		{"30 */6 * * *", "en", "Every 6 hours at :30"},
		{"0 9 * * *", "en", "At 09:00, every day"},
		{"0 9 * * 1-5", "en", "At 09:00, Monday to Friday"},
		{"0 9 * * MON-FRI", "en", "At 09:00, Monday to Friday"},
		{"0 9 * * 1,2,3,4,5", "en", "At 09:00, Monday to Friday"},
		// The zone prefix changes when the schedule fires, not what it says.
		{"TZ=Asia/Jakarta 0 9,17 * * 1,3", "en", "At 09:00 and 17:00, Monday and Wednesday"},
		{"0 0 1 * *", "en", "At 00:00, on day 1 of the month"},
		// Both day fields restricted: the parser fires on either.
		{"0 0 1,15 * 1", "en", "At 00:00, on day 1 and 15 of the month or Monday"},
		{"15 8 * 1-3 *", "en", "At 08:15, every day, in January to March"},
		{"0 9-17 * * *", "en", "Every hour from 09:00 to 17:00, every day"},
		{"*/15 9-17 * * 1-5", "en", "Every 15 minutes during hours 9 to 17, Monday to Friday"},
		{"0,20 * * * *", "en", "At minutes 0 and 20 past every hour"},
		{"*/30 * * * * *", "en", "Every 30 seconds"},
		{"30 0 9 * * *", "en", "At 09:00, at seconds 30, every day"},
		{"0 9 * * 1-5", "id", "Pukul 09.00, Senin sampai Jumat"},
		{"*/5 * * * *", "id", "Setiap 5 menit"},
		{"0 0 1 * *", "id", "Pukul 00.00, tanggal 1 setiap bulan"},
		// An unknown locale reads as English rather than failing.
		{"0 9 * * *", "fr", "At 09:00, every day"},
	} {
		got, err := scheduler.Describe(testCase.cron, testCase.locale)
		if err != nil {
			t.Errorf("Describe(%q) error = %v", testCase.cron, err)
			continue
		}
		if got != testCase.want {
			t.Errorf("Describe(%q, %q) = %q, want %q", testCase.cron, testCase.locale, got, testCase.want)
		}
	}

	if _, err := scheduler.Describe("every day at 9", "en"); err == nil {
		t.Error("Describe() accepted an expression the parser refuses")
	}
}

func TestUpcomingWalksNextSoAPreviewMatchesTheScheduler(t *testing.T) {
	t.Parallel()

	after := time.Date(2026, 9, 4, 10, 0, 0, 0, time.UTC) // a Friday
	const cron = "TZ=Asia/Jakarta 0 9 * * 1-5"
	times, err := scheduler.Upcoming(cron, after, 3)
	if err != nil {
		t.Fatalf("Upcoming() error = %v", err)
	}
	// Nine in Jakarta is 02:00 UTC, and the weekend is skipped.
	want := []time.Time{
		time.Date(2026, 9, 7, 2, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 8, 2, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 9, 2, 0, 0, 0, time.UTC),
	}
	if len(times) != len(want) {
		t.Fatalf("Upcoming() = %v, want %v", times, want)
	}
	cursor := after
	for index, got := range times {
		if !got.Equal(want[index]) {
			t.Errorf("Upcoming()[%d] = %s, want %s", index, got, want[index])
		}
		// Each time is exactly what the scheduler's own Next answers.
		next, err := scheduler.Next(cron, cursor)
		if err != nil || !next.Equal(got) {
			t.Errorf("Next(after %s) = %s, %v; the preview says %s", cursor, next, err, got)
		}
		cursor = got
	}
	if got := scheduler.Zone(cron); got != "Asia/Jakarta" {
		t.Errorf("Zone() = %q, want Asia/Jakarta", got)
	}
	if got := scheduler.Zone("0 9 * * *"); got != "UTC" {
		t.Errorf("Zone() without a prefix = %q, want UTC", got)
	}

	if _, err := scheduler.Upcoming("0 0 31 2 *", after, 3); !errors.Is(err, scheduler.ErrNeverFires) {
		t.Errorf("Upcoming() of an impossible cron error = %v, want ErrNeverFires", err)
	}
	if many, err := scheduler.Upcoming("* * * * *", after, 500); err != nil || len(many) != scheduler.MaxUpcoming {
		t.Errorf("Upcoming(500) returned %d times, %v; want the %d-time bound", len(many), err, scheduler.MaxUpcoming)
	}
}

// Every zone the server offers must be one its scheduler reads: the list is
// what the schedule dialog's timezone picker shows.
func TestZonesListsOnlyZonesTheSchedulerAccepts(t *testing.T) {
	t.Parallel()

	zones := scheduler.Zones()
	if len(zones) == 0 || zones[0] != "UTC" {
		t.Fatalf("Zones() = %v, want UTC first", zones)
	}
	for _, zone := range zones {
		if err := scheduler.Validate(scheduler.InZone("0 9 * * *", zone)); err != nil {
			t.Errorf("Zones() offers %q, which the scheduler refuses: %v", zone, err)
		}
	}
	// A host without a zone database lists UTC alone, which is why the check
	// for a real zone is conditional on the database being there.
	if _, err := time.LoadLocation("Asia/Jakarta"); err == nil && len(zones) > 1 {
		found := false
		for _, zone := range zones {
			found = found || zone == "Asia/Jakarta"
		}
		if !found {
			t.Errorf("Zones() has %d zones but not Asia/Jakarta", len(zones))
		}
	}
}

// panickingSchedules panics when it is asked what is due.
type panickingSchedules struct {
	repository.ScheduleRepository
	asked chan struct{}
}

func (schedules panickingSchedules) ClaimDue(context.Context, time.Time, func(string, time.Time) (time.Time, error)) ([]repository.DueSchedule, error) {
	schedules.asked <- struct{}{}
	panic("a bug")
}

// A panic in a tick ends that tick, and the next one comes.
func TestAPanicInATickDoesNotStopTheScheduler(t *testing.T) {
	schedules := panickingSchedules{asked: make(chan struct{})}
	service, err := scheduler.New(scheduler.Options{
		Schedules: schedules, Interval: time.Millisecond, Logger: slog.New(slog.DiscardHandler),
		Queue: func(context.Context, string, string, string, string, json.RawMessage) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)
	for range 2 {
		select {
		case <-schedules.asked:
		case <-time.After(5 * time.Second):
			t.Fatal("the scheduler stopped")
		}
	}
}

// A schedule whose run panics as it is queued does not take the others due at
// the same moment with it.
func TestAPanicWhileQueueingLosesThatScheduleAlone(t *testing.T) {
	setup := newScheduleFixture(t)
	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	for range 2 {
		if _, err := setup.schedules.Create(context.Background(), setup.tenant, repository.Schedule{WorkflowID: setup.workflow.ID, Cron: "0 * * * *", Active: true, NextRunAt: &start}); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	service, err := scheduler.New(scheduler.Options{
		Schedules: setup.schedules, Clock: &fixedClock{now: start}, Logger: slog.New(slog.DiscardHandler),
		Queue: func(context.Context, string, string, string, string, json.RawMessage) error {
			if calls++; calls == 1 {
				panic("a bug")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if queued, err := service.Tick(context.Background()); err != nil || queued != 1 || calls != 2 {
		t.Errorf("Tick() = (%d, %v) after %d calls, want the second one queued", queued, err, calls)
	}
}

// A workspace without runs left for the month passes over its due times. The engine
// said so once, so the scheduler does not log each of them.
func TestATimeWithoutRunsLeftIsPassedOverQuietly(t *testing.T) {
	setup := newScheduleFixture(t)
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if _, err := setup.schedules.Create(t.Context(), setup.tenant, repository.Schedule{WorkflowID: setup.workflow.ID, Cron: "0 * * * *", Active: true, NextRunAt: &start}); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	var refusal error = &execution.MonthlyLimitError{}
	clock, queued := &fixedClock{now: start}, 0
	service, err := scheduler.New(scheduler.Options{
		Schedules: setup.schedules, Clock: clock, Logger: slog.New(slog.NewTextHandler(&log, nil)),
		Queue: func(context.Context, string, string, string, string, json.RawMessage) error {
			if refusal == nil {
				queued++
			}
			return refusal
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if count, err := service.Tick(t.Context()); err != nil || count != 0 {
			t.Fatalf("Tick() = %d, %v", count, err)
		}
		clock.Advance(time.Hour)
	}
	if log.Len() != 0 {
		t.Errorf("logged %s", log.String())
	}
	refusal = nil
	if count, err := service.Tick(t.Context()); err != nil || count != 1 || queued != 1 {
		t.Errorf("the first time with runs left queued %d, %v; want its own run and none of those before", count, err)
	}
}

// Crontab and n8n write Sunday as 0 or as 7.
func TestSundayMayBeSeven(t *testing.T) {
	t.Parallel()
	saturday := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	for expression, same := range map[string]string{
		"0 9 * * 7": "0 9 * * 0", "TZ=Asia/Jakarta 0 9 * * 7": "TZ=Asia/Jakarta 0 9 * * 0", "30 0 9 * * 7": "30 0 9 * * 0",
		"0 9 * * 6-7": "0 9 * * 6,0", "0 9 * * 0-7": "0 9 * * *", "0 9 * * 1-7/2": "0 9 * * 1,3,5,0", "0 9 * * 3,7 ": "0 9 * * 3,0", "0 9 * * */7": "0 9 * * 0",
	} {
		got, want := saturday, saturday
		for range 10 {
			var gotErr, wantErr error
			got, gotErr = scheduler.Next(expression, got)
			want, wantErr = scheduler.Next(same, want)
			if gotErr != nil || wantErr != nil || !got.Equal(want) {
				t.Errorf("%q runs at %v (%v), want %v (%v) as %q", expression, got, gotErr, want, wantErr, same)
				break
			}
		}
	}
	for _, expression := range []string{"0 9 * * 8", "0 9 * * 5-8", "0 9 * 7", "7", "", "0 9 7 7 9"} {
		if at, err := scheduler.Next(expression, saturday); err == nil {
			t.Errorf("%q runs at %v, want an error", expression, at)
		}
	}
	if words, err := scheduler.Describe("0 9 * * 7", "en"); err != nil || words != "At 09:00, Sunday" {
		t.Errorf("Describe() = %q, %v", words, err)
	}
}

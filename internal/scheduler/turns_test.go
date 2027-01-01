package scheduler_test

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A tenant with more schedules due than one claim takes has all of them run, and
// another tenant's, due after all of those, does not wait for them.
func TestAThousandDueSchedulesOfOneTenantDoNotHoldUpAnother(t *testing.T) {
	setup := newScheduleFixture(t)
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	other := repository.TenantScope{ID: "tenant-b"}
	stored, err := setup.workflows.SaveDraft(context.Background(), other, scheduleDocument("Small", "", map[string]any{"field": "hours"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := setup.workflows.Activate(context.Background(), other, stored.ID, registry); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	add := func(tenant repository.TenantScope, id string, due time.Time) {
		t.Helper()
		if _, err := setup.schedules.Create(context.Background(), tenant, repository.Schedule{
			WorkflowID: id, NodeID: "n", Cron: "0 * * * *", Active: true, NextRunAt: &due,
		}); err != nil {
			t.Fatal(err)
		}
	}
	const many = 2*repository.SchedulesPerClaim + 7
	for range many {
		add(setup.tenant, setup.workflow.ID, start.Add(time.Hour))
	}
	add(other, stored.ID, start.Add(time.Hour+time.Second))

	var runs []queuedRun
	clock := &fixedClock{now: start.Add(time.Hour + time.Minute)}
	service := newService(t, setup.schedules, clock, &runs)
	if queued, err := service.Tick(context.Background()); err != nil || queued != many+1 {
		t.Fatalf("Tick() = (%d, %v), want all %d", queued, err, many+1)
	}
	for place, run := range runs {
		if run.tenantID == other.ID {
			if place > repository.SchedulesPerClaim {
				t.Errorf("the other tenant's run is number %d, want it after %d of the first at most", place+1, repository.SchedulesPerClaim)
			}
			return
		}
	}
	t.Error("the other tenant's schedule did not run")
}

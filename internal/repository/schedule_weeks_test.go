package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The rest of "every N weeks" is tested in internal/scheduler. This is what the
// two databases have to agree on.
func TestTheWeeksOfAScheduleAreKeptInBothDatabases(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, tenant := context.Background(), repository.TenantScope{ID: "drv-weeks"}
		catalogue := node.NewRegistry()
		if err := nodes.RegisterAll(catalogue); err != nil {
			t.Fatal(err)
		}
		extract := scheduler.Extract(nodes.ScheduleType)
		workflows := repository.NewWorkflowStore(db.DB).WithSchedules(extract, scheduler.Next)
		schedules := repository.NewScheduleStore(db.DB).WithTriggers(extract, scheduler.Next)
		trigger := func(id string) workflow.Node {
			return workflow.Node{ID: id, Name: id, Type: nodes.ScheduleType, TypeVersion: workflow.V(1), Parameters: map[string]any{
				"rule": map[string]any{"interval": []any{map[string]any{"field": "weeks", "weeksInterval": float64(2), "triggerAtDay": []any{float64(1)}}}},
			}}
		}
		document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_drv_weeks", Name: "Weeks",
			Nodes: []workflow.Node{trigger("kept"), trigger("deleted")}, Connections: []workflow.Connection{}, Settings: map[string]any{}}
		publish := func() {
			t.Helper()
			if _, err := workflows.SaveDraft(ctx, tenant, document); err != nil {
				t.Fatal(err)
			}
			if _, err := workflows.Activate(ctx, tenant, document.ID, catalogue); err != nil {
				t.Fatal(err)
			}
		}
		list := func(want int) []repository.Schedule {
			t.Helper()
			rows, err := schedules.List(ctx, tenant)
			if err != nil || len(rows) != want {
				t.Fatalf("List() = %#v, %v, want %d rows", rows, err, want)
			}
			return rows
		}

		publish()
		due := *list(2)[0].NextRunAt
		// Rows from before the column, which ran a week before this due time.
		if err := db.Table("schedules").Where("tenant_id = ?", tenant.ID).
			Updates(map[string]any{"weeks": 0, "last_run_at": due.AddDate(0, 0, -7)}).Error; err != nil {
			t.Fatal(err)
		}
		if claimed, err := schedules.ClaimDue(ctx, due, scheduler.Next); err != nil || len(claimed) != 0 {
			t.Fatalf("ClaimDue() in a week to leave out = %#v, %v, want nothing", claimed, err)
		}
		for _, row := range list(2) {
			if row.Every != 2 || !row.NextRunAt.Equal(due.AddDate(0, 0, 7)) || !row.LastRunAt.Equal(due.AddDate(0, 0, -7)) {
				t.Errorf("row after the week left out = %#v, want the run a week on", row)
			}
		}

		if _, err := workflows.Deactivate(ctx, tenant, document.ID); err != nil {
			t.Fatal(err)
		}
		for _, row := range list(2) {
			if row.Active || row.NextRunAt != nil {
				t.Errorf("row of a workflow that is off = %#v", row)
			}
		}
		if claimed, err := schedules.ClaimDue(ctx, due.AddDate(0, 0, 7), scheduler.Next); err != nil || len(claimed) != 0 {
			t.Fatalf("ClaimDue() while the workflow is off = %#v, %v, want nothing", claimed, err)
		}
		document.Nodes = document.Nodes[:1]
		publish()
		if row := list(1)[0]; row.NodeID != "kept" || row.LastRunAt == nil || !row.NextRunAt.Equal(due.AddDate(0, 0, 7)) {
			t.Errorf("row after switching on again = %#v, want the count kept until %s", row, due.AddDate(0, 0, 7))
		}
		claimed, err := schedules.ClaimDue(ctx, due.AddDate(0, 0, 7).Add(time.Second), scheduler.Next)
		if err != nil || len(claimed) != 1 || !claimed[0].Schedule.NextRunAt.Equal(due.AddDate(0, 0, 21)) {
			t.Fatalf("ClaimDue() in the week that counts = %#v, %v, want a run and the next two weeks on", claimed, err)
		}
	})
}

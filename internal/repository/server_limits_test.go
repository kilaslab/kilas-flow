package repository_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/migrations"
	"github.com/kilaslab/kilas-flow/nodes"
)

func plainNode(id string) workflow.Node {
	return workflow.Node{ID: id, Name: "Node " + id, Type: "kilasflow.manual", TypeVersion: workflow.V(1)}
}

func documentOf(id string, steps ...workflow.Node) workflow.Document {
	return workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: id, Name: id,
		Nodes: steps, Connections: []workflow.Connection{}, Settings: map[string]any{}}
}

// PostgreSQL cannot store the run of a node whose id is over 64 characters or
// holds a NUL. The save says so, where the run used to fail; on SQLite such a
// workflow works and goes on working.
func TestANodeIDTheDatabaseCannotStoreIsRefusedOnSave(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, tenant := context.Background(), repository.TenantScope{ID: "drv-node-id"}
		workflows, executions := repository.NewWorkflowStore(db.DB), repository.NewExecutionStore(db.DB)
		refusing := db.Dialector.Name() != "sqlite"
		check := func(what string, err error, want bool) {
			t.Helper()
			var problems *workflow.ValidationErrors
			if want && (!errors.As(err, &problems) || problems.Issues[0].Path != "/nodes/0/id") || !want && err != nil {
				t.Errorf("%s: %v, want a refusal: %v", what, err, want)
			}
		}
		save := func(id string, steps ...workflow.Node) error {
			_, err := workflows.SaveDraft(ctx, tenant, documentOf(id, steps...))
			return err
		}
		long := strings.Repeat("é", 65)
		check("64 characters", save("wf_id_64", plainNode(long[2:])), false)
		check("65 characters", save("wf_id_65", plainNode(long)), refusing)
		check("a NUL", save("wf_id_nul", plainNode("a\x00b")), refusing)

		draft := documentOf("wf_id_64", plainNode(long))
		_, err := executions.QueueManualRun(ctx, tenant, driverCatalog(), repository.ManualRun{WorkflowID: draft.ID, Draft: &draft})
		check("a run of a draft", err, refusing)

		// Saved by a version that did not look.
		if err := save("wf_id_old", plainNode("first")); err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("UPDATE workflow_versions SET definition = ? WHERE workflow_id = ?",
			[]byte(`{"schemaVersion":1,"id":"wf_id_old","name":"old","nodes":[{"id":"`+long+`","name":"Old","type":"kilasflow.manual","typeVersion":1}],"connections":[],"settings":{}}`), "wf_id_old").Error; err != nil {
			t.Fatal(err)
		}
		check("the id of an earlier revision", save("wf_id_old", plainNode(long), plainNode("added")), false)
	})
}

// A workflow is published with so many schedule intervals at most, and one that
// is live with more goes on.
func TestAWorkflowHasALimitOfScheduleIntervals(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, tenant := context.Background(), repository.TenantScope{ID: "drv-intervals"}
		catalogue := node.NewRegistry()
		if err := nodes.RegisterAll(catalogue); err != nil {
			t.Fatal(err)
		}
		extract := scheduler.Extract(nodes.ScheduleType)
		workflows := repository.NewWorkflowStore(db.DB).WithSchedules(extract, scheduler.Next)
		schedules := repository.NewScheduleStore(db.DB).WithTriggers(extract, scheduler.Next)
		trigger := func(id string, count int) workflow.Node {
			intervals := make([]any, count)
			for index := range intervals {
				intervals[index] = map[string]any{"field": "days", "daysInterval": float64(1), "triggerAtHour": float64(index % 24)}
			}
			return workflow.Node{ID: id, Name: id, Type: nodes.ScheduleType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"rule": map[string]any{"interval": intervals}}}
		}
		publish := func(store *repository.GORMWorkflowStore, counts ...int) error {
			t.Helper()
			document := documentOf("wf_intervals")
			for index, count := range counts {
				document.Nodes = append(document.Nodes, trigger([]string{"one", "two"}[index], count))
			}
			if _, err := workflows.SaveDraft(ctx, tenant, document); err != nil {
				t.Fatal(err)
			}
			_, err := store.Activate(ctx, tenant, document.ID, catalogue)
			return err
		}
		rows := func(want int) {
			t.Helper()
			if found, err := schedules.List(ctx, tenant); err != nil || len(found) != want {
				t.Fatalf("schedules = %d, %v, want %d", len(found), err, want)
			}
		}

		if err := publish(workflows, 60, 40); err != nil {
			t.Fatal(err)
		}
		rows(100)
		var problems *workflow.ValidationErrors
		if err := publish(workflows, 60, 41); !errors.As(err, &problems) || problems.Issues[0].Path != "/nodes/1/parameters/rule" {
			t.Errorf("101 intervals: %v, want a refusal on the second trigger", err)
		}
		rows(100)

		// Published by a version without the limit, and without the rows here.
		if err := publish(repository.NewWorkflowStore(db.DB), 130); err != nil {
			t.Fatal(err)
		}
		if err := publish(workflows, 120); err != nil {
			t.Errorf("a live workflow with 130 intervals may not go on with 120: %v", err)
		}
		rows(120)
	})
}

// Only a database no server has run on gets the defaults of a new server.
func TestOnlyANewDatabaseGetsTheNewDefaults(t *testing.T) {
	var opened *database.DB
	eachInstallationDatabaseOpened(t, func(db *database.DB) { opened = db }, func(t *testing.T, open func() *repository.GORMAuthStore) {
		store := open()
		if got := signInState(t, store).DefaultsVersion; got != 1 {
			t.Fatalf("a new database has the defaults of version %d, want 1", got)
		}
		if _, err := store.EnsureTenant(t.Context(), repository.OperatorTenantID, "operator"); err != nil {
			t.Fatal(err)
		}
		folder := opened.Dialector.Name()
		for _, direction := range []string{"down", "up"} {
			script, err := migrations.FS.ReadFile(folder + "/000076_installation_defaults." + direction + ".sql")
			if err != nil {
				t.Fatal(err)
			}
			for statement := range strings.SplitSeq(string(script), ";\n") {
				if strings.TrimSpace(statement) != "" {
					if err := opened.Exec(statement).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		if got := signInState(t, store).DefaultsVersion; got != 0 {
			t.Errorf("a database a server has run on has the defaults of version %d, want 0", got)
		}
	})
}

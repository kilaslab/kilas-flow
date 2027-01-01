package repository_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A workflow saved before steps that find nothing ended their branch goes on
// as it was saved, wherever it is read, until somebody switches that off. A
// tab from before the upgrade and a backend that sends its own copy don't.
func TestAWorkflowFromBeforeKeepsItsEmptyItems(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, tenant := context.Background(), repository.TenantScope{ID: "drv-defaults"}
		store := repository.NewWorkflowStore(db.DB)
		document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_defaults", Name: "Defaults",
			Nodes: []workflow.Node{
				{ID: "call", Name: "Call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1), Settings: map[string]any{"retryOnFail": true}},
				{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1)},
			}, Connections: []workflow.Connection{}, Settings: map[string]any{}}
		save := func(document workflow.Document) workflow.StoredWorkflow {
			t.Helper()
			stored, err := store.SaveDraft(ctx, tenant, document)
			if err != nil {
				t.Fatal(err)
			}
			return stored
		}
		expect := func(when string, document workflow.Document, want bool) {
			t.Helper()
			if got := workflow.KeepsOldResults(document.Nodes[0].Settings); got != want || document.Nodes[0].Settings["retryOnFail"] != true {
				t.Errorf("%s: settings = %v, want the empty item kept = %v", when, document.Nodes[0].Settings, want)
			}
			if len(document.Nodes[1].Settings) != 0 {
				t.Errorf("%s: a step that did not change has settings %v", when, document.Nodes[1].Settings)
			}
		}

		first := save(document)
		expect("a new workflow", first.LatestVersion.Document, false)
		if err := db.Table("workflow_versions").Where("tenant_id = ?", tenant.ID).Update("defaults_version", 0).Error; err != nil {
			t.Fatal(err)
		}
		before, err := store.Get(ctx, tenant, document.ID)
		if err != nil {
			t.Fatal(err)
		}
		expect("one from before", before.LatestVersion.Document, true)

		expect("saved as it was read", save(before.LatestVersion.Document).LatestVersion.Document, true)
		expect("replaced by a copy that doesn't know the setting", save(document).LatestVersion.Document, true)
		another := document
		another.Nodes = append([]workflow.Node{{ID: "new", Name: "New", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1)}}, document.Nodes...)
		if got := save(another).LatestVersion.Document; workflow.KeepsOldResults(got.Nodes[0].Settings) || !workflow.KeepsOldResults(got.Nodes[1].Settings) {
			t.Errorf("a step added later = %v, the one from before = %v", got.Nodes[0].Settings, got.Nodes[1].Settings)
		}
		switched := before.LatestVersion.Document
		switched.Nodes[0].Settings[workflow.OldResultsSetting] = false
		expect("switched off", save(switched).LatestVersion.Document, false)
		expect("saved without the setting after that", save(document).LatestVersion.Document, false)

		restored, err := store.RestoreVersion(ctx, tenant, document.ID, first.LatestVersion.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		expect("the old revision restored", restored.LatestVersion.Document, true)
	})
}

// A draft run is stored without saying when it was written, and can wait while
// the server is upgraded.
func TestADraftRunKeepsTheResultsOfItsWorkflow(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, tenant := context.Background(), repository.TenantScope{ID: "drv-defaults-run"}
		store, executions := repository.NewWorkflowStore(db.DB), repository.NewExecutionStore(db.DB)
		document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_defaults_run", Name: "Defaults",
			Nodes: []workflow.Node{
				{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
				{ID: "call", Name: "Call", Type: "kilasflow.postgres", TypeVersion: workflow.V(1)},
			}, Connections: []workflow.Connection{{ID: "c", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "manual", Port: "main"}, Target: workflow.Endpoint{NodeID: "call", Port: "main"}}}, Settings: map[string]any{}}
		if _, err := store.SaveDraft(ctx, tenant, document); err != nil {
			t.Fatal(err)
		}
		catalog := driverCatalog()
		catalog["kilasflow.postgres"] = workflow.NodeDefinition{Type: "kilasflow.postgres", Version: workflow.V(1),
			Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}}
		ran := func() (execution.Record, bool) {
			t.Helper()
			draft := document
			record, err := executions.QueueManualRun(ctx, tenant, catalog, repository.ManualRun{WorkflowID: document.ID, Draft: &draft})
			if err != nil {
				t.Fatal(err)
			}
			got, err := executions.RanDocument(ctx, tenant, record)
			if err != nil {
				t.Fatal(err)
			}
			return record, workflow.KeepsOldResults(got.Nodes[1].Settings)
		}

		waiting, old := ran()
		if old {
			t.Error("a draft of a new workflow gives the old results")
		}
		// As version 0.1.0 stored it.
		stored, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Table("execution_plans").Where("execution_id = ?", waiting.ID).Update("draft_definition", stored).Error; err != nil {
			t.Fatal(err)
		}
		if got, err := executions.RanDocument(ctx, tenant, waiting); err != nil || !workflow.KeepsOldResults(got.Nodes[1].Settings) {
			t.Errorf("a draft that waited during the upgrade = %v, %v, want the old results", got.Nodes, err)
		}

		if err := db.Table("workflow_versions").Where("tenant_id = ?", tenant.ID).Update("defaults_version", 0).Error; err != nil {
			t.Fatal(err)
		}
		if _, old := ran(); !old {
			t.Error("a draft from a tab that was open during the upgrade gives the new results")
		}
	})
}

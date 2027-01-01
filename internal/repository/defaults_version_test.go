package repository_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A workflow saved before steps that find nothing ended their branch goes on
// as it was saved, wherever it is read, until somebody saves it without the
// setting that says so.
func TestAWorkflowFromBeforeKeepsItsEmptyItems(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, tenant := context.Background(), repository.TenantScope{ID: "tenant-defaults"}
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
		switched := before.LatestVersion.Document
		switched.Nodes[0].Settings[workflow.OldResultsSetting] = false
		expect("switched off", save(switched).LatestVersion.Document, false)
		expect("saved without the setting", save(document).LatestVersion.Document, false)

		restored, err := store.RestoreVersion(ctx, tenant, document.ID, first.LatestVersion.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		expect("the old revision restored", restored.LatestVersion.Document, true)
	})
}

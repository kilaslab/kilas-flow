package repository_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Of several people who save at the same moment from the same revision one is
// kept, and the others are told. A check before the save let more than one
// through on PostgreSQL, and the last replaced the rest without a word.
func TestSavesAtOnceFromOneRevisionKeepOne(t *testing.T) {
	// Not parallel: see TestEndpointOverlapPolicy.
	eachDriver(t, func(t *testing.T, db *database.DB) {
		store := repository.NewWorkflowStore(db.DB)
		scope := repository.TenantScope{ID: "drv-guard-a"}
		document := func(name string) workflow.Document {
			return workflow.Document{
				ID: "wf_drv_guard", SchemaVersion: workflow.CurrentSchemaVersion, Name: name,
				Nodes: []workflow.Node{}, Connections: []workflow.Connection{}, Settings: map[string]any{},
			}
		}
		first, err := store.SaveDraft(context.Background(), scope, document("first"))
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}

		const people = 8
		refused := make([]error, people)
		var saving sync.WaitGroup
		for i := range people {
			saving.Go(func() {
				_, refused[i] = store.SaveDraftFrom(context.Background(), scope, first.LatestVersion.ID, document(fmt.Sprint("edit ", i)))
			})
		}
		saving.Wait()
		kept := 0
		for i, err := range refused {
			switch {
			case err == nil:
				kept++
			case !errors.Is(err, repository.ErrRevisionChanged):
				t.Errorf("save %d error = %v, want ErrRevisionChanged", i, err)
			}
		}
		stored, err := store.Get(context.Background(), scope, "wf_drv_guard")
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if kept != 1 || stored.LatestVersion.Revision != 2 {
			t.Errorf("%d saves kept, latest revision %d, want one save and revision 2", kept, stored.LatestVersion.Revision)
		}

		if _, err := store.SaveDraftFrom(context.Background(), scope, stored.LatestVersion.ID, document("next")); err != nil {
			t.Errorf("SaveDraftFrom() the latest revision error = %v", err)
		}

		if err := store.Delete(context.Background(), scope, "wf_drv_guard"); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if _, err := store.SaveDraftFrom(context.Background(), scope, stored.LatestVersion.ID, document("late")); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("SaveDraftFrom() a deleted workflow error = %v, want ErrNotFound", err)
		}
	})
}

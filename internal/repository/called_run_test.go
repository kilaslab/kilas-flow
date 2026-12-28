package repository_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A called run dies with its caller, which begins again and calls anew. It is ended and
// not taken over, or all it does would be done twice. What has no caller that waits, a
// background run and the run of an error workflow, is taken over.
func TestACalledRunIsNotTakenOver(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		tenant := repository.TenantScope{ID: "drv-called"}
		workflows, store := repository.NewWorkflowStore(db.DB), repository.NewExecutionStore(db.DB).WithOutbox(subscribeAll(tenant.ID, "https://host.example/hooks"))
		saved, err := workflows.SaveDraft(t.Context(), tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "drv_wf_called", Name: "Called",
			Nodes:       []workflow.Node{{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := workflows.Activate(t.Context(), tenant, saved.ID, driverCatalog()); err != nil {
			t.Fatal(err)
		}
		gone := time.Now().Add(-time.Second)
		claim := func(until time.Time) (execution.Record, bool) {
			t.Helper()
			record, _, found, err := store.ClaimNext(t.Context(), "worker", until)
			if err != nil {
				t.Fatal(err)
			}
			return record, found
		}
		begin := func() execution.Record {
			t.Helper()
			if _, err := store.QueueManualLatest(t.Context(), tenant, saved.ID, driverCatalog(), "", nil); err != nil {
				t.Fatal(err)
			}
			record, found := claim(gone)
			if !found {
				t.Fatal("the caller was not claimed")
			}
			return record
		}
		call := func(caller string, background bool) string {
			t.Helper()
			record, _, err := store.StartChild(t.Context(), tenant, repository.ChildExecution{
				WorkflowID: saved.ID, ParentExecutionID: caller, ParentWorkflowID: saved.ID,
				LeaseOwner: "worker/called", LeaseUntil: gone, Queued: background,
			})
			if err != nil {
				t.Fatal(err)
			}
			return record.ID
		}
		fail := func(record execution.Record) {
			t.Helper()
			ended := time.Now().UTC()
			record.Status, record.FinishedAt = execution.StatusFailed, &ended
			if _, err := store.UpdateRuntime(t.Context(), tenant, record); err != nil {
				t.Fatal(err)
			}
		}

		caller := begin()
		called := call(caller.ID, false)
		deeper := call(called, false)
		background := call(caller.ID, true)
		if record, found := claim(gone); !found || record.ID != caller.ID || !record.Recovered {
			t.Fatalf("the first claim is %q, want the caller again", record.ID)
		}
		if record, found := claim(gone); !found || record.ID != caller.ID {
			t.Fatalf("the second claim is %q, want the caller once more", record.ID)
		}
		// The third is one too many: the caller is over, and the background run goes on.
		if record, found := claim(time.Now().Add(time.Minute)); !found || record.ID != background {
			t.Fatalf("the third claim is %q, want the background run", record.ID)
		}

		failed := begin()
		late := call(failed.ID, false)
		fail(failed)
		errorRun := call(failed.ID, false)
		if record, found := claim(time.Now().Add(time.Minute)); !found || record.ID != errorRun {
			t.Errorf("claimed %q, want the run of the error workflow", record.ID)
		}
		if record, found := claim(time.Now().Add(time.Minute)); found {
			t.Errorf("claimed %q too", record.ID)
		}
		// Nobody is alarmed by what the caller repairs.
		alarms := outboxRows(t, db, tenant.ID)
		for what, id := range map[string]string{"called": called, "called by that": deeper, "whose caller failed since": late} {
			record, err := store.Get(t.Context(), tenant, id)
			if err != nil {
				t.Fatal(err)
			}
			if record.Status != execution.StatusCancelled || !strings.Contains(string(record.Error), "execution.crashed") || record.FinishedAt == nil {
				t.Errorf("the run %s is %s with %s, want it cancelled as crashed", what, record.Status, record.Error)
			}
			if slices.ContainsFunc(alarms, func(row repository.OutboundEvent) bool { return row.SubjectID == id }) {
				t.Errorf("the host was told of the run %s", what)
			}
		}
	})
}

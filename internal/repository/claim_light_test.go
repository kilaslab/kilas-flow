package repository_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A claim that leaves out a tenant takes the runs of the others, and those of its whose
// worker died.
func TestAClaimLeavesATenantOut(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := t.Context()
		store := repository.NewExecutionStore(db.DB)
		queue := func(name string) string {
			t.Helper()
			tenant := repository.TenantScope{ID: "drv-" + name}
			saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion, ID: "drv_wf_" + name, Name: name,
				Nodes:       []workflow.Node{{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
				Connections: []workflow.Connection{}, Settings: map[string]any{},
			})
			if err != nil {
				t.Fatal(err)
			}
			record, err := store.QueueManualLatest(ctx, tenant, saved.ID, driverCatalog(), "", json.RawMessage(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			return record.ID
		}
		claim := func(lease time.Duration, of repository.ClaimOf) string {
			t.Helper()
			record, _, _, err := store.ClaimNextOf(ctx, "worker", time.Now().UTC().Add(lease), of)
			if err != nil {
				t.Fatal(err)
			}
			return record.ID
		}
		busy := repository.ClaimOf{NotFor: []string{"drv-left-out"}}
		first, other := queue("left-out"), queue("other")
		if got := claim(time.Minute, busy); got != other {
			t.Errorf("claimed %q, want the other tenant's %s", got, other)
		}
		if got := claim(time.Minute, busy); got != "" {
			t.Errorf("claimed %q of the tenant that is left out", got)
		}
		if got := claim(time.Millisecond, repository.ClaimOf{}); got != first {
			t.Fatalf("claimed %q, want %s", got, first)
		}
		time.Sleep(20 * time.Millisecond)
		if got := claim(time.Minute, busy); got != first {
			t.Errorf("claimed %q, want %s whose worker died", got, first)
		}
	})
}

// A process without room for a large run puts it back where it was in the queue,
// and claims the small ones behind it until there is room again.
func TestARunIsPutBackWhereItWas(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := t.Context()
		tenant := repository.TenantScope{ID: "drv-light"}
		store := repository.NewExecutionStore(db.DB)
		saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "drv_wf_light", Name: "Light",
			Nodes:       []workflow.Node{{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		})
		if err != nil {
			t.Fatal(err)
		}
		queue := func(input json.RawMessage) string {
			t.Helper()
			record, err := store.QueueManualLatest(ctx, tenant, saved.ID, driverCatalog(), "", input)
			if err != nil {
				t.Fatal(err)
			}
			return record.ID
		}
		const light = 1000
		claim := func(lease time.Duration, text int64) execution.Record {
			t.Helper()
			var record execution.Record
			var err error
			if until := time.Now().UTC().Add(lease); text > 0 {
				record, _, _, err = store.ClaimNextOf(ctx, "worker", until, repository.ClaimOf{Text: text})
			} else {
				record, _, _, err = store.ClaimNext(ctx, "worker", until)
			}
			if err != nil {
				t.Fatal(err)
			}
			return record
		}
		putBack := func(record execution.Record, want bool) {
			t.Helper()
			if back, err := store.PutBack(ctx, tenant, record); err != nil || back != want {
				t.Fatalf("PutBack() = %v, %v, want %v", back, err, want)
			}
		}
		large := json.RawMessage(`{"text":"` + strings.Repeat("x", 2*light) + `"}`)

		first := queue(large)
		second := queue(large)
		small := queue(json.RawMessage(`{}`))
		claimed := claim(time.Minute, 0)
		if claimed.ID != first {
			t.Fatalf("claimed %s first, want %s", claimed.ID, first)
		}
		// Nothing of what it did is left, or it could not be written again.
		if _, err := store.CreateNodeRuns(ctx, tenant, []execution.NodeRun{{ExecutionID: first, NodeID: "manual", Status: execution.StatusSucceeded, Sequence: 1, Attempt: 1, LeaseOwner: claimed.LeaseOwner}}); err != nil {
			t.Fatal(err)
		}
		putBack(claimed, true)
		if record, err := store.Get(ctx, tenant, first); err != nil || record.Status != execution.StatusQueued || len(record.NodeRuns) != 0 {
			t.Errorf("the run is %s with %d steps, %v", record.Status, len(record.NodeRuns), err)
		}
		if got, _, found, err := store.ClaimNextOf(ctx, "worker", time.Now().UTC().Add(time.Minute), repository.ClaimOf{NotOf: []string{"other", saved.ID}}); err != nil || found {
			t.Errorf("%q was claimed, %v, and its workflow was left out", got.ID, err)
		}
		// It is somebody else's to give back only once.
		putBack(claimed, false)
		if got := claim(time.Minute, light).ID; got != small {
			t.Errorf("without room %q was claimed, want the small one %s", got, small)
		}
		if got := claim(time.Minute, light).ID; got != "" {
			t.Errorf("without room %q was claimed, and only large ones were left", got)
		}
		if got := claim(time.Minute, 0).ID; got != first {
			t.Errorf("with room %q was claimed, want the one that was put back, %s", got, first)
		}

		// One whose worker died can be put back as often as it takes, and is one
		// that is taken over all the time: what it did before counts.
		dead := claim(-time.Second, 0)
		if dead.ID != second {
			t.Fatalf("claimed %s, want %s", dead.ID, second)
		}
		for range repository.MaxExecutionReclaims + 2 {
			again := claim(time.Minute, 0)
			if again.ID != second || !again.Recovered {
				t.Fatalf("claimed %q, recovered %v, want %s taken over", again.ID, again.Recovered, second)
			}
			putBack(again, true)
			if got := claim(time.Minute, light).ID; got != "" {
				t.Errorf("without room %q was claimed", got)
			}
		}

		// Who cancels it meanwhile has it cancelled.
		again := claim(time.Minute, 0)
		if _, err := store.Cancel(ctx, tenant, again.ID); err != nil {
			t.Fatal(err)
		}
		putBack(again, false)
	})
}

// What a run goes on with after a wait counts like its input.
func TestARunWithALargeCheckpointIsNotLight(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := t.Context()
		tenant, store, record := queueAndClaimWaitFixture(t, db, "drv-light-wait", "drv_wf_light_wait")
		token, _ := suspendWaitFixture(t, store, tenant, record, time.Now().UTC().Add(time.Hour))
		if _, _, err := store.ResumeWait(ctx, "", repository.HashWaitToken(token), json.RawMessage(`{"text":"`+strings.Repeat("x", 2000)+`"}`), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		until := time.Now().UTC().Add(time.Minute)
		if got, _, found, err := store.ClaimNextOf(ctx, "worker", until, repository.ClaimOf{Text: 1000}); err != nil || found {
			t.Errorf("a run with much to go on with was claimed as a small one: %q, %v", got.ID, err)
		}
		if got, _, _, err := store.ClaimNextOf(ctx, "worker", until, repository.ClaimOf{Text: 4000}); err != nil || got.ID != record.ID {
			t.Errorf("claimed %q, %v, want %s", got.ID, err, record.ID)
		}
	})
}

// A run is cancelled whatever a worker does with it in that moment.
func TestARunThatIsPutBackMeanwhileIsCancelled(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := t.Context()
		tenant, store, record := queueAndClaimWaitFixture(t, db, "drv-light-cancel", "drv_wf_light_cancel")
		// Between the look at the run and the write.
		once := false
		if err := db.Callback().Query().After("gorm:query").Register("put back", func(*gorm.DB) {
			if !once {
				once = true
				if back, err := store.PutBack(ctx, tenant, record); err != nil || !back {
					t.Errorf("PutBack() = %v, %v", back, err)
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
		cancelled, err := store.Cancel(ctx, tenant, record.ID)
		if err != nil || !once || cancelled.Status != execution.StatusCancelled {
			t.Errorf("Cancel() = %s, %v", cancelled.Status, err)
		}
	})
}

// A claim passes over runs, but not over one that is to be cancelled.
func TestAClaimPassesOverRuns(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := t.Context()
		tenant, store, record := queueAndClaimWaitFixture(t, db, "drv-light-over", "drv_wf_light_over")
		other := queueOneNodeExecution(t, db, tenant, "drv_wf_light_over_other")
		if back, err := store.PutBack(ctx, tenant, record); err != nil || !back {
			t.Fatalf("PutBack() = %v, %v", back, err)
		}
		until := time.Now().UTC().Add(-time.Second)
		claim := func(of repository.ClaimOf) string {
			t.Helper()
			got, _, _, err := store.ClaimNextOf(ctx, "worker", until, of)
			if err != nil {
				t.Fatal(err)
			}
			return got.ID
		}
		if got := claim(repository.ClaimOf{Except: []string{record.ID, other.ID}}); got != "" {
			t.Errorf("claimed %q, and both were to be passed over", got)
		}
		if got := claim(repository.ClaimOf{Only: other.ID}); got != other.ID {
			t.Errorf("claimed %q, want %s", got, other.ID)
		}
		// Its lease has run out, so it can be taken over.
		if _, err := store.Cancel(ctx, tenant, other.ID); err != nil {
			t.Fatal(err)
		}
		if got := claim(repository.ClaimOf{Except: []string{record.ID, other.ID}}); got != other.ID {
			t.Errorf("claimed %q, want %s, which is being cancelled", got, other.ID)
		}
		if got := claim(repository.ClaimOf{}); got != record.ID {
			t.Errorf("claimed %q, want %s", got, record.ID)
		}
	})
}

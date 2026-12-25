package repository_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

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
				record, _, _, err = store.ClaimNextLight(ctx, "worker", until, text)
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
		putBack(claimed, true)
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
		if got, _, found, err := store.ClaimNextLight(ctx, "worker", until, 1000); err != nil || found {
			t.Errorf("a run with much to go on with was claimed as a small one: %q, %v", got.ID, err)
		}
		if got, _, _, err := store.ClaimNextLight(ctx, "worker", until, 4000); err != nil || got.ID != record.ID {
			t.Errorf("claimed %q, %v, want %s", got.ID, err, record.ID)
		}
	})
}

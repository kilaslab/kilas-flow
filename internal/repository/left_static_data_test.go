package repository_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// What a run leaves in its workflow's static data is stored with its end by a
// worker and by the process that answered its caller, and left out when somebody
// cancelled the run first.
func TestARunsStaticDataIsStoredWithItsEnd(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		for name, end := range map[string]func(*repository.GORMExecutionStore, execution.Record) error{
			"worker": func(store *repository.GORMExecutionStore, record execution.Record) error {
				_, err := store.UpdateRuntime(ctx, repository.TenantScope{ID: record.TenantID}, record)
				return err
			},
			"answered here": func(store *repository.GORMExecutionStore, record execution.Record) error {
				return store.RecordFinished(ctx, []repository.FinishedRun{{Record: record, Keep: true}})
			},
		} {
			for _, cancelled := range []bool{false, true} {
				tenant := repository.TenantScope{ID: fmt.Sprintf("drv-left-%.3s-%v", name, cancelled)}
				store, claimed := claimedRun(t, db, tenant, "drv_"+tenant.ID)
				want := `{"global":{"runs":1}}`
				if cancelled {
					if _, err := store.Cancel(ctx, tenant, claimed.ID); err != nil {
						t.Fatal(err)
					}
					want = ""
				}
				finished := time.Now().UTC()
				claimed.Status, claimed.FinishedAt, claimed.Output = execution.StatusSucceeded, &finished, json.RawMessage(`{}`)
				claimed.StaticData = json.RawMessage(`{"global":{"runs":1}}`)
				if err := end(store, claimed); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if data, err := repository.NewStaticDataStore(db.DB).LoadStaticData(ctx, tenant, claimed.WorkflowID); err != nil || string(data) != want {
					t.Errorf("%s, cancelled %v: stored %q, %v; want %q", name, cancelled, data, err, want)
				}
			}
		}
	})
}

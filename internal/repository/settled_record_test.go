package repository_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// UpdateRuntime answers with what it stored, without reading the payloads
// back, so its answer has to be what a reader finds: also when a cancel request
// won, and with a credential withheld whoever wrote the output.
func TestTheSettledRecordIsWhatIsStored(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-settled"}
		encoded, err := (&execution.ItemEncoder{}).Outputs(map[string]workflow.NodeOutput{"n": {{{JSON: map[string]any{"token": "secret", "a": 1.0}}}}})
		if err != nil {
			t.Fatal(err)
		}
		for name, testCase := range map[string]struct {
			settle     func(*execution.Record)
			cancel     bool
			wantStatus execution.Status
			wantOutput string
		}{
			"encoded": {func(record *execution.Record) { record.SetRedactedOutput(encoded) }, false, execution.StatusSucceeded, `{"n":[[{"json":{"a":1,"token":"[redacted]"}}]]}`},
			"replaced after encoding": {func(record *execution.Record) {
				record.SetRedactedOutput(encoded)
				record.Output = json.RawMessage(`{"token":"secret"}`)
			}, false, execution.StatusSucceeded, `{"token":"[redacted]"}`},
			"cancelled": {func(record *execution.Record) { record.SetRedactedOutput(encoded) }, true, execution.StatusCancelled, `null`},
		} {
			t.Run(name, func(t *testing.T) {
				store, claimed := claimedRun(t, db, tenant, "drv_settled")
				if testCase.cancel {
					if _, err := store.Cancel(ctx, tenant, claimed.ID); err != nil {
						t.Fatal(err)
					}
				}
				finished := time.Now().UTC().Truncate(time.Second)
				claimed.Status, claimed.FinishedAt = execution.StatusSucceeded, &finished
				testCase.settle(&claimed)
				settled, err := store.UpdateRuntime(ctx, tenant, claimed)
				if err != nil {
					t.Fatalf("UpdateRuntime() error = %v", err)
				}
				stored, err := store.Get(ctx, tenant, claimed.ID)
				if err != nil {
					t.Fatal(err)
				}
				if stored.Status != testCase.wantStatus || string(stored.Output) != testCase.wantOutput {
					t.Errorf("stored %s %s, want %s %s", stored.Status, stored.Output, testCase.wantStatus, testCase.wantOutput)
				}
				if settled.Status != stored.Status || string(settled.Input) != string(stored.Input) ||
					string(settled.Output) != string(stored.Output) || string(settled.Error) != string(stored.Error) {
					t.Errorf("UpdateRuntime() = %s %s %s %s, stored is %s %s %s %s", settled.Status, settled.Input, settled.Output, settled.Error,
						stored.Status, stored.Input, stored.Output, stored.Error)
				}
			})
		}
	})
}

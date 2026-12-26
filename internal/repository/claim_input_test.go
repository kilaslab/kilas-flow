package repository_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A claim reads a small input with the run, and says of a large one only how long it is.
func TestAClaimLeavesALargeInputOut(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := t.Context()
		tenant := repository.TenantScope{ID: "drv-input"}
		store := repository.NewExecutionStore(db.DB)
		saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "drv_wf_input", Name: "Input",
			Nodes:       []workflow.Node{{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		})
		if err != nil {
			t.Fatal(err)
		}
		for name, input := range map[string]json.RawMessage{
			"none":         json.RawMessage(`null`),
			"small":        json.RawMessage(`{"text":"é"}`),
			"just small":   json.RawMessage(`{"text":"` + strings.Repeat("x", 256<<10-11) + `"}`),
			"large":        json.RawMessage(`{"text":"` + strings.Repeat("é", 200<<10) + `"}`),
			"one too many": json.RawMessage(`{"text":"` + strings.Repeat("x", 256<<10-10) + `"}`),
		} {
			queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, driverCatalog(), "", input)
			if err != nil {
				t.Fatal(err)
			}
			claimed, _, found, err := store.ClaimNext(ctx, "worker", time.Now().UTC().Add(time.Minute))
			if err != nil || !found || claimed.ID != queued.ID {
				t.Fatalf("%s: ClaimNext() = %q, %v, %v", name, claimed.ID, found, err)
			}
			got, leftOut := claimed.Input, int64(0)
			if len(input) > 256<<10 {
				if leftOut = int64(len(input)); len(got) != 0 {
					t.Errorf("%s: the claim has %d bytes of input", name, len(got))
				}
				if got, err = store.LoadData(ctx, tenant, claimed.ID, "", repository.RunInput, claimed.InputLeftOut); err != nil {
					t.Fatal(err)
				}
			}
			if claimed.InputLeftOut != leftOut || !bytes.Equal(got, input) {
				t.Errorf("%s: %d bytes are left out and %d are read, want %d and %d", name, claimed.InputLeftOut, len(got), leftOut, len(input))
			}
			// Everything else is there.
			read, err := store.Get(ctx, tenant, claimed.ID)
			if err != nil {
				t.Fatal(err)
			}
			claimed.Input, read.Input, read.NodeRuns = nil, nil, nil
			first, _ := json.Marshal(claimed)
			second, _ := json.Marshal(read)
			if !bytes.Equal(first, second) || claimed.LeaseOwner == "" {
				t.Errorf("%s: the claim is %s, want %s", name, first, second)
			}
		}
	})
}

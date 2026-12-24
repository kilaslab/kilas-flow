package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// outage takes the database away from the process that holds the connection it
// is registered on.
type outage struct {
	away atomic.Bool
	// stalls makes a statement wait for the end of the outage and then succeed,
	// as on a server that was paused. Otherwise it is refused.
	stalls bool
}

func (cut *outage) register(t *testing.T, db *database.DB) {
	t.Helper()
	before := func(tx *gorm.DB) {
		if !cut.away.Load() {
			return
		}
		if !cut.stalls {
			_ = tx.AddError(errors.New("connection refused"))
			return
		}
		for cut.away.Load() {
			select {
			case <-tx.Statement.Context.Done():
				_ = tx.AddError(tx.Statement.Context.Err())
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	callbacks := db.Callback()
	for name, err := range map[string]error{
		"row":    callbacks.Row().Before("*").Register("test:outage", before),
		"query":  callbacks.Query().Before("*").Register("test:outage", before),
		"raw":    callbacks.Raw().Before("*").Register("test:outage", before),
		"update": callbacks.Update().Before("*").Register("test:outage", before),
		"create": callbacks.Create().Before("*").Register("test:outage", before),
	} {
		if err != nil {
			t.Fatalf("register the outage on %s: %v", name, err)
		}
	}
}

// Two processes each run a workflow when the database goes away for longer than
// a lease. Both runs go on, and neither process may take the other's when it is
// back, whichever of them hears from it first.
func TestProcessesKeepTheirRunsThroughADatabaseOutageOnPostgres(t *testing.T) {
	for _, mode := range []struct {
		name   string
		stalls bool
		// busy has no worker look for work until the outage is over.
		busy bool
	}{
		{"refused, with a worker to spare", false, false},
		{"refused, with every worker busy", false, true},
		{"stalled, with every worker busy", true, true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			tenant := repository.TenantScope{ID: "drv-outage"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			const lease = 3 * time.Second

			release := make(chan struct{})
			var starts atomic.Int32
			hold := func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
				starts.Add(1)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return workflow.NodeOutput{input["main"]}, nil
			}
			db, _ := multiprocessPostgres(t, tenant)
			catalog, executors, _, _ := multiprocessCatalog(t)
			if err := catalog.Register(multiprocessDefinition("test.hold", "test.hold")); err != nil {
				t.Fatalf("Register(test.hold) error = %v", err)
			}
			if err := executors.Register("test.hold", engine.ExecutorFunc(hold)); err != nil {
				t.Fatalf("Register(hold executor) error = %v", err)
			}
			if _, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion, ID: "drv_wf_outage", Name: "Outage",
				Nodes: []workflow.Node{
					{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
					{ID: "hold", Name: "Hold", Type: "test.hold", TypeVersion: workflow.V(1)},
				},
				Connections: []workflow.Connection{{
					ID: "manual-hold", Kind: workflow.ConnectionMain,
					Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
					Target: workflow.Endpoint{NodeID: "hold", Port: "main"},
				}},
				Settings: map[string]any{},
			}); err != nil {
				t.Fatalf("SaveDraft() error = %v", err)
			}
			store := repository.NewExecutionStore(db.DB)
			awaitStarts := func(want int32) {
				t.Helper()
				for deadline := time.Now().Add(15 * time.Second); starts.Load() < want; time.Sleep(10 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("%d runs started, want %d", starts.Load(), want)
					}
				}
			}

			var cuts []*outage
			var ids []string
			var services []*engine.Service
			for index, worker := range []string{"outage-a", "outage-b"} {
				own, _ := multiprocessPostgres(t, tenant)
				cut := &outage{stalls: mode.stalls}
				cut.register(t, own)
				cuts = append(cuts, cut)
				service, err := engine.NewService(engine.ServiceDeps{
					Executions: repository.NewExecutionStore(own.DB), Catalog: catalog, Runner: engine.NewRunner(executors),
					WorkerID: worker, DefaultTimeout: time.Minute, LeaseDuration: lease,
				})
				if err != nil {
					t.Fatalf("NewService(%s) error = %v", worker, err)
				}
				services = append(services, service)
				// One run at a time, so that each process holds one of them.
				record, err := store.QueueManualLatest(ctx, tenant, "drv_wf_outage", catalog, "", json.RawMessage(`{"n":1}`))
				if err != nil {
					t.Fatalf("QueueManualLatest() error = %v", err)
				}
				ids = append(ids, record.ID)
				go func() { _, _ = service.RunOnce(ctx) }()
				awaitStarts(int32(index + 1))
			}
			spare := func(service *engine.Service) {
				t.Helper()
				if err := service.Start(ctx, 1); err != nil {
					t.Fatalf("Start() error = %v", err)
				}
			}
			if !mode.busy {
				spare(services[0])
				spare(services[1])
			}
			owners := func() map[string]string {
				held := map[string]string{}
				for _, id := range ids {
					var owner string
					if err := db.Raw("SELECT lease_owner FROM executions WHERE id = ?", id).Scan(&owner).Error; err != nil {
						t.Fatalf("read the lease owner: %v", err)
					}
					held[id] = owner
				}
				return held
			}
			before := owners()

			for _, cut := range cuts {
				cut.away.Store(true)
			}
			time.Sleep(lease + lease/2)
			// The first process hears from the database a little before the
			// second does.
			for index, cut := range cuts {
				cut.away.Store(false)
				if mode.busy {
					spare(services[index])
				}
				time.Sleep(lease / 16)
			}
			time.Sleep(lease)

			for id, owner := range owners() {
				if owner != before[id] {
					t.Errorf("run %s went from %q to %q", id, before[id], owner)
				}
			}
			if got := starts.Load(); got != 2 {
				t.Errorf("the node started %d times for 2 runs", got)
			}
			close(release)
			for _, id := range ids {
				for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
					record, err := store.Get(ctx, tenant, id)
					if err != nil {
						t.Fatalf("Get() error = %v", err)
					}
					if record.Status == execution.StatusSucceeded {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("run %s is %q, want it succeeded", id, record.Status)
					}
				}
			}
		})
	}
}

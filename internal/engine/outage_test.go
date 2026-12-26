package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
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
	kind string
}

const (
	// refuses answers every statement with an error.
	refuses = "refused"
	// stalls keeps a statement waiting until the outage is over, as a server
	// does that was paused.
	stalls = "stalled"
	// readOnly refuses only what changes or locks a row, as a standby does.
	readOnly = "read-only"
	// full refuses what changes a row for want of room, and still locks.
	full = "full"
)

// noRoom is the answer of SQLite and of PostgreSQL to a write on a full disk.
type noRoom struct{ error }

func (noRoom) Code() int { return 13 }

func (cut *outage) register(t *testing.T, db *database.DB) {
	t.Helper()
	statement := func(tx *gorm.DB, writes bool) {
		if !cut.away.Load() {
			return
		}
		if _, locks := tx.Statement.Clauses["FOR"]; cut.kind == readOnly && !writes && !locks {
			return
		}
		if cut.kind == full {
			if writes {
				_ = tx.AddError(noRoom{errors.New("database or disk is full")})
			}
			return
		}
		if cut.kind == readOnly {
			_ = tx.AddError(&pgconn.PgError{Code: "25006", Message: "cannot execute UPDATE in a read-only transaction"})
			return
		}
		if cut.kind != stalls {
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
	before := func(tx *gorm.DB) { statement(tx, false) }
	change := func(tx *gorm.DB) { statement(tx, true) }
	callbacks := db.Callback()
	for name, err := range map[string]error{
		"row":    callbacks.Row().Before("*").Register("test:outage", before),
		"query":  callbacks.Query().Before("*").Register("test:outage", before),
		"raw":    callbacks.Raw().Before("*").Register("test:outage", before),
		"update": callbacks.Update().Before("*").Register("test:outage", change),
		"create": callbacks.Create().Before("*").Register("test:outage", change),
	} {
		if err != nil {
			t.Fatalf("register the outage on %s: %v", name, err)
		}
	}
}

// Two processes each run a workflow when the database goes away for longer than
// a lease. Both runs go on, and no process may take another's when it is back,
// whichever of them hears from it first. The run of a third, which died before,
// is still taken over.
func TestProcessesKeepTheirRunsThroughADatabaseOutageOnPostgres(t *testing.T) {
	for _, mode := range []struct {
		kind string
		// others is what else looks for work: a "spare" worker of each process,
		// one that comes "free" when the outage is over, a process with nothing
		// of its own that is "idle" throughout, or one "started" when it is over.
		others string
	}{
		{refuses, "spare"},
		{refuses, "free"},
		{refuses, "started"},
		{stalls, "free"},
		{readOnly, "idle"},
	} {
		t.Run(mode.kind+", "+mode.others, func(t *testing.T) {
			tenant := repository.TenantScope{ID: "drv-outage"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			const lease = 3 * time.Second

			release := make(chan struct{})
			var mu sync.Mutex
			started := map[string]int{}
			hold := func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
				mu.Lock()
				started[request.Execution.ID]++
				mu.Unlock()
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
			startsOf := func(id string) int {
				mu.Lock()
				defer mu.Unlock()
				return started[id]
			}
			queue := func() string {
				t.Helper()
				record, err := store.QueueManualLatest(ctx, tenant, "drv_wf_outage", catalog, "", json.RawMessage(`{"n":1}`))
				if err != nil {
					t.Fatalf("QueueManualLatest() error = %v", err)
				}
				return record.ID
			}
			process := func(worker string) (*engine.Service, *outage) {
				t.Helper()
				own, _ := multiprocessPostgres(t, tenant)
				cut := &outage{kind: mode.kind}
				cut.register(t, own)
				service, err := engine.NewService(engine.ServiceDeps{
					Executions: repository.NewExecutionStore(own.DB), Catalog: catalog, Runner: engine.NewRunner(executors),
					WorkerID: worker, DefaultTimeout: time.Minute, LeaseDuration: lease,
				})
				if err != nil {
					t.Fatalf("NewService(%s) error = %v", worker, err)
				}
				return service, cut
			}
			pool := func(service *engine.Service) {
				t.Helper()
				if err := service.Start(ctx, 1); err != nil {
					t.Fatalf("Start() error = %v", err)
				}
			}

			var cuts []*outage
			var live []string
			var services []*engine.Service
			if mode.others == "idle" {
				service, cut := process("outage-idle")
				pool(service)
				cuts = append(cuts, cut)
				// Nothing is queued yet, and a run queued now would be its own.
				time.Sleep(lease / 2)
			}
			for _, worker := range []string{"outage-a", "outage-b"} {
				service, cut := process(worker)
				services, cuts = append(services, service), append(cuts, cut)
				if mode.others == "idle" {
					cuts[0].away.Store(true)
				}
				// One run at a time, so that each process holds one of them.
				id := queue()
				go func() { _, _ = service.RunOnce(ctx) }()
				for deadline := time.Now().Add(15 * time.Second); startsOf(id) == 0; time.Sleep(10 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("the run of %s did not start", worker)
					}
				}
				live = append(live, id)
			}
			dead := queue()
			if record, _, found, err := store.ClaimNext(ctx, "outage-dead", time.Now().Add(lease)); err != nil || !found || record.ID != dead {
				t.Fatalf("ClaimNext() = %q, %v, %v, want %q", record.ID, found, err, dead)
			}
			if mode.others == "spare" {
				pool(services[0])
				pool(services[1])
			}
			owners := func() map[string]string {
				held := map[string]string{}
				for _, id := range live {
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
			if mode.others == "started" {
				service, _ := process("outage-started")
				pool(service)
				time.Sleep(lease / 16)
			}
			for index, cut := range cuts {
				cut.away.Store(false)
				if mode.others == "free" {
					go func() {
						for ctx.Err() == nil {
							_, _ = services[index].RunOnce(ctx)
							time.Sleep(20 * time.Millisecond)
						}
					}()
				}
				time.Sleep(lease / 16)
			}
			time.Sleep(lease)

			for id, owner := range owners() {
				if owner != before[id] {
					t.Errorf("run %s went from %q to %q", id, before[id], owner)
				}
			}
			close(release)
			for _, id := range append(live, dead) {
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
				if got := startsOf(id); got != 1 {
					t.Errorf("the node of run %s started %d times", id, got)
				}
			}
		})
	}
}

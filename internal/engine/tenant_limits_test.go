package engine_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// gaugeExecutor records how many of its calls are in flight at once, per
// tenant, and holds each one long enough for the others to pile up.
type gaugeExecutor struct {
	mu       sync.Mutex
	inFlight map[string]int
	peak     map[string]int
	calls    int
}

func (executor *gaugeExecutor) Execute(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	tenant := request.Execution.TenantID
	executor.mu.Lock()
	executor.calls++
	executor.inFlight[tenant]++
	if executor.inFlight[tenant] > executor.peak[tenant] {
		executor.peak[tenant] = executor.inFlight[tenant]
	}
	executor.mu.Unlock()
	time.Sleep(60 * time.Millisecond)
	executor.mu.Lock()
	executor.inFlight[tenant]--
	executor.mu.Unlock()
	items := input["main"]
	if items == nil {
		items = []workflow.Item{}
	}
	return workflow.NodeOutput{items}, nil
}

func gaugeCatalog(t *testing.T) (*node.Registry, *engine.Registry, *gaugeExecutor) {
	t.Helper()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	if err := catalog.Register(multiprocessDefinition("test.echo", "test.gauge")); err != nil {
		t.Fatalf("Register(test.echo) error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	gauge := &gaugeExecutor{inFlight: map[string]int{}, peak: map[string]int{}}
	if err := executors.Register("test.gauge", gauge); err != nil {
		t.Fatalf("Register(gauge) error = %v", err)
	}
	return catalog, executors, gauge
}

// limitTenantRow stores a tenant row whose limits section caps its concurrent
// executions, as the operator's PATCH would.
func limitTenantRow(t *testing.T, db *database.DB, tenantID, settings string) {
	t.Helper()
	store := repository.NewAuthStore(db.DB)
	if _, err := store.EnsureTenant(context.Background(), tenantID, tenantID); err != nil {
		t.Fatalf("EnsureTenant() error = %v", err)
	}
	if _, err := store.UpdateTenantSettings(context.Background(), tenantID, func([]byte) ([]byte, error) {
		return []byte(settings), nil
	}); err != nil {
		t.Fatalf("UpdateTenantSettings() error = %v", err)
	}
}

// runUnderLimit queues runs for a tenant capped at one concurrent execution
// and for one without a cap, starts the given worker pools over db, and waits
// for every run to succeed. The capped tenant never has two runs in flight
// although the pools have room for four, and the other tenant's runs are not
// starved behind the capped tenant's older backlog.
func runUnderLimit(t *testing.T, db *database.DB, capped, free repository.TenantScope, pools []int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	limitTenantRow(t, db, capped.ID, `{"limits":{"maxConcurrentExecutions":1}}`)

	catalog, executors, gauge := gaugeCatalog(t)
	multiprocessWorkflow(t, ctx, db, capped, capped.ID+"_wf")
	multiprocessWorkflow(t, ctx, db, free, free.ID+"_wf")
	store := repository.NewExecutionStore(db.DB)
	var ids []struct {
		tenant repository.TenantScope
		id     string
	}
	queue := func(tenant repository.TenantScope, count int) {
		for range count {
			record, err := store.QueueManualLatest(ctx, tenant, tenant.ID+"_wf", catalog, "", json.RawMessage(`{"n":1}`))
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}
			ids = append(ids, struct {
				tenant repository.TenantScope
				id     string
			}{tenant, record.ID})
		}
	}
	// The capped tenant's backlog first, so it is the oldest work queued.
	queue(capped, 5)
	queue(free, 3)

	for index, workers := range pools {
		service := multiprocessService(t, repository.NewExecutionStore(db.DB), catalog, executors, "limits-"+string(rune('a'+index)), 20*time.Millisecond)
		if err := service.Start(ctx, workers); err != nil {
			t.Fatalf("Start() error = %v", err)
		}
	}

	deadline := time.Now().Add(30 * time.Second)
	for _, queued := range ids {
		for {
			record, err := store.Get(ctx, queued.tenant, queued.id)
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			if record.Status == execution.StatusSucceeded {
				break
			}
			if record.Status != execution.StatusQueued && record.Status != execution.StatusRunning {
				t.Fatalf("execution %s ended %s (%s), want succeeded: a run past the limit must wait, not fail", queued.id, record.Status, record.Error)
			}
			if time.Now().After(deadline) {
				t.Fatalf("execution %s still %s after 30 s", queued.id, record.Status)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	gauge.mu.Lock()
	defer gauge.mu.Unlock()
	if gauge.calls != len(ids) {
		t.Errorf("gauge calls = %d, want %d", gauge.calls, len(ids))
	}
	if gauge.peak[capped.ID] != 1 {
		t.Errorf("the capped tenant peaked at %d runs in flight, want 1", gauge.peak[capped.ID])
	}
	if gauge.peak[free.ID] < 2 {
		t.Errorf("the uncapped tenant peaked at %d runs in flight; with four workers and one taken by the capped tenant it should run several at once", gauge.peak[free.ID])
	}
}

func TestATenantsConcurrencyLimitHoldsAcrossTheWorkerPool(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "limits.db"),
	}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	runUnderLimit(t, db, repository.TenantScope{ID: "capped"}, repository.TenantScope{ID: "free"}, []int{4})
}

// Two worker processes against one PostgreSQL: the limit is one row's worth of
// truth shared by both, not a per-process count.
func TestATenantsConcurrencyLimitHoldsAcrossTwoServicesOnPostgres(t *testing.T) {
	capped := repository.TenantScope{ID: "drv-limits-capped"}
	free := repository.TenantScope{ID: "drv-limits-free"}
	db, _ := multiprocessPostgres(t, capped)
	_, _ = multiprocessPostgres(t, free)
	t.Cleanup(func() {
		db.Exec("DELETE FROM usage_days WHERE tenant_id IN (?, ?)", capped.ID, free.ID)
		db.Exec("DELETE FROM usage_day_shares WHERE tenant_id IN (?, ?)", capped.ID, free.ID)
		db.Exec("DELETE FROM tenants WHERE id = ?", capped.ID)
	})
	runUnderLimit(t, db, capped, free, []int{2, 2})
}

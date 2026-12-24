package engine_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

// This file covers BUG-1tj5wy: the worker lease was the run timeout, nothing
// renewed it, and the trace was written after the lease had run out — so a
// second worker reclaimed the execution and ran the whole graph again, side
// effects included. The tests here assert the three parts of that: a claim is
// not the run timeout, a live worker keeps its claim past it, and a trace that
// cannot be written settles the execution instead of leaving it to be
// reclaimed for ever.

// engineSandbox is one migrated database with the full node catalog and
// executor registry a workflow needs to run for real.
type engineSandbox struct {
	ctx       context.Context
	db        *database.DB
	store     *repository.GORMExecutionStore
	catalog   *node.Registry
	executors *engine.Registry
}

func newEngineSandbox(t *testing.T, name string) *engineSandbox {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), name),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	return &engineSandbox{ctx: ctx, db: db, store: repository.NewExecutionStore(db.DB), catalog: catalog, executors: executors}
}

// leaseRemaining reads how long the claim ClaimNext wrote still has to run,
// which is the durable form of "how long this worker holds the execution".
func (sandbox *engineSandbox) leaseRemaining(t *testing.T, scope repository.TenantScope, executionID string) time.Duration {
	t.Helper()
	var row struct {
		LeaseExpiresAt *time.Time
	}
	if err := sandbox.db.DB.Table("executions").
		Select("lease_expires_at").
		Where("tenant_id = ? AND id = ?", scope.ID, executionID).
		Scan(&row).Error; err != nil {
		t.Fatalf("read lease: %v", err)
	}
	if row.LeaseExpiresAt == nil {
		t.Fatal("the claimed execution carries no lease expiry: nothing fences a second worker")
	}
	return time.Until(*row.LeaseExpiresAt)
}

// queuedLeaseWorkflow saves a manual-trigger workflow followed by one test node
// that blocks until the test releases it, and queues one execution of it.
func (sandbox *engineSandbox) queuedLeaseWorkflow(t *testing.T, scope repository.TenantScope, workflowID string) execution.Record {
	t.Helper()
	if err := sandbox.catalog.Register(node.Definition{
		Group: []node.NodeGroup{node.GroupTransform},
		Type:  "kilasflow.test.lease", Version: workflow.V(1), DisplayName: "Lease", Category: "Test",
		Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}, ExecutorID: "test.lease",
	}); err != nil {
		t.Fatalf("Register(lease node) error = %v", err)
	}
	_, err := repository.NewWorkflowStore(sandbox.db.DB).SaveDraft(sandbox.ctx, scope, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            workflowID,
		Name:          "Lease fixture",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "slow", Name: "Lease", Type: "kilasflow.test.lease", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{{
			ID: "manual-slow", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "slow", Port: "main"},
		}},
		Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft(%q) error = %v", workflowID, err)
	}
	queued, err := sandbox.store.QueueManualLatest(sandbox.ctx, scope, workflowID, sandbox.catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest(%q) error = %v", workflowID, err)
	}
	return queued
}

// blockingNode is a node that reports when it starts and then waits to be
// released, so a test can hold a run open while it inspects the claim.
type blockingNode struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	calls   int
	mu      sync.Mutex
}

func newBlockingNode() *blockingNode {
	// Buffered, so a node that starts before the test is listening is still seen.
	return &blockingNode{started: make(chan struct{}, 1), release: make(chan struct{})}
}

// awaitStart waits until the node is running. The limit only ends a test that
// would otherwise hang, so it is far longer than a busy machine needs.
func (blocker *blockingNode) awaitStart(t *testing.T) {
	t.Helper()
	select {
	case <-blocker.started:
	case <-time.After(30 * time.Second):
		t.Fatal("the run never reached its node")
	}
}

func (blocker *blockingNode) execute(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	blocker.mu.Lock()
	blocker.calls++
	blocker.mu.Unlock()
	select {
	case blocker.started <- struct{}{}:
	default:
	}
	select {
	case <-blocker.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return workflow.NodeOutput{input["main"]}, nil
}

func (blocker *blockingNode) callCount() int {
	blocker.mu.Lock()
	defer blocker.mu.Unlock()
	return blocker.calls
}

func (blocker *blockingNode) unblock() {
	blocker.once.Do(func() { close(blocker.release) })
}

// A claim is not an assertion about how long the run will take.
//
// They were the same number, which is what let a run plus its trace write
// outlive the claim and be handed to a second worker (BUG-1tj5wy). The lease is
// read from the row the claim wrote, so this fails on the old arithmetic
// whatever the timing.
func TestAClaimedExecutionOutlivesItsRunTimeout(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-lease-length"}
	blocker := newBlockingNode()
	t.Cleanup(blocker.unblock)
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_lease_length")

	const timeout = 30 * time.Second
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: sandbox.store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "lease-length", DefaultTimeout: timeout,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.RunOnce(sandbox.ctx)
		done <- err
	}()
	blocker.awaitStart(t)

	// Measured while the run is in flight, so this is the claim the worker is
	// actually holding: on the old arithmetic it was the run timeout counted
	// from the claim, which is what expired underneath a run that used its
	// whole budget and the trace write after it.
	if remaining := sandbox.leaseRemaining(t, tenant, queued.ID); remaining <= timeout {
		t.Fatalf("claim has %v left with a run timeout of %v, want the lease to outlive the run: a claim no longer than the timeout expires while the worker is still writing its trace", remaining, timeout)
	}

	blocker.unblock()
	if err := <-done; err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	record, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got, want := record.Status, execution.StatusSucceeded; got != want {
		t.Errorf("execution status = %q, want %q", got, want)
	}
	if got := blocker.callCount(); got != 1 {
		t.Errorf("node calls = %d, want 1", got)
	}
}

// A worker that outlives its lease keeps the execution, because it is still
// holding it.
//
// The second worker's claim is the defect itself: before the heartbeat, the
// lease simply expired on schedule while the first worker was still inside the
// graph, and the graph started again from the trigger alongside it.
func TestAWorkerThatOutlivesItsLeaseIsNotReclaimed(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-lease-heartbeat"}
	blocker := newBlockingNode()
	t.Cleanup(blocker.unblock)
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_lease_heartbeat")

	// A lease far shorter than the run: only a renewal can keep it.
	const (
		timeout = 5 * time.Second
		lease   = 300 * time.Millisecond
	)
	holder, err := engine.NewService(engine.ServiceDeps{
		Executions: sandbox.store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "holder", DefaultTimeout: timeout, LeaseDuration: lease,
	})
	if err != nil {
		t.Fatalf("NewService(holder) error = %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := holder.RunOnce(sandbox.ctx)
		done <- err
	}()
	blocker.awaitStart(t)
	claimed, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get(claimed) error = %v", err)
	}

	// Three lease periods: without a renewal the execution is reclaimable long
	// before this claim is made.
	time.Sleep(3 * lease)

	second, err := engine.NewService(engine.ServiceDeps{
		Executions: sandbox.store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "second", DefaultTimeout: timeout, LeaseDuration: lease,
	})
	if err != nil {
		t.Fatalf("NewService(second) error = %v", err)
	}
	claimedBySecond := make(chan bool, 1)
	go func() {
		worked, _ := second.RunOnce(sandbox.ctx)
		claimedBySecond <- worked
	}()
	select {
	case worked := <-claimedBySecond:
		if worked {
			t.Fatal("a second worker claimed an execution whose worker is still running: the graph would run twice, side effects included")
		}
	case <-time.After(time.Second):
		t.Fatal("a second worker is running the execution this worker already holds")
	}

	running, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get(running) error = %v", err)
	}
	if running.LeaseOwner != claimed.LeaseOwner {
		t.Errorf("lease owner = %q, want %q: the claim changed hands while the holder was alive", running.LeaseOwner, claimed.LeaseOwner)
	}
	if got, want := running.Status, execution.StatusRunning; got != want {
		t.Errorf("execution status = %q, want %q", got, want)
	}

	blocker.unblock()
	if err := <-done; err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	record, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got, want := record.Status, execution.StatusSucceeded; got != want {
		t.Errorf("execution status = %q, want %q", got, want)
	}
	if got := blocker.callCount(); got != 1 {
		t.Errorf("node calls = %d, want 1: the execution ran once", got)
	}
}

// A process that was suspended wakes with its own lease expired and its other
// workers free to claim. The heartbeat has not had its turn yet: the lease here
// is an hour, so it never does within the test.
func TestAProcessThatWasSuspendedDoesNotTakeOverItsOwnRun(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-suspended"}
	blocker := newBlockingNode()
	t.Cleanup(blocker.unblock)
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_suspended")
	const lease = time.Hour
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: sandbox.store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "suspended", DefaultTimeout: time.Minute, LeaseDuration: lease,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.RunOnce(sandbox.ctx)
		done <- err
	}()
	blocker.awaitStart(t)

	service.AgeLeasesForTest(2 * lease)
	if err := sandbox.db.Exec("UPDATE executions SET lease_expires_at = ? WHERE id = ?", time.Now().UTC().Add(-lease), queued.ID).Error; err != nil {
		t.Fatalf("expire the lease: %v", err)
	}
	second := make(chan bool, 1)
	go func() {
		worked, _ := service.RunOnce(sandbox.ctx)
		second <- worked
	}()
	select {
	case worked := <-second:
		if worked {
			t.Fatal("the process took over the run it is running")
		}
	case <-blocker.started:
		t.Fatal("the process started the run it is running a second time")
	case <-time.After(5 * time.Second):
		t.Fatal("the second claim never returned")
	}
	if remaining := sandbox.leaseRemaining(t, tenant, queued.ID); remaining < lease/2 {
		t.Errorf("the lease has %v left, want it renewed", remaining)
	}

	blocker.unblock()
	if err := <-done; err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	record, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != execution.StatusSucceeded || blocker.callCount() != 1 {
		t.Errorf("the run ended %s after %d calls of its node, want succeeded after 1", record.Status, blocker.callCount())
	}
}

// Suspended for longer than its lease, the process finds that another worker
// took the run over. It stops its own copy at the next claim rather than a
// third of a lease later.
func TestAProcessThatLostItsRunWhileSuspendedStopsIt(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-lost"}
	blocker := newBlockingNode()
	t.Cleanup(blocker.unblock)
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_lost")
	const lease = time.Hour
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: sandbox.store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "suspended", DefaultTimeout: time.Minute, LeaseDuration: lease,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	done := make(chan struct{})
	go func() {
		_, _ = service.RunOnce(sandbox.ctx)
		close(done)
	}()
	blocker.awaitStart(t)

	service.AgeLeasesForTest(2 * lease)
	if err := sandbox.db.Exec("UPDATE executions SET lease_owner = 'another/lease' WHERE id = ?", queued.ID).Error; err != nil {
		t.Fatalf("hand the run to another worker: %v", err)
	}
	if worked, err := service.RunOnce(sandbox.ctx); worked || err != nil {
		t.Fatalf("RunOnce() = %v, %v, want nothing to claim", worked, err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the run went on although another worker holds it")
	}
}

// How long a run may take says nothing about how long its worker may be gone.
func TestTheLeaseDoesNotFollowTheRunTimeout(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-lease-length"}
	blocker := newBlockingNode()
	t.Cleanup(blocker.unblock)
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_lease_length")
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: sandbox.store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "long", DefaultTimeout: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.RunOnce(sandbox.ctx)
		done <- err
	}()
	blocker.awaitStart(t)
	if remaining := sandbox.leaseRemaining(t, tenant, queued.ID); remaining > time.Minute || remaining < 20*time.Second {
		t.Errorf("the lease has %v left, want about a minute", remaining)
	}
	blocker.unblock()
	if err := <-done; err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
}

// busyStore refuses the first renewals, as a database does that is too busy to
// answer in time.
type busyStore struct {
	*repository.GORMExecutionStore
	refuse atomic.Int32
}

func (store *busyStore) ExtendLease(ctx context.Context, tenant repository.TenantScope, id, owner string, until time.Time) (bool, error) {
	if store.refuse.Add(-1) >= 0 {
		return false, errors.New("the database is busy")
	}
	return store.GORMExecutionStore.ExtendLease(ctx, tenant, id, owner, until)
}

// Three renewals that fail would take the whole lease if each waited for its
// turn.
func TestARefusedRenewalIsTriedAgainBeforeTheLeaseEnds(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-busy"}
	blocker := newBlockingNode()
	t.Cleanup(blocker.unblock)
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_busy")
	const lease = 3 * time.Second
	store := &busyStore{GORMExecutionStore: sandbox.store}
	store.refuse.Store(3)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "busy", DefaultTimeout: time.Minute, LeaseDuration: lease,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.RunOnce(sandbox.ctx)
		done <- err
	}()
	blocker.awaitStart(t)
	time.Sleep(lease + lease/6)
	if remaining := sandbox.leaseRemaining(t, tenant, queued.ID); remaining <= 0 {
		t.Errorf("the lease ran out %v ago while its worker was running", -remaining)
	}
	blocker.unblock()
	if err := <-done; err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
}

// slowClaimStore hands a claim over late, as a database does that is slow to
// commit it.
type slowClaimStore struct {
	*repository.GORMExecutionStore
	delay time.Duration
}

func (store slowClaimStore) ClaimNext(ctx context.Context, owner string, until time.Time) (execution.Record, workflow.Document, bool, error) {
	record, document, found, err := store.GORMExecutionStore.ClaimNext(ctx, owner, until)
	if found {
		time.Sleep(store.delay)
	}
	return record, document, found, err
}

// The lease runs from the claim, not from when the worker heard of it.
func TestAClaimThatUsedUpItsLeaseIsRenewedAtOnce(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-slow-claim"}
	blocker := newBlockingNode()
	t.Cleanup(blocker.unblock)
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_slow_claim")
	const lease = 6 * time.Second
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: slowClaimStore{sandbox.store, lease * 3 / 4}, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "slow-claim", DefaultTimeout: time.Minute, LeaseDuration: lease,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.RunOnce(sandbox.ctx)
		done <- err
	}()
	blocker.awaitStart(t)
	time.Sleep(lease / 12)
	if remaining := sandbox.leaseRemaining(t, tenant, queued.ID); remaining < lease/2 {
		t.Errorf("%v of the lease are left, want it renewed when the run began", remaining)
	}
	blocker.unblock()
	if err := <-done; err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
}

// slowBusyStore answers a claim late and then refuses the first renewals.
type slowBusyStore struct {
	slowClaimStore
	refuse atomic.Int32
}

func (store *slowBusyStore) ExtendLease(ctx context.Context, tenant repository.TenantScope, id, owner string, until time.Time) (bool, error) {
	if store.refuse.Add(-1) >= 0 {
		return false, errors.New("the database is busy")
	}
	return store.GORMExecutionStore.ExtendLease(ctx, tenant, id, owner, until)
}

// A run is not given up because the database was too busy to say whose it is.
func TestALateClaimIsAskedAboutUntilThereIsAnAnswer(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-busy-claim"}
	var started atomic.Int32
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(
		func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			started.Add(1)
			return workflow.NodeOutput{{}}, nil
		})); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_busy_claim")
	const lease = 2 * time.Second
	store := &slowBusyStore{slowClaimStore: slowClaimStore{sandbox.store, lease * 3 / 4}}
	store.refuse.Store(4)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "busy-claim", DefaultTimeout: time.Minute, LeaseDuration: lease,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	if _, err := service.RunOnce(sandbox.ctx); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	record, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if record.Status != execution.StatusSucceeded || started.Load() != 1 {
		t.Errorf("the run is %q after %d starts, want it done after one", record.Status, started.Load())
	}
}

// refusingStore has no database behind it for its first claims, and then one
// that does not let it in.
type refusingStore struct {
	*repository.GORMExecutionStore
	refuse atomic.Int32
}

func (store *refusingStore) ClaimNext(ctx context.Context, owner string, until time.Time) (execution.Record, workflow.Document, bool, error) {
	if store.refuse.Add(-1) >= 0 {
		if store.refuse.Load() < 10 {
			return execution.Record{}, workflow.Document{}, false, errors.New("permission denied")
		}
		return execution.Record{}, workflow.Document{}, false, errors.New("connection refused")
	}
	return store.GORMExecutionStore.ClaimNext(ctx, owner, until)
}

func TestADatabaseThatIsAwayIsLoggedOnce(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	store := &refusingStore{GORMExecutionStore: sandbox.store}
	store.refuse.Store(20)
	var mu sync.Mutex
	var written bytes.Buffer
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors), WorkerID: "away", DefaultTimeout: time.Minute, PollInterval: 5 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(writerFunc(func(line []byte) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			return written.Write(line)
		}), nil)),
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	ctx, cancel := context.WithCancel(sandbox.ctx)
	defer cancel()
	if err := service.Start(ctx, 2); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	for deadline := time.Now().Add(10 * time.Second); store.refuse.Load() > -3; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the workers stopped looking for work")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, message := range []string{"connection refused", "permission denied"} {
		if got := strings.Count(written.String(), message); got != 1 {
			t.Errorf("%q was logged %d times, want once:\n%s", message, got, written.String())
		}
	}
}

type writerFunc func([]byte) (int, error)

func (write writerFunc) Write(line []byte) (int, error) { return write(line) }

// A claim that is answered after its lease has ended may be another worker's by
// then, and its first step must not run before that is known.
func TestAClaimThatOutlivedItsLeaseStartsNothing(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-late-claim"}
	var started atomic.Int32
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(
		func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			started.Add(1)
			return workflow.NodeOutput{{}}, nil
		})); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_late_claim")
	const lease = time.Second
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: slowClaimStore{sandbox.store, 2 * lease}, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "late-claim", DefaultTimeout: time.Minute, LeaseDuration: lease,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.RunOnce(sandbox.ctx)
		done <- err
	}()
	time.Sleep(lease + lease/2)
	taken, _, found, err := repository.NewExecutionStore(sandbox.db.DB).ClaimNext(sandbox.ctx, "next", time.Now().Add(time.Minute))
	if err != nil || !found || taken.ID != queued.ID {
		t.Fatalf("ClaimNext() = %q, %v, %v, want the run whose lease ended", taken.ID, found, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if got := started.Load(); got != 0 {
		t.Errorf("the late worker started %d steps of a run that another one has", got)
	}
}

// failingTraceStore refuses the trace write, which is the failure mode a run
// index collision used to produce.
//
// Both write paths are refused: the batch the service uses now and the single
// row it used before, so the test states the behaviour it wants — a failed
// trace is terminal — rather than the shape of the call that failed.
type failingTraceStore struct {
	*repository.GORMExecutionStore
}

func (store failingTraceStore) CreateNodeRuns(context.Context, repository.TenantScope, []execution.NodeRun) ([]execution.NodeRun, error) {
	return nil, fmt.Errorf("simulated trace write failure")
}

func (store failingTraceStore) CreateNodeRun(context.Context, repository.TenantScope, execution.NodeRun) (execution.NodeRun, error) {
	return execution.NodeRun{}, fmt.Errorf("simulated trace write failure")
}

// A trace that cannot be written settles the execution instead of leaving it
// running to be reclaimed and run again.
//
// This is the second half of BUG-hfhzq6 and the reason a single collision —
// one skipped row inside a loop — turned into a workflow that ran for ever:
// the persist error returned without a terminal write, the lease expired, the
// execution was reclaimed, and the whole graph ran again to fail at the same
// write. One failed execution carrying the reason is the same failure reported
// once.
func TestAFailedTraceWriteSettlesTheExecutionInsteadOfLeavingItForReclaim(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-persist-failure"}
	blocker := newBlockingNode()
	blocker.unblock()
	if err := sandbox.executors.Register("test.lease", engine.ExecutorFunc(blocker.execute)); err != nil {
		t.Fatalf("Register(lease executor) error = %v", err)
	}
	queued := sandbox.queuedLeaseWorkflow(t, tenant, "wf_persist_failure")

	const timeout = 300 * time.Millisecond
	failing, err := engine.NewService(engine.ServiceDeps{
		Executions: failingTraceStore{sandbox.store}, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "broken", DefaultTimeout: timeout,
	})
	if err != nil {
		t.Fatalf("NewService(failing) error = %v", err)
	}
	worked, runErr := failing.RunOnce(sandbox.ctx)
	if !worked {
		t.Fatal("RunOnce() claimed nothing, want the queued execution attempted")
	}
	if runErr == nil {
		t.Fatal("RunOnce() = nil error with a trace that cannot be written")
	}

	record, err := sandbox.store.Get(sandbox.ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got, want := record.Status, execution.StatusFailed; got != want {
		t.Fatalf("execution status = %q, want %q: a trace that cannot be written must be terminal, not left for a reclaim", got, want)
	}
	if !jsonContains(string(record.Error), `{"code":"execution.persist_failed"}`) {
		t.Errorf("execution error = %s, want the persist failure reported", record.Error)
	}
	if record.FinishedAt == nil {
		t.Error("execution finishedAt is nil")
	}

	// Past the lease it would have held, nothing may pick it up again.
	time.Sleep(timeout + 100*time.Millisecond)
	healthy, err := engine.NewService(engine.ServiceDeps{
		Executions: sandbox.store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "healthy", DefaultTimeout: timeout,
	})
	if err != nil {
		t.Fatalf("NewService(healthy) error = %v", err)
	}
	if worked, err := healthy.RunOnce(sandbox.ctx); err != nil || worked {
		t.Fatalf("RunOnce(after persist failure) = (%v, %v), want nothing to claim: a failed trace must not be re-run for ever", worked, err)
	}
	if got := blocker.callCount(); got != 1 {
		t.Errorf("node calls = %d, want 1: the graph must not run again", got)
	}
}

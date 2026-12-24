package engine_test

// Graceful drain: what a process does with the runs it holds when it is told
// to stop. The workers stop claiming at once; the runs already executing keep
// going until Drain's window closes and only then are cancelled and settled.
// TestGracefulShutdownHandsNothingHalfDone (multiprocess_test.go) covers the
// run that outlives the window.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// drainFixture is one SQLite database holding a two-node workflow, manual
// trigger then test.drain, whose second node is the executor a test supplies.
type drainFixture struct {
	t        *testing.T
	db       *database.DB
	tenant   repository.TenantScope
	store    *repository.GORMExecutionStore
	catalog  *node.Registry
	runner   *engine.Runner
	services []*engine.Service
}

func newDrainFixture(t *testing.T, executor engine.ExecutorFunc) *drainFixture {
	t.Helper()
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: t.TempDir() + "/kilasflow.db"}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	if err := catalog.Register(multiprocessDefinition("test.drain", "test.drain")); err != nil {
		t.Fatalf("Register(test.drain) error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	if err := executors.Register("test.drain", executor); err != nil {
		t.Fatalf("Register(test.drain executor) error = %v", err)
	}
	tenant := repository.TenantScope{ID: "tenant-drain"}
	if _, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_drain", Name: "Drain",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "work", Name: "Work", Type: "test.drain", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{{
			ID: "manual-work", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "work", Port: "main"},
		}},
		Settings: map[string]any{},
	}); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	fixture := &drainFixture{
		t: t, db: db, tenant: tenant, catalog: catalog,
		store:  repository.NewExecutionStore(db.DB),
		runner: engine.NewRunner(executors),
	}
	// Registered after the database close, so it runs first: no worker is
	// left writing to a closed database when a test fails half way.
	t.Cleanup(fixture.stopAll)
	return fixture
}

func (fixture *drainFixture) queue() execution.Record {
	fixture.t.Helper()
	record, err := fixture.store.QueueManualLatest(context.Background(), fixture.tenant, "wf_drain", fixture.catalog, "", nil)
	if err != nil {
		fixture.t.Fatalf("QueueManualLatest() error = %v", err)
	}
	return record
}

func (fixture *drainFixture) service(workerID string, store engine.ExecutionStore) *engine.Service {
	fixture.t.Helper()
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: store, Catalog: fixture.catalog, Runner: fixture.runner,
		WorkerID: workerID, DefaultTimeout: 30 * time.Second,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		fixture.t.Fatalf("NewService() error = %v", err)
	}
	fixture.services = append(fixture.services, service)
	return service
}

// start runs a pool whose Start context outlives the test body: only Drain
// stops it, as in a process that drains on its signal.
func (fixture *drainFixture) start(workerID string, workers int) *engine.Service {
	fixture.t.Helper()
	service := fixture.service(workerID, fixture.store)
	poolCtx, stopPool := context.WithCancel(context.Background())
	fixture.t.Cleanup(stopPool)
	if err := service.Start(poolCtx, workers); err != nil {
		fixture.t.Fatalf("Start() error = %v", err)
	}
	service.Wake()
	return service
}

// stopAll is the hard stop behind every test: whatever a failing test left
// running is cancelled and waited for, bounded.
func (fixture *drainFixture) stopAll() {
	for _, service := range fixture.services {
		expired, cancel := context.WithDeadline(context.Background(), time.Now())
		_ = service.Drain(expired)
		cancel()
		bounded, cancelBounded := context.WithTimeout(context.Background(), 5*time.Second)
		_ = service.Drain(bounded)
		cancelBounded()
	}
}

func (fixture *drainFixture) get(id string) execution.Record {
	fixture.t.Helper()
	record, err := fixture.store.Get(context.Background(), fixture.tenant, id)
	if err != nil {
		fixture.t.Fatalf("Get(%s) error = %v", id, err)
	}
	return record
}

// drainAsync starts Drain in the background, waits until it has stopped the
// claiming, and returns where its result will arrive.
func drainAsync(t *testing.T, service *engine.Service, window time.Duration) <-chan error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), window)
	result := make(chan error, 1)
	go func() {
		defer cancel()
		result <- service.Drain(ctx)
	}()
	select {
	case <-service.DrainBegunForTest():
	case <-time.After(10 * time.Second):
		t.Fatal("Drain() never stopped the claiming")
	}
	return result
}

func awaitDrain(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("Drain() did not return within 30 s")
		return nil
	}
}

// gate is a node that reports each entry and finishes when released, unless
// its context ends first.
type gate struct {
	entered chan context.Context
	release chan struct{}
	once    sync.Once
}

func newGate() *gate {
	return &gate{entered: make(chan context.Context, 8), release: make(chan struct{})}
}

func (gate *gate) open() { gate.once.Do(func() { close(gate.release) }) }

func (gate *gate) executor(honourCancel bool) engine.ExecutorFunc {
	return func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		gate.entered <- ctx
		done := ctx.Done()
		if !honourCancel {
			done = nil
		}
		select {
		case <-gate.release:
			return workflow.NodeOutput{input["main"]}, nil
		case <-done:
			return nil, ctx.Err()
		}
	}
}

func (gate *gate) awaitEntry(t *testing.T) context.Context {
	t.Helper()
	select {
	case ctx := <-gate.entered:
		return ctx
	case <-time.After(10 * time.Second):
		t.Fatal("the run never reached its node: no worker claimed it")
		return nil
	}
}

// The signal arrives while a short run is in flight: the run is not cancelled
// but finishes inside the window, and is written as succeeded with its lease
// released before Drain returns.
func TestDrainLetsARunInsideTheWindowSucceed(t *testing.T) {
	gate := newGate()
	fixture := newDrainFixture(t, gate.executor(true))
	queued := fixture.queue()
	service := fixture.start("drain-ok", 1)
	nodeCtx := gate.awaitEntry(t)

	result := drainAsync(t, service, 30*time.Second)
	if err := nodeCtx.Err(); err != nil {
		t.Fatalf("run context at the signal = %v, want the run left running", err)
	}
	gate.open()
	if err := awaitDrain(t, result); err != nil {
		t.Fatalf("Drain() error = %v, want nil once the run finished", err)
	}
	settled := fixture.get(queued.ID)
	if settled.Status != execution.StatusSucceeded {
		t.Errorf("status at Drain() return = %q (error %s), want %q", settled.Status, settled.Error, execution.StatusSucceeded)
	}
	if settled.LeaseOwner != "" {
		t.Errorf("lease owner at Drain() return = %q, want it released", settled.LeaseOwner)
	}
}

// Nothing is claimed once the signal has arrived: a run queued behind the one
// in flight, and woken for, stays queued with no lease for another process —
// which then runs it.
func TestDrainClaimsNothingAfterTheSignal(t *testing.T) {
	gate := newGate()
	fixture := newDrainFixture(t, gate.executor(true))
	first := fixture.queue()
	service := fixture.start("drain-busy", 1)
	gate.awaitEntry(t)
	// Queued while the only worker is inside the first run, so the worker can
	// only meet it on its next claim — which the drain must forbid.
	second := fixture.queue()

	result := drainAsync(t, service, 30*time.Second)
	service.Wake()
	gate.open()
	if err := awaitDrain(t, result); err != nil {
		t.Fatalf("Drain() error = %v, want nil", err)
	}
	if got := fixture.get(first.ID).Status; got != execution.StatusSucceeded {
		t.Errorf("first run status = %q, want %q", got, execution.StatusSucceeded)
	}
	left := fixture.get(second.ID)
	if left.Status != execution.StatusQueued || left.LeaseOwner != "" {
		t.Fatalf("second run after the drain = (%q, lease %q), want queued with no lease", left.Status, left.LeaseOwner)
	}

	// Another replica takes it as if this process had never seen it.
	other := fixture.service("drain-other", fixture.store)
	if worked, err := other.RunOnce(context.Background()); err != nil || !worked {
		t.Fatalf("RunOnce(other replica) = (%v, %v), want the queued run claimed", worked, err)
	}
	if got := fixture.get(second.ID).Status; got != execution.StatusSucceeded {
		t.Errorf("second run status on the other replica = %q, want %q", got, execution.StatusSucceeded)
	}
}

// Idle workers stop at the signal rather than at the window's end: a pool with
// nothing in flight drains at once, whatever window it was given.
func TestDrainReturnsAtOnceWhenNoRunIsInFlight(t *testing.T) {
	fixture := newDrainFixture(t, newGate().executor(true))
	service := fixture.start("drain-idle", 3)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	began := time.Now()
	if err := service.Drain(ctx); err != nil {
		t.Fatalf("Drain(idle pool) error = %v, want nil", err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("Drain(idle pool) took %v, want it to return without waiting out the window", took)
	}
}

// server.shutdown_timeout: 0 hands Drain a deadline already passed, which
// cancels the run at once — the behaviour before graceful drain existed. The
// cancellation is synchronous with Drain, and the run still settles as
// cancelled with its lease released.
func TestDrainWithNoWindowCancelsAtOnce(t *testing.T) {
	gate := newGate()
	fixture := newDrainFixture(t, gate.executor(true))
	queued := fixture.queue()
	service := fixture.start("drain-zero", 1)
	nodeCtx := gate.awaitEntry(t)

	expired, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	if err := service.Drain(expired); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain(no window) error = %v, want nil or the deadline", err)
	}
	if !errors.Is(nodeCtx.Err(), context.Canceled) {
		t.Fatalf("run context after Drain(no window) = %v, want it cancelled before Drain returned", nodeCtx.Err())
	}

	settle, stopSettle := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopSettle()
	if err := service.Drain(settle); err != nil {
		t.Fatalf("Drain(settle) error = %v, want the cancelled run settled", err)
	}
	settled := fixture.get(queued.ID)
	if settled.Status != execution.StatusCancelled || settled.LeaseOwner != "" {
		t.Errorf("run after Drain(no window) = (%q, lease %q), want cancelled with no lease", settled.Status, settled.LeaseOwner)
	}
}

// A node that ignores cancellation cannot hold shutdown open: Drain cancels
// the run when its window closes and returns at its deadline anyway. The run
// is not mistaken for a success when the node later returns: it settles as
// cancelled.
func TestDrainReturnsAtItsDeadlineWhenANodeIgnoresCancellation(t *testing.T) {
	gate := newGate()
	fixture := newDrainFixture(t, gate.executor(false))
	queued := fixture.queue()
	service := fixture.start("drain-stuck", 1)
	nodeCtx := gate.awaitEntry(t)

	const window = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()
	began := time.Now()
	err := service.Drain(ctx)
	took := time.Since(began)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain(stuck node) error = %v, want the deadline reported rather than waited out", err)
	}
	if took > 10*time.Second {
		t.Errorf("Drain(stuck node) took %v, want it back at its %v deadline", took, window)
	}
	if !errors.Is(nodeCtx.Err(), context.Canceled) {
		t.Errorf("run context at Drain() return = %v, want it cancelled when the window closed", nodeCtx.Err())
	}
	if got := fixture.get(queued.ID).Status; got != execution.StatusRunning {
		t.Errorf("status while the node is stuck = %q, want still running under its lease", got)
	}

	gate.open()
	settle, stopSettle := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopSettle()
	if err := service.Drain(settle); err != nil {
		t.Fatalf("Drain(after the node returned) error = %v, want nil", err)
	}
	settled := fixture.get(queued.ID)
	if settled.Status != execution.StatusCancelled || settled.LeaseOwner != "" {
		t.Errorf("run after the stuck node returned = (%q, lease %q), want cancelled with no lease", settled.Status, settled.LeaseOwner)
	}
}

// claimThenStop is a store whose claim lands and is immediately followed by
// the hard stop: the window between a worker winning an execution and its run
// starting.
type claimThenStop struct {
	*repository.GORMExecutionStore
	stop context.CancelFunc
}

func (store claimThenStop) ClaimNext(ctx context.Context, workerID string, leaseUntil time.Time) (execution.Record, workflow.Document, bool, error) {
	record, document, claimed, err := store.GORMExecutionStore.ClaimNext(ctx, workerID, leaseUntil)
	if claimed {
		store.stop()
	}
	return record, document, claimed, err
}

// A stop that lands between the claim and the run's first node still settles
// the claimed run: cancelled with its lease released, never left running under
// a lease nobody renews until it expires.
func TestStopBetweenClaimAndRunSettlesTheClaim(t *testing.T) {
	gate := newGate()
	fixture := newDrainFixture(t, gate.executor(true))
	queued := fixture.queue()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	service := fixture.service("drain-claim", claimThenStop{GORMExecutionStore: fixture.store, stop: stop})

	worked, err := service.RunOnce(ctx)
	if err != nil || !worked {
		t.Fatalf("RunOnce(stopped after claim) = (%v, %v), want the claim settled without error", worked, err)
	}
	select {
	case <-gate.entered:
		t.Error("the node ran after the stop, want the run stopped before its first node")
	default:
	}
	settled := fixture.get(queued.ID)
	if settled.Status != execution.StatusCancelled || settled.LeaseOwner != "" {
		t.Errorf("claimed run after the stop = (%q, lease %q), want cancelled with no lease", settled.Status, settled.LeaseOwner)
	}
}

// A run that fails inside the drain window starts its error workflow inline,
// in the same worker. That error workflow is work the pool holds like any
// other: it keeps going through the window and is cancelled when the window
// closes, settling cancelled with its lease released before Drain returns. It
// used to run under the detached context the terminal writes use, so Drain
// could not stop it: Drain returned at its deadline with the error workflow
// still running under a lease, for a lease expiry to reclaim and run again.
func TestDrainCancelsAnErrorWorkflowStartedInTheWindow(t *testing.T) {
	gate := newGate()
	inner := gate.executor(true)
	fixture := newDrainFixture(t, func(ctx context.Context, node workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		if node.ID == "fail" {
			return nil, errors.New("the upstream rejected the call")
		}
		return inner(ctx, node, input, request)
	})
	workflows := repository.NewWorkflowStore(fixture.db.DB)
	twoNodes := func(id, name, second string, settings map[string]any) workflow.Document {
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion,
			ID:            id, Name: name,
			Nodes: []workflow.Node{
				{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
				{ID: second, Name: "Work", Type: "test.drain", TypeVersion: workflow.V(1)},
			},
			Connections: []workflow.Connection{{
				ID: "manual-work", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
				Target: workflow.Endpoint{NodeID: second, Port: "main"},
			}},
			Settings: settings,
		}
	}
	ctx := context.Background()
	if _, err := workflows.SaveDraft(ctx, fixture.tenant, twoNodes("wf_alert", "Alert", "alert", map[string]any{})); err != nil {
		t.Fatalf("SaveDraft(error workflow) error = %v", err)
	}
	if _, err := workflows.SaveDraft(ctx, fixture.tenant, twoNodes("wf_fragile", "Fragile", "fail", map[string]any{"errorWorkflow": "wf_alert"})); err != nil {
		t.Fatalf("SaveDraft(failing workflow) error = %v", err)
	}
	failing, err := fixture.store.QueueManualLatest(ctx, fixture.tenant, "wf_fragile", fixture.catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	service := fixture.start("drain-error-workflow", 1)
	nodeCtx := gate.awaitEntry(t)

	const window = 2 * time.Second
	result := drainAsync(t, service, window)
	if err := nodeCtx.Err(); err != nil {
		t.Fatalf("error workflow context at the signal = %v, want it left running inside the window", err)
	}
	if err := awaitDrain(t, result); err != nil {
		t.Fatalf("Drain() error = %v, want the error workflow cancelled and settled before the deadline", err)
	}
	if !errors.Is(nodeCtx.Err(), context.Canceled) {
		t.Errorf("error workflow context at Drain() return = %v, want it cancelled when the window closed", nodeCtx.Err())
	}
	if got := fixture.get(failing.ID).Status; got != execution.StatusFailed {
		t.Errorf("failing run status = %q, want %q", got, execution.StatusFailed)
	}
	page, err := fixture.store.List(ctx, fixture.tenant, repository.ExecutionFilter{WorkflowID: "wf_alert"})
	if err != nil {
		t.Fatalf("List(error workflow executions) error = %v", err)
	}
	if len(page.Records) != 1 {
		t.Fatalf("error workflow executions = %d, want 1", len(page.Records))
	}
	alert := page.Records[0]
	if alert.Status != execution.StatusCancelled || alert.LeaseOwner != "" {
		t.Errorf("error workflow at Drain() return = (%q, lease %q), want cancelled with no lease", alert.Status, alert.LeaseOwner)
	}
}

// A run that is cancelled while an expression is being worked out is cancelled,
// not failed.
func TestAnExpressionEndsWithItsRunAsCancelled(t *testing.T) {
	gate := newGate()
	fixture := newDrainFixture(t, func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		rows := make([]any, 3_000)
		item := workflow.Item{JSON: map[string]any{"rows": rows}}
		gate.entered <- ctx
		for index := range 1_000 {
			if _, err := expression.Evaluate("{{ $json.rows.map(a => $json.rows.filter(b => a > 5).length).length }}", request.ExpressionContext(item, input, index)); err != nil && errors.Is(err, expression.ErrStopped) {
				return nil, fmt.Errorf("item %d: %w", index, err)
			}
		}
		return workflow.NodeOutput{input["main"]}, nil
	})
	service := fixture.start("worker-expression", 1)
	record := fixture.queue()
	service.Wake()
	gate.awaitEntry(t)
	_ = awaitDrain(t, drainAsync(t, service, 50*time.Millisecond))
	if settled := fixture.get(record.ID); settled.Status != execution.StatusCancelled {
		t.Errorf("the run is %s, want cancelled", settled.Status)
	}
}

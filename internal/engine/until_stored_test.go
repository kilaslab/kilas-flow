package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// endings are how a run can be over, told by what its last step answers.
var endings = map[string]struct {
	answer error
	status execution.Status
}{
	"succeeds":  {nil, execution.StatusSucceeded},
	"fails":     {errors.New("the step says no"), execution.StatusFailed},
	"pauses":    {&engine.SuspendError{Mode: engine.WaitModeInterval}, execution.StatusSucceeded},
	"in a call": {nil, execution.StatusSucceeded},
}

// actingRun saves a workflow whose only step is act, or one that calls it.
func actingRun(t *testing.T, site chatLimitSite, called bool, act engine.ExecutorFunc) {
	t.Helper()
	if err := site.catalog.Register(multiprocessDefinition("test.act", "test.act")); err != nil {
		t.Fatal(err)
	}
	if err := site.executors.Register("test.act", act); err != nil {
		t.Fatal(err)
	}
	link := func(from, to string) []workflow.Connection {
		return []workflow.Connection{{ID: from + "-" + to, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: from, Port: "main"}, Target: workflow.Endpoint{NodeID: to, Port: "main"}}}
	}
	step := workflow.Node{ID: "act", Name: "Act", Type: "test.act", TypeVersion: workflow.V(1)}
	document := func(id string, first, second workflow.Node) workflow.Document {
		return workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: id, Name: id, Nodes: []workflow.Node{first, second},
			Connections: link(first.ID, second.ID), Settings: map[string]any{}}
	}
	store := repository.NewWorkflowStore(site.db.DB)
	if called {
		if _, err := store.SaveDraft(site.ctx, site.tenant, document("wf_acting_child",
			workflow.Node{ID: "called", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1)}, step)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Activate(site.ctx, site.tenant, "wf_acting_child", site.catalog); err != nil {
			t.Fatal(err)
		}
		step = workflow.Node{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"workflowId": "wf_acting_child"}}
	}
	if _, err := store.SaveDraft(site.ctx, site.tenant, document("wf_acting",
		workflow.Node{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}, step)); err != nil {
		t.Fatal(err)
	}
}

func (site chatLimitSite) queueActing(t *testing.T) string {
	t.Helper()
	record, err := site.store.QueueManualLatest(site.ctx, site.tenant, "wf_acting", site.catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	return record.ID
}

func (site chatLimitSite) process(t *testing.T, worker string, store engine.ExecutionStore, lease time.Duration) *engine.Service {
	return site.processWith(t, worker, store, lease, nil)
}

func (site chatLimitSite) processWith(t *testing.T, worker string, store engine.ExecutionStore, lease time.Duration, variables engine.VariableSource) *engine.Service {
	t.Helper()
	service, err := engine.NewService(engine.ServiceDeps{
		Variables:  variables,
		Executions: store, Catalog: site.catalog, Runner: engine.NewRunner(site.executors), WorkerID: worker,
		DefaultTimeout: time.Minute, LeaseDuration: lease, SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType,
		PollInterval: 20 * time.Millisecond, SweepInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// settled waits until a run is over.
func (site chatLimitSite) settled(t *testing.T, id string) execution.Record {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		record, err := site.store.Get(site.ctx, site.tenant, id)
		if err == nil && record.FinishedAt != nil {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run is still %q (%v)", record.Status, err)
		}
	}
}

// A database that takes no writes when a run has done its last step, for longer than
// a lease, has the run written once it does. It is not done a second time.
func TestARunThatTheDatabaseDoesNotTakeIsKept(t *testing.T) {
	const lease = 400 * time.Millisecond
	for name, ending := range endings {
		for _, kind := range []string{refuses, readOnly, full} {
			t.Run(name+", "+kind, func(t *testing.T) {
				eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
					ctx, stop := context.WithCancel(site.ctx)
					defer stop()
					cut := &outage{kind: kind}
					cut.register(t, site.db)
					var acts atomic.Int64
					actingRun(t, site, name == "in a call", func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
						acts.Add(1)
						cut.away.Store(true)
						time.AfterFunc(3*lease, func() { cut.away.Store(false) })
						if pause := (*engine.SuspendError)(nil); errors.As(ending.answer, &pause) {
							return nil, &engine.SuspendError{Mode: pause.Mode, ExpiresAt: time.Now().Add(lease)}
						}
						return workflow.NodeOutput{{{JSON: map[string]any{"done": true}}}}, ending.answer
					})
					id := site.queueActing(t)
					if err := site.process(t, "keeps", site.store, lease).Start(ctx, 2); err != nil {
						t.Fatal(err)
					}
					record := site.settled(t, id)
					if record.Status != ending.status {
						t.Errorf("the run is %q %s, want %q", record.Status, record.Error, ending.status)
					}
					if len(record.NodeRuns) != 2 {
						t.Errorf("%d steps are stored, want 2", len(record.NodeRuns))
					}
					time.Sleep(2 * lease)
					if acts.Load() != 1 {
						t.Errorf("the step ran %d times", acts.Load())
					}
					var open int64
					if err := site.db.Table("executions").Where("tenant_id = ? AND finished_at IS NULL", site.tenant.ID).Count(&open).Error; err != nil || open != 0 {
						t.Errorf("%d runs are not over, %v", open, err)
					}
				})
			})
		}
	}
}

// A process that is cut off from the database while others are not loses its run to
// one of them when the lease is over. What it stores late, while that one is at it,
// changes nothing.
func TestARunKeptForTooLongIsNotStoredOverAnothers(t *testing.T) {
	const lease = 500 * time.Millisecond
	for _, name := range []string{"succeeds", "fails", "pauses"} {
		t.Run(name, func(t *testing.T) {
			eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
				cut, late := &cutOff{ExecutionStore: site.store}, make(chan struct{})
				var acts atomic.Int64
				actingRun(t, site, false, func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					by := acts.Add(1)
					if by == 1 {
						cut.away.Store(true)
						if name != "succeeds" {
							answer := endings[name].answer
							if name == "pauses" {
								answer = &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: time.Now().Add(time.Hour)}
							}
							return nil, answer
						}
					} else {
						cut.away.Store(false)
						select {
						case <-late:
						case <-time.After(10 * time.Second):
							t.Error("the first process still tries to store the run")
						}
					}
					return workflow.NodeOutput{{{JSON: map[string]any{"by": by}}}}, nil
				})
				id := site.queueActing(t)
				go func() {
					defer close(late)
					_, _ = site.process(t, "cut-off", cut, lease).RunOnce(site.ctx)
				}()
				waitFor(t, func() bool { return acts.Load() == 1 })
				ctx, stop := context.WithCancel(site.ctx)
				defer stop()
				if err := site.process(t, "other", site.store, lease).Start(ctx, 1); err != nil {
					t.Fatal(err)
				}
				record := site.settled(t, id)
				if acts.Load() != 2 || record.Status != execution.StatusSucceeded || !strings.Contains(string(record.Output), `"by":2`) || len(record.NodeRuns) != 2 {
					t.Errorf("after %d tries the run is %q with %s and %d steps, want what the other process made of it", acts.Load(), record.Status, record.Output, len(record.NodeRuns))
				}
				var waits int64
				if err := site.db.Table("execution_waits").Where("tenant_id = ?", site.tenant.ID).Count(&waits).Error; err != nil || waits != 0 {
					t.Errorf("%d waits, %v", waits, err)
				}
			})
		})
	}
}

// A disk can take a small row for good and none that is larger. A run whose trace is
// refused like that ends, and says so, when the time for it is over. The time in which
// the database takes no write at all is not counted.
func TestARunWhoseTraceAloneIsRefusedEnds(t *testing.T) {
	defer engine.StoreKeepsForTest(time.Second)()
	eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
		store := &onlySmall{cutOff: cutOff{ExecutionStore: site.store}}
		var acts atomic.Int64
		var ended time.Time
		actingRun(t, site, false, func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			acts.Add(1)
			time.Sleep(200 * time.Millisecond) // The first step is stored by now.
			store.full.Store(true)
			ended = time.Now()
			time.AfterFunc(500*time.Millisecond, func() { store.away.Store(true) })
			time.AfterFunc(3500*time.Millisecond, func() { store.away.Store(false) })
			return workflow.NodeOutput{{{JSON: map[string]any{}}}}, nil
		})
		id := site.queueActing(t)
		ctx, stop := context.WithCancel(site.ctx)
		defer stop()
		if err := site.process(t, "w", store, 10*time.Second).Start(ctx, 1); err != nil {
			t.Fatal(err)
		}
		record := site.settled(t, id)
		if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), "execution.persist_failed") {
			t.Errorf("the run is %q %s, want it failed because it could not be stored", record.Status, record.Error)
		}
		// The first try after the outage comes after 5s, and the next one 2s later.
		if took := time.Since(ended); took < 6*time.Second {
			t.Errorf("it ended after %s, want the outage of 3s not counted", took)
		}
		if acts.Load() != 1 {
			t.Errorf("the step ran %d times", acts.Load())
		}
	})
}

// onlySmall is a cutOff whose disk takes no rows of steps while it is full.
type onlySmall struct {
	cutOff
	full atomic.Bool
}

func (store *onlySmall) CreateNodeRuns(ctx context.Context, tenant repository.TenantScope, runs []execution.NodeRun) ([]execution.NodeRun, error) {
	if store.full.Load() && !store.away.Load() {
		return nil, noRoom{errors.New("database or disk is full")}
	}
	return store.cutOff.CreateNodeRuns(ctx, tenant, runs)
}

// An outage can end between a write that it refused and the next one of the lease. That
// write is not one that a working database refused.
func TestAnOutageThatEndsRightAfterAWrite(t *testing.T) {
	site := chatLimitSite{}
	site.ctx, site.db, site.store, site.catalog, site.executors, site.tenant = waitTestSetup(t)
	store := &endsAfterAWrite{cutOff: cutOff{ExecutionStore: site.store}}
	store.left.Store(6)
	actingRun(t, site, false, func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		time.Sleep(200 * time.Millisecond) // The first step is stored by now.
		store.away.Store(true)
		return workflow.NodeOutput{{{JSON: map[string]any{}}}}, nil
	})
	id := site.queueActing(t)
	ctx, stop := context.WithCancel(site.ctx)
	defer stop()
	if err := site.process(t, "w", store, 10*time.Second).Start(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if record := site.settled(t, id); record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 2 {
		t.Errorf("the run is %q %s with %d steps, want it as it ended", record.Status, record.Error, len(record.NodeRuns))
	}
}

// endsAfterAWrite is a cutOff whose outage is over after so many rows were refused.
type endsAfterAWrite struct {
	cutOff
	left atomic.Int64
}

func (store *endsAfterAWrite) CreateNodeRuns(ctx context.Context, tenant repository.TenantScope, runs []execution.NodeRun) ([]execution.NodeRun, error) {
	created, err := store.cutOff.CreateNodeRuns(ctx, tenant, runs)
	if err != nil && store.left.Add(-1) == 0 {
		store.away.Store(false)
	}
	return created, err
}

// A run that the database left before its first step, or before the first one after a
// wait, has not failed: it begins once the database answers.
func TestARunThatTheDatabaseLeavesBeforeItsFirstStepBegins(t *testing.T) {
	const lease = 500 * time.Millisecond
	for name, at := range map[string]int64{"at its start": 1, "after a wait": 2} {
		t.Run(name, func(t *testing.T) {
			eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
				cut := &outage{kind: refuses}
				cut.register(t, site.db)
				var acts atomic.Int64
				actingRun(t, site, false, func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					acts.Add(1)
					return nil, &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: time.Now().Add(lease)}
				})
				id := site.queueActing(t)
				variables := &leavingVariables{db: site.db, leave: func(call int64) {
					if call == at {
						cut.away.Store(true)
						time.AfterFunc(4*lease, func() { cut.away.Store(false) })
					}
				}}
				ctx, stop := context.WithCancel(site.ctx)
				defer stop()
				if err := site.processWith(t, "w", site.store, lease, variables).Start(ctx, 1); err != nil {
					t.Fatal(err)
				}
				if record := site.settled(t, id); record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 2 {
					t.Errorf("the run is %q %s with %d steps, want it as if nothing had been", record.Status, record.Error, len(record.NodeRuns))
				}
				if acts.Load() != 1 {
					t.Errorf("the step ran %d times", acts.Load())
				}
			})
		})
	}
}

// leavingVariables reads the variables of the database, and has something happen before.
type leavingVariables struct {
	db    *database.DB
	calls atomic.Int64
	leave func(call int64)
}

func (source *leavingVariables) VariablesFor(ctx context.Context, tenant repository.TenantScope, staging bool) (map[string]any, error) {
	source.leave(source.calls.Add(1))
	return repository.NewVariableStore(source.db.DB).VariablesFor(ctx, tenant, staging)
}

// Stopping does not wait for the database past its time, and the run is not lost.
func TestStoppingEndsTheTriesToStoreARun(t *testing.T) {
	const lease = 500 * time.Millisecond
	site := chatLimitSite{}
	site.ctx, site.db, site.store, site.catalog, site.executors, site.tenant = waitTestSetup(t)
	cut := &cutOff{ExecutionStore: site.store}
	var acts atomic.Int64
	actingRun(t, site, false, func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		cut.away.Store(acts.Add(1) == 1)
		return workflow.NodeOutput{{{JSON: map[string]any{}}}}, nil
	})
	id := site.queueActing(t)
	stopping := site.process(t, "stopping", cut, lease)
	if err := stopping.Start(site.ctx, 1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return cut.refused.Load() > 3 })
	ctx, cancel := context.WithTimeout(site.ctx, time.Second)
	defer cancel()
	begun := time.Now()
	if err := stopping.Drain(ctx); err != nil {
		t.Errorf("Drain() = %v after %s, want the worker ended in time", err, time.Since(begun))
	}
	next, stop := context.WithCancel(site.ctx)
	defer stop()
	if err := site.process(t, "next", site.store, lease).Start(next, 1); err != nil {
		t.Fatal(err)
	}
	if record := site.settled(t, id); record.Status != execution.StatusSucceeded {
		t.Errorf("the run is %q after the restart", record.Status)
	}
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it did not come to that")
		}
	}
}

// cutOff is the store of a process that cannot reach the database while it is away.
type cutOff struct {
	engine.ExecutionStore
	away    atomic.Bool
	refused atomic.Int64
}

func (store *cutOff) answer() error {
	if store.away.Load() {
		store.refused.Add(1)
		return errors.New("connection refused")
	}
	return nil
}

func (store *cutOff) ClaimNext(ctx context.Context, worker string, until time.Time) (execution.Record, workflow.Document, bool, error) {
	if err := store.answer(); err != nil {
		return execution.Record{}, workflow.Document{}, false, err
	}
	return store.ExecutionStore.ClaimNext(ctx, worker, until)
}

func (store *cutOff) ExtendLease(ctx context.Context, tenant repository.TenantScope, id, owner string, until time.Time) (bool, error) {
	if err := store.answer(); err != nil {
		return false, err
	}
	return store.ExecutionStore.ExtendLease(ctx, tenant, id, owner, until)
}

func (store *cutOff) ExecutionState(ctx context.Context, tenant repository.TenantScope, id string) (execution.Status, bool, error) {
	if err := store.answer(); err != nil {
		return "", false, err
	}
	return store.ExecutionStore.ExecutionState(ctx, tenant, id)
}

func (store *cutOff) CreateNodeRuns(ctx context.Context, tenant repository.TenantScope, runs []execution.NodeRun) ([]execution.NodeRun, error) {
	if err := store.answer(); err != nil {
		return nil, err
	}
	return store.ExecutionStore.CreateNodeRuns(ctx, tenant, runs)
}

func (store *cutOff) CreateNodeRun(ctx context.Context, tenant repository.TenantScope, run execution.NodeRun) (execution.NodeRun, error) {
	if err := store.answer(); err != nil {
		return execution.NodeRun{}, err
	}
	return store.ExecutionStore.CreateNodeRun(ctx, tenant, run)
}

func (store *cutOff) UpdateRuntime(ctx context.Context, tenant repository.TenantScope, record execution.Record) (execution.Record, error) {
	if err := store.answer(); err != nil {
		return execution.Record{}, err
	}
	return store.ExecutionStore.UpdateRuntime(ctx, tenant, record)
}

func (store *cutOff) SuspendExecution(ctx context.Context, tenant repository.TenantScope, params repository.SuspendWaitParams) (repository.Wait, execution.Record, error) {
	if err := store.answer(); err != nil {
		return repository.Wait{}, execution.Record{}, err
	}
	return store.ExecutionStore.SuspendExecution(ctx, tenant, params)
}

// A step that calls a workflow while the database is away waits for it, whether the call
// is not stored yet, is stored and nobody heard of it, or has not begun.
func TestACalledRunBeginsOnceTheDatabaseAnswers(t *testing.T) {
	const lease = 500 * time.Millisecond
	for _, name := range []string{"before it is stored", "as it is stored", "at its start", "for longer than its lease"} {
		t.Run(name, func(t *testing.T) {
			eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
				cut := &outage{kind: refuses}
				cut.register(t, site.db)
				leave := func() {
					cut.away.Store(true)
					time.AfterFunc(4*lease, func() { cut.away.Store(false) })
				}
				var acts atomic.Int64
				actingRun(t, site, true, func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					acts.Add(1)
					return workflow.NodeOutput{{{JSON: map[string]any{"done": true}}}}, nil
				})
				id, store := site.queueActing(t), &leavingCalls{GORMExecutionStore: site.store}
				variables := &leavingVariables{db: site.db, leave: func(int64) {}}
				switch name {
				case "before it is stored":
					store.before = leave
				case "as it is stored":
					store.lost = io.ErrUnexpectedEOF
				case "for longer than its lease":
					store.lost, store.after = io.ErrUnexpectedEOF, leave
				default:
					variables.leave = func(call int64) {
						if call == 2 {
							leave()
						}
					}
				}
				ctx, stop := context.WithCancel(site.ctx)
				defer stop()
				if err := site.processWith(t, "w", store, lease, variables).Start(ctx, 1); err != nil {
					t.Fatal(err)
				}
				if record := site.settled(t, id); record.Status != execution.StatusSucceeded {
					t.Errorf("the run is %q %s, want it as if nothing had been", record.Status, record.Error)
				}
				var called, open int64
				if err := site.db.Table("executions").Where("parent_execution_id = ?", id).Count(&called).Error; err != nil || called != 1 {
					t.Errorf("%d runs were called, %v", called, err)
				}
				if err := site.db.Table("executions").Where("finished_at IS NULL").Count(&open).Error; err != nil || open != 0 {
					t.Errorf("%d runs are not over, %v", open, err)
				}
				if acts.Load() != 1 {
					t.Errorf("the called step ran %d times", acts.Load())
				}
			})
		})
	}
}

// leavingCalls has something happen around the first call of a workflow, whose answer
// may be lost.
type leavingCalls struct {
	*repository.GORMExecutionStore
	calls         atomic.Int64
	before, after func()
	lost          error
}

func (store *leavingCalls) StartChild(ctx context.Context, tenant repository.TenantScope, call repository.ChildExecution) (execution.Record, workflow.Document, error) {
	first := store.calls.Add(1) == 1
	if first && store.before != nil {
		store.before()
	}
	record, document, err := store.GORMExecutionStore.StartChild(ctx, tenant, call)
	if first && store.after != nil {
		store.after()
	}
	if first && err == nil {
		err = store.lost
	}
	return record, document, err
}

// A step whose credential can't be read because the database is away waits for it. What
// a working database answers is the step's own error at once.
func TestAStepWaitsForItsCredentialWhileTheDatabaseIsAway(t *testing.T) {
	eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
		cut := &outage{kind: refuses}
		cut.register(t, site.db)
		held := &leavingCredentials{leave: func() {
			cut.away.Store(true)
			time.AfterFunc(time.Second, func() { cut.away.Store(false) })
		}, db: site.db}
		actingRun(t, site, false, func(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			credential, err := request.Credentials.ResolveCredential(ctx, "c")
			if err != nil {
				return nil, err
			}
			return workflow.NodeOutput{{{JSON: map[string]any{"type": credential.Type}}}}, nil
		})
		service, err := engine.NewService(engine.ServiceDeps{
			Credentials: held, Executions: site.store, Catalog: site.catalog, Runner: engine.NewRunner(site.executors), WorkerID: "w",
			DefaultTimeout: time.Minute, PollInterval: 20 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(site.ctx)
		defer stop()
		id := site.queueActing(t)
		if err := service.Start(ctx, 1); err != nil {
			t.Fatal(err)
		}
		if record := site.settled(t, id); record.Status != execution.StatusSucceeded {
			t.Errorf("the run is %q %s", record.Status, record.Error)
		}
		held.leave, held.fails = func() {}, io.ErrUnexpectedEOF // of the service that renews a token
		if record := site.settled(t, site.queueActing(t)); record.Status != execution.StatusFailed || held.asked.Load() != 1 {
			t.Errorf("the run is %q after %d tries", record.Status, held.asked.Load())
		}
	})
}

// leavingCredentials has one credential, which is in the database as far as it is there.
type leavingCredentials struct {
	db    *database.DB
	leave func()
	fails error
	asked atomic.Int64
}

func (store *leavingCredentials) Resolve(ctx context.Context, _ repository.TenantScope, id string) (credentials.Record, map[string]string, error) {
	if store.fails != nil {
		store.asked.Add(1)
		return credentials.Record{}, nil, store.fails
	}
	if store.leave != nil {
		leave := store.leave
		store.leave = nil
		leave()
	}
	var one int
	err := store.db.WithContext(ctx).Raw("SELECT 1").Scan(&one).Error
	return credentials.Record{ID: id, Type: "test"}, map[string]string{}, err
}

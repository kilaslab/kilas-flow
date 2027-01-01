package engine_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const megabyte = 1 << 20

// limited is an install whose runs may take 64 MB: about 15 of data in one
// step, which is saved in SQLite at three times its size beside itself.
type limited struct {
	// waitingRuns is ServiceDeps.WaitingRuns.
	waitingRuns int
	composition
	db   *gorm.DB
	pool *runmemory.Pool
	// fills counts the runs of test.fill by the id of the node.
	fills map[string]*atomic.Int64
	texts atomic.Int64
	// fillBytes is how long the texts of test.fill are, a megabyte if it is 0.
	fillBytes int
	// between is called by test.pause nodes.
	between func(context.Context) error
	store   *memoryStore
	// over is asked in place of store, where a test has one of its own.
	over engine.ExecutionStore
	// harmless is set before serve for steps that a run may take twice. Then only
	// test.send does something outside its run.
	harmless bool
	// events hears of the runs, if it is set before serve.
	events *events.Broker
	// sent counts the runs of test.send.
	sent atomic.Int64
	// lease is the workers', a minute if it is 0.
	lease time.Duration
}

// memoryStore fails or holds what a test asks for.
type memoryStore struct {
	*repository.GORMExecutionStore
	saveRows   func(context.Context, []execution.NodeRun) error
	checkpoint func(uint) error
	putBack    func(execution.Record) error
	// isBack is told of a run that is in the queue again, before its worker knows.
	isBack func(id string)
	// inputs counts those that were read apart from the run they are of, and noInput
	// is how many of these reads fail first.
	inputs, noInput atomic.Int64
	// state is told of a run when somebody looks how it stands.
	state func(id string)
	// queued is told of a run once it is stored, or before with stored false.
	queued func(stored bool) error
}

func (store *memoryStore) QueueClaimed(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID string, trigger execution.Trigger, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	if store.queued != nil {
		if err := store.queued(false); err != nil {
			return execution.Record{}, err
		}
	}
	record, err := store.GORMExecutionStore.QueueClaimed(ctx, tenant, claim, executionID, workflowID, versionID, trigger, triggerNodeID, input)
	if err == nil && store.queued != nil {
		if err := store.queued(true); err != nil {
			return execution.Record{}, err
		}
	}
	return record, err
}

func (store *memoryStore) CreateNodeRuns(ctx context.Context, tenant repository.TenantScope, runs []execution.NodeRun) ([]execution.NodeRun, error) {
	if store.saveRows != nil {
		if err := store.saveRows(ctx, runs); err != nil {
			return nil, err
		}
	}
	return store.GORMExecutionStore.CreateNodeRuns(ctx, tenant, runs)
}

func (store *memoryStore) PutBack(ctx context.Context, tenant repository.TenantScope, record execution.Record) (bool, error) {
	if store.putBack != nil {
		if err := store.putBack(record); err != nil {
			return false, err
		}
	}
	back, err := store.GORMExecutionStore.PutBack(ctx, tenant, record)
	if back && store.isBack != nil {
		store.isBack(record.ID)
	}
	return back, err
}

func (store *memoryStore) LoadData(ctx context.Context, tenant repository.TenantScope, id, nodeRunID string, text repository.RunData, size int64) ([]byte, error) {
	if text == repository.RunInput && nodeRunID == "" {
		store.inputs.Add(1)
		if store.noInput.Add(-1) >= 0 {
			return nil, errors.New("the database is away")
		}
	}
	return store.GORMExecutionStore.LoadData(ctx, tenant, id, nodeRunID, text, size)
}

func (store *memoryStore) ExecutionState(ctx context.Context, tenant repository.TenantScope, id string) (execution.Status, bool, error) {
	if store.state != nil {
		store.state(id)
	}
	return store.GORMExecutionStore.ExecutionState(ctx, tenant, id)
}

func (store *memoryStore) WaitCheckpoint(ctx context.Context, id uint) (json.RawMessage, error) {
	if store.checkpoint != nil {
		if err := store.checkpoint(id); err != nil {
			return nil, err
		}
	}
	return store.GORMExecutionStore.WaitCheckpoint(ctx, id)
}

func newLimited(t *testing.T, limit int64) *limited {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	target := config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "limited.db")}
	if dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN"); dsn != "" {
		target = config.Database{Driver: "postgres", DSN: ownDatabase(t, dsn)}
	}
	db, err := database.Open(context.Background(), target, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	setup := &limited{db: db.DB, fills: map[string]*atomic.Int64{}, store: &memoryStore{GORMExecutionStore: repository.NewExecutionStore(db.DB)}}
	setup.pool = runmemory.New(limit, db.Name() == "postgres")
	setup.executions, setup.workflows = setup.store.GORMExecutionStore, repository.NewWorkflowStore(db.DB)
	setup.tenant = repository.TenantScope{ID: "tenant-" + strings.ToLower(t.Name())}
	setup.serve(t, setup.pool, "memory-worker")
	return setup
}

// ownDatabase is an empty database on the server of dsn. A worker takes any run that
// is queued and a sweep any wait that is over, also what another test left.
func ownDatabase(t *testing.T, dsn string) string {
	t.Helper()
	admin, err := database.Open(context.Background(), config.Database{Driver: "postgres", DSN: dsn}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("kf_limited_%d_%d", os.Getpid(), databases.Add(1))
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	own, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	own.Path = "/" + name
	return own.String()
}

// databases numbers those of ownDatabase.
var databases atomic.Int64

// serve replaces the service, as after a restart with another setting.
func (setup *limited) serve(t *testing.T, pool *runmemory.Pool, worker string) *engine.Service {
	t.Helper()
	steps := map[string]engine.ExecutorFunc{
		// test.fill puts out mb megabytes, in texts nobody else has.
		"test.fill": func(ctx context.Context, step workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			count, found := setup.fills[step.ID]
			if found {
				count.Add(1)
			}
			mb, _ := step.Parameters["mb"].(float64)
			items := make([]workflow.Item, int(mb))
			for index := range items {
				items[index].JSON = map[string]any{"text": fmt.Sprint(setup.texts.Add(1)) + strings.Repeat("x", cmp.Or(setup.fillBytes, megabyte))}
			}
			return workflow.NodeOutput{items}, nil
		},
		// test.count says how long the text of its first item is.
		"test.count": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			text, _ := input["main"][0].JSON["text"].(string)
			return workflow.NodeOutput{{{JSON: map[string]any{"count": len(text)}}}}, nil
		},
		"test.little": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"count": float64(len(input["main"]))}}}}, nil
		},
		"test.pause": func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			if setup.between != nil {
				if err := setup.between(ctx); err != nil {
					return nil, err
				}
			}
			return workflow.NodeOutput{{{JSON: map[string]any{}}}}, nil
		},
		// test.same is test.pause that puts out what it got.
		"test.same": func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			if setup.between != nil {
				if err := setup.between(ctx); err != nil {
					return nil, err
				}
			}
			return workflow.NodeOutput{input["main"]}, nil
		},
		"test.send": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			setup.sent.Add(1)
			return workflow.NodeOutput{input["main"]}, nil
		},
		"test.hold": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: time.Now().Add(50 * time.Millisecond)}
		},
	}
	definitions := make([]node.Definition, 0, len(steps))
	// test.whole is test.pause for all of its items at once.
	steps["test.whole"] = steps["test.pause"]
	steps["test.work"] = func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		time.Sleep(time.Second / 2)
		return workflow.NodeOutput{{{JSON: map[string]any{}}}}, nil
	}
	for typeID := range steps {
		definition := stepType(typeID, typeID)
		definition.WholeBatch = typeID == "test.whole"
		if setup.harmless && typeID != "test.send" {
			definition.Harmless = func(map[string]any) bool { return true }
		}
		definitions = append(definitions, definition)
	}
	setup.catalog = testCatalog(t, definitions...)
	executors := engine.NewRegistry()
	for typeID, step := range steps {
		if err := executors.Register(typeID, step); err != nil {
			t.Fatal(err)
		}
	}
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	if err := nodes.RegisterExecutors(executors, policy, sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatal(err)
	}
	deps := engine.ServiceDeps{
		Executions: setup.store, Catalog: setup.catalog, Runner: engine.NewRunner(executors),
		WorkerID: worker, LeaseDuration: setup.lease, DefaultTimeout: 30 * time.Second, SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType,
		Memory: pool, ErrorTriggerType: nodes.ErrorTriggerNodeType, WaitingRuns: setup.waitingRuns,
	}
	if setup.over != nil {
		deps.Executions = setup.over
	}
	if setup.events != nil {
		deps.Events = setup.events
	}
	service, err := engine.NewService(deps)
	if err != nil {
		t.Fatal(err)
	}
	// A test sweeps when it wants to.
	service.SetTimerForTest(func(time.Duration, func()) *time.Timer { return &time.Timer{} })
	setup.service = service
	return service
}

// chainOf is a manual workflow of steps in a row, "id type mb" each.
func chainOf(name string, steps ...string) workflow.Document {
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: name, Settings: map[string]any{},
		Nodes: []workflow.Node{{ID: "manual", Name: "manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}}}
	for _, step := range steps {
		var id, typeID string
		var mb float64
		_, _ = fmt.Sscan(step, &id, &typeID, &mb)
		document.Connections = append(document.Connections, workflow.Connection{ID: "to-" + id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: document.Nodes[len(document.Nodes)-1].ID, Port: "main"}, Target: workflow.Endpoint{NodeID: id, Port: "main"}})
		document.Nodes = append(document.Nodes, workflow.Node{ID: id, Name: id, Type: typeID, TypeVersion: workflow.V(1), Parameters: map[string]any{"mb": mb}})
	}
	return document
}

func (setup *limited) save(t *testing.T, document workflow.Document) string {
	t.Helper()
	for _, step := range document.Nodes {
		if step.Type == "test.fill" {
			setup.fills[step.ID] = &atomic.Int64{}
		}
	}
	return setup.activate(t, setup.tenant, document)
}

func (setup *limited) queue(t *testing.T, workflowID string) string {
	t.Helper()
	queued, err := setup.executions.QueueManualLatest(context.Background(), setup.tenant, workflowID, setup.catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	return queued.ID
}

func (setup *limited) read(t *testing.T, id string) execution.Record {
	t.Helper()
	record, err := setup.executions.Get(context.Background(), setup.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

// tooMuch checks that the run failed at a node for want of memory, says which
// setting that is, and gave everything back.
func (setup *limited) tooMuch(t *testing.T, record execution.Record, nodeID string) {
	t.Helper()
	if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), runmemory.Setting) || !strings.Contains(string(record.Error), `node \"`+nodeID+`\"`) {
		t.Fatalf("the run is %s with %s, want it failed at %s and the setting named", record.Status, record.Error, nodeID)
	}
	last := record.NodeRuns[len(record.NodeRuns)-1]
	if last.NodeID != nodeID || last.Status != execution.StatusFailed || !strings.Contains(string(last.Error), runmemory.Setting) {
		t.Errorf("the last step is %s, %s with %s, want %s failed", last.NodeID, last.Status, last.Error, nodeID)
	}
	setup.idle(t)
}

func (setup *limited) idle(t *testing.T) {
	t.Helper()
	// A run is stored as finished a moment before what it took is handed back.
	for deadline := time.Now().Add(5 * time.Second); setup.pool.Taken() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("%d bytes are still taken after the run", setup.pool.Taken())
			return
		}
	}
}

func TestAStepThatPutsOutTooMuchFailsTheRunAndKeepsItsHistory(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	document := chainOf("Too much", "small test.fill 2", "big test.fill 40", "after test.little")
	document.Nodes[2].Settings = map[string]any{"retryOnFail": true, "maxTries": 3.0, "waitBetweenTries": 0.0}
	record := setup.runManual(t, setup.save(t, document), `{}`)
	setup.tooMuch(t, record, "big")
	if tried := setup.fills["big"].Load(); tried != 1 {
		t.Errorf("the step ran %d times, want once: it would put out as much again", tried)
	}
	if len(record.NodeRuns) != 3 || len(record.NodeRuns[1].Output) < 2*megabyte {
		t.Errorf("%d steps are stored, want three, with what the small one put out", len(record.NodeRuns))
	}
}

func TestManyStepsAddUpToTooMuch(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	steps := make([]string, 12)
	for index := range steps {
		steps[index] = fmt.Sprintf("s%d test.fill 7", index)
	}
	record := setup.runManual(t, setup.save(t, chainOf("Adds up", steps...)), `{}`)
	if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), runmemory.Setting) {
		t.Fatalf("a run of 84 MB is %s with %s", record.Status, record.Error)
	}
	if stored := len(record.NodeRuns); stored < 4 || stored > 9 {
		t.Errorf("%d steps are stored, want those that fit and the one that did not", stored)
	}
	setup.idle(t)
}

func TestDataThatIsOnlyHandedOnIsCountedOnce(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	record := setup.runManual(t, setup.save(t, chainOf("Hands on", "fill test.fill 7", "a kilasflow.noOp", "b kilasflow.noOp", "c kilasflow.noOp", "d kilasflow.noOp", "e kilasflow.noOp", "f kilasflow.noOp", "g kilasflow.noOp", "h kilasflow.noOp")), `{}`)
	if record.Status != execution.StatusSucceeded || len(record.NodeRuns) != 10 {
		t.Fatalf("the run is %s after %d steps: %s", record.Status, len(record.NodeRuns), record.Error)
	}
	setup.idle(t)
}

func TestContinueOnErrorGoesOnWithoutTheData(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	document := chainOf("Goes on", "big test.fill 40", "after test.little")
	document.Nodes[1].Settings = map[string]any{"continueOnFail": true}
	record := setup.runManual(t, setup.save(t, document), `{}`)
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("the run is %s with %s, want it to go on", record.Status, record.Error)
	}
	if big := record.NodeRuns[1]; !strings.Contains(string(big.Error)+string(big.Output), runmemory.Setting) {
		t.Errorf("the step does not say why it has no data: %s %s", big.Error, big.Output)
	}
	setup.idle(t)
}

func TestTheErrorWorkflowHearsOfARunThatHeldTooMuch(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	alert := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: "Alert", Settings: map[string]any{},
		Nodes:       []workflow.Node{{ID: "error", Name: "error", Type: nodes.ErrorTriggerNodeType, TypeVersion: workflow.V(1)}, {ID: "seen", Name: "seen", Type: "kilasflow.noOp", TypeVersion: workflow.V(1)}},
		Connections: []workflow.Connection{{ID: "c", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "error", Port: "main"}, Target: workflow.Endpoint{NodeID: "seen", Port: "main"}}}}
	alertID := setup.save(t, alert)
	document := chainOf("Fails", "big test.fill 40")
	document.Settings["errorWorkflow"] = alertID
	setup.tooMuch(t, setup.runManual(t, setup.save(t, document), `{}`), "big")
	page, err := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: alertID})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("the error workflow ran %d times (%v), want once", len(page.Records), err)
	}
	if heard := setup.read(t, page.Records[0].ID); heard.Status != execution.StatusSucceeded || !strings.Contains(string(heard.Output), runmemory.Setting) {
		t.Errorf("the error workflow is %s and heard %s", heard.Status, heard.Output)
	}
}

// settle runs what is queued and due until the run is over.
func (setup *limited) settle(t *testing.T, id string) execution.Record {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		if record := setup.read(t, id); record.FinishedAt != nil {
			return record
		}
		if _, err := setup.service.SweepWaits(context.Background()); err != nil {
			t.Fatal(err)
		}
		if worked, err := setup.service.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		} else if !worked {
			time.Sleep(20 * time.Millisecond)
		}
	}
	t.Fatalf("the run is still %s", setup.read(t, id).Status)
	return execution.Record{}
}

func TestAPauseAsksForItsCheckpoint(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	fits := setup.save(t, chainOf("Fits", "a test.fill 5", "b test.fill 5", "hold test.hold", "after test.little"))
	if record := setup.settle(t, setup.queue(t, fits)); record.Status != execution.StatusSucceeded {
		t.Fatalf("a run of 10 MB is %s with %s", record.Status, record.Error)
	}
	setup.idle(t)
	// Each step fits, and their checkpoint, which holds them all, does not.
	large := setup.save(t, chainOf("Does not", "a test.fill 7", "b test.fill 7", "c test.fill 5", "hold test.hold", "after test.little"))
	setup.tooMuch(t, setup.settle(t, setup.queue(t, large)), "hold")
}

// A run that paused on a larger server fails when it is to go on, at the Wait,
// and does not end the server or stay waiting.
func TestARunThatNoLongerFitsFailsWhereItWaited(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	for _, expired := range []bool{true, false} {
		setup.serve(t, runmemory.New(512*megabyte, false), "before")
		id := setup.queue(t, setup.save(t, chainOf(fmt.Sprintf("Pauses %t", expired), "a test.fill 7", "b test.fill 7", "c test.fill 7", "d test.fill 7", "hold test.hold", "after test.little")))
		if _, err := setup.service.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if record := setup.read(t, id); record.Status != execution.StatusWaiting {
			t.Fatalf("the run is %s, want it waiting", record.Status)
		}
		time.Sleep(60 * time.Millisecond)
		if !expired {
			if _, err := setup.service.SweepWaits(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		setup.serve(t, setup.pool, "after")
		record := setup.settle(t, id)
		if expired {
			// The sweep fails it, which adds no step to the run, as when a
			// deadline passes.
			record.NodeRuns = append(record.NodeRuns, execution.NodeRun{NodeID: "hold", Status: execution.StatusFailed, Error: record.Error})
		}
		setup.tooMuch(t, record, "hold")
	}
}

func TestASubWorkflowGivesItsDataBack(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	child := chainOf("Child", "fill test.fill 12", "sum test.little")
	child.Nodes[0].Type = nodes.ExecuteWorkflowTriggerType
	childID := setup.save(t, child)
	parent := chainOf("Parent", "a kilasflow.executeWorkflow", "b kilasflow.executeWorkflow", "c kilasflow.executeWorkflow", "d kilasflow.executeWorkflow", "e kilasflow.executeWorkflow", "f kilasflow.executeWorkflow")
	for index := range parent.Nodes[1:] {
		parent.Nodes[index+1].Parameters = map[string]any{"workflowId": childID}
	}
	record := setup.runManual(t, setup.save(t, parent), `{}`)
	if record.Status != execution.StatusSucceeded {
		t.Fatalf("six calls that hold 12 MB each and return little: %s with %s", record.Status, record.Error)
	}
	setup.idle(t)
}

func TestASubWorkflowThatHoldsTooMuchFailsItsCall(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	child := chainOf("Child", "fill test.fill 40")
	child.Nodes[0].Type = nodes.ExecuteWorkflowTriggerType
	childID := setup.save(t, child)
	parent := chainOf("Parent", "call kilasflow.executeWorkflow")
	parent.Nodes[1].Parameters = map[string]any{"workflowId": childID}
	setup.tooMuch(t, setup.runManual(t, setup.save(t, parent), `{}`), "call")
	page, err := setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: childID})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("%d child runs (%v)", len(page.Records), err)
	}
	setup.tooMuch(t, setup.read(t, page.Records[0].ID), "fill")
}

// Large runs that fit one at a time take turns, and a small one does not wait
// for them. One that waits can be cancelled, and leaves nothing taken.
func TestLargeRunsTakeTurnsAndSmallOnesDoNotWait(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	large := setup.save(t, chainOf("Large", "a test.fill 3", "b test.fill 3", "c test.fill 3", "d test.fill 3", "e test.fill 3", "f test.fill 3", "g test.fill 3", "h test.fill 3", "i test.fill 3", "j test.fill 3", "pause test.pause", "after test.little"))
	small := setup.save(t, chainOf("Small", "little test.little", "again test.little"))
	inside, leave := make(chan struct{}, 8), make(chan struct{})
	setup.between = func(ctx context.Context) error {
		inside <- struct{}{}
		select {
		case <-leave:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	work := func() chan error {
		done := make(chan error, 1)
		go func() { _, err := setup.service.RunOnce(context.Background()); done <- err }()
		return done
	}
	first := setup.queue(t, large)
	firstDone := work()
	<-inside
	second, third := setup.queue(t, large), ""
	secondDone := work()
	setup.until(t, second, func(record execution.Record) bool { return setup.fills["b"].Load() == 2 })
	time.Sleep(50 * time.Millisecond)
	if len(inside) != 0 {
		t.Fatal("the second large run went on beside the first, without room for both")
	}
	// A small run passes both.
	id := setup.queue(t, small)
	started := time.Now()
	if _, err := setup.service.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if record := setup.read(t, id); record.Status != execution.StatusSucceeded || time.Since(started) > 5*time.Second {
		t.Fatalf("the small run is %s after %s", record.Status, time.Since(started))
	}
	// The one that waits is cancelled.
	third = second
	if _, err := setup.service.Cancel(context.Background(), setup.tenant, third); err != nil {
		t.Fatal(err)
	}
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
	if record := setup.read(t, third); record.Status != execution.StatusCancelled {
		t.Fatalf("the run that waited is %s with %s, want it cancelled", record.Status, record.Error)
	}
	// Another one gets its turn once the first is done.
	fourth := setup.queue(t, large)
	fourthDone := work()
	setup.until(t, fourth, func(execution.Record) bool { return setup.fills["b"].Load() == 3 })
	close(leave)
	if err := errors.Join(<-firstDone, <-fourthDone); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, fourth} {
		if record := setup.read(t, id); record.Status != execution.StatusSucceeded {
			t.Errorf("a large run is %s with %s", record.Status, record.Error)
		}
	}
	if err := setup.service.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	setup.idle(t)
}

func (setup *limited) until(t *testing.T, id string, met func(execution.Record) bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !met(setup.read(t, id)); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it did not come to that")
		}
	}
}

// A database that is slow, refuses a row or loses the connection leaves nothing
// taken once the run is over.
func TestADatabaseThatFailsLeavesNoMemoryTaken(t *testing.T) {
	for name, fail := range map[string]func(context.Context, []execution.NodeRun) error{
		"refuses": func(context.Context, []execution.NodeRun) error { return errors.New("connection reset by peer") },
		"panics":  func(context.Context, []execution.NodeRun) error { panic("driver") },
		"is slow": func(ctx context.Context, _ []execution.NodeRun) error { time.Sleep(200 * time.Millisecond); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			setup := newLimited(t, 64*megabyte)
			setup.store.saveRows = fail
			id := setup.queue(t, setup.save(t, chainOf("Large", "a test.fill 7", "b test.fill 7", "c test.little")))
			_, _ = setup.service.RunOnce(context.Background())
			setup.idle(t)
			if status := setup.read(t, id).Status; name == "is slow" && status != execution.StatusSucceeded {
				t.Errorf("the run is %s", status)
			}
			// The next one has all of it.
			setup.store.saveRows = nil
			if record := setup.settle(t, setup.queue(t, setup.save(t, chainOf("Next", "a test.fill 12", "c test.little")))); record.Status != execution.StatusSucceeded {
				t.Errorf("the next run is %s with %s", record.Status, record.Error)
			}
			setup.idle(t)
		})
	}
}

// One wait the database cannot read must not keep the others waiting.
func TestTheSweepGoesOnPastAWaitItCannotRead(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	workflowID := setup.save(t, chainOf("Waits", "hold test.hold", "after test.little"))
	ids := make([]string, 3)
	for index := range ids {
		ids[index] = setup.queue(t, workflowID)
		if _, err := setup.service.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(60 * time.Millisecond)
	unread := uint(0)
	setup.store.checkpoint = func(id uint) error {
		if unread == 0 || unread == id {
			unread = id
			return errors.New("missing chunk number 0 for toast value")
		}
		return nil
	}
	settled, err := setup.service.SweepWaits(context.Background())
	if settled != 2 || err == nil || !strings.Contains(err.Error(), "missing chunk") {
		t.Fatalf("%d waits were settled with error %v, want the two others, and the error told", settled, err)
	}
	setup.store.checkpoint = nil
	for _, id := range ids {
		if record := setup.settle(t, id); record.Status != execution.StatusSucceeded {
			t.Errorf("a run is %s with %s", record.Status, record.Error)
		}
	}
}

// What a step gathers before it puts anything out counts as it comes: the
// answers of its requests, and the results of its expressions.
func TestAStepStopsGatheringWhenThereIsNoMoreRoom(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	var asked atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"text":"%d%s"}`, asked.Load(), strings.Repeat("x", 5*megabyte))
	}))
	t.Cleanup(server.Close)
	document := chainOf("Asks", "many test.fill 200", "ask kilasflow.httpRequest")
	setup.fillBytes = 1000
	document.Nodes[2].Parameters = map[string]any{"method": "GET", "url": server.URL}
	setup.tooMuch(t, setup.runManual(t, setup.save(t, document), `{}`), "ask")
	if asked.Load() < 5 || asked.Load() > 15 {
		t.Errorf("it asked %d times for 5 MB each, of 200, with room for about 12", asked.Load())
	}

	fields := map[string]any{}
	for index := range 30 {
		fields[fmt.Sprintf("field%d", index)] = map[string]any{"mode": "expression", "value": "{{ 'x'.repeat(4000000) }}"}
	}
	document = chainOf("Computes", "set kilasflow.set")
	document.Nodes[1].Parameters = map[string]any{"assignments": fields}
	setup.tooMuch(t, setup.runManual(t, setup.save(t, document), `{}`), "set")
}

// Places for runs are few as well. A large run that waits for memory leaves its
// own to a small one, and goes on in it when the memory is there.
func TestALargeRunThatWaitsLeavesItsPlace(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	large := setup.save(t, chainOf("Large", "a test.fill 3", "b test.fill 3", "c test.fill 3", "d test.fill 3", "e test.fill 3", "f test.fill 3", "g test.fill 3", "h test.fill 3", "i test.fill 3", "j test.fill 3", "pause test.pause", "after test.little"))
	small := setup.save(t, chainOf("Small", "little test.little", "again test.little"))
	inside, leave := make(chan struct{}, 8), make(chan struct{})
	setup.between = func(context.Context) error {
		inside <- struct{}{}
		<-leave
		return nil
	}
	if err := setup.service.Start(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	start := func(workflowID string) (*engine.FastRun, error) {
		stored, err := setup.workflows.Get(t.Context(), setup.tenant, workflowID)
		if err != nil {
			t.Fatal(err)
		}
		binding := repository.WebhookBinding{TenantID: setup.tenant.ID, WorkflowID: workflowID, WorkflowVersionID: stored.ActiveVersion.ID, NodeID: stored.ActiveVersion.Document.Nodes[0].ID}
		return setup.service.StartInline(t.Context(), binding, engine.Payload{Text: []byte(`{}`)}, false)
	}
	answers := func() {
		t.Helper()
		run, err := start(small)
		if err != nil {
			t.Fatalf("the small run found no place: %v", err)
		}
		select {
		case <-run.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("the small run waits for the large ones")
		}
	}
	answers() // Its first run makes it known as small.
	first := setup.queue(t, large)
	<-inside
	second := setup.queue(t, large)
	setup.until(t, second, func(execution.Record) bool { return setup.fills["b"].Load() == 2 })
	answers()
	if _, err := start(large); !errors.Is(err, engine.ErrNotInline) {
		t.Errorf("a third large run in two places: error = %v, want it to wait in the queue", err)
	}
	close(leave)
	for _, id := range []string{first, second} {
		setup.until(t, id, func(record execution.Record) bool { return record.FinishedAt != nil })
		if record := setup.read(t, id); record.Status != execution.StatusSucceeded {
			t.Errorf("a large run is %s with %s", record.Status, record.Error)
		}
	}
	if err := setup.service.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	setup.idle(t)
}

// A request may hold its run for long after the memory of the body was given back:
// another body has it by then.
func TestARunThatEndedKeepsNothingOfItsBody(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	if err := setup.service.EnableFast(engine.FastOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := setup.service.Start(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	workflowID := setup.save(t, chainOf("Small", "little test.little"))
	stored, err := setup.workflows.Get(t.Context(), setup.tenant, workflowID)
	if err != nil {
		t.Fatal(err)
	}
	binding := repository.WebhookBinding{TenantID: setup.tenant.ID, WorkflowID: workflowID, WorkflowVersionID: stored.ActiveVersion.ID, NodeID: stored.ActiveVersion.Document.Nodes[0].ID}
	for name, start := range map[string]func(engine.Payload) (*engine.FastRun, error){
		"inline": func(payload engine.Payload) (*engine.FastRun, error) {
			return setup.service.StartInline(t.Context(), binding, payload, false)
		},
		"fast": func(payload engine.Payload) (*engine.FastRun, error) {
			return setup.service.StartFast(t.Context(), binding, payload)
		},
	} {
		value := new([1000]int)
		kept := weak.Make(value)
		run, err := start(engine.Payload{Text: []byte(`{}`), Item: map[string]any{"body": value}})
		if err != nil {
			t.Fatal(err)
		}
		<-run.Done()
		for deadline := time.Now().Add(5 * time.Second); kept.Value() != nil && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			runtime.GC()
		}
		if kept.Value() != nil {
			t.Errorf("%s: the run that ended still has its body", name)
		}
		runtime.KeepAlive(run)
	}
	if err := setup.service.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
}

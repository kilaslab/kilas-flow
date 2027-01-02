package engine_test

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A panic in a node used to end the process, and with it every run of every
// tenant: the graph runs on the worker's goroutine. These tests run a pool
// (Service.Start) against a real queue, because that is the path that had no
// guard; a panic that escapes ends the test binary.

const (
	panicTenant  = "drv-panic"
	panicMessage = "the node stopped because of a bug in KilasFlow"
	// panicMarker is what a panic's text may hold: item data, or a secret.
	panicMarker = "PANIC-TEXT-MARKER-5521"
)

// lockedBuffer is a log the pool writes while the test reads it.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (locked *lockedBuffer) Write(data []byte) (int, error) {
	locked.mu.Lock()
	defer locked.mu.Unlock()
	return locked.buffer.Write(data)
}

func (locked *lockedBuffer) String() string {
	locked.mu.Lock()
	defer locked.mu.Unlock()
	return locked.buffer.String()
}

type panicCredentials struct{}

func (panicCredentials) Resolve(context.Context, repository.TenantScope, string) (credentials.Record, map[string]string, error) {
	return credentials.Record{ID: "cred-1", Name: "Key", Type: "httpQueryAuth"}, map[string]string{"name": "api_key", "value": panicMarker}, nil
}

// panicPool is a started pool of one worker, so a place that is not given back
// stops everything after it.
type panicPool struct {
	composition
	db   *database.DB
	logs *lockedBuffer
	vars *panicVars
}

// onPanicPool runs a test on SQLite and, where there is one, PostgreSQL.
func onPanicPool(t *testing.T, steps map[string]engine.ExecutorFunc, test func(t *testing.T, setup *panicPool)) {
	start := func(t *testing.T, db *database.DB) {
		tenant := repository.TenantScope{ID: panicTenant}
		limitTenantRow(t, db, tenant.ID, `{"limits":{"maxConcurrentExecutions":1}}`)
		catalog, setup := testCatalog(t), &panicPool{db: db, logs: &lockedBuffer{}, vars: &panicVars{}}
		for typeID := range steps {
			if err := catalog.Register(stepType(typeID, typeID)); err != nil {
				t.Fatal(err)
			}
		}
		store := repository.NewExecutionStore(db.DB)
		service, err := engine.NewService(engine.ServiceDeps{
			Executions: store, Catalog: catalog, Runner: engine.NewRunner(withExecutors(t, steps)), WorkerID: "panic-worker",
			DefaultTimeout: 20 * time.Second, PollInterval: 20 * time.Millisecond, Credentials: panicCredentials{}, Variables: setup.vars,
			SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType, ErrorTriggerType: nodes.ErrorTriggerNodeType,
			Logger: slog.New(slog.NewTextHandler(setup.logs, nil)),
		})
		if err != nil {
			t.Fatal(err)
		}
		setup.composition = composition{executions: store, workflows: repository.NewWorkflowStore(db.DB), catalog: catalog, service: service, tenant: tenant}
		ctx, cancel := context.WithCancel(context.Background())
		if err := service.Start(ctx, 1); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cancel()
			drain, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			if err := service.Drain(drain); err != nil {
				t.Errorf("Drain() error = %v: a worker did not come back", err)
			}
		})
		test(t, setup)
	}
	t.Run("sqlite", func(t *testing.T) { start(t, newEngineSandbox(t, "panic.db").db) })
	t.Run("postgres", func(t *testing.T) {
		db, _ := multiprocessPostgres(t, repository.TenantScope{ID: panicTenant})
		start(t, db)
	})
}

// run queues a workflow and waits for its end.
func (setup *panicPool) run(t *testing.T, workflowID, input string) execution.Record {
	t.Helper()
	ctx := context.Background()
	queued, err := setup.executions.QueueManualLatest(ctx, setup.tenant, workflowID, setup.catalog, "", json.RawMessage(input))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	setup.service.Wake()
	return setup.ended(t, queued.ID)
}

func (setup *panicPool) ended(t *testing.T, executionID string) execution.Record {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		record, err := setup.executions.Get(context.Background(), setup.tenant, executionID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if record.FinishedAt != nil {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run is still %s after 15 s", record.Status)
		}
	}
}

// runsOf are the ended runs of one workflow.
func (setup *panicPool) runsOf(t *testing.T, workflowID string, want int) []execution.Record {
	t.Helper()
	var page repository.ExecutionPage
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var err error
		if page, err = setup.executions.List(context.Background(), setup.tenant, repository.ExecutionFilter{WorkflowID: workflowID}); err != nil {
			t.Fatal(err)
		}
		if len(page.Records) >= want || time.Now().After(deadline) {
			break
		}
	}
	if len(page.Records) != want {
		t.Fatalf("workflow %s ran %d times, want %d", workflowID, len(page.Records), want)
	}
	records := make([]execution.Record, 0, want)
	for _, found := range page.Records {
		records = append(records, setup.ended(t, found.ID))
	}
	return records
}

// nothingLeft checks that no run is held and that the next one gets its place.
func (setup *panicPool) nothingLeft(t *testing.T) {
	t.Helper()
	healthy := setup.activate(t, setup.tenant, steppedDocument("Healthy", nil, workflow.Node{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": map[string]any{"ok": "yes"}}}))
	if record := setup.run(t, healthy, `{}`); record.Status != execution.StatusSucceeded {
		t.Errorf("the next run is %s with %s, want it to succeed", record.Status, record.Error)
	}
	var held int64
	if err := setup.db.Raw(`SELECT COUNT(*) FROM executions WHERE tenant_id = ? AND (lease_owner <> '' OR lease_expires_at IS NOT NULL OR finished_at IS NULL)`,
		setup.tenant.ID).Scan(&held).Error; err != nil {
		t.Fatal(err)
	}
	if held != 0 {
		t.Errorf("%d runs still hold a lease or have not ended", held)
	}
	for deadline := time.Now().Add(5 * time.Second); setup.service.InFlight() != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("InFlight() = %d, want 0", setup.service.InFlight())
		}
	}
}

// steppedDocument is a manual workflow of steps that follow each other.
func steppedDocument(name string, settings map[string]any, steps ...workflow.Node) workflow.Document {
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: name, Settings: map[string]any{},
		Nodes: []workflow.Node{{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}}}
	for key, value := range settings {
		document.Settings[key] = value
	}
	for _, step := range steps {
		previous := document.Nodes[len(document.Nodes)-1].ID
		document.Nodes = append(document.Nodes, step)
		document.Connections = append(document.Connections, mainEdge("to-"+step.ID, previous, "main", step.ID))
	}
	return document
}

func panicStep(settings map[string]any) workflow.Node {
	return workflow.Node{ID: "boom", Name: "Boom", Type: "test.boom", TypeVersion: workflow.V(1), Settings: settings}
}

func rowsOf(record execution.Record, nodeID string) []execution.NodeRun {
	var rows []execution.NodeRun
	for _, run := range record.NodeRuns {
		if run.NodeID == nodeID {
			rows = append(rows, run)
		}
	}
	return rows
}

// A node that panics fails its own run: the row and the run say why in a few
// words, its error workflow runs once, nothing is retried, and the worker takes
// the next run. The panic's own words are in neither the record nor the log.
func TestAPanicInANodeFailsItsRunAndNotTheServer(t *testing.T) {
	var calls atomic.Int32
	var how atomic.Value
	onPanicPool(t, map[string]engine.ExecutorFunc{
		"test.boom": func(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			calls.Add(1)
			if _, err := request.Credentials.ResolveCredential(ctx, "cred-1"); err != nil {
				return nil, err
			}
			how.Load().(func())()
			return nil, nil
		},
	}, func(t *testing.T, setup *panicPool) {
		alert := setup.activate(t, setup.tenant, workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: "Alert", Settings: map[string]any{}, Connections: []workflow.Connection{},
			Nodes: []workflow.Node{{ID: "onError", Name: "Error Trigger", Type: nodes.ErrorTriggerNodeType, TypeVersion: workflow.V(1)}}})
		fragile := setup.activate(t, setup.tenant, steppedDocument("Fragile", map[string]any{"errorWorkflow": alert},
			panicStep(map[string]any{"retryOnFail": true, "maxTries": 3, "waitBetweenTries": 0})))
		for index, test := range []struct {
			name   string
			panics func()
			logged string
			row    bool
		}{
			{"a runtime error", func() { var none []int; _ = none[calls.Load()] }, "index out of range", true},
			{"a text with a secret in it", func() { panic("could not read " + panicMarker) }, "string", true},
			{"nil", func() { panic(nil) }, "PanicNilError", true}, //nolint:govet // On purpose.
			{"the goroutine's end", runtime.Goexit, "", false},
		} {
			t.Run(test.name, func(t *testing.T) {
				calls.Store(0)
				how.Store(test.panics)
				before := len(setup.logs.String())
				record := setup.run(t, fragile, `{}`)
				logs := setup.logs.String()[before:]
				if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), "stopped because of a bug in KilasFlow") {
					t.Errorf("the run is %s with %s", record.Status, record.Error)
				}
				if calls.Load() != 1 {
					t.Errorf("the node ran %d times, want 1: it may have sent something already", calls.Load())
				}
				if rows := rowsOf(record, "boom"); test.row && (len(rows) != 1 || rows[0].Status != execution.StatusFailed || !strings.Contains(string(rows[0].Error), panicMessage)) {
					t.Errorf("Boom's rows = %+v, want one that says why", rows)
				}
				if strings.Count(logs, "panic_test.go") == 0 && test.row || !strings.Contains(logs, test.logged) || !strings.Contains(logs, record.ID) {
					t.Errorf("the log does not say what panicked, where and in which run:\n%s", logs)
				}
				if whole := string(record.Error) + logs; strings.Contains(whole, panicMarker) {
					t.Errorf("the panic's text got out:\n%s", whole)
				}
				for _, alerted := range setup.runsOf(t, alert, index+1) {
					if alerted.Status != execution.StatusSucceeded {
						t.Errorf("the error workflow is %s with %s", alerted.Status, alerted.Error)
					}
				}
				setup.nothingLeft(t)
			})
		}
	})
}

// loopRound is a Loop over the items before it, with one step as its body.
func loopRound(name string, body workflow.Node) workflow.Document {
	document := steppedDocument(name, nil,
		workflow.Node{ID: "rows", Name: "Rows", Type: "test.rows", TypeVersion: workflow.V(1)},
		workflow.Node{ID: "loop", Name: "Loop", Type: nodes.LoopNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"batchSize": 1, "maxIterations": 10}})
	document.Nodes = append(document.Nodes, body)
	document.Connections = append(document.Connections, mainEdge("in", "loop", "loop", body.ID), mainEdge("back", body.ID, "main", "loop"))
	return document
}

func threeRows(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
	return workflow.NodeOutput{{{JSON: map[string]any{"id": 1}}, {JSON: map[string]any{"id": 2}}, {JSON: map[string]any{"id": 3}}}}, nil
}

// A node that goes on after an error goes on after a panic, item by item and
// round by round, and the items it could do are done.
func TestAPanicIsAnErrorANodeCanGoOnAfter(t *testing.T) {
	second := func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		if input["main"][0].JSON["id"] == float64(2) {
			panic("the second")
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
	onPanicPool(t, map[string]engine.ExecutorFunc{"test.rows": threeRows, "test.boom": second}, func(t *testing.T, setup *panicPool) {
		goOn := panicStep(map[string]any{"onError": "continueRegularOutput"})
		for name, document := range map[string]workflow.Document{
			"three items": steppedDocument("Items", nil, workflow.Node{ID: "rows", Name: "Rows", Type: "test.rows", TypeVersion: workflow.V(1)}, goOn),
			"a loop":      loopRound("Loop", goOn),
		} {
			record := setup.run(t, setup.activate(t, setup.tenant, document), `{}`)
			output := ""
			for _, row := range rowsOf(record, "boom") {
				output += string(row.Output)
			}
			if record.Status != execution.StatusSucceeded || strings.Count(output, panicMessage) != 1 || !strings.Contains(output, `"id":1`) || !strings.Contains(output, `"id":3`) {
				t.Errorf("%s: %s with %s, Boom put out %s", name, record.Status, record.Error, output)
			}
		}
		record := setup.run(t, setup.activate(t, setup.tenant, loopRound("Stops", panicStep(nil))), `{}`)
		if rows := rowsOf(record, "boom"); record.Status != execution.StatusFailed || len(rows) != 2 || rows[1].Status != execution.StatusFailed {
			t.Errorf("a loop that stops: %s, rows = %+v", record.Status, rows)
		}
		setup.nothingLeft(t)
	})
}

// A panic in a called workflow ends that run and the caller's, both with their
// rows, and calls it only once although the caller would try again.
func TestAPanicInASubWorkflowEndsBothRuns(t *testing.T) {
	onPanicPool(t, map[string]engine.ExecutorFunc{
		"test.boom": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			panic("below")
		},
	}, func(t *testing.T, setup *panicPool) {
		document := subworkflow("Child", "stamped")
		document.Nodes[1] = panicStep(nil)
		document.Connections[0].Target.NodeID = "boom"
		child := setup.activate(t, setup.tenant, document)
		calling := caller("Parent", child, nil)
		calling.Nodes[1].Settings = map[string]any{"retryOnFail": true, "maxTries": 3, "waitBetweenTries": 0}
		record := setup.run(t, setup.activate(t, setup.tenant, calling), `{}`)
		if rows := rowsOf(record, "call"); record.Status != execution.StatusFailed || len(rows) != 1 || !strings.Contains(string(record.Error), panicMessage) {
			t.Errorf("the caller is %s with %s, rows = %+v", record.Status, record.Error, rows)
		}
		called := setup.runsOf(t, child, 1)[0]
		if rows := rowsOf(called, "boom"); called.Status != execution.StatusFailed || len(rows) != 1 {
			t.Errorf("the called run is %s with %s, rows = %+v", called.Status, called.Error, rows)
		}
		setup.nothingLeft(t)
	})
}

// A panic in a tool an agent runs beside another is raised on a goroutine of
// its own. It ends the agent's node, and the log has the tool's own stack.
func TestAPanicInAnAgentsToolEndsItsNode(t *testing.T) {
	server := openaitest.New(t, slices.Repeat([]openaitest.Reply{openaitest.Calls(openaitest.Call{Name: "bad"}, openaitest.Call{Name: "good"})}, 2)...)
	onPanicPool(t, map[string]engine.ExecutorFunc{
		"test.boom": func(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			_, err := ai.NewLoopRuntime().Run(ctx, ai.AgentRequest{
				Model: ai.NewOpenAICompatible(http.DefaultClient, server.BaseURL(), "key"), ModelName: "test-model", Input: "Do it",
				Tools: []ai.Tool{panickingTool{"bad"}, panickingTool{"good"}}, Controls: ai.Controls{ToolConcurrency: 2}, Calls: ai.NewCallRecorder(nil),
			}, nil)
			return nil, err
		},
	}, func(t *testing.T, setup *panicPool) {
		record := setup.run(t, setup.activate(t, setup.tenant, steppedDocument("Agent", nil, panicStep(nil))), `{}`)
		logs := setup.logs.String()
		if rows := rowsOf(record, "boom"); len(rows) != 1 || !strings.Contains(string(rows[0].Error), panicMessage) || !strings.Contains(logs, "panickingTool.Invoke") || strings.Contains(logs, panicMarker) {
			t.Errorf("rows = %+v, log = %s", rows, logs)
		}
		setup.nothingLeft(t)
	})
}

type panickingTool struct{ name string }

func (tool panickingTool) Definition() ai.ToolDefinition { return ai.ToolDefinition{Name: tool.name} }

func (tool panickingTool) Invoke(context.Context, json.RawMessage) (string, error) {
	if tool.name == "bad" {
		panic("the tool read " + panicMarker)
	}
	return "ok", nil
}

// A node that panics in the middle of a transaction on a pooled connection
// gives the connection's place back, and the server is left no transaction.
func TestAPanicWithADatabaseConnectionInHandGivesItBack(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to panic with a pooled connection in hand")
	}
	server, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := server.User.Password()
	pool := sqlnode.NewPool(1, time.Minute)
	t.Cleanup(pool.Close)
	fields := map[string]string{"host": server.Hostname(), "port": server.Port(), "user": server.User.Username(), "password": password,
		"database": strings.TrimPrefix(server.Path, "/"), "sslMode": "disable"}
	guard := sqlnode.Guard{Pool: pool, Tenant: panicTenant, Policy: safehttp.Policy{AllowedPrivateEndpoints: []string{server.Host}}}
	onPanicPool(t, map[string]engine.ExecutorFunc{
		"test.boom": func(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			connection, err := sqlnode.Open(ctx, sqlnode.DriverPostgres, fields, guard)
			if err != nil {
				return nil, err
			}
			defer connection.Close()
			// The second statement's parameter panics as the driver asks for it.
			_, err = connection.ExecuteBatch(ctx, []sqlnode.Statement{{SQL: "SELECT 1 /* panic-batch */ WHERE $1::text IS NOT NULL", Parameters: []any{"x"}},
				{SQL: "SELECT 1 /* panic-batch */ WHERE $1::text IS NOT NULL", Parameters: []any{panickingValue{}}}}, sqlnode.Limits{})
			return nil, err
		},
	}, func(t *testing.T, setup *panicPool) {
		record := setup.run(t, setup.activate(t, setup.tenant, steppedDocument("Pooled", nil, panicStep(map[string]any{"onError": "continueRegularOutput"}))), `{}`)
		if rows := rowsOf(record, "boom"); len(rows) != 1 || !strings.Contains(string(rows[0].Error), panicMessage) {
			t.Fatalf("rows = %+v", rows)
		}
		began := time.Now()
		connection, err := sqlnode.Open(context.Background(), sqlnode.DriverPostgres, fields, guard)
		if err != nil {
			t.Fatalf("the next run gets no connection: %v", err)
		}
		if waited := time.Since(began); waited > 3*time.Second {
			t.Errorf("the next run waited %s for the connection's place", waited)
		}
		var left sqlnode.Result
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if left, err = connection.Query(context.Background(), "SELECT pid::text FROM pg_stat_activity WHERE state LIKE 'idle in transaction%' AND query LIKE '%panic-batch%' AND pid <> pg_backend_pid()", nil, sqlnode.Limits{}); err != nil {
				t.Fatal(err)
			}
			if len(left.Rows) == 0 {
				break
			}
		}
		if len(left.Rows) != 0 {
			t.Errorf("the server still holds the node's transaction: %v", left.Rows)
		}
		_ = connection.Close()
		setup.nothingLeft(t)
	})
}

type panickingValue struct{}

func (panickingValue) Value() (driver.Value, error) { panic("no value") }

// The same outside any node: what surrounds the graph, a resumed run's second
// half, and an output that cannot be written down. Each ends its run once.
func TestAPanicOutsideANodeEndsTheRunItIsIn(t *testing.T) {
	var calls atomic.Int32
	onPanicPool(t, map[string]engine.ExecutorFunc{
		"test.boom": func(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			if calls.Add(1); request.Execution.Mode == "subworkflow" || request.Vars["output"] != nil {
				return workflow.NodeOutput{{{JSON: map[string]any{"bad": panickingJSON{}}}}}, nil
			}
			panic("after the wait")
		},
	}, func(t *testing.T, setup *panicPool) {
		calls.Store(0)
		wait := workflow.Node{ID: "wait", Name: "Wait", Type: "kilasflow.wait", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"mode": "interval", "amount": 1, "unit": "seconds"}}
		resumed := setup.run(t, setup.activate(t, setup.tenant, steppedDocument("Resumed", nil, wait, panicStep(nil))), `{}`)
		if resumed.Status != execution.StatusFailed || len(rowsOf(resumed, "wait")) != 1 || len(rowsOf(resumed, "boom")) != 1 || calls.Load() != 1 {
			t.Errorf("a resumed run is %s with %s after %d calls, rows = %+v", resumed.Status, resumed.Error, calls.Load(), resumed.NodeRuns)
		}

		document := subworkflow("Child", "stamped")
		document.Nodes[1] = panicStep(nil)
		document.Connections[0].Target.NodeID = "boom"
		child := setup.activate(t, setup.tenant, document)
		record := setup.run(t, setup.activate(t, setup.tenant, caller("Parent", child, nil)), `{}`)
		called := setup.runsOf(t, child, 1)[0]
		if record.Status != execution.StatusFailed || called.Status != execution.StatusFailed || calls.Load() != 2 {
			t.Errorf("a child whose output panics is %s, its caller %s, after %d calls", called.Status, record.Status, calls.Load())
		}

		setup.vars.panics.Store(true)
		record = setup.run(t, setup.activate(t, setup.tenant, steppedDocument("Before", nil, panicStep(nil))), `{}`)
		if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), "the run stopped because of a bug") || calls.Load() != 2 {
			t.Errorf("a run that panics before its first node is %s with %s", record.Status, record.Error)
		}
		setup.vars.panics.Store(false)

		setup.vars.values.Store(map[string]any{"output": true})
		record = setup.run(t, setup.activate(t, setup.tenant, steppedDocument("Output", nil, panicStep(nil))), `{}`)
		if record.Status != execution.StatusFailed || calls.Load() != 3 {
			t.Errorf("a run whose output panics is %s with %s after %d calls", record.Status, record.Error, calls.Load())
		}
		setup.vars.values.Store(map[string]any{})
		for _, failed := range []execution.Record{called, record} {
			if !strings.Contains(string(failed.Error), "the run stopped because of a bug in KilasFlow") {
				t.Errorf("a run whose output panics says %s", failed.Error)
			}
		}
		if logs := setup.logs.String(); strings.Contains(logs, panicMarker) {
			t.Errorf("the panic's text is in the log:\n%s", logs)
		}
		setup.nothingLeft(t)
	})
}

type panickingJSON struct{}

func (panickingJSON) MarshalJSON() ([]byte, error) { panic("cannot write down " + panicMarker) }

// panicVars is a variable store that panics when told to.
type panicVars struct {
	panics atomic.Bool
	values atomic.Value
}

func (vars *panicVars) VariablesFor(context.Context, repository.TenantScope, bool) (map[string]any, error) {
	if vars.panics.Load() {
		panic("no variables, but " + panicMarker)
	}
	values, _ := vars.values.Load().(map[string]any)
	return values, nil
}

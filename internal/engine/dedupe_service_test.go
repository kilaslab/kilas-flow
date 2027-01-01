package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// dedupeComposition is a service on a database, with its deduplication history and
// steps of the test's own.
func dedupeComposition(t *testing.T, steps map[string]engine.ExecutorFunc, types ...node.Definition) (composition, *repository.GORMDedupeStore, *database.DB) {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "dedupe.db")}, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, logger); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := testCatalog(t, types...)
	executionStore := repository.NewExecutionStore(db.DB)
	dedupe := repository.NewDedupeStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executionStore, Catalog: catalog, Dedupe: dedupe,
		Runner: engine.NewRunner(withExecutors(t, steps)), WorkerID: "test-worker",
		DefaultTimeout: 30 * time.Second, Logger: logger,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return composition{
		executions: executionStore, workflows: repository.NewWorkflowStore(db.DB),
		catalog: catalog, service: service, tenant: repository.TenantScope{ID: "tenant-a"},
	}, dedupe, db
}

// A Remove Duplicates node set to drop what earlier executions let through
// does so across real runs of a stored workflow: the history is the
// database's, scheduled and manual runs share it, and deleting the workflow
// forgets it.
func TestRemoveDuplicatesRemembersAcrossExecutions(t *testing.T) {
	ctx := context.Background()
	setup, dedupe, db := dedupeComposition(t, nil)
	catalog, executionStore, service := setup.catalog, setup.executions, setup.service
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Only new orders",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			codeStep("split", "Split", "return $input.first().json.ids.map(id => ({ json: { id } }))"),
			{ID: "dedupe", Name: "Only new", Type: nodes.RemoveDuplicatesNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{
					"operation":   "removeItemsSeenInPreviousExecutions",
					"dedupeValue": map[string]any{"mode": "expression", "value": "{{ $json.id }}"},
				}},
		},
		Settings: map[string]any{},
	}
	for index, target := range []string{"split", "dedupe"} {
		source := document.Nodes[index].ID
		document.Connections = append(document.Connections, workflow.Connection{
			ID: source + "-" + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"},
			Target: workflow.Endpoint{NodeID: target, Port: "main"},
		})
	}
	workflowID := setup.activate(t, setup.tenant, document)
	stored, err := setup.workflows.Get(ctx, setup.tenant, workflowID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	run := func(trigger execution.Trigger, ids string) string {
		t.Helper()
		input := json.RawMessage(`{"ids":` + ids + `}`)
		var queued execution.Record
		if trigger == execution.TriggerManual {
			queued, err = executionStore.QueueManualLatest(ctx, setup.tenant, workflowID, catalog, "", input)
		} else {
			queued, err = executionStore.QueueTriggered(ctx, setup.tenant, workflowID, stored.ActiveVersion.ID, trigger, "", input)
		}
		if err != nil {
			t.Fatalf("queue: %v", err)
		}
		if worked, err := service.RunOnce(ctx); err != nil || !worked {
			t.Fatalf("RunOnce() = (%v, %v)", worked, err)
		}
		record, err := executionStore.Get(ctx, setup.tenant, queued.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if record.Status != execution.StatusSucceeded {
			t.Fatalf("run ended %s: %s", record.Status, record.Error)
		}
		var output map[string][][]workflow.Item
		if err := json.Unmarshal(record.Output, &output); err != nil {
			t.Fatalf("output %s: %v", record.Output, err)
		}
		kept := []any{}
		for _, ports := range output {
			for _, item := range ports[0] {
				kept = append(kept, item.JSON["id"])
			}
		}
		return fmt.Sprint(kept)
	}

	if got := run(execution.TriggerSchedule, `[1,2,3]`); got != "[1 2 3]" {
		t.Fatalf("first run kept %s", got)
	}
	if got := run(execution.TriggerSchedule, `[2,3,4]`); got != "[4]" {
		t.Fatalf("second run kept %s, want only 4", got)
	}
	if got := run(execution.TriggerManual, `[4,5]`); got != "[5]" {
		t.Fatalf("a manual run kept %s, want only 5", got)
	}
	if err := setup.workflows.Delete(ctx, setup.tenant, workflowID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if claimed, err := dedupe.ClaimDedupeKeys(ctx, setup.tenant, workflowID, "node:dedupe", []string{"probe"}, 10, repository.DedupeClaimant{}); err != nil || len(claimed) != 1 {
		t.Fatalf("probe claim = %v, %v", claimed, err)
	}
	var rows int64
	if err := db.DB.Table("dedupe_keys").Where("workflow_id = ?", workflowID).Count(&rows).Error; err != nil || rows != 1 {
		t.Fatalf("rows after the workflow was deleted = %d, %v; want only the probe", rows, err)
	}
}

// What a run let through before it failed has not been dealt with. A retry of that run
// lets it through again; it ended well without an item, and no later run had them
// either. The test above has only runs that succeed.
func TestARetryLetsThroughWhatTheFailedRunDid(t *testing.T) {
	ctx := context.Background()
	down, sent := true, []any{}
	setup, _, _ := dedupeComposition(t, map[string]engine.ExecutorFunc{
		"test.send": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			if down {
				return nil, errors.New("the service is down")
			}
			for _, item := range input["main"] {
				sent = append(sent, item.JSON["id"])
			}
			return workflow.NodeOutput{input["main"]}, nil
		},
	}, stepType("test.send", "Send"))
	for _, test := range []struct {
		name       string
		parameters map[string]any
	}{
		{"by value", map[string]any{"dedupeValue": "{{ $json.id }}"}},
		{"above the highest", map[string]any{"logic": "removeItemsUpToStoredIncrementalKey", "incrementalDedupeValue": "{{ $json.id }}"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.parameters["operation"] = "removeItemsSeenInPreviousExecutions"
			workflowID := setup.activate(t, setup.tenant, workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion, Name: "Sends " + test.name, Settings: map[string]any{},
				Nodes: []workflow.Node{
					{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
					codeStep("split", "Split", "return $input.first().json.ids.map(id => ({ json: { id } }))"),
					{ID: "dedupe", Name: "Only new", Type: nodes.RemoveDuplicatesNodeType, TypeVersion: workflow.V(1), Parameters: test.parameters},
					{ID: "send", Name: "Send", Type: "test.send", TypeVersion: workflow.V(1)},
				},
				Connections: []workflow.Connection{mainEdge("c1", "start", "main", "split"), mainEdge("c2", "split", "main", "dedupe"), mainEdge("c3", "dedupe", "main", "send")},
			})
			retry := func(of execution.Record) execution.Record {
				t.Helper()
				queued, err := setup.executions.QueueRetry(ctx, setup.tenant, of, repository.RetryOptions{}, setup.catalog)
				if err != nil {
					t.Fatalf("QueueRetry() error = %v", err)
				}
				if worked, err := setup.service.RunOnce(ctx); err != nil || !worked {
					t.Fatalf("RunOnce() = (%v, %v)", worked, err)
				}
				record, err := setup.executions.Get(ctx, setup.tenant, queued.ID)
				if err != nil {
					t.Fatalf("Get() error = %v", err)
				}
				return record
			}
			down, sent = false, nil
			setup.runManual(t, workflowID, `{"ids":[1,2]}`)
			down, sent = true, nil
			failed := setup.runManual(t, workflowID, `{"ids":[2,3,3,4]}`)
			if failed.Status != execution.StatusFailed {
				t.Fatalf("the run ended %s", failed.Status)
			}
			first := failed
			if again := retry(failed); again.Status != execution.StatusFailed {
				t.Fatalf("a retry while the service is down ended %s", again.Status)
			} else {
				failed = again
			}
			// The run that failed first is retried once more, not its failed retry.
			if again := retry(first); again.Status != execution.StatusFailed {
				t.Fatalf("another retry while the service is down ended %s", again.Status)
			}
			down = false
			done := retry(first)
			if got, want := fmt.Sprint(sent), map[string]string{"by value": "[3 4]", "above the highest": "[3 3 4]"}[test.name]; got != want || done.Status != execution.StatusSucceeded {
				t.Errorf("the retry ended %s and sent %s, want %s", done.Status, got, want)
			}
			// A run that did its work does not have it done twice.
			sent = nil
			if retry(done); len(sent) != 0 {
				t.Errorf("a retry of the run that succeeded sent %v", sent)
			}
			if retry(failed); len(sent) != 0 {
				t.Errorf("a second retry of the run that failed sent %v, which the first one had", sent)
			}
		})
	}
}

// A server that dies in the middle of a run has let items through that nothing was done
// with. The run starts again on another server and gets them back, and only them.
func TestARunThatStartsAgainGetsItsOwnItemsBack(t *testing.T) {
	type server func(context.Context) (bool, error)
	var other server
	var db *database.DB
	var sent []string
	dies := 0
	steps := map[string]engine.ExecutorFunc{
		"test.send": func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			if dies--; dies >= 0 {
				// As good as dead: its lease is over, and another server takes the run.
				if err := db.DB.Exec("UPDATE executions SET lease_expires_at = ? WHERE status = 'running'", time.Now().UTC().Add(-time.Hour)).Error; err != nil {
					return nil, err
				}
				for worked := true; worked; {
					var err error
					if worked, err = other(context.WithoutCancel(ctx)); err != nil {
						return nil, err
					}
				}
				return nil, errors.New("gone")
			}
			for _, item := range input["main"] {
				sent = append(sent, fmt.Sprint(item.JSON["id"]))
			}
			return workflow.NodeOutput{input["main"]}, nil
		},
		"test.pause": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, &engine.SuspendError{Mode: engine.WaitModeInterval, ExpiresAt: time.Now().Add(time.Millisecond)}
		},
	}
	setup, dedupe, database := dedupeComposition(t, steps, stepType("test.send", "Send"), stepType("test.pause", "Pause"))
	db = database
	second, err := engine.NewService(engine.ServiceDeps{
		Executions: setup.executions, Catalog: setup.catalog, Dedupe: dedupe,
		Runner: engine.NewRunner(withExecutors(t, steps)), WorkerID: "other-worker",
		DefaultTimeout: 30 * time.Second, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	other = second.RunOnce

	for _, logic := range []struct {
		name       string
		parameters map[string]any
	}{
		{"by value", map[string]any{"dedupeValue": "{{ $json.id }}"}},
		{"above the highest", map[string]any{"logic": "removeItemsUpToStoredIncrementalKey", "incrementalDedupeValue": "{{ $json.id }}"}},
	} {
		logic.parameters["operation"] = "removeItemsSeenInPreviousExecutions"
		logic.parameters["scope"] = "workflow"
		chain := func(name, trigger string, steps ...workflow.Node) workflow.Document {
			document := workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion, Name: name + " " + logic.name, Settings: map[string]any{},
				Nodes: append([]workflow.Node{{ID: "start", Name: "Start", Type: trigger, TypeVersion: workflow.V(1)}}, steps...),
			}
			for index := range steps {
				document.Connections = append(document.Connections, mainEdge(fmt.Sprint("c", index), document.Nodes[index].ID, "main", document.Nodes[index+1].ID))
			}
			return document
		}
		step := func(id, kind string, parameters map[string]any) workflow.Node {
			return workflow.Node{ID: id, Name: id, Type: kind, TypeVersion: workflow.V(1), Parameters: parameters}
		}
		split := func(id, field string) workflow.Node {
			return codeStep(id, id, "return $('Start').first().json."+field+".map(id => ({ json: { id } }))")
		}
		fresh := func(id string) workflow.Node { return step(id, nodes.RemoveDuplicatesNodeType, logic.parameters) }
		send := step("send", "test.send", nil)

		check := func(name string, workflowID string, deaths int, input, want string) {
			t.Helper()
			sent, dies = nil, deaths
			queued, err := setup.executions.QueueManualLatest(t.Context(), setup.tenant, workflowID, setup.catalog, "", json.RawMessage(input))
			if err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}
			for turn := 0; ; turn++ {
				// The server that is as good as dead finds the run another's.
				if _, err := setup.service.RunOnce(t.Context()); err != nil && !errors.Is(err, repository.ErrNotFound) {
					t.Fatalf("RunOnce() error = %v", err)
				}
				record, err := setup.executions.Get(t.Context(), setup.tenant, queued.ID)
				if err != nil {
					t.Fatalf("Get() error = %v", err)
				}
				if record.Status == execution.StatusSucceeded {
					break
				}
				// A wait that is over by the time it is stored puts the run back in the queue.
				if record.Status != execution.StatusWaiting && record.Status != execution.StatusQueued || turn > 5 {
					t.Fatalf("%s, %s: the run is %s: %s", name, logic.name, record.Status, record.Error)
				}
				time.Sleep(5 * time.Millisecond)
				if _, err := setup.service.SweepWaits(t.Context()); err != nil {
					t.Fatalf("SweepWaits() error = %v", err)
				}
			}
			if got := fmt.Sprint(sent); got != want {
				t.Errorf("%s, %s: sent %s, want %s", name, logic.name, got, want)
			}
		}

		plain := setup.activate(t, setup.tenant, chain("Sends", "kilasflow.manual", split("split", "ids"), fresh("fresh"), send))
		check("before", plain, 0, `{"ids":[1,2]}`, "[1 2]")
		check("from the start, twice", plain, 2, `{"ids":[2,3,4]}`, "[3 4]")
		check("after", plain, 0, `{"ids":[3,4,5]}`, "[5]")

		// What was let through before the wait is done with.
		waits := setup.activate(t, setup.tenant, chain("Waits", "kilasflow.manual", split("split", "ids"), fresh("fresh"), step("pause", "test.pause", nil), split("more", "more"), fresh("again"), send))
		check("after a wait", waits, 2, `{"ids":[1,2],"more":[2,3]}`, "[3]")

		// The step and its history are in a workflow that the run calls, which begins
		// as a run of its own each time.
		called := setup.activate(t, setup.tenant, chain("Called", nodes.ExecuteWorkflowTriggerType, fresh("fresh"), send))
		calls := setup.activate(t, setup.tenant, chain("Calls", "kilasflow.manual", split("split", "ids"), step("call", nodes.ExecuteWorkflowNodeType, map[string]any{"workflowId": called})))
		check("in a workflow it calls", calls, 1, `{"ids":[1,2]}`, "[1 2]")
		check("after that", calls, 0, `{"ids":[2,3]}`, "[3]")
	}
}

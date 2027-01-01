package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A run whose time is over says what its limit was and where to raise it. It said
// "context deadline exceeded".
func TestARunThatTakesTooLongNamesItsLimit(t *testing.T) {
	waits := func(answer error) engine.ExecutorFunc {
		return func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			<-ctx.Done()
			if answer != nil {
				return nil, answer
			}
			return nil, ctx.Err()
		}
	}
	steps := map[string]engine.ExecutorFunc{
		"test.waits":  waits(nil),
		"test.silent": waits(errors.New("the connection was lost")),
		"test.late": func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			<-ctx.Done()
			return workflow.NodeOutput{input["main"]}, nil
		},
		"test.fails": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, errors.New("busy")
		},
	}
	setup := newCompositionWith(t, steps)
	service := func(standard, most time.Duration) {
		t.Helper()
		var err error
		setup.service, err = engine.NewService(engine.ServiceDeps{
			Executions: setup.executions, Catalog: setup.catalog, Runner: engine.NewRunner(withExecutors(t, steps)), WorkerID: "limited",
			DefaultTimeout: standard, MaxTimeout: most, SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	document := func(name, step string, limit any, settings map[string]any) workflow.Document {
		made := caller(name, "", nil)
		made.Nodes[1] = workflow.Node{ID: "call", Name: "Slow", Type: step, TypeVersion: workflow.V(1), Settings: settings}
		// One after it, for a node that ends well although the time is over.
		made.Nodes = append(made.Nodes, workflow.Node{ID: "next", Name: "Next", Type: "test.waits", TypeVersion: workflow.V(1)})
		made.Connections = append(made.Connections, workflow.Connection{ID: "c2", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "call", Port: "main"}, Target: workflow.Endpoint{NodeID: "next", Port: "main"}})
		if limit != nil {
			made.Settings[engine.ExecutionTimeoutSetting] = limit
		}
		return made
	}
	retries := map[string]any{"retryOnFail": true, "maxTries": 2, "waitBetweenTries": 5000}
	for _, test := range []struct {
		name, step     string
		limit          any
		settings       map[string]any
		standard, most time.Duration
		code, want     string
	}{
		{"the workflow's own", "test.waits", 0.05, nil, time.Minute, time.Hour, "execution.timeout",
			`execute node "Slow": The run took longer than its limit of 0.05 seconds. Raise Execution timeout in Workflow settings.`},
		{"the server's for all", "test.waits", nil, nil, 50 * time.Millisecond, time.Hour, "execution.timeout",
			`execute node "Slow": The run took longer than its limit of 0.05 seconds. Raise Execution timeout in Workflow settings.`},
		{"no more allowed", "test.waits", 600, nil, 20 * time.Millisecond, 50 * time.Millisecond, "execution.timeout",
			`execute node "Slow": The run took longer than 0.05 seconds, the most that this server allows. Whoever runs the server can raise execution.max_timeout.`},
		{"between two nodes", "test.late", 0.05, nil, time.Minute, time.Hour, "execution.timeout",
			`The run took longer than its limit of 0.05 seconds. Raise Execution timeout in Workflow settings.`},
		{"a node with words of its own", "test.silent", 0.05, nil, time.Minute, time.Hour, "execution.timeout",
			`execute node "Slow": The run took longer than its limit of 0.05 seconds. Raise Execution timeout in Workflow settings. The node ended with: the connection was lost`},
		{"before the second try", "test.fails", 0.05, retries, time.Minute, time.Hour, "execution.timeout",
			`execute node "Slow": The run took longer than its limit of 0.05 seconds. Raise Execution timeout in Workflow settings.`},
		{"a node with a timeout as long", "test.waits", 0.05, map[string]any{"timeoutSeconds": 30}, time.Minute, time.Hour, "execution.timeout",
			`execute node "Slow": The run took longer than its limit of 0.05 seconds. Raise Execution timeout in Workflow settings.`},
		{"the node's own", "test.waits", nil, map[string]any{"timeoutSeconds": 0.05}, time.Minute, time.Hour, "execution.failed",
			`execute node "Slow": The node took longer than its Timeout of 0.05 seconds. Raise Timeout in the node's Settings.`},
	} {
		t.Run(test.name, func(t *testing.T) {
			service(test.standard, test.most)
			record := setup.runManual(t, setup.activate(t, setup.tenant, document(test.name, test.step, test.limit, test.settings)), `{}`)
			checkError(t, record, test.code, test.want)
		})
	}

	// A workflow that is called ends at its own limit or at its caller's, and says which.
	child := func(name string, limit any) string {
		made := subworkflow(name, "")
		made.Nodes[1] = workflow.Node{ID: "set", Name: "Slow", Type: "test.waits", TypeVersion: workflow.V(1)}
		if limit != nil {
			made.Settings[engine.ExecutionTimeoutSetting] = limit
		}
		return setup.activate(t, setup.tenant, made)
	}
	for _, test := range []struct {
		name                          string
		limit, callers                any
		childCode, childWant          string
		callerCode, callerWant, never string
	}{
		{"its own", 0.05, 60, "execution.timeout", `execute node "Slow": The run took longer than its limit of 0.05 seconds. Raise Execution timeout in Workflow settings.`,
			"execution.failed", `" failed: execute node "Slow": The run took longer than its limit of 0.05 seconds.`, ""},
		{"its caller's", nil, 0.05, "execution.timeout", `execute node "Slow": The workflow that called this one took longer than its limit of 0.05 seconds. Raise Execution timeout in the Workflow settings of that one.`,
			"execution.timeout", `execute node "Call": The run took longer than its limit of 0.05 seconds. Raise Execution timeout in Workflow settings.`, "called"},
		{"its caller's before its own", 60, 0.05, "execution.timeout", `The workflow that called this one took longer than its limit of 0.05 seconds.`,
			"execution.timeout", `execute node "Call": The run took longer than its limit of 0.05 seconds.`, "called"},
	} {
		t.Run("a sub-workflow at "+test.name, func(t *testing.T) {
			service(time.Minute, time.Hour)
			called := child("Called at "+test.name, test.limit)
			parent := caller("Calls "+test.name, called, nil)
			parent.Settings[engine.ExecutionTimeoutSetting] = test.callers
			record := setup.runManual(t, setup.activate(t, setup.tenant, parent), `{}`)
			checkError(t, record, test.callerCode, test.callerWant)
			if test.never != "" && strings.Contains(string(record.Error), test.never) {
				t.Errorf("the caller's error = %s", record.Error)
			}
			page, err := setup.executions.List(t.Context(), setup.tenant, repository.ExecutionFilter{WorkflowID: called})
			if err != nil || len(page.Records) != 1 {
				t.Fatalf("runs of the called workflow = %v, %v", page.Records, err)
			}
			checkError(t, page.Records[0], test.childCode, test.childWant)
		})
	}
}

func checkError(t *testing.T, record execution.Record, code, want string) {
	t.Helper()
	var failure struct{ Code, Message string }
	if err := json.Unmarshal(record.Error, &failure); err != nil {
		t.Fatal(err)
	}
	if record.Status != execution.StatusFailed || failure.Code != code || !strings.Contains(failure.Message, want) {
		t.Errorf("the run is %s with\n%s: %s\nwant\n%s: %s", record.Status, failure.Code, failure.Message, code, want)
	}
	if strings.Contains(failure.Message, "deadline") {
		t.Errorf("the message says %q", failure.Message)
	}
}

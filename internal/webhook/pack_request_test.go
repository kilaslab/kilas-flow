package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const hostPackManifest = `{
	"type": "pack.host", "version": 1, "displayName": "Host", "category": "Apps",
	"requestDefaults": {"baseURL": "%BASE%"},
	"resources": [{"name": "conversation", "operations": [{"name": "read", "method": "GET", "url": "/conversation"}]}],
	"parameters": []
}`

// A host reads the run that calls it, by the id in the request's header, to
// learn what started it. A run is kept in memory for as long as it only
// computes, so this has to hold from its very first request: the run is in the
// history, running, with what it started on, whatever started it, also for a
// request that only reads and for a workflow that keeps no run data.
func TestAHostCanReadTheRunThatCallsItWhileItWaits(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		type seen struct {
			record execution.Record
			err    error
		}
		calls := make(chan seen, 4)
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			record, err := h.runtime.Get(r.Context(), h.tenant, r.Header.Get(engine.HeaderExecutionID))
			calls <- seen{record, err}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}))
		t.Cleanup(host.Close)
		installPack(t, h, strings.Replace(hostPackManifest, "%BASE%", host.URL, 1))

		read := workflow.Node{ID: "read", Name: "Read", Type: "pack.host", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"resource": "conversation", "operation": "read"}}
		startedBy := func(trigger workflow.Node, settings map[string]any, then ...workflow.Node) workflow.StoredWorkflow {
			document := webhookDocument(t.Name()+trigger.Type, nil, then...)
			trigger.ID, trigger.Name, trigger.TypeVersion = "trigger", "Start", workflow.V(1)
			document.Nodes[0], document.Settings = trigger, settings
			return h.activate(t, document)
		}
		hook := func(path, mode string) workflow.Node {
			return workflow.Node{Type: nodes.WebhookNodeType, Parameters: map[string]any{"httpMethod": "POST", "path": path, "responseMode": mode}}
		}
		payload := json.RawMessage(`{"context":{"conversation":"c-1"},"long":"` + strings.Repeat("x", 300_000) + `"}`)

		for kept, settings := range map[string]map[string]any{"kept": {}, "not kept": {
			"saveDataSuccessExecution": "none", "saveDataErrorExecution": "none", "saveExecutionProgress": false,
		}} {
			path := strings.ReplaceAll(kept, " ", "-")
			called := startedBy(workflow.Node{Type: nodes.ExecuteWorkflowTriggerType}, settings, read)
			calling := func(mode string) workflow.Node {
				return workflow.Node{ID: "call", Name: "Call", Type: nodes.ExecuteWorkflowNodeType, TypeVersion: workflow.V(1),
					Parameters: map[string]any{"workflowId": map[string]any{"__rl": true, "mode": "id", "value": called.ID}, "mode": mode}}
			}
			deliver := func(active workflow.StoredWorkflow) {
				if response := h.deliver(t, active); response.Code != http.StatusOK {
					t.Errorf("the webhook answered %d %s", response.Code, response.Body)
				}
			}
			for name, test := range map[string]struct {
				start   func() error
				trigger execution.Trigger
				input   string
			}{
				"a webhook": {func() error {
					deliver(startedBy(hook(path+"-a", nodes.ResponseModeImmediate), settings, read))
					return nil
				}, execution.TriggerWebhook, `"executionMode"`},
				"a webhook that waits": {func() error {
					deliver(startedBy(hook(path+"-b", nodes.ResponseModeLastNode), settings, read))
					return nil
				}, execution.TriggerWebhook, `"executionMode"`},
				"a sub-workflow": {func() error {
					deliver(startedBy(hook(path+"-c", nodes.ResponseModeLastNode), settings, calling("each")))
					return nil
				}, execution.TriggerSubworkflow, `"executionMode"`},
				"a background workflow": {func() error {
					deliver(startedBy(hook(path+"-d", nodes.ResponseModeImmediate), settings, calling("background")))
					return nil
				}, execution.TriggerSubworkflow, `"executionMode"`},
				"a tool, on a long input": {func() error {
					active := startedBy(workflow.Node{Type: nodes.ToolTriggerNodeType, Parameters: map[string]any{"name": "read_" + strings.ReplaceAll(path, "-", "_"), "description": "Reads"}}, settings, read)
					_, err := h.runtime.QueueTool(context.Background(), h.tenant, active.ID, active.ActiveVersion.ID, "trigger", payload)
					return err
				}, execution.TriggerTool, `"conversation":"c-1"`},
			} {
				t.Run(name+", run data "+kept, func(t *testing.T) {
					if err := test.start(); err != nil {
						t.Fatal(err)
					}
					call := <-calls
					if call.err != nil {
						t.Fatalf("the run could not be read during its request: %v", call.err)
					}
					if call.record.Status != execution.StatusRunning || call.record.Trigger != test.trigger || !strings.Contains(string(call.record.Input), test.input) {
						t.Errorf("read a %s run by %q on %.80s, want it running by %q with its input", call.record.Status, call.record.Trigger, call.record.Input, test.trigger)
					}
					if caller := call.record.ParentExecutionID + call.record.ActorID; test.trigger == execution.TriggerSubworkflow && caller == "" {
						t.Error("the run does not say which one started it")
					}
				})
			}
		}
	})
}

func installPack(t *testing.T, h harness, manifest string) {
	t.Helper()
	pack, err := nodepack.Decode([]byte(manifest))
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	routes := routing.NewRegistry()
	if err := nodes.RegisterRoutingExecutor(h.executors, policy, routes, h.registry); err != nil {
		t.Fatalf("RegisterRoutingExecutor() error = %v", err)
	}
	if err := nodepack.Register(h.registry, routes, h.executors, nil, pack); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
}

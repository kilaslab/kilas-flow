package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// sortingWith is a workflow that starts from a trigger of the given type and
// sorts with a script.
func sortingWith(name, triggerType string, parameters map[string]any) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: name,
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: triggerType, TypeVersion: workflow.V(1), Parameters: parameters},
			{ID: "sort", Name: "Sort", Type: nodes.SortNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"type": "code", "code": "return a.json.n - b.json.n;"}},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "start", Port: "main"},
			Target: workflow.Endpoint{NodeID: "sort", Port: "main"},
		}},
		Settings: map[string]any{},
	}
}

// A workflow that was active before its tenant lost the Code node runs none of
// its script afterwards, whatever starts it.
func TestAScriptWithheldAfterActivationRunsFromNoStart(t *testing.T) {
	setup := newComposition(t)
	lists := &mutableLists{byTenant: map[string]node.TenantAvailability{}}
	setup.catalog.SetTenantAvailabilitySource(lists)
	ctx := context.Background()

	child := setup.activate(t, setup.tenant, sortingWith("Child", nodes.ExecuteWorkflowTriggerType, nil))
	parent := setup.activate(t, setup.tenant, caller("Parent", child, nil))
	manual := setup.activate(t, setup.tenant, sortingWith("Manual", "kilasflow.manual", nil))
	hook := setup.activate(t, setup.tenant, sortingWith("Hook", nodes.WebhookNodeType, map[string]any{"path": "sorted", "httpMethod": "POST"}))
	hookVersion, err := setup.workflows.Get(ctx, setup.tenant, hook)
	if err != nil {
		t.Fatalf("Get(hook) error = %v", err)
	}
	starts := map[string]func() execution.Record{
		"manual":       func() execution.Record { return setup.runManual(t, manual, `{"n":1}`) },
		"sub-workflow": func() execution.Record { return setup.runManual(t, parent, `{"n":1}`) },
		"webhook": func() execution.Record {
			queued, err := setup.executions.QueueTriggered(ctx, setup.tenant, hook, hookVersion.ActiveVersion.ID, execution.TriggerWebhook, "start", json.RawMessage(`{"body":{"n":1}}`))
			if err != nil {
				t.Fatalf("QueueTriggered() error = %v", err)
			}
			return runOnce(t, setup, setup.tenant, queued.ID)
		},
	}
	for name, start := range starts {
		if record := start(); record.Status != execution.StatusSucceeded {
			t.Fatalf("%s before the rule: %s %s", name, record.Status, record.Error)
		}
	}

	lists.set(setup.tenant.ID, node.TenantAvailability{Deny: []string{nodes.JSCodeNodeType}})
	for name, start := range starts {
		record := start()
		if record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), "JavaScript is not available to this workspace") {
			t.Errorf("%s after the rule: %s %s, want it refused", name, record.Status, record.Error)
		}
	}
	view := workflow.CatalogFor(setup.catalog, setup.tenant.ID)
	if _, err := setup.workflows.Activate(ctx, setup.tenant, manual, view); issueCode(t, err, "sort") != workflow.ErrorNodeNotAvailable {
		t.Errorf("Activate() error = %v, want node.not_available", err)
	}
}

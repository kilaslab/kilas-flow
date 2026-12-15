package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// preBlankCatalog is the catalogue as a server before blank required fields
// counted as missing saw it: a required parameter was missing only when
// absent or null. Activating through it stands in for a workflow activated
// before the upgrade.
type preBlankCatalog struct{ *node.Registry }

func (catalog preBlankCatalog) Lookup(nodeType string, version workflow.TypeVersion) (workflow.NodeDefinition, bool) {
	definition, found := catalog.Registry.Lookup(nodeType, version)
	definition.ParameterMissing = nil
	return definition, found
}

// blankOnAnUntakenBranch is Manual -> IF; the IF's true branch, which this
// input never takes, holds an RSS reader whose required URL is blank.
func blankOnAnUntakenBranch(id string) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            id, Name: "A blank field on a branch that never runs",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"conditions": []any{map[string]any{"field": "never", "operator": "equals", "value": "yes"}}}},
			{ID: "feed", Name: "Feed", Type: "kilasflow.rssFeedRead", TypeVersion: workflow.V(1), Parameters: map[string]any{"url": ""}},
			{ID: "done", Name: "Done", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"done": "yes"}}},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "manual", "main", "if"),
			mainEdge("c2", "if", "true", "feed"),
			mainEdge("c3", "if", "false", "done"),
		},
		Settings: map[string]any{},
	}
}

// An active workflow whose version was let in before blank required fields
// counted as missing keeps running after the upgrade: its production runs,
// and their retries, recompile it under the rule that let it in. Only a gate
// a person is at (activation, a manual run) applies the stricter rule.
func TestAWorkflowActivatedBeforeBlanksCountedKeepsRunning(t *testing.T) {
	ctx := context.Background()
	workflows, executions, catalog, service := pinnedRunService(t)
	tenant := repository.TenantScope{ID: "tenant-a"}

	stored, err := workflows.SaveDraft(ctx, tenant, blankOnAnUntakenBranch("wf_admitted"))
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}

	// Today's gate refuses it, naming the field.
	var refused *workflow.ValidationErrors
	if _, err := workflows.Activate(ctx, tenant, stored.ID, catalog); !errors.As(err, &refused) || refused.Issues[0].Path != "/nodes/2/parameters/url" {
		t.Fatalf("Activate() error = %v, want the blank url refused", err)
	}
	if _, err := executions.QueueManualLatest(ctx, tenant, stored.ID, catalog, "", nil); !errors.As(err, &refused) {
		t.Fatalf("QueueManualLatest() error = %v, want the blank url refused", err)
	}

	// Activated as the server before the upgrade would have.
	if _, err := workflows.Activate(ctx, tenant, stored.ID, preBlankCatalog{catalog}); err != nil {
		t.Fatalf("Activate() under the earlier rule error = %v", err)
	}

	production, err := executions.QueueTriggered(ctx, tenant, stored.ID, stored.LatestVersion.ID, execution.TriggerWebhook, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueTriggered() error = %v", err)
	}
	if statuses, first := ranAs(t, service, executions, tenant, production.ID); first["done"]["done"] != "yes" || statuses["feed"] == execution.StatusSucceeded {
		t.Errorf("webhook run: statuses %v, outputs %v; want Done to run and Feed to stay on its untaken branch", statuses, first)
	}

	original, err := executions.Get(ctx, tenant, production.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	retried, err := executions.QueueRetry(ctx, tenant, original, repository.RetryOptions{}, catalog)
	if err != nil {
		t.Fatalf("QueueRetry() of the webhook run error = %v, want it queued", err)
	}
	if _, first := ranAs(t, service, executions, tenant, retried.ID); first["done"]["done"] != "yes" {
		t.Errorf("retry of the webhook run: Done gave %v, want it to run", first["done"])
	}
}

package nodes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// These run real nodes through the runner, because what is under test is the
// text a person reads when an expression fails in a run: which node, which
// field by its label, and which of two different mistakes it was.

func readsNodeDocument(readerTemplate string) workflow.Document {
	main := func(id, from, port, to string) workflow.Connection {
		return workflow.Connection{
			ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: from, Port: port},
			Target: workflow.Endpoint{NodeID: to, Port: "main"},
		}
	}
	set := func(id, name string, value any) workflow.Node {
		return workflow.Node{
			ID: id, Name: name, Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"mode": "manual", "assignments": map[string]any{"assignments": []any{
				map[string]any{"id": "ok", "name": "ok", "type": "string", "value": "fine"},
				map[string]any{"id": "x", "name": "x", "type": "string", "value": value},
			}}},
		}
	}
	return workflow.Document{
		ID: "wf-expr", SchemaVersion: workflow.CurrentSchemaVersion, Name: "Expression errors",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			// Every item fails the condition, so "Yes" never runs.
			{ID: "gate", Name: "Gate", Type: "kilasflow.if", TypeVersion: workflow.V(1), Parameters: map[string]any{
				"conditions": map[string]any{
					"combinator": "and",
					"conditions": []any{map[string]any{
						"leftValue": 1.0, "rightValue": 2.0,
						"operator": map[string]any{"type": "number", "operation": "equals"},
					}},
				},
			}},
			set("yes", "Yes", "taken"),
			set("reader", "Missing node", map[string]any{"mode": "expression", "value": readerTemplate}),
			set("later", "Later", "after"),
		},
		Connections: []workflow.Connection{
			main("c1", "manual", "main", "gate"),
			main("c2", "gate", "true", "yes"),
			main("c3", "gate", "false", "reader"),
			main("c4", "reader", "main", "later"),
		},
		Settings: map[string]any{},
	}
}

func runReadsNode(t *testing.T, template string) (engine.Result, error) {
	t.Helper()
	return runDocument(t, readsNodeDocument(template))
}

func runDocument(t *testing.T, document workflow.Document) (engine.Result, error) {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	ir, err := workflow.Compile(document, registry)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	return engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{}},
	})
}

func TestARunSaysWhichMistakeAMissingNodeReadIsAndWhere(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name     string
		template string
		want     string
	}{
		{
			name:     "a name the workflow does not have",
			template: `{{ $('Nope').item.json.x }}`,
			want:     `execute node "Missing node": item 1: parameter "Fields to set → x": $('Nope'): no node named "Nope" in this workflow`,
		},
		{
			name:     "a node on the branch this run did not take",
			template: `{{ $('Yes').first().json.x }}`,
			want:     `execute node "Missing node": item 1: parameter "Fields to set → x": $('Yes'): node "Yes" did not run before this one in this execution, so it has no output to read`,
		},
		{
			name:     "a node that runs after this one",
			template: `{{ $items('Later')[0].json.x }}`,
			want:     `execute node "Missing node": item 1: parameter "Fields to set → x": $items('Later'): node "Later" did not run before this one in this execution, so it has no output to read`,
		},
		{
			name:     "a template that does not parse",
			template: `{{ $json.path + }}`,
			want:     `execute node "Missing node": item 1: parameter "Fields to set → x": expression ends where a value is expected`,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			result, err := runReadsNode(t, row.template)
			if err == nil {
				t.Fatalf("Run() succeeded; want the reader to fail")
			}
			if err.Error() != row.want {
				t.Errorf("Run() error =\n  %s\nwant\n  %s", err, row.want)
			}
			// The node is named once, not as "node X: node X: …".
			if count := strings.Count(err.Error(), `"Missing node"`); count != 1 {
				t.Errorf("the run's error names the node %d times: %s", count, err)
			}
			// The node's own trace row carries the same reason, naming it once.
			var recorded string
			for _, run := range result.NodeRuns {
				if run.NodeID == "reader" && run.Error != nil {
					recorded = run.Error.Error()
				}
			}
			reason := strings.TrimPrefix(row.want, `execute node "Missing node": `)
			if recorded != `node "Missing node": `+reason {
				t.Errorf("the node's recorded error = %q, want %q", recorded, `node "Missing node": `+reason)
			}
		})
	}
}

// A node whose name does exist and did run reads as before.
func TestARunReadsANodeThatRan(t *testing.T) {
	t.Parallel()
	if _, err := runReadsNode(t, `{{ $('Gate').first().json.ok ?? 'none' }}`); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

// An n8n import can make a Set node's whole assignments list one expression.
// When it fails, the path ends at the list: the run reports the node's error
// with the field named as far as it goes, and labelling it does not panic.
func TestARunReportsAFailingExpressionInPlaceOfTheAssignmentsList(t *testing.T) {
	t.Parallel()
	document := readsNodeDocument(`unused`)
	for index := range document.Nodes {
		if document.Nodes[index].ID == "reader" {
			document.Nodes[index].Parameters["assignments"] = map[string]any{
				"assignments": map[string]any{"mode": "expression", "value": `{{ $('Nope').all() }}`},
			}
		}
	}
	_, err := runDocument(t, document)
	want := `execute node "Missing node": item 1: parameter "Fields to set": $('Nope'): no node named "Nope" in this workflow`
	if err == nil || err.Error() != want {
		t.Errorf("Run() error = %v, want %q", err, want)
	}
}

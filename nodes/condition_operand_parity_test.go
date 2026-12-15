package nodes_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8nIfTotalOver100 is an n8n If node as n8n stores it: the left value is an
// expression because it starts with `=`, the right value a plain number.
const n8nIfTotalOver100 = `{
  "name": "Big orders",
  "nodes": [
    {"id": "t", "name": "Manual", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "i", "name": "Big", "type": "n8n-nodes-base.if", "typeVersion": 2, "position": [200, 0], "parameters": {
      "conditions": {
        "options": {"caseSensitive": true, "leftValue": "", "typeValidation": "strict"},
        "conditions": [{"id": "c1", "leftValue": "={{ $json.total }}", "rightValue": 100, "operator": {"type": "number", "operation": "gt"}}],
        "combinator": "and"
      },
      "options": {}
    }}
  ],
  "connections": {"Manual": {"main": [[{"node": "Big", "type": "main", "index": 0}]]}}
}`

// routeTotals runs core.if over items whose totals are 150 and 50 and returns
// the totals each branch received.
func routeTotals(t *testing.T, conditions any) (trueTotals, falseTotals []any) {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup("core.if")
	output, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "if", Name: "Big", Type: "kilasflow.if", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"conditions": conditions},
	}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"total": 150.0, "limit": 100.0}},
		{JSON: map[string]any{"total": 50.0, "limit": 100.0}},
	}}, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	for _, item := range output[0] {
		trueTotals = append(trueTotals, item.JSON["total"])
	}
	for _, item := range output[1] {
		falseTotals = append(falseTotals, item.JSON["total"])
	}
	return trueTotals, falseTotals
}

func filterOf(left, right any, valueType, operation string) map[string]any {
	return map[string]any{
		"combinator": "and",
		"conditions": []any{map[string]any{
			"leftValue":  left,
			"operator":   map[string]any{"type": valueType, "operation": operation},
			"rightValue": right,
		}},
		"options": map[string]any{"caseSensitive": true},
	}
}

func expressionOf(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

// An If imported from n8n and the same If written in the editor route the same
// items. The editor stores a condition operand the way it stores any
// parameter, as the expression marker; the importer turns n8n's `={{ … }}`
// into that marker and the exporter turns it back.
func TestAnEditorMadeIfAndAnImportedOneRouteTheSame(t *testing.T) {
	t.Parallel()

	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	imported, err := n8n.Import([]byte(n8nIfTotalOver100), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	var importedConditions any
	for _, entry := range imported.Document.Nodes {
		if entry.Type == "kilasflow.if" {
			importedConditions = entry.Parameters["conditions"]
		}
	}
	if importedConditions == nil {
		t.Fatalf("imported document has no If conditions: %#v", imported.Document.Nodes)
	}

	cases := map[string]any{
		"imported from n8n": importedConditions,
		// What the editor now writes: `{{` typed into the left value makes it
		// an expression; "100" typed into the right value stays fixed text,
		// which the number comparison converts.
		"editor, fixed right value": filterOf(expressionOf("{{ $json.total }}"), "100", "number", "gt"),
		// The right value as an expression too.
		"editor, expression right value": filterOf(expressionOf("{{ $json.total }}"), expressionOf("{{ $json.limit }}"), "number", "gt"),
	}
	for name, conditions := range cases {
		trueTotals, falseTotals := routeTotals(t, conditions)
		if len(trueTotals) != 1 || trueTotals[0] != 150.0 || len(falseTotals) != 1 || falseTotals[0] != 50.0 {
			t.Errorf("%s: true = %v, false = %v; want 150 true and 50 false", name, trueTotals, falseTotals)
		}
	}

	// And it goes back out in n8n's own shape.
	exported, err := n8n.Export(imported.Document, catalog)
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, entry := range exported.Document.Nodes {
		if entry.Type != "n8n-nodes-base.if" {
			continue
		}
		filter, _ := entry.Parameters["conditions"].(map[string]any)
		rows, _ := filter["conditions"].([]any)
		if len(rows) != 1 {
			t.Fatalf("exported conditions = %#v", entry.Parameters["conditions"])
		}
		if left := rows[0].(map[string]any)["leftValue"]; left != "={{ $json.total }}" {
			t.Fatalf("exported leftValue = %#v, want n8n's ={{ $json.total }}", left)
		}
	}
}

// A fixed operand with braces in its text is data, not a template: the
// marker, not the braces, is what makes an expression. This is the literal
// comparison the editor used to store by mistake, and a value someone meant
// literally keeps meaning it.
func TestAFixedConditionOperandWithBracesStaysLiteral(t *testing.T) {
	t.Parallel()

	trueTotals, falseTotals := routeTotals(t, filterOf("{{ $json.total }}", "{{ $json.total }}", "string", "equals"))
	if len(trueTotals) != 2 || len(falseTotals) != 0 {
		t.Fatalf("true = %v, false = %v; want both items true, the literal text equal to itself", trueTotals, falseTotals)
	}
}

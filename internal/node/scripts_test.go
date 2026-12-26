package node_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// compileScript compiles one node behind a trigger for one tenant, and answers
// the issues about that node.
func compileScript(t *testing.T, registry *node.Registry, tenant, nodeType string, parameters map[string]any) []workflow.ValidationError {
	t.Helper()
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "w", Name: "Script",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "script", Name: "Script", Type: nodeType, TypeVersion: workflow.V(1), Parameters: parameters},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "script", Port: "main"},
		}},
		Settings: map[string]any{},
	}
	// The admitted compile is the worker's, for a version activated before the
	// rule existed. Both must say the same.
	catalogue := workflow.CatalogFor(registry, tenant)
	_, err := workflow.Compile(document, catalogue)
	_, admitted := workflow.CompileAdmitted(document, catalogue)
	if (err == nil) != (admitted == nil) {
		t.Fatalf("Compile() error = %v but CompileAdmitted() error = %v", err, admitted)
	}
	var problems *workflow.ValidationErrors
	if err != nil && !errors.As(err, &problems) {
		t.Fatalf("Compile() error = %v", err)
	}
	if problems == nil {
		return nil
	}
	return problems.Issues
}

func withheld(issues []workflow.ValidationError) bool {
	return len(issues) == 1 && issues[0].Code == workflow.ErrorNodeNotAvailable && issues[0].NodeID == "script" &&
		strings.Contains(issues[0].Message, "not available to this workspace")
}

const comparator = "return a.json.n - b.json.n;"

// Where Code (JavaScript) is denied, no built-in runs a tenant's JavaScript, and
// what needs none of it goes on working.
func TestWithoutTheCodeNodeNoOtherNodeRunsAScript(t *testing.T) {
	for name, rules := range map[string]node.AvailabilityRules{
		"denied": {Deny: []node.AvailabilityRule{rule(nodes.JSCodeNodeType, "acme")}},
		"not on the allow list": {Allow: []node.AvailabilityRule{
			rule("kilasflow.manual", "acme"), rule(nodes.SortNodeType, "acme"), rule(nodes.ForeignCodeNodeType, "acme"),
			rule(nodes.CodeToolNodeType, "acme"),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			registry := visibilityRegistry(t)
			mustApply(t, registry, rules)

			for script, test := range map[string]struct {
				nodeType   string
				parameters map[string]any
			}{
				"Code":                     {nodes.JSCodeNodeType, map[string]any{"jsCode": "return items;"}},
				"imported Code":            {nodes.ForeignCodeNodeType, map[string]any{"jsCode": "return items;"}},
				"Sort, own comparator":     {nodes.SortNodeType, map[string]any{"type": "code", "code": comparator}},
				"Sort, default comparator": {nodes.SortNodeType, map[string]any{"type": "code"}},
				"Sort, type in expression": {nodes.SortNodeType, map[string]any{"type": map[string]any{"mode": "expression", "value": "{{ 'code' }}"}, "code": comparator}},
			} {
				if issues := compileScript(t, registry, "acme", test.nodeType, test.parameters); !withheld(issues) {
					t.Errorf("%s: issues = %+v, want node.not_available", script, issues)
				}
			}
			for _, parameters := range []map[string]any{
				{"sortFieldsUI": "n"}, {"type": "simple", "sortFieldsUI": "n", "code": comparator}, {"type": "random"},
			} {
				if issues := compileScript(t, registry, "acme", nodes.SortNodeType, parameters); len(issues) != 0 {
					t.Errorf("Sort %v: issues = %+v, want none", parameters, issues)
				}
			}
			// A Python body keeps the message that tells how to port it.
			python := compileScript(t, registry, "acme", nodes.ForeignCodeNodeType, map[string]any{"language": "python", "pythonCode": "return items"})
			if len(python) != 1 || !strings.Contains(python[0].Message, "Python") {
				t.Errorf("Python: issues = %+v, want the Python message", python)
			}
			// The Code Tool is its script, so it goes with the Code node.
			expectVisible(t, registry, "acme", nodes.CodeToolNodeType, false)
			expectVisible(t, registry, "acme", nodes.SortNodeType, true)

			for _, nodeType := range []string{nodes.JSCodeNodeType, nodes.CodeToolNodeType} {
				expectVisible(t, registry, "globex", nodeType, true)
			}
			if issues := compileScript(t, registry, "globex", nodes.SortNodeType, map[string]any{"type": "code"}); len(issues) != 0 {
				t.Errorf("another tenant's Sort: issues = %+v, want none", issues)
			}
		})
	}
}

// The two languages are two nodes, and each rule is about one of them.
func TestGoAndJavaScriptAreWithheldApart(t *testing.T) {
	registry := visibilityRegistry(t)
	mustApply(t, registry, node.AvailabilityRules{Deny: []node.AvailabilityRule{
		rule(nodes.JSCodeNodeType, "nojs"), rule(nodes.CodeNodeType, "nogo"),
	}})
	expectVisible(t, registry, "nojs", nodes.CodeNodeType, true)
	expectVisible(t, registry, "nogo", nodes.CodeNodeType, false)
	expectVisible(t, registry, "nogo", nodes.JSCodeNodeType, true)
	expectVisible(t, registry, "nogo", nodes.CodeToolNodeType, true)
	if issues := compileScript(t, registry, "nogo", nodes.SortNodeType, map[string]any{"type": "code"}); len(issues) != 0 {
		t.Errorf("Sort without the Go node: issues = %+v, want none", issues)
	}
}

// The editor's form does not offer what would be refused.
func TestTheCatalogueDoesNotOfferAWithheldScript(t *testing.T) {
	registry := visibilityRegistry(t)
	mustApply(t, registry, node.AvailabilityRules{Deny: []node.AvailabilityRule{rule(nodes.JSCodeNodeType, "acme")}})
	for tenant, want := range map[string]string{"acme": "simple random", "globex": "simple random code"} {
		var offered []string
		for _, definition := range registry.ListFor(tenant) {
			if definition.Type != nodes.SortNodeType {
				continue
			}
			for _, option := range definition.Parameters[0].Options {
				offered = append(offered, option.Value)
			}
		}
		if got := strings.Join(offered, " "); got != want {
			t.Errorf("%s is offered the sort types %q, want %q", tenant, got, want)
		}
	}
}

// The rule reads a script field where every script field is today: at the top of
// a node's parameters, in a code editor. One put inside a collection would have
// to be read there first.
func TestEveryScriptFieldIsWhereTheRuleReadsIt(t *testing.T) {
	if node.ScriptNodeTypes[node.EditorLanguageJavaScript] != nodes.JSCodeNodeType || node.ScriptNodeTypes[node.EditorLanguageGo] != nodes.CodeNodeType {
		t.Fatalf("ScriptNodeTypes = %v", node.ScriptNodeTypes)
	}
	registry := visibilityRegistry(t)
	found := map[string]bool{}
	var walk func(nodeType string, depth int, properties []node.PropertyDefinition)
	walk = func(nodeType string, depth int, properties []node.PropertyDefinition) {
		for _, declared := range properties {
			if options := declared.TypeOptions; options != nil && options.Editor == node.EditorCode && node.ScriptNodeTypes[options.EditorLanguage] != "" {
				found[nodeType] = true
				if depth > 0 {
					t.Errorf("%s has a script field %q inside another; teach internal/node/scripts.go to look there", nodeType, declared.Key)
				}
			}
			walk(nodeType, depth+1, declared.Fields)
			for _, group := range declared.Groups {
				walk(nodeType, depth+1, group.Fields)
			}
		}
	}
	for _, definition := range registry.List() {
		walk(definition.Type, 0, definition.Parameters)
	}
	for _, nodeType := range []string{nodes.JSCodeNodeType, nodes.CodeNodeType, nodes.CodeToolNodeType, nodes.ForeignCodeNodeType, nodes.SortNodeType} {
		if !found[nodeType] {
			t.Errorf("%s has no script field, so the rule does not see it", nodeType)
		}
	}
}

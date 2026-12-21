package n8n

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The replacement table is the one place both the import report and the
// placeholder's panel get their suggestion from, so a wrong entry is wrong in
// both. These hold every entry to what the table's comment promises.

func shippedNodes(t *testing.T) *node.Registry {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	return registry
}

// A suggestion that names a node this repository does not register would send
// the author, and the editor's Replace action, nowhere.
func TestEveryReplacementNamesARegisteredNode(t *testing.T) {
	t.Parallel()
	registry := shippedNodes(t)

	if len(replacements) == 0 {
		t.Fatal("the replacement table is empty")
	}
	for n8nType, replacement := range replacements {
		if strings.TrimSpace(replacement.Hint) == "" {
			t.Errorf("%s: replacement = %#v, want a sentence", n8nType, replacement)
			continue
		}
		// An entry with no type is for a node nothing here stands in for;
		// its sentence still names only nodes that exist.
		if replacement.Type == "" && !typelessReplacements[n8nType] {
			t.Errorf("%s: replacement = %#v, want a node type, or the entry listed as one with none", n8nType, replacement)
			continue
		}
		if replacement.Type != "" {
			if problem := unpickable(registry, replacement.Type); problem != "" {
				t.Errorf("%s: suggests %q, which %s", n8nType, replacement.Type, problem)
			}
			// The sentence names the node it suggests, so the report (which
			// shows only the sentence) and the panel (which offers the type)
			// agree.
			if !strings.Contains(replacement.Hint, "("+replacement.Type+")") {
				t.Errorf("%s: hint %q does not name its own suggestion %q", n8nType, replacement.Hint, replacement.Type)
			}
		}
		// Every other node the sentence names must exist too.
		for _, named := range namedKilasTypes(replacement.Hint) {
			if problem := unpickable(registry, named); problem != "" {
				t.Errorf("%s: hint names %q, which %s", n8nType, named, problem)
			}
		}
	}
}

// typelessReplacements are the entries allowed no node type: nodes nothing
// here stands in for, whose sentence says how to do without them. Listed, so
// a type forgotten on any other entry still fails.
var typelessReplacements = map[string]bool{n8nRespondToChatToolType: true}

// unpickable says why the editor's picker could not offer a node type as a
// replacement, or is empty when it can: the type must be registered, and must
// not be one of the import-only types the picker never lists (the placeholder
// itself, and the foreign-code node a Code node in another language becomes).
// Suggesting either would put the author back where they started.
func unpickable(registry *node.Registry, nodeType string) string {
	switch {
	case !registry.HasType(nodeType):
		return "no node registers"
	case nodeType == UnsupportedNodeType || nodeType == ForeignCodeNodeType:
		return "the picker never offers, because it is import-only"
	}
	return ""
}

// The guard above is only as good as its import-only list: a suggestion of
// the placeholder or the foreign-code node must fail it.
func TestUnpickableRefusesTheImportOnlyTypes(t *testing.T) {
	t.Parallel()
	registry := shippedNodes(t)

	for _, nodeType := range []string{UnsupportedNodeType, ForeignCodeNodeType, "kilasflow.noSuchNode"} {
		if unpickable(registry, nodeType) == "" {
			t.Errorf("unpickable(%q) is empty, want a reason", nodeType)
		}
	}
	if problem := unpickable(registry, "kilasflow.httpRequest"); problem != "" {
		t.Errorf("unpickable(kilasflow.httpRequest) = %q, want none", problem)
	}
}

// An entry for a type the importer maps is never read: the node imports as
// its native node, not as the placeholder the suggestion is for.
func TestNoReplacementIsForATypeThatImports(t *testing.T) {
	t.Parallel()
	registry := shippedNodes(t)

	for n8nType := range replacements {
		if entry, mapped := byN8NType(n8nType, registry); mapped {
			t.Errorf("%s imports as %s, so its replacement is never shown", n8nType, entry.kilasType)
		}
	}
}

// A node absent on purpose says "use this instead" in its reason, so it must
// have something to say.
func TestEveryDeliberateRefusalHasAReplacement(t *testing.T) {
	t.Parallel()

	for n8nType := range deliberatelyUnavailable {
		if replacement := unmappedReplacement(n8nType); replacement.Hint == "" {
			t.Errorf("%s is refused on purpose but suggests nothing", n8nType)
		}
	}
}

func TestAnUnmappedToolFormIsRebuiltAsAWorkflowTool(t *testing.T) {
	t.Parallel()
	registry := shippedNodes(t)

	// Notion imports as a step; its agent-tool form has no node here.
	const toolForm = "n8n-nodes-base.notionTool"
	if _, mapped := byN8NType(toolForm, registry); mapped {
		t.Fatalf("%s now imports: pick another unmapped tool form for this test", toolForm)
	}
	replacement := unmappedReplacement(toolForm)
	if replacement.Type != workflowToolType {
		t.Fatalf("replacement = %#v, want a Workflow Tool", replacement)
	}
	if !registry.HasType(workflowToolType) {
		t.Fatalf("%s is not registered", workflowToolType)
	}
	if !strings.Contains(replacement.Hint, "kilasflow.notion node") {
		t.Fatalf("hint = %q, want it to name the step node the sub-workflow runs", replacement.Hint)
	}

	// A tool form whose step node does not import has no step node to run,
	// and an unknown type has nothing at all.
	for _, nodeType := range []string{"n8n-nodes-base.googleTasksTool", "n8n-nodes-base.noSuchNode", "Tool", ""} {
		if replacement := unmappedReplacement(nodeType); replacement != (Replacement{}) {
			t.Errorf("unmappedReplacement(%q) = %#v, want none", nodeType, replacement)
		}
	}
}

// namedKilasTypes is every "(kilasflow.x)" a sentence names.
func namedKilasTypes(sentence string) []string {
	var named []string
	for rest := sentence; ; {
		start := strings.Index(rest, "(kilasflow.")
		if start < 0 {
			return named
		}
		rest = rest[start+1:]
		end := strings.Index(rest, ")")
		if end < 0 {
			return named
		}
		named = append(named, rest[:end])
		rest = rest[end:]
	}
}

// A vector store suggestion keeps the role the n8n store played, because its
// mode decides its ports: a store wired to an agent as a tool, rebuilt in its
// default Insert mode, has no tool output for that wire.
func TestAVectorStoreSuggestionKeepsTheStoresMode(t *testing.T) {
	t.Parallel()

	replacement := unmappedReplacement("@n8n/n8n-nodes-langchain.vectorStoreWeaviate")
	tests := []struct {
		name       string
		parameters map[string]any
		want       map[string]any
	}{
		{"no mode is n8n's default, retrieve", map[string]any{}, map[string]any{"mode": nodes.VectorModeRetrieve}},
		{"retrieve as tool", map[string]any{"mode": "retrieve-as-tool"}, map[string]any{"mode": nodes.VectorModeRetrieveAsTool}},
		{"load is Get Many", map[string]any{"mode": "load"}, map[string]any{"mode": nodes.VectorModeGetMany}},
		{"insert", map[string]any{"mode": " insert "}, map[string]any{"mode": nodes.VectorModeInsert}},
		{"update has no native mode", map[string]any{"mode": "update"}, nil},
		{"an expression is not a mode", map[string]any{"mode": map[string]any{"__expression": "x"}}, nil},
	}
	for _, test := range tests {
		got := replacement.parametersFor(Node{Type: "@n8n/n8n-nodes-langchain.vectorStoreWeaviate", Parameters: test.parameters})
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: parametersFor() = %#v, want %#v", test.name, got, test.want)
		}
	}

	// Every mode it writes is one the suggested store runs.
	registry := shippedNodes(t)
	definition, ok := registry.Resolve(replacement.Type, workflow.V(1))
	if !ok {
		t.Fatalf("%s is not registered", replacement.Type)
	}
	offered := map[string]bool{}
	for _, property := range definition.Parameters {
		if property.Key == "mode" {
			for _, option := range property.Options {
				offered[option.Value] = true
			}
		}
	}
	for _, mode := range []string{nodes.VectorModeRetrieve, nodes.VectorModeRetrieveAsTool, nodes.VectorModeGetMany, nodes.VectorModeInsert} {
		if !offered[mode] {
			t.Errorf("%s offers no mode %q, which the suggestion may be created with", replacement.Type, mode)
		}
	}

	// A suggestion for anything else carries no parameters.
	if got := unmappedReplacement("n8n-nodes-base.twilio").parametersFor(Node{Parameters: map[string]any{"mode": "insert"}}); got != nil {
		t.Errorf("twilio parametersFor() = %#v, want none", got)
	}
}

// A mapped node refused for one setting suggests its own native node, and
// never a type the picker does not offer.
func TestARefusedMappedNodeSuggestsItsOwnNode(t *testing.T) {
	t.Parallel()

	if got := refusedReplacement(mapping{kilasType: "kilasflow.slack"}, Node{}); got != (Replacement{Type: "kilasflow.slack"}) {
		t.Errorf("refusedReplacement(slack) = %#v, want the Slack node with no sentence", got)
	}
	chosen := mapping{kilasType: "kilasflow.code", kilasTypeFor: func(Node) string { return "kilasflow.extractFromFile" }}
	if got := refusedReplacement(chosen, Node{}); got.Type != "kilasflow.extractFromFile" {
		t.Errorf("refusedReplacement(variant) = %#v, want the variant's own type", got)
	}
	for _, target := range []string{UnsupportedNodeType, ForeignCodeNodeType} {
		entry := mapping{kilasType: "kilasflow.code", kilasTypeFor: func(Node) string { return target }}
		if got := refusedReplacement(entry, Node{}); got != (Replacement{}) {
			t.Errorf("refusedReplacement(-> %s) = %#v, want none", target, got)
		}
	}
}

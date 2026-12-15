package n8n

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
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
		if replacement.Type == "" || strings.TrimSpace(replacement.Hint) == "" {
			t.Errorf("%s: replacement = %#v, want both a node type and a sentence", n8nType, replacement)
			continue
		}
		if !registry.HasType(replacement.Type) {
			t.Errorf("%s: suggests %q, which no node registers", n8nType, replacement.Type)
		}
		// The sentence names the node it suggests, so the report (which shows
		// only the sentence) and the panel (which offers the type) agree.
		if !strings.Contains(replacement.Hint, "("+replacement.Type+")") {
			t.Errorf("%s: hint %q does not name its own suggestion %q", n8nType, replacement.Hint, replacement.Type)
		}
		// Every other node the sentence names must exist too.
		for _, named := range namedKilasTypes(replacement.Hint) {
			if !registry.HasType(named) {
				t.Errorf("%s: hint names %q, which no node registers", n8nType, named)
			}
		}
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

	// Airtable imports as a step; its agent-tool form has no node here.
	const toolForm = "n8n-nodes-base.airtableTool"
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
	if !strings.Contains(replacement.Hint, "kilasflow.airtable node") {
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

func TestWithReplacementAppendsOnlyAHint(t *testing.T) {
	t.Parallel()

	if got := withReplacement("Cause.", Replacement{}); got != "Cause." {
		t.Errorf("no replacement: %q", got)
	}
	if got := withReplacement("Cause.", Replacement{Type: "kilasflow.set"}); got != "Cause." {
		t.Errorf("a type with no sentence: %q", got)
	}
	if got := withReplacement("Cause.", Replacement{Type: "kilasflow.set", Hint: "Use Set (kilasflow.set)."}); got != "Cause. Use Set (kilasflow.set)." {
		t.Errorf("with a sentence: %q", got)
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

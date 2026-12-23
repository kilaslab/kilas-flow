package workflow_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A node that is a step or an attachment (Embeddings: items in and out, and an
// attachment output) is what its wires make it. Attached to another node and
// sending nobody items, it needs none itself; the editor adds it exactly so.
func TestNodeWiredOnlyAsAnAttachmentNeedsNoItems(t *testing.T) {
	t.Parallel()

	catalog := strandedCatalog()
	catalog["t.both"] = workflow.NodeDefinition{Type: "t.both", Version: workflow.V(1),
		Inputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		Outputs: []workflow.Port{
			{Name: "main", Kind: workflow.ConnectionMain},
			{Name: "model", Kind: workflow.ConnectionLanguageModel},
		}}
	compile := func(connections ...workflow.Connection) error {
		document := strandedDocument([]workflow.Node{
			strandedNode("agent", "t.agent", false), strandedNode("both", "t.both", false), strandedNode("after", "t.step", false),
		}, append([]workflow.Connection{
			strandedEdge("c1", workflow.ConnectionMain, "live", "main", "agent", "main"),
			strandedEdge("c2", workflow.ConnectionLanguageModel, "both", "model", "agent", "model"),
		}, connections...)...)
		_, err := workflow.Compile(document, catalog)
		return err
	}

	if err := compile(strandedEdge("c3", workflow.ConnectionMain, "agent", "main", "after", "main")); err != nil {
		t.Errorf("attached only: %v", err)
	}
	// It also sends items, so it is a step and needs some.
	if err := compile(strandedEdge("c3", workflow.ConnectionMain, "both", "main", "after", "main")); err == nil {
		t.Error("a step with no item input compiled")
	}
}

// A node whose only output is an attachment (a data loader) still needs items.
func TestAttachmentThatIsFedItemsStillNeedsThem(t *testing.T) {
	t.Parallel()

	catalog := strandedCatalog()
	catalog["t.loader"] = workflow.NodeDefinition{Type: "t.loader", Version: workflow.V(1),
		Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		Outputs: []workflow.Port{{Name: "model", Kind: workflow.ConnectionLanguageModel}}}
	document := strandedDocument([]workflow.Node{strandedNode("agent", "t.agent", false), strandedNode("loader", "t.loader", false)},
		strandedEdge("c1", workflow.ConnectionMain, "live", "main", "agent", "main"),
		strandedEdge("c2", workflow.ConnectionLanguageModel, "loader", "model", "agent", "model"))
	if _, err := workflow.Compile(document, catalog); err == nil {
		t.Error("a loader with no items compiled")
	}
}

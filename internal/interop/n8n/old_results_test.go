package n8n_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n ends the branch where a step finds nothing. A step that goes on here has
// to go on there too.
func TestAStepThatKeepsItsOldResultsExportsAsAlwaysOutputData(t *testing.T) {
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "Empty",
		Nodes: []workflow.Node{{ID: "call", Name: "Call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"method": "GET", "url": "https://example.test"}}},
		Connections: []workflow.Connection{}, Settings: map[string]any{}}
	for _, before := range []bool{false, true} {
		if before {
			workflow.KeepOldResults(&document)
		}
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := exported.Document.Nodes[0].AlwaysOutputData; got != before {
			t.Errorf("alwaysOutputData = %v, want %v", got, before)
		}
	}
}

// The setting stands for other results as well, which have nothing to do with that.
func TestAKeptResultOfAnotherKindExportsAsItIs(t *testing.T) {
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "Key",
		Nodes: []workflow.Node{{ID: "key", Name: "Key", Type: "kilasflow.redis", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"operation": "get", "key": "a"}}},
		Connections: []workflow.Connection{}, Settings: map[string]any{}}
	workflow.KeepOldResults(&document)
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	if exported.Document.Nodes[0].AlwaysOutputData {
		t.Error("alwaysOutputData = true, want it left out")
	}
}

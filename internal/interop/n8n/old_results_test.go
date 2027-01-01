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

// Only what can find nothing: n8n's setting would hand an empty item on after a
// step that puts out nothing for another reason.
func TestOnlyAStepThatCanFindNothingExportsAsAlwaysOutputData(t *testing.T) {
	for _, step := range []struct {
		kind       string
		version    int
		parameters map[string]any
		want       bool
	}{
		{"kilasflow.gmail", 1, map[string]any{"operation": "getAll"}, true},
		{"kilasflow.gmail", 1, map[string]any{"operation": "send", "to": "ops@example.com", "subject": "Hi", "message": "Hi"}, false},
		{"kilasflow.googleDrive", 1, map[string]any{"operation": "search"}, true},
		{"kilasflow.googleDrive", 1, map[string]any{"operation": "download", "fileId": "f"}, false},
		{"kilasflow.postgres", 2, map[string]any{"operation": "select", "schema": "public", "table": "t"}, true},
		{"kilasflow.postgres", 2, map[string]any{"operation": "executeQuery", "query": "SELECT 1"}, false},
		{"kilasflow.mysql", 2, map[string]any{"operation": "select", "table": "t"}, true},
	} {
		document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "Empty",
			Nodes:       []workflow.Node{{ID: "step", Name: "Step", Type: step.kind, TypeVersion: workflow.V(step.version), Parameters: step.parameters}},
			Connections: []workflow.Connection{}, Settings: map[string]any{}}
		workflow.KeepOldResults(&document)
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := exported.Document.Nodes[0].AlwaysOutputData; got != step.want {
			t.Errorf("%s %v: alwaysOutputData = %v, want %v", step.kind, step.parameters["operation"], got, step.want)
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

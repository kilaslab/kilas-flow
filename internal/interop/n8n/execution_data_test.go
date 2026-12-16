package n8n_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's Execution Data node, at both of its versions, imports onto the native
// node with its rows and their expressions intact, validates, and exports back
// as n8n's own node at the version it was authored at.
func TestExecutionDataImportsAndExportsBack(t *testing.T) {
	t.Parallel()

	const fixture = `{
	  "name": "Tag the run",
	  "nodes": [
	    {"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Tag","type":"n8n-nodes-base.executionData","typeVersion":1,"position":[220,0],
	     "parameters":{"dataToSave":{"values":[
	       {"key":"orderId","value":"={{ $json.orderId }}"},
	       {"key":"customer","value":"acme"}]}}},
	    {"id":"c","name":"Tag again","type":"n8n-nodes-base.executionData","typeVersion":1.1,"position":[440,0],
	     "parameters":{"operation":"save","dataToSave":{"values":[{"key":"stage","value":"done"}]}}}
	  ],
	  "connections": {
	    "Start": {"main": [[{"node":"Tag","type":"main","index":0}]]},
	    "Tag": {"main": [[{"node":"Tag again","type":"main","index":0}]]}
	  }
	}`

	result := importFixture(t, fixture)
	for _, issue := range result.Unsupported {
		t.Errorf("unexpected import issue %#v", issue)
	}
	tag := nodeByName(result.Document, "Tag")
	if tag.Type != n8n.ExecutionDataNodeType || tag.TypeVersion != workflow.V(1) {
		t.Fatalf("Tag = %s@%v, want the native Execution Data node", tag.Type, tag.TypeVersion)
	}
	encoded, _ := json.Marshal(tag.Parameters)
	if !strings.Contains(string(encoded), `"key":"orderId"`) || !strings.Contains(string(encoded), `{{ $json.orderId }}`) ||
		!strings.Contains(string(encoded), `"value":"acme"`) {
		t.Errorf("imported parameters = %s, want both rows with the expression kept", encoded)
	}
	if _, present := tag.Parameters["operation"]; present {
		t.Errorf("imported parameters carry operation, which the native node has no parameter for: %s", encoded)
	}
	catalogue := registry(t)
	for _, name := range []string{"Tag", "Tag again"} {
		imported := nodeByName(result.Document, name)
		definition, found := catalogue.Resolve(imported.Type, imported.TypeVersion)
		if !found {
			t.Fatalf("%s: %s is not registered", name, imported.Type)
		}
		if err := definition.Validate(imported); err != nil {
			t.Errorf("%s: imported node does not validate: %v", name, err)
		}
	}

	exported, err := n8n.Export(result.Document, catalogue)
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, issue := range exported.Lossy {
		t.Errorf("unexpected export issue %#v", issue)
	}
	versions := map[string]float64{}
	for _, exportedNode := range exported.Document.Nodes {
		if exportedNode.Type != "n8n-nodes-base.executionData" {
			continue
		}
		versions[exportedNode.Name] = exportedNode.TypeVersion
		if exportedNode.Parameters["operation"] != "save" {
			t.Errorf("%s exported operation = %v, want save", exportedNode.Name, exportedNode.Parameters["operation"])
		}
		if exportedNode.Name == "Tag" {
			body, _ := json.Marshal(exportedNode.Parameters["dataToSave"])
			if string(body) != `{"values":[{"key":"orderId","value":"={{ $json.orderId }}"},{"key":"customer","value":"acme"}]}` {
				t.Errorf("exported dataToSave = %s, want n8n's rows back", body)
			}
		}
	}
	if versions["Tag"] != 1 || versions["Tag again"] != 1.1 {
		t.Errorf("exported versions = %v, want each at the version it was authored at", versions)
	}
}

// A node authored here goes out at version 1, the one n8n's templates use.
func TestANativeExecutionDataNodeExportsAtVersionOne(t *testing.T) {
	t.Parallel()

	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Native",
		Nodes: []workflow.Node{{
			ID: "tag", Name: "Tag", Type: n8n.ExecutionDataNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"dataToSave": map[string]any{"values": []any{
				map[string]any{"key": "orderId", "value": map[string]any{"mode": "expression", "value": "{{ $json.id }}"}},
			}}},
		}},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	if len(exported.Document.Nodes) != 1 {
		t.Fatalf("exported %d nodes, want 1", len(exported.Document.Nodes))
	}
	exportedNode := exported.Document.Nodes[0]
	if exportedNode.Type != "n8n-nodes-base.executionData" || exportedNode.TypeVersion != 1 {
		t.Errorf("exported %s@%v, want n8n-nodes-base.executionData@1", exportedNode.Type, exportedNode.TypeVersion)
	}
	body, _ := json.Marshal(exportedNode.Parameters)
	if !strings.Contains(string(body), `"value":"={{ $json.id }}"`) {
		t.Errorf("exported parameters = %s, want the expression written n8n's way", body)
	}
}

// An operation n8n does not publish is refused rather than imported as a
// save, and a parameter the node has no place for is reported.
func TestExecutionDataRefusesAnUnknownOperation(t *testing.T) {
	t.Parallel()

	const fixture = `{
	  "name": "Odd",
	  "nodes": [
	    {"id":"b","name":"Odd","type":"n8n-nodes-base.executionData","typeVersion":1,"position":[0,0],
	     "parameters":{"operation":"clear","dataToSave":{"values":[{"key":"a","value":"b"}]}}},
	    {"id":"c","name":"Extra","type":"n8n-nodes-base.executionData","typeVersion":1,"position":[220,0],
	     "parameters":{"dataToSave":{"values":[{"key":"a","value":"b"}]},"highlight":true}}
	  ],
	  "connections": {}
	}`

	result := importFixture(t, fixture)
	if got := nodeByName(result.Document, "Odd").Type; got != n8n.UnsupportedNodeType {
		t.Errorf("Odd imported as %q, want the unsupported placeholder", got)
	}
	if got := nodeByName(result.Document, "Extra").Type; got != n8n.ExecutionDataNodeType {
		t.Errorf("Extra imported as %q, want the native node", got)
	}
	reported := false
	for _, issue := range result.Unsupported {
		if issue.Field == "highlight" {
			reported = true
		}
	}
	if !reported {
		t.Errorf("unsupported = %#v, want the extra parameter reported", result.Unsupported)
	}
}

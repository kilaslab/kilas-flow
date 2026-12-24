package n8n_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// An export reads the workflow and writes another document: the one it was
// given may be the one the server goes on to run or save.
func TestAnExportLeavesTheWorkflowAsItWas(t *testing.T) {
	t.Parallel()
	catalogue := registry(t)
	unchanged := func(node workflow.Node) {
		t.Helper()
		before := asJSON(t, node.Parameters)
		if _, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{node}}, catalogue); err != nil {
			t.Fatal(err)
		}
		if after := asJSON(t, node.Parameters); after != before {
			t.Errorf("%s: the export changed its parameters from %s to %s", node.Type, before, after)
		}
	}
	for _, definition := range catalogue.List() {
		for _, chosen := range selectorChoices(definition) {
			parameters := filledParameters(definition, chosen)
			for _, parameter := range definition.Parameters {
				if _, set := parameters[parameter.Key]; set {
					continue
				}
				if values := otherValues(parameter); len(values) > 0 {
					parameters[parameter.Key] = values[0]
				}
			}
			unchanged(workflow.Node{ID: "a", Name: "N", Type: definition.Type, TypeVersion: definition.Version, Parameters: parameters})
		}
	}
}

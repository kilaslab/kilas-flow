package workflow_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/shippedcatalogue"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Whoever writes a document by hand has only this message to learn a node's
// ports from: a Switch has them from its rules, and no catalogue lists them.
func TestARefusedConnectionSaysWhichPortsThereAre(t *testing.T) {
	registry := node.NewRegistry()
	if err := shippedcatalogue.Register(registry); err != nil {
		t.Fatal(err)
	}
	rule := map[string]any{"conditions": map[string]any{"combinator": "and", "conditions": []any{map[string]any{
		"leftValue": "a", "operator": map[string]any{"type": "string", "operation": "equals"}, "rightValue": "a",
	}}}}
	rules := func(count int) map[string]any {
		list := make([]any, count)
		for index := range list {
			list[index] = rule
		}
		return map[string]any{"rules": map[string]any{"values": list}, "fallbackOutput": "extra"}
	}
	at := func(nodeID, port string) workflow.Endpoint {
		return workflow.Endpoint{NodeID: nodeID, Port: port}
	}

	for name, test := range map[string]struct {
		rules      int
		connection workflow.Connection
		want       string
	}{
		"an output that is computed": {2, workflow.Connection{Kind: "main", Source: at("route", "main"), Target: at("end", "main")},
			`node "Route" has no output "main", only "0", "1", "2"`},
		"an input": {2, workflow.Connection{Kind: "main", Source: at("route", "0"), Target: at("end", "in")},
			`node "Stop here" has no input "in", only "main"`},
		"both": {1, workflow.Connection{Kind: "main", Source: at("route", "2"), Target: at("end", "in")},
			`node "Route" has no output "2", only "0", "1"; node "Stop here" has no input "in", only "main"`},
		"a node with many": {20, workflow.Connection{Kind: "main", Source: at("route", "x"), Target: at("end", "main")},
			`"10", "11", and 9 more`},
		"a port of another kind": {1, workflow.Connection{Kind: "main", Source: at("route", "0"), Target: at("agent", "chat")},
			`node "Agent" has no input "chat", only "main", "model" (ai_languageModel)`},
		"a node without inputs": {1, workflow.Connection{Kind: "main", Source: at("route", "0"), Target: at("start", "main")},
			`node "Start" has no input "main", it has no inputs`},
		"a node that is not there": {1, workflow.Connection{Kind: "main", Source: at("rout", "0"), Target: at("end", "main")},
			`no node has the id "rout"`},
		"the wrong kind": {1, workflow.Connection{Kind: "main", Source: at("route", "0"), Target: at("agent", "model")},
			`it is "main", from an output of kind "main" to an input of kind "ai_languageModel"`},
	} {
		t.Run(name, func(t *testing.T) {
			test.connection.ID = "c1"
			document := workflow.Document{SchemaVersion: 1, ID: "wf_1", Name: "Ports", Settings: map[string]any{},
				Nodes: []workflow.Node{
					{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
					{ID: "route", Name: "Route", Type: "kilasflow.switch", TypeVersion: workflow.V(1), Parameters: rules(test.rules)},
					{ID: "agent", Name: "Agent", Type: "kilasflow.agent", TypeVersion: workflow.V(1)},
					{ID: "end", Name: "Stop here", Type: "kilasflow.noOp", TypeVersion: workflow.V(1)},
				},
				Connections: []workflow.Connection{test.connection},
			}
			_, err := workflow.Compile(document, registry)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("the refusal = %v\nwant it to say %s", err, test.want)
			}
		})
	}
}

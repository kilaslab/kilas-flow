package nodes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// An error in the third of three items said nothing of which item it was. A test of its
// own, because each node's own tests are about that node, and this is one rule for all.
func TestAStepNamesTheItemThatStoppedIt(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	// Only the last item has no such field to take a part of.
	wrong := map[string]any{"mode": "expression", "value": "{{ $json.fields.name.nope() }}"}
	assigned := map[string]any{"assignments": []any{map[string]any{"name": "age", "type": "number", "value": map[string]any{"mode": "expression", "value": "{{ $json.age }}"}}}}
	for name, test := range map[string]struct {
		nodeType   string
		parameters map[string]any
		credential string
	}{
		"Edit Fields, a value":       {"kilasflow.set", map[string]any{"assignments": assigned}, ""},
		"Edit Fields, an expression": {"kilasflow.set", map[string]any{"assignments": map[string]any{"a": wrong}}, ""},
		"Date & Time":                {nodes.DateTimeNodeType, map[string]any{"operation": "formatDate", "date": wrong}, ""},
		"Markdown":                   {"kilasflow.markdown", map[string]any{"markdown": wrong}, ""},
		"XML":                        {"kilasflow.xml", map[string]any{"mode": "xmlToJson", "dataPropertyName": wrong}, ""},
		"Redis":                      {nodes.RedisNodeType, map[string]any{"operation": "get", "key": wrong}, nodes.RedisCredentialType},
		"Hacker News":                {nodes.HackerNewsNodeType, map[string]any{"resource": "user", "operation": "get", "username": wrong}, ""},
		"Google Calendar":            {nodes.GoogleCalendarNodeType, map[string]any{"resource": "event", "operation": "get", "eventId": wrong}, ""},
	} {
		definition, found := registry.Lookup(test.nodeType, workflow.V(9))
		if !found {
			t.Fatalf("%s: %q is not registered", name, test.nodeType)
		}
		executor, _ := executors.Lookup(definition.ExecutorID)
		ir := workflow.IRNode{ID: "n", Name: "Step", Type: test.nodeType, TypeVersion: definition.Version, Parameters: test.parameters, Definition: definition,
			Credentials: map[string]string{test.credential: "cred"}}
		request := engine.Request{Credentials: &stubCredentials{credential: engine.Credential{ID: "cred", Type: test.credential, Fields: map[string]string{"host": "127.0.0.1", "port": "1"}}}, ItemOffset: 2}
		// The runner hands a step that goes on after an error one item at a time.
		request.TolerateItemFailures = true
		_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{"age": "old"}}}}, request)
		if err == nil || !strings.Contains(err.Error(), "item 3") || strings.Count(err.Error(), "item 3") != 1 {
			t.Errorf("%s: error = %v, want item 3 named once", name, err)
		}
	}
}

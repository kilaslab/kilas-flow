package nodes_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// An agent or the API writes "true" and "2" where the editor writes true and 2. Most
// steps took them for nothing set, without a word. They are read before a step runs, so
// no step has to do it.
func TestASettingWrittenAsTextCounts(t *testing.T) {
	t.Parallel()
	all := func(value any) map[string]any {
		return map[string]any{"operation": "extractHtmlContent", "dataPropertyName": "page", "extractionValues": map[string]any{"values": []any{
			map[string]any{"key": "found", "cssSelector": "p", "returnArray": value},
		}}}
	}
	every, first := []any{"a", "b"}, "a"
	for _, test := range []struct {
		value any
		old   bool
		want  any
	}{
		{true, false, every}, {"true", false, every}, {"false", false, first}, {"all", false, first},
		{map[string]any{"mode": "expression", "value": "{{ $json.every }}"}, false, every},
		// Saved before 0.2.0: the text was not seen, and several elements were one text.
		{"true", true, "ab"}, {map[string]any{"mode": "expression", "value": "{{ $json.every }}"}, true, "ab"},
	} {
		document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Settings: map[string]any{}, ID: "w", Name: "w", Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "page", Name: "Page", Type: "kilasflow.set", TypeVersion: workflow.V(1), Parameters: map[string]any{"mode": "manual", "assignments": map[string]any{"assignments": []any{
				map[string]any{"id": "1", "name": "page", "type": "string", "value": "<p>a</p><p>b</p>"}, map[string]any{"id": "2", "name": "every", "type": "string", "value": "true"},
			}}}},
			{ID: "html", Name: "HTML", Type: "kilasflow.html", TypeVersion: workflow.V(1), Parameters: all(test.value)},
		}, Connections: []workflow.Connection{
			{ID: "1", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "start", Port: "main"}, Target: workflow.Endpoint{NodeID: "page", Port: "main"}},
			{ID: "2", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "page", Port: "main"}, Target: workflow.Endpoint{NodeID: "html", Port: "main"}},
		}}
		if test.old {
			workflow.KeepOldResults(&document)
		}
		result, err := runDocument(t, document)
		if err != nil {
			t.Fatal(err)
		}
		if got := result.Output["html"][0][0].JSON["found"]; !reflect.DeepEqual(got, test.want) {
			t.Errorf("return array %v, saved before = %v: %#v, want %#v", test.value, test.old, got, test.want)
		}
	}
}

// The fields behind a switch are asked for when its text says that it is on.
func TestACompileSeesTheFieldsBehindASwitchWrittenAsText(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	step := func(nodeType string, parameters map[string]any) workflow.Document {
		return workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Settings: map[string]any{}, ID: "w", Name: "w", Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "step", Name: "Step", Type: nodeType, TypeVersion: workflow.V(1), Parameters: parameters},
		}, Connections: []workflow.Connection{
			{ID: "1", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "start", Port: "main"}, Target: workflow.Endpoint{NodeID: "step", Port: "main"}},
		}}
	}
	table := step("kilasflow.datastore", datastoreRowParams("t", nodes.DatastoreOperationGet, map[string]any{"returnAll": "false", "limitPerInputRow": "2"}))
	ir, err := workflow.Compile(table, registry)
	if err != nil {
		t.Fatal(err)
	}
	if got := ir.Nodes[1].Parameters; got["returnAll"] != false || got["limitPerInputRow"] != 2.0 {
		t.Errorf("a run of Data table reads %v", got)
	}
	if got := table.Nodes[1].Parameters["limitPerInputRow"]; got != "2" {
		t.Errorf("the document now holds %#v", got)
	}
	workflow.KeepOldResults(&table)
	if ir, err = workflow.Compile(table, registry); err != nil || ir.Nodes[1].Parameters["limitPerInputRow"] != "2" {
		t.Errorf("a Data table from before 0.2.0 reads %v, %v", ir.Nodes[1].Parameters, err)
	}

	definition, _ := registry.Get("kilasflow.noOp", workflow.V(1))
	definition.Type = "kilasflow.testSwitch"
	definition.Parameters = []node.PropertyDefinition{
		{Key: "send", Label: "Send", Kind: node.PropertyBoolean, Default: false},
		{Key: "to", Label: "To", Kind: node.PropertyString, Required: true, VisibleWhen: []node.VisibilityCondition{{Key: "send", Equals: true}}},
	}
	if err := registry.Register(definition); err != nil {
		t.Fatal(err)
	}
	for send, refused := range map[any]bool{true: true, "true": true, "false": false, false: false} {
		if _, err := workflow.Compile(step(definition.Type, map[string]any{"send": send}), registry); (err != nil) != refused {
			t.Errorf("send %#v without an address: %v, want it refused = %v", send, err, refused)
		}
	}
}

// Only a step that holds such a text gets the setting: every other one gives what it gave.
func TestOnlyAStepWithATextInASettingKeepsItsOldResults(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		nodeType   string
		parameters map[string]any
		want       bool
	}{
		{"kilasflow.jsCode", nil, false},
		{"kilasflow.set", map[string]any{"options": map[string]any{"dotNotation": false}, "duplicateItem": true}, false},
		{"kilasflow.set", map[string]any{"options": map[string]any{"dotNotation": "false"}}, true},
		{"kilasflow.set", map[string]any{"duplicateItem": "true"}, true},
		{"kilasflow.set", map[string]any{"duplicateCount": map[string]any{"mode": "expression", "value": "{{ 2 }}"}}, true},
		{"kilasflow.set", map[string]any{"assignments": map[string]any{"assignments": []any{map[string]any{"name": "a", "type": "string", "value": "2"}}}}, false},
		{"kilasflow.set", nil, false},
		{"kilasflow.httpTool", map[string]any{"sendBody": true}, false},
		{"kilasflow.httpTool", map[string]any{"sendBody": "true"}, true},
		{"kilasflow.httpRequest", nil, true},
		{"kilasflow.limit", map[string]any{"maxItems": "2"}, true},
		{"kilasflow.limit", map[string]any{"maxItems": 2.0}, false},
		{"kilasflow.noOp", map[string]any{"sendBody": "true"}, false},
	} {
		document := workflow.Document{Nodes: []workflow.Node{{Type: test.nodeType, TypeVersion: workflow.V(1), Parameters: test.parameters}}}
		if workflow.KeepOldResults(&document); workflow.KeepsOldResults(document.Nodes[0].Settings) != test.want {
			t.Errorf("%s with %v keeps its old results = %v, want %v", test.nodeType, test.parameters, !test.want, test.want)
		}
	}
}

// A step that can fail as a whole keeps its bare error item only where it has an error output.
func TestAStepWithAnErrorOutputKeepsItsBareErrorItem(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	for _, nodeType := range []string{"kilasflow.jsCode", "kilasflow.executeCommand", "kilasflow.sendEvent", "kilasflow.airtable", "kilasflow.googleSheets"} {
		definition, found := registry.Get(nodeType, workflow.V(1))
		if !found || !slices.ContainsFunc(definition.SharedSettings, func(setting node.PropertyDefinition) bool { return setting.Key == workflow.OldResultsSetting }) {
			t.Errorf("%s has no setting to switch its old results off", nodeType)
		}
		for onError, want := range map[string]bool{"continueErrorOutput": true, "continueRegularOutput": false} {
			document := workflow.Document{Nodes: []workflow.Node{{Type: nodeType, TypeVersion: workflow.V(1), Settings: map[string]any{"onError": onError}}}}
			if workflow.KeepOldResults(&document); workflow.KeepsOldResults(document.Nodes[0].Settings) != want {
				t.Errorf("%s with %s keeps its old results = %v, want %v", nodeType, onError, !want, want)
			}
		}
	}
}

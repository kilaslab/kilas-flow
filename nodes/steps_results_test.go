package nodes_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// stepText runs a step on inputs written as JSON and answers its first output as JSON.
func stepText(t *testing.T, ir workflow.IRNode, executorID string, inputs map[string]string) (string, error) {
	t.Helper()
	input := workflow.NodeInput{}
	for port, text := range inputs {
		var items []map[string]any
		if err := json.Unmarshal([]byte(text), &items); err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			input[port] = append(input[port], workflow.Item{JSON: item})
		}
	}
	output, err := flowExecutor(t, executorID).Execute(context.Background(), ir, input, engine.Request{})
	if err != nil {
		return "", err
	}
	rows := make([]any, 0, len(output[0]))
	for _, item := range output[0] {
		rows = append(rows, item.JSON)
	}
	text, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(input)
	before := workflow.NodeInput{}
	for port, text := range inputs {
		var items []map[string]any
		_ = json.Unmarshal([]byte(text), &items)
		for _, item := range items {
			before[port] = append(before[port], workflow.Item{JSON: item})
		}
	}
	if unchanged, _ := json.Marshal(before); err != nil || string(after) != string(unchanged) {
		t.Errorf("%s: the step wrote into its input: %s", ir.Type, after)
	}
	return string(text), nil
}

// Steps that gave another result than n8n give n8n's, and a step saved before
// goes on as it did.
func TestStepsGiveTheirNewResultsAndKeepTheOldOnes(t *testing.T) {
	t.Parallel()
	const people = `[{"n":"Zoe"},{"n":"adam"},{"n":"Budi"},{"n":"ADAM"},{"n":"émile"},{"n":"Élan"},{"n":3}]`
	pair := map[string]string{"input1": `[{"id":1,"o":{"a":1,"deep":{"x":1}},"l":[1,2],"k":{"b":1}}]`, "input2": `[{"id":1,"o":{"b":2,"deep":{"y":2}},"l":[3],"k":null}]`}
	const merged, replaced = `[{"id":1,"k":null,"l":[3],"o":{"a":1,"b":2,"deep":{"x":1,"y":2}}}]`, `[{"id":1,"k":null,"l":[3],"o":{"b":2,"deep":{"y":2}}}]`
	address := map[string]string{"main": `[{"name":"Ada","a":{"city":"Bandung","zip":1,"geo":{"lat":1,"lng":2}},"b.c":5}]`}
	text := func(more string) map[string]any {
		return map[string]any{"operation": "extractHtmlContent", "sourceData": "json", "dataPropertyName": "data",
			"extractionValues": extractionRows(map[string]any{"key": "v", "cssSelector": "li" + more})}
	}
	page := map[string]string{"main": `[{"data":"<ul><li>One</li><li>Two</li></ul>"}]`}

	for name, test := range map[string]struct {
		nodeType, executor string
		parameters         map[string]any
		inputs             map[string]string
		now, before        string
	}{
		"sort": {nodes.SortNodeType, nodes.SortExecutorID, map[string]any{"sortFieldsUI": "n"}, map[string]string{"main": people},
			`[{"n":3},{"n":"adam"},{"n":"ADAM"},{"n":"Budi"},{"n":"Zoe"},{"n":"Élan"},{"n":"émile"}]`,
			`[{"n":3},{"n":"ADAM"},{"n":"Budi"},{"n":"Zoe"},{"n":"adam"},{"n":"Élan"},{"n":"émile"}]`},
		"sort, by two": {nodes.SortNodeType, nodes.SortExecutorID, map[string]any{"sortFieldsUI": "n:desc, i:desc"}, map[string]string{"main": `[{"n":"ab","i":1},{"n":"AB","i":2},{"n":"a","i":3}]`},
			`[{"i":2,"n":"AB"},{"i":1,"n":"ab"},{"i":3,"n":"a"}]`, `[{"i":1,"n":"ab"},{"i":3,"n":"a"},{"i":2,"n":"AB"}]`},
		"merge by fields":   {"kilasflow.merge", "core.merge", map[string]any{"mode": nodes.MergeByFields, "fieldsToMatch": "id"}, pair, merged, replaced},
		"merge by position": {"kilasflow.merge", "core.merge", map[string]any{"mode": nodes.MergeByPosition}, pair, merged, replaced},
		"merge all":         {"kilasflow.merge", "core.merge", map[string]any{"mode": nodes.MergeCombineAll}, pair, merged, replaced},
		"merge, input 1 wins": {"kilasflow.merge", "core.merge", map[string]any{"mode": nodes.MergeByFields, "fieldsToMatch": "id", "joinMode": "enrichInput2"},
			map[string]string{"input1": `[{"id":1,"o":{"a":1,"c":1}}]`, "input2": `[{"id":1,"o":{"b":2,"c":2}}]`}, `[{"id":1,"o":{"a":1,"b":2,"c":1}}]`, `[{"id":1,"o":{"a":1,"c":1}}]`},
		"split an object": {nodes.SplitOutNodeType, nodes.SplitOutExecutorID, map[string]any{"fieldToSplitOut": "o"}, map[string]string{"main": `[{"o":{"b":2,"a":{"x":1}}},{"o":"one"},{"o":[7]}]`},
			`[{"x":1},{"o":2},{"o":"one"},{"o":7}]`, `[{"a":{"x":1},"b":2},{"o":"one"},{"o":7}]`},
		"set, selected": {"kilasflow.set", "core.set", map[string]any{"mode": "raw", "jsonOutput": "{}", "include": "selected", "includeFields": "name, a.city, a.geo.lat, b.c, a.none"}, address,
			`[{"a":{"city":"Bandung","geo":{"lat":1}},"b.c":5,"name":"Ada"}]`, `[{"b.c":5,"name":"Ada"}]`},
		"set, selected whole and in part": {"kilasflow.set", "core.set", map[string]any{"mode": "raw", "jsonOutput": "{}", "include": "selected", "includeFields": "a, a.city"}, address,
			`[{"a":{"city":"Bandung","geo":{"lat":1,"lng":2},"zip":1}}]`, `[{"a":{"city":"Bandung","geo":{"lat":1,"lng":2},"zip":1}}]`},
		"set, all but": {"kilasflow.set", "core.set", map[string]any{"mode": "raw", "jsonOutput": "{}", "include": "except", "excludeFields": "a.city, a.geo.lat, b.c, name.x"}, address,
			`[{"a":{"geo":{"lng":2},"zip":1},"name":"Ada"}]`, `[{"a":{"city":"Bandung","geo":{"lat":1,"lng":2},"zip":1},"name":"Ada"}]`},
		"set, without dot notation": {"kilasflow.set", "core.set", map[string]any{"mode": "raw", "jsonOutput": "{}", "include": "selected", "includeFields": "name, a.city", "options": map[string]any{"dotNotation": false}}, address,
			`[{"name":"Ada"}]`, `[{"name":"Ada"}]`},
		"html":              {nodes.HTMLNodeType, nodes.HTMLExecutorID, text(""), page, `[{"v":"One"}]`, `[{"v":"OneTwo"}]`},
		"html, one element": {nodes.HTMLNodeType, nodes.HTMLExecutorID, text(":last-child"), page, `[{"v":"Two"}]`, `[{"v":"Two"}]`},
	} {
		for _, old := range []bool{false, true} {
			ir := flowNode(t, test.nodeType, test.parameters)
			want := test.now
			if old {
				ir.Settings, want = map[string]any{workflow.OldResultsSetting: true}, test.before
			}
			if got, err := stepText(t, ir, test.executor, test.inputs); err != nil || got != want {
				t.Errorf("%s, from before = %v:\n got %s, %v\nwant %s", name, old, got, err, want)
			}
		}
	}

	// n8n's versions up to 1.1 took the text of all elements. The import marks them so.
	ir := flowNode(t, nodes.HTMLNodeType, text(""))
	ir.TypeVersion = workflow.MustTypeVersion("1.1")
	if got, err := stepText(t, ir, nodes.HTMLExecutorID, page); err != nil || got != `[{"v":"OneTwo"}]` {
		t.Errorf("html 1.1 = %s, %v, want the text of both elements", got, err)
	}
}

// The new name of a key may be worked out on each item.
func TestRenameKeysWorksOutTheNewName(t *testing.T) {
	t.Parallel()
	rename := func(current, renamed any) map[string]any {
		return map[string]any{"keys": map[string]any{"key": []any{map[string]any{"currentKey": current, "newKey": renamed}}}}
	}
	expr := map[string]any{"mode": "expression", "value": "{{ $json.lang }}_name"}
	got, err := stepText(t, flowNode(t, nodes.RenameKeysNodeType, rename("name", expr)), nodes.RenameKeysExecutorID,
		map[string]string{"main": `[{"lang":"id","name":"Ada"},{"lang":"en","name":"Grace"}]`})
	if want := `[{"id_name":"Ada","lang":"id"},{"en_name":"Grace","lang":"en"}]`; err != nil || got != want {
		t.Errorf("renamed = %s, %v, want %s", got, err, want)
	}
	expr = map[string]any{"mode": "expression", "value": "{{ $json.nope }}"}
	if _, err = stepText(t, flowNode(t, nodes.RenameKeysNodeType, rename("name", expr)), nodes.RenameKeysExecutorID,
		map[string]string{"main": `[{"name":"Ada"}]`}); err == nil || !strings.Contains(err.Error(), `the new name of "name" came to nothing for item 1`) {
		t.Errorf("error = %v, want the empty name told", err)
	}
}

// A name of a field that is an expression where none is worked out, or a fixed text
// with braces in it, is refused before the workflow runs, and says what to do.
func TestNamesThatNoFieldHasAreRefused(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	rename := func(current, renamed string) map[string]any {
		return map[string]any{"keys": map[string]any{"key": []any{map[string]any{"currentKey": current, "newKey": renamed}}}}
	}
	for name, test := range map[string]struct {
		nodeType   string
		parameters map[string]any
		want       string
	}{
		"aggregate":  {nodes.AggregateNodeType, map[string]any{"aggregate": "aggregateAllItemData", "destinationFieldName": "{{ $json.a }}"}, `"Put output in field" holds "{{ $json.a }}" as plain text: switch it to Expression`},
		"split out":  {nodes.SplitOutNodeType, map[string]any{"fieldToSplitOut": "l", "destinationFieldName": "{{ $json.a }}"}, `"Destination field name" holds "{{ $json.a }}" as plain text: switch it to Expression`},
		"rename":     {nodes.RenameKeysNodeType, rename("{{ $json.a }}", "b"), `"A key to rename" takes the names of fields, not an expression: write a`},
		"rename to":  {nodes.RenameKeysNodeType, rename("a", "{{ $json.b }}"), `"New key name" holds "{{ $json.b }}" as plain text: switch it to Expression`},
		"rename, ok": {nodes.RenameKeysNodeType, rename("a", "b"), ""},
	} {
		definition, _ := registry.Get(test.nodeType, workflow.V(1))
		err := definition.ValidateNew(workflow.Node{Parameters: test.parameters})
		if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(strings.ReplaceAll(err.Error(), `\"`, `"`), test.want)) {
			t.Errorf("%s: error = %v, want %q", name, err, test.want)
		}
	}
}

// A workflow from before such a name was refused runs on, and the run says which
// fields it goes without.
func TestASplitWithoutTheFieldsItNamesSaysSo(t *testing.T) {
	t.Parallel()
	var told []string
	for _, include := range []string{"selectedOtherFields", "noOtherFields"} {
		_, err := flowExecutor(t, nodes.SplitOutExecutorID).Execute(context.Background(), flowNode(t, nodes.SplitOutNodeType, map[string]any{
			"fieldToSplitOut": "l", "include": include, "fieldsToInclude": map[string]any{"mode": "expression", "value": "{{ $json.name }}"},
		}), workflow.NodeInput{"main": {{JSON: map[string]any{"l": []any{"a"}, "name": "Ada"}}}}, engine.Request{Events: func(event engine.NodeEvent) { told = append(told, string(event.Detail)) }})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(told) != 1 || !strings.Contains(told[0], "switch it to Fixed and write name") {
		t.Errorf("the run says %q, want the names to write, once", told)
	}
}

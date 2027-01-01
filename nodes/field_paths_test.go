package nodes_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A name that goes into a list, or is written in brackets as an expression does.
// Steps read nothing there, and Edit Fields made a field called "choices[0]".
func TestStepsReadAndWriteNamesInBrackets(t *testing.T) {
	t.Parallel()
	order := `{"id":1,"lines":[{"sku":"a","qty":2},{"sku":"b","qty":5}],"How are we?":"Good. Thanks","Price [USD]":3,"No. HP":"08"}`
	set := func(include, names string, rows ...any) map[string]any {
		assignments := []any{}
		for at := 0; at < len(rows); at += 2 {
			assignments = append(assignments, map[string]any{"name": rows[at], "value": rows[at+1]})
		}
		return map[string]any{"include": include, "includeFields": names, "excludeFields": names, "assignments": map[string]any{"assignments": assignments}}
	}
	for name, step := range map[string]struct {
		kind, input string
		parameters  map[string]any
		want        string
		old         bool
	}{
		"aggregate": {kind: "aggregate", input: order, parameters: map[string]any{"fieldsToAggregate": "lines[1].sku,['How are we?'],lines.0.qty"},
			want: `{"How are we?":["Good. Thanks"],"qty":[2],"sku":["b"]}`},
		"a dot in the name":  {kind: "aggregate", input: order, parameters: map[string]any{"fieldsToAggregate": `["No. HP"]`}, want: `{"No. HP":["08"]}`},
		"brackets of a name": {kind: "aggregate", input: order, parameters: map[string]any{"fieldsToAggregate": "Price [USD]"}, want: `{"Price [USD]":[3]}`},
		"split out":          {kind: "splitOut", input: `{"a":[{"b":[1]}]}`, parameters: map[string]any{"fieldToSplitOut": "$json['a'][0].b", "destinationFieldName": "n"}, want: `{"n":1}`},
		"rename": {kind: "renameKeys", input: order, parameters: map[string]any{"keys": map[string]any{"key": []any{map[string]any{"currentKey": "['How are we?']", "newKey": "a"}, map[string]any{"currentKey": "lines[0].sku", "newKey": "sku"}}}},
			want: `{"No. HP":"08","Price [USD]":3,"a":"Good. Thanks","id":1,"lines":[{"qty":2},{"qty":5,"sku":"b"}],"sku":"a"}`},
		"write":             {kind: "set", input: `{}`, parameters: set("none", "", "choices[0].message.content", "Hi", "choices[0].message.role", "ai", "list[2]", "c", "['a.b']", "d", "n.0", "e"), want: `{"a.b":"d","choices":[{"message":{"content":"Hi","role":"ai"}}],"list":[null,null,"c"],"n":["e"]}`},
		"write into one":    {kind: "set", input: order, parameters: set("selected", "lines", "lines[1].qty", "9", "lines.0.sku", "z"), want: `{"lines":[{"qty":2,"sku":"z"},{"qty":"9","sku":"b"}]}`},
		"write over a text": {kind: "set", input: `{"a":"x","b":[1]}`, parameters: set("all", "", "a[0]", "y", "b.c", "z"), want: `{"a":["y"],"b":{"c":"z"}}`},
		"write no list":     {kind: "set", input: `{}`, parameters: set("none", "", "Price [USD]", "1", "Size [3]", "2"), want: `{"Price [USD]":"1","Size [3]":"2"}`},
		"write, old":        {kind: "set", input: `{}`, parameters: set("none", "", "choices[0].id", "Hi"), want: `{"choices[0]":{"id":"Hi"}}`, old: true},
		"keep some":         {kind: "set", input: order, parameters: set("selected", "lines[1].qty,lines[0].sku", "x", "1"), want: `{"lines":[{"sku":"a"},{"qty":5}],"x":"1"}`},
		"leave some out":    {kind: "set", input: order, parameters: set("except", "lines[1].qty,lines[0],id,No. HP", "x", "1"), want: `{"How are we?":"Good. Thanks","Price [USD]":3,"lines":[null,{"sku":"b"}],"x":"1"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var item workflow.Item
			if err := json.Unmarshal([]byte(step.input), &item.JSON); err != nil {
				t.Fatal(err)
			}
			node := flowNode(t, "kilasflow."+step.kind, step.parameters)
			node.Settings = map[string]any{workflow.OldResultsSetting: step.old}
			output, err := flowExecutor(t, "core."+step.kind).Execute(context.Background(), node, workflow.NodeInput{"main": {item}}, engine.Request{})
			if err != nil || len(output[0]) != 1 {
				t.Fatalf("output = %v, %v", output, err)
			}
			got, _ := json.Marshal(output[0][0].JSON)
			if string(got) != step.want {
				t.Errorf("output = %s, want %s", got, step.want)
			}
			if kept, _ := json.Marshal(item.JSON); !sameJSON(t, string(kept), step.input) {
				t.Errorf("the item that came in is %s now", kept)
			}
		})
	}

	// The name can come from data, and so can the length of the list it asks for.
	node := flowNode(t, "kilasflow.set", set("none", "", "list[99999999]", "x"))
	_, err := flowExecutor(t, "core.set").Execute(context.Background(), node, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "can reach up to 999") {
		t.Errorf("a far place: %v", err)
	}
}

func sameJSON(t *testing.T, left, right string) bool {
	t.Helper()
	var values [2]any
	for at, text := range []string{left, right} {
		if err := json.Unmarshal([]byte(text), &values[at]); err != nil {
			t.Fatal(err)
		}
	}
	one, _ := json.Marshal(values[0])
	other, _ := json.Marshal(values[1])
	return string(one) == string(other)
}

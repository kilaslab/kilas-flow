package nodes_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The settings of the nodes that shape items, by what they do to a few. What an
// imported step gives is held to n8n's own answers, in internal/interop/n8n.

// shapeCase is a step with its settings, and what it gives for the items: as
// JSON, or after "error:" a part of the message it stops with.
type shapeCase struct {
	parameters string
	want       string
}

func runShapeCases(t *testing.T, nodeType, executorID string, items []string, cases map[string]shapeCase) {
	t.Helper()
	input := workflow.NodeInput{}
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	definition, found := registry.Lookup(nodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodeType)
	}
	for index, text := range items {
		var rows []map[string]any
		if err := json.Unmarshal([]byte(text), &rows); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			port := definition.Inputs[index].Name
			input[port] = append(input[port], workflow.Item{JSON: row})
		}
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			var parameters map[string]any
			if err := json.Unmarshal([]byte(test.parameters), &parameters); err != nil {
				t.Fatal(err)
			}
			wanted, stops := strings.CutPrefix(test.want, "error:")
			err := definition.Validate(workflow.Node{Parameters: parameters})
			var output workflow.NodeOutput
			if err == nil {
				output, err = flowExecutor(t, executorID).Execute(context.Background(), flowNode(t, nodeType, parameters), input, engine.Request{})
			}
			if stops {
				if err == nil || !strings.Contains(err.Error(), wanted) {
					t.Errorf("error = %v, want %q", err, wanted)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			rows := make([]any, 0, len(output[0]))
			for _, item := range output[0] {
				rows = append(rows, item.JSON)
			}
			encoded, err := json.Marshal(rows)
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			if json.Unmarshal(encoded, &got) != nil || json.Unmarshal([]byte(wanted), &want) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got  %s\nwant %s", encoded, wanted)
			}
		})
	}
}

func TestAggregateSettings(t *testing.T) {
	t.Parallel()
	runShapeCases(t, nodes.AggregateNodeType, nodes.AggregateExecutorID,
		[]string{`[{"a":1,"b":{"c":"x"},"l":[1,[2]]},{"a":null,"b":{"c":""},"l":[]},{"l":"q","No. HP":"08"}]`}, map[string]shapeCase{
			"as it always was":        {`{"fieldsToAggregate":"a, b.c, l"}`, `[{"a":[1],"c":["x",""],"l":[[1,[2]],[],"q"]}]`},
			"names":                   {`{"fieldsToAggregate":"a, b.c, l","outputNames":"first,,in.side"}`, `[{"first":[1],"c":["x",""],"in":{"side":[[1,[2]],[],"q"]}}]`},
			"more names than fields":  {`{"fieldsToAggregate":"a","outputNames":"x,y"}`, `[{"x":[1]}]`},
			"one name twice":          {`{"fieldsToAggregate":"a,l","outputNames":"x,x"}`, `error:two lists are called "x"`},
			"another field's name":    {`{"fieldsToAggregate":"a,l","outputNames":",a"}`, `error:two lists are called "a"`},
			"a column with a dot":     {`{"fieldsToAggregate":"No. HP"}`, `[{"No. HP":["08"]}]`},
			"merged lists":            {`{"fieldsToAggregate":"l","mergeLists":true}`, `[{"l":[1,[2],"q"]}]`},
			"missing values":          {`{"fieldsToAggregate":"a,b.c","keepMissing":true}`, `[{"a":[1,null,null],"c":["x","",null]}]`},
			"no dot notation":         {`{"fieldsToAggregate":"b.c,No. HP","outputNames":"x.y","dotNotation":false}`, `[{"x.y":[],"No. HP":["08"]}]`},
			"some fields of an item":  {`{"aggregate":"aggregateAllItemData","itemFields":"selectedFields","itemFieldNames":"a, No. HP"}`, `[{"data":[{"a":1},{"a":null},{"No. HP":"08"}]}]`},
			"all but some":            {`{"aggregate":"aggregateAllItemData","itemFields":"allFieldsExcept","itemFieldNames":"b,l,No. HP","destinationFieldName":"rows"}`, `[{"rows":[{"a":1},{"a":null}]}]`},
			"some fields, none named": {`{"aggregate":"aggregateAllItemData","itemFields":"selectedFields"}`, `error:at least one field name`},
			"an unknown choice":       {`{"aggregate":"aggregateAllItemData","itemFields":"most"}`, `error:"most" is not supported`},
		})
}

// Files of one name are all there, each under a name of its own, and the files
// stay out unless they are asked for.
func TestAggregateIncludesTheFilesOfAllItems(t *testing.T) {
	t.Parallel()
	file := func(id string) workflow.BinaryRef { return workflow.BinaryRef{ID: id} }
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"a": 1.0}, Binary: map[string]workflow.BinaryRef{"data": file("one"), "data_1": file("two")}},
		{JSON: map[string]any{"a": 2.0}},
		{JSON: map[string]any{"a": 3.0}, Binary: map[string]workflow.BinaryRef{"data": file("three")}},
		{JSON: map[string]any{"a": 4.0}, Binary: map[string]workflow.BinaryRef{"data": file("four"), "photo": file("five")}},
	}}
	for _, parameters := range []map[string]any{{"aggregate": "aggregateAllItemData"}, {"fieldsToAggregate": "a"}} {
		for include, want := range map[bool]map[string]workflow.BinaryRef{
			false: nil,
			true:  {"data": file("one"), "data_1": file("two"), "data_2": file("three"), "data_3": file("four"), "photo": file("five")},
		} {
			parameters["includeFiles"] = include
			output, err := flowExecutor(t, nodes.AggregateExecutorID).Execute(context.Background(), flowNode(t, nodes.AggregateNodeType, parameters), input, engine.Request{})
			if err != nil {
				t.Fatal(err)
			}
			if got := output[0][0].Binary; !reflect.DeepEqual(got, want) {
				t.Errorf("%v: files = %v, want %v", parameters, got, want)
			}
		}
	}
}

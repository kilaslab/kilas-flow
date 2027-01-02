package nodes_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A spreadsheet's column may have a dot, a comma or a colon in its name, or a space at
// its end. The steps that take a field's name read that column, and otherwise a path
// into an object or the next name of a list.
func TestStepsReadColumnsWithOddNames(t *testing.T) {
	t.Parallel()

	rows := func(texts ...string) []workflow.Item {
		items := make([]workflow.Item, len(texts))
		for index, text := range texts {
			if err := json.Unmarshal([]byte(text), &items[index].JSON); err != nil {
				t.Fatal(err)
			}
		}
		return items
	}
	customers := workflow.NodeInput{"main": rows(`{"No. HP":"0812","Jml.":2}`, `{"No. HP":"0813","Jml.":10}`, `{"No. HP":"0812","Jml.":9}`)}
	names := rows(`{"No. HP":"0813","name":"Ani"}`)
	both := workflow.NodeInput{"input1": customers["main"], "input2": names}
	lists := workflow.NodeInput{"main": rows(`{"No. HP":"0812","Isi 1.0":["a","b"]}`)}
	people := workflow.NodeInput{"main": rows(`{"id":1,"n ":2,"Place, date of birth":"Solo, 1 May","Start: time":"08"}`, `{"id":2,"n ":1,"Place, date of birth":"Bogor, 2 May","Start: time":"07"}`)}
	birth := `"Place, date of birth"`
	nested := workflow.NodeInput{"main": rows(`{"order":{"total":10}}`, `{"order":{"total":9}}`)}

	for name, step := range map[string]struct {
		kind       string
		input      workflow.NodeInput
		parameters map[string]any
		want       string
	}{
		"remove duplicates": {"removeDuplicates", customers, map[string]any{"compare": "selectedFields", "fieldsToCompare": "No. HP"},
			`[[{"Jml.":2,"No. HP":"0812"},{"Jml.":10,"No. HP":"0813"}]]`},
		"sort": {"sort", customers, map[string]any{"sortFieldsUI": "Jml.:desc"},
			`[[{"Jml.":10,"No. HP":"0813"},{"Jml.":9,"No. HP":"0812"},{"Jml.":2,"No. HP":"0812"}]]`},
		"sort by a path": {"sort", nested, map[string]any{"sortFieldsUI": "order.total"},
			`[[{"order":{"total":9}},{"order":{"total":10}}]]`},
		"summarize": {"summarize", customers, map[string]any{"fieldsToSplitBy": "No. HP",
			"fieldsToSummarize": map[string]any{"values": []any{map[string]any{"aggregation": "sum", "field": "Jml."}}}},
			`[[{"No__HP":"0812","sum_Jml_":11},{"No__HP":"0813","sum_Jml_":10}]]`},
		"summarize a path": {"summarize", nested, map[string]any{
			"fieldsToSummarize": map[string]any{"values": []any{map[string]any{"aggregation": "sum", "field": "order.total"}}}},
			`[[{"sum_order_total":19}]]`},
		"aggregate": {"aggregate", customers, map[string]any{"aggregate": "aggregateIndividualFields", "fieldsToAggregate": "No. HP"},
			`[[{"No. HP":["0812","0813","0812"]}]]`},
		"split out": {"splitOut", lists, map[string]any{"fieldToSplitOut": "Isi 1.0", "include": "selectedOtherFields", "fieldsToInclude": "No. HP"},
			`[[{"Isi 1.0":"a","No. HP":"0812"},{"Isi 1.0":"b","No. HP":"0812"}]]`},
		"a comma": {"removeDuplicates", people, map[string]any{"compare": "selectedFields", "fieldsToCompare": "Place, date of birth"},
			`[[{"Place, date of birth":"Solo, 1 May","Start: time":"08","id":1,"n ":2},{"Place, date of birth":"Bogor, 2 May","Start: time":"07","id":2,"n ":1}]]`},
		"a comma in a list": {"set", people, map[string]any{"include": "selected", "includeFields": "id, Place, date of birth,n", "assignments": map[string]any{"x": "1"}},
			`[[{` + birth + `:"Solo, 1 May","id":1,"n ":2,"x":"1"},{` + birth + `:"Bogor, 2 May","id":2,"n ":1,"x":"1"}]]`},
		"a comma left out": {"set", people, map[string]any{"include": "except", "excludeFields": "Start: time,Place, date of birth", "assignments": map[string]any{"x": "1"}},
			`[[{"id":1,"n ":2,"x":"1"},{"id":2,"n ":1,"x":"1"}]]`},
		"sort by a comma": {"sort", people, map[string]any{"sortFieldsUI": "Place, date of birth:asc, id"},
			`[[{"Place, date of birth":"Bogor, 2 May","Start: time":"07","id":2,"n ":1},{"Place, date of birth":"Solo, 1 May","Start: time":"08","id":1,"n ":2}]]`},
		"sort by a colon": {"sort", people, map[string]any{"sortFieldsUI": "Start: time"},
			`[[{"Place, date of birth":"Bogor, 2 May","Start: time":"07","id":2,"n ":1},{"Place, date of birth":"Solo, 1 May","Start: time":"08","id":1,"n ":2}]]`},
		"sort by a space, descending": {"sort", workflow.NodeInput{"main": rows(`{"n ":1}`, `{"n ":2}`)}, map[string]any{"sortFieldsUI": "n : desc"},
			`[[{"n ":2},{"n ":1}]]`},
		"two names": {"aggregate", people, map[string]any{"aggregate": "aggregateIndividualFields", "fieldsToAggregate": "id,Start: time"},
			`[[{"Start: time":["08","07"],"id":[1,2]}]]`},
		"rename a space": {"renameKeys", workflow.NodeInput{"main": rows(`{"n ":1}`)}, map[string]any{"keys": map[string]any{"key": []any{map[string]any{"currentKey": "n ", "newKey": "m"}}}},
			`[[{"m":1}]]`},
		"two fields and one of both names": {"aggregate", workflow.NodeInput{"main": rows(`{"b":1,"a, b":9}`, `{"a":2,"a, b":9}`)}, map[string]any{"aggregate": "aggregateIndividualFields", "fieldsToAggregate": "a, b"},
			`[[{"a":[2],"b":[1]}]]`},
		"another name that is nowhere": {"aggregate", workflow.NodeInput{"main": rows(`{"a":1,"b":2,"a, b":9}`)}, map[string]any{"aggregate": "aggregateIndividualFields", "fieldsToAggregate": "c, a, b"},
			`[[{"a":[1],"b":[2],"c":[]}]]`},
		"a space in some rows": {"removeDuplicates", workflow.NodeInput{"main": rows(`{"n ":"C"}`, `{"n":"A"}`, `{"n":"B"}`)}, map[string]any{"compare": "selectedFields", "fieldsToCompare": "n"},
			`[[{"n ":"C"},{"n":"A"},{"n":"B"}]]`},
		"merge": {"merge", both, map[string]any{"mode": "combineByFields", "fieldsToMatch": "No. HP", "joinMode": "keepMatches"},
			`[[{"Jml.":10,"No. HP":"0813","name":"Ani"}]]`},
		"compare": {"compareDatasets", workflow.NodeInput{"input1": names, "input2": rows(`{"No. HP":"0813","name":"Ani"}`)},
			map[string]any{"mergeByFields": map[string]any{"values": []any{map[string]any{"field1": "No. HP", "field2": "No. HP"}}}},
			`[[],[{"No. HP":"0813","name":"Ani"}],[],[]]`},
		"compare differing": {"compareDatasets", workflow.NodeInput{"input1": names, "input2": rows(`{"No. HP":"0813","name":"Budi"}`)},
			map[string]any{"mergeByFields": map[string]any{"values": []any{map[string]any{"field1": "No. HP", "field2": "No. HP"}}}},
			`[[],[],[{"different":{"name":{"inputA":"Ani","inputB":"Budi"}},"keys":{"No. HP":"0813"},"same":{}}],[]]`},
		"rename": {"renameKeys", workflow.NodeInput{"main": names}, map[string]any{"keys": map[string]any{"key": []any{map[string]any{"currentKey": "No. HP", "newKey": "phone"}}}},
			`[[{"name":"Ani","phone":"0813"}]]`},
		"edit fields": {"set", workflow.NodeInput{"main": names}, map[string]any{"include": "all", "assignments": map[string]any{"No. HP": "0899", "a.b": "c"}},
			`[[{"No. HP":"0899","a":{"b":"c"},"name":"Ani"}]]`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			output, err := flowExecutor(t, "core."+step.kind).Execute(context.Background(),
				flowNode(t, "kilasflow."+step.kind, step.parameters), step.input, engine.Request{})
			if err != nil {
				t.Fatal(err)
			}
			got := make([][]map[string]any, len(output))
			for port, items := range output {
				got[port] = []map[string]any{}
				for _, item := range items {
					got[port] = append(got[port], item.JSON)
				}
			}
			text, err := json.Marshal(got)
			if err != nil || string(text) != step.want {
				t.Fatalf("output = %s, %v, want %s", text, err, step.want)
			}
		})
	}
}

// A box whose names are read with refuseExpression has to say that it holds names,
// or the editor writes an expression into it when a field is dragged there.
func TestBoxesOfFieldNamesSaySo(t *testing.T) {
	registry := aiRegistry(t)
	for path, want := range map[string]node.FieldNames{
		"kilasflow.aggregate/fieldsToAggregate":          node.FieldNamesList,
		"kilasflow.splitOut/fieldToSplitOut":             node.FieldNamesList,
		"kilasflow.splitOut/fieldsToInclude":             node.FieldNamesList,
		"kilasflow.sort/sortFieldsUI":                    node.FieldNamesList,
		"kilasflow.summarize/fieldsToSummarize/field":    node.FieldNamesOne,
		"kilasflow.summarize/fieldsToSplitBy":            node.FieldNamesList,
		"kilasflow.removeDuplicates/fieldsToExclude":     node.FieldNamesList,
		"kilasflow.removeDuplicates/fieldsToCompare":     node.FieldNamesList,
		"kilasflow.merge/fieldsToMatch":                  node.FieldNamesList,
		"kilasflow.compareDatasets/mergeByFields/field1": node.FieldNamesOne,
		"kilasflow.compareDatasets/mergeByFields/field2": node.FieldNamesOne,
		"kilasflow.compareDatasets/options/skipFields":   node.FieldNamesList,
		"kilasflow.renameKeys/keys/currentKey":           node.FieldNamesOne,
		"kilasflow.convertToFile/options/columns":        node.FieldNamesList,
		"kilasflow.set/includeFields":                    node.FieldNamesList,
		"kilasflow.set/excludeFields":                    node.FieldNamesList,
	} {
		keys := strings.Split(path, "/")
		definition, found := registry.Get(keys[0], workflow.V(1))
		if !found {
			t.Errorf("there is no %s", keys[0])
			continue
		}
		fields, holds := definition.Parameters, node.FieldNames("")
		for _, key := range keys[1:] {
			at := slices.IndexFunc(fields, func(field node.PropertyDefinition) bool { return field.Key == key })
			if at < 0 {
				t.Errorf("%s: there is no %s", path, key)
				break
			}
			if options := fields[at].TypeOptions; options != nil {
				holds = options.FieldNames
			}
			fields = fields[at].Fields
			for _, group := range definition.Parameters {
				if group.Key == key && len(group.Groups) > 0 {
					fields = group.Groups[0].Fields
				}
			}
		}
		if holds != want {
			t.Errorf("%s holds the names of fields as %q, want %q", path, holds, want)
		}
	}
}

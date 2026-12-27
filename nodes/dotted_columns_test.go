package nodes_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A spreadsheet's column may have a dot in its name. The steps that take a field's
// name read that column, and a path into an object where no column is called so.
func TestStepsReadAColumnWithADotInItsName(t *testing.T) {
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
			`[[{"No. HP":"0812","sum_Jml.":11},{"No. HP":"0813","sum_Jml.":10}]]`},
		"summarize a path": {"summarize", nested, map[string]any{
			"fieldsToSummarize": map[string]any{"values": []any{map[string]any{"aggregation": "sum", "field": "order.total"}}}},
			`[[{"sum_total":19}]]`},
		"aggregate": {"aggregate", customers, map[string]any{"aggregate": "aggregateIndividualFields", "fieldsToAggregate": "No. HP"},
			`[[{"No. HP":["0812","0813","0812"]}]]`},
		"split out": {"splitOut", lists, map[string]any{"fieldToSplitOut": "Isi 1.0", "include": "selectedOtherFields", "fieldsToInclude": "No. HP"},
			`[[{"Isi 1.0":"a","No. HP":"0812"},{"Isi 1.0":"b","No. HP":"0812"}]]`},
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

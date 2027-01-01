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

// A step that takes the name of a field reads it once for all of the items. A field
// dragged into it arrives as {{ $json.id }}, which names none: Remove Duplicates then
// kept one item of all, and Summarize made one group. A new workflow is refused with
// what to write; one already active stops only with items to lose.
func TestAnExpressionIsNoFieldName(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatal(err)
	}

	marked := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	id := marked("{{ $json.id }}")
	count := map[string]any{"values": []any{map[string]any{"aggregation": "count", "field": "id"}}}
	pair := func(name any) map[string]any {
		return map[string]any{"values": []any{map[string]any{"field1": "id", "field2": name}}}
	}
	const fixed = "takes the names of fields, not an expression: switch it to Fixed and write "

	for name, step := range map[string]struct {
		kind       string
		parameters map[string]any
		// refused is what a new workflow is told, stops what a run of one already
		// active says with two items. Never means that it is not let in at all.
		refused, stops string
		never          bool
	}{
		"compare":                {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": id}, `"Fields to compare" ` + fixed + "id", `"Fields to compare" ` + fixed + "id", false},
		"compare as text":        {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": "{{ $json.id }}"}, "not an expression: write id", "not an expression: write id", false},
		"compare a column":       {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": marked(`{{ $json["No. HP"] }}`)}, fixed + "No. HP", fixed + "No. HP", false},
		"compare two":            {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": marked(`{{ $json.id }} {{ $json.order.total }}`)}, fixed + "id, order.total", fixed + "id, order.total", false},
		"compare one of each":    {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": marked("n, {{ $json.id }}")}, fixed + "n, id", fixed + "n, id", false},
		"compare a plain word":   {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": marked(" id ")}, fixed + "id", fixed + "id", false},
		"compare computed":       {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": marked("{{ $json.id.toLowerCase() }}")}, fixed + "the name itself, such as id", fixed + "the name itself", false},
		"compare nothing":        {"removeDuplicates", map[string]any{"compare": "selectedFields"}, "comparing selected fields needs at least one field name", "at least one field name", false},
		"compare what is not":    {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": "idd, e-mail"}, "", "no item has a field called idd or e-mail", false},
		"compare what some have": {"removeDuplicates", map[string]any{"compare": "selectedFields", "fieldsToCompare": "idd, id"}, "", "", false},
		"except":                 {"removeDuplicates", map[string]any{"compare": "allFieldsExcept", "fieldsToExclude": id}, `"Fields to exclude" ` + fixed + "id", `"Fields to exclude" ` + fixed + "id", false},
		"except nothing":         {"removeDuplicates", map[string]any{"compare": "allFieldsExcept"}, "", "", false},
		"all fields":             {"removeDuplicates", map[string]any{"fieldsToCompare": id}, "", "", false},
		"split by":               {"summarize", map[string]any{"fieldsToSummarize": count, "fieldsToSplitBy": id}, `"Fields to split by" ` + fixed + "id", `"Fields to split by" ` + fixed + "id", false},
		"no split":               {"summarize", map[string]any{"fieldsToSummarize": count}, "", "", false},
		"summarize": {"summarize", map[string]any{"fieldsToSummarize": map[string]any{"values": []any{map[string]any{"aggregation": "sum", "field": id}}}},
			`"The field of a summary" ` + fixed + "id", "", true},
		"sort":            {"sort", map[string]any{"sortFieldsUI": id}, `"Fields to sort by" ` + fixed + "id", "", true},
		"sort as text":    {"sort", map[string]any{"type": "simple", "sortFieldsUI": "{{ $json.id }}"}, `"Fields to sort by" takes the names of fields, not an expression: write id`, "", false},
		"sort, reversed":  {"sort", map[string]any{"sortFieldsUI": marked("{{ $json.id }}:desc")}, `"Fields to sort by" ` + fixed + "id:desc", "", true},
		"shuffle":         {"sort", map[string]any{"type": "random", "sortFieldsUI": id}, "", "", false},
		"aggregate":       {"aggregate", map[string]any{"fieldsToAggregate": id}, `"Fields to aggregate" ` + fixed + "id", "", true},
		"aggregate all":   {"aggregate", map[string]any{"aggregate": "aggregateAllItemData", "fieldsToAggregate": id}, "", "", false},
		"split out":       {"splitOut", map[string]any{"fieldToSplitOut": id}, `"Fields to split out" ` + fixed + "id", "", true},
		"merge":           {"merge", map[string]any{"mode": "combineByFields", "fieldsToMatch": id}, `"Fields to match" ` + fixed + "id", "", true},
		"merge as text":   {"merge", map[string]any{"mode": "combineByFields", "fieldsToMatch": "{{ $json.id }}"}, `"Fields to match" takes the names of fields, not an expression: write id`, "", false},
		"append":          {"merge", map[string]any{"mode": "append", "fieldsToMatch": "{{ $json.id }}"}, "", "", false},
		"compare sets":    {"compareDatasets", map[string]any{"mergeByFields": pair(id)}, `"A field to match" ` + fixed + "id", "", true},
		"sets as text":    {"compareDatasets", map[string]any{"mergeByFields": pair("{{ $json.id }}")}, `"A field to match" takes the names of fields, not an expression: write id`, "", false},
		"skip in sets":    {"compareDatasets", map[string]any{"mergeByFields": pair("id"), "options": map[string]any{"skipFields": id}}, `"Fields to skip comparing" ` + fixed + "id", "", false},
		"rename":          {"renameKeys", map[string]any{"keys": map[string]any{"key": []any{map[string]any{"currentKey": id, "newKey": "n"}}}}, `"A key to rename" ` + fixed + "id", "", true},
		"rename computed": {"renameKeys", map[string]any{"keys": map[string]any{"key": []any{map[string]any{"currentKey": "id", "newKey": "n"}}}}, "", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			document := wired([]workflow.Node{plainNode("start", "kilasflow.manual", nil), plainNode("step", "kilasflow."+step.kind, step.parameters)}, "start>step")
			if step.kind == "merge" || step.kind == "compareDatasets" {
				second := document.Connections[0]
				second.ID = "second"
				document.Connections[0].Target.Port, second.Target.Port = "input1", "input2"
				document.Connections = append(document.Connections, second)
			}
			said := func(when string, err error, want string) {
				t.Helper()
				if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
					t.Errorf("%s: %v, want %q", when, err, want)
				}
			}
			_, err := workflow.Compile(document, catalog)
			said("a new workflow", err, step.refused)
			_, err = workflow.CompileAdmitted(document, catalog)
			if step.never {
				said("an active workflow", err, step.refused)
				return
			}
			said("an active workflow", err, "")
			if step.kind == "merge" || step.kind == "compareDatasets" {
				return
			}
			for _, items := range []int{1, 2} {
				input := make([]workflow.Item, items)
				for index := range input {
					input[index] = workflow.Item{JSON: map[string]any{"id": float64(index), "n": 1.0}}
				}
				saved := flowNode(t, "kilasflow."+step.kind, step.parameters)
				saved.Settings = map[string]any{workflow.OldResultsSetting: true}
				output, err := flowExecutor(t, "core."+step.kind).Execute(context.Background(), saved, workflow.NodeInput{"main": input}, engine.Request{})
				if items == 1 {
					said("one item", err, "")
				} else {
					said("two items", err, step.stops)
				}
				if err == nil && step.kind == "removeDuplicates" && len(output[0]) != items {
					t.Errorf("%d of %d items were kept", len(output[0]), items)
				}
			}
		})
	}
}

// Two steps that found nothing and always give an item are two empty items once they
// are put together. That is one, as before, and no reason to stop.
func TestItemsThatAreAllTheSameAreOne(t *testing.T) {
	t.Parallel()

	name := map[string]any{"mode": "expression", "value": "{{ $json.phone }}"}
	count := map[string]any{"values": []any{map[string]any{"aggregation": "count", "field": "id"}}}
	for kind, parameters := range map[string][]map[string]any{
		"removeDuplicates": {{"compare": "selectedFields", "fieldsToCompare": "phone"}, {"compare": "selectedFields", "fieldsToCompare": name}},
		"summarize":        {{"fieldsToSummarize": count, "fieldsToSplitBy": name}},
	} {
		for _, step := range parameters {
			for _, item := range []map[string]any{{}, {"id": 1.0}} {
				output, err := flowExecutor(t, "core."+kind).Execute(context.Background(), flowNode(t, "kilasflow."+kind, step),
					workflow.NodeInput{"main": {{JSON: item}, {JSON: item}}}, engine.Request{})
				if err != nil || len(output[0]) != 1 {
					t.Errorf("%s %v on two of %v: %v, %v, want one item", kind, step, item, output, err)
				}
			}
		}
	}
}

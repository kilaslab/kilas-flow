package n8n_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The editor stores a Switch's rules and a Summarize's fields as rows under
// "values"; an import, and a workflow from before, as a bare list. Both are the
// same workflow to n8n.
func TestRowsExportTheSameHoweverTheyAreStored(t *testing.T) {
	t.Parallel()
	rules := []any{map[string]any{"outputKey": "gold", "conditions": map[string]any{
		"combinator": "and",
		"conditions": []any{map[string]any{"leftValue": "a", "operator": map[string]any{"type": "string", "operation": "equals"}, "rightValue": "b"}},
	}}}
	fields := []any{map[string]any{"aggregation": "sum", "field": "total"}}
	export := func(switchRules, summaryFields any) (any, any) {
		document := workflow.Document{SchemaVersion: 1, Name: "Rows", Nodes: []workflow.Node{
			{ID: "s", Name: "Switch", Type: "kilasflow.switch", TypeVersion: workflow.V(1), Parameters: map[string]any{"rules": switchRules}},
			{ID: "u", Name: "Summarize", Type: "kilasflow.summarize", TypeVersion: workflow.V(1), Parameters: map[string]any{"fieldsToSummarize": summaryFields}},
		}}
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		written := map[string]map[string]any{}
		for _, entry := range exported.Document.Nodes {
			written[entry.Name] = entry.Parameters
		}
		return written["Switch"]["rules"], written["Summarize"]["fieldsToSummarize"]
	}
	bareRules, bareFields := export(rules, fields)
	rowRules, rowFields := export(map[string]any{"values": rules}, map[string]any{"values": fields})
	if !reflect.DeepEqual(bareRules, rowRules) || !reflect.DeepEqual(bareFields, rowFields) {
		t.Fatalf("rows export as %#v and %#v, a list as %#v and %#v", rowRules, rowFields, bareRules, bareFields)
	}
	values, _ := rowRules.(map[string]any)["values"].([]any)
	if len(values) != 1 {
		t.Fatalf("rules = %#v, want one", rowRules)
	}
	if want := map[string]any{"values": []any{map[string]any{"aggregation": "sum", "field": "total"}}}; !reflect.DeepEqual(rowFields, want) {
		t.Fatalf("fields = %#v, want %#v", rowFields, want)
	}
}

// n8n leaves a default out of an export, and its feed trigger starts on its own
// blog. The trigger here starts empty.
func TestAnRssTriggerWithNoAddressImportsN8nsOwn(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{"name":"Feed","connections":{},"nodes":[
	  {"id":"a","name":"Feed","type":"n8n-nodes-base.rssFeedReadTrigger","typeVersion":1,"position":[0,0],"parameters":{}}]}`)
	if got := nodeByName(result.Document, "Feed").Parameters["feedUrl"]; got != "https://blog.n8n.io/rss/" {
		t.Fatalf("feedUrl = %#v", got)
	}
}

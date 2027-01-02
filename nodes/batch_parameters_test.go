package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A step that takes all of its items together works its expressions out once, on the
// first of them. Read as written, an expression was no value, and the step went on with
// its default and no error: Limit kept one item.
func TestAStepOfTheWholeBatchWorksItsExpressionsOut(t *testing.T) {
	t.Parallel()

	marked := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	five := workflow.NodeInput{"main": {}}
	for n := range 5 {
		five["main"] = append(five["main"], workflow.Item{JSON: map[string]any{"n": float64(n + 1), "most": 3.0, "text": " 3 ", "keep": "lastItems", "g": "a", "l": []any{float64(n)}}})
	}
	both := workflow.NodeInput{"input1": five["main"][:2], "input2": five["main"][1:3]}
	longer := workflow.NodeInput{"input1": five["main"][:1], "input2": five["main"][1:4]}
	sum := func(aggregation any) map[string]any {
		return map[string]any{"values": []any{map[string]any{"aggregation": aggregation, "field": "n"}}}
	}
	request := engine.Request{NodeOutputs: map[string]map[string]any{"Settings": {"max": 4.0}}}

	for name, step := range map[string]struct {
		kind       string
		input      workflow.NodeInput
		parameters map[string]any
		// want is each output's items, n of each or all of the item, or the error.
		want string
	}{
		"limit":                    {"limit", five, map[string]any{"maxItems": marked("{{ $json.most }}")}, "1 2 3"},
		"limit computed":           {"limit", five, map[string]any{"maxItems": marked("{{ $json.most - 1 }}"), "keep": marked("{{ $json.keep }}")}, "4 5"},
		"limit by a text":          {"limit", five, map[string]any{"maxItems": marked("{{ $json.text }}")}, "1 2 3"},
		"limit a written text":     {"limit", five, map[string]any{"maxItems": "2"}, "1 2"},
		"limit by another step":    {"limit", five, map[string]any{"maxItems": marked(`{{ $node["Settings"].json.max }}`)}, "1 2 3 4"},
		"limit by the whole batch": {"limit", five, map[string]any{"maxItems": marked("{{ $input.all().length - 1 }}")}, "1 2 3 4"},
		"limit to none":            {"limit", five, map[string]any{"maxItems": marked("{{ $json.most - 3 }}")}, ""},
		"limit below none":         {"limit", five, map[string]any{"maxItems": marked("{{ 0 - 1 }}")}, `"Max items" must be a number of 0 or more, not "-1"`},
		"limit by nothing":         {"limit", five, map[string]any{"maxItems": marked("{{ $json.nope }}")}, `"Max items" must be a number of 0 or more, not empty`},
		"limit by a word":          {"limit", five, map[string]any{"maxItems": marked("{{ $json.keep }}")}, `not "lastItems"`},
		"limit in the wrong box":   {"limit", five, map[string]any{"maxItems": "{{ $json.most }}"}, "switch it to Expression"},
		"limit unset":              {"limit", five, map[string]any{"maxItems": ""}, "1"},
		"limit a choice unknown":   {"limit", five, map[string]any{"maxItems": 2.0, "keep": marked("{{ $json.g }}")}, `"Keep" must be one of firstItems, lastItems, not "a"`},
		"limit of nothing":         {"limit", workflow.NodeInput{"main": {}}, map[string]any{"maxItems": marked("{{ $json.nope.deep }}")}, ""},
		"limit by a fault":         {"limit", five, map[string]any{"maxItems": marked("{{ $json.n.nope() }}")}, "maxItems"},
		"loop":                     {"loop", five, map[string]any{"batchSize": marked("{{ $json.most }}")}, " | 1 2 3"},
		"loop too small":           {"loop", five, map[string]any{"batchSize": marked("{{ $json.most - 3 }}")}, `"Batch size" must be a number of 1 or more, not "0"`},
		"loop too many":            {"loop", five, map[string]any{"maxIterations": marked("{{ 1e9 }}")}, "maxIterations must not exceed"},
		"loop of nothing":          {"loop", workflow.NodeInput{"main": {}}, map[string]any{"batchSize": marked("{{ $json.nope.deep }}")}, " | "},
		"summarize":                {"summarize", five, map[string]any{"fieldsToSummarize": sum(marked("{{ 'sum' }}"))}, `{"sum_n":15}`},
		"summarize unknown":        {"summarize", five, map[string]any{"fieldsToSummarize": sum(marked("{{ 'most' }}"))}, `aggregation "most" is not supported`},
		"summarize separator":      {"summarize", five, map[string]any{"fieldsToSummarize": sum("concatenate"), "separator": marked("{{ $json.g }}")}, `{"concatenated_n":"1a2a3a4a5"}`},
		"aggregate":                {"aggregate", five, map[string]any{"aggregate": marked("{{ 'aggregateIndividualFields' }}"), "fieldsToAggregate": "n"}, `{"n":[1,2,3,4,5]}`},
		"aggregate name":           {"aggregate", workflow.NodeInput{"main": five["main"][:1]}, map[string]any{"aggregate": "aggregateAllItemData", "destinationFieldName": marked("{{ $json.g }}")}, `{"a":[{"g":"a","keep":"lastItems","l":[0],"most":3,"n":1,"text":" 3 "}]}`},
		"aggregate left behind":    {"aggregate", five, map[string]any{"fieldsToAggregate": "n", "destinationFieldName": marked("{{ $json.n.nope() }}")}, `{"n":[1,2,3,4,5]}`},
		"split out":                {"splitOut", workflow.NodeInput{"main": five["main"][:2]}, map[string]any{"fieldToSplitOut": "l", "include": marked("{{ 'selectedOtherFields' }}"), "fieldsToInclude": "g", "destinationFieldName": marked("{{ $json.g + 'b' }}")}, `{"ab":0,"g":"a"} {"ab":1,"g":"a"}`},
		"split out by each item":   {"splitOut", workflow.NodeInput{"main": five["main"][:3]}, map[string]any{"fieldToSplitOut": "l", "include": marked("{{ $json.n == 2 ? 'selectedOtherFields' : 'noOtherFields' }}"), "fieldsToInclude": "g", "destinationFieldName": marked("{{ 'f' + $json.n }}")}, `{"f1":0} {"f2":1,"g":"a"} {"f3":2}`},
		"split out unknown":        {"splitOut", five, map[string]any{"fieldToSplitOut": "l", "include": marked("{{ 'some' }}")}, `not "some"`},
		"remove duplicates":        {"removeDuplicates", five, map[string]any{"compare": marked("{{ 'selectedFields' }}"), "fieldsToCompare": "g"}, "1"},
		"dedupe left behind":       {"removeDuplicates", five, map[string]any{"compare": "selectedFields", "fieldsToCompare": "g", "dedupeValue": marked("{{ $json.n.nope() }}")}, "1"},
		"merge":                    {"merge", both, map[string]any{"mode": marked("{{ 'combineByFields' }}"), "fieldsToMatch": "n", "joinMode": marked("{{ 'keepNonMatches' }}")}, "1 3"},
		"merge as n8n has it":      {"merge", both, map[string]any{"mode": "combine", "combineBy": "combineByFields", "fieldsToMatch": "n", "joinMode": marked("{{ 'keepNonMatches' }}")}, "1 3"},
		"merge a branch":           {"merge", both, map[string]any{"mode": "chooseBranch", "chooseBranch": marked("{{ $json.n + 1 }}")}, "2 3"},
		"merge a branch too far":   {"merge", both, map[string]any{"mode": "chooseBranch", "chooseBranch": marked("{{ $json.n + 8 }}")}, "branch 9 is outside this node's 2 inputs"},
		"merge a branch as text":   {"merge", both, map[string]any{"mode": "chooseBranch", "chooseBranch": "2"}, "2 3"},
		"merge a branch misspelt":  {"merge", both, map[string]any{"mode": "chooseBranch", "chooseBranch": "input2"}, `"Branch to keep" must be a number of 1 or more, not "input2"`},
		"merge the unpaired":       {"merge", longer, map[string]any{"mode": "combineByPosition", "includeUnpaired": marked("{{ $json.n == 1 }}")}, "2 3 4"},
		"merge the unpaired, not":  {"merge", longer, map[string]any{"mode": "combineByPosition", "includeUnpaired": marked("{{ $json.n == 2 }}")}, "2"},
		"merge the unpaired, text": {"merge", longer, map[string]any{"mode": "combineByPosition", "includeUnpaired": marked("{{ 'yes' }}")}, `"Include unpaired items" must be true or false, not "yes"`},
		"merge unknown":            {"merge", both, map[string]any{"mode": "combineByFields", "fieldsToMatch": "n", "joinMode": marked("{{ 'outer' }}")}, `"Output type" must be one of keepMatches, keepEverything, enrichInput1, enrichInput2, keepNonMatches, not "outer"`},
		"merge left behind":        {"merge", both, map[string]any{"mode": "append", "joinMode": marked("{{ $json.n.nope() }}")}, "1 2 2 3"},
		"merge with one side":      {"merge", workflow.NodeInput{"input1": {}, "input2": both["input2"]}, map[string]any{"mode": "combineByFields", "fieldsToMatch": "n", "joinMode": marked("{{ $json.n == 2 ? 'keepEverything' : '' }}")}, "2 3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			request := request
			request.NodeState = map[string]map[string]any{"node": {}}
			node := flowNode(t, "kilasflow."+step.kind, step.parameters)
			request.NodeState[node.ID] = map[string]any{}
			before, _ := json.Marshal(node.Parameters)
			output, err := flowExecutor(t, "core."+step.kind).Execute(context.Background(), node, step.input, request)
			got := ""
			if err != nil {
				got = err.Error()
			}
			for port, items := range output {
				if port > 0 {
					got += " | "
				}
				for index, item := range items {
					if index > 0 {
						got += " "
					}
					if n, whole := item.JSON["n"].(float64); whole {
						got += fmt.Sprint(n)
						continue
					}
					text, _ := json.Marshal(item.JSON)
					got += string(text)
				}
			}
			if err != nil && strings.Contains(got, step.want) && step.want != "" {
				return
			}
			if got != step.want || err != nil {
				t.Errorf("got %s, want %s", got, step.want)
			}
			if after, _ := json.Marshal(node.Parameters); string(after) != string(before) {
				t.Errorf("the step's own parameters are %s now", after)
			}
		})
	}
}

// The batch size is worked out as the loop starts. What the body sends back are other
// items, and a loop that waited through an upgrade goes on as it began.
func TestALoopKeepsTheBatchSizeItStartedWith(t *testing.T) {
	t.Parallel()

	node := flowNode(t, "kilasflow.loop", map[string]any{"batchSize": map[string]any{"mode": "expression", "value": "{{ $json.size }}"}})
	items := make([]workflow.Item, 5)
	for index := range items {
		items[index] = workflow.Item{JSON: map[string]any{"size": 2.0}}
	}
	for name, upgraded := range map[string]bool{"from the start": false, "over an upgrade": true} {
		state := map[string]any{}
		request := engine.Request{NodeState: map[string]map[string]any{node.ID: state}}
		input, sizes := items, []int{}
		for {
			output, err := flowExecutor(t, "core.loop").Execute(context.Background(), node, workflow.NodeInput{"main": input}, request)
			if err != nil {
				t.Fatal(err)
			}
			if len(output[1]) == 0 {
				if len(output[0]) != len(sizes) || len(state) != 1 || state[engine.LoopContextKey] == nil {
					t.Errorf("%s: %d items are done and %v is left, want %d and what other steps read", name, len(output[0]), state, len(sizes))
				}
				break
			}
			sizes = append(sizes, len(output[1]))
			input = []workflow.Item{{JSON: map[string]any{"other": true}}}
			if upgraded {
				delete(state, "batchSize")
				delete(state, "maxIterations")
			}
		}
		if want := map[bool]string{false: "[2 2 1]", true: "[2 1 1 1]"}[upgraded]; fmt.Sprint(sizes) != want {
			t.Errorf("%s: batches of %v, want %s", name, sizes, want)
		}
	}
}

// Limit cut 2.5 to 2, and Edit Fields took a count of -3 for one. Such a number is refused
// when the step is saved, and a workflow that is active with one goes on as it did: the
// cases above are about a run.
func TestACountThatIsNoneIsRefusedOnSave(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	twice := func(count any) map[string]any {
		return map[string]any{"assignments": map[string]any{"a": "b"}, "duplicateItem": true, "duplicateCount": count}
	}
	for name, test := range map[string]struct {
		nodeType   string
		parameters map[string]any
		refused    string
	}{
		"half an item":       {nodes.LimitNodeType, map[string]any{"maxItems": 2.5}, `"Max items" must be a whole number from 1`},
		"half, as text":      {nodes.LimitNodeType, map[string]any{"maxItems": "2.5"}, `"Max items" must be a whole number from 1`},
		"two":                {nodes.LimitNodeType, map[string]any{"maxItems": 2.0}, ""},
		"two, as text":       {nodes.LimitNodeType, map[string]any{"maxItems": "2"}, ""},
		"an expression":      {nodes.LimitNodeType, map[string]any{"maxItems": map[string]any{"mode": "expression", "value": "{{ $json.most }}"}}, ""},
		"none given":         {nodes.LimitNodeType, map[string]any{}, ""},
		"copies below none":  {"kilasflow.set", twice(-3.0), `"Duplicate count" must be a whole number from 1`},
		"two and a half":     {"kilasflow.set", twice(2.5), `"Duplicate count" must be a whole number from 1`},
		"three copies":       {"kilasflow.set", twice(3.0), ""},
		"no copies asked of": {"kilasflow.set", map[string]any{"assignments": map[string]any{"a": "b"}, "duplicateCount": -3.0}, ""},
	} {
		definition, found := registry.Lookup(test.nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%q is not registered", test.nodeType)
		}
		step := workflow.Node{Name: "Step", Type: test.nodeType, Parameters: test.parameters}
		if err := definition.Validate(step); err != nil {
			t.Errorf("%s: a saved step is refused: %v", name, err)
		}
		if err := definition.ValidateNew(step); (err != nil) != (test.refused != "") || err != nil && !strings.Contains(err.Error(), test.refused) {
			t.Errorf("%s: error = %v, want %q", name, err, test.refused)
		}
	}
}

package nodes_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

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
			// A step saved before 0.2.0 has "old" here.
			step := flowNode(t, nodeType, parameters)
			if parameters["old"] == true {
				delete(parameters, "old")
				step.Settings = map[string]any{workflow.OldResultsSetting: true}
			}
			wanted, stops := strings.CutPrefix(test.want, "error:")
			err := definition.Validate(workflow.Node{Parameters: parameters})
			var output workflow.NodeOutput
			if err == nil {
				output, err = flowExecutor(t, executorID).Execute(context.Background(), step, input, engine.Request{})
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

func TestSortOrderOfTexts(t *testing.T) {
	t.Parallel()
	people := `[{"n":"citra","k":2},{"n":"Budi","k":1},{"n":"adam","k":2},{"n":null,"k":1},{"n":"ADAM","k":1},{"k":9},{"n":"","k":1}]`
	runShapeCases(t, nodes.SortNodeType, nodes.SortExecutorID, []string{people}, map[string]shapeCase{
		"as it always was": {`{"old":true,"sortFieldsUI":"n"}`,
			`[{"n":null,"k":1},{"k":9},{"n":"","k":1},{"n":"ADAM","k":1},{"n":"Budi","k":1},{"n":"adam","k":2},{"n":"citra","k":2}]`},
		"ignoring case": {`{"sortFieldsUI":"n"}`,
			`[{"n":"","k":1},{"n":"adam","k":2},{"n":"ADAM","k":1},{"n":"Budi","k":1},{"n":"citra","k":2},{"n":null,"k":1},{"k":9}]`},
		"two fields": {`{"sortFieldsUI":"k:desc,n"}`,
			`[{"k":9},{"n":"adam","k":2},{"n":"citra","k":2},{"n":"","k":1},{"n":"ADAM","k":1},{"n":"Budi","k":1},{"n":null,"k":1}]`},
		"a field nobody has":            {`{"sortFieldsUI":"n,zip"}`, `error:no item has a field called "zip"`},
		"a field nobody has, as it was": {`{"old":true,"sortFieldsUI":"zip:desc"}`, people},
	})
	runShapeCases(t, nodes.SortNodeType, nodes.SortExecutorID,
		[]string{`[{"v":"x"},{"v":"12"},{"v":9},{"v":"100"},{"v":null},{"v":-1},{"v":"NaN"},{"v":true}]`}, map[string]shapeCase{
			"among numbers": {`{"sortFieldsUI":"v"}`,
				`[{"v":-1},{"v":null},{"v":true},{"v":9},{"v":"12"},{"v":"100"},{"v":"NaN"},{"v":"x"}]`},
		})
	runShapeCases(t, nodes.SortNodeType, nodes.SortExecutorID, []string{`[]`}, map[string]shapeCase{
		"no items": {`{"sortFieldsUI":"v"}`, `[]`},
	})
}

// Dates of an expression or a query sort by their moment, whatever zone they
// were written in, and beside texts by the text they become.
func TestSortIgnoringCaseOrdersDates(t *testing.T) {
	t.Parallel()
	at := func(text string) time.Time {
		moment, err := time.Parse(time.RFC3339, text)
		if err != nil {
			t.Fatal(err)
		}
		return moment
	}
	early, late := at("2026-02-01T09:30:00+07:00"), at("2026-02-01T03:00:00Z")
	for name, test := range map[string]struct{ items, want []any }{
		"dates":            {[]any{late, early, nil}, []any{early, late, nil}},
		"dates with texts": {[]any{"2026-03-01", late, "2025-01-01"}, []any{"2025-01-01", late, "2026-03-01"}},
	} {
		var items []workflow.Item
		for _, value := range test.items {
			items = append(items, workflow.Item{JSON: map[string]any{"at": value}})
		}
		output, err := flowExecutor(t, nodes.SortExecutorID).Execute(context.Background(),
			flowNode(t, nodes.SortNodeType, map[string]any{"sortFieldsUI": "at"}), workflow.NodeInput{"main": items}, engine.Request{})
		if err != nil {
			t.Fatal(err)
		}
		for index, want := range test.want {
			if got := output[0][index].JSON["at"]; got != want {
				t.Errorf("%s: item %d = %v, want %v", name, index, got, want)
			}
		}
	}
}

func TestSplitOutOfObjects(t *testing.T) {
	t.Parallel()
	order := `[{"id":1,"o":{"lines":[1,{"q":2}],"n":5},"m":{"10":"c","2":"b","a":{"q":1}},"z":null,"e":{}}]`
	runShapeCases(t, nodes.SplitOutNodeType, nodes.SplitOutExecutorID, []string{order}, map[string]shapeCase{
		"as it always was":    {`{"old":true,"fieldToSplitOut":"m"}`, `[{"10":"c","2":"b","a":{"q":1}}]`},
		"null, as it was":     {`{"old":true,"fieldToSplitOut":"z","include":"allOtherFields"}`, `[]`},
		"a path, as it was":   {`{"old":true,"fieldToSplitOut":"o.lines"}`, `[{"lines":1},{"q":2}]`},
		"into its values":     {`{"fieldToSplitOut":"m"}`, `[{"m":"b"},{"m":"c"},{"q":1}]`},
		"an object of none":   {`{"fieldToSplitOut":"e"}`, `[]`},
		"null":                {`{"fieldToSplitOut":"z"}`, `[{"z":null}]`},
		"a field nobody has":  {`{"fieldToSplitOut":"none","include":"allOtherFields"}`, `[]`},
		"a path":              {`{"fieldToSplitOut":"o.lines"}`, `[{"o.lines":1},{"q":2}]`},
		"a path, with others": {`{"fieldToSplitOut":"o.lines, z, m, e","include":"allOtherFields"}`, `[{"id":1,"o":{"n":5},"o.lines":1,"z":null,"m":"b"},{"id":1,"o":{"n":5},"o.lines":{"q":2},"m":"c"},{"id":1,"o":{"n":5},"m":{"q":1}}]`},
		"a path that ends":    {`{"fieldToSplitOut":"o.n.x, m","include":"allOtherFields"}`, `[{"id":1,"o":{"lines":[1,{"q":2}],"n":5},"z":null,"e":{},"m":"b"},{"id":1,"o":{"lines":[1,{"q":2}],"n":5},"z":null,"e":{},"m":"c"},{"id":1,"o":{"lines":[1,{"q":2}],"n":5},"z":null,"e":{},"m":{"q":1}}]`},
	})
}

// The item that is split goes on to other steps with all it had, and its files
// are on the items split from it when that is asked for.
func TestSplitOutLeavesItsInputAndCarriesFiles(t *testing.T) {
	t.Parallel()
	files := map[string]workflow.BinaryRef{"data": {ID: "one"}}
	source := workflow.Item{JSON: map[string]any{"o": map[string]any{"l": []any{1.0, 2.0}, "n": 1.0}}, Binary: files}
	for include, want := range map[bool]map[string]workflow.BinaryRef{false: nil, true: files} {
		output, err := flowExecutor(t, nodes.SplitOutExecutorID).Execute(context.Background(), flowNode(t, nodes.SplitOutNodeType, map[string]any{
			"fieldToSplitOut": "o.l", "include": "allOtherFields", "includeFiles": include,
		}), workflow.NodeInput{"main": {source}}, engine.Request{})
		if err != nil {
			t.Fatal(err)
		}
		if len(output[0]) != 2 || !reflect.DeepEqual(output[0][1].Binary, want) {
			t.Errorf("output = %+v, want two items with the files %v", output[0], want)
		}
		if object, _ := source.JSON["o"].(map[string]any); len(object) != 2 {
			t.Fatalf("the source item is %v now, want it untouched", source.JSON)
		}
	}
}

func TestSummarizeSettings(t *testing.T) {
	t.Parallel()
	sales := `[{"city":"Jakarta","o":{"n":1},"v":5},{"city":null,"o":{"n":2},"v":"12"},{"o":{"n":4},"v":""},{"city":"","o":{"n":8}},{"city":"Jakarta","o":{"n":16},"v":"x"},{"city":5,"v":null}]`
	sum := func(more string) string {
		return `{"old":true,"fieldsToSummarize":[{"aggregation":"sum","field":"o.n"}],"fieldsToSplitBy":"city"` + more + `}`
	}
	column := func(aggregation, field, more string) string {
		return `{"old":true,"fieldsToSummarize":[{"aggregation":"` + aggregation + `","field":"` + field + `","includeEmpty":true},{"aggregation":"` + aggregation + `","field":"o.n"}]` + more + `}`
	}
	runShapeCases(t, nodes.SummarizeNodeType, nodes.SummarizeExecutorID, []string{sales}, map[string]shapeCase{
		"as it always was": {sum(``), `[{"city":"Jakarta","sum_n":17},{"city":null,"sum_n":6},{"city":"","sum_n":8},{"city":5,"sum_n":0}]`},
		"null apart":       {sum(`,"emptyGroups":"apart"`), `[{"city":"Jakarta","sum_n":17},{"city":null,"sum_n":2},{"sum_n":4},{"city":"","sum_n":8},{"city":5,"sum_n":0}]`},
		"by text":          {strings.Replace(sum(`,"emptyGroups":"text"`), `"old":true,`, ``, 1), `[{"city":"Jakarta","sum_o_n":17},{"city":"null","sum_o_n":2},{"city":"undefined","sum_o_n":4},{"city":"","sum_o_n":8},{"city":"5","sum_o_n":0}]`},
		"skip empty":       {sum(`,"skipEmptyGroups":true`), `[{"city":"Jakarta","sum_n":17},{"city":5,"sum_n":0}]`},
		"skip empty, by text": {sum(`,"skipEmptyGroups":true,"emptyGroups":"text"`),
			`[{"city":"Jakarta","sum_n":17},{"city":"null","sum_n":2},{"city":"undefined","sum_n":4},{"city":"5","sum_n":0}]`},
		"one item":                 {sum(`,"output":"singleItem","skipEmptyGroups":true`), `[{"Jakarta":{"sum_n":17},"5":{"sum_n":0}}]`},
		"one item, without groups": {`{"old":true,"fieldsToSummarize":[{"aggregation":"sum","field":"o.n"}],"output":"singleItem"}`, `[{"sum_n":31}]`},
		"one item, two fields": {`{"old":true,"fieldsToSummarize":[{"field":"o.n"}],"fieldsToSplitBy":"o.n,city","output":"singleItem","emptyGroups":"apart"}`,
			`[{"1":{"Jakarta":{"count_n":1}},"2":{"null":{"count_n":1}},"4":{"undefined":{"count_n":1}},"8":{"":{"count_n":1}},"16":{"Jakarta":{"count_n":1}},"undefined":{"5":{"count_n":0}}}]`},
		"count":                         {column("count", "v", ``), `[{"count_v":6,"count_n":5}]`},
		"count, different ones":         {column("countUnique", "v", ``), `[{"unique_count_v":6,"unique_count_n":5}]`},
		"append":                        {column("append", "v", ``), `[{"appended_v":[5,"12","",null,"x",null],"appended_n":[1,2,4,8,16]}]`},
		"concatenate":                   {column("concatenate", "v", `,"separator":"-"`), `[{"concatenated_v":"5-12--undefined-x-null","concatenated_n":"1-2-4-8-16"}]`},
		"an empty text counts":          {`{"old":true,"fieldsToSummarize":[{"field":"v"}]}`, `[{"count_v":4}]`},
		"and does not with whole paths": {`{"fieldsToSummarize":[{"field":"v"}]}`, `[{"count_v":3}]`},
		"a missing field":               {`{"old":true,"fieldsToSummarize":[{"field":"zip"}]}`, `[{"count_zip":0}]`},
		"stop on a missing field":       {`{"old":true,"fieldsToSummarize":[{"field":"v"},{"field":"zip"}],"stopOnMissing":true}`, `error:no item has a field called "zip"`},
		"the most of numbers and texts": {`{"fieldsToSummarize":[{"aggregation":"max","field":"v"}]}`, `[{"max_v":"12"}]`},
		"the least of them":             {`{"fieldsToSummarize":[{"aggregation":"min","field":"v"}]}`, `[{"min_v":5}]`},
		"the least text":                {`{"fieldsToSummarize":[{"aggregation":"min","field":"city"},{"aggregation":"max","field":"none"}],"fieldsToSplitBy":"v"}`, `[{"v":5,"min_city":"Jakarta","max_none":null},{"v":"12","min_city":null,"max_none":null},{"v":"","min_city":null,"max_none":null},{"v":null,"min_city":5,"max_none":null},{"v":"x","min_city":"Jakarta","max_none":null}]`},
		"an unknown choice":             {sum(`,"output":"rows"`), `error:"rows" is not supported`},
	})
	runShapeCases(t, nodes.SummarizeNodeType, nodes.SummarizeExecutorID, []string{`[{"Order Total":15000},{"Order Total":"700"},{"Order Total":"1000"},{"Order Total":5000.5}]`}, map[string]shapeCase{
		"a name with a space": {`{"fieldsToSummarize":[{"aggregation":"max","field":"Order Total"},{"aggregation":"min","field":"Order Total"}]}`, `[{"max_Order_Total":15000,"min_Order_Total":"700"}]`},
	})
	for _, output := range []string{"separateItems", "singleItem"} {
		runShapeCases(t, nodes.SummarizeNodeType, nodes.SummarizeExecutorID, []string{`[]`}, map[string]shapeCase{
			"no items, " + output: {sum(`,"stopOnMissing":true,"output":"` + output + `"`), `[]`},
		})
	}
}

func TestMergeSettings(t *testing.T) {
	t.Parallel()
	left := `[{"id":1,"n":"l1","o":{"a":1,"b":1}},{"id":2,"n":"l2","e":""},{"id":3,"n":"l3"},{"n":"none"}]`
	right := `[{"id":"2","n":"r2"},{"id":3,"n":"","o":{"c":1}},{"id":3,"n":"R3"},{"id":9,"n":null}]`
	merge := func(mode, more string) string { return `{"mode":"` + mode + `","fieldsToMatch":"id"` + more + `}` }
	const byFields, byPosition = nodes.MergeByFields, nodes.MergeByPosition
	runShapeCases(t, "kilasflow.merge", "core.merge", []string{left, right}, map[string]shapeCase{
		"as it always was": {merge(byFields, `,"joinMode":"keepEverything","old":true`),
			`[{"id":1,"n":"l1","o":{"a":1,"b":1}},{"id":2,"n":"l2","e":""},{"id":3,"n":"","o":{"c":1}},{"id":3,"n":"R3"},{"n":"none"},{"id":"2","n":"r2"},{"id":9,"n":null}]`},
		"each in its place": {merge(byFields, `,"joinMode":"keepEverything","matchesFirst":false`),
			`[{"id":1,"n":"l1","o":{"a":1,"b":1}},{"id":2,"n":"l2","e":""},{"id":3,"n":"","o":{"c":1}},{"id":3,"n":"R3"},{"n":"none"},{"id":"2","n":"r2"},{"id":9,"n":null}]`},
		"enrich input 2, as it was": {merge(byFields, `,"joinMode":"enrichInput2","old":true`),
			`[{"id":"2","n":"r2"},{"id":3,"n":"l3","o":{"c":1}},{"id":3,"n":"l3"},{"id":9,"n":null}]`},
		"matches first": {merge(byFields, `,"joinMode":"keepEverything"`),
			`[{"id":3,"n":"","o":{"c":1}},{"id":3,"n":"R3"},{"id":1,"n":"l1","o":{"a":1,"b":1}},{"id":2,"n":"l2","e":""},{"n":"none"},{"id":"2","n":"r2"},{"id":9,"n":null}]`},
		"enrich input 2, matches first": {merge(byFields, `,"joinMode":"enrichInput2","multipleMatches":"first"`),
			`[{"id":3,"n":"l3","o":{"c":1}},{"id":"2","n":"r2"},{"id":3,"n":"R3"},{"id":9,"n":null}]`},
		"loosely": {merge(byFields, `,"fuzzyCompare":true,"multipleMatches":"first"`), `[{"id":"2","n":"r2","e":""},{"id":3,"n":"","o":{"c":1}}]`},
		"the last match, filled": {merge(byFields, `,"joinMode":"enrichInput1","matchesFirst":false,"multipleMatches":"last","fuzzyCompare":true,"clash":"first"`),
			`[{"id":1,"n":"l1","o":{"a":1,"b":1}},{"id":2,"n":"l2","e":""},{"id":3,"n":"l3"},{"n":"none"}]`},
		"fill empty fields": {merge(byFields, `,"skipEmpty":true`), `[{"id":3,"n":"l3","o":{"c":1}},{"id":3,"n":"R3"}]`},
		"the last input in enrich input 2": {merge(byFields, `,"joinMode":"enrichInput2","matchesFirst":false,"clash":"last"`),
			`[{"id":"2","n":"r2"},{"id":3,"n":"","o":{"c":1}},{"id":3,"n":"R3"},{"id":9,"n":null}]`},
		"both, by number": {merge(byFields, `,"joinMode":"enrichInput2","matchesFirst":false,"clash":"suffix"`),
			`[{"id_2":"2","n_2":"r2"},{"id_1":3,"n_1":"l3","id_2":3,"n_2":"","o_2":{"c":1}},{"id_1":3,"n_1":"l3","id_2":3,"n_2":"R3"},{"id_2":9,"n_2":null}]`},
		"without matches, as it was": {merge(byFields, `,"joinMode":"keepNonMatches","old":true`),
			`[{"id":1,"n":"l1","o":{"a":1,"b":1}},{"id":2,"n":"l2","e":""},{"n":"none"},{"id":"2","n":"r2"},{"id":9,"n":null}]`},
		"without matches, unmarked": {merge(byFields, `,"joinMode":"keepNonMatches","markSource":false`),
			`[{"id":1,"n":"l1","o":{"a":1,"b":1}},{"id":2,"n":"l2","e":""},{"n":"none"},{"id":"2","n":"r2"},{"id":9,"n":null}]`},
		"where they are from": {merge(byFields, `,"joinMode":"keepNonMatches"`),
			`[{"id":1,"n":"l1","o":{"a":1,"b":1},"_source":"input1"},{"id":2,"n":"l2","e":"","_source":"input1"},{"n":"none","_source":"input1"},{"id":"2","n":"r2","_source":"input2"},{"id":9,"n":null,"_source":"input2"}]`},
		"other names":             {`{"mode":"combineByFields","fieldsToMatch":"n","fieldsInInput2":"id"}`, `[]`},
		"one name too few":        {`{"mode":"combineByFields","fieldsToMatch":"n,id","fieldsInInput2":"id"}`, `error:each name needs its counterpart`},
		"by position":             {merge(byPosition, ``), `[{"id":"2","n":"r2","o":{"a":1,"b":1}},{"id":3,"n":"","e":"","o":{"c":1}},{"id":3,"n":"R3"},{"id":9,"n":null}]`},
		"by position, filled":     {merge(byPosition, `,"clash":"last","skipEmpty":true`), `[{"id":"2","n":"r2","o":{"a":1,"b":1}},{"id":3,"n":"l2","e":"","o":{"c":1}},{"id":3,"n":"R3"},{"id":9,"n":"none"}]`},
		"an unknown choice":       {merge(byFields, `,"clash":"none"`), `error:"none" is not supported`},
		"by number, three inputs": {merge(byFields, `,"clash":"suffix","numberInputs":3`), `error:takes two inputs`},
		"an unknown match rule":   {merge(byFields, `,"multipleMatches":"some"`), `error:"some" is not supported`},
	})
	objects := []string{`[{"k":1,"o":{"a":1,"b":{"x":1}}}]`, `[{"k":1,"o":{"a":2,"b":{"y":2},"c":null}}]`}
	runShapeCases(t, "kilasflow.merge", "core.merge", objects, map[string]shapeCase{
		"nested":                  {`{"mode":"combineAll"}`, `[{"k":1,"o":{"a":2,"b":{"x":1,"y":2},"c":null}}]`},
		"nested, the first stays": {`{"mode":"combineAll","clash":"first"}`, `[{"k":1,"o":{"a":1,"b":{"x":1,"y":2},"c":null}}]`},
		"as it always was":        {`{"old":true,"mode":"combineAll"}`, `[{"k":1,"o":{"a":2,"b":{"y":2},"c":null}}]`},
		"not nested":              {`{"mode":"combineAll","mergeNested":false}`, `[{"k":1,"o":{"a":2,"b":{"y":2},"c":null}}]`},
		"by number":               {`{"mode":"combineAll","clash":"suffix"}`, `[{"k_1":1,"o_1":{"a":1,"b":{"x":1}},"k_2":1,"o_2":{"a":2,"b":{"y":2},"c":null}}]`},
	})
}

// A third input is matched by the names of input 1, which the first two together have.
func TestMergeMatchesAThirdInputByTheNamesOfInput1(t *testing.T) {
	t.Parallel()
	items := func(rows ...map[string]any) (items []workflow.Item) {
		for _, row := range rows {
			items = append(items, workflow.Item{JSON: row})
		}
		return items
	}
	input := workflow.NodeInput{
		"input1": items(map[string]any{"id": 1.0, "a": 1.0}), "input2": items(map[string]any{"user": 1.0, "b": 1.0}), "input3": items(map[string]any{"id": 1.0, "c": 1.0}),
	}
	for _, joinMode := range []string{"keepMatches", "enrichInput1", "enrichInput2"} {
		for _, old := range []bool{false, true} {
			step := flowNode(t, "kilasflow.merge", map[string]any{"mode": "combineByFields", "numberInputs": 3.0, "fieldsToMatch": "id", "fieldsInInput2": "user", "joinMode": joinMode})
			step.Settings = map[string]any{workflow.OldResultsSetting: old}
			output, err := flowExecutor(t, "core.merge").Execute(context.Background(), step, input, engine.Request{})
			if err != nil {
				t.Fatal(err)
			}
			if want := (map[string]any{"id": 1.0, "user": 1.0, "a": 1.0, "b": 1.0, "c": 1.0}); len(output[0]) != 1 || !reflect.DeepEqual(output[0][0].JSON, want) {
				t.Errorf("%s, saved before = %v: %v, want %v", joinMode, old, output[0], want)
			}
		}
	}
}

// A join of objects makes new ones: the items it is made of go on to other steps.
func TestMergeLeavesItsInputsAsTheyWere(t *testing.T) {
	t.Parallel()
	one := workflow.Item{JSON: map[string]any{"id": 1.0, "o": map[string]any{"in": map[string]any{"a": 1.0}}}}
	two := workflow.Item{JSON: map[string]any{"id": 1.0, "o": map[string]any{"in": map[string]any{"b": 1.0}}}}
	before, _ := json.Marshal([]any{one.JSON, two.JSON})
	for _, parameters := range []map[string]any{
		{"mode": "combineByFields", "fieldsToMatch": "id", "mergeNested": true},
		{"mode": "combineByFields", "fieldsToMatch": "id", "clash": "suffix"},
		{"mode": "combineByFields", "fieldsToMatch": "o", "joinMode": "keepNonMatches"},
	} {
		if _, err := flowExecutor(t, "core.merge").Execute(context.Background(), flowNode(t, "kilasflow.merge", parameters),
			workflow.NodeInput{"input1": {one}, "input2": {two}}, engine.Request{}); err != nil {
			t.Fatal(err)
		}
		if after, _ := json.Marshal([]any{one.JSON, two.JSON}); string(after) != string(before) {
			t.Errorf("%v: the inputs are %s now, want %s", parameters, after, before)
		}
	}
}

func TestDateTimeSettings(t *testing.T) {
	t.Parallel()
	dates := `[{"a":"2026-01-01","b":"2026-03-05T12:00:00"}]`
	compare := func(more string) string {
		return `{"operation":"getTimeBetweenDates","date":{"mode":"expression","value":"{{ $json.a }}"},"endDate":{"mode":"expression","value":"{{ $json.b }}"},"outputField":"t","includeInputFields":false` + more + `}`
	}
	runShapeCases(t, nodes.DateTimeNodeType, nodes.DateTimeExecutorID, []string{dates}, map[string]shapeCase{
		"as it always was":     {compare(`,"old":true`), `[{"t":{"days":63}}]`},
		"two units, as it was": {compare(`,"old":true,"unit":"days,hours"`), `[{"t":{"days":63,"hours":1524}}]`},
		"a fraction":           {compare(``), `[{"t":{"days":63.5}}]`},
		"several units":        {compare(`,"unit":"hours,months,days"`), `[{"t":{"months":2,"days":4,"hours":12}}]`},
		"several, computed":    {compare(`,"unit":{"mode":"expression","value":"months,days,hours"}`), `[{"t":{"months":2,"days":4,"hours":12}}]`},
		"as text":              {compare(`,"isoString":true,"unit":"months,days,hours"`), `[{"t":"P2M4DT12H"}]`},
		"an unknown unit":      {compare(`,"unit":"moons"`), `error:"Unit" does not know the unit "moons"`},
		"the item's fields":    {`{"operation":"extractDate","date":"2026-02-01","part":"day","outputField":"d"}`, `[{"a":"2026-01-01","b":"2026-03-05T12:00:00","d":1}]`},
		"the result alone":     {`{"operation":"extractDate","date":"2026-02-01","part":"day","outputField":"d","includeInputFields":false}`, `[{"d":1}]`},
		"without milliseconds": {`{"operation":"addToDate","date":"2026-02-01","duration":1,"outputField":"d","timezone":"Asia/Jakarta","includeInputFields":false,"milliseconds":false}`, `[{"d":"2026-02-02T00:00:00+07:00"}]`},
		"with milliseconds":    {`{"old":true,"operation":"addToDate","date":"2026-02-01","duration":1,"outputField":"d","timezone":"Asia/Jakarta","includeInputFields":false,"milliseconds":true}`, `[{"d":"2026-02-02T00:00:00.000+07:00"}]`},
		"in UTC":               {`{"operation":"roundDate","date":"2026-02-01T10:20:30.45Z","roundTo":"seconds","outputField":"d","includeInputFields":false}`, `[{"d":"2026-02-01T10:20:30.000Z"}]`},
		"seconds as a text":    {`{"operation":"formatDate","date":"1769913000","format":"yyyy-MM-dd HH:mm","outputField":"d","includeInputFields":false}`, `[{"d":"2026-02-01 02:30"}]`},
		"milliseconds as one":  {`{"operation":"formatDate","date":" 1769913000000 ","format":"X","outputField":"d","includeInputFields":false}`, `[{"d":"1769913000"}]`},
		"a short number":       {`{"operation":"formatDate","date":"12345","format":"X"}`, `error:is not a date`},
	})
}

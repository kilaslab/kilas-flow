package n8n_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// These tests hold an imported node to what the same node gives in n8n: they
// import it, run it, and compare the items. The wanted items are what n8n
// 2.50 gave for the same file and the same input.

// outputsOf runs an imported node on its inputs, each a list of items as JSON,
// and answers with what each of its outputs gave, as JSON.
func outputsOf(t *testing.T, imported workflow.Node, inputs ...string) []string {
	t.Helper()
	output, err := runImported(t, imported, inputs...)
	if err != nil {
		t.Fatalf("Execute(%s) error = %v", imported.Type, err)
	}
	written := make([]string, 0, len(output))
	for _, fields := range output {
		encoded, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		written = append(written, string(encoded))
	}
	return written
}

// runImported is outputsOf with the data as it is, and the error of a step that
// stops.
func runImported(t *testing.T, imported workflow.Node, inputs ...string) ([][]map[string]any, error) {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	definition, found := registry(t).Lookup(imported.Type, imported.TypeVersion)
	if !found {
		t.Fatalf("no definition for %s", imported.Type)
	}
	if definition.PortsFor != nil {
		definition.Inputs, definition.Outputs = definition.PortsFor(imported.Parameters, imported.TypeVersion)
	}
	executor, found := executors.Lookup(definition.ExecutorID)
	if !found {
		t.Fatalf("no executor for %s", imported.Type)
	}
	given := workflow.NodeInput{}
	for index, input := range inputs {
		var decoded []map[string]any
		if err := json.Unmarshal([]byte(input), &decoded); err != nil {
			t.Fatal(err)
		}
		port := definition.Inputs[min(index, len(definition.Inputs)-1)].Name
		for _, fields := range decoded {
			given[port] = append(given[port], workflow.Item{JSON: fields})
		}
	}
	output, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: imported.ID, Name: imported.Name, Type: imported.Type, TypeVersion: imported.TypeVersion,
		Parameters: imported.Parameters, Settings: imported.Settings, Definition: definition,
	}, given, engine.Request{})
	if err != nil {
		return nil, err
	}
	gave := make([][]map[string]any, 0, len(output))
	for _, items := range output {
		fields := make([]map[string]any, 0, len(items))
		for _, item := range items {
			fields = append(fields, item.JSON)
		}
		gave = append(gave, fields)
	}
	return gave, nil
}

type sameResult struct {
	nodeType   string
	version    float64
	parameters string
	inputs     []string
	want       []string
}

func (test sameResult) run(t *testing.T) n8n.ImportResult {
	t.Helper()
	imported, own := importOne(t, test.nodeType, test.version, test.parameters)
	got := outputsOf(t, imported, test.inputs...)
	if len(got) != len(test.want) {
		t.Fatalf("outputs = %v, want %v", got, test.want)
	}
	for index := range got {
		if got[index] != test.want[index] {
			t.Errorf("output %d = %s\nwant       %s", index, got[index], test.want[index])
		}
	}
	return own
}

// Version 1 of the If and the Filter say how their conditions are joined
// beside them. "Any" used to run as "all", and the report said nothing.
func TestVersionOneConditionsKeepAnyOf(t *testing.T) {
	t.Parallel()
	people := `[{"id":1,"name":"Budi"},{"id":2,"name":"Ani"},{"id":3,"name":"Citra"}]`
	both := `"conditions":{"string":[{"value1":"={{ $json.name }}","value2":"Budi"},{"value1":"={{ $json.name }}","value2":"Ani"}]}`
	kept, others := `[{"id":1,"name":"Budi"},{"id":2,"name":"Ani"}]`, `[{"id":3,"name":"Citra"}]`
	for name, test := range map[string]sameResult{
		"if any":             {"n8n-nodes-base.if", 1, `{` + both + `,"combineOperation":"any"}`, []string{people}, []string{kept, others}},
		"if all":             {"n8n-nodes-base.if", 1, `{` + both + `,"combineOperation":"all"}`, []string{people}, []string{`[]`, people}},
		"if by default":      {"n8n-nodes-base.if", 1, `{` + both + `}`, []string{people}, []string{`[]`, people}},
		"filter or":          {"n8n-nodes-base.filter", 1, `{` + both + `,"combineConditions":"OR"}`, []string{people}, []string{kept}},
		"filter and":         {"n8n-nodes-base.filter", 1, `{` + both + `,"combineConditions":"AND"}`, []string{people}, []string{`[]`}},
		"if any of none":     {"n8n-nodes-base.if", 1, `{"conditions":{},"combineOperation":"any"}`, []string{people}, []string{`[]`, people}},
		"filter any of none": {"n8n-nodes-base.filter", 2.2, `{"conditions":{"combinator":"or","conditions":[]}}`, []string{people}, []string{`[]`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
	}
}

// n8n's conditions compare an open field, a number that is text and the word false in
// another way from one version to the next. The results are those of n8n 3.7.9, which
// still runs each version as it was.
func TestConditionsCompareAsInTheVersionTheyWereWrittenFor(t *testing.T) {
	t.Parallel()
	empty, zero, text, word := `{"v":""}`, `{"v":0}`, `{"v":"0"}`, `{"v":"false"}`
	numbers, words := `[`+empty+`,`+zero+`,`+text+`]`, `[`+word+`]`
	written := func(version, kind, operation string) string {
		return `{"conditions":{"options":{"typeValidation":"loose"` + version + `},"combinator":"and","conditions":[
			{"leftValue":"={{ $json.v }}","rightValue":0,"operator":{"type":"` + kind + `","operation":"` + operation + `"}}]}}`
	}
	grouped := `{"conditions":{"number":[{"value1":"={{ $json.v }}","operation":"equal","value2":0}]}}`
	for name, test := range map[string]sameResult{
		"equals 0, if 2.3":       {"n8n-nodes-base.if", 2.3, written(`,"version":3`, "number", "equals"), []string{numbers}, []string{`[` + zero + `,` + text + `]`, `[` + empty + `]`}},
		"equals 0, if 2.2":       {"n8n-nodes-base.if", 2.2, written(`,"version":2`, "number", "equals"), []string{numbers}, []string{numbers, `[]`}},
		"equals 0, no version":   {"n8n-nodes-base.filter", 2, written(``, "number", "equals"), []string{numbers}, []string{numbers}},
		"equals 0, if 1":         {"n8n-nodes-base.if", 1, grouped, []string{numbers}, []string{`[` + zero + `]`, `[` + empty + `,` + text + `]`}},
		"equals 0, switch 1":     {"n8n-nodes-base.switch", 1, `{"value1":"={{ $json.v }}","rules":{"rules":[{"operation":"equal","value2":0}]}}`, []string{numbers}, []string{`[` + zero + `]`}},
		"is empty, if 2.3":       {"n8n-nodes-base.if", 2.3, written(`,"version":3`, "number", "empty"), []string{numbers}, []string{`[` + empty + `]`, `[` + zero + `,` + text + `]`}},
		"is empty, if 2.2":       {"n8n-nodes-base.if", 2.2, written(`,"version":2`, "number", "empty"), []string{numbers}, []string{`[]`, numbers}},
		"the word false, if 2.2": {"n8n-nodes-base.if", 2.2, written(`,"version":2`, "boolean", "true"), []string{words}, []string{`[]`, words}},
		"the word false, if 2":   {"n8n-nodes-base.if", 2, written(`,"version":1`, "boolean", "true"), []string{words}, []string{words, `[]`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
	}
}

// n8n takes conditions without a version for its first, where "false" is true. So an
// export says which one compares as the node does here.
func TestExportedConditionsSayTheirVersion(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		kind    string
		version any
		old     bool
		want    any
	}{
		"text":                       {kind: "string", want: 2},
		"true or false":              {kind: "boolean", want: 2},
		"number":                     {kind: "number", want: 3},
		"number, saved before 0.2.0": {kind: "number", old: true, want: 2},
		"number, as it was imported": {kind: "number", version: 1.0, want: 1.0},
	} {
		options := map[string]any{"caseSensitive": true}
		if test.version != nil {
			options["version"] = test.version
		}
		filter := map[string]any{"options": options, "conditions": []any{map[string]any{
			"leftValue": "a", "rightValue": "b", "operator": map[string]any{"type": test.kind, "operation": "equals"}}}}
		for _, node := range []workflow.Node{
			{Type: "kilasflow.if", Parameters: map[string]any{"conditions": filter}},
			{Type: "kilasflow.switch", Parameters: map[string]any{"rules": []any{map[string]any{"conditions": filter}}}},
		} {
			node.ID, node.Name, node.TypeVersion = "s", "S", workflow.V(1)
			node.Settings = map[string]any{workflow.OldResultsSetting: test.old}
			written, _ := exportOf(t, registry(t), node)
			if rules, isSwitch := written.Parameters["rules"].(map[string]any); isSwitch {
				written.Parameters = rules["values"].([]any)[0].(map[string]any)
			}
			got := written.Parameters["conditions"].(map[string]any)["options"].(map[string]any)["version"]
			if got != test.want {
				t.Errorf("%s, %s: version = %v, want %v", name, node.Type, got, test.want)
			}
		}
	}
}

// An export writes conditions n8n's own nodes run the same way: with the names
// it has for them, and converting a value before it is compared, as here.
func TestExportedConditionsAreOnesN8nRuns(t *testing.T) {
	t.Parallel()
	imported, _ := importOne(t, "n8n-nodes-base.if", 1, `{"conditions":{"number":[
	  {"value1":"={{ $json.n }}","operation":"larger","value2":1},{"value1":"={{ $json.n }}","operation":"largerEqual","value2":1},
	  {"value1":"={{ $json.n }}","operation":"smaller","value2":1},{"value1":"={{ $json.n }}","value2":1},
	  {"value1":"={{ $json.n }}","operation":"smallerEqual","value2":1},{"value1":"={{ $json.n }}","operation":"notEqual","value2":1}]}}`)
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Nodes: []workflow.Node{imported}}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	filter, _ := exported.Document.Nodes[0].Parameters["conditions"].(map[string]any)
	names := make([]any, 0)
	for _, entry := range filter["conditions"].([]any) {
		names = append(names, entry.(map[string]any)["operator"].(map[string]any)["operation"])
	}
	if encoded, _ := json.Marshal(names); string(encoded) != `["gt","gte","lt","lt","lte","notEquals"]` {
		t.Errorf("operations = %s", encoded)
	}
	// A condition on a field by its name, as an agent or an old workflow writes
	// it, in the rule of a Switch. Written as none, it let every item through.
	byName := []any{map[string]any{"field": "n", "operator": "equals", "value": 1.0}}
	rule, _ := exportOf(t, registry(t), workflow.Node{ID: "s", Name: "S", Type: "kilasflow.switch", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"rules": []any{map[string]any{"conditions": byName}}}})
	if encoded, _ := json.Marshal(rule.Parameters); !strings.Contains(string(encoded), `"leftValue":"={{ $json.n }}","operator":{"operation":"equals","type":"string"},"rightValue":1`) ||
		!strings.Contains(string(encoded), `"typeValidation":"loose"`) {
		t.Errorf("the rule is %s, want its condition", encoded)
	}
	if options, _ := filter["options"].(map[string]any); options["typeValidation"] != "loose" {
		t.Errorf("options = %v, want loose type validation, which is how these conditions run here", options)
	}
}

// Before 3.3 the Set said "only the fields below" as include: none. It was read
// as "all fields".
func TestASetThatKeepsNoOtherFieldsKeepsNone(t *testing.T) {
	t.Parallel()
	sameResult{"n8n-nodes-base.set", 3.2, `{"include":"none","fields":{"values":[{"name":"k","stringValue":"={{ $json.id }}"}]},"options":{}}`,
		[]string{`[{"id":1,"secret":"x"}]`}, []string{`[{"k":"1"}]`}}.run(t)
}

// Versions 1 and 2 of the Set list a row under a type and convert nothing but, in
// version 2, a number that arrives as text.
func TestAnOldSetWritesWhatItsExpressionsGive(t *testing.T) {
	t.Parallel()
	for version, numeric := range map[float64]string{1: `"42"`, 2: `42`} {
		own := sameResult{"n8n-nodes-base.set", version, `{"keepOnlySet":true,"values":{
		  "string":[{"name":"list","value":"={{ $json.tags }}"},{"name":"object","value":"={{ $json.o }}"},{"name":"number","value":"={{ $json.n }}"},
		    {"name":"text","value":"=no {{ $json.n }}"},{"name":"two","value":"={{ $json.n }}{{ $json.n }}"},{"name":"plain","value":"5"}],
		  "number":[{"name":"kept","value":"={{ $json.s }}"},{"name":"numeric","value":"={{ $json.t }}"},{"name":"fixed","value":5}],
		  "boolean":[{"name":"flag","value":"={{ $json.n > 1 }}"},{"name":"on","value":true}]},"options":{}}`,
			[]string{`[{"tags":["a","b"],"o":{"x":1},"n":4,"s":"x7","t":"42"}]`},
			[]string{`[{"fixed":5,"flag":true,"kept":"x7","list":["a","b"],"number":4,"numeric":` + numeric + `,"object":{"x":1},"on":true,"plain":"5","text":"no 4","two":"44"}]`}}.run(t)
		if len(own.Unsupported) != 1 || own.Unsupported[0].Field != "values" {
			t.Errorf("issues = %+v, want one that says how the editor shows these rows", own.Unsupported)
		}
	}
	if _, own := importOne(t, "n8n-nodes-base.set", 2, `{"values":{"string":[{"name":"a","value":"x"}]}}`); len(own.Unsupported) > 0 {
		t.Errorf("issues = %+v, want none for fixed values", own.Unsupported)
	}
}

// n8n's editor writes the HTML node's template without the mark an expression
// has everywhere else. The page used to show the braces.
func TestAnHTMLTemplateIsFilledIn(t *testing.T) {
	t.Parallel()
	template := `<style>@media print{.a{color:red}}</style><p>Hi {{ $json.name }}, {{ $json.n + 1 }}</p>`
	encoded, _ := json.Marshal(map[string]any{"html": template})
	imported, own := importOne(t, "n8n-nodes-base.html", 1.2, string(encoded))
	if len(own.Unsupported) > 0 {
		t.Errorf("issues = %+v, want none", own.Unsupported)
	}
	got := outputsOf(t, imported, `[{"name":"Ada","n":1}]`)
	var items []map[string]any
	if err := json.Unmarshal([]byte(got[0]), &items); err != nil {
		t.Fatal(err)
	}
	if want := `<style>@media print{.a{color:red}}</style><p>Hi Ada, 2</p>`; items[0]["html"] != want {
		t.Errorf("html = %q, want %q", items[0]["html"], want)
	}
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Nodes: []workflow.Node{imported}}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	if back := exported.Document.Nodes[0].Parameters["html"]; back != template {
		t.Errorf("exported html = %q, want the template as it came", back)
	}
}

// The Merge says which input's items pass, and which input is enriched. Both
// were read, neither was kept to: "new rows only" passed on the old side too.
func TestAMergeKeepsTheItemsItsSettingsName(t *testing.T) {
	t.Parallel()
	left := `[{"id":1,"a":"l1","x":"L"},{"id":2,"a":"l2","x":"L"}]`
	right := `[{"id":2,"b":"r2","x":"R"},{"id":3,"b":"r3","x":"R"}]`
	combine := `{"mode":"combine","mergeByFields":{"values":[{"field1":"id","field2":"id"}]},"options":{}`
	byPosition := `{"mode":"combine","combineBy":"combineByPosition"`
	for name, test := range map[string]struct {
		version    float64
		parameters string
		want       string
	}{
		"matches of input 1": {2, combine + `,"outputDataFrom":"input1"}`, `[{"a":"l2","id":2,"x":"L"}]`},
		"matches of input 2": {2, combine + `,"outputDataFrom":"input2"}`, `[{"b":"r2","id":2,"x":"R"}]`},
		"matches of both":    {2, combine + `,"outputDataFrom":"both"}`, `[{"a":"l2","b":"r2","id":2,"x":"R"}]`},
		"only in input 1":    {2, combine + `,"joinMode":"keepNonMatches","outputDataFrom":"input1"}`, `[{"a":"l1","id":1,"x":"L"}]`},
		"only in input 2":    {2, combine + `,"joinMode":"keepNonMatches","outputDataFrom":"input2"}`, `[{"b":"r3","id":3,"x":"R"}]`},
		"enrich input 1":     {2, combine + `,"joinMode":"enrichInput1"}`, `[{"a":"l2","b":"r2","id":2,"x":"R"},{"a":"l1","id":1,"x":"L"}]`},
		"enrich input 2":     {2, combine + `,"joinMode":"enrichInput2"}`, `[{"a":"l2","b":"r2","id":2,"x":"L"},{"b":"r3","id":3,"x":"R"}]`},
		"version 1 by key":   {1, `{"mode":"mergeByKey","propertyName1":"id","propertyName2":"id"}`, `[{"a":"l1","id":1,"x":"L"},{"a":"l2","b":"r2","id":2,"x":"R"}]`},
		"version 1 by key, keep what is there": {1, `{"mode":"mergeByKey","propertyName1":"id","propertyName2":"id","overwrite":"undefined"}`,
			`[{"a":"l1","id":1,"x":"L"},{"a":"l2","b":"r2","id":2,"x":"L"}]`},
		"version 1 keep by key": {1, `{"mode":"keepKeyMatches","propertyName1":"id","propertyName2":"id"}`, `[{"a":"l2","id":2,"x":"L"}]`},
		"other names": {3, `{"mode":"combine","advanced":true,"mergeByFields":{"values":[{"field1":"a","field2":"b"},{"field1":"id","field2":"id"}]},"joinMode":"enrichInput1","options":{}}`,
			`[{"a":"l1","id":1,"x":"L"},{"a":"l2","id":2,"x":"L"}]`},
		"version 1 remove by key": {1, `{"mode":"removeKeyMatches","propertyName1":"id","propertyName2":"id"}`, `[{"a":"l1","id":1,"x":"L"}]`},
		"version 1 multiplex": {1, `{"mode":"multiplex"}`,
			`[{"a":"l1","b":"r2","id":2,"x":"R"},{"a":"l1","b":"r3","id":3,"x":"R"},{"a":"l2","b":"r2","id":2,"x":"R"},{"a":"l2","b":"r3","id":3,"x":"R"}]`},
		"version 1 by index": {1, `{"mode":"mergeByIndex","join":"inner"}`, `[{"a":"l1","b":"r2","id":2,"x":"R"},{"a":"l2","b":"r3","id":3,"x":"R"}]`},
		"by position":        {3, byPosition + `,"options":{}}`, `[{"a":"l1","b":"r2","id":2,"x":"R"},{"a":"l2","b":"r3","id":3,"x":"R"}]`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sameResult{"n8n-nodes-base.merge", test.version, test.parameters, []string{left, right}, []string{test.want}}.run(t)
		})
	}

	// The first version takes the last match, and a text of a number for the number.
	people := `[{"id":3,"n":"Citra"},{"id":1,"n":"ani"},{"id":2,"n":""}]`
	words := `[{"id":1,"w":"satu","n":"lain"},{"id":"2","w":"dua","n":"Dua"},{"id":1,"w":"uno"}]`
	for parameters, want := range map[string]string{
		`{"mode":"mergeByKey","propertyName1":"id","propertyName2":"id","overwrite":"always"}`: `[{"id":3,"n":"Citra"},{"id":1,"n":"ani","w":"uno"},{"id":"2","n":"Dua","w":"dua"}]`,
		`{"mode":"mergeByKey","propertyName1":"id","propertyName2":"id","overwrite":"blank"}`:  `[{"id":3,"n":"Citra"},{"id":1,"n":"ani","w":"uno"},{"id":2,"n":"Dua","w":"dua"}]`,
		`{"mode":"removeKeyMatches","propertyName1":"id","propertyName2":"id"}`:                `[{"id":3,"n":"Citra"}]`,
	} {
		if own := (sameResult{"n8n-nodes-base.merge", 1, parameters, []string{people, words}, []string{want}}).run(t); len(own.Unsupported) > 0 {
			t.Errorf("%s: issues = %+v, want none", parameters, own.Unsupported)
		}
	}

	longer := `[{"b":1},{"b":2},{"b":3}]`
	paired := `[{"a":1,"b":1},{"b":2},{"b":3}]`
	for _, test := range []sameResult{
		{"n8n-nodes-base.merge", 3, byPosition + `,"options":{"includeUnpaired":true}}`, []string{`[{"a":1}]`, longer}, []string{paired}},
		{"n8n-nodes-base.merge", 2, `{"mode":"combine","combinationMode":"mergeByPosition","options":{"includeUnpaired":true}}`, []string{`[{"a":1}]`, longer}, []string{paired}},
		{"n8n-nodes-base.merge", 1, `{"mode":"mergeByIndex","join":"outer"}`, []string{`[{"a":1}]`, longer}, []string{paired}},
		{"n8n-nodes-base.merge", 3, byPosition + `,"options":{}}`, []string{`[{"a":1}]`, longer}, []string{`[{"a":1,"b":1}]`}},
	} {
		if own := test.run(t); len(own.Unsupported) > 0 {
			t.Errorf("issues = %+v, want none", own.Unsupported)
		}
	}
	if _, own := importOne(t, "n8n-nodes-base.merge", 2, `{"mode":"chooseBranch","output":"empty"}`); len(own.Unsupported) != 1 || own.Unsupported[0].Field != "output" {
		t.Errorf("issues = %+v, want the single empty item named", own.Unsupported)
	}
}

// The matches come first, in the order of input 1, and then what has none. Each expected
// output is what n8n 2.50 gave for the same items.
func TestAMergeGivesItsItemsInN8nsOrder(t *testing.T) {
	t.Parallel()
	left, right := `[{"id":3,"a":0},{"id":1,"a":1},{"id":9,"a":2},{"id":2,"a":3},{"id":1,"a":4}]`, `[{"user":2,"b":0},{"user":1,"b":1},{"user":8,"b":2},{"user":3,"b":3},{"user":1,"b":4}]`
	const first = `{"a":0,"b":3,"id":3,"user":3},{"a":1,"b":1,"id":1,"user":1},{"a":3,"b":0,"id":2,"user":2},{"a":4,"b":1,"id":1,"user":1}`
	const all = `{"a":0,"b":3,"id":3,"user":3},{"a":1,"b":1,"id":1,"user":1},{"a":1,"b":4,"id":1,"user":1},{"a":3,"b":0,"id":2,"user":2},{"a":4,"b":1,"id":1,"user":1},{"a":4,"b":4,"id":1,"user":1}`
	for _, test := range []struct{ mode, matches, want string }{
		{"keepMatches", "all", all},
		{"keepMatches", "first", first},
		{"keepEverything", "all", all + `,{"a":2,"id":9},{"b":2,"user":8}`},
		{"keepEverything", "first", first + `,{"a":2,"id":9},{"b":2,"user":8},{"b":4,"user":1}`},
		{"enrichInput1", "all", all + `,{"a":2,"id":9}`},
		{"enrichInput1", "first", first + `,{"a":2,"id":9}`},
		{"enrichInput2", "all", all + `,{"b":2,"user":8}`},
		{"enrichInput2", "first", first + `,{"b":2,"user":8},{"b":4,"user":1}`},
		{"keepNonMatches", "all", `{"_source":"input1","a":2,"id":9},{"_source":"input2","b":2,"user":8}`},
	} {
		own := sameResult{"n8n-nodes-base.merge", 3.2, `{"mode":"combine","combineBy":"combineByFields","advanced":true,"mergeByFields":{"values":[{"field1":"id","field2":"user"}]},"joinMode":"` + test.mode +
			`","options":{"multipleMatches":"` + test.matches + `"}}`, []string{left, right}, []string{"[" + test.want + "]"}}.run(t)
		if len(own.Unsupported) > 0 {
			t.Errorf("%s, %s: issues = %+v, want none", test.mode, test.matches, own.Unsupported)
		}
	}
	// Version 1 joins by key in place, and its objects are not merged.
	sameResult{"n8n-nodes-base.merge", 1, `{"mode":"mergeByKey","propertyName1":"id","propertyName2":"id"}`,
		[]string{`[{"id":1,"o":{"p":1,"q":1}},{"id":2}]`, `[{"id":1,"o":{"p":2}}]`}, []string{`[{"id":1,"o":{"p":2}},{"id":2}]`}}.run(t)
}

// n8n's Merge reads the pairs of fields only when it is told to, and the
// branch under a name of its own.
func TestAnExportedMergeIsOneN8nRuns(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ parameters, want map[string]any }{
		"by fields": {map[string]any{"mode": "combineByFields", "fieldsToMatch": "id, k", "joinMode": "keepNonMatches", "outputDataFrom": "input1"},
			map[string]any{"mode": "combine", "combineBy": "combineByFields", "advanced": true, "joinMode": "keepNonMatches", "outputDataFrom": "input1", "options": map[string]any{},
				"mergeByFields": map[string]any{"values": []any{map[string]any{"field1": "id", "field2": "id"}, map[string]any{"field1": "k", "field2": "k"}}}}},
		"by position": {map[string]any{"mode": "combineByPosition", "includeUnpaired": true},
			map[string]any{"mode": "combine", "combineBy": "combineByPosition", "options": map[string]any{"includeUnpaired": true}}},
		"by other rules": {map[string]any{"mode": "combineByFields", "fieldsToMatch": "id", "fieldsInInput2": "nr", "fuzzyCompare": true, "multipleMatches": "first",
			"clash": "first", "skipEmpty": true, "mergeNested": false},
			map[string]any{"mode": "combine", "combineBy": "combineByFields", "advanced": true, "mergeByFields": map[string]any{"values": []any{map[string]any{"field1": "id", "field2": "nr"}}},
				"options": map[string]any{"fuzzyCompare": true, "multipleMatches": "first",
					"clashHandling": map[string]any{"values": map[string]any{"resolveClash": "preferInput1", "overrideEmpty": true, "mergeMode": "shallowMerge"}}}}},
		"a branch": {map[string]any{"mode": "chooseBranch", "chooseBranch": 2.0},
			map[string]any{"mode": "chooseBranch", "useDataOfInput": 2.0, "options": map[string]any{}}},
		"the first match of fields with two names": {map[string]any{"mode": "combineByFields", "fieldsToMatch": "id,k", "fieldsInInput2": "user_id,k", "multipleMatches": "first"},
			map[string]any{"mode": "combine", "combineBy": "combineByFields", "advanced": true, "options": map[string]any{"multipleMatches": "first"},
				"mergeByFields": map[string]any{"values": []any{map[string]any{"field1": "id", "field2": "user_id"}, map[string]any{"field1": "k", "field2": "k"}}}}},
	} {
		document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Nodes: []workflow.Node{
			{ID: "m", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1), Parameters: test.parameters}}}
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := exported.Document.Nodes[0].Parameters; !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s = %#v\nwant %#v", name, got, test.want)
		}
	}
}

// A field an item does not have is not a small number: "stock below 5" was
// true for every item without a stock. Version 1 of the If does count it as
// zero, and so does a null.
func TestAMissingFieldIsNotBelowANumber(t *testing.T) {
	t.Parallel()
	items := `[{"id":1},{"id":2,"stock":null},{"id":3,"stock":3},{"id":4,"stock":9}]`
	low, rest := `[{"id":2,"stock":null},{"id":3,"stock":3}]`, `[{"id":1},{"id":4,"stock":9}]`
	filter := func(operation string) string {
		return `{"options":{"caseSensitive":true,"leftValue":"","typeValidation":"strict","version":2},"combinator":"and","conditions":[
		  {"id":"a","leftValue":"={{ $json.stock }}","rightValue":5,"operator":{"type":"number","operation":"` + operation + `"}}]}`
	}
	for name, test := range map[string]sameResult{
		"if":     {"n8n-nodes-base.if", 2.2, `{"conditions":` + filter("lt") + `,"options":{}}`, []string{items}, []string{low, rest}},
		"filter": {"n8n-nodes-base.filter", 2.2, `{"conditions":` + filter("lte") + `,"options":{}}`, []string{items}, []string{low}},
		// A Filter with no condition passes every item.
		"filter with an empty list": {"n8n-nodes-base.filter", 2.2, `{"conditions":{"combinator":"and","conditions":[]},"options":{}}`, []string{items}, []string{items}},
		"filter never set":          {"n8n-nodes-base.filter", 2.2, `{}`, []string{items}, []string{items}},
		// An If sends every item to true.
		"if with an empty list": {"n8n-nodes-base.if", 2.2, `{"conditions":{"combinator":"and","conditions":[]},"options":{}}`, []string{items}, []string{items, `[]`}},
		"if never set":          {"n8n-nodes-base.if", 2.2, `{}`, []string{items}, []string{items, `[]`}},
		"switch": {"n8n-nodes-base.switch", 3.2, `{"rules":{"values":[{"conditions":` + filter("lt") + `},{"conditions":` + filter("gte") + `}]},"options":{}}`,
			[]string{items}, []string{low, `[{"id":4,"stock":9}]`}},
		"if version 1": {"n8n-nodes-base.if", 1, `{"conditions":{"number":[{"value1":"={{ $json.stock }}","operation":"smaller","value2":5}]}}`,
			[]string{items}, []string{`[{"id":1},{"id":2,"stock":null},{"id":3,"stock":3}]`, `[{"id":4,"stock":9}]`}},
		"exists": {"n8n-nodes-base.if", 2.2, `{"conditions":` + filter("exists") + `,"options":{}}`,
			[]string{items}, []string{`[{"id":3,"stock":3},{"id":4,"stock":9}]`, `[{"id":1},{"id":2,"stock":null}]`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Running the node is not enough: a required parameter left out
			// fails the compiler before the node is ever reached.
			compileImported(t, test.run(t).Document, registry(t))
		})
	}
}

// Several fields are split side by side. Only the first one was, and the
// others were gone without a word.
func TestSplitOutSplitsEveryFieldItNames(t *testing.T) {
	t.Parallel()
	items := `[{"id":1,"a":[1,2,3],"b":["x"],"rows":[{"q":1},{"q":2}]}]`
	for name, test := range map[string]sameResult{
		"two lists": {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"a, b","options":{}}`, []string{items}, []string{`[{"a":1,"b":"x"},{"a":2},{"a":3}]`}},
		"objects":   {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"a,rows","options":{}}`, []string{items}, []string{`[{"a":1,"rows":{"q":1}},{"a":2,"rows":{"q":2}},{"a":3}]`}},
		"named": {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"a,rows","options":{"destinationFieldName":"x,y"}}`, []string{items},
			[]string{`[{"x":1,"y":{"q":1}},{"x":2,"y":{"q":2}},{"x":3}]`}},
		"with a field": {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"b,a","include":"selectedOtherFields","fieldsToInclude":"id","options":{}}`, []string{items},
			[]string{`[{"a":1,"b":"x","id":1},{"a":2,"id":1},{"a":3,"id":1}]`}},
		"item lists":                {"n8n-nodes-base.itemLists", 3, `{"fieldToSplitOut":"b,a","options":{}}`, []string{items}, []string{`[{"a":1,"b":"x"},{"a":2},{"a":3}]`}},
		"as an expression names it": {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"$json.a, $json.b","options":{}}`, []string{items}, []string{`[{"a":1,"b":"x"},{"a":2},{"a":3}]`}},
		"one list":                  {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"rows","options":{}}`, []string{items}, []string{`[{"q":1},{"q":2}]`}},
		"beside a namesake": {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"body.rows","include":"allOtherFields","options":{}}`,
			[]string{`[{"rows":"kept","body":{"rows":[{"q":1}]}}]`}, []string{`[{"body":{},"body.rows":{"q":1},"rows":"kept"}]`}},
		"inside a field": {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"body.rows","options":{}}`,
			[]string{`[{"body":{"rows":[{"q":1}]}}]`}, []string{`[{"q":1}]`}},
		// Beside other fields an object stays under the name of its list, so that
		// {{ $json.rows.q }} finds it.
		"objects beside all others": {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"rows","include":"allOtherFields","options":{}}`,
			[]string{`[{"id":1,"rows":[{"q":1},{"q":2}]}]`}, []string{`[{"id":1,"rows":{"q":1}},{"id":1,"rows":{"q":2}}]`}},
		"objects beside some others": {"n8n-nodes-base.itemLists", 3, `{"fieldToSplitOut":"rows","include":"selectedOtherFields","fieldsToInclude":"id","options":{}}`,
			[]string{items}, []string{`[{"id":1,"rows":{"q":1}},{"id":1,"rows":{"q":2}}]`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			own := test.run(t)
			if len(own.Unsupported) > 0 {
				t.Errorf("issues = %+v, want none", own.Unsupported)
			}
		})
	}
}

// What the Summarize node has no setting for is said, and not only carried.
func TestSummarizeSettingsWithoutAnEqualAreNamed(t *testing.T) {
	t.Parallel()
	for field, parameters := range map[string]string{
		"options.disableDotNotation": `{"fieldsToSummarize":{"values":[{"field":"id"}]},"fieldsToSplitBy":"a, b.c","options":{"disableDotNotation":true}}`,
		"": `{"fieldsToSummarize":{"values":[{"field":"id"},{"aggregation":"append","field":"v.w","includeEmpty":true}]},"fieldsToSplitBy":"g",
		  "options":{"outputFormat":"singleItem","skipEmptySplitFields":true,"continueIfFieldNotFound":true}}`,
	} {
		for _, nodeType := range []string{"n8n-nodes-base.summarize", "n8n-nodes-base.itemLists"} {
			version := 1.0
			if nodeType == "n8n-nodes-base.itemLists" {
				version, parameters = 3, `{"operation":"summarize",`+parameters[1:]
			}
			_, own := importOne(t, nodeType, version, parameters)
			if named := len(own.Unsupported) == 1 && own.Unsupported[0].Field == field; named != (field != "") {
				t.Errorf("%s %s: issues = %+v, want %q named and nothing else", nodeType, parameters, own.Unsupported, field)
			}
		}
	}
}

// n8n runs any JavaScript in an expression. One this server cannot run fails
// the node on its first item, and the import said nothing about it.
func TestImportNamesTheExpressionsThatCannotRun(t *testing.T) {
	t.Parallel()
	for template, severity := range map[string]n8n.IssueSeverity{
		`={{ $json.a.replace(/a(?=b)/g, 'b') }}`: n8n.SeverityBlocking,
		`={{ new URL($json.a).hostname }}`:       n8n.SeverityBlocking,
		`={{ [1].map(x => { x++ }) }}`:           n8n.SeverityBlocking,
		`=Hi {{ $json.a.localeCompare('b') }}`:   n8n.SeverityBlocking,
		`={{ $evaluateExpression($json.a) }}`:    n8n.SeverityBlocking,
		`={{ $json.a || $secrets.name }}`:        n8n.SeverityLossy,
		`=Hi {{ $json.a.toTitleCase() }}`:        "",
		`={{ $jmespath($json, 'a') }}`:           "",
		`={{ $json.a.toUpperCase() }}`:           "",
		`={{ $now.minus(1, 'day').toISO() }}`:    "",
		`={{ $json.a.replace(/a/g, 'b') }}`:      "",
		`={{ new Date().toISOString() }}`:        "",
		`={{ [...$json.a, { ...$json.b }] }}`:    "",
		`=Hi {{ $json.a.split(/}}|'/).pop() }}`:  "",
		`a text with {{ new URL(x) }}`:           "",
		`={{ $('Not run yet').first().json.a }}`: "",
	} {
		t.Run(template, func(t *testing.T) {
			t.Parallel()
			value, err := json.Marshal(template)
			if err != nil {
				t.Fatal(err)
			}
			for nodeType, parameters := range map[string]string{
				"n8n-nodes-base.set":          `{"assignments":{"assignments":[{"id":"1","name":"x","type":"string","value":` + string(value) + `}]},"options":{}}`,
				"n8n-nodes-base.stopAndError": `{"errorMessage":` + string(value) + `}`,
			} {
				version := 3.4
				if nodeType != "n8n-nodes-base.set" {
					version = 1
				}
				_, own := importOne(t, nodeType, version, parameters)
				var said n8n.IssueSeverity
				for _, issue := range own.Unsupported {
					if strings.Contains(issue.Reason, "cannot be evaluated here") {
						said = issue.Severity
					}
				}
				if said != severity {
					t.Errorf("%s: severity = %q, want %q (%+v)", nodeType, said, severity, own.Unsupported)
				}
			}
		})
	}
}

// Where the item is another one here and nothing else tells, the report does.
func TestImportNamesWhatComesOutInAnotherShape(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType          string
		version           float64
		parameters, field string
	}{
		"http text in a named field": {"n8n-nodes-base.httpRequest", 4.2, `{"url":"http://h","options":{"response":{"response":{"responseFormat":"text","outputPropertyName":"raw"}}}}`, "options.response.outputPropertyName"},
		"http text":                  {"n8n-nodes-base.httpRequest", 4.2, `{"url":"http://h","options":{"response":{"response":{"responseFormat":"text"}}}}`, ""},
		"http text, full response":   {"n8n-nodes-base.httpRequest", 4.2, `{"url":"http://h","options":{"response":{"response":{"responseFormat":"text","outputPropertyName":"raw","fullResponse":true}}}}`, ""},
		"http file":                  {"n8n-nodes-base.httpRequest", 4.2, `{"url":"http://h","options":{"response":{"response":{"responseFormat":"file"}}}}`, ""},
		"http file, version 1":       {"n8n-nodes-base.httpRequest", 1, `{"url":"http://h","responseFormat":"file","options":{}}`, ""},
		"http text, version 1":       {"n8n-nodes-base.httpRequest", 1, `{"url":"http://h","responseFormat":"string","dataPropertyName":"q","options":{}}`, "dataPropertyName"},
		"time between":               {"n8n-nodes-base.dateTime", 2, `{"operation":"getTimeBetweenDates","startDate":"2026-01-01","endDate":"2026-01-02","options":{}}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, own := importOne(t, test.nodeType, test.version, test.parameters)
			if len(own.Unsupported) == 0 && test.field == "" {
				return
			}
			if len(own.Unsupported) != 1 || own.Unsupported[0].Field != test.field || own.Unsupported[0].Severity != n8n.SeverityLossy {
				t.Errorf("issues = %+v, want one lossy on %q", own.Unsupported, test.field)
			}
		})
	}
}

// A value at its default is not in an export. "Is true equal to false", with
// the false left out, sent nothing on, and a counter that an old Set starts at 0
// started at null.
func TestVersionOneValuesLeftAtTheirDefaults(t *testing.T) {
	t.Parallel()
	items := `[{"done":true,"id":1},{"done":false,"id":2}]`
	done, open := `[{"done":true,"id":1}]`, `[{"done":false,"id":2}]`
	condition := `{"conditions":{"boolean":[{"value1":"={{ $json.done }}"}]}}`
	for name, test := range map[string]sameResult{
		"if":             {"n8n-nodes-base.if", 1, condition, []string{items}, []string{open, done}},
		"filter":         {"n8n-nodes-base.filter", 1, condition, []string{items}, []string{open}},
		"switch":         {"n8n-nodes-base.switch", 1, `{"dataType":"boolean","value1":"={{ $json.done }}","rules":{"rules":[{}]}}`, []string{items}, []string{open}},
		"if zero":        {"n8n-nodes-base.if", 1, `{"conditions":{"number":[{"value1":"={{ $json.id - 1 }}","operation":"equal"}]}}`, []string{items}, []string{done, open}},
		"set 1":          {"n8n-nodes-base.set", 1, `{"keepOnlySet":true,"values":{"number":[{"name":"n"}],"boolean":[{"name":"b"}],"string":[{"name":"s"}]}}`, []string{done}, []string{`[{"b":false,"n":0,"s":""}]`}},
		"set 3.2":        {"n8n-nodes-base.set", 3.2, `{"include":"none","fields":{"values":[{"name":"s"},{"name":"b","type":"booleanValue"},{"name":"o","type":"objectValue"}]}}`, []string{done}, []string{`[{"b":true,"o":{},"s":""}]`}},
		"set 3.2 values": {"n8n-nodes-base.set", 3.2, `{"include":"none","fields":{"values":[{"name":"n","type":"numberValue","numberValue":"4"},{"name":"b","type":"booleanValue","booleanValue":"false"}]}}`, []string{done}, []string{`[{"b":false,"n":4}]`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
	}
}

// Every item leaves a Switch by the output it left by in n8n: one that matched
// no rule by the output the node names, one of a Switch that works out the
// number by that number, and a rule nobody filled in takes what reaches it.
func TestSwitchOutputsStayWhereTheyAre(t *testing.T) {
	t.Parallel()
	items := `[{"id":0,"k":"a"},{"id":1,"k":"b"},{"id":2,"k":"c"}]`
	a, b, c := `{"id":0,"k":"a"}`, `{"id":1,"k":"b"}`, `{"id":2,"k":"c"}`
	is := func(value string) string {
		return `{"conditions":{"options":{"typeValidation":"strict"},"combinator":"and","conditions":[{"leftValue":"={{ $json.k }}","rightValue":"` +
			value + `","operator":{"type":"string","operation":"equals"}}]}}`
	}
	nothing := `{"conditions":{"options":{},"combinator":"and","conditions":[]}}`
	for name, test := range map[string]sameResult{
		"fallback to the first": {"n8n-nodes-base.switch", 3.2, `{"rules":{"values":[` + is("a") + `,` + is("b") + `]},"options":{"fallbackOutput":0}}`,
			[]string{items}, []string{`[` + a + `,` + c + `]`, `[` + b + `]`}},
		"fallback to the second": {"n8n-nodes-base.switch", 1, `{"dataType":"string","value1":"={{ $json.k }}","rules":{"rules":[{"value2":"a"},{"value2":"b","output":1}]},"fallbackOutput":1}`,
			[]string{items}, []string{`[` + a + `]`, `[` + b + `,` + c + `]`}},
		"by expression": {"n8n-nodes-base.switch", 3.2, `{"mode":"expression","numberOutputs":3,"output":"={{ 2 - $json.id }}"}`,
			[]string{items}, []string{`[` + c + `]`, `[` + b + `]`, `[` + a + `]`}},
		"by expression, version 1": {"n8n-nodes-base.switch", 1, `{"mode":"expression","output":"={{ $json.id }}"}`,
			[]string{items}, []string{`[` + a + `]`, `[` + b + `]`, `[` + c + `]`, `[]`}},
		"an empty rule": {"n8n-nodes-base.switch", 3.2, `{"rules":{"values":[` + is("a") + `,` + nothing + `,` + is("c") + `]},"options":{}}`,
			[]string{items}, []string{`[` + a + `]`, `[` + b + `,` + c + `]`, `[]`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
	}
}

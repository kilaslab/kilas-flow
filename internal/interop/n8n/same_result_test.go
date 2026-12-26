package n8n_test

import (
	"context"
	"encoding/json"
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
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	definition, found := registry(t).Lookup(imported.Type, imported.TypeVersion)
	if !found {
		t.Fatalf("no definition for %s", imported.Type)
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
		Parameters: imported.Parameters, Definition: definition,
	}, given, engine.Request{})
	if err != nil {
		t.Fatalf("Execute(%s) error = %v", imported.Type, err)
	}
	written := make([]string, 0, len(output))
	for _, items := range output {
		fields := make([]map[string]any, 0, len(items))
		for _, item := range items {
			fields = append(fields, item.JSON)
		}
		encoded, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		written = append(written, string(encoded))
	}
	return written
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
		"if any":        {"n8n-nodes-base.if", 1, `{` + both + `,"combineOperation":"any"}`, []string{people}, []string{kept, others}},
		"if all":        {"n8n-nodes-base.if", 1, `{` + both + `,"combineOperation":"all"}`, []string{people}, []string{`[]`, people}},
		"if by default": {"n8n-nodes-base.if", 1, `{` + both + `}`, []string{people}, []string{`[]`, people}},
		"filter or":     {"n8n-nodes-base.filter", 1, `{` + both + `,"combineConditions":"OR"}`, []string{people}, []string{kept}},
		"filter and":    {"n8n-nodes-base.filter", 1, `{` + both + `,"combineConditions":"AND"}`, []string{people}, []string{`[]`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.run(t)
		})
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

// Versions 1 and 2 of the Set list a row under a type and convert nothing.
func TestAnOldSetWritesWhatItsExpressionsGive(t *testing.T) {
	t.Parallel()
	for _, version := range []float64{1, 2} {
		own := sameResult{"n8n-nodes-base.set", version, `{"keepOnlySet":true,"values":{
		  "string":[{"name":"list","value":"={{ $json.tags }}"},{"name":"object","value":"={{ $json.o }}"},{"name":"number","value":"={{ $json.n }}"},
		    {"name":"text","value":"=no {{ $json.n }}"},{"name":"two","value":"={{ $json.n }}{{ $json.n }}"},{"name":"plain","value":"5"}],
		  "number":[{"name":"kept","value":"={{ $json.s }}"},{"name":"fixed","value":5}],
		  "boolean":[{"name":"flag","value":"={{ $json.n > 1 }}"},{"name":"on","value":true}]},"options":{}}`,
			[]string{`[{"tags":["a","b"],"o":{"x":1},"n":4,"s":"x7"}]`},
			[]string{`[{"fixed":5,"flag":true,"kept":"x7","list":["a","b"],"number":4,"object":{"x":1},"on":true,"plain":"5","text":"no 4","two":"44"}]`}}.run(t)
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

package n8n_test

// n8n's Model Selector chooses a chat model by rules. It is the same node here,
// with a numbered input for each model.

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func modelSelectorFixture(parameters string) string {
	model := func(id, name string) string {
		return `{"id":"` + id + `","name":"` + name + `","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[0,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-main"},"options":{}}}`
	}
	return `{"name":"Router","nodes":[
	  {"id":"t","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"a","name":"Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":3.1,"position":[200,0],"parameters":{"promptType":"define","text":"Go","options":{}}},
	  {"id":"s","name":"Router","type":"@n8n/n8n-nodes-langchain.modelSelector","typeVersion":1,"position":[200,200],"parameters":` + parameters + `},
	  ` + model("m1", "Small") + `,` + model("m2", "Medium") + `,` + model("m3", "Large") + `
	],"connections":{
	  "Manual":{"main":[[{"node":"Agent","type":"main","index":0}]]},
	  "Router":{"ai_languageModel":[[{"node":"Agent","type":"ai_languageModel","index":0}]]},
	  "Small":{"ai_languageModel":[[{"node":"Router","type":"ai_languageModel","index":0}]]},
	  "Medium":{"ai_languageModel":[[{"node":"Router","type":"ai_languageModel","index":1}]]},
	  "Large":{"ai_languageModel":[[{"node":"Router","type":"ai_languageModel","index":2}]]}
	}}`
}

const selectorRulesFixture = `{"numberInputs":3,"rules":{"rule":[
  {"modelIndex":3,"conditions":{"options":{"caseSensitive":true,"leftValue":"","typeValidation":"strict","version":2},"combinator":"and",
    "conditions":[{"id":"c1","leftValue":"={{ $json.tokens }}","rightValue":1000,"operator":{"type":"number","operation":"gt"}}]}},
  {"modelIndex":"={{ $json.vip ? 2 : 1 }}","conditions":{"options":{"caseSensitive":true,"version":2},"combinator":"and","conditions":[]}}
]}}`

func TestAModelSelectorImportsAndExports(t *testing.T) {
	t.Parallel()
	result := importFixture(t, modelSelectorFixture(selectorRulesFixture))
	if issues := blockingFor(result, "Router"); len(issues) != 0 {
		t.Errorf("blocked: %+v", issues)
	}
	var selector workflow.Node
	for _, node := range result.Document.Nodes {
		if node.ID == "s" {
			selector = node
		}
	}
	if selector.Type != nodes.ModelSelectorNodeType || selector.Parameters["numberInputs"] != 3.0 {
		t.Fatalf("imported %s with %v", selector.Type, selector.Parameters)
	}
	rules, _ := selector.Parameters["rules"].(map[string]any)["rule"].([]any)
	if len(rules) != 2 {
		t.Fatalf("rules = %v", rules)
	}
	first, second := rules[0].(map[string]any), rules[1].(map[string]any)
	if first["modelIndex"] != "3" || first["conditions"] == nil {
		t.Errorf("first rule = %v", first)
	}
	// A rule with no conditions matches everything, there and here.
	if _, present := second["conditions"]; present || !reflect.DeepEqual(second["modelIndex"], map[string]any{"mode": "expression", "value": "{{ $json.vip ? 2 : 1 }}"}) {
		t.Errorf("second rule = %v", second)
	}
	catalogue := registry(t)
	result.Document.ID = "wf_router"
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Type == "kilasflow.lmChatOpenAi" {
			result.Document.Nodes[index].Credentials = map[string]string{"openAiApi": "cred"}
		}
	}
	if _, err := workflow.Compile(result.Document, catalogue); err != nil {
		t.Errorf("Compile() error = %v", err)
	}
	ports := map[string]string{}
	for _, connection := range result.Document.Connections {
		ports[connection.Source.NodeID] = connection.Target.NodeID + "." + connection.Target.Port
	}
	for source, want := range map[string]string{"m1": "s.model1", "m2": "s.model2", "m3": "s.model3", "s": "a.model"} {
		if ports[source] != want {
			t.Errorf("%s goes to %s, want %s", source, ports[source], want)
		}
	}

	exported, err := n8n.Export(result.Document, catalogue)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name != "Router" {
			continue
		}
		written, _ := json.Marshal(node.Parameters)
		var got, want map[string]any
		_ = json.Unmarshal(written, &got)
		_ = json.Unmarshal([]byte(`{"numberInputs":3,"rules":{"rule":[
		  {"modelIndex":3,"conditions":{"options":{"caseSensitive":true,"typeValidation":"strict","version":2},"combinator":"and",
		    "conditions":[{"id":"c1","leftValue":"={{ $json.tokens }}","rightValue":1000,"operator":{"type":"number","operation":"gt","singleValue":false}}]}},
		  {"modelIndex":"={{ $json.vip ? 2 : 1 }}","conditions":{"options":{"caseSensitive":true,"version":2},"combinator":"and","conditions":[]}}
		]}}`), &want)
		if node.Type != "@n8n/n8n-nodes-langchain.modelSelector" || node.TypeVersion != 1 || !reflect.DeepEqual(got, want) {
			t.Errorf("exported %s %v with %s", node.Type, node.TypeVersion, written)
		}
	}
	indexes := map[string]int{}
	for source, kinds := range exported.Document.Connections {
		for _, outputs := range kinds {
			for _, targets := range outputs {
				for _, target := range targets {
					if target.Node == "Router" {
						indexes[source] = target.Index
					}
				}
			}
		}
	}
	if want := map[string]int{"Small": 0, "Medium": 1, "Large": 2}; !reflect.DeepEqual(indexes, want) {
		t.Errorf("exported wires go to %v, want %v", indexes, want)
	}
}

// A rule whose conditions cannot be read is left out: kept without them, it
// would match every item.
func TestARuleNobodyCanReadIsNotCarried(t *testing.T) {
	t.Parallel()
	result := importFixture(t, modelSelectorFixture(`{"rules":{"rule":[{"modelIndex":2,"conditions":{"conditions":[{"leftValue":"a"}]}},{"modelIndex":1}]}}`))
	for _, node := range result.Document.Nodes {
		if node.ID != "s" {
			continue
		}
		rules, _ := node.Parameters["rules"].(map[string]any)["rule"].([]any)
		if !reflect.DeepEqual(rules, []any{map[string]any{"modelIndex": "1"}}) || node.Parameters["numberInputs"] != 2.0 {
			t.Errorf("imported %v", node.Parameters)
		}
	}
	told := false
	for _, issue := range result.Unsupported {
		told = told || issue.NodeName == "Router"
	}
	if !told {
		t.Error("the import did not say a rule was left out")
	}
}

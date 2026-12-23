package n8n_test

// n8n gives an agent and an LLM chain a second model with needsFallback, whose
// connection arrives on the second ai_languageModel input. It is the same
// switch and the same input here, so it crosses both ways.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func fallbackFixture(rootType, version, parameters string) string {
	return `{"name":"Fallback","nodes":[
	  {"id":"t","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"r","name":"Root","type":"@n8n/n8n-nodes-langchain.` + rootType + `","typeVersion":` + version + `,"position":[200,0],"parameters":` + parameters + `},
	  {"id":"m","name":"Main","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[100,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-main"},"options":{}}},
	  {"id":"s","name":"Spare","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[300,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-spare"},"options":{}}}
	],"connections":{
	  "Manual":{"main":[[{"node":"Root","type":"main","index":0}]]},
	  "Spare":{"ai_languageModel":[[{"node":"Root","type":"ai_languageModel","index":1}]]},
	  "Main":{"ai_languageModel":[[{"node":"Root","type":"ai_languageModel","index":0}]]}
	}}`
}

// modelPorts says which input of the root each model arrived on.
func modelPorts(document workflow.Document) map[string]string {
	names := map[string]string{}
	for _, node := range document.Nodes {
		names[node.ID] = node.Name
	}
	ports := map[string]string{}
	for _, connection := range document.Connections {
		if connection.Kind == workflow.ConnectionLanguageModel {
			ports[names[connection.Source.NodeID]] = connection.Target.Port
		}
	}
	return ports
}

func TestAFallbackModelImportsAndExports(t *testing.T) {
	t.Parallel()

	for _, root := range []struct{ kind, version, parameters string }{
		{"agent", "3.1", `{"promptType":"define","text":"Hi","needsFallback":true,"options":{"forceToolCallOnFirstIteration":true}}`},
		{"chainLlm", "1.9", `{"promptType":"define","text":"Hi","needsFallback":true}`},
	} {
		t.Run(root.kind, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, fallbackFixture(root.kind, root.version, root.parameters))
			for _, name := range []string{"Root", "Main", "Spare"} {
				for _, issue := range blockingFor(result, name) {
					// The models need a credential, which no import carries.
					if !strings.Contains(issue.Reason, "credential") {
						t.Errorf("blocking issue on %s: %s", name, issue.Reason)
					}
				}
			}
			imported := nodeByName(result.Document, "Root")
			if imported.Parameters["needsFallback"] != true {
				t.Errorf("needsFallback = %v, want it carried", imported.Parameters["needsFallback"])
			}
			if ports := modelPorts(result.Document); ports["Main"] != "model" || ports["Spare"] != "fallbackModel" {
				t.Errorf("models arrive on %v, want Main on model and Spare on fallbackModel", ports)
			}
			if root.kind == "agent" {
				options, _ := imported.Parameters["options"].(map[string]any)
				if options["forceToolCallOnFirstIteration"] != true {
					t.Errorf("options = %v, want the forced tool call carried", options)
				}
			}

			exported, err := n8n.Export(result.Document, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			if index := exported.Document.Connections["Spare"]["ai_languageModel"][0][0].Index; index != 1 {
				t.Errorf("the fallback goes back on input %d, want 1", index)
			}
			if index := exported.Document.Connections["Main"]["ai_languageModel"][0][0].Index; index != 0 {
				t.Errorf("the main model goes back on input %d, want 0", index)
			}
			for _, node := range exported.Document.Nodes {
				if node.Name != "Root" {
					continue
				}
				if node.Parameters["needsFallback"] != true {
					t.Errorf("exported parameters = %v, want needsFallback", node.Parameters)
				}
				if options, _ := node.Parameters["options"].(map[string]any); root.kind == "agent" && options["forceToolCallOnFirstIteration"] != true {
					t.Errorf("exported options = %v, want the forced tool call", options)
				}
			}
		})
	}
}

// n8n keeps the wire of a fallback model that was switched off again and
// ignores it. It must not land beside the main model, which takes one.
func TestALeftoverFallbackModelIsLeftOut(t *testing.T) {
	t.Parallel()

	result := importFixture(t, fallbackFixture("agent", "3.1", `{"promptType":"define","text":"Hi","options":{}}`))
	if ports := modelPorts(result.Document); len(ports) != 1 || ports["Main"] != "model" {
		t.Errorf("models arrive on %v, want only Main", ports)
	}
	noted := false
	for _, issue := range result.Unsupported {
		noted = noted || (issue.NodeName == "Root" && issue.Severity == n8n.SeverityDropped && strings.Contains(issue.Reason, `"Spare"`))
	}
	if !noted {
		t.Errorf("nothing says Spare was left out: %+v", result.Unsupported)
	}
}

func TestExportWritesTheParserSwitchAndNamesOptionsN8NDoesNotHave(t *testing.T) {
	t.Parallel()

	result := importFixture(t, agentFlagFixture("@n8n/n8n-nodes-langchain.outputParserStructured", true))
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Name == "AI Agent" {
			result.Document.Nodes[index].Parameters["options"] = map[string]any{"toolConcurrency": float64(4)}
		}
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name == "AI Agent" && node.Parameters["hasOutputParser"] != true {
			t.Errorf("exported parameters = %v, want hasOutputParser: without it n8n shows no input for the parser", node.Parameters)
		}
	}
	named := false
	for _, lossy := range exported.Lossy {
		named = named || (lossy.NodeName == "AI Agent" && lossy.Field == "options.toolConcurrency")
	}
	if !named {
		t.Errorf("lossy = %+v, want toolConcurrency named", exported.Lossy)
	}
}

package n8n_test

// n8n's AI Agent Tool is an agent another agent calls. It is the same node
// here, with its model, memory, tools and parser on the same inputs.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func agentToolFixture(version, parameters string) string {
	model := func(id, name string) string {
		return `{"id":"` + id + `","name":"` + name + `","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[0,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-main"},"options":{}}}`
	}
	return `{"name":"Team","nodes":[
	  {"id":"t","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"a","name":"Boss","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":3.1,"position":[200,0],"parameters":{"promptType":"define","text":"Go","options":{}}},
	  {"id":"s","name":"Research team","type":"@n8n/n8n-nodes-langchain.agentTool","typeVersion":` + version + `,"position":[300,200],"parameters":` + parameters + `},
	  {"id":"c","name":"Calculator","type":"@n8n/n8n-nodes-langchain.toolCalculator","typeVersion":1,"position":[300,400],"parameters":{}},
	  {"id":"p","name":"Parser","type":"@n8n/n8n-nodes-langchain.outputParserStructured","typeVersion":1.2,"position":[300,400],"parameters":{"jsonSchemaExample":"{\"found\":\"text\"}"}},
	  ` + model("m", "Model") + `,` + model("m2", "Research model") + `,` + model("m3", "Spare model") + `
	],"connections":{
	  "Manual":{"main":[[{"node":"Boss","type":"main","index":0}]]},
	  "Model":{"ai_languageModel":[[{"node":"Boss","type":"ai_languageModel","index":0}]]},
	  "Research model":{"ai_languageModel":[[{"node":"Research team","type":"ai_languageModel","index":0}]]},
	  "Spare model":{"ai_languageModel":[[{"node":"Research team","type":"ai_languageModel","index":1}]]},
	  "Parser":{"ai_outputParser":[[{"node":"Research team","type":"ai_outputParser","index":0}]]},
	  "Calculator":{"ai_tool":[[{"node":"Research team","type":"ai_tool","index":0}]]},
	  "Research team":{"ai_tool":[[{"node":"Boss","type":"ai_tool","index":0}]]}
	}}`
}

func TestAnAgentToolImportsAndExports(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"2.2", "3"} {
		result := importFixture(t, agentToolFixture(version, `{
			"toolDescription":"Researches a topic","text":"={{ $fromAI('Prompt__User_Message_', '', 'string') }}",
			"hasOutputParser":true,"needsFallback":true,
			"options":{"systemMessage":"=You research. Today is {{ $now }}","maxIterations":4,"returnIntermediateSteps":true,"enableStreaming":true}}`))
		for _, issue := range blockingFor(result, "Research team") {
			t.Errorf("version %s blocks: %+v", version, issue)
		}
		var tool workflow.Node
		for _, node := range result.Document.Nodes {
			if node.ID == "s" {
				tool = node
			}
		}
		if tool.Type != nodes.AgentToolNodeType || tool.Parameters["toolName"] != "Research_team" || tool.Parameters["toolDescription"] != "Researches a topic" ||
			tool.Parameters["maxIterations"] != 4.0 || tool.Parameters["needsFallback"] != true || !expression.IsExpression(tool.Parameters["systemMessage"]) {
			t.Errorf("imported %s with %v", tool.Type, tool.Parameters)
		}
		if calls, err := ai.ExtractFromAI(tool.Parameters); err != nil || len(calls) != 1 || calls[0].Key != "Prompt__User_Message_" {
			t.Errorf("the model fills in %+v (%v)", calls, err)
		}
		for _, key := range []string{"returnIntermediateSteps", "enableStreaming"} {
			if _, present := tool.Parameters[key]; present {
				t.Errorf("%s was carried although the node has none", key)
			}
		}
		ports := map[string]string{}
		for _, connection := range result.Document.Connections {
			ports[connection.Source.NodeID] = connection.Target.NodeID + "." + connection.Target.Port
		}
		for source, want := range map[string]string{"m2": "s.model", "m3": "s.fallbackModel", "p": "s.outputParser", "c": "s.tools", "s": "a.tools"} {
			if ports[source] != want {
				t.Errorf("%s goes to %s, want %s", source, ports[source], want)
			}
		}

		exported, err := n8n.Export(result.Document, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range exported.Document.Nodes {
			if node.Name != "Research team" {
				continue
			}
			options, _ := node.Parameters["options"].(map[string]any)
			if node.Type != "@n8n/n8n-nodes-langchain.agentTool" || workflowVersion(node.TypeVersion) != version ||
				node.Parameters["text"] != "={{ $fromAI('Prompt__User_Message_', '', 'string') }}" || node.Parameters["toolDescription"] != "Researches a topic" ||
				node.Parameters["hasOutputParser"] != true || node.Parameters["needsFallback"] != true || options["maxIterations"] != 4.0 {
				t.Errorf("exported %s %v with %v", node.Type, node.TypeVersion, node.Parameters)
			}
			if _, present := node.Parameters["promptType"]; present {
				t.Error("n8n's agent tool has no promptType")
			}
		}
	}
}

func workflowVersion(version float64) string {
	if version == 3 {
		return "3"
	}
	return "2.2"
}

// A tool nobody described or gave a prompt still says what it is for, and gets
// a task instead of the calling agent's own question.
func TestAnEmptyAgentToolIsFilledIn(t *testing.T) {
	t.Parallel()
	result := importFixture(t, agentToolFixture("3", `{"options":{}}`))
	for _, node := range result.Document.Nodes {
		if node.ID != "s" {
			continue
		}
		description, _ := node.Parameters["toolDescription"].(string)
		if !strings.Contains(description, "Research team") {
			t.Errorf("description = %q", description)
		}
		if calls, err := ai.ExtractFromAI(node.Parameters); err != nil || len(calls) != 1 || calls[0].Key != "task" {
			t.Errorf("the model fills in %+v (%v)", calls, err)
		}
	}
	told := map[string]bool{}
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Research team" {
			told[issue.Field] = true
		}
		// The spare model is wired but switched off, as n8n keeps it.
		if issue.Field == "connections" && issue.Severity != n8n.SeverityDropped {
			t.Errorf("the wire of a fallback that is off is reported as %+v", issue)
		}
	}
	if !told["toolDescription"] || !told["text"] {
		t.Errorf("the import told %v", told)
	}
}

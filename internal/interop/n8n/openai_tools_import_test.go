package n8n_test

// n8n's OpenAI node calls the tools wired to its Message a Model step, and
// templates hang a Wikipedia tool off it. The edge used to be held back
// because the node declared no tools port, which left the tool disconnected
// from the trigger.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func openAiWithWikipediaFixture(resource, operation string) string {
	return `{
	  "name": "OpenAI with Wikipedia",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"OpenAI","type":"@n8n/n8n-nodes-langchain.openAi","typeVersion":1.8,"position":[220,0],
	     "parameters":{"resource":"` + resource + `","operation":"` + operation + `",
	       "modelId":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},
	       "messages":{"values":[{"content":"Who wrote Max Havelaar? Look it up."}]},
	       "options":{"maxToolsIterations":4}}},
	    {"id":"c","name":"Wikipedia","type":"@n8n/n8n-nodes-langchain.toolWikipedia","typeVersion":1,"position":[220,220],"parameters":{}}
	  ],
	  "connections": {
	    "Manual": {"main": [[{"node":"OpenAI","type":"main","index":0}]]},
	    "Wikipedia": {"ai_tool": [[{"node":"OpenAI","type":"ai_tool","index":0}]]}
	  }
	}`
}

func TestAToolWiredToTheOpenAiNodeImportsWithItsEdge(t *testing.T) {
	t.Parallel()

	result := importFixture(t, openAiWithWikipediaFixture("text", "message"))
	openAi := nodeByName(result.Document, "OpenAI")
	wikipedia := nodeByName(result.Document, "Wikipedia")
	if openAi.Type != n8n.OpenAIAppNodeType || wikipedia.Type != nodes.WikipediaToolNodeType {
		t.Fatalf("imported as %q and %q, want the OpenAI node and the native Wikipedia tool", openAi.Type, wikipedia.Type)
	}
	var edge *workflow.Connection
	for index, connection := range result.Document.Connections {
		if connection.Kind == workflow.ConnectionTool && connection.Source.NodeID == wikipedia.ID {
			edge = &result.Document.Connections[index]
		}
	}
	if edge == nil || edge.Target.NodeID != openAi.ID || edge.Target.Port != "tools" || edge.Source.Port != "tool" {
		t.Fatalf("connections = %#v, want the Wikipedia tool wired to the OpenAI node's tools port", result.Document.Connections)
	}
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Reason, "held back") || strings.Contains(issue.Reason, "disconnected") {
			t.Errorf("issue = %#v, want no edge held back and no node left disconnected", issue)
		}
	}
	for _, name := range []string{"OpenAI", "Wikipedia"} {
		if blocking := blockingFor(result, name); len(blocking) != 0 {
			t.Errorf("%s blocking issues = %#v, want none", name, blocking)
		}
	}
	if options, _ := openAi.Parameters["options"].(map[string]any); options["maxToolsIterations"] != 4.0 {
		t.Errorf("options = %#v, want the tool loop's bound carried", openAi.Parameters["options"])
	}
	// What the user does next — attach a credential — leaves a graph the
	// compiler accepts with the tool on its port.
	compiled := result.Document
	compiled.ID = "wf_openai_tools"
	compiled.Nodes = append([]workflow.Node(nil), result.Document.Nodes...)
	for index := range compiled.Nodes {
		if compiled.Nodes[index].ID == openAi.ID {
			compiled.Nodes[index].Credentials = map[string]string{"openAiApi": "cred"}
		}
	}
	if _, err := workflow.Compile(compiled, registry(t)); err != nil {
		t.Fatalf("Compile() error = %v, want the imported graph to compile", err)
	}

	// And back out: the edge returns as n8n wrote it, and so does the bound.
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	targets := exported.Document.Connections["Wikipedia"]["ai_tool"]
	if len(targets) != 1 || len(targets[0]) != 1 || targets[0][0].Node != "OpenAI" || targets[0][0].Type != "ai_tool" || targets[0][0].Index != 0 {
		t.Fatalf("exported Wikipedia connections = %#v, want one ai_tool edge to OpenAI", exported.Document.Connections["Wikipedia"])
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name != "OpenAI" {
			continue
		}
		if options, _ := candidate.Parameters["options"].(map[string]any); options["maxToolsIterations"] != 4.0 {
			t.Errorf("exported options = %#v, want maxToolsIterations written back", candidate.Parameters["options"])
		}
	}
}

func TestAToolOnAMediaOperationOfTheOpenAiNodeIsStillHeldBack(t *testing.T) {
	t.Parallel()

	// n8n draws no tools input on a media operation, so an edge there is a
	// document n8n itself would not run; it is reported, not wired.
	result := importFixture(t, openAiWithWikipediaFixture("image", "analyze"))
	held := false
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Reason, "held back") && strings.Contains(issue.Reason, "ai_tool") {
			held = true
		}
	}
	if !held {
		t.Fatalf("issues = %#v, want the ai_tool edge on image/analyze held back", result.Unsupported)
	}
}

func TestTheGeminiNodeCarriesNoToolBound(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Gemini",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Gemini","type":"@n8n/n8n-nodes-langchain.googleGemini","typeVersion":1,"position":[220,0],
	     "parameters":{"modelId":{"__rl":true,"mode":"list","value":"models/gemini-2.5-flash"},
	       "messages":{"values":[{"content":"hi"}]},"options":{"maxToolsIterations":4,"temperature":0.2}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Gemini","type":"main","index":0}]]}}
	}`)
	options, _ := nodeByName(result.Document, "Gemini").Parameters["options"].(map[string]any)
	if _, carried := options["maxToolsIterations"]; carried {
		t.Errorf("options = %#v, want no tool bound on a node that takes no tools", options)
	}
}

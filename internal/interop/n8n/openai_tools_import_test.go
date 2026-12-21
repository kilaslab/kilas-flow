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

// openAiToolsFixture is the OpenAI node at typeVersion version with a
// Wikipedia tool wired to it; extra is spliced into its parameters.
func openAiToolsFixture(version, extra string) string {
	return `{
	  "name": "OpenAI with Wikipedia",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"OpenAI","type":"@n8n/n8n-nodes-langchain.openAi","typeVersion":` + version + `,"position":[220,0],
	     "parameters":{"resource":"text","operation":"message",
	       "modelId":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},
	       "messages":{"values":[{"content":"Who wrote Max Havelaar? Look it up."}]}` + extra + `}},
	    {"id":"c","name":"Wikipedia","type":"@n8n/n8n-nodes-langchain.toolWikipedia","typeVersion":1,"position":[220,220],"parameters":{}}
	  ],
	  "connections": {
	    "Manual": {"main": [[{"node":"OpenAI","type":"main","index":0}]]},
	    "Wikipedia": {"ai_tool": [[{"node":"OpenAI","type":"ai_tool","index":0}]]}
	  }
	}`
}

func TestAnOpenAiNodeOlderThanTheToolBoundImportsWithNone(t *testing.T) {
	t.Parallel()

	// n8n added Max Tool Calls Iterations at 1.5; before it the node looped
	// on tool calls with no bound and ignored the option, so 1.4 arrives
	// with 0 (this server's own cap), even over an option it carried.
	for _, extra := range []string{``, `,"options":{"maxToolsIterations":4,"temperature":0.2}`} {
		result := importFixture(t, openAiToolsFixture("1.4", extra))
		openAi := nodeByName(result.Document, "OpenAI")
		options, _ := openAi.Parameters["options"].(map[string]any)
		if value, set := options["maxToolsIterations"]; !set || value != 0.0 {
			t.Errorf("options%s = %#v, want maxToolsIterations 0 on a 1.4 node with a tool", extra, openAi.Parameters["options"])
		}
		if extra != "" && options["temperature"] != 0.2 {
			t.Errorf("options = %#v, want the other options kept", options)
		}
		noted := false
		for _, issue := range result.Unsupported {
			noted = noted || (issue.NodeName == "OpenAI" && issue.Field == "options.maxToolsIterations" && issue.Severity == n8n.SeverityLossy)
		}
		if !noted {
			t.Errorf("issues = %#v, want the missing bound noted", result.Unsupported)
		}
		if blocking := blockingFor(result, "OpenAI"); len(blocking) != 0 {
			t.Errorf("blocking = %#v, want none", blocking)
		}
	}

	// From 1.5 the option is n8n's own: unset stays unset (both sides read
	// it as 15) and a value set is carried as it is.
	result := importFixture(t, openAiToolsFixture("1.5", ``))
	if options, _ := nodeByName(result.Document, "OpenAI").Parameters["options"].(map[string]any); options != nil {
		if _, set := options["maxToolsIterations"]; set {
			t.Errorf("options = %#v, want no bound written on a 1.5 node that set none", options)
		}
	}
	result = importFixture(t, openAiToolsFixture("1.5", `,"options":{"maxToolsIterations":4}`))
	if options, _ := nodeByName(result.Document, "OpenAI").Parameters["options"].(map[string]any); options["maxToolsIterations"] != 4.0 {
		t.Errorf("options = %#v, want the 1.5 node's own bound", options)
	}

	// A 1.4 node with no tool makes one model call either way: left as is.
	result = importFixture(t, `{
	  "name": "OpenAI alone",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"OpenAI","type":"@n8n/n8n-nodes-langchain.openAi","typeVersion":1.4,"position":[220,0],
	     "parameters":{"resource":"text","operation":"message",
	       "modelId":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},
	       "messages":{"values":[{"content":"hi"}]}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"OpenAI","type":"main","index":0}]]}}
	}`)
	if options, _ := nodeByName(result.Document, "OpenAI").Parameters["options"].(map[string]any); options != nil {
		if _, set := options["maxToolsIterations"]; set {
			t.Errorf("options = %#v, want no bound written on a node without tools", options)
		}
	}
}

func TestAToolWiredToAnOpenAiNodeThatHidesItsToolsIsHeldBack(t *testing.T) {
	t.Parallel()

	// hideTools "hide" removes the Tools input in n8n and sends the model no
	// tools, so the wire is one n8n never followed.
	result := importFixture(t, openAiToolsFixture("1.8", `,"hideTools":"hide"`))
	openAi := nodeByName(result.Document, "OpenAI")
	wikipedia := nodeByName(result.Document, "Wikipedia")
	for _, connection := range result.Document.Connections {
		if connection.Kind == workflow.ConnectionTool {
			t.Fatalf("connections = %#v, want no tool wired to a node that hides its tools", result.Document.Connections)
		}
	}
	held := false
	for _, issue := range result.Unsupported {
		held = held || (issue.NodeName == "Wikipedia" && strings.Contains(issue.Reason, "held back") &&
			strings.Contains(issue.Reason, "ai_tool") && strings.Contains(issue.Reason, "hideTools"))
	}
	if !held {
		t.Fatalf("issues = %#v, want the ai_tool edge held back with hideTools named", result.Unsupported)
	}
	// The tool n8n never called is switched off, and nothing blocks.
	if !wikipedia.Disabled {
		t.Errorf("Wikipedia = %#v, want it switched off as n8n never ran it", wikipedia)
	}
	for _, name := range []string{"OpenAI", "Wikipedia"} {
		if blocking := blockingFor(result, name); len(blocking) != 0 {
			t.Errorf("%s blocking issues = %#v, want none", name, blocking)
		}
	}
	if openAi.Disabled {
		t.Errorf("OpenAI = %#v, want the message step itself kept on", openAi)
	}

	// Any other value of hideTools leaves the wire as n8n drew it.
	result = importFixture(t, openAiToolsFixture("1.8", `,"hideTools":""`))
	wired := false
	for _, connection := range result.Document.Connections {
		wired = wired || connection.Kind == workflow.ConnectionTool
	}
	if !wired {
		t.Errorf("connections = %#v, want the tool wired when hideTools is not \"hide\"", result.Document.Connections)
	}
}

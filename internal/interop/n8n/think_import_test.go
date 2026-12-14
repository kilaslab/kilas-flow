package n8n_test

// FEAT-nq1vsx: n8n's Think tool imports as the native scratchpad tool, so an
// agent template that hands its model a "think" step (template 2800) runs
// rather than stopping on a placeholder.

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

func thinkAgentFixture(thinkParameters string) string {
	return `{
	  "name": "Thinking agent",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":1.7,"position":[220,0],"parameters":{"promptType":"define","text":"Plan, then answer."}},
	    {"id":"c","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-5-mini"}}},
	    {"id":"d","name":"Think","type":"@n8n/n8n-nodes-langchain.toolThink","typeVersion":1,"position":[420,200],"parameters":` + thinkParameters + `}
	  ],
	  "connections": {
	    "Manual": {"main": [[{"node":"Agent","type":"main","index":0}]]},
	    "Model": {"ai_languageModel": [[{"node":"Agent","type":"ai_languageModel","index":0}]]},
	    "Think": {"ai_tool": [[{"node":"Agent","type":"ai_tool","index":0}]]}
	  }
	}`
}

func TestTheThinkToolImportsAsTheNativeScratchpad(t *testing.T) {
	t.Parallel()

	result := importFixture(t, thinkAgentFixture(`{}`))
	think := nodeByName(result.Document, "Think")
	if think.Type != nodes.ThinkToolNodeType {
		t.Fatalf("imported as %q, want %q", think.Type, nodes.ThinkToolNodeType)
	}
	if think.Parameters["toolName"] != "Think" {
		t.Errorf("toolName = %#v, want the node's name", think.Parameters["toolName"])
	}
	// No description in n8n means n8n's default prompt, which is what the
	// model must still be told.
	if think.Parameters["toolDescription"] != nodes.DefaultThinkToolDescription {
		t.Errorf("toolDescription = %#v, want n8n's default wording", think.Parameters["toolDescription"])
	}
	if blocking := blockingFor(result, "Think"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
}

func TestTheThinkToolKeepsItsDescriptionBothWays(t *testing.T) {
	t.Parallel()

	result := importFixture(t, thinkAgentFixture(`{"description":"Write down a plan before you call any other tool."}`))
	think := nodeByName(result.Document, "Think")
	if think.Parameters["toolDescription"] != "Write down a plan before you call any other tool." {
		t.Fatalf("toolDescription = %#v, want the author's own wording", think.Parameters["toolDescription"])
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name != "Think" {
			continue
		}
		if candidate.Type != "@n8n/n8n-nodes-langchain.toolThink" {
			t.Fatalf("exported as %q, want n8n's Think tool", candidate.Type)
		}
		if candidate.Parameters["description"] != "Write down a plan before you call any other tool." {
			t.Fatalf("exported parameters = %#v, want the description back", candidate.Parameters)
		}
		return
	}
	t.Fatalf("the Think tool was not exported: %#v", exported.Document.Nodes)
}

package n8n_test

// n8n's agent and LLM chain take an output parser on an optional input. With
// the "require specific output format" switch on and nothing connected, n8n
// answers with the model's text, as the imported node does, so the switch is
// a note. A parser that was connected and did not survive changes the answer,
// so that one is never settled as a note.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

const unconnectedParserNote = "switch was on with no parser connected"

func agentFlagFixture(parser string, wired bool) string {
	nodes := `{"id":"m","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"a","name":"AI Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":2,"position":[200,0],
     "parameters":{"promptType":"define","text":"Hi","hasOutputParser":true}},
    {"id":"c","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[200,200],
     "parameters":{"model":"gpt-4o-mini","options":{}}}`
	connections := `"Manual":{"main":[[{"node":"AI Agent","type":"main","index":0}]]},
    "Model":{"ai_languageModel":[[{"node":"AI Agent","type":"ai_languageModel","index":0}]]}`
	if parser != "" {
		nodes += `,{"id":"p","name":"Parser","type":"` + parser + `","typeVersion":1,"position":[400,200],"parameters":{}}`
		if wired {
			connections += `,"Parser":{"ai_outputParser":[[{"node":"AI Agent","type":"ai_outputParser","index":0}]]}`
		}
	}
	return `{"name":"Parser flag","nodes":[` + nodes + `],"connections":{` + connections + `}}`
}

func parserFlag(result n8n.ImportResult) (n8n.ImportIssue, bool) {
	for _, issue := range result.Unsupported {
		if issue.NodeName == "AI Agent" && issue.Field == "hasOutputParser" {
			return issue, true
		}
	}
	return n8n.ImportIssue{}, false
}

func TestAnAgentWithTheParserSwitchOnAndNothingConnectedIsANote(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		fixture string
	}{
		{"no parser node at all", agentFlagFixture("", false)},
		// A parser on the canvas that feeds nothing is not connected either.
		{"a parser node left unwired", agentFlagFixture("@n8n/n8n-nodes-langchain.outputParserStructured", false)},
	} {
		result := importFixture(t, test.fixture)
		flag, found := parserFlag(result)
		if !found || flag.Severity != n8n.SeverityDropped || !strings.Contains(flag.Reason, unconnectedParserNote) {
			t.Errorf("%s: hasOutputParser = %+v (found %v), want a dropped note", test.name, flag, found)
		}
		for _, issue := range blockingFor(result, "AI Agent") {
			t.Errorf("%s: the agent still has a blocking issue: %+v", test.name, issue)
		}
	}
}

func TestAConnectedParserIsNeverSettledAsANote(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		parser string
	}{
		// Imports and keeps its edge, so the flag is answered by the edge.
		{"a parser that imports", "@n8n/n8n-nodes-langchain.outputParserStructured"},
		// Has no mapping here: the answer would change, so something must
		// still block the workflow.
		{"a parser with no mapping", "@n8n/n8n-nodes-langchain.outputParserNoSuchKind"},
	} {
		result := importFixture(t, agentFlagFixture(test.parser, true))
		if flag, found := parserFlag(result); found && strings.Contains(flag.Reason, unconnectedParserNote) {
			t.Errorf("%s: a connected parser was settled as a note: %+v", test.name, flag)
		}
		if test.parser == "@n8n/n8n-nodes-langchain.outputParserNoSuchKind" {
			blocking := false
			for _, issue := range result.Unsupported {
				blocking = blocking || issue.Severity == n8n.SeverityBlocking
			}
			if !blocking {
				t.Errorf("%s: nothing blocks a workflow whose parser did not import: %+v", test.name, result.Unsupported)
			}
		}
	}
}

func TestAChainWithTheParserSwitchOnAndNothingConnectedIsANote(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{"name":"Chain","nodes":[
    {"id":"m","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"c","name":"Chain","type":"@n8n/n8n-nodes-langchain.chainLlm","typeVersion":1.5,"position":[200,0],
     "parameters":{"promptType":"define","text":"Hi","hasOutputParser":true}},
    {"id":"l","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[200,200],
     "parameters":{"model":"gpt-4o-mini","options":{}}}],
    "connections":{"Manual":{"main":[[{"node":"Chain","type":"main","index":0}]]},
     "Model":{"ai_languageModel":[[{"node":"Chain","type":"ai_languageModel","index":0}]]}}}`)
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Chain" && issue.Field == "hasOutputParser" &&
			(issue.Severity != n8n.SeverityDropped || !strings.Contains(issue.Reason, unconnectedParserNote)) {
			t.Errorf("chain hasOutputParser = %+v, want a dropped note", issue)
		}
	}
	for _, issue := range blockingFor(result, "Chain") {
		t.Errorf("the chain still has a blocking issue: %+v", issue)
	}
}

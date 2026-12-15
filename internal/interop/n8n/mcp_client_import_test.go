package n8n_test

// FEAT-qf0hsa: n8n's MCP Client tool carries its tool selection — including
// "every tool except" — and says when it reached its server over SSE.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func mcpClientFixture(typeVersion string, parameters string) string {
	return `{
	  "name": "MCP agent",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":1.7,"position":[220,0],"parameters":{"promptType":"define","text":"Use the tools."}},
	    {"id":"c","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-5-mini"}}},
	    {"id":"d","name":"MCP","type":"@n8n/n8n-nodes-langchain.mcpClientTool","typeVersion":` + typeVersion + `,"position":[420,200],"parameters":` + parameters + `}
	  ],
	  "connections": {
	    "Manual": {"main": [[{"node":"Agent","type":"main","index":0}]]},
	    "Model": {"ai_languageModel": [[{"node":"Agent","type":"ai_languageModel","index":0}]]},
	    "MCP": {"ai_tool": [[{"node":"Agent","type":"ai_tool","index":0}]]}
	  }
	}`
}

func mcpIssues(result n8n.ImportResult, severity n8n.IssueSeverity) []n8n.ImportIssue {
	var found []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "MCP" && issue.Severity == severity {
			found = append(found, issue)
		}
	}
	return found
}

func exportedMCP(t *testing.T, document workflow.Document) map[string]any {
	t.Helper()
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "MCP" {
			if candidate.Type != "@n8n/n8n-nodes-langchain.mcpClientTool" {
				t.Fatalf("exported as %q, want n8n's MCP Client tool", candidate.Type)
			}
			return candidate.Parameters
		}
	}
	t.Fatalf("the MCP tool was not exported: %#v", exported.Document.Nodes)
	return nil
}

func TestAnN8NMCPToolThatHidesToolsKeepsThemHidden(t *testing.T) {
	t.Parallel()

	result := importFixture(t, mcpClientFixture("1.2", `{"endpointUrl":"https://mcp.example.com/mcp",
		"include":"except","excludeTools":["delete_everything","send_email"]}`))
	mcp := nodeByName(result.Document, "MCP")
	if mcp.Type != nodes.MCPClientToolNodeType {
		t.Fatalf("imported as %q, want %q", mcp.Type, nodes.MCPClientToolNodeType)
	}
	if got := mcp.Parameters["excludeTools"]; got != "delete_everything,send_email" {
		t.Errorf("excludeTools = %#v, want the two hidden tools", got)
	}
	if _, set := mcp.Parameters["tools"]; set {
		t.Errorf("tools = %#v, want every other tool exposed", mcp.Parameters["tools"])
	}
	if issues := mcpIssues(result, n8n.SeverityLossy); len(issues) != 0 {
		t.Errorf("lossy issues = %#v, want none for an exclusion that is carried", issues)
	}

	parameters := exportedMCP(t, result.Document)
	if parameters["include"] != "except" {
		t.Errorf("exported include = %#v, want except", parameters["include"])
	}
	excluded, _ := parameters["excludeTools"].([]any)
	if len(excluded) != 2 || excluded[0] != "delete_everything" || excluded[1] != "send_email" {
		t.Errorf("exported excludeTools = %#v, want the two names back", parameters["excludeTools"])
	}
	if parameters["serverTransport"] != "httpStreamable" {
		t.Errorf("exported serverTransport = %#v, want httpStreamable", parameters["serverTransport"])
	}
}

func TestAnN8NMCPToolSelectionRoundTrips(t *testing.T) {
	t.Parallel()

	result := importFixture(t, mcpClientFixture("1.2", `{"endpointUrl":"https://mcp.example.com/mcp",
		"include":"selected","includeTools":["search","fetch"]}`))
	mcp := nodeByName(result.Document, "MCP")
	if got := mcp.Parameters["tools"]; got != "search,fetch" {
		t.Errorf("tools = %#v, want the selected names", got)
	}
	parameters := exportedMCP(t, result.Document)
	selected, _ := parameters["includeTools"].([]any)
	if parameters["include"] != "selected" || len(selected) != 2 {
		t.Errorf("exported selection = %#v / %#v, want selected search, fetch", parameters["include"], parameters["includeTools"])
	}
}

// A node that both selects and hides exports as n8n's single mode with the
// hidden names taken out of the selection, which exposes the same tools.
func TestBothListsExportAsTheSelectionLessTheHiddenTools(t *testing.T) {
	t.Parallel()

	result := importFixture(t, mcpClientFixture("1.2", `{"endpointUrl":"https://mcp.example.com/mcp",
		"include":"selected","includeTools":["search","fetch","delete"]}`))
	mcp := nodeByName(result.Document, "MCP")
	mcp.Parameters["excludeTools"] = "delete"
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].Name == "MCP" {
			result.Document.Nodes[index] = mcp
		}
	}
	parameters := exportedMCP(t, result.Document)
	selected, _ := parameters["includeTools"].([]any)
	if parameters["include"] != "selected" || len(selected) != 2 || selected[0] != "search" || selected[1] != "fetch" {
		t.Errorf("exported selection = %#v / %#v, want selected search, fetch", parameters["include"], parameters["includeTools"])
	}
	if _, present := parameters["excludeTools"]; present {
		t.Errorf("exported excludeTools = %#v, want it folded into the selection", parameters["excludeTools"])
	}
}

// What this server's exporter wrote before it used n8n's names still imports.
func TestTheEarlierExportSpellingStillImports(t *testing.T) {
	t.Parallel()

	result := importFixture(t, mcpClientFixture("1.2", `{"endpointUrl":"https://mcp.example.com/mcp",
		"toolsToInclude":"selected","includeTools":["search"]}`))
	if got := nodeByName(result.Document, "MCP").Parameters["tools"]; got != "search" {
		t.Errorf("tools = %#v, want the selection read from toolsToInclude", got)
	}
}

// n8n reached the server over SSE at version 1 (sseEndpoint), at 1.1 by
// default, and wherever serverTransport says so; each import says so.
func TestAnN8NMCPToolOnSSEIsNamedAtImport(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, version, parameters string
		sse                       bool
	}{
		{"version 1", "1", `{"sseEndpoint":"https://mcp.example.com/sse"}`, true},
		{"version 1.1 default", "1.1", `{"endpointUrl":"https://mcp.example.com/sse"}`, true},
		{"explicit sse", "1.2", `{"endpointUrl":"https://mcp.example.com/sse","serverTransport":"sse"}`, true},
		{"version 1.1 streamable", "1.1", `{"endpointUrl":"https://mcp.example.com/mcp","serverTransport":"httpStreamable"}`, false},
		{"version 1.2 default", "1.2", `{"endpointUrl":"https://mcp.example.com/mcp"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := importFixture(t, mcpClientFixture(test.version, test.parameters))
			named := false
			for _, issue := range mcpIssues(result, n8n.SeverityLossy) {
				if strings.Contains(issue.Reason, "SSE") {
					named = true
				}
			}
			if named != test.sse {
				t.Errorf("SSE named = %v, want %v: %#v", named, test.sse, result.Unsupported)
			}
			if got := nodeByName(result.Document, "MCP").Parameters["serverUrl"]; got == nil {
				t.Errorf("serverUrl not carried")
			}
		})
	}
}

package n8n_test

// The community MCP client (n8n-nodes-mcp): its agent-tool node imports onto
// KilasFlow's MCP Client Tool. Every fixture here is a synthetic workflow
// written for these tests, in the shape the package's agent templates take: a
// List Tools node and an Execute Tool node on one agent and one server.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// communityMCPNode is one n8n-nodes-mcp.mcpClientTool node.
func communityMCPNode(name, parameters, credentials string) string {
	node := `{"id":"` + strings.ReplaceAll(strings.ToLower(name), " ", "-") + `","name":"` + name +
		`","type":"n8n-nodes-mcp.mcpClientTool","typeVersion":1,"position":[400,200],"parameters":` + parameters
	if credentials != "" {
		node += `,"credentials":` + credentials
	}
	return node + `}`
}

// communityMCPAgent is an agent with the given MCP nodes on its tools port.
func communityMCPAgent(mcpNodes ...string) string {
	connections := ""
	for _, raw := range mcpNodes {
		name := raw[strings.Index(raw, `"name":"`)+len(`"name":"`):]
		name = name[:strings.Index(name, `"`)]
		connections += `,"` + name + `": {"ai_tool": [[{"node":"AI Agent","type":"ai_tool","index":0}]]}`
	}
	return `{
	  "name": "MCP agent",
	  "nodes": [
	    {"id":"a","name":"When chat message received","type":"@n8n/n8n-nodes-langchain.chatTrigger","typeVersion":1.1,"position":[0,0],"parameters":{"options":{}},"webhookId":"c0ffee00-0000-4000-8000-000000000001"},
	    {"id":"b","name":"AI Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":1.7,"position":[220,0],"parameters":{"options":{"systemMessage":"Use the tools."}}},
	    {"id":"c","name":"OpenAI Chat Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[160,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}},
	    ` + strings.Join(mcpNodes, ",\n\t    ") + `
	  ],
	  "connections": {
	    "When chat message received": {"main": [[{"node":"AI Agent","type":"main","index":0}]]},
	    "OpenAI Chat Model": {"ai_languageModel": [[{"node":"AI Agent","type":"ai_languageModel","index":0}]]}` + connections + `
	  }
	}`
}

// The package's own shapes: a listing tool, left at its default operation,
// and an executing tool whose tool and arguments the model fills.
const (
	mcpListParameters    = `{"descriptionType":"manual","toolDescription":"Lists the tools the search server offers"}`
	mcpExecuteParameters = `{"descriptionType":"manual","toolDescription":"Runs one of the search server's tools",
	  "operation":"executeTool","toolName":"={{ $fromAI('tool', 'the name of the tool to run', 'string') }}",
	  "toolParameters":"={{ /*n8n-auto-generated-fromAI-override*/ $fromAI('Tool_Parameters', ` + "``" + `, 'json') }}"}`
)

func withConnection(parameters, connectionType string) string {
	return strings.Replace(parameters, "{", `{"connectionType":"`+connectionType+`",`, 1)
}

func mcpIssuesOf(result n8n.ImportResult, name string) []n8n.ImportIssue {
	var found []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == name {
			found = append(found, issue)
		}
	}
	return found
}

func mcpIssueOn(result n8n.ImportResult, name, field string) (n8n.ImportIssue, bool) {
	for _, issue := range mcpIssuesOf(result, name) {
		if issue.Field == field {
			return issue, true
		}
	}
	return n8n.ImportIssue{}, false
}

// compileWithServer compiles an import as its author would run it once the
// Server URL is set on every MCP tool that runs.
func compileWithServer(t *testing.T, document workflow.Document) {
	t.Helper()
	for index, imported := range document.Nodes {
		if imported.Type == nodes.MCPClientToolNodeType && !imported.Disabled {
			document.Nodes[index].Parameters["serverUrl"] = "https://mcp.example.test/mcp"
		}
	}
	compileImported(t, document, registry(t))
}

// A stdio server: the pair imports as one MCP Client Tool, blocked on its
// transport because this server never starts a process, and the listing is
// switched off with a note, not reported twice.
func TestACommunityMCPPairOverStdioImportsAsOneToolBlockedOnItsTransport(t *testing.T) {
	t.Parallel()

	credentials := `{"mcpClientApi":{"id":"3","name":"Brave Search"}}`
	result := importFixture(t, communityMCPAgent(
		communityMCPNode("List Search Tools", mcpListParameters, credentials),
		communityMCPNode("Run Search Tool", mcpExecuteParameters, credentials),
	))

	run := nodeByName(result.Document, "Run Search Tool")
	if run.Type != nodes.MCPClientToolNodeType || run.Disabled {
		t.Fatalf("Run Search Tool imported as %q (disabled %v), want the MCP Client Tool, on", run.Type, run.Disabled)
	}
	if _, set := run.Parameters["tools"]; set {
		t.Errorf("tools = %#v, want every tool the server lists, as the model chose among them", run.Parameters["tools"])
	}
	if run.Parameters["toolDescription"] != "Runs one of the search server's tools" {
		t.Errorf("toolDescription = %#v", run.Parameters["toolDescription"])
	}
	transport, found := mcpIssueOn(result, "Run Search Tool", "connectionType")
	if !found || transport.Severity != n8n.SeverityBlocking ||
		!strings.Contains(transport.Reason, "stdio") || !strings.Contains(transport.Reason, "never starts a process") {
		t.Errorf("connectionType issue = %+v (found %v), want the stdio refusal", transport, found)
	}
	if name, found := mcpIssueOn(result, "Run Search Tool", "toolName"); !found || name.Severity != n8n.SeverityLossy {
		t.Errorf("toolName issue = %+v (found %v), want a note that each server tool is now its own", name, found)
	}

	list := nodeByName(result.Document, "List Search Tools")
	if list.Type != nodes.MCPClientToolNodeType || !list.Disabled {
		t.Fatalf("List Search Tools imported as %q (disabled %v), want the MCP Client Tool, switched off", list.Type, list.Disabled)
	}
	listIssues := mcpIssuesOf(result, "List Search Tools")
	if len(listIssues) != 1 || listIssues[0].Severity != n8n.SeverityLossy || listIssues[0].Field != "operation" ||
		!strings.Contains(listIssues[0].Reason, `"Run Search Tool"`) {
		t.Errorf("listing issues = %+v, want one lossy note naming the tool that now lists", listIssues)
	}
	compileWithServer(t, result.Document)
}

// SSE and streamable HTTP: the address was in the credential, so both are
// blocked on Server URL, and SSE says the client speaks streamable HTTP.
func TestACommunityMCPPairOverSSEOrHTTPIsBlockedOnItsServerURL(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		connection, credential, want string
	}{
		{"sse", "mcpClientSseApi", "streamable HTTP transport"},
		{"http", "mcpClientHttpApi", "mcpClientHttpApi"},
	} {
		t.Run(test.connection, func(t *testing.T) {
			t.Parallel()
			credentials := `{"` + test.credential + `":{"id":"9","name":"Search server"}}`
			result := importFixture(t, communityMCPAgent(
				communityMCPNode("List Tools", withConnection(mcpListParameters, test.connection), credentials),
				communityMCPNode("Execute Tool", withConnection(mcpExecuteParameters, test.connection), credentials),
			))
			execute := nodeByName(result.Document, "Execute Tool")
			if execute.Type != nodes.MCPClientToolNodeType || execute.Disabled {
				t.Fatalf("Execute Tool imported as %q (disabled %v)", execute.Type, execute.Disabled)
			}
			issue, found := mcpIssueOn(result, "Execute Tool", "serverUrl")
			if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, test.want) {
				t.Errorf("serverUrl issue = %+v (found %v), want it blocked naming %q", issue, found, test.want)
			}
			if _, found := mcpIssueOn(result, "Execute Tool", "connectionType"); found {
				t.Error("a transport this server can be pointed at is reported as a stdio refusal")
			}
			if list := nodeByName(result.Document, "List Tools"); !list.Disabled {
				t.Error("the listing on the same server is still on")
			}
			compileWithServer(t, result.Document)
		})
	}
}

// Connection Type was added to the package later; before it, the credential
// says which transport, and with neither the package spoke stdio.
func TestACommunityMCPToolsTransportIsReadFromItsCredential(t *testing.T) {
	t.Parallel()

	for credential, field := range map[string]string{
		`{"mcpClientSseApi":{"id":"1","name":"SSE"}}`: "serverUrl",
		`{"mcpClientApi":{"id":"1","name":"Local"}}`:  "connectionType",
		``: "connectionType",
	} {
		result := importFixture(t, communityMCPAgent(communityMCPNode("Execute Tool", mcpExecuteParameters, credential)))
		if issue, found := mcpIssueOn(result, "Execute Tool", field); !found || issue.Severity != n8n.SeverityBlocking {
			t.Errorf("credentials %s: %s issue = %+v (found %v)", credential, field, issue, found)
		}
	}
}

// A fixed tool name exposes that tool alone, and a fixed empty argument list
// is the model's to fill now.
func TestACommunityMCPToolThatNamesItsToolExposesThatToolAlone(t *testing.T) {
	t.Parallel()

	parameters := withConnection(`{"operation":"executeTool","toolName":"brave_web_search","toolParameters":"{}",
	  "descriptionType":"manual","toolDescription":"Searches the web"}`, "http")
	result := importFixture(t, communityMCPAgent(communityMCPNode("Web Search", parameters, `{"mcpClientHttpApi":{"id":"2","name":"Brave"}}`)))
	tool := nodeByName(result.Document, "Web Search")
	if tool.Parameters["tools"] != "brave_web_search" {
		t.Errorf("tools = %#v, want the one tool named", tool.Parameters["tools"])
	}
	if issue, found := mcpIssueOn(result, "Web Search", "toolParameters"); !found || issue.Severity != n8n.SeverityLossy {
		t.Errorf("toolParameters issue = %+v (found %v), want a lossy note", issue, found)
	}
	for _, issue := range mcpIssuesOf(result, "Web Search") {
		if issue.Severity == n8n.SeverityBlocking && issue.Field != "serverUrl" && issue.Field != "credentials" {
			t.Errorf("blocking issue %+v, want only the server URL and the credential", issue)
		}
	}
	compileWithServer(t, result.Document)
}

// What this server's MCP Client Tool cannot do is blocked on the field: the
// author's fixed arguments, a tool chosen from data, an operation other than
// tools, and a listing nothing runs, which would hand the agent more than its
// author did.
func TestACommunityMCPToolThatCannotCrossIsBlockedOnTheField(t *testing.T) {
	t.Parallel()

	for field, parameters := range map[string]string{
		"toolParameters": `{"operation":"executeTool","toolName":"brave_web_search","toolParameters":"{\"query\":\"kilasflow\",\"count\":3}"}`,
		"toolName":       `{"operation":"executeTool","toolName":"={{ $json.tool }}","toolParameters":"={{ $fromAI('args', '', 'json') }}"}`,
		"operation":      `{"operation":"listResources"}`,
	} {
		result := importFixture(t, communityMCPAgent(communityMCPNode("MCP", withConnection(parameters, "http"), "")))
		if tool := nodeByName(result.Document, "MCP"); tool.Type != nodes.MCPClientToolNodeType || tool.Disabled {
			t.Errorf("%s: imported as %q (disabled %v)", field, tool.Type, tool.Disabled)
		}
		if issue, found := mcpIssueOn(result, "MCP", field); !found || issue.Severity != n8n.SeverityBlocking {
			t.Errorf("%s: issue = %+v (found %v), want it blocked; all %+v", field, issue, found, mcpIssuesOf(result, "MCP"))
		}
	}

	alone := importFixture(t, communityMCPAgent(communityMCPNode("List Tools", mcpListParameters, `{"mcpClientApi":{"id":"3","name":"A"}}`)))
	if list := nodeByName(alone.Document, "List Tools"); list.Disabled {
		t.Error("a listing nothing runs was switched off rather than reported")
	}
	if issue, found := mcpIssueOn(alone, "List Tools", "operation"); !found || issue.Severity != n8n.SeverityBlocking ||
		!strings.Contains(issue.Reason, "Tools to expose") {
		t.Errorf("operation issue = %+v (found %v), want the listing reported as blocking", issue, found)
	}
}

// A listing is switched off only for the server its agent also runs: a list
// of one server beside the execute of another stays on, and is reported.
func TestACommunityMCPListingOfAnotherServerIsNotSwitchedOff(t *testing.T) {
	t.Parallel()

	result := importFixture(t, communityMCPAgent(
		communityMCPNode("List Files Tools", mcpListParameters, `{"mcpClientApi":{"id":"1","name":"Files"}}`),
		communityMCPNode("Run Search Tool", mcpExecuteParameters, `{"mcpClientApi":{"id":"2","name":"Search"}}`),
	))
	if list := nodeByName(result.Document, "List Files Tools"); list.Disabled {
		t.Error("the listing of another server was switched off")
	}
	if issue, found := mcpIssueOn(result, "List Files Tools", "operation"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("operation issue = %+v (found %v)", issue, found)
	}
}

// The import has no export of its own: the tool goes back out as n8n's own
// MCP Client tool, over streamable HTTP.
func TestACommunityMCPToolGoesBackOutAsN8NsOwnMCPClientTool(t *testing.T) {
	t.Parallel()

	parameters := withConnection(`{"operation":"executeTool","toolName":"brave_web_search","toolParameters":"={{ $fromAI('args', '', 'json') }}"}`, "http")
	result := importFixture(t, communityMCPAgent(communityMCPNode("MCP", parameters, "")))
	nodeByName(result.Document, "MCP").Parameters["serverUrl"] = "https://mcp.example.test/mcp"
	exported := exportedMCP(t, result.Document)
	if exported["endpointUrl"] != "https://mcp.example.test/mcp" || exported["serverTransport"] != "httpStreamable" {
		t.Errorf("exported = %#v", exported)
	}
	if exported["include"] != "selected" {
		t.Errorf("include = %#v, want the one tool selected", exported["include"])
	}
}

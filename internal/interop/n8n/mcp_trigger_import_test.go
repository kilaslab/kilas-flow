package n8n_test

// FEAT-nq1vsx: n8n's MCP Server Trigger imports as the native trigger with its
// tools still attached, and goes back out as n8n's node.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func mcpTriggerFixture(typeVersion, parameters, credentials string) string {
	return `{
	  "name": "MCP server",
	  "nodes": [
	    {"id":"a","name":"MCP Server Trigger","type":"@n8n/n8n-nodes-langchain.mcpTrigger","typeVersion":` + typeVersion + `,"position":[0,0],
	     "webhookId":"6b1c3b55-0d8c-4d4e-9b5a-1b2c3d4e5f60","parameters":` + parameters + credentials + `},
	    {"id":"b","name":"Calculator","type":"@n8n/n8n-nodes-langchain.toolCalculator","typeVersion":1,"position":[0,200],"parameters":{}}
	  ],
	  "connections": {
	    "Calculator": {"ai_tool": [[{"node":"MCP Server Trigger","type":"ai_tool","index":0}]]}
	  }
	}`
}

func lossyFor(result n8n.ImportResult, name string) []n8n.ImportIssue {
	var lossy []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityLossy && issue.NodeName == name {
			lossy = append(lossy, issue)
		}
	}
	return lossy
}

func TestTheMCPServerTriggerImportsWithItsToolsAttached(t *testing.T) {
	t.Parallel()

	result := importFixture(t, mcpTriggerFixture("2", `{"path":"/my-tools/","authentication":"bearerAuth"}`,
		`,"credentials":{"httpBearerAuth":{"id":"7","name":"MCP clients"}}`))
	trigger := nodeByName(result.Document, "MCP Server Trigger")
	if trigger.Type != nodes.MCPTriggerNodeType {
		t.Fatalf("imported as %q, want %q", trigger.Type, nodes.MCPTriggerNodeType)
	}
	if trigger.Parameters["path"] != "my-tools" || trigger.Parameters["authentication"] != "bearerAuth" {
		t.Errorf("parameters = %#v", trigger.Parameters)
	}
	var attached bool
	for _, connection := range result.Document.Connections {
		if connection.Kind == workflow.ConnectionTool && connection.Target.NodeID == trigger.ID && connection.Target.Port == "tools" {
			attached = true
		}
	}
	if !attached {
		t.Errorf("connections = %#v, want the calculator on the trigger's tools port", result.Document.Connections)
	}
	// The bearer credential is re-bound like any other, and nothing else
	// blocks: no transport note at version 2.
	blocking := blockingFor(result, "MCP Server Trigger")
	if len(blocking) != 1 || blocking[0].Field != "credentials" || !strings.Contains(blocking[0].Reason, `httpBearerAuth "MCP clients"`) {
		t.Fatalf("blocking = %#v, want only the credential to re-bind", blocking)
	}
	for _, issue := range lossyFor(result, "MCP Server Trigger") {
		if issue.Field == "typeVersion" {
			t.Errorf("a version 2 trigger was told about the SSE transport: %#v", issue)
		}
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	back := exportedNode(t, exported.Document, "MCP Server Trigger")
	if back.Type != "@n8n/n8n-nodes-langchain.mcpTrigger" || back.TypeVersion != 2 {
		t.Fatalf("exported as %q v%v, want n8n's MCP Server Trigger at 2", back.Type, back.TypeVersion)
	}
	if back.Parameters["path"] != "my-tools" || back.Parameters["authentication"] != "bearerAuth" {
		t.Errorf("exported parameters = %#v", back.Parameters)
	}
}

// Before version 2 n8n's trigger served the legacy SSE transport, which this
// server does not; the import says where clients must point instead.
func TestAnOlderMCPServerTriggerIsToldAboutTheTransport(t *testing.T) {
	t.Parallel()

	result := importFixture(t, mcpTriggerFixture("1", `{"path":"tools"}`, ``))
	trigger := nodeByName(result.Document, "MCP Server Trigger")
	if trigger.Type != nodes.MCPTriggerNodeType || trigger.Parameters["authentication"] != "none" {
		t.Fatalf("node = %s %#v", trigger.Type, trigger.Parameters)
	}
	var told bool
	for _, issue := range lossyFor(result, "MCP Server Trigger") {
		if strings.Contains(issue.Reason, "Streamable HTTP") {
			told = true
		}
	}
	if !told {
		t.Fatalf("issues = %#v, want the transport change named", result.Unsupported)
	}
	if blocking := blockingFor(result, "MCP Server Trigger"); len(blocking) != 0 {
		t.Fatalf("blocking = %#v, want none", blocking)
	}
}

func TestAnUnknownMCPTriggerAuthenticationBlocksRatherThanOpens(t *testing.T) {
	t.Parallel()

	result := importFixture(t, mcpTriggerFixture("2", `{"path":"tools","authentication":"oauth2"}`, ``))
	if trigger := nodeByName(result.Document, "MCP Server Trigger"); trigger.Parameters["authentication"] != "oauth2" {
		t.Fatalf("authentication = %#v, want the mode kept so the trigger cannot activate open", trigger.Parameters["authentication"])
	}
	if len(blockingFor(result, "MCP Server Trigger")) == 0 {
		t.Fatal("an unknown authentication mode imported with nothing blocking it")
	}
}

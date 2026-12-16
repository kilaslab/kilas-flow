package nodes_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// communityMCPWorkflow is a synthetic n8n workflow in the shape the
// n8n-nodes-mcp agent templates take: an agent with a List Tools node and an
// Execute Tool node on one HTTP server.
func communityMCPWorkflow(toolName string) string {
	return `{
	  "name": "MCP agent",
	  "nodes": [
	    {"id":"a","name":"When chat message received","type":"@n8n/n8n-nodes-langchain.chatTrigger","typeVersion":1.1,"position":[0,0],"parameters":{"options":{}},"webhookId":"c0ffee00-0000-4000-8000-000000000002"},
	    {"id":"b","name":"AI Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":1.7,"position":[220,0],"parameters":{"options":{}}},
	    {"id":"c","name":"OpenAI Chat Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[160,200],"parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}},
	    {"id":"d","name":"List Weather Tools","type":"n8n-nodes-mcp.mcpClientTool","typeVersion":1,"position":[320,200],
	     "parameters":{"connectionType":"http"},"credentials":{"mcpClientHttpApi":{"id":"9","name":"Weather MCP"}}},
	    {"id":"e","name":"Run Weather Tool","type":"n8n-nodes-mcp.mcpClientTool","typeVersion":1,"position":[480,200],
	     "parameters":{"connectionType":"http","operation":"executeTool","toolName":"` + toolName + `",
	       "toolParameters":"={{ $fromAI('Tool_Parameters', '', 'json') }}"},
	     "credentials":{"mcpClientHttpApi":{"id":"9","name":"Weather MCP"}}}
	  ],
	  "connections": {
	    "When chat message received": {"main": [[{"node":"AI Agent","type":"main","index":0}]]},
	    "OpenAI Chat Model": {"ai_languageModel": [[{"node":"AI Agent","type":"ai_languageModel","index":0}]]},
	    "List Weather Tools": {"ai_tool": [[{"node":"AI Agent","type":"ai_tool","index":0}]]},
	    "Run Weather Tool": {"ai_tool": [[{"node":"AI Agent","type":"ai_tool","index":0}]]}
	  }
	}`
}

// The imported pair, with the server's address filled in as the import asks,
// lists from the stub server what the n8n pair offered the model: every tool
// when the model chose the tool, only the fixed one otherwise. The listing
// node comes in switched off, so the agent never sees each tool twice.
func TestAnImportedCommunityMCPToolListsWhatTheN8NPairOffered(t *testing.T) {
	t.Parallel()

	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	for _, test := range []struct {
		name     string
		toolName string
		want     []string
	}{
		{"the model chooses", "={{ $fromAI('tool', 'the tool to run', 'string') }}", []string{"get_weather", "echo", "failing_tool", "slow_tool"}},
		{"a fixed tool", "get_weather", []string{"get_weather"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			imported, err := n8n.Import([]byte(communityMCPWorkflow(test.toolName)), catalog)
			if err != nil {
				t.Fatalf("Import() error = %v", err)
			}
			var run, list workflow.Node
			for _, candidate := range imported.Document.Nodes {
				switch candidate.Name {
				case "Run Weather Tool":
					run = candidate
				case "List Weather Tools":
					list = candidate
				}
			}
			if run.Type != nodes.MCPClientToolNodeType || run.Disabled {
				t.Fatalf("Run Weather Tool = %q (disabled %v), want the MCP Client Tool, on", run.Type, run.Disabled)
			}
			if list.Type != nodes.MCPClientToolNodeType || !list.Disabled {
				t.Fatalf("List Weather Tools = %q (disabled %v), want the MCP Client Tool, off", list.Type, list.Disabled)
			}

			stub := &mcpStubServer{}
			server := startMCPStub(t, stub)
			parameters := map[string]any{}
			for key, value := range run.Parameters {
				parameters[key] = value
			}
			parameters["serverUrl"] = server.URL
			ir := mcpToolIR(server.URL, parameters)
			output, err := nodes.NewMCPClientToolExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{}, mcpToolRequest())
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			got := map[string]bool{}
			for _, descriptor := range mcpDescriptors(t, output) {
				name, _ := descriptor["name"].(string)
				got[name] = true
			}
			if len(got) != len(test.want) {
				t.Fatalf("tools = %v, want %v", got, test.want)
			}
			for _, name := range test.want {
				if !got[name] {
					t.Errorf("tools = %v, want %q among them", got, name)
				}
			}
		})
	}
}

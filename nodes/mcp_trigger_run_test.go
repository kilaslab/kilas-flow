package nodes_test

// FEAT-nq1vsx: the MCP Server Trigger answers tools/list and tools/call by
// building its attached tools in a run, through the AI Agent's own executors.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// mcpServerWorkflow is an MCP Server Trigger with a calculator, a think tool
// and an HTTP tool aimed at a loopback address the outbound policy refuses.
func mcpServerWorkflow(t *testing.T) workflow.IR {
	t.Helper()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	tool := func(id, source string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionTool,
			Source: workflow.Endpoint{NodeID: source, Port: "tool"}, Target: workflow.Endpoint{NodeID: "mcp", Port: "tools"}}
	}
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_mcp", Name: "MCP server", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "mcp", Name: "MCP Server Trigger", Type: nodes.MCPTriggerNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"path": "tools", "authentication": "none"}},
			{ID: "calc", Name: "Calculator", Type: nodes.CalculatorToolNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"toolName": "calculator", "toolDescription": "Does arithmetic."}},
			{ID: "think", Name: "Think", Type: nodes.ThinkToolNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"toolDescription": "Write a thought down."}},
			{ID: "http", Name: "Internal API", Type: nodes.HTTPToolNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"toolName": "internal_api", "toolDescription": "Reads the internal API.", "method": "GET", "url": "http://127.0.0.1:9/secret"}},
		},
		Connections: []workflow.Connection{tool("c1", "calc"), tool("c2", "think"), tool("c3", "http")},
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	return ir
}

// askMCP runs the workflow from its trigger with one MCP request and returns
// what the trigger answered.
func askMCP(t *testing.T, ir workflow.IR, request webhook.MCPRequest) webhook.MCPAnswer {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	encoded, _ := json.Marshal(request)
	var asked map[string]any
	_ = json.Unmarshal(encoded, &asked)
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		TriggerNodeID: "mcp", Input: workflow.Item{JSON: map[string]any{webhook.MCPRequestKey: asked}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, run := range result.NodeRuns {
		if run.NodeID != "mcp" {
			continue
		}
		var response struct {
			StatusCode float64 `json:"statusCode"`
			Body       string  `json:"body"`
		}
		if err := json.Unmarshal(run.Response, &response); err != nil || response.StatusCode != 200 {
			t.Fatalf("the trigger answered %s (%v), want a 200 response", run.Response, err)
		}
		var answer webhook.MCPAnswer
		if err := json.Unmarshal([]byte(response.Body), &answer); err != nil {
			t.Fatalf("the answer is not an MCP answer: %v: %s", err, response.Body)
		}
		return answer
	}
	t.Fatal("the trigger did not run")
	return webhook.MCPAnswer{}
}

func TestTheMCPTriggerListsItsAttachedTools(t *testing.T) {
	answer := askMCP(t, mcpServerWorkflow(t), webhook.MCPRequest{Method: webhook.MCPMethodList})
	names := map[string]map[string]any{}
	for _, tool := range answer.Tools {
		names[tool.Name] = tool.InputSchema
	}
	if len(names) != 3 || names["calculator"] == nil || names["Think"] == nil || names["internal_api"] == nil {
		t.Fatalf("tools = %#v, want the three attached tools", answer.Tools)
	}
	if names["calculator"]["type"] != "object" {
		t.Errorf("the calculator's input schema = %#v, want an object schema", names["calculator"])
	}
}

func TestTheMCPTriggerCallsAToolThroughTheAgentsExecutor(t *testing.T) {
	ir := mcpServerWorkflow(t)
	answer := askMCP(t, ir, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "calculator", Arguments: map[string]any{"expression": "6 * 7"}})
	if answer.Result == nil || answer.Result.IsError || !strings.Contains(answer.Result.Content[0].Text, "42") {
		t.Fatalf("calculator = %#v, want 42", answer.Result)
	}

	// The HTTP tool goes through the outbound policy an agent's does, so a
	// client cannot use the server to reach a loopback address.
	refused := askMCP(t, ir, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "internal_api"})
	if refused.Result == nil || !refused.Result.IsError {
		t.Fatalf("internal_api = %#v, want the outbound policy's refusal as a failed tool", refused.Result)
	}
	if text := refused.Result.Content[0].Text; !strings.Contains(text, "not allowed") || strings.Contains(text, "secret") {
		t.Errorf("internal_api refusal = %q, want the policy's refusal without the path", text)
	}

	unknown := askMCP(t, ir, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "rm_rf"})
	if !unknown.UnknownTool || unknown.Result != nil {
		t.Fatalf("an unknown tool = %#v, want it reported as unknown", unknown)
	}
}

func TestTheMCPTriggerRefusesARunWithoutAnMCPRequest(t *testing.T) {
	executor := jsExecutor(t, nodes.MCPTriggerExecutorID)
	_, err := executor.Execute(context.Background(), workflow.IRNode{ID: "mcp", Name: "MCP Server Trigger", Type: nodes.MCPTriggerNodeType},
		workflow.NodeInput{}, engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err == nil || !strings.Contains(err.Error(), "runs when an MCP client calls its URL") {
		t.Fatalf("Execute() error = %v, want the trigger to say how it runs", err)
	}
}

func TestTheMCPTriggerNeedsTheCredentialItsAuthenticationNames(t *testing.T) {
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := catalog.Resolve(nodes.MCPTriggerNodeType, workflow.V(1))
	for name, testCase := range map[string]struct {
		parameters  map[string]any
		credentials map[string]string
		want        string
	}{
		"no path":           {parameters: map[string]any{"authentication": "none"}, want: "path is required"},
		"bearer, no token":  {parameters: map[string]any{"path": "p", "authentication": "bearerAuth"}, want: "needs a httpBearerAuth credential"},
		"header, no header": {parameters: map[string]any{"path": "p", "authentication": "headerAuth"}, want: "needs a httpHeaderAuth credential"},
		"basic":             {parameters: map[string]any{"path": "p", "authentication": "basicAuth"}, want: "is not supported"},
		"bearer":            {parameters: map[string]any{"path": "p", "authentication": "bearerAuth"}, credentials: map[string]string{"httpBearerAuth": "cred_1"}},
	} {
		err := definition.Validate(workflow.Node{Type: nodes.MCPTriggerNodeType, Parameters: testCase.parameters, Credentials: testCase.credentials})
		if testCase.want == "" {
			if err != nil {
				t.Errorf("%s: Validate() = %v, want it accepted", name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Errorf("%s: Validate() = %v, want %q", name, err, testCase.want)
		}
	}
}

// codeToolServer is an MCP Server Trigger publishing one Code Tool.
func codeToolServer(t *testing.T, parameters map[string]any) workflow.IR {
	t.Helper()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	parameters["toolName"] = "code"
	parameters["toolDescription"] = "Runs the author's code."
	ir, err := workflow.Compile(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_mcp_code", Name: "MCP code", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "mcp", Name: "MCP Server Trigger", Type: nodes.MCPTriggerNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"path": "tools", "authentication": "none"}},
			{ID: "code", Name: "Code Tool", Type: nodes.CodeToolNodeType, TypeVersion: workflow.V(1), Parameters: parameters},
		},
		Connections: []workflow.Connection{{ID: "c1", Kind: workflow.ConnectionTool,
			Source: workflow.Endpoint{NodeID: "code", Port: "tool"}, Target: workflow.Endpoint{NodeID: "mcp", Port: "tools"}}},
	}, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	return ir
}

// An MCP client is a stranger to the workflow, so what it sends a Code Tool
// is data under the same rules as a model's: it reaches the code as `query`,
// arguments that break the tool's schema are refused before the code runs,
// and a tool that fails is a tool error, not a failed run.
func TestTheMCPTriggerHandsACodeToolItsCallersInputAsData(t *testing.T) {
	echo := codeToolServer(t, map[string]any{"jsCode": "return typeof query + ':' + query"})
	hostile := "'); return require('child_process'); //"
	answer := askMCP(t, echo, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "code", Arguments: map[string]any{"query": hostile}})
	if answer.Result == nil || answer.Result.IsError || answer.Result.Content[0].Text != "string:"+hostile {
		t.Fatalf("echo = %#v, want the caller's text back as a string", answer.Result)
	}
	listed := askMCP(t, echo, webhook.MCPRequest{Method: webhook.MCPMethodList})
	if len(listed.Tools) != 1 || listed.Tools[0].InputSchema["required"] == nil {
		t.Fatalf("tools = %#v, want the Code Tool with its query schema", listed.Tools)
	}

	schema := codeToolServer(t, map[string]any{
		"jsCode": "return String(query.count * 2)", "specifyInputSchema": true, "schemaType": "manual",
		"inputSchema": `{"type":"object","properties":{"count":{"type":"number"}},"required":["count"]}`,
	})
	if doubled := askMCP(t, schema, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "code", Arguments: map[string]any{"count": 21}}); doubled.Result == nil ||
		doubled.Result.IsError || doubled.Result.Content[0].Text != "42" {
		t.Fatalf("a valid call = %#v, want 42", doubled.Result)
	}
	refused := askMCP(t, schema, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "code", Arguments: map[string]any{"count": "21; process.exit()"}})
	if refused.Result == nil || !refused.Result.IsError || !strings.Contains(refused.Result.Content[0].Text, "input schema") {
		t.Fatalf("arguments that break the schema = %#v, want a tool error naming the schema", refused.Result)
	}

	throwing := codeToolServer(t, map[string]any{"jsCode": "throw new Error('no such order')"})
	failed := askMCP(t, throwing, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "code", Arguments: map[string]any{"query": "x"}})
	if failed.Result == nil || !failed.Result.IsError || !strings.Contains(failed.Result.Content[0].Text, "no such order") {
		t.Fatalf("a throwing tool = %#v, want its error as a tool error", failed.Result)
	}
}

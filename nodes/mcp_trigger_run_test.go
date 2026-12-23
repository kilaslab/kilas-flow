package nodes_test

// FEAT-nq1vsx: the MCP Server Trigger answers tools/list and tools/call by
// building its attached tools in a run, through the AI Agent's own executors.

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/datastore"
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
	answer, _ := askMCPRun(t, ir, request, "")
	return answer
}

// askMCPRun is askMCP as the execution executionID, returning the trigger's
// own run as well, which is the owner's record of the call.
func askMCPRun(t *testing.T, ir workflow.IR, request webhook.MCPRequest, executionID string, options ...nodes.ExecutorOption) (webhook.MCPAnswer, engine.NodeRun) {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil, options...); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	encoded, _ := json.Marshal(request)
	var asked map[string]any
	_ = json.Unmarshal(encoded, &asked)
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		TriggerNodeID: "mcp", Input: workflow.Item{JSON: map[string]any{webhook.MCPRequestKey: asked}},
		Execution: engine.ExecutionContext{ID: executionID, TenantID: mcpTenant},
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
		return answer, run
	}
	t.Fatal("the trigger did not run")
	return webhook.MCPAnswer{}, engine.NodeRun{}
}

// toolCalls reads the tool calls a trigger run logged.
func toolCalls(t *testing.T, run engine.NodeRun) []ai.CallEntry {
	t.Helper()
	if len(run.AILog) == 0 {
		t.Fatal("the trigger's run has no AI call log")
	}
	var log ai.CallLog
	if err := json.Unmarshal(run.AILog, &log); err != nil {
		t.Fatalf("the call log does not decode: %v: %s", err, run.AILog)
	}
	return log.Entries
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
	// client cannot use the server to reach a loopback address. The refusal
	// names that address, so the client is told only that the tool failed,
	// and the owner finds the refusal on the run.
	refused, run := askMCPRun(t, ir, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "internal_api"}, "exec_policy")
	if refused.Result == nil || !refused.Result.IsError {
		t.Fatalf("internal_api = %#v, want the outbound policy's refusal as a failed tool", refused.Result)
	}
	if text := refused.Result.Content[0].Text; text != nodes.MCPToolFailed+" Reference: exec_policy" {
		t.Errorf("internal_api refusal = %q, want only the generic failure and its reference", text)
	}
	if calls := toolCalls(t, run); len(calls) != 1 || calls[0].Status != ai.CallFailed || !strings.Contains(calls[0].Error, "not allowed") {
		t.Errorf("the run's call log = %#v, want the policy's refusal kept for the owner", calls)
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
	if failed.Result == nil || !failed.Result.IsError || failed.Result.Content[0].Text != nodes.MCPToolFailed {
		t.Fatalf("a throwing tool = %#v, want a tool error saying only that it failed", failed.Result)
	}
}

// BUG-iul6f5: a tool's failure text is the owner's, not the caller's. A
// failure carrying a credential id, an internal URL and a secret reaches the
// MCP client as the generic failure and the execution's id, and the run keeps
// all of it in its call log.
func TestAFailedMCPToolTellsTheCallerNothingInternal(t *testing.T) {
	leak := "credential cred_7f3a9c for http://billing.internal:8080/v1/charges was refused: api_key=sk_live_51HxQyZsecret"
	ir := codeToolServer(t, map[string]any{"jsCode": "throw new Error(" + strconv.Quote(leak) + ")"})
	answer, run := askMCPRun(t, ir, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "code", Arguments: map[string]any{"query": "refund"}}, "exec_42")
	if answer.Result == nil || !answer.Result.IsError || len(answer.Result.Content) != 1 {
		t.Fatalf("answer = %#v, want one tool error", answer.Result)
	}
	if text := answer.Result.Content[0].Text; text != "The tool failed. Reference: exec_42" {
		t.Errorf("the client was told %q, want the generic failure and its reference", text)
	}
	encoded, _ := json.Marshal(answer)
	for _, private := range []string{"cred_7f3a9c", "billing.internal", "sk_live", "Code Tool", "refused"} {
		if strings.Contains(string(encoded), private) {
			t.Errorf("the answer carries %q: %s", private, encoded)
		}
	}
	// The stored response is the answer the client read, so it is clean too.
	if strings.Contains(string(run.Response), "sk_live") {
		t.Errorf("the recorded response carries the secret: %s", run.Response)
	}

	calls := toolCalls(t, run)
	if len(calls) != 1 {
		t.Fatalf("the run logged %d tool calls, want 1: %#v", len(calls), calls)
	}
	call := calls[0]
	if call.Kind != ai.CallTool || call.Name != "code" || call.Source != "Code Tool" || call.Status != ai.CallFailed {
		t.Errorf("logged call = %#v, want the failed call of the Code Tool", call)
	}
	if !strings.Contains(call.Error, leak) {
		t.Errorf("logged error = %q, want the whole failure kept for the owner", call.Error)
	}
	if !strings.Contains(string(call.Input), "refund") {
		t.Errorf("logged input = %s, want the caller's arguments", call.Input)
	}
}

// What a tool answers is its author's message to the caller, and reaches the
// caller as it is: that, not a failure, is how a tool tells a caller why it
// cannot help. It is logged as a completed call.
func TestAnMCPToolsOwnAnswerReachesTheCallerUnchanged(t *testing.T) {
	ir := codeToolServer(t, map[string]any{"jsCode": "return 'No order matches ' + query + '.'"})
	answer, run := askMCPRun(t, ir, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "code", Arguments: map[string]any{"query": "A-17"}}, "exec_7")
	if answer.Result == nil || answer.Result.IsError || answer.Result.Content[0].Text != "No order matches A-17." {
		t.Fatalf("answer = %#v, want the tool's own text", answer.Result)
	}
	if calls := toolCalls(t, run); len(calls) != 1 || calls[0].Status != ai.CallCompleted || calls[0].Output != "No order matches A-17." {
		t.Errorf("the run's call log = %#v, want the completed call and its answer", calls)
	}
}

// Arguments that break the published schema are checked by the trigger, and
// the caller is told how they break it in terms of that schema alone, never
// in the words of the tool's own check.
func TestMCPArgumentErrorsSayOnlyWhatTheSchemaPublishes(t *testing.T) {
	ir := codeToolServer(t, map[string]any{
		"jsCode": "return String(query.count)", "specifyInputSchema": true, "schemaType": "manual",
		"inputSchema": `{"type":"object","properties":{"count":{"type":"number"},"mode":{"type":"string","enum":["fast","safe"]}},"required":["count"]}`,
	})
	for name, testCase := range map[string]struct {
		arguments map[string]any
		want      string
	}{
		"wrong type":    {arguments: map[string]any{"count": "21"}, want: "arguments.count: want number, got string"},
		"missing":       {arguments: map[string]any{}, want: "count"},
		"not an option": {arguments: map[string]any{"count": 1, "mode": "reckless"}, want: "arguments.mode"},
	} {
		answer, run := askMCPRun(t, ir, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "code", Arguments: testCase.arguments}, "exec_args")
		if answer.Result == nil || !answer.Result.IsError {
			t.Errorf("%s: answer = %#v, want a tool error", name, answer.Result)
			continue
		}
		text := answer.Result.Content[0].Text
		if !strings.HasPrefix(text, "The arguments do not match the tool's input schema: ") || !strings.Contains(text, testCase.want) {
			t.Errorf("%s: told %q, want the schema mismatch naming %q", name, text, testCase.want)
		}
		// The trigger's own check, not the tool's: the tool's message is
		// worded differently and is never reached.
		if strings.Contains(text, "Code Tool") || strings.Contains(text, "tool \"code\"") {
			t.Errorf("%s: told %q, which is the tool's own wording", name, text)
		}
		if calls := toolCalls(t, run); len(calls) != 1 || calls[0].Status != ai.CallFailed {
			t.Errorf("%s: call log = %#v, want the refused call", name, calls)
		}
	}
}

// mcpTenant owns every run askMCPRun makes.
const mcpTenant = "tenant-mcp"

// A read tool over a data table publishes a schema this server wrote itself,
// options and bounds included, and a caller that follows it gets its rows. Every
// call with a condition or a sort used to be refused, whatever the column.
func TestADataTableToolAnswersAnMCPCallersConditions(t *testing.T) {
	ctx, tables := context.Background(), datastoreEngine(t)
	table, err := tables.Create(ctx, mcpTenant, "products", []datastore.ColumnInput{{Name: "name", Type: "string"}, {Name: "price", Type: "number"}})
	if err != nil {
		t.Fatal(err)
	}
	for name, price := range map[string]float64{"Palm sugar coffee": 78000, "Black coffee": 60000, "Jasmine tea": 30000} {
		if _, err := tables.Insert(ctx, mcpTenant, table.ID, map[string]any{"name": name, "price": price}); err != nil {
			t.Fatal(err)
		}
	}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatal(err)
	}
	ir, err := workflow.Compile(workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_mcp_table", Name: "MCP table", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "mcp", Name: "MCP Server Trigger", Type: nodes.MCPTriggerNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"path": "tools", "authentication": "none"}},
			{ID: "find", Name: "Find products", Type: nodes.DatastoreToolNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"toolName": "find_products", "toolDescription": "Finds products.", "operation": "get",
					"dataTableId": map[string]any{"__rl": true, "mode": "name", "value": "products"}}},
		},
		Connections: []workflow.Connection{{ID: "c1", Kind: workflow.ConnectionTool,
			Source: workflow.Endpoint{NodeID: "find", Port: "tool"}, Target: workflow.Endpoint{NodeID: "mcp", Port: "tools"}}},
	}, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	ask := func(arguments map[string]any) (string, bool) {
		answer, _ := askMCPRun(t, ir, webhook.MCPRequest{Method: webhook.MCPMethodCall, Name: "find_products", Arguments: arguments}, "exec_table",
			nodes.WithDatastoreEngine(tables))
		if answer.Result == nil {
			t.Fatalf("answer = %#v, want a result", answer)
		}
		return answer.Result.Content[0].Text, answer.Result.IsError
	}

	text, failed := ask(map[string]any{
		"conditions": []any{map[string]any{"columnName": "name", "condition": "ilike", "value": "%coffee%"}},
		"sort":       []any{map[string]any{"column": "price", "direction": "asc"}}, "limit": 1,
	})
	if failed || !strings.Contains(text, "Black coffee") || strings.Contains(text, "Palm sugar") || strings.Contains(text, "tea") {
		t.Errorf("the cheapest coffee = %s (error %v), want Black coffee alone", text, failed)
	}
	for name, test := range map[string]struct {
		arguments map[string]any
		want      string
	}{
		"a column the table lacks": {map[string]any{"conditions": []any{map[string]any{"columnName": "stock", "condition": "eq", "value": 1}}}, `["name","price"]`},
		"too many rows":            {map[string]any{"limit": 5000}, "maximum 200"},
		"half a condition":         {map[string]any{"conditions": []any{map[string]any{"columnName": "name"}}}, "condition"},
	} {
		if text, failed := ask(test.arguments); !failed || !strings.Contains(text, test.want) {
			t.Errorf("%s: answer = %s (error %v), want it refused naming %s", name, text, failed, test.want)
		}
	}
}

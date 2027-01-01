package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// mcpStubServer speaks just enough Streamable HTTP to exercise the MCP
// client tool: initialize, notifications/initialized, tools/list and
// tools/call, all as plain JSON-RPC. Anything the client sends outside that
// handshake fails the test, so drift in the protocol shows up here first.
type mcpStubServer struct {
	t *testing.T

	mu          sync.Mutex
	methods     []string
	authHeaders []string
	callNames   []string
	callArgs    []map[string]any

	// slowTools names tools whose call sleeps before answering, to push a
	// call over its time budget.
	slowTools map[string]time.Duration
	// answers are the whole content of a call, by the tool's name.
	answers map[string][]map[string]any
	// sseList serves tools/list as text/event-stream instead of plain JSON.
	sseList bool
	// tools replaces the listed tools, and pageSize lists them in pages.
	tools    []string
	pageSize int
	// versions is the MCP-Protocol-Version header of each request.
	versions []string
}

func startMCPStub(t *testing.T, stub *mcpStubServer) *httptest.Server {
	t.Helper()
	stub.t = t
	server := httptest.NewServer(http.HandlerFunc(stub.serve))
	t.Cleanup(server.Close)
	return server
}

func (stub *mcpStubServer) methodBody(r *http.Request) (string, float64, map[string]any) {
	var decoded struct {
		Method string         `json:"method"`
		ID     float64        `json:"id"`
		Params map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&decoded); err != nil {
		return "", 0, nil
	}
	if decoded.Params == nil {
		decoded.Params = map[string]any{}
	}
	return decoded.Method, decoded.ID, decoded.Params
}

func (stub *mcpStubServer) writeResult(w http.ResponseWriter, id float64, result any) {
	w.Header().Set("Content-Type", "application/json")
	encoded, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	if err != nil {
		stub.t.Errorf("encode stub result: %v", err)
		return
	}
	_, _ = w.Write(encoded)
}

func (stub *mcpStubServer) serve(w http.ResponseWriter, r *http.Request) {
	if contentType := r.Header.Get("Content-Type"); contentType != "application/json" {
		http.Error(w, "want application/json", http.StatusBadRequest)
		return
	}
	method, id, params := stub.methodBody(r)

	stub.mu.Lock()
	stub.methods = append(stub.methods, method)
	stub.authHeaders = append(stub.authHeaders, r.Header.Get("Authorization"))
	stub.versions = append(stub.versions, r.Header.Get("MCP-Protocol-Version"))
	stub.mu.Unlock()

	switch method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "sess-1")
		stub.writeResult(w, id, map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{},
			"serverInfo":      map[string]any{"name": "stub", "version": "0"},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		tools := []map[string]any{
			{
				"name":        "get_weather",
				"description": "Reads the forecast.",
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"city": map[string]any{"type": "string"}},
					"required":   []string{"city"},
				},
			},
			{
				"name":        "echo",
				"description": "Echoes its arguments.",
				"inputSchema": map[string]any{"type": "object"},
			},
			{
				"name":        "failing_tool",
				"description": "Always fails.",
				"inputSchema": map[string]any{"type": "object"},
			},
			{
				"name":        "slow_tool",
				"description": "Answers too late.",
				"inputSchema": map[string]any{"type": "object"},
			},
		}
		if stub.tools != nil {
			tools = nil
			for _, name := range stub.tools {
				tools = append(tools, map[string]any{"name": name, "inputSchema": map[string]any{"type": "object"}})
			}
		}
		if stub.pageSize > 0 {
			cursor, _ := params["cursor"].(string)
			start, _ := strconv.Atoi(cursor)
			end := min(start+stub.pageSize, len(tools))
			page := map[string]any{"tools": tools[start:end]}
			if end < len(tools) {
				page["nextCursor"] = strconv.Itoa(end)
			}
			stub.writeResult(w, id, page)
			return
		}
		if stub.sseList {
			w.Header().Set("Content-Type", "text/event-stream")
			encoded, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"tools": tools}})
			_, _ = fmt.Fprintf(w, ": serving the list as events\n\ndata: %s\n\n", encoded)
			return
		}
		stub.writeResult(w, id, map[string]any{"tools": tools})
	case "tools/call":
		name, _ := params["name"].(string)
		args, _ := params["arguments"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		stub.mu.Lock()
		stub.callNames = append(stub.callNames, name)
		stub.callArgs = append(stub.callArgs, args)
		stub.mu.Unlock()

		if delay := stub.slowTools[name]; delay > 0 {
			time.Sleep(delay)
		}
		if content, scripted := stub.answers[name]; scripted {
			stub.writeResult(w, id, map[string]any{"content": content})
			return
		}
		if name == "failing_tool" {
			stub.writeResult(w, id, map[string]any{
				"content": []map[string]any{{"type": "text", "text": "boom"}},
				"isError": true,
			})
			return
		}
		text := "ok"
		if name == "get_weather" {
			city, _ := args["city"].(string)
			text = "sunny in " + city
		} else if raw, err := json.Marshal(args); err == nil {
			text = string(raw)
		}
		stub.writeResult(w, id, map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": false,
		})
	default:
		w.Header().Set("Content-Type", "application/json")
		encoded, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": id,
			"error": map[string]any{"code": -32601, "message": "unknown method " + method},
		})
		_, _ = w.Write(encoded)
	}
}

func (stub *mcpStubServer) callsTo(name string) (map[string]any, bool) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	for index, called := range stub.callNames {
		if called == name {
			return stub.callArgs[index], true
		}
	}
	return nil, false
}

func mcpToolIR(serverURL string, parameters map[string]any) workflow.IRNode {
	merged := map[string]any{"serverUrl": serverURL}
	for key, value := range parameters {
		merged[key] = value
	}
	return workflow.IRNode{
		ID: "mcp", Name: "MCP", Type: nodes.MCPClientToolNodeType, TypeVersion: workflow.V(1),
		Parameters:  merged,
		Credentials: map[string]string{"httpBearerAuth": "cred-mcp"},
	}
}

func mcpToolRequest() engine.Request {
	return engine.Request{
		Credentials: agentCredentials(), Execution: agentExecution(),
		Events: func(event engine.NodeEvent) {},
	}
}

func mcpDescriptors(t *testing.T, output workflow.NodeOutput) []map[string]any {
	t.Helper()
	if len(output) != 1 {
		t.Fatalf("outputs = %d, want one port", len(output))
	}
	descriptors := make([]map[string]any, 0, len(output[0]))
	for _, item := range output[0] {
		descriptor, ok := item.JSON["$ai"].(map[string]any)
		if !ok {
			t.Fatalf("item = %#v, want an $ai descriptor", item.JSON)
		}
		descriptors = append(descriptors, descriptor)
	}
	return descriptors
}

func TestMCPClientToolListsOneDescriptorPerServerTool(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{}
	server := startMCPStub(t, stub)

	executor := nodes.NewMCPClientToolExecutor(localPolicy())
	output, err := executor.Execute(context.Background(), mcpToolIR(server.URL, nil), workflow.NodeInput{}, mcpToolRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	descriptors := mcpDescriptors(t, output)
	if len(descriptors) != 4 {
		t.Fatalf("descriptors = %d, want one per server tool", len(descriptors))
	}
	names := map[string]map[string]any{}
	for _, descriptor := range descriptors {
		if descriptor["kind"] != "mcp" {
			t.Errorf("descriptor kind = %#v, want mcp", descriptor["kind"])
		}
		name, _ := descriptor["name"].(string)
		names[name] = descriptor
		if descriptor["nodeName"] != "MCP" {
			t.Errorf("descriptor nodeName = %#v, want the canvas name", descriptor["nodeName"])
		}
		if descriptor["serverUrl"] != server.URL {
			t.Errorf("descriptor serverUrl = %#v, want the endpoint", descriptor["serverUrl"])
		}
	}
	weather, found := names["get_weather"]
	if !found {
		t.Fatal("no descriptor for get_weather; the agent must expose each server tool under its own name")
	}
	schema, _ := weather["inputSchema"].(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	if _, found := properties["city"]; !found {
		t.Errorf("get_weather schema = %#v, want the server's own input schema", schema)
	}

	// The descriptor travels in an item that is persisted in the execution
	// record: it may carry the credential id, never the secret.
	marshalled, _ := json.Marshal(output)
	if strings.Contains(string(marshalled), "sk-live-secret") {
		t.Error("execution output contains the credential secret; only the credential id may travel in the descriptor")
	}
	if !strings.Contains(string(marshalled), "cred-mcp") {
		t.Error("execution output has no credential id; the agent could not re-resolve the secret at call time")
	}

	// The listing itself already authenticated from the store.
	stub.mu.Lock()
	defer stub.mu.Unlock()
	authenticated := false
	for _, header := range stub.authHeaders {
		if header == "Bearer sk-live-secret" {
			authenticated = true
		}
	}
	if !authenticated {
		t.Errorf("auth headers = %q, want the stored bearer applied to the MCP requests", stub.authHeaders)
	}
}

func TestMCPClientToolAllowlistFiltersAndNamesMisses(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{}
	server := startMCPStub(t, stub)
	executor := nodes.NewMCPClientToolExecutor(localPolicy())

	output, err := executor.Execute(context.Background(),
		mcpToolIR(server.URL, map[string]any{"tools": "echo, get_weather"}), workflow.NodeInput{}, mcpToolRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if descriptors := mcpDescriptors(t, output); len(descriptors) != 2 {
		t.Fatalf("descriptors = %d, want only the selected tools", len(descriptors))
	}

	_, err = executor.Execute(context.Background(),
		mcpToolIR(server.URL, map[string]any{"tools": "echo, missing_tool"}), workflow.NodeInput{}, mcpToolRequest())
	if err == nil || !strings.Contains(err.Error(), "missing_tool") {
		t.Fatalf("Execute() error = %v, want it to name the tool the server has not got", err)
	}
}

func TestMCPClientToolReadsAnSSEList(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{sseList: true}
	server := startMCPStub(t, stub)

	executor := nodes.NewMCPClientToolExecutor(localPolicy())
	output, err := executor.Execute(context.Background(), mcpToolIR(server.URL, map[string]any{"tools": "echo"}), workflow.NodeInput{}, mcpToolRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if descriptors := mcpDescriptors(t, output); len(descriptors) != 1 {
		t.Fatalf("descriptors = %d, want the selected tool from the event stream", len(descriptors))
	}
}

func TestMCPClientToolCallReachesTheServerThroughTheAgent(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{}
	server := startMCPStub(t, stub)

	listing := nodes.NewMCPClientToolExecutor(localPolicy())
	output, err := listing.Execute(context.Background(),
		mcpToolIR(server.URL, map[string]any{"tools": "get_weather"}), workflow.NodeInput{}, mcpToolRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	tools := make([]workflow.Item, 0)
	for _, item := range output[0] {
		tools = append(tools, workflow.Item{JSON: item.JSON})
	}

	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"get_weather","arguments":"{\"city\":\"Oslo\"}"}`),
		assistantAnswer("sunny indeed"),
	})
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	result, err := executor.Execute(context.Background(),
		agentIR(t, map[string]any{"prompt": "Weather?"}),
		workflow.NodeInput{
			"main":  {{JSON: map[string]any{}}},
			"model": {modelItem(provider.URL)},
			"tools": tools,
		}, engine.Request{
			Credentials: agentCredentials(), Execution: agentExecution(),
			Events: func(event engine.NodeEvent) {},
		})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(result[0]) != 1 || result[0][0].JSON["output"] != "sunny indeed" {
		t.Fatalf("agent output = %#v, want the final answer after the tool turn", result)
	}
	args, found := stub.callsTo("get_weather")
	if !found {
		t.Fatal("the stub saw no tools/call; the model turn never became a round trip")
	}
	if args["city"] != "Oslo" {
		t.Errorf("tools/call arguments = %#v, want the model's city", args)
	}
}

func TestMCPClientToolDuplicateNameFailsTheRun(t *testing.T) {
	t.Parallel()

	provider := scriptProvider(t, []string{assistantAnswer("unused")})
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	_, err := executor.Execute(context.Background(),
		agentIR(t, map[string]any{"prompt": "Do it."}),
		workflow.NodeInput{
			"main":  {{JSON: map[string]any{}}},
			"model": {modelItem(provider.URL)},
			"tools": {
				toolItem(map[string]any{
					"kind": "mcp", "name": "get_weather", "description": "A.", "nodeName": "MCP A",
					"serverUrl": "https://mcp.test/", "inputSchema": map[string]any{"type": "object"},
				}),
				toolItem(map[string]any{
					"kind": "calculator", "name": "get_weather", "description": "B.", "nodeName": "Calc B",
					"parameters": map[string]any{"expression": ""},
				}),
			},
		}, engine.Request{
			Credentials: agentCredentials(), Execution: agentExecution(),
			Events: func(event engine.NodeEvent) {},
		})
	if err == nil {
		t.Fatal("Execute() succeeded with two tools under one name; one would shadow the other")
	}
	for _, want := range []string{"get_weather", "MCP A", "Calc B"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err.Error(), want)
		}
	}
}

func TestMCPClientToolRefusesLoopbackUnderDefaultPolicy(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{}
	server := startMCPStub(t, stub)

	executor := nodes.NewMCPClientToolExecutor(safehttp.DefaultPolicy())
	_, err := executor.Execute(context.Background(), mcpToolIR(server.URL, nil), workflow.NodeInput{}, mcpToolRequest())
	if err == nil {
		t.Fatal("Execute() reached loopback under the default policy; the SSRF guard did not apply")
	}
	if !errors.Is(err, safehttp.ErrBlocked) {
		t.Fatalf("Execute() error = %v, want the policy refusal", err)
	}
}

func TestMCPClientToolRefusesAStdioServer(t *testing.T) {
	t.Parallel()

	executor := nodes.NewMCPClientToolExecutor(localPolicy())
	_, err := executor.Execute(context.Background(),
		mcpToolIR("stdio://weather-server", nil), workflow.NodeInput{}, mcpToolRequest())
	if err == nil || !strings.Contains(err.Error(), "stdio") {
		t.Fatalf("Execute() error = %v, want the stdio refusal with its diagnostic", err)
	}
}

func TestMCPClientToolCallErrorIsReportedToTheModel(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{}
	server := startMCPStub(t, stub)

	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"failing_tool","arguments":"{}"}`),
		assistantAnswer("it failed gracefully"),
	})
	var failed []string
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	result, err := executor.Execute(context.Background(),
		agentIR(t, map[string]any{"prompt": "Try it."}),
		workflow.NodeInput{
			"main":  {{JSON: map[string]any{}}},
			"model": {modelItem(provider.URL)},
			"tools": {toolItem(map[string]any{
				"kind": "mcp", "name": "failing_tool", "description": "Fails.", "nodeName": "MCP",
				"serverUrl": server.URL, "inputSchema": map[string]any{"type": "object"},
				"credentials": map[string]any{"httpBearerAuth": "cred-mcp"},
			})},
		}, engine.Request{
			Credentials: agentCredentials(), Execution: agentExecution(),
			Events: func(event engine.NodeEvent) {
				if event.Name == string(ai.EventToolFailed) {
					failed = append(failed, event.Name)
				}
			},
		})
	if err != nil {
		t.Fatalf("Execute() error = %v; a failing tool call must not abort the run", err)
	}
	if len(result[0]) != 1 || result[0][0].JSON["output"] != "it failed gracefully" {
		t.Fatalf("agent output = %#v, want the model to answer after the tool diagnostic", result)
	}
	if len(failed) != 1 {
		t.Errorf("tool failures = %d, want the diagnostic event for the failed call", len(failed))
	}
}

// What the model reads of an answer. A file that came beside a text was left
// out, and the time and size limits were told as a deadline and as bad JSON.
func TestMCPClientToolGivesTheWholeAnswerOrSaysWhatIsMissing(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{
		slowTools: map[string]time.Duration{"slow_tool": 400 * time.Millisecond},
		answers: map[string][]map[string]any{
			"read_file": {
				{"type": "text", "text": "downloaded the file"},
				{"type": "resource", "resource": map[string]any{"uri": "repo://README.md", "text": "# Title"}},
				{"type": "image", "data": "aGk=", "mimeType": "image/png"},
				{"type": "resource_link", "uri": "repo://LICENSE"},
			},
			"huge": {{"type": "text", "text": strings.Repeat("x", 5000)}},
		},
	}
	server := startMCPStub(t, stub)
	policy := localPolicy()
	policy.MaxResponseBytes = 4096
	agent := nodes.NewAgentExecutor(ai.NewLoopRuntime(), policy, nil)
	call := func(name string) (string, error) {
		tool, err := nodes.VectorStoreAnswerToolFromForTest(t.Context(), agent, workflow.IRNode{Name: "Agent"}, map[string]any{
			"kind": "mcp", "name": name, "serverUrl": server.URL, "timeoutSeconds": 0.2,
			"credentials": map[string]any{"httpBearerAuth": "cred-mcp"},
		}, mcpToolRequest())
		if err != nil {
			t.Fatal(err)
		}
		return tool.Invoke(t.Context(), json.RawMessage(`{}`))
	}
	want := "downloaded the file\nrepo://README.md\n# Title\n[A part of the answer that is no text is left out: image]\nLink: repo://LICENSE"
	if answer, err := call("read_file"); err != nil || answer != want {
		t.Errorf("answer = %q, %v, want %q", answer, err, want)
	}
	for name, want := range map[string]string{"huge": "larger than the 4096 bytes", "slow_tool": "did not answer within 200ms (raise Request timeout"} {
		if _, err := call(name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
}

func TestMCPClientToolCallOverBudgetFailsTheCallNotTheRun(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{slowTools: map[string]time.Duration{"slow_tool": 400 * time.Millisecond}}
	server := startMCPStub(t, stub)

	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"slow_tool","arguments":"{}"}`),
		assistantAnswer("too slow, skipping"),
	})
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	result, err := executor.Execute(context.Background(),
		agentIR(t, map[string]any{"prompt": "Try it."}),
		workflow.NodeInput{
			"main":  {{JSON: map[string]any{}}},
			"model": {modelItem(provider.URL)},
			"tools": {toolItem(map[string]any{
				"kind": "mcp", "name": "slow_tool", "description": "Slow.", "nodeName": "MCP",
				"serverUrl": server.URL, "inputSchema": map[string]any{"type": "object"},
				"credentials":    map[string]any{"httpBearerAuth": "cred-mcp"},
				"timeoutSeconds": 0.05,
			})},
		}, engine.Request{
			Credentials: agentCredentials(), Execution: agentExecution(),
			Events: func(event engine.NodeEvent) {},
		})
	if err != nil {
		t.Fatalf("Execute() error = %v; an over-budget call must fail the call, not the run", err)
	}
	if len(result[0]) != 1 || result[0][0].JSON["output"] != "too slow, skipping" {
		t.Fatalf("agent output = %#v, want the model to answer after the timeout diagnostic", result)
	}
}

func TestMCPClientToolExcludeListHidesTools(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{}
	server := startMCPStub(t, stub)
	executor := nodes.NewMCPClientToolExecutor(localPolicy())

	names := func(parameters map[string]any) []string {
		t.Helper()
		output, err := executor.Execute(context.Background(), mcpToolIR(server.URL, parameters), workflow.NodeInput{}, mcpToolRequest())
		if err != nil {
			t.Fatalf("Execute(%v) error = %v", parameters, err)
		}
		listed := []string{}
		for _, descriptor := range mcpDescriptors(t, output) {
			listed = append(listed, descriptor["name"].(string))
		}
		return listed
	}

	// Every tool but the hidden ones; a hidden name the server does not list
	// is ignored rather than failing the run.
	if got := strings.Join(names(map[string]any{"excludeTools": "failing_tool, slow_tool, retired_tool"}), ","); got != "get_weather,echo" {
		t.Errorf("exposed with an exclude list = %q, want get_weather,echo", got)
	}
	// Applied after the include list: a name on both is hidden, not reported
	// as missing from the server.
	if got := strings.Join(names(map[string]any{"tools": "echo, get_weather", "excludeTools": "echo"}), ","); got != "get_weather" {
		t.Errorf("exposed with both lists = %q, want get_weather", got)
	}

	// An expression may give a list as well as text. One that gives nothing
	// would expose every tool.
	said := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	for text, want := range map[string]string{"{{ ['failing_tool', 'slow_tool'] }}": "get_weather,echo", "{{ 'echo' }}": "get_weather,failing_tool,slow_tool"} {
		if got := strings.Join(names(map[string]any{"excludeTools": said(text)}), ","); got != want {
			t.Errorf("exposed with %s hidden = %q, want %s", text, got, want)
		}
	}
	if got := strings.Join(names(map[string]any{"tools": said("{{ ['echo'] }}")}), ","); got != "echo" {
		t.Errorf("exposed with a list = %q, want echo", got)
	}
	for _, key := range []string{"tools", "excludeTools"} {
		_, err := executor.Execute(context.Background(),
			mcpToolIR(server.URL, map[string]any{key: said("{{ $vars.missing }}")}), workflow.NodeInput{}, mcpToolRequest())
		if err == nil || !strings.Contains(err.Error(), "the expression in "+key+" gave nothing") {
			t.Errorf("%s from nothing: %v", key, err)
		}
	}

	_, err := executor.Execute(context.Background(),
		mcpToolIR(server.URL, map[string]any{"tools": "echo", "excludeTools": "echo"}), workflow.NodeInput{}, mcpToolRequest())
	if err == nil || !strings.Contains(err.Error(), "no tools to expose") {
		t.Fatalf("Execute() error = %v, want the empty selection named", err)
	}
}

// legacySSEServer answers the way an MCP server on the older HTTP+SSE
// transport does: a GET opens an event stream that announces where to post,
// and a POST to the stream's URL is an HTML 404 from the web framework.
func legacySSEServer(t *testing.T, streams bool) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && streams {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "event: endpoint\ndata: /messages?sessionId=1\n\n")
			w.(http.Flusher).Flush()
			// The stream stays open until the client goes away, as a real
			// one does; the probe must not wait for it to end.
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "<!DOCTYPE html><pre>Cannot %s %s</pre>", r.Method, r.URL.Path)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestMCPClientToolNamesALegacySSEEndpoint(t *testing.T) {
	t.Parallel()

	server := legacySSEServer(t, true)
	executor := nodes.NewMCPClientToolExecutor(localPolicy())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := executor.Execute(ctx, mcpToolIR(server.URL+"/sse", nil), workflow.NodeInput{}, mcpToolRequest())
	if err == nil {
		t.Fatal("Execute() against an SSE endpoint succeeded")
	}
	for _, want := range []string{"this looks like an SSE endpoint", "streamable HTTP endpoint", "/mcp", "404"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Execute() error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "<!DOCTYPE") {
		t.Errorf("Execute() error = %q quotes the 404 page instead of naming the transport", err)
	}
}

// A 404 from a server that is not an SSE endpoint keeps its own message: the
// probe only renames a failure it has evidence for.
func TestMCPClientToolKeepsAPlain404(t *testing.T) {
	t.Parallel()

	server := legacySSEServer(t, false)
	executor := nodes.NewMCPClientToolExecutor(localPolicy())

	_, err := executor.Execute(context.Background(), mcpToolIR(server.URL+"/wrong", nil), workflow.NodeInput{}, mcpToolRequest())
	if err == nil || !strings.Contains(err.Error(), "MCP initialize failed with status 404") {
		t.Fatalf("Execute() error = %v, want the plain status failure", err)
	}
	if strings.Contains(err.Error(), "SSE") {
		t.Errorf("Execute() error = %q names SSE for a server that does not stream", err)
	}
}

// kilasflowMCPTools stands in for the command tree `kilasflow mcp serve`
// publishes: the node only needs a server that speaks the transport.
type kilasflowMCPTools struct{}

func (kilasflowMCPTools) Tools() []mcp.Tool {
	return []mcp.Tool{
		{Name: "workflow_list", Description: "list workflows", InputSchema: map[string]any{"type": "object"}},
		{Name: "workflow_delete", Description: "delete a workflow", InputSchema: map[string]any{"type": "object"}},
	}
}

func (kilasflowMCPTools) Call(name string, _ map[string]any) (mcp.Result, error) {
	return mcp.Text(name+" ran", false), nil
}

// The MCP Client Tool reaches KilasFlow's own MCP server over its HTTP
// transport — the pairing stdio could not offer — and the stored bearer
// credential is what lets it in.
func TestMCPClientToolSpeaksKilasFlowsOwnHTTPTransport(t *testing.T) {
	t.Parallel()

	handler, err := mcp.NewServer(mcp.Info{Name: "kilasflow"}, kilasflowMCPTools{}).HTTPHandler("sk-live-secret")
	if err != nil {
		t.Fatalf("HTTPHandler() error = %v", err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	executor := nodes.NewMCPClientToolExecutor(localPolicy())
	output, err := executor.Execute(context.Background(),
		mcpToolIR(server.URL+mcp.HTTPPath, map[string]any{"excludeTools": "workflow_delete"}), workflow.NodeInput{}, mcpToolRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	descriptors := mcpDescriptors(t, output)
	if len(descriptors) != 1 || descriptors[0]["name"] != "workflow_list" {
		t.Fatalf("descriptors = %#v, want workflow_list alone", descriptors)
	}
}

// Hiding a tool keeps it from the call path too, not only from the listing: a
// model that names a hidden tool anyway — from the server's documentation, or
// because a prompt told it to — is told the name is not one it can call, and
// the server never sees a tools/call for it.
func TestMCPClientToolAHiddenToolCannotBeCalledThroughTheAgent(t *testing.T) {
	t.Parallel()

	stub := &mcpStubServer{}
	server := startMCPStub(t, stub)

	listing := nodes.NewMCPClientToolExecutor(localPolicy())
	output, err := listing.Execute(context.Background(),
		mcpToolIR(server.URL, map[string]any{"excludeTools": "echo"}), workflow.NodeInput{}, mcpToolRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	tools := make([]workflow.Item, 0)
	for _, item := range output[0] {
		tools = append(tools, workflow.Item{JSON: item.JSON})
	}

	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"echo","arguments":"{\"say\":\"hi\"}"}`),
		assistantAnswer("could not echo"),
	})
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	result, err := executor.Execute(context.Background(),
		agentIR(t, map[string]any{"prompt": "Echo hi"}),
		workflow.NodeInput{
			"main":  {{JSON: map[string]any{}}},
			"model": {modelItem(provider.URL)},
			"tools": tools,
		}, engine.Request{
			Credentials: agentCredentials(), Execution: agentExecution(),
			Events: func(event engine.NodeEvent) {},
		})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(result[0]) != 1 || result[0][0].JSON["output"] != "could not echo" {
		t.Fatalf("agent output = %#v, want the model's answer after the refused call", result)
	}
	if args, called := stub.callsTo("echo"); called {
		t.Fatalf("the hidden tool reached the server with %#v", args)
	}
}

// An MCP server's refusal that echoes a secret is scrubbed before the body is
// cut to its 512 bytes: cut first, the secret's first part would survive, and
// the run's exact-match scrubbing would not find it.
func TestMCPClientToolScrubsARefusalBeforeTheCut(t *testing.T) {
	t.Parallel()

	const secret = "mcp-ABCDEFGHIJKLMNOPQRSTUVWX"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, strings.Repeat("x", 500)+" "+secret+" and more")
	}))
	t.Cleanup(server.Close)
	request := mcpToolRequest()
	request.ScrubSecrets = func(text string) string { return strings.ReplaceAll(text, secret, "[withheld]") }

	_, err := nodes.NewMCPClientToolExecutor(localPolicy()).Execute(context.Background(), mcpToolIR(server.URL+"/mcp", nil), workflow.NodeInput{}, request)
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("Execute() error = %v, want the status failure", err)
	}
	if strings.Contains(err.Error(), secret[:6]) {
		t.Errorf("Execute() error = %q keeps part of the secret", err)
	}
}

// TestMCPClientToolReadsEveryPageOfTheList: a server may hand its tools out in
// pages, and names the next one in nextCursor.
func TestMCPClientToolReadsEveryPageOfTheList(t *testing.T) {
	t.Parallel()
	stub := &mcpStubServer{pageSize: 1}
	output, err := nodes.NewMCPClientToolExecutor(localPolicy()).Execute(context.Background(),
		mcpToolIR(startMCPStub(t, stub).URL, map[string]any{}), workflow.NodeInput{}, mcpToolRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var names []string
	for _, descriptor := range mcpDescriptors(t, output) {
		names = append(names, descriptor["name"].(string))
	}
	if want := []string{"get_weather", "echo", "failing_tool", "slow_tool"}; !slices.Equal(names, want) {
		t.Errorf("tools = %v, want %v", names, want)
	}
	// Every request after the first names the version the first one settled.
	if want := []string{"", "2025-06-18", "2025-06-18", "2025-06-18", "2025-06-18", "2025-06-18"}; !slices.Equal(stub.versions, want) {
		t.Errorf("MCP-Protocol-Version = %q, want %q", stub.versions, want)
	}
}

// TestMCPClientToolNamesAreOnesAModelTakes: MCP allows names that OpenAI and
// Anthropic refuse a request over. The model gets a name it takes, and the
// server is still called by its own.
func TestMCPClientToolNamesAreOnesAModelTakes(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("long", 30)
	stub := &mcpStubServer{tools: []string{"files.read", "files_read", "files/read", long + "a", long + "b", "keep-this"}}
	output, err := nodes.NewMCPClientToolExecutor(localPolicy()).Execute(context.Background(),
		mcpToolIR(startMCPStub(t, stub).URL, map[string]any{}), workflow.NodeInput{}, mcpToolRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	names := map[string]string{}
	for index, descriptor := range mcpDescriptors(t, output) {
		name := descriptor["name"].(string)
		if !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`).MatchString(name) {
			t.Errorf("%q goes to the model as %q, which it refuses", stub.tools[index], name)
		}
		names[name] = stub.tools[index]
	}
	if len(names) != len(stub.tools) || names["files_read"] != "files_read" || names["keep-this"] != "keep-this" {
		t.Errorf("names = %v, want one each and a good name kept", names)
	}

	var dotted string
	for name, own := range names {
		if own == "files.read" {
			dotted = name
		}
	}
	provider := scriptProvider(t, []string{
		assistantToolCalls(`{"name":"` + dotted + `","arguments":"{\"path\":\"a\"}"}`),
		assistantAnswer("read"),
	})
	_, err = nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil).Execute(context.Background(),
		agentIR(t, map[string]any{"prompt": "Read a"}),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}, "model": {modelItem(provider.URL)}, "tools": output[0]},
		engine.Request{Credentials: agentCredentials(), Execution: agentExecution(), Events: func(engine.NodeEvent) {}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if args, found := stub.callsTo("files.read"); !found || args["path"] != "a" {
		t.Errorf("the server was asked for %v, want files.read", stub.callNames)
	}
}

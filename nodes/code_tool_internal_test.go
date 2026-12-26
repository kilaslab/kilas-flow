package nodes

// FEAT-nq1vsx: the Code Tool runs the model's input through JavaScript on the
// Code node's own runtime — the same sandbox, limits and egress policy — and
// answers with what n8n's Code Tool would: the string returned, the text of a
// number, and an error for anything else.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// codeToolOf runs a Code Tool node's executor and wraps the descriptor it
// emits the way the agent does.
func codeToolOf(t *testing.T, javaScript *JSCodeExecutor, parameters map[string]any) ai.Tool {
	t.Helper()
	if _, present := parameters["toolDescription"]; !present {
		parameters["toolDescription"] = "Transforms the input."
	}
	output, err := codeToolExecutor{javaScript: javaScript}.Execute(context.Background(),
		workflow.IRNode{ID: "code-tool", Name: "Code Tool", Parameters: parameters}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("execute error = %v", err)
	}
	descriptor := output[0][0].JSON[descriptorKey].(map[string]any)
	agent := NewAgentExecutor(ai.NewLoopRuntime(), safehttp.DefaultPolicy(), nil, WithAgentJavaScript(javaScript))
	tool, err := agent.toolFrom(context.Background(), workflow.IRNode{Name: "AI Agent"}, descriptor, engine.Request{})
	if err != nil {
		t.Fatalf("toolFrom() error = %v", err)
	}
	return tool
}

func localJavaScript(policy safehttp.Policy, limits jsrun.Limits) *JSCodeExecutor {
	return &JSCodeExecutor{runner: jsrun.NewRunner(jsrun.Options{Limits: limits}), http: newCodeHTTP(policy)}
}

func TestCodeToolRunsTheDefaultBodyOnTheQuery(t *testing.T) {
	t.Parallel()

	// No jsCode at all is n8n's default body, which an export leaves out.
	tool := codeToolOf(t, localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{}), map[string]any{})
	definition := tool.Definition()
	if definition.Name != "Code_Tool" || definition.Description != "Transforms the input." {
		t.Fatalf("definition = %#v", definition)
	}
	if required, _ := definition.Parameters["required"].([]string); len(required) != 1 || required[0] != "query" {
		t.Fatalf("parameters = %#v, want one query string", definition.Parameters)
	}
	for _, arguments := range []string{`{"query":"halo dunia"}`, `{"input":"halo dunia"}`, `"halo dunia"`} {
		answer, err := tool.Invoke(context.Background(), json.RawMessage(arguments))
		if err != nil {
			t.Fatalf("Invoke(%s) error = %v", arguments, err)
		}
		if answer != "HALO DUNIA" {
			t.Fatalf("Invoke(%s) = %q", arguments, answer)
		}
	}
}

// A model that is asked for a text sends a number now and then. The code gets
// it as text, and never an empty text in its place.
func TestCodeToolReadsAQueryThatIsNoText(t *testing.T) {
	t.Parallel()

	tool := codeToolOf(t, localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{}), map[string]any{"jsCode": "return typeof query + ' ' + query"})
	for arguments, want := range map[string]string{
		`{"query":5}`:                    "string 5",
		`{"query":62812345678901234567}`: "string 62812345678901234567",
		`{"query":true}`:                 "string true",
		`{"query":{"order": 5}}`:         `string {"order":5}`,
		`{"query":null,"input":7}`:       "string 7",
		`{"query":null}`:                 "string ",
		`{"other":1}`:                    "string ",
		`2026`:                           "string 2026",
		``:                               "string ",
	} {
		if answer, err := tool.Invoke(context.Background(), json.RawMessage(arguments)); err != nil || answer != want {
			t.Errorf("Invoke(%s) = %q, %v; want %q", arguments, answer, err, want)
		}
	}
}

// n8n turns a number into a string and refuses everything else; the number's
// text is JavaScript's, not Go's.
func TestCodeToolCoercesTheResultAsN8NDoes(t *testing.T) {
	t.Parallel()

	javaScript := localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{})
	for source, want := range map[string]string{
		"return 0.1 + 0.2":                       "0.30000000000000004",
		"return 1e21":                            "1e+21",
		"return 42":                              "42",
		"return 'plain'":                         "plain",
		"return await Promise.resolve('late')":   "late",
		"const query = 'shadowed'; return query": "shadowed",
	} {
		answer, err := codeToolOf(t, javaScript, map[string]any{"jsCode": source}).Invoke(context.Background(), json.RawMessage(`{"query":"x"}`))
		if err != nil || answer != want {
			t.Errorf("%s: answer = %q, %v; want %q", source, answer, err, want)
		}
	}
	for source, kind := range map[string]string{
		"return {a: 1}": "an object",
		"return [1, 2]": "an object",
		"return true":   "a boolean",
		"return":        "undefined",
		"return null":   "an object",
	} {
		_, err := codeToolOf(t, javaScript, map[string]any{"jsCode": source}).Invoke(context.Background(), json.RawMessage(`{"query":"x"}`))
		if !errors.Is(err, ErrCodeToolOutput) || !strings.Contains(err.Error(), kind) {
			t.Errorf("%s: error = %v, want the wrong output type naming %s", source, err, kind)
		}
	}
}

func TestCodeToolReportsWhatTheCodeThrew(t *testing.T) {
	t.Parallel()

	_, err := codeToolOf(t, localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{}), map[string]any{
		"jsCode": "throw new Error('no such city: ' + query)",
	}).Invoke(context.Background(), json.RawMessage(`{"query":"Atlantis"}`))
	var script *jsrun.ScriptError
	if !errors.As(err, &script) || !strings.Contains(err.Error(), "no such city: Atlantis") {
		t.Fatalf("error = %v, want the script's own error", err)
	}
}

// With an input schema the model is asked for the object, its arguments are
// checked against the schema, and the code reads the object as query.
func TestCodeToolWithAnInputSchemaPassesTheObject(t *testing.T) {
	t.Parallel()

	javaScript := localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{})
	fromExample := codeToolOf(t, javaScript, map[string]any{
		"specifyInputSchema": true, "schemaType": CodeToolSchemaFromExample,
		"jsonSchemaExample": `{"city": "Bandung", "days": 3}`,
		"jsCode":            "return query.city + ' for ' + query.days + ' days'",
	})
	properties, _ := fromExample.Definition().Parameters["properties"].(map[string]any)
	if _, ok := properties["city"]; !ok {
		t.Fatalf("schema = %#v, want the example's fields", fromExample.Definition().Parameters)
	}
	answer, err := fromExample.Invoke(context.Background(), json.RawMessage(`{"city":"Medan","days":2}`))
	if err != nil || answer != "Medan for 2 days" {
		t.Fatalf("answer = %q, %v", answer, err)
	}
	if _, err := fromExample.Invoke(context.Background(), json.RawMessage(`{"city":7}`)); err == nil || !strings.Contains(err.Error(), "input schema") {
		t.Fatalf("arguments off the schema were run: %v", err)
	}

	manual := codeToolOf(t, javaScript, map[string]any{
		"specifyInputSchema": true, "schemaType": CodeToolSchemaManual,
		"inputSchema": `{"type":"object","properties":{"n":{"type":"number"}},"required":["n"]}`,
		"jsCode":      "return query.n * 2",
	})
	if answer, err := manual.Invoke(context.Background(), json.RawMessage(`{"n":21}`)); err != nil || answer != "42" {
		t.Fatalf("answer = %q, %v", answer, err)
	}
	if _, err := manual.Invoke(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Fatal("a missing required argument was run")
	}
}

// The tool is the Code node's runtime: its time limit stops a loop, and its
// helper requests go through the deployment's egress policy.
func TestCodeToolKeepsTheCodeNodesLimitsAndEgressPolicy(t *testing.T) {
	t.Parallel()

	looping := codeToolOf(t, localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{Timeout: 200 * time.Millisecond}), map[string]any{
		"jsCode": "while (true) {}",
	})
	if _, err := looping.Invoke(context.Background(), json.RawMessage(`{"query":"x"}`)); !errors.Is(err, jsrun.ErrTimeLimit) {
		t.Fatalf("error = %v, want the time limit", err)
	}

	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		_, _ = w.Write([]byte("inside"))
	}))
	defer server.Close()
	source := "return await this.helpers.httpRequest({ url: '" + server.URL + "', json: false })"
	if _, err := codeToolOf(t, localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{}), map[string]any{"jsCode": source}).
		Invoke(context.Background(), json.RawMessage(`{"query":"x"}`)); err == nil {
		t.Fatal("the tool reached a loopback address under the default policy")
	}
	if called {
		t.Fatal("the loopback server was dialled")
	}
	open := safehttp.DefaultPolicy()
	open.AllowPrivateNetworks = true
	answer, err := codeToolOf(t, localJavaScript(open, jsrun.Limits{}), map[string]any{"jsCode": source}).
		Invoke(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err != nil || answer != "inside" {
		t.Fatalf("under a policy that allows it: %q, %v", answer, err)
	}
}

func TestCodeToolRefusesPythonAndBrokenCode(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]map[string]any{
		"python":         {"language": CodeToolLanguagePython, "pythonCode": DefaultCodeToolPython},
		"syntax":         {"jsCode": "return (("},
		"empty":          {"jsCode": "  "},
		"array schema":   {"specifyInputSchema": true, "jsonSchemaExample": `[1, 2]`},
		"unknown schema": {"specifyInputSchema": true, "schemaType": "fromAI"},
	} {
		parameters["toolDescription"] = "Runs."
		if err := validateCodeToolConfiguration(workflow.Node{Name: "Code Tool", Parameters: parameters}); err == nil {
			t.Errorf("%s: validation accepted it", name)
		}
	}
	// The place is the author's, also on the line that the wrapper begins.
	for code, place := range map[string]string{"return (;": "[line 1, column 9]", "\n  return (;": "[line 2, column 11]"} {
		if err := AnalyzeCodeTool(code); err == nil || !strings.Contains(err.Error(), place) {
			t.Errorf("AnalyzeCodeTool(%q) = %v, want %s", code, err, place)
		}
	}
	err := validateCodeToolConfiguration(workflow.Node{Parameters: map[string]any{
		"toolDescription": "Runs.", "language": CodeToolLanguagePython,
	}})
	if err == nil || err.Error() != CodeToolPythonRefusal() {
		t.Fatalf("python error = %v, want the one refusal", err)
	}
	// The default schema example is n8n's, and an object.
	if err := validateCodeToolConfiguration(workflow.Node{Parameters: map[string]any{
		"toolDescription": "Runs.", "specifyInputSchema": true,
	}}); err != nil {
		t.Fatalf("n8n's default example refused: %v", err)
	}
}

func TestCodeToolRefusesWhenJavaScriptIsOff(t *testing.T) {
	t.Parallel()

	off := localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{})
	off.disabled = JavaScriptDisabled
	if _, err := (codeToolExecutor{javaScript: off}).Execute(context.Background(),
		workflow.IRNode{Name: "Code Tool", Parameters: map[string]any{"toolDescription": "Runs."}}, nil, engine.Request{}); err == nil {
		t.Fatal("the tool node ran with JavaScript off")
	}
	agent := NewAgentExecutor(ai.NewLoopRuntime(), safehttp.DefaultPolicy(), nil, WithAgentJavaScript(off))
	if _, err := agent.toolFrom(context.Background(), workflow.IRNode{Name: "AI Agent"}, map[string]any{
		"kind": toolKindCode, "name": "code", "nodeName": "Code Tool", "jsCode": "return query",
	}, engine.Request{}); err == nil {
		t.Fatal("the agent built a Code Tool with JavaScript off")
	}
}

// recordingEngine is a deployment's JavaScript runtime that records what it
// is asked to run and runs it on an in-process runner.
type recordingEngine struct {
	runner *jsrun.Runner
	tasks  []jsrun.Task
}

func (engine *recordingEngine) Run(ctx context.Context, task jsrun.Task) (jsrun.Result, error) {
	engine.tasks = append(engine.tasks, task)
	return engine.runner.Run(ctx, task)
}

// The production wiring: the Code Tool, the agent and the MCP Server Trigger
// share the Code (JavaScript) node's one executor, so a tool runs on the
// deployment's runtime (its worker pool and limits), on the calling tenant's
// workers, and is refused wherever JavaScript is switched off. Building the
// agent without it would quietly run tools in-process on the shipped
// defaults instead.
func TestCodeToolsRunOnTheDeploymentsJavaScriptRuntime(t *testing.T) {
	t.Parallel()

	deployment := &recordingEngine{runner: jsrun.NewRunner(jsrun.Options{})}
	registry := engine.NewRegistry()
	if err := RegisterExecutors(registry, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil, WithJSRunner(deployment)); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	lookup := func(id string) engine.Executor {
		t.Helper()
		executor, found := registry.Lookup(id)
		if !found {
			t.Fatalf("executor %q is not registered", id)
		}
		return executor
	}
	javaScript, _ := lookup(JSCodeExecutorID).(*JSCodeExecutor)
	agent, _ := lookup(AgentExecutorID).(*AgentExecutor)
	codeTool, _ := lookup(CodeToolExecutorID).(codeToolExecutor)
	trigger, _ := lookup(MCPTriggerExecutorID).(mcpTriggerExecutor)
	if javaScript == nil || agent == nil || agent.javaScript != javaScript || codeTool.javaScript != javaScript || trigger.agent != agent {
		t.Fatalf("the Code node's executor is not the one the agent (%p), the Code Tool (%p) and the MCP trigger's agent (%p) share; want %p",
			agent.javaScript, codeTool.javaScript, trigger.agent, javaScript)
	}

	request := engine.Request{Execution: engine.ExecutionContext{TenantID: "tenant-a"}}
	tool, err := agent.toolFrom(context.Background(), workflow.IRNode{Name: "AI Agent"}, map[string]any{
		"kind": toolKindCode, "name": "shout", "nodeName": "Shout", "jsCode": "return query.toUpperCase()",
	}, request)
	if err != nil {
		t.Fatalf("toolFrom() error = %v", err)
	}
	answer, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"hi"}`))
	if err != nil || answer != "HI" {
		t.Fatalf("Invoke() = %q, %v", answer, err)
	}
	if len(deployment.tasks) != 1 || deployment.tasks[0].Tenant != "tenant-a" {
		t.Fatalf("the deployment's runtime ran %d task(s) %#v, want the tool's one, on tenant-a's workers", len(deployment.tasks), deployment.tasks)
	}

	off := engine.NewRegistry()
	if err := RegisterExecutors(off, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil,
		WithJSRunner(deployment), WithoutJavaScript(JavaScriptDisabled)); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	offAgent, _ := func() (engine.Executor, bool) { return off.Lookup(AgentExecutorID) }()
	if _, err := offAgent.(*AgentExecutor).toolFrom(context.Background(), workflow.IRNode{Name: "AI Agent"}, map[string]any{
		"kind": toolKindCode, "name": "shout", "nodeName": "Shout", "jsCode": "return query",
	}, request); err == nil || !strings.Contains(err.Error(), JavaScriptDisabled) {
		t.Fatalf("toolFrom() with JavaScript off = %v, want the Code node's refusal", err)
	}
}

// What the model (or an MCP client) sends is data: it reaches the code as
// the value of `query` and is never spliced into the source, and the code has
// no more of the host than a Code node has, whatever the input asks for.
func TestCodeToolTreatsTheModelsInputAsData(t *testing.T) {
	t.Parallel()

	javaScript := localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{})
	echo := codeToolOf(t, javaScript, map[string]any{"jsCode": "return query"})
	for _, hostile := range []string{
		"'; return process.env; //",
		"`${globalThis.process}` }).call(this); return [{json:{text:'escaped'}}]; (async function(){",
		" return 1 ",
		strings.Repeat("x", 1<<12),
	} {
		arguments, _ := json.Marshal(map[string]string{"query": hostile})
		answer, err := echo.Invoke(context.Background(), arguments)
		if err != nil || answer != hostile {
			t.Errorf("echo of %.40q = %.40q, %v; want the input back unchanged", hostile, answer, err)
		}
	}

	// A module named by the input is still a module the runtime refuses, and
	// the host's process and filesystem are not there to reach.
	loader := codeToolOf(t, javaScript, map[string]any{"jsCode": "return String(require(query))"})
	for _, module := range []string{"child_process", "fs", "net", "worker_threads"} {
		arguments, _ := json.Marshal(map[string]string{"query": module})
		if answer, err := loader.Invoke(context.Background(), arguments); err == nil {
			t.Errorf("require(%q) from the input = %q, want a refusal", module, answer)
		}
	}
	probe := codeToolOf(t, javaScript, map[string]any{"jsCode": "return [typeof process, typeof Deno, typeof fetch, typeof Function('return this')().process].join(',')"})
	if answer, err := probe.Invoke(context.Background(), json.RawMessage(`{"query":"x"}`)); err != nil || answer != "undefined,undefined,undefined,undefined" {
		t.Errorf("host globals = %q, %v; want none of them", answer, err)
	}
}

// What only the engine finds names the author's place too.
func TestCodeToolNamesTheColumnOfWhatTheEngineRefuses(t *testing.T) {
	t.Parallel()

	tool := codeToolOf(t, localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{}), map[string]any{"jsCode": "let a = 1; let a = 2; return 'x'"})
	if _, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"x"}`)); err == nil || !strings.Contains(err.Error(), "[line 1, column 16]") {
		t.Fatalf("Invoke() error = %v, want [line 1, column 16]", err)
	}
}

// A descriptor is checked again where it runs: code that never passed the
// node's validation (a descriptor built by hand or by another node) is still
// refused by the runtime, not run.
func TestCodeToolCodeIsRefusedAtRunTimeToo(t *testing.T) {
	t.Parallel()

	agent := NewAgentExecutor(ai.NewLoopRuntime(), safehttp.DefaultPolicy(), nil,
		WithAgentJavaScript(localJavaScript(safehttp.DefaultPolicy(), jsrun.Limits{})))
	tool, err := agent.toolFrom(context.Background(), workflow.IRNode{Name: "AI Agent"}, map[string]any{
		"kind": toolKindCode, "name": "shell", "nodeName": "Shell",
		"jsCode": "return require('child_process').execSync('id').toString()",
	}, engine.Request{})
	if err != nil {
		t.Fatalf("toolFrom() error = %v", err)
	}
	answer, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"x"}`))
	var refused *jsrun.UnsupportedError
	if err == nil || !errors.As(err, &refused) {
		t.Fatalf("Invoke() = %q, %v; want the runtime's refusal", answer, err)
	}
}

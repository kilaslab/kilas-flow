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

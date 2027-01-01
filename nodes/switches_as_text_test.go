package nodes_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// An agent writes "true" where the editor writes true. The switch was taken for one
// nobody had set, and nothing told.
func TestASwitchWrittenAsTextIsWhatItSays(t *testing.T) {
	old := map[string]any{workflow.OldResultsSetting: true}

	set := func(settings, options map[string]any) map[string]any {
		t.Helper()
		ir := workflow.IRNode{ID: "s", Name: "Edit", Type: "kilasflow.set", TypeVersion: workflow.V(1), Settings: settings, Parameters: map[string]any{
			"mode": "manual", "options": options,
			"assignments": map[string]any{"assignments": []any{map[string]any{"id": "a", "name": "a.b", "type": "string", "value": "x"}}},
		}}
		output, err := setExecutor(t).Execute(t.Context(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{})
		if err != nil {
			t.Fatal(err)
		}
		return output[0][0].JSON
	}
	whole, nested := map[string]any{"a.b": "x"}, map[string]any{"a": map[string]any{"b": "x"}}
	for _, test := range []struct {
		settings map[string]any
		value    any
		want     map[string]any
	}{
		{nil, false, whole}, {nil, "false", whole}, {nil, " False ", whole}, {nil, "true", nested}, {nil, "no", nested}, {nil, nil, nested},
		{old, false, whole}, {old, "false", nested}, {old, true, nested},
	} {
		if got := set(test.settings, map[string]any{"dotNotation": test.value}); !reflect.DeepEqual(got, test.want) {
			t.Errorf("dot notation %#v with %v = %v, want %v", test.value, test.settings, got, test.want)
		}
	}

	var sent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = string(body) + r.URL.RawQuery
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(server.Close)
	for _, test := range []struct {
		settings map[string]any
		value    any
		want     string
	}{
		{nil, true, `{"a":"1"}b=2`}, {nil, "true", `{"a":"1"}b=2`}, {nil, "false", ""}, {nil, "maybe", ""}, {old, "true", ""}, {old, true, `{"a":"1"}b=2`},
	} {
		sent = ""
		ir := workflow.IRNode{ID: "h", Name: "Call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1), Settings: test.settings, Parameters: map[string]any{
			"method": "POST", "url": server.URL, "sendBody": test.value, "bodyType": "json", "specifyBody": "json", "body": `{"a":"1"}`,
			"sendQuery": test.value, "queryParameters": map[string]any{"b": "2"},
		}}
		if _, err := nodes.NewHTTPExecutor(allowing(server)).Execute(t.Context(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{}); err != nil {
			t.Fatal(err)
		}
		if sent != test.want {
			t.Errorf("send body and query %#v with %v sent %q, want %q", test.value, test.settings, sent, test.want)
		}
	}
}

func setExecutor(t *testing.T) engine.Executor {
	t.Helper()
	registry := engine.NewRegistry()
	if err := nodes.RegisterExecutors(registry, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	executor, found := registry.Lookup("core.set")
	if !found {
		t.Fatal("there is no Edit Fields")
	}
	return executor
}

// The setting of an HTTP Request Tool reaches the request an agent makes with it.
func TestAToolFromBeforeKeepsATextInASwitchOff(t *testing.T) {
	t.Parallel()
	var sent string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = string(body)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(service.Close)
	for _, old := range []bool{false, true} {
		sent = ""
		model := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "1", Name: "order", Arguments: `{}`}), openaitest.Text("Done."))
		graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).model("model", "m", model).attach(workflow.Node{
			ID: "tool", Name: "Order", Type: nodes.HTTPToolNodeType,
			Parameters: map[string]any{"toolName": "order", "toolDescription": "orders", "method": "POST", "url": service.URL,
				"sendBody": "true", "bodyType": "json", "specifyBody": "json", "body": `{"a":"1"}`},
		}, workflow.ConnectionTool, "tool", "tools")
		want := `{"a":"1"}`
		if old {
			workflow.KeepOldResults(&graph.document)
			want = ""
		}
		graph.run(t).output(t)
		if sent != want {
			t.Errorf("saved before 0.2.0 = %t: the tool sent %q, want %q", old, sent, want)
		}
	}
}

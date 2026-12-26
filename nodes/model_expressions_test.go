package nodes_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func asExpression(text string) map[string]any {
	return map[string]any{"mode": "expression", "value": text}
}

// A chat model's own fields may hold expressions. They are read for the item
// the node that asks it works on: the model was sent the expression's own
// source as its name, and a temperature became 0.
func TestAChatModelsFieldsAreReadForEachItem(t *testing.T) {
	t.Parallel()
	for name, root := range map[string]struct {
		kind       string
		parameters map[string]any
	}{
		"agent": {nodes.AgentNodeType, map[string]any{"prompt": asExpression("{{ $json.chatInput }}")}},
		"chain": {nodes.ChainNodeType, map[string]any{"prompt": asExpression("{{ $json.chatInput }}")}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := openaitest.NewFunc(t, func(openaitest.Request) openaitest.Reply { return openaitest.Text("fine") })
			run := newAgentGraph(root.kind, root.parameters).customers("free", "paid").attach(workflow.Node{
				ID: "model", Name: "Chat Model", Type: nodes.ChatModelNodeType, Credentials: map[string]string{"httpBearerAuth": "cred-key"},
				Parameters: map[string]any{
					"model": asExpression("model-{{ $json.plan }}"), "baseUrl": asExpression("{{ '" + server.BaseURL() + "' }}"),
					"stream": false, "temperature": asExpression("{{ $json.plan === 'paid' ? 0.3 : 0 }}"),
					"options": map[string]any{"topP": asExpression("{{ '0.5' }}"), "maxRetries": float64(0)},
				},
			}, workflow.ConnectionLanguageModel, "model", "model").run(t)
			if run.err != nil {
				t.Fatalf("Run() error = %v", run.err)
			}
			if asked := modelsAsked(server); !slices.Equal(asked, []string{"model-free", "model-paid"}) {
				t.Errorf("asked %v", asked)
			}
			for index, want := range []string{`"temperature":0,`, `"temperature":0.3,`} {
				if body := string(server.Requests()[index].Raw); !strings.Contains(body, want) || !strings.Contains(body, `"top_p":0.5`) {
					t.Errorf("request %d = %s, want %s and top_p 0.5", index, body, want)
				}
			}
			run.assertNoSecret(t)
		})
	}
}

// An expression that gives no model is said, rather than answered by the
// model the node would use when nobody chose one.
func TestAnExpressionThatNamesNoModelFailsTheItem(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t)
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).customers("free").attach(workflow.Node{
		ID: "model", Name: "Chat Model", Type: nodes.ChatModelNodeType,
		Parameters: map[string]any{"model": asExpression("{{ $json.nothing }}"), "baseUrl": server.BaseURL()},
	}, workflow.ConnectionLanguageModel, "model", "model").run(t)
	if run.err == nil || !strings.Contains(run.err.Error(), `node "Chat Model": the expression in Model gave nothing`) {
		t.Errorf("error = %v", run.err)
	}
	if asked := modelsAsked(server); len(asked) != 0 {
		t.Errorf("asked %v", asked)
	}
}

// A model behind a selector and a fallback model are read the same way.
func TestAFallbackModelsFieldsAreReadForTheItem(t *testing.T) {
	t.Parallel()
	server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		if request.Model == "main" {
			return openaitest.Fail(503, "down")
		}
		return openaitest.Text("fine")
	})
	run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go", "needsFallback": true}).customers("paid").
		model("model", "main", server).attach(workflow.Node{
		ID: "second", Name: "Second", Type: nodes.ChatModelNodeType,
		Parameters: map[string]any{"model": asExpression("spare-{{ $json.plan }}"), "baseUrl": server.BaseURL(), "stream": false},
	}, workflow.ConnectionLanguageModel, "model", "fallbackModel").run(t)
	run.output(t)
	if asked := modelsAsked(server); !slices.Equal(asked, []string{"main", "spare-paid"}) {
		t.Errorf("asked %v", asked)
	}
}

func TestASettingThatIsNoNumberFailsTheItem(t *testing.T) {
	t.Parallel()
	server := openaitest.New(t)
	run := newAgentGraph(nodes.ChainNodeType, map[string]any{"prompt": "Go"}).customers("free").attach(workflow.Node{
		ID: "model", Name: "Chat Model", Type: nodes.ChatModelNodeType,
		Parameters: map[string]any{"model": "m", "baseUrl": server.BaseURL(), "temperature": asExpression("{{ $json.plan }}")},
	}, workflow.ConnectionLanguageModel, "model", "model").run(t)
	if run.err == nil || !strings.Contains(run.err.Error(), `temperature must be a number, not "free"`) {
		t.Errorf("error = %v", run.err)
	}
}

package nodes_test

// FEAT-nq1vsx: the Think tool is a scratchpad. The model writes a thought,
// gets it back, and nothing else happens: no network, no credentials, no
// state.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestTheThinkToolEchoesTheModelsThought(t *testing.T) {
	t.Parallel()

	var offered string
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if calls == 1 {
			offered = string(body)
		}
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"think","arguments":"{\"thought\":\"First list the steps, then answer.\"}"}}]},"finish_reason":"tool_calls"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`))
	}))
	defer provider.Close()

	var published []ai.Event
	input := agentModelInput(provider.URL)
	// A descriptor with no description: the model is still told what the
	// tool is for, in n8n's own words.
	input["tools"] = []workflow.Item{{JSON: map[string]any{"$ai": map[string]any{
		"kind": "think", "name": "think", "description": "", "nodeName": "Think",
	}}}}
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), localPolicy(), nil)
	agentDefinition, _ := aiRegistry(t).Lookup(nodes.AgentNodeType, workflow.V(1))
	ir := workflow.IRNode{
		ID: "agent", Name: "AI Agent", Type: nodes.AgentNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"prompt": "plan a trip"}, Definition: agentDefinition,
	}
	if _, err := executor.Execute(context.Background(), ir, input, engine.Request{
		Credentials: bearerResolver(),
		Events: func(event engine.NodeEvent) {
			var decoded ai.Event
			if json.Unmarshal(event.Detail, &decoded) == nil {
				published = append(published, decoded)
			}
		},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(offered, `"thought"`) || !strings.Contains(offered, "It will not obtain new information") {
		t.Fatalf("the model was offered %s, want the thought parameter and n8n's description", offered)
	}
	for _, event := range published {
		if event.Kind == ai.EventToolCompleted && event.Tool == "think" {
			if string(event.Detail) != `"{\"thought\":\"First list the steps, then answer.\"}"` {
				t.Fatalf("tool result = %s, want the thought echoed", event.Detail)
			}
			return
		}
	}
	t.Fatalf("no tool result was published: %#v", published)
}

func TestTheThinkToolCompilesFromWhatAnImportWrites(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Get(nodes.ThinkToolNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Think Tool node is not registered")
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{}}); err == nil || !strings.Contains(err.Error(), "toolDescription is required") {
		t.Fatalf("Validate(bare) = %v, want the missing description named", err)
	}

	document := aiDocument([]workflow.Node{{
		ID: "tool", Name: "Think", Type: nodes.ThinkToolNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"toolName": "think", "toolDescription": nodes.DefaultThinkToolDescription},
	}}, []workflow.Connection{{
		ID: "c-tool", Kind: workflow.ConnectionTool,
		Source: workflow.Endpoint{NodeID: "tool", Port: "tool"},
		Target: workflow.Endpoint{NodeID: "agent", Port: "tools"},
	}})
	if _, err := workflow.Compile(document, aiRegistry(t)); err != nil {
		t.Fatalf("Compile() error = %v, want an imported think tool accepted", err)
	}
}

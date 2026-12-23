package nodes

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// calculatorOnTheToolsPort is what the runner delivers on the OpenAI node's
// tools port when a Calculator tool is wired to it.
func calculatorOnTheToolsPort() workflow.NodeInput {
	return workflow.NodeInput{
		"main": {{JSON: map[string]any{}}},
		appToolsPortName: {{JSON: map[string]any{"$ai": map[string]any{
			"kind": "calculator", "name": "calculator", "description": "Evaluates arithmetic.", "nodeName": "Sums",
		}}}},
	}
}

// An app executor builds connected tools only through the deployment's shared
// agent executor, handed to it by withTools. One built without it refuses
// them rather than building them on a bare agent executor of its own, which
// has none of the install's memory, datastore, SQL guard, tool forms or
// JavaScript and would run a tool differently from the AI Agent.
func TestAnAppExecutorWithoutTheSharedAgentRefusesConnectedTools(t *testing.T) {
	t.Parallel()

	ir := workflow.IRNode{ID: "openai", Name: "OpenAI"}
	bare := NewAppModelExecutor(openAIAppProvider(), safehttp.Policy{}, 0)
	if _, err := bare.connectedTools(context.Background(), ir, calculatorOnTheToolsPort(), engine.Request{}, nil); err == nil ||
		!strings.Contains(err.Error(), "no tool executor") {
		t.Fatalf("connectedTools() error = %v, want the tools refused by an executor never given the shared agent", err)
	}
	// No tools connected is no refusal: the step is a plain message.
	if tools, err := bare.connectedTools(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{}, nil); err != nil || tools != nil {
		t.Fatalf("connectedTools() = %v, %v, want nothing to build and no error", tools, err)
	}

	shared := NewAppModelExecutor(openAIAppProvider(), safehttp.Policy{}, 0).
		withTools(NewAgentExecutor(ai.NewLoopRuntime(), safehttp.Policy{}, nil))
	tools, err := shared.connectedTools(context.Background(), ir, calculatorOnTheToolsPort(), engine.Request{}, nil)
	if err != nil || len(tools) != 1 || tools[0].Definition().Name != "calculator" {
		t.Fatalf("connectedTools() = %v, %v, want the calculator built by the shared agent", tools, err)
	}
}

// The Max Tool Calls Iterations option is bounded at this server's cap in the
// editor, and the runtime reads anything past it, and 0, as that cap.
func TestMaxToolsIterationsIsBoundedAtTheServersCap(t *testing.T) {
	t.Parallel()

	definition := appModelNode(openAIAppProvider(), true)
	var found bool
	for _, parameter := range definition.Parameters {
		for _, field := range parameter.Fields {
			if field.Key != appOptionMaxToolsIterations {
				continue
			}
			found = true
			if field.TypeOptions == nil || field.TypeOptions.MaxValue == nil || *field.TypeOptions.MaxValue != maxAppToolsIterations {
				t.Errorf("type options = %#v, want MaxValue %d", field.TypeOptions, maxAppToolsIterations)
			}
			if field.TypeOptions == nil || field.TypeOptions.MinValue == nil || *field.TypeOptions.MinValue != 0 {
				t.Errorf("type options = %#v, want MinValue 0", field.TypeOptions)
			}
		}
	}
	if !found {
		t.Fatal("the OpenAI node declares no Max tool calls iterations option")
	}
	for value, want := range map[float64]int{0: maxAppToolsIterations, 4: 4, 100: 100, 101: maxAppToolsIterations, 5000: maxAppToolsIterations} {
		parameters := map[string]any{modelOptionsKey: map[string]any{appOptionMaxToolsIterations: value}}
		if got := appToolsIterations(parameters); got != want {
			t.Errorf("appToolsIterations(%v) = %d, want %d", value, got, want)
		}
	}
}

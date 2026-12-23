package eino_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/eino"
)

type scripted struct{ turns, tools int }

func (m scripted) reply(r ai.ModelRequest) ai.ModelResponse {
	asked := 0
	for _, msg := range r.Messages {
		if msg.Role == ai.RoleAssistant {
			asked++
		}
	}
	if asked >= m.turns {
		return answer("done")
	}
	out := ai.ModelResponse{Message: ai.Message{Role: ai.RoleAssistant}}
	for i := 0; i < m.tools; i++ {
		out.Message.ToolCalls = append(out.Message.ToolCalls, ai.ToolCall{ID: fmt.Sprintf("c%d-%d", asked, i), Name: "lookup", Arguments: json.RawMessage(`{"q":"x"}`)})
	}
	return out
}
func (m scripted) Complete(_ context.Context, r ai.ModelRequest) (ai.ModelResponse, error) {
	return m.reply(r), nil
}
func (m scripted) Stream(_ context.Context, r ai.ModelRequest, _ func(string)) (ai.ModelResponse, error) {
	return m.reply(r), nil
}

type plain struct{}

func (plain) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{Name: "lookup", Description: "d", Parameters: map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}}}
}
func (plain) Invoke(context.Context, json.RawMessage) (string, error) { return `{"ok":true}`, nil }

func BenchmarkRun(b *testing.B) {
	for name, rt := range map[string]ai.AgentRuntime{"loop": ai.NewLoopRuntime(), "eino": eino.New()} {
		for _, shape := range []scripted{{0, 0}, {1, 1}, {3, 3}, {9, 1}} {
			b.Run(fmt.Sprintf("%s/turns=%d,tools=%d", name, shape.turns, shape.tools), func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					r, err := rt.Run(context.Background(), ai.AgentRequest{Model: shape, ModelName: "m", Input: "go", Tools: []ai.Tool{plain{}}, MaxIterations: 20}, nil)
					if err != nil || r.Output != "done" {
						b.Fatal(r, err)
					}
				}
			})
		}
	}
}

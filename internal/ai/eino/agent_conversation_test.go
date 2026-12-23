package eino_test

// A run that opens with its caller's own message list, and a bound counted in
// model calls: the shape the OpenAI app node's tool loop runs in.

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/eino"
	"github.com/kilaslab/kilas-flow/internal/ai/maf"
)

func TestARunOpensWithItsOwnConversationAsWritten(t *testing.T) {
	t.Parallel()

	tool := &fakeTool{name: "lookup", result: "Jakarta"}
	model := &fakeModel{responses: []ai.ModelResponse{toolTurn("lookup", `{"q":"capital"}`), answer("Jakarta it is.")}}
	conversation := []ai.Message{
		{Role: ai.RoleSystem, Content: "Be brief."},
		{Role: ai.RoleUser, Content: "Capital of Indonesia?"},
		{Role: ai.RoleAssistant, Content: "Let me check."},
		{Role: ai.RoleUser, Content: "Go on."},
	}
	result, err := eino.New().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "m", Conversation: conversation, Tools: []ai.Tool{tool},
		ResponseFormat: "json_object",
	}, nil)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Output != "Jakarta it is." || len(tool.calls) != 1 {
		t.Fatalf("result = %#v, tool calls = %v, want the tool run and the answer", result, tool.calls)
	}
	first := model.requests[0].Messages
	if len(first) != len(conversation) {
		t.Fatalf("first request = %#v, want the conversation exactly, with no system or user turn added", first)
	}
	for index, message := range conversation {
		if first[index].Role != message.Role || first[index].Content != message.Content {
			t.Fatalf("message %d = %#v, want %#v", index, first[index], message)
		}
	}
	for index, request := range model.requests {
		if request.ResponseFormat != "json_object" {
			t.Errorf("request %d response format = %q, want it on every call", index+1, request.ResponseFormat)
		}
	}
	// The caller's slice is not written into by the turns the run adds.
	if len(conversation) != 4 || conversation[3].Content != "Go on." {
		t.Errorf("conversation = %#v, want the caller's list untouched", conversation)
	}
}

func TestAConversationRunRefusesMemoryAndTheFrameworkRuntime(t *testing.T) {
	t.Parallel()

	request := ai.AgentRequest{
		Model: &fakeModel{}, ModelName: "m",
		Conversation: []ai.Message{{Role: ai.RoleUser, Content: "hi"}},
	}
	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	request.Memory = memory
	if err := request.Validate(); err == nil || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("Validate() = %v, want memory beside a conversation refused", err)
	}
	request.Memory = nil
	if err := request.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want a conversation with no input accepted", err)
	}
	if _, err := (maf.Runtime{}).Run(context.Background(), request, nil); err == nil || !strings.Contains(err.Error(), "one input turn") {
		t.Fatalf("maf Run() = %v, want the conversation refused rather than flattened", err)
	}
}

func TestAnswerAtBoundEndsOnTheLastCallWithoutRunningItsTools(t *testing.T) {
	t.Parallel()

	tool := &fakeTool{name: "spin", result: "again"}
	last := toolTurn("spin", `{}`)
	last.Message.Content = "partial"
	last.FinishReason = "tool_calls"
	model := &fakeModel{responses: []ai.ModelResponse{toolTurn("spin", `{}`), toolTurn("spin", `{}`), last}}
	result, err := eino.New().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "m", Input: "spin", Tools: []ai.Tool{tool}, MaxIterations: 3, AnswerAtBound: true,
	}, nil)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(model.requests) != 3 || len(tool.calls) != 2 {
		t.Fatalf("model calls = %d, tool calls = %d, want 3 and 2", len(model.requests), len(tool.calls))
	}
	if !result.MaxIterationsReached || result.Output != "partial" || result.FinishReason != "tool_calls" || result.ToolCalls != 2 {
		t.Fatalf("result = %#v, want the last call's own answer with the bound reported", result)
	}
}

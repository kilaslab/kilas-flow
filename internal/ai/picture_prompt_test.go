package ai_test

import (
	"context"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// TestAPictureAloneIsAPrompt: a chat's visitor may send a picture and write
// nothing, which failed the agent with "an agent needs input". The next turn of
// the same conversation has text for the turn whose picture is not stored,
// because an API refuses a message with no content.
func TestAPictureAloneIsAPrompt(t *testing.T) {
	t.Parallel()

	model := &fakeModel{responses: []ai.ModelResponse{answer("A cat."), answer("Black.")}}
	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	request := ai.AgentRequest{
		Model: model, ModelName: "m", MaxIterations: 3, Images: []string{"data:image/png;base64,aGk="},
		Memory: memory, Session: ai.SessionKey{TenantID: "t", WorkflowID: "w", SessionID: "s"},
	}
	result, err := ai.NewLoopRuntime().Run(context.Background(), request, nil)
	if err != nil {
		t.Fatalf("Run() with a picture and no text, error = %v", err)
	}
	if result.Output != "A cat." {
		t.Fatalf("Output = %q, want the model's answer", result.Output)
	}

	request.Images, request.Input = nil, "What colour is it?"
	if _, err := ai.NewLoopRuntime().Run(context.Background(), request, nil); err != nil {
		t.Fatalf("Run() for the next turn, error = %v", err)
	}
	messages := model.requests[1].Messages
	if len(messages) != 3 || messages[0].Content != "[1 picture(s)]" || len(messages[0].Images) != 0 {
		t.Fatalf("messages = %#v, want the picture's turn named in words", messages)
	}

	request.Input = " "
	if err := request.Validate(); err == nil {
		t.Fatal("Validate() = nil, want a run with neither text nor picture refused")
	}
}

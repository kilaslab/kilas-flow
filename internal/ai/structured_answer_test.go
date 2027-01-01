package ai_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// formatModel records the format tool it is offered and answers through it.
type formatModel struct {
	arguments  string
	parameters map[string]any
}

func (model *formatModel) Complete(_ context.Context, request ai.ModelRequest) (ai.ModelResponse, error) {
	for _, tool := range request.Tools {
		if tool.Name == ai.FormatFinalJSONResponse {
			model.parameters = tool.Parameters
		}
	}
	return ai.ModelResponse{Message: ai.Message{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{{
		ID: "call_1", Name: ai.FormatFinalJSONResponse, Arguments: json.RawMessage(model.arguments),
	}}}}, nil
}

func (model *formatModel) Stream(ctx context.Context, request ai.ModelRequest, _ func(string)) (ai.ModelResponse, error) {
	return model.Complete(ctx, request)
}

// A tool takes an object, so an answer of another shape is asked for inside one
// and comes back without it.
func TestAStructuredAnswerNeedNotBeAnObject(t *testing.T) {
	t.Parallel()
	list := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	named := map[string]any{"type": "object", "properties": map[string]any{"Full name": map[string]any{"type": "string"}}, "required": []any{"Full name"}}
	loose := map[string]any{"type": "object", "properties": map[string]any{"Full name": map[string]any{"type": "string"}}}
	plain := map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}, "required": []any{"name"}}
	for _, try := range []struct {
		name            string
		schema          map[string]any
		arguments, want string
		wrapped         bool
	}{
		{"a list", list, `{"output":["a","b"]}`, `["a","b"]`, true},
		{"a list, given bare", list, `["a","b"]`, `["a","b"]`, true},
		{"a name Anthropic refuses", named, `{"output":{"Full name":"Budi"}}`, `{"Full name":"Budi"}`, true},
		{"such a name that may be missing", loose, `{"output":{"Full name":"Budi"}}`, `{"Full name":"Budi"}`, true},
		{"such a name, given bare", loose, `{"Full name":"Budi"}`, `{"Full name":"Budi"}`, true},
		{"an object", plain, `{"name":"Budi"}`, `{"name":"Budi"}`, false},
		{"an object, wrapped as n8n words it", plain, `{"output":{"name":"Budi"}}`, `{"name":"Budi"}`, false},
	} {
		model := &formatModel{arguments: try.arguments}
		result, err := ai.NewLoopRuntime().Run(t.Context(), ai.AgentRequest{
			Model: model, ModelName: "m", Input: "x", OutputSchema: try.schema,
		}, nil)
		if err != nil || result.Output != try.want {
			t.Errorf("%s: %q, %v, want %s", try.name, result.Output, err, try.want)
		}
		properties, _ := model.parameters["properties"].(map[string]any)
		if _, wrapped := properties["output"]; model.parameters["type"] != "object" || wrapped != try.wrapped {
			t.Errorf("%s: the model was offered %v", try.name, model.parameters)
		}
	}
}

// A whole number in an example stands for a number.
func TestAnExamplesWholeNumberTakesAFraction(t *testing.T) {
	t.Parallel()
	schema, _, err := ai.ParseOutputSchema(map[string]any{"schemaType": "exampleJson", "exampleJson": `{"price":10}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ai.ParseAndValidateOutput(schema, `{"price":10.5}`); err != nil {
		t.Error(err)
	}
}

func TestAListIsAskedForAsAList(t *testing.T) {
	t.Parallel()
	if said := ai.FormatInstructions(map[string]any{"type": "array"}); !strings.HasPrefix(said, "Reply with a single JSON array") {
		t.Errorf("the model is told %q", said)
	}
}

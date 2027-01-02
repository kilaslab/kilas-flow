package ai_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

func TestParserFinishesThroughFormatTool(t *testing.T) {
	t.Parallel()

	model := &fakeModel{responses: []ai.ModelResponse{
		toolTurn(ai.FormatFinalJSONResponse, `{"city":"Utrecht","tempC":19}`),
	}}
	sink, events := collect()

	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"city":  map[string]any{"type": "string"},
			"tempC": map[string]any{"type": "number"},
		},
		"required": []any{"city"},
	}
	result, err := ai.NewLoopRuntime().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "test-model", Input: "weather?",
		OutputSchema: schema,
	}, sink)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var output map[string]any
	if err := json.Unmarshal([]byte(result.Output), &output); err != nil {
		t.Fatalf("Output = %q, want JSON: %v", result.Output, err)
	}
	if output["city"] != "Utrecht" || output["tempC"] != float64(19) {
		t.Errorf("Output = %v, want the parsed object", output)
	}
	// The synthetic tool is offered to the model and recorded as a tool.
	if len(model.requests) != 1 || len(model.requests[0].Tools) != 1 {
		t.Fatalf("model saw %d tool definitions, want the single format tool", len(model.requests[0].Tools))
	}
	if model.requests[0].Tools[0].Name != ai.FormatFinalJSONResponse {
		t.Errorf("tool name = %q, want the contract name", model.requests[0].Tools[0].Name)
	}
	kinds := map[ai.EventKind]int{}
	for _, event := range *events {
		kinds[event.Kind]++
	}
	if kinds[ai.EventToolStarted] != 1 || kinds[ai.EventToolCompleted] != 1 {
		t.Errorf("tool events = %v, want one started and one completed", kinds)
	}
}

func TestParserFallsBackToPlainText(t *testing.T) {
	t.Parallel()

	// A smaller model answered without calling the tool, but the text parses.
	model := &fakeModel{responses: []ai.ModelResponse{
		answer("```json\n{\"city\":\"Utrecht\"}\n```"),
	}}
	sink, _ := collect()

	schema := map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}}
	result, err := ai.NewLoopRuntime().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "test-model", Input: "weather?",
		OutputSchema: schema,
	}, sink)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var output map[string]any
	if err := json.Unmarshal([]byte(result.Output), &output); err != nil || output["city"] != "Utrecht" {
		t.Errorf("Output = %q, want the fenced JSON parsed", result.Output)
	}
}

func TestParserRetriesThenFailsWithErrorAndRawText(t *testing.T) {
	t.Parallel()

	model := &fakeModel{responses: []ai.ModelResponse{
		toolTurn(ai.FormatFinalJSONResponse, `{"tempC":"hot"}`),
		toolTurn(ai.FormatFinalJSONResponse, `{"tempC":"hot"}`),
		toolTurn(ai.FormatFinalJSONResponse, `{"tempC":"hot"}`),
	}}
	sink, events := collect()

	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tempC": map[string]any{"type": "number"},
		},
	}
	_, err := ai.NewLoopRuntime().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "test-model", Input: "weather?",
		OutputSchema: schema, OutputMaxRetries: 2,
	}, sink)
	if err == nil {
		t.Fatal("Run() succeeded, want a validation failure")
	}
	// The failure carries both the validation error naming the path and the
	// raw text, so it is diagnosable.
	if !strings.Contains(err.Error(), "output.tempC") || !strings.Contains(err.Error(), `{"tempC":"hot"}`) {
		t.Errorf("Run() error = %v, want the path and the raw text", err)
	}
	failures := 0
	pathNamed := false
	for _, event := range *events {
		if event.Kind == ai.EventToolFailed && event.Tool == ai.FormatFinalJSONResponse {
			failures++
			if strings.Contains(event.Error, "output.tempC") {
				pathNamed = true
			}
		}
	}
	if failures != 3 {
		t.Errorf("format tool failures = %d, want 3 (two retries plus the fallback)", failures)
	}
	if !pathNamed {
		t.Errorf("no tool failure named output.tempC; events = %v", *events)
	}
}

func TestParserCoexistsWithRealTools(t *testing.T) {
	t.Parallel()

	weather := &fakeTool{name: "get_weather", result: `{"tempC":19}`}
	model := &fakeModel{responses: []ai.ModelResponse{
		toolTurn("get_weather", `{"city":"Utrecht"}`),
		toolTurn(ai.FormatFinalJSONResponse, `{"city":"Utrecht","tempC":19}`),
	}}
	sink, _ := collect()

	schema := map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}}
	result, err := ai.NewLoopRuntime().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "test-model", Input: "weather?",
		Tools: []ai.Tool{weather}, OutputSchema: schema,
	}, sink)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(weather.calls) != 1 {
		t.Fatalf("real tool calls = %d, want 1", len(weather.calls))
	}
	if result.ToolCalls != 2 {
		t.Errorf("ToolCalls = %d, want both the real tool and the format tool", result.ToolCalls)
	}
	var output map[string]any
	if err := json.Unmarshal([]byte(result.Output), &output); err != nil || output["city"] != "Utrecht" {
		t.Errorf("Output = %q, want the parsed object", result.Output)
	}
}

func TestParseOutputSchemaRejectsBadShapes(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]map[string]any{
		"invalid JSON":   {ai.OutputParserSchemaTypeKey: "jsonSchema", ai.OutputParserSchemaKey: "{nope"},
		"unknown type":   {ai.OutputParserSchemaTypeKey: "jsonSchema", ai.OutputParserSchemaKey: `{"type":"paragraph"}`},
		"missing schema": {ai.OutputParserSchemaTypeKey: "jsonSchema"},
		"bad example":    {ai.OutputParserSchemaTypeKey: "exampleJson", ai.OutputParserExampleKey: "[1,"},
		"bad source":     {ai.OutputParserSchemaTypeKey: "yaml"},
	} {
		if _, _, err := ai.ParseOutputSchema(parameters); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	schema, _, err := ai.ParseOutputSchema(map[string]any{
		ai.OutputParserSchemaTypeKey: "exampleJson",
		ai.OutputParserExampleKey:    `{"city":"Utrecht","tempC":19}`,
	})
	if err != nil {
		t.Fatalf("ParseOutputSchema(example) error = %v", err)
	}
	if err := ai.ValidateValue(schema, map[string]any{"city": "Utrecht", "tempC": float64(19)}, "output"); err != nil {
		t.Errorf("ValidateValue(inferred) = %v", err)
	}
	if err := ai.ValidateValue(schema, map[string]any{"city": "Utrecht"}, "output"); err == nil {
		t.Error("ValidateValue accepted a missing required property")
	}
	// A whole number in an example is an example of a number: held to an
	// integer, the model drops the decimal point and 12500.50 comes back as
	// 1250050.
	if err := ai.ValidateValue(schema, map[string]any{"city": "Utrecht", "tempC": 19.5}, "output"); err != nil {
		t.Errorf("ValidateValue(fractional tempC) = %v, want a whole-number example to admit fractions", err)
	}
	if kind := schema["properties"].(map[string]any)["tempC"].(map[string]any)["type"]; kind != "number" {
		t.Errorf("tempC type = %v, want number", kind)
	}
}

// A repair is asked for with the same token limit and would be cut again.
func TestAnAnswerCutAtTheTokenLimitIsNotRepaired(t *testing.T) {
	t.Parallel()
	schema := map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []any{"city"}}
	for name, response := range map[string]ai.ModelResponse{
		"as text":              answer(`{"city":"Utre`),
		"in the format tool":   toolTurn(ai.FormatFinalJSONResponse, `{"city":"Utre`),
		"closed by the server": toolTurn(ai.FormatFinalJSONResponse, `{}`),
	} {
		for _, reason := range []string{"length", "max_tokens"} {
			response.FinishReason = reason
			model := &fakeModel{responses: []ai.ModelResponse{response, response, response}}
			sink, events := collect()
			_, err := ai.NewLoopRuntime().Run(t.Context(), ai.AgentRequest{
				Model: model, ModelName: "m", Input: "weather?", OutputSchema: schema, MaxTokens: 20,
			}, sink)
			if err == nil || !strings.Contains(err.Error(), "token limit (maxTokens 20)") || !strings.Contains(err.Error(), "Maximum number of tokens") {
				t.Errorf("%s, %s: Run() = %v, want the limit and its setting named", name, reason, err)
			}
			if len(model.requests) != 1 {
				t.Errorf("%s, %s: %d model calls, want 1", name, reason, len(model.requests))
			}
			if last := (*events)[len(*events)-1]; last.Kind != ai.EventAgentFailed {
				t.Errorf("%s, %s: last event = %v, want the failure", name, reason, last.Kind)
			}
		}
	}
}

// A call the token limit cut is never run with what had arrived of it, and a
// model that is cut twice in a row is not asked until its iterations are spent.
func TestAToolCallCutAtTheTokenLimitDoesNotRun(t *testing.T) {
	t.Parallel()
	cut := toolTurn("send", "")
	cut.FinishReason = "length"
	half := toolTurn("send", `{"text":"Dear cus`)
	half.FinishReason = "length"
	sent := 0
	send := funcTool{name: "send", invoke: func(context.Context, string) (string, error) { sent++; return "sent", nil }}

	model := &fakeModel{responses: []ai.ModelResponse{cut, toolTurn("send", `{"text":"Hi"}`), half, toolTurn("send", `{"text":"Bye"}`), answer("done")}}
	result, err := ai.NewLoopRuntime().Run(t.Context(), ai.AgentRequest{Model: model, ModelName: "m", Input: "x", Tools: []ai.Tool{send}}, nil)
	if err != nil || result.Output != "done" || sent != 2 {
		t.Errorf("result = %q, %v after %d sends, want done after the two whole calls", result.Output, err, sent)
	}

	sent = 0
	model = &fakeModel{responses: []ai.ModelResponse{cut, half, half, half}}
	_, err = ai.NewLoopRuntime().Run(t.Context(), ai.AgentRequest{Model: model, ModelName: "m", Input: "x", Tools: []ai.Tool{send}}, nil)
	if err == nil || !strings.Contains(err.Error(), "token limit") || len(model.requests) != 2 || sent != 0 {
		t.Errorf("Run() = %v after %d model calls and %d sends, want the limit named after 2 and 0", err, len(model.requests), sent)
	}
}

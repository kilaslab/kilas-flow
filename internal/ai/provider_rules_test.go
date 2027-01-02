package ai_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// sentTo is the address of a test server that stands in for another host.
type sentTo struct{ target string }

func (to sentTo) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.URL.Scheme, request.URL.Host = "http", strings.TrimPrefix(to.target, "http://")
	return http.DefaultTransport.RoundTrip(request)
}

const streamedOK = "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"

// Mistral refuses a request with a field it does not know, and streams its token
// count without being asked.
func TestMistralIsNotAskedForItsTokenCount(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		if _, present := body["stream_options"]; present {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"object":"error","message":{"detail":[{"type":"extra_forbidden","loc":["body","stream_options"],"msg":"Extra inputs are not permitted"}]}}`)
			return
		}
		_, _ = io.WriteString(w, streamedOK)
	}))
	defer server.Close()
	request := ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}
	for _, try := range []struct {
		base     string
		requests int
	}{
		{"https://api.mistral.ai/v1", 1},
		// A strict server that is not known by name is asked again without it.
		{"https://models.example.com/v1", 2},
	} {
		bodies = nil
		model := ai.NewOpenAICompatible(&http.Client{Transport: sentTo{server.URL}}, try.base, "k")
		response, err := model.Stream(t.Context(), request, nil)
		if err != nil || response.Message.Content != "ok" || len(bodies) != try.requests {
			t.Errorf("%s: %q, %v after %d requests, want ok after %d", try.base, response.Message.Content, err, len(bodies), try.requests)
		}
	}
}

// A limit spent on thinking, or a filter, leaves no answer, which is not an
// empty one.
func TestAnAnswerThatNeverBeganIsAnError(t *testing.T) {
	t.Parallel()
	for _, try := range []struct {
		reason, want string
		declined     bool
	}{{"length", "Maximum number of tokens", false}, {"content_filter", "content filter", true},
		{"content_filter: PROHIBITED_CONTENT", "content filter stopped the answer (prohibited_content)", true},
		{"MALFORMED_FUNCTION_CALL", "a tool call that the provider could not read", false}} {
		for _, stream := range []bool{false, true} {
			body := `{"choices":[{"message":{"content":""},"finish_reason":"` + try.reason + `"}]}`
			if stream {
				body = "data: {\"choices\":[{\"delta\":{\"content\":\"\"},\"finish_reason\":\"" + try.reason + "\"}]}\n\ndata: [DONE]\n\n"
			}
			_, err := askOnce(t, stream, "application/json", body)
			if err == nil || !strings.Contains(err.Error(), try.want) || errors.Is(err, ai.ErrDeclined) != try.declined {
				t.Errorf("%s, stream %v: error = %v", try.reason, stream, err)
			}
		}
	}
	// What was written before the limit is still an answer.
	if answer, err := askOnce(t, false, "application/json", `{"choices":[{"message":{"content":"Half"},"finish_reason":"length"}]}`); err != nil || answer != "Half" {
		t.Errorf("answer = %q, %v, want Half", answer, err)
	}
}

func TestARefusalIsTheAnswer(t *testing.T) {
	t.Parallel()
	for stream, body := range map[bool]string{
		false: `{"choices":[{"message":{"content":null,"refusal":"I can't help with that."},"finish_reason":"stop"}]}`,
		true: "data: {\"choices\":[{\"delta\":{\"content\":null,\"refusal\":\"I can't \"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"refusal\":\"help with that.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n",
	} {
		if answer, err := askOnce(t, stream, "application/json", body); err != nil || answer != "I can't help with that." {
			t.Errorf("stream %v: answer = %q, %v", stream, answer, err)
		}
	}
}

// toolsSent is what a provider is sent for tools.
func toolsSent(t *testing.T, anthropic bool, schema map[string]any) map[string]any {
	t.Helper()
	var body struct {
		Tools []struct {
			InputSchema map[string]any `json:"input_schema"`
			Function    struct {
				Parameters map[string]any `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
	}))
	defer server.Close()
	var model ai.ChatModel = ai.NewOpenAICompatible(server.Client(), server.URL, "")
	if anthropic {
		model = ai.NewAnthropic(server.Client(), server.URL, "", ai.AnthropicOptions{})
	}
	if _, err := model.Complete(t.Context(), ai.ModelRequest{
		Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}, Tools: []ai.ToolDefinition{{Name: "t", Parameters: schema}},
	}); err != nil {
		t.Fatal(err)
	}
	if anthropic {
		return body.Tools[0].InputSchema
	}
	return body.Tools[0].Function.Parameters
}

// One tool whose schema a provider refuses ends the whole request.
func TestAToolsSchemaIsOneThatProvidersTake(t *testing.T) {
	t.Parallel()
	object := func(properties map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": properties}
	}
	for name, try := range map[string]struct{ schema, want map[string]any }{
		"nothing to fill in": {map[string]any{"type": "object"}, object(map[string]any{})},
		"null for nothing":   {map[string]any{"type": "object", "properties": nil}, object(map[string]any{})},
		"the draft's name": {
			map[string]any{"$schema": "http://json-schema.org/draft-07/schema#", "type": "object", "properties": map[string]any{}},
			object(map[string]any{}),
		},
		"a list of anything": {
			object(map[string]any{"rows": map[string]any{"type": "array"}, "deep": object(map[string]any{"more": map[string]any{"type": []any{"array", "null"}}})}),
			object(map[string]any{
				"rows": map[string]any{"type": "array", "items": map[string]any{}},
				"deep": object(map[string]any{"more": map[string]any{"type": []any{"array", "null"}, "items": map[string]any{}}}),
			}),
		},
	} {
		before, _ := json.Marshal(try.schema)
		for _, anthropic := range []bool{false, true} {
			if sent := toolsSent(t, anthropic, try.schema); !reflect.DeepEqual(sent, try.want) {
				t.Errorf("%s, Anthropic %v: sent %v, want %v", name, anthropic, sent, try.want)
			}
		}
		if after, _ := json.Marshal(try.schema); string(after) != string(before) {
			t.Errorf("%s: the tool's own schema became %s", name, after)
		}
	}
}

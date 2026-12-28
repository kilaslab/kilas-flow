package ai_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// toolFrame is a stream frame that carries one fragment of a tool call.
func toolFrame(call string) string {
	return `{"choices":[{"delta":{"tool_calls":[` + call + `]}}]}`
}

// TestStreamedToolCallsAreKeptApart: a call's number says which call a fragment
// continues. Servers that number every call 0, number none, or do not begin at
// 0 still get each of their calls run once with its own arguments.
func TestStreamedToolCallsAreKeptApart(t *testing.T) {
	t.Parallel()
	const end = `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`
	both := []string{`read {"id":1}`, `read {"id":2}`}
	cases := []struct {
		name   string
		frames []string
		want   []string
	}{
		{"numbered, in fragments that alternate", []string{
			toolFrame(`{"index":0,"id":"a","function":{"name":"read","arguments":"{\"id\""}},{"index":1,"id":"b","function":{"name":"read","arguments":"{\"id\""}}`),
			toolFrame(`{"index":0,"function":{"arguments":":1}"}},{"index":1,"function":{"arguments":":2}"}}`),
		}, both},
		{"every call numbered 0", []string{
			toolFrame(`{"index":0,"id":"a","function":{"name":"read","arguments":"{\"id\":1}"}}`),
			toolFrame(`{"index":0,"id":"b","function":{"name":"read","arguments":"{\"id\":2}"}}`),
		}, both},
		{"every call numbered 0, with no ids", []string{
			toolFrame(`{"index":0,"function":{"name":"read","arguments":"{\"id\":1}"}},{"index":0,"function":{"name":"read","arguments":"{\"id\":2}"}}`),
		}, both},
		{"every call numbered 0 and begun with no arguments", []string{
			toolFrame(`{"index":0,"id":"a","function":{"name":"list","arguments":""}}`),
			toolFrame(`{"index":0,"id":"b","function":{"name":"read","arguments":""}}`),
			toolFrame(`{"index":0,"function":{"arguments":"{\"id\":2}"}}`),
		}, []string{`list {}`, `read {"id":2}`}},
		{"no numbers", []string{
			toolFrame(`{"id":"a","function":{"name":"read","arguments":"{\"id\""}}`),
			toolFrame(`{"function":{"arguments":":1}"}}`),
			toolFrame(`{"id":"b","function":{"name":"read","arguments":"{\"id\":2}"}}`),
		}, both},
		{"numbered from 1", []string{
			toolFrame(`{"index":1,"id":"a","function":{"name":"read","arguments":"{\"id\":1}"}}`),
			toolFrame(`{"index":3,"id":"b","function":{"name":"read","arguments":"{\"id\":2}"}}`),
		}, both},
		{"one call that repeats its name and id on every fragment", []string{
			toolFrame(`{"index":0,"id":"a","function":{"name":"read","arguments":"{\"id\""}}`),
			toolFrame(`{"index":0,"id":"a","function":{"name":"read","arguments":":1}"}}`),
			toolFrame(`{"index":0,"id":"a","function":{"name":"read","arguments":""}}`),
		}, both[:1]},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, sseFrames(append(slices.Clone(testCase.frames), end)...))
			}))
			defer server.Close()
			response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").
				Stream(context.Background(), ai.ModelRequest{Model: "m"}, nil)
			if err != nil {
				t.Fatalf("Stream() error = %v", err)
			}
			var got []string
			ids := map[string]bool{"": true}
			for _, call := range response.Message.ToolCalls {
				got = append(got, call.Name+" "+string(call.Arguments))
				if ids[call.ID] {
					t.Errorf("the id %q is empty or used twice", call.ID)
				}
				ids[call.ID] = true
			}
			if !slices.Equal(got, testCase.want) {
				t.Errorf("calls = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestWhatAProviderAddsToACallGoesBackWithIt: Gemini signs a tool call and
// refuses the conversation when the signature is not on the call it is handed
// back, also after the run waited for a person in between.
func TestWhatAProviderAddsToACallGoesBackWithIt(t *testing.T) {
	t.Parallel()
	const signed = `{"google":{"thought_signature":"c2lnbg=="}}`
	const call = `{"index":0,"id":"","type":"function","function":{"name":"refund","arguments":"{}"},"extra_content":` + signed + `}`
	for _, stream := range []bool{false, true} {
		var second struct {
			Messages []struct {
				ToolCallID string `json:"tool_call_id"`
				ToolCalls  []struct {
					ID    string          `json:"id"`
					Extra json.RawMessage `json:"extra_content"`
				} `json:"tool_calls"`
			} `json:"messages"`
		}
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			answer := `"content":"Done"`
			if requests == 1 {
				answer = `"tool_calls":[` + call + `]`
			} else if err := json.NewDecoder(r.Body).Decode(&second); err != nil {
				t.Error(err)
			}
			if stream {
				_, _ = io.WriteString(w, sseFrames(`{"choices":[{"delta":{`+answer+`},"finish_reason":"stop"}]}`))
				return
			}
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant",`+answer+`}}]}`)
		}))
		request := ai.AgentRequest{
			Model: ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test"), Input: "Do it", Stream: stream,
			Tools: []ai.Tool{asks("refund", "refunded", new([]string))},
		}
		runThroughPauses(t, request)
		server.Close()
		if len(second.Messages) != 3 || len(second.Messages[1].ToolCalls) != 1 {
			t.Fatalf("stream %v: the second request holds %+v", stream, second.Messages)
		}
		back := second.Messages[1].ToolCalls[0]
		if string(back.Extra) != signed {
			t.Errorf("stream %v: extra_content came back as %s, want %s", stream, back.Extra, signed)
		}
		if !strings.HasPrefix(back.ID, "call_") || second.Messages[2].ToolCallID != back.ID {
			t.Errorf("stream %v: call %q was answered as %q, want one id that is not empty", stream, back.ID, second.Messages[2].ToolCallID)
		}
	}
}

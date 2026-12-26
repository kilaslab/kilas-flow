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

// askOnce sends one request to a server that answers every request with body.
func askOnce(t *testing.T, stream bool, contentType, body string) (string, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	model := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test")
	request := ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}
	if !stream {
		response, err := model.Complete(context.Background(), request)
		return response.Message.Content, err
	}
	var shown strings.Builder
	response, err := model.Stream(context.Background(), request, func(text string) { shown.WriteString(text) })
	if err == nil && shown.String() != response.Message.Content {
		t.Errorf("streamed %q, answered %q", shown.String(), response.Message.Content)
	}
	return response.Message.Content, err
}

// TestAFailureInsideA200IsTold: a gateway that answers 200 and puts the
// provider's refusal in the body is reported in the provider's words.
func TestAFailureInsideA200IsTold(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"error":{"message":"Insufficient credits","code":402}}`,
		`{"error":"Insufficient credits"}`,
		`{"object":"error","message":"Insufficient credits"}`,
		`{"error":{"message":"Insufficient credits"},"choices":[]}`,
		`{"error":{"message":"Insufficient credits"},"choices":[{"finish_reason":"error","message":{"content":""}}]}`,
	} {
		for _, stream := range []bool{false, true} {
			_, err := askOnce(t, stream, "application/json", body)
			if err == nil || !strings.Contains(err.Error(), "Insufficient credits") {
				t.Errorf("stream %v, %s: error = %v, want the provider's words", stream, body, err)
			}
		}
	}
	// An empty error beside an answer is no failure.
	answer, err := askOnce(t, false, "application/json", `{"error":null,"choices":[{"message":{"content":"Hello"}}]}`)
	if err != nil || answer != "Hello" {
		t.Errorf("answer = %q, %v, want Hello", answer, err)
	}
}

// TestAnAnswerInPartsIsRead: content may be a list of parts, of which the text
// parts are the answer.
func TestAnAnswerInPartsIsRead(t *testing.T) {
	t.Parallel()
	const parts = `[{"type":"thinking","thinking":[{"type":"text","text":"Hm."}]},{"type":"text","text":"Hello, "},{"type":"text","text":"Ada."}]`
	if answer, err := askOnce(t, false, "application/json", `{"choices":[{"message":{"content":`+parts+`}}]}`); err != nil || answer != "Hello, Ada." {
		t.Errorf("answer = %q, %v, want Hello, Ada.", answer, err)
	}
	stream := sseFrames(`{"choices":[{"delta":{"content":`+parts+`}}]}`, `{"choices":[{"delta":{"content":" Bye."},"finish_reason":"stop"}]}`)
	if answer, err := askOnce(t, true, "text/event-stream", stream); err != nil || answer != "Hello, Ada. Bye." {
		t.Errorf("streamed answer = %q, %v, want Hello, Ada. Bye.", answer, err)
	}
}

// TestTheTokenLimitGoesUnderTheNameTheModelReads: OpenAI's reasoning models
// refuse max_tokens, and many compatible servers know only that name.
func TestTheTokenLimitGoesUnderTheNameTheModelReads(t *testing.T) {
	t.Parallel()
	const refusal = `{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead."}}`
	for _, testCase := range []struct {
		name, base string
		reasoning  bool
		want       []string
	}{
		{"OpenAI", "https://api.openai.com/v1", true, []string{"max_completion_tokens"}},
		{"a compatible server", "https://models.example/v1", false, []string{"max_tokens"}},
		{"an OpenAI model behind a gateway", "https://models.example/v1", true, []string{"max_tokens", "max_completion_tokens"}},
	} {
		for _, stream := range []bool{false, true} {
			var sent []string
			client := &http.Client{Transport: roundTrip(func(request *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				name := "max_tokens"
				if _, newer := body["max_completion_tokens"]; newer {
					name = "max_completion_tokens"
				}
				if body[name] != float64(50) {
					t.Errorf("%s: the limit is %v, want 50", testCase.name, body[name])
				}
				sent = append(sent, name)
				answer := httptest.NewRecorder()
				switch {
				case testCase.reasoning && name == "max_tokens":
					answer.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(answer, refusal)
				case stream:
					_, _ = io.WriteString(answer, sseFrames(`{"choices":[{"delta":{"content":"Hi"},"finish_reason":"stop"}]}`))
				default:
					_, _ = io.WriteString(answer, `{"choices":[{"message":{"content":"Hi"}}]}`)
				}
				return answer.Result(), nil
			})}
			model := ai.NewOpenAICompatible(client, testCase.base, "sk-test")
			request := ai.ModelRequest{Model: "m", MaxTokens: 50}
			var response ai.ModelResponse
			var err error
			if stream {
				response, err = model.Stream(context.Background(), request, nil)
			} else {
				response, err = model.Complete(context.Background(), request)
			}
			if err != nil || response.Message.Content != "Hi" || !slices.Equal(sent, testCase.want) {
				t.Errorf("%s, stream %v: answer %q, error %v, sent %v, want %v", testCase.name, stream, response.Message.Content, err, sent, testCase.want)
			}
		}
	}
	// Any other refusal is reported as it came.
	client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		answer := httptest.NewRecorder()
		answer.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(answer, `{"error":{"message":"No such model"}}`)
		return answer.Result(), nil
	})}
	_, err := ai.NewOpenAICompatible(client, "https://models.example/v1", "sk-test").Complete(context.Background(), ai.ModelRequest{Model: "m", MaxTokens: 50})
	if err == nil || !strings.Contains(err.Error(), "No such model") {
		t.Errorf("error = %v, want the provider's words", err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (send roundTrip) RoundTrip(request *http.Request) (*http.Response, error) { return send(request) }

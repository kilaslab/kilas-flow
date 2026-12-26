package ai_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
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

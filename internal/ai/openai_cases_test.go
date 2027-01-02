package ai_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// What a provider refuses or fails to answer: how often it is asked, and what
// of its words reaches the person. Mistral and Gemini write their errors
// differently from OpenAI.
func TestAChatModelAsksAgainOnlyWhereItHelps(t *testing.T) {
	t.Cleanup(ai.SkipRetryWaitsForTest())
	const answer = `{"choices":[{"index":0,"message":{"role":"assistant","content":"Ada"},"finish_reason":"stop"}]}`
	for name, test := range map[string]struct {
		status int
		body   string
		fails  int64
		asked  int64
		want   string
	}{
		"Mistral, no credit": {402, `{"message":"Your balance is used up","request_id":"a1"}`, 9, 1, "status 402: {\"message\":\"Your balance is used up\""},
		"Mistral, a field it does not know": {422, `{"object":"error","message":{"detail":[{"type":"extra_forbidden","loc":["body","foo"],"msg":"Extra inputs are not permitted"}]}}`,
			9, 1, "Extra inputs are not permitted"},
		"Mistral, too many requests": {429, `{"message":"Requests rate limit exceeded"}`, 2, 3, ""},
		"Gemini, overloaded once":    {503, `[{"error":{"code":503,"message":"The model is overloaded.","status":"UNAVAILABLE"}}]`, 1, 2, ""},
		"Gemini, overloaded":         {503, `[{"error":{"code":503,"message":"The model is overloaded.","status":"UNAVAILABLE"}}]`, 9, 3, "The model is overloaded."},
		"OpenAI, a model of another endpoint": {404, `{"error":{"message":"Model kopi-1 answers on another endpoint.","type":"invalid_request_error","param":"model","code":null}}`,
			9, 1, "Model kopi-1 answers on another endpoint"},
		"a connection that broke twice": {0, "", 2, 3, ""},
		"a provider that is gone":       {0, "", 9, 3, "call model"},
	} {
		for _, stream := range []bool{false, true} {
			var asked atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				switch {
				case asked.Add(1) > test.fails && stream:
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, sseFrames(`{"choices":[{"delta":{"content":"Ada"},"finish_reason":"stop"}]}`))
				case asked.Load() > test.fails:
					_, _ = io.WriteString(w, answer)
				case test.status == 0:
					connection, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = connection.Close()
				default:
					w.WriteHeader(test.status)
					_, _ = io.WriteString(w, test.body)
				}
			}))
			t.Cleanup(server.Close)
			model := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test")
			request := ai.ModelRequest{Model: "m", MaxRetries: 2, Messages: []ai.Message{{Role: ai.RoleUser, Content: "Ada stok?"}}}
			ask := model.Complete
			if stream {
				ask = func(ctx context.Context, request ai.ModelRequest) (ai.ModelResponse, error) {
					return model.Stream(ctx, request, nil)
				}
			}
			response, err := ask(t.Context(), request)
			if asked.Load() != test.asked {
				t.Errorf("%s, stream %v: asked %d times, want %d", name, stream, asked.Load(), test.asked)
			}
			switch {
			case test.want == "" && (err != nil || response.Message.Content != "Ada"):
				t.Errorf("%s, stream %v: %q, %v, want the answer", name, stream, response.Message.Content, err)
			case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
				t.Errorf("%s, stream %v: %v, want %q", name, stream, err, test.want)
			}
		}
	}
}

// Mistral puts the sources of an answer among its parts, by text or by number.
// They are no part of the text, and do not break it.
func TestReferencesInAnAnswerAreNotItsText(t *testing.T) {
	t.Parallel()
	const parts = `[{"type":"text","text":"Stok 12"},{"type":"reference","reference_ids":["gudang-1",2]},{"type":"text","text":" karung."}]`
	if answer, err := askOnce(t, false, "application/json", `{"choices":[{"message":{"content":`+parts+`},"finish_reason":"stop"}]}`); err != nil || answer != "Stok 12 karung." {
		t.Errorf("answer = %q, %v", answer, err)
	}
	stream := sseFrames(`{"choices":[{"delta":{"content":"Stok 12"}}]}`, `{"choices":[{"delta":{"content":[{"type":"reference","reference_ids":["gudang-1",2]}]}}]}`,
		`{"choices":[{"delta":{"content":" karung."},"finish_reason":"stop"}]}`)
	if answer, err := askOnce(t, true, "text/event-stream", stream); err != nil || answer != "Stok 12 karung." {
		t.Errorf("streamed answer = %q, %v", answer, err)
	}
}

// Gateways count tokens in part, as null or not at all. The answer does not
// depend on it, and the counts that came are kept.
func TestAnAnswerDoesNotNeedItsTokenCount(t *testing.T) {
	t.Parallel()
	for usage, want := range map[string]ai.Usage{
		``:                                 {},
		`,"usage":null`:                    {},
		`,"usage":{}`:                      {},
		`,"usage":{"cost":0.1}`:            {},
		`,"usage":{"prompt_tokens":7}`:     {PromptTokens: 7},
		`,"usage":{"completion_tokens":3}`: {CompletionTokens: 3},
		`,"usage":{"prompt_tokens":7,"completion_tokens":null,"total_tokens":7}`: {PromptTokens: 7, TotalTokens: 7},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]`+usage+`}`)
		}))
		t.Cleanup(server.Close)
		response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "").Complete(t.Context(), ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}})
		got := response.Usage
		if err != nil || response.Message.Content != "ok" || got.PromptTokens != want.PromptTokens || got.CompletionTokens != want.CompletionTokens {
			t.Errorf("%s: %q with %+v, %v, want %+v", usage, response.Message.Content, got, err, want)
		}
	}
}

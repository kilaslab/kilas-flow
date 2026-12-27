package ai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// The request lets go of its body once it is sent, so a second attempt and a redirect need
// the whole of it again.
func TestARequestSentAgainIsWhole(t *testing.T) {
	const answer = `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`
	for _, provider := range []string{"openai", "anthropic"} {
		for _, first := range []int{http.StatusServiceUnavailable, http.StatusTemporaryRedirect} {
			t.Run(provider+" "+http.StatusText(first), func(t *testing.T) {
				var bodies []string
				server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
					body, err := io.ReadAll(request.Body)
					if err != nil || request.ContentLength != int64(len(body)) {
						t.Errorf("%d bytes of %d: %v", len(body), request.ContentLength, err)
					}
					if bodies = append(bodies, string(body)); len(bodies) == 1 {
						response.Header().Set("Location", request.URL.Path)
						response.WriteHeader(first)
						return
					}
					_, _ = io.WriteString(response, answer)
				}))
				defer server.Close()
				var model ai.ChatModel = ai.NewOpenAICompatible(server.Client(), server.URL, "")
				if provider == "anthropic" {
					model = ai.NewAnthropic(server.Client(), server.URL, "", ai.AnthropicOptions{})
				}
				content := strings.Repeat("large ", 100_000)
				_, err := model.Complete(t.Context(), ai.ModelRequest{
					Model: "m", MaxRetries: 1, Messages: []ai.Message{{Role: ai.RoleUser, Content: content}},
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(bodies) != 2 || bodies[0] != bodies[1] || !strings.Contains(bodies[1], content) {
					t.Errorf("%d requests, and the second is not the first again", len(bodies))
				}
			})
		}
	}
}

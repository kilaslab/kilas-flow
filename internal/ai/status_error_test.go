package ai_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// A gateway that echoes the API key in its error body has the key withheld
// before the body is cut to its 500 bytes. Cut first, a key straddling the
// cut leaves its first part in the error, and the run's exact-match
// scrubbing, which only ever sees that part, cannot remove it.
func TestModelRefusalWithholdsAKeyTheCutWouldSplit(t *testing.T) {
	t.Parallel()

	const key = "sk-ABCDEFGHIJKLMNOPQRSTUVWXYZ0123"
	for _, pad := range []int{470, 480, 490, 499} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			echoed := r.Header.Get("Authorization") + r.Header.Get("x-api-key")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(strings.Repeat("x", pad) + " " + strings.TrimPrefix(echoed, "Bearer ") + " is not valid"))
		}))
		request := ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}
		for name, model := range map[string]interface {
			Complete(context.Context, ai.ModelRequest) (ai.ModelResponse, error)
		}{
			"openai":    ai.NewOpenAICompatible(server.Client(), server.URL, key),
			"anthropic": ai.NewAnthropic(server.Client(), server.URL, key, ai.AnthropicOptions{}),
		} {
			_, err := model.Complete(context.Background(), request)
			if err == nil || !strings.Contains(err.Error(), "status 401") {
				t.Fatalf("%s pad %d: Complete() error = %v, want the status named", name, pad, err)
			}
			if strings.Contains(err.Error(), key[:6]) {
				t.Errorf("%s pad %d: Complete() error = %q keeps part of the key", name, pad, err)
			}
		}
		server.Close()
	}

	// A short body keeps its explanation, with the key withheld whole.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("key " + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") + " is not valid"))
	}))
	defer server.Close()
	_, err := ai.NewOpenAICompatible(server.Client(), server.URL, key).Complete(context.Background(),
		ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}})
	if err == nil || !strings.HasSuffix(err.Error(), "key [redacted] is not valid") {
		t.Errorf("Complete() error = %v, want the explanation with the key withheld", err)
	}
}

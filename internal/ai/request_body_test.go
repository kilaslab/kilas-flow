package ai_test

import (
	"encoding/json"
	"fmt"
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

// Pictures are read from their messages as the request is sent, each in its place.
func TestPicturesOfARequestAreInTheirPlaces(t *testing.T) {
	large := func(letter string) string { return "data:image/png;base64," + strings.Repeat(letter, 100_000) + "==" }
	images := [][]string{
		{large("a"), "https://example.test/p.png", large("b")},
		{"data:image/png;base64,c21hbGw=", "data:image/svg+xml;utf8,<svg>" + strings.Repeat("d", 10_000) + "</svg>"},
		{large("e")},
	}
	var sent []byte
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		sent, _ = io.ReadAll(request.Body)
		if request.ContentLength != int64(len(sent)) {
			t.Errorf("%d bytes of %d", len(sent), request.ContentLength)
		}
		_, _ = io.WriteString(response, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
	}))
	defer server.Close()
	for name, model := range map[string]ai.ChatModel{
		"openai":    ai.NewOpenAICompatible(server.Client(), server.URL, ""),
		"anthropic": ai.NewAnthropic(server.Client(), server.URL, "", ai.AnthropicOptions{}),
	} {
		request := ai.ModelRequest{Model: "m", MaxRetries: 1}
		for index, pictures := range images {
			request.Messages = append(request.Messages,
				ai.Message{Role: ai.RoleUser, Content: fmt.Sprintf("turn %d", index), Images: pictures},
				ai.Message{Role: ai.RoleAssistant, Content: "yes"})
		}
		if _, err := model.Complete(t.Context(), request); err != nil {
			t.Fatal(err)
		}
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.Unmarshal(sent, &body); err != nil || len(body.Messages) != 6 {
			t.Fatalf("%s: %d messages, %v", name, len(body.Messages), err)
		}
		for index, pictures := range images {
			var parts []struct {
				Text     string
				ImageURL struct{ URL string } `json:"image_url"`
				Source   struct {
					URL, Data string
					MediaType string `json:"media_type"`
				}
			}
			if err := json.Unmarshal(body.Messages[2*index].Content, &parts); err != nil || len(parts) != len(pictures)+1 {
				t.Fatalf("%s: turn %d has %d parts, %v", name, index, len(parts), err)
			}
			for number, part := range parts[1:] {
				got := part.ImageURL.URL + part.Source.URL
				if part.Source.Data != "" {
					got = "data:" + part.Source.MediaType + ";base64," + part.Source.Data
				}
				if got != pictures[number] {
					t.Errorf("%s: picture %d of turn %d has %d bytes, want %d", name, number, index, len(got), len(pictures[number]))
				}
			}
		}
	}
}

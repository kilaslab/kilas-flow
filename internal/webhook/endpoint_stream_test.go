package webhook_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// streamingProvider is an OpenAI-compatible endpoint that streams its answer
// a word at a time, pausing between words so the caller sees them arrive.
func streamingProvider(t *testing.T, words []string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, word := range words {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{"content":`+strconv.Quote(word)+`}}]}`)
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(5 * time.Millisecond)
		}
		_, _ = w.Write([]byte("data: " + `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(server.Close)
	return server
}

// chatEndpointDocument is POST /v1/chat answered by a Basic LLM Chain whose
// model is the given provider, followed by a No Op that passes its answer on.
func chatEndpointDocument(name string, endpoint map[string]any, providerURL string) workflow.Document {
	parameters := map[string]any{"method": http.MethodPost, "version": "v1", "path": "/chat"}
	for key, value := range endpoint {
		parameters[key] = value
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          name,
		Nodes: []workflow.Node{
			{ID: "trigger", Name: "API Endpoint", Type: nodes.APIEndpointNodeType, TypeVersion: workflow.V(1), Parameters: parameters},
			{
				ID: "chain", Name: "Writer", Type: nodes.ChainNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"promptType": "define", "text": "Say hello"},
			},
			{
				ID: "model", Name: "Model", Type: nodes.ChatModelNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"model": "test-model", "baseUrl": providerURL, "stream": true},
			},
			{ID: "other", Name: "Other", Type: nodes.NoOpNodeType, TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			{ID: "c1", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "trigger", Port: "main"}, Target: workflow.Endpoint{NodeID: "chain", Port: "main"}},
			{ID: "c2", Kind: workflow.ConnectionLanguageModel, Source: workflow.Endpoint{NodeID: "model", Port: "model"}, Target: workflow.Endpoint{NodeID: "chain", Port: "model"}},
			{ID: "c3", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "chain", Port: "main"}, Target: workflow.Endpoint{NodeID: "other", Port: "main"}},
		},
		Settings: map[string]any{},
	}
}

func streamedEvents(t *testing.T, body string) (deltas []string, last string, lastData string) {
	t.Helper()
	for _, block := range strings.Split(body, "\n\n") {
		var name, data string
		for _, line := range strings.Split(block, "\n") {
			if value, ok := strings.CutPrefix(line, "event: "); ok {
				name = value
			}
			if value, ok := strings.CutPrefix(line, "data: "); ok {
				data = value
			}
		}
		switch name {
		case "":
		case "delta":
			var payload struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal([]byte(data), &payload); err != nil {
				t.Fatalf("delta %q is not JSON: %v", data, err)
			}
			deltas = append(deltas, payload.Text)
		default:
			last, lastData = name, data
		}
	}
	return deltas, last, lastData
}

// End to end: a caller of a streaming endpoint sees the chain's answer arrive
// as text deltas and then the whole result, from one ordinary run.
func TestAStreamingEndpointStreamsTheChainsAnswer(t *testing.T) {
	words := []string{"Halo", ", ", "apa ", "kabar", "?"}
	provider := streamingProvider(t, words)
	h := newHarness(t)
	h.activate(t, chatEndpointDocument("Chat", map[string]any{
		"responseMode": "streaming", "responseData": "allEntries",
	}, provider.URL))
	router, base := h.endpointServer(t)

	recorder := h.serveWhileDraining(router, httptest.NewRequest(http.MethodPost, base+"/v1/chat", strings.NewReader(`{}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d (body %s), want 200", recorder.Code, recorder.Body)
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Errorf("Content-Type = %q, want an event stream", got)
	}
	// Through every wrapper the router puts around the writer, each event is
	// flushed to the caller rather than buffered until the run ends.
	if !recorder.Flushed {
		t.Error("the stream was never flushed through the endpoint router's writers")
	}
	deltas, last, lastData := streamedEvents(t, recorder.Body.String())
	if got := strings.Join(deltas, ""); got != strings.Join(words, "") {
		t.Errorf("streamed text = %q, want the whole answer", got)
	}
	if last != "done" {
		t.Fatalf("stream ended with %q (body %s), want done", last, recorder.Body)
	}
	var result []map[string]any
	if err := json.Unmarshal([]byte(lastData), &result); err != nil {
		t.Fatalf("done data %q is not an array: %v", lastData, err)
	}
	if len(result) != 1 || result[0]["text"] != strings.Join(words, "") {
		t.Errorf("done = %v, want the chain's item", result)
	}
}

// Stream From Nodes names the nodes the caller hears; naming another node
// keeps the chain's text off the wire while the result still arrives.
func TestAStreamingEndpointStreamsOnlyTheNodesItNames(t *testing.T) {
	words := []string{"private ", "reasoning"}
	provider := streamingProvider(t, words)
	h := newHarness(t)
	h.activate(t, chatEndpointDocument("Chat", map[string]any{
		"responseMode": "streaming", "options": map[string]any{"streamNodes": "Other"},
	}, provider.URL))
	router, base := h.endpointServer(t)

	recorder := h.serveWhileDraining(router, httptest.NewRequest(http.MethodPost, base+"/v1/chat", strings.NewReader(`{}`)))
	deltas, last, _ := streamedEvents(t, recorder.Body.String())
	if len(deltas) != 0 {
		t.Errorf("deltas = %q, want none from a node the endpoint does not name", deltas)
	}
	if last != "done" {
		t.Errorf("stream ended with %q (body %s), want done", last, recorder.Body)
	}
}

// A name that matches no node is refused when the workflow is saved, rather
// than streaming nothing with no one told why.
func TestAStreamingEndpointRefusesANodeNameItCannotFind(t *testing.T) {
	h := newHarness(t)
	document := chatEndpointDocument("Chat", map[string]any{
		"responseMode": "streaming", "options": map[string]any{"streamNodes": "Writer, Ghost"},
	}, "http://127.0.0.1:1")
	stored, err := h.workflows.SaveDraft(context.Background(), h.tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	_, err = h.workflows.Activate(context.Background(), h.tenant, stored.ID, h.registry)
	if err == nil || !strings.Contains(err.Error(), `"Ghost"`) {
		t.Fatalf("Activate() error = %v, want the missing name refused", err)
	}
	if strings.Contains(err.Error(), `"Writer"`) {
		t.Errorf("error %q names a node that exists", err)
	}
}

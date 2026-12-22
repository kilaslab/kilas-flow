//go:build unix

package codingagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// step is one answer of a scripted model: a tool call, or the final text.
type step struct {
	Tool  string
	Input map[string]any
	Text  string
}

var skillDirectory = regexp.MustCompile(`Base directory for this skill: ([^\\ ]+)`)

// modelServer answers both providers' streaming APIs with a script, one step for
// each tool result it has been shown.
type modelServer struct {
	*httptest.Server
	mu    sync.Mutex
	steps []step
	// turns answer the calls in order, whatever they show.
	turns  []step
	status int
	calls  []*http.Request
	bodies []string
}

func newModelServer(t *testing.T, steps ...step) *modelServer {
	t.Helper()
	server := &modelServer{steps: steps}
	server.Server = httptest.NewServer(http.HandlerFunc(server.serve))
	t.Cleanup(server.Close)
	return server
}

func (server *modelServer) seen() (calls []*http.Request, bodies []string) {
	server.mu.Lock()
	defer server.mu.Unlock()
	return append([]*http.Request{}, server.calls...), append([]string{}, server.bodies...)
}

func (server *modelServer) serve(writer http.ResponseWriter, request *http.Request) {
	var raw json.RawMessage
	_ = json.NewDecoder(request.Body).Decode(&raw)
	server.mu.Lock()
	server.calls = append(server.calls, request)
	server.bodies = append(server.bodies, string(raw))
	steps, status := server.steps, server.status
	if count := len(server.turns); count > 0 {
		steps = []step{server.turns[min(len(server.calls), count)-1]}
	}
	server.mu.Unlock()
	if status != 0 {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		_, _ = fmt.Fprint(writer, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
		return
	}
	var body struct {
		Model    string            `json:"model"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &body)
	results := 0
	for _, message := range body.Messages {
		results += strings.Count(string(message), `"type":"tool_result"`) + strings.Count(string(message), `"role":"tool"`)
	}
	next := step{Text: "ok"}
	if len(steps) > 0 {
		next = steps[min(results, len(steps)-1)]
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	emit := func(event string, data any) {
		encoded, _ := json.Marshal(data)
		if event != "" {
			_, _ = fmt.Fprintf(writer, "event: %s\n", event)
		}
		_, _ = fmt.Fprintf(writer, "data: %s\n\n", encoded)
	}
	input, _ := json.Marshal(next.Input)
	// A model knows where a skill is from what loading it answered.
	if found := skillDirectory.FindSubmatch(raw); found != nil {
		input = bytes.ReplaceAll(input, []byte("{skill}"), found[1])
	}
	type object = map[string]any
	if strings.HasSuffix(request.URL.Path, "/messages") {
		emit("message_start", object{"type": "message_start", "message": object{"id": "msg_1", "type": "message", "role": "assistant", "model": body.Model, "content": []any{},
			"usage": object{"input_tokens": 1200, "output_tokens": 1, "cache_read_input_tokens": 300, "cache_creation_input_tokens": 0}}})
		stop := "end_turn"
		if next.Tool != "" {
			stop = "tool_use"
			emit("content_block_start", object{"type": "content_block_start", "index": 0, "content_block": object{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", results), "name": next.Tool, "input": object{}}})
			emit("content_block_delta", object{"type": "content_block_delta", "index": 0, "delta": object{"type": "input_json_delta", "partial_json": string(input)}})
		} else {
			emit("content_block_start", object{"type": "content_block_start", "index": 0, "content_block": object{"type": "text", "text": ""}})
			emit("content_block_delta", object{"type": "content_block_delta", "index": 0, "delta": object{"type": "text_delta", "text": next.Text}})
		}
		emit("content_block_stop", object{"type": "content_block_stop", "index": 0})
		emit("message_delta", object{"type": "message_delta", "delta": object{"stop_reason": stop}, "usage": object{"output_tokens": 50}})
		emit("message_stop", object{"type": "message_stop"})
		return
	}
	chunk := func(delta object, finish any, usage any) {
		emit("", object{"id": "c1", "object": "chat.completion.chunk", "created": 1, "model": body.Model, "usage": usage,
			"choices": []any{object{"index": 0, "delta": delta, "finish_reason": finish}}})
	}
	usage := object{"prompt_tokens": 1200, "completion_tokens": 50, "total_tokens": 1250}
	if next.Tool != "" {
		chunk(object{"role": "assistant", "tool_calls": []any{object{"index": 0, "id": fmt.Sprintf("call_%d", results), "type": "function",
			"function": object{"name": next.Tool, "arguments": string(input)}}}}, nil, nil)
		chunk(object{}, "tool_calls", usage)
	} else {
		chunk(object{"role": "assistant", "content": next.Text}, nil, nil)
		chunk(object{}, "stop", usage)
	}
	_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
}

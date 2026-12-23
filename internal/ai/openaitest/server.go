// Package openaitest is a server that speaks the OpenAI chat-completions API
// for tests: scripted answers, one tool call or several in a turn, streaming,
// refusals and rate limits, with no key and no network.
//
// It is as strict as the provider where a client can get the protocol wrong. A
// conversation the real API answers with status 400 (a tool call with no
// result, a tool_choice with no tools, an array schema with no items) is
// answered with 400 here, and reported to the test, so an agent that passes
// against this server sends requests the provider accepts. What it cannot show
// is how well a real model uses what it is offered.
package openaitest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Request is one chat-completions request as the server received it.
type Request struct {
	Model          string          `json:"model"`
	Messages       []Message       `json:"messages"`
	Tools          []Tool          `json:"tools"`
	ToolChoice     json.RawMessage `json:"tool_choice"`
	Stream         bool            `json:"stream"`
	StreamOptions  *StreamOptions  `json:"stream_options"`
	ResponseFormat map[string]any  `json:"response_format"`
	MaxTokens      int             `json:"max_tokens"`
	Temperature    *float64        `json:"temperature"`
	Header         http.Header     `json:"-"`
	Path           string          `json:"-"`
	Raw            json.RawMessage `json:"-"`
	At             time.Time       `json:"-"`
}

// StreamOptions is the request's stream_options.
type StreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// Message is one turn of a request. Content is the raw value: a string, a list
// of parts or null.
type Message struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	Name       string          `json:"name"`
	ToolCallID string          `json:"tool_call_id"`
	ToolCalls  []WireToolCall  `json:"tool_calls"`
}

// Text is the turn's text: its string, or its text parts joined.
func (message Message) Text() string {
	var text string
	if json.Unmarshal(message.Content, &text) == nil {
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(message.Content, &parts)
	var joined strings.Builder
	for _, part := range parts {
		joined.WriteString(part.Text)
	}
	return joined.String()
}

// WireToolCall is a tool call as the protocol writes it.
type WireToolCall struct {
	Index    *int             `json:"index,omitempty"`
	ID       string           `json:"id,omitempty"`
	Type     string           `json:"type,omitempty"`
	Function WireToolFunction `json:"function"`
}

// WireToolFunction is the function a tool call names.
type WireToolFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments"`
}

// Tool is one tool definition of a request.
type Tool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

// ToolNames are the names of the tools a request offers, in order.
func (request Request) ToolNames() []string {
	names := make([]string, 0, len(request.Tools))
	for _, tool := range request.Tools {
		names = append(names, tool.Function.Name)
	}
	return names
}

// Choice is the request's tool_choice when it is a word, else its JSON.
func (request Request) Choice() string {
	var word string
	if json.Unmarshal(request.ToolChoice, &word) == nil {
		return word
	}
	return string(request.ToolChoice)
}

// Last is the newest turn of the request.
func (request Request) Last() Message {
	if len(request.Messages) == 0 {
		return Message{}
	}
	return request.Messages[len(request.Messages)-1]
}

// Results are the tool results after the newest assistant turn, in order.
func (request Request) Results() []string {
	var results []string
	for index := len(request.Messages) - 1; index >= 0 && request.Messages[index].Role == "tool"; index-- {
		results = append([]string{request.Messages[index].Text()}, results...)
	}
	return results
}

// Call is one tool call an answer makes. An empty ID is numbered by the server.
type Call struct {
	ID        string
	Name      string
	Arguments string
}

// Reply is one scripted answer.
type Reply struct {
	// Text and Calls are the assistant turn.
	Text  string
	Calls []Call
	// PromptTokens and CompletionTokens are the usage reported. Zero counts
	// four bytes to a token; NoUsage reports none, as some servers do.
	PromptTokens, CompletionTokens int
	NoUsage                        bool
	FinishReason                   string
	// Status answers with an error instead, with Error as its message and
	// RetryAfter as its Retry-After header.
	Status     int
	Error      string
	RetryAfter string
	// CutStream closes a streamed answer after half of it.
	CutStream bool
	// Delay is waited before the answer.
	Delay time.Duration
}

// Text answers with text.
func Text(text string) Reply { return Reply{Text: text} }

// Calls answers with one tool call, or with several in one turn.
func Calls(calls ...Call) Reply { return Reply{Calls: calls} }

// Fail answers with an error status.
func Fail(status int, message string) Reply { return Reply{Status: status, Error: message} }

// Server is the running server.
type Server struct {
	*httptest.Server

	mu       sync.Mutex
	replies  []Reply
	answer   func(Request) Reply
	requests []Request
	refused  []string
	calls    int
}

// TestingT is the part of *testing.T the server uses.
type TestingT interface {
	Helper()
	Cleanup(func())
	Errorf(format string, args ...any)
}

// New starts a server that gives the replies in order. A request past the last
// one is answered with status 500 and fails the test, and so is a request the
// real API would refuse.
func New(t TestingT, replies ...Reply) *Server {
	t.Helper()
	server := &Server{replies: replies}
	server.start(t)
	return server
}

// NewFunc starts a server that decides each answer from the request.
func NewFunc(t TestingT, answer func(Request) Reply) *Server {
	t.Helper()
	server := &Server{answer: answer}
	server.start(t)
	return server
}

func (server *Server) start(t TestingT) {
	server.Server = httptest.NewServer(server)
	t.Cleanup(func() {
		server.Close()
		server.mu.Lock()
		defer server.mu.Unlock()
		for _, refusal := range server.refused {
			t.Errorf("openaitest: %s", refusal)
		}
	})
}

// BaseURL is what a client calls the API's base URL.
func (server *Server) BaseURL() string { return server.URL + "/v1" }

// Requests are the requests received so far.
func (server *Server) Requests() []Request {
	server.mu.Lock()
	defer server.mu.Unlock()
	return append([]Request(nil), server.requests...)
}

// Refused are the protocol errors found so far, and forgets them: a test that
// expects one reads it here.
func (server *Server) Refused() []string {
	server.mu.Lock()
	defer server.mu.Unlock()
	refused := server.refused
	server.refused = nil
	return refused
}

func (server *Server) refuse(reason string) {
	server.mu.Lock()
	defer server.mu.Unlock()
	server.refused = append(server.refused, reason)
}

func (server *Server) ServeHTTP(writer http.ResponseWriter, incoming *http.Request) {
	if incoming.Method != http.MethodPost || !strings.HasSuffix(incoming.URL.Path, "/chat/completions") {
		server.refuse(fmt.Sprintf("unexpected request %s %s", incoming.Method, incoming.URL.Path))
		writeError(writer, http.StatusNotFound, "unknown path "+incoming.URL.Path)
		return
	}
	var raw json.RawMessage
	var request Request
	if err := json.NewDecoder(incoming.Body).Decode(&raw); err != nil {
		server.refuse("a request body that is not JSON")
		writeError(writer, http.StatusBadRequest, "the body is not JSON")
		return
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		server.refuse("a request the API cannot read: " + err.Error())
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	request.Header, request.Path, request.Raw, request.At = incoming.Header.Clone(), incoming.URL.Path, raw, time.Now()
	if problem := Check(request); problem != "" {
		server.refuse("the API would refuse this request: " + problem)
		writeError(writer, http.StatusBadRequest, problem)
		return
	}

	reply, scripted := server.next(request)
	if !scripted {
		server.refuse(fmt.Sprintf("request %d came after the last scripted reply", len(server.Requests())))
		writeError(writer, http.StatusInternalServerError, "no reply left")
		return
	}
	if reply.Delay > 0 {
		select {
		case <-time.After(reply.Delay):
		case <-incoming.Context().Done():
			return
		}
	}
	if reply.Status >= 400 {
		if reply.RetryAfter != "" {
			writer.Header().Set("Retry-After", reply.RetryAfter)
		}
		writeError(writer, reply.Status, reply.Error)
		return
	}
	if request.Stream {
		server.stream(writer, request, reply)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"id": "chatcmpl-test", "object": "chat.completion", "created": 1, "model": request.Model,
		"choices": []any{map[string]any{"index": 0, "finish_reason": reply.finishReason(), "message": reply.message()}},
		"usage":   reply.usage(request),
	})
}

func (server *Server) next(request Request) (Reply, bool) {
	server.mu.Lock()
	server.requests = append(server.requests, request)
	answer := server.answer
	var reply Reply
	scripted := true
	if answer == nil {
		if scripted = len(server.replies) > 0; scripted {
			reply = server.replies[0]
			server.replies = server.replies[1:]
		}
	}
	server.mu.Unlock()
	if answer != nil {
		reply = answer(request)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	calls := append([]Call(nil), reply.Calls...)
	for index := range calls {
		server.calls++
		if calls[index].ID == "" {
			calls[index].ID = fmt.Sprintf("call_%d", server.calls)
		}
		if calls[index].Arguments == "" {
			calls[index].Arguments = "{}"
		}
	}
	reply.Calls = calls
	return reply, scripted
}

func (reply Reply) finishReason() string {
	switch {
	case reply.FinishReason != "":
		return reply.FinishReason
	case len(reply.Calls) > 0:
		return "tool_calls"
	default:
		return "stop"
	}
}

func (reply Reply) message() map[string]any {
	message := map[string]any{"role": "assistant", "content": nil}
	if reply.Text != "" {
		message["content"] = reply.Text
	}
	if len(reply.Calls) > 0 {
		calls := make([]WireToolCall, 0, len(reply.Calls))
		for _, call := range reply.Calls {
			calls = append(calls, WireToolCall{ID: call.ID, Type: "function", Function: WireToolFunction{Name: call.Name, Arguments: call.Arguments}})
		}
		message["tool_calls"] = calls
	}
	return message
}

func (reply Reply) usage(request Request) any {
	if reply.NoUsage {
		return nil
	}
	prompt, completion := reply.PromptTokens, reply.CompletionTokens
	if prompt == 0 {
		prompt = len(request.Raw)/4 + 1
	}
	if completion == 0 {
		completion = len(reply.Text)/4 + 1
		for _, call := range reply.Calls {
			completion += (len(call.Name) + len(call.Arguments)) / 4
		}
	}
	return map[string]any{"prompt_tokens": prompt, "completion_tokens": completion, "total_tokens": prompt + completion}
}

// stream sends the answer the way the API does: the role first, text in small
// pieces, each tool call's name and then its arguments in fragments under its
// index, the finish reason, the usage when it was asked for, and [DONE].
func (server *Server) stream(writer http.ResponseWriter, request Request, reply Reply) {
	writer.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := writer.(http.Flusher)
	send := func(choices []any, usage any) {
		frame := map[string]any{"id": "chatcmpl-test", "object": "chat.completion.chunk", "created": 1, "model": request.Model, "choices": choices}
		if usage != nil {
			frame["usage"] = usage
		}
		encoded, _ := json.Marshal(frame)
		_, _ = fmt.Fprintf(writer, "data: %s\n\n", encoded)
		if flusher != nil {
			flusher.Flush()
		}
	}
	delta := func(delta map[string]any, finish any) {
		send([]any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}, nil)
	}
	delta(map[string]any{"role": "assistant", "content": ""}, nil)
	pieces := split(reply.Text, 5)
	for position, piece := range pieces {
		if reply.CutStream && position >= (len(pieces)+1)/2 {
			return
		}
		delta(map[string]any{"content": piece}, nil)
	}
	for position, call := range reply.Calls {
		index := position
		delta(map[string]any{"tool_calls": []WireToolCall{{Index: &index, ID: call.ID, Type: "function", Function: WireToolFunction{Name: call.Name}}}}, nil)
		for _, piece := range split(call.Arguments, 7) {
			delta(map[string]any{"tool_calls": []WireToolCall{{Index: &index, Function: WireToolFunction{Arguments: piece}}}}, nil)
			if reply.CutStream {
				return
			}
		}
	}
	if reply.CutStream {
		return
	}
	delta(map[string]any{}, reply.finishReason())
	if request.StreamOptions != nil && request.StreamOptions.IncludeUsage && !reply.NoUsage {
		send([]any{}, reply.usage(request))
	}
	_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
}

func split(text string, size int) []string {
	runes := []rune(text)
	var pieces []string
	for len(runes) > 0 {
		cut := min(size, len(runes))
		pieces = append(pieces, string(runes[:cut]))
		runes = runes[cut:]
	}
	return pieces
}

func writeError(writer http.ResponseWriter, status int, message string) {
	kind := "invalid_request_error"
	if status == http.StatusTooManyRequests {
		kind = "rate_limit_exceeded"
	} else if status >= 500 {
		kind = "server_error"
	}
	writeJSON(writer, status, map[string]any{"error": map[string]any{"message": message, "type": kind}})
}

func writeJSON(writer http.ResponseWriter, status int, body any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
}

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// Check returns why the real API would refuse a request, or nothing.
func Check(request Request) string {
	if request.Model == "" {
		return "you must provide a model parameter"
	}
	if len(request.Messages) == 0 {
		return "messages is empty"
	}
	defined := map[string]bool{}
	for index, tool := range request.Tools {
		name := tool.Function.Name
		if tool.Type != "function" || !toolName.MatchString(name) {
			return fmt.Sprintf("tools[%d] has no valid function name: %q", index, name)
		}
		if defined[name] {
			return fmt.Sprintf("tools[%d] repeats the name %q", index, name)
		}
		defined[name] = true
		if tool.Function.Parameters != nil {
			if problem := checkSchema(tool.Function.Parameters, name); problem != "" {
				return "invalid schema for function '" + name + "': " + problem
			}
			if tool.Function.Parameters["type"] != "object" {
				return "invalid schema for function '" + name + "': schema must be a JSON Schema of type object"
			}
		}
	}
	if len(request.ToolChoice) > 0 && string(request.ToolChoice) != "null" {
		if len(request.Tools) == 0 {
			return "tool_choice is only allowed when tools are specified"
		}
		switch request.Choice() {
		case "auto", "none", "required":
		default:
			if !strings.HasPrefix(string(request.ToolChoice), "{") {
				return "invalid tool_choice " + string(request.ToolChoice)
			}
		}
	}
	if request.StreamOptions != nil && !request.Stream {
		return "stream_options is only allowed when stream is enabled"
	}
	if request.ResponseFormat["type"] == "json_object" && !strings.Contains(strings.ToLower(string(request.Raw)), "json") {
		return "messages must contain the word json to use response_format json_object"
	}
	return checkMessages(request.Messages)
}

// checkMessages holds the conversation to the rule every provider enforces:
// each tool call is answered by a tool message right after it, and no tool
// message stands without its call.
func checkMessages(messages []Message) string {
	waiting := map[string]bool{}
	for index, message := range messages {
		if message.Role != "tool" && len(waiting) > 0 {
			return fmt.Sprintf("messages[%d]: an assistant message with tool_calls must be followed by tool messages responding to each tool_call_id", index)
		}
		switch message.Role {
		case "system", "developer", "user":
			if len(message.Content) == 0 || string(message.Content) == "null" {
				return fmt.Sprintf("messages[%d]: content is required", index)
			}
		case "assistant":
			if (len(message.Content) == 0 || string(message.Content) == "null") && len(message.ToolCalls) == 0 {
				return fmt.Sprintf("messages[%d]: an assistant message needs content or tool_calls", index)
			}
			for _, call := range message.ToolCalls {
				if call.ID == "" || call.Type != "function" || !toolName.MatchString(call.Function.Name) {
					return fmt.Sprintf("messages[%d]: a tool call is missing its id, type or name", index)
				}
				waiting[call.ID] = true
			}
		case "tool":
			if !waiting[message.ToolCallID] {
				return fmt.Sprintf("messages[%d]: a message with role 'tool' must be a response to a preceding message with 'tool_calls'", index)
			}
			delete(waiting, message.ToolCallID)
			if len(message.Content) == 0 || string(message.Content) == "null" {
				return fmt.Sprintf("messages[%d]: a tool message needs content", index)
			}
		default:
			return fmt.Sprintf("messages[%d]: unknown role %q", index, message.Role)
		}
	}
	if len(waiting) > 0 {
		return "the last tool calls have no tool messages answering them"
	}
	return ""
}

// checkSchema finds what the API refuses in a function's schema: an array that
// does not say what its items are, at any depth.
func checkSchema(schema map[string]any, path string) string {
	if schema["type"] == "array" {
		if _, described := schema["items"]; !described {
			return path + ": array schema missing items"
		}
	}
	if items, ok := schema["items"].(map[string]any); ok {
		if problem := checkSchema(items, path+"[]"); problem != "" {
			return problem
		}
	}
	properties, _ := schema["properties"].(map[string]any)
	for name, value := range properties {
		if nested, ok := value.(map[string]any); ok {
			if problem := checkSchema(nested, path+"."+name); problem != "" {
				return problem
			}
		}
	}
	if required, ok := schema["required"].([]any); ok {
		for _, name := range required {
			if _, described := properties[fmt.Sprint(name)]; !described {
				return fmt.Sprintf("%s: required names %v, which is not a property", path, name)
			}
		}
	}
	return ""
}

package ai_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// sseFrames writes each frame as one SSE data event. "[DONE]" is a frame like
// any other, so a case says exactly where — and whether — it ends.
func sseFrames(frames ...string) string {
	var body strings.Builder
	for _, frame := range frames {
		body.WriteString("data: " + frame + "\n\n")
	}
	return body.String()
}

// TestOpenAICompatibleStreamEnd: a stream is an answer only once the provider
// says it is done — a `data: [DONE]` line or a finish_reason. A stream that
// stops before either, cleanly or not, was cut off and fails the call rather
// than handing half an answer, or half a tool call, to the next node.
func TestOpenAICompatibleStreamEnd(t *testing.T) {
	t.Parallel()

	const (
		hello     = `{"choices":[{"delta":{"content":"Hello, "}}]}`
		ada       = `{"choices":[{"delta":{"content":"Ada."}}]}`
		stop      = `{"choices":[{"delta":{},"finish_reason":"stop"}]}`
		usage     = `{"choices":[],"usage":{"prompt_tokens":4,"completion_tokens":3,"total_tokens":7}}`
		toolStart = `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"delete_rows","arguments":"{\"wh"}}]}}]}`
		toolRest  = `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ere\":\"id=1\"}"}}]}}]}`
	)
	cases := []struct {
		name string
		body string
		// want* describe a complete answer; wantErr a failure instead.
		wantContent string
		wantFinish  string
		wantTokens  int
		wantTool    string
		wantErr     string
	}{
		{
			name:        "finish_reason, usage, then [DONE] as OpenAI sends it",
			body:        sseFrames(hello, ada, stop, usage, "[DONE]"),
			wantContent: "Hello, Ada.", wantFinish: "stop", wantTokens: 7,
		},
		{
			name:        "finish_reason with no [DONE], as some Ollama builds and gateways send it",
			body:        sseFrames(hello, ada, `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"total_tokens":5}}`),
			wantContent: "Hello, Ada.", wantFinish: "stop", wantTokens: 5,
		},
		{
			name:        "[DONE] straight after finish_reason with no usage frame",
			body:        sseFrames(hello, ada, stop, "[DONE]"),
			wantContent: "Hello, Ada.", wantFinish: "stop",
		},
		{
			// The usage frame never came: the answer is whole, only its
			// token count is missing.
			name:        "cut off after finish_reason, before usage and [DONE]",
			body:        sseFrames(hello, ada, stop),
			wantContent: "Hello, Ada.", wantFinish: "stop",
		},
		{
			name:        "[DONE] without any finish_reason is the protocol's own end",
			body:        sseFrames(hello, ada, "[DONE]"),
			wantContent: "Hello, Ada.",
		},
		{
			name:        "keep-alive comments and an event line around the frames are ignored",
			body:        ": keep-alive\n\nevent: message\n" + sseFrames(hello, ada, stop) + ": keep-alive\n\n",
			wantContent: "Hello, Ada.", wantFinish: "stop",
		},
		{
			name:        "an error key with nothing in it is not a failure",
			body:        sseFrames(`{"choices":[{"delta":{"content":"ok"}}],"error":null}`, `{"choices":[{"delta":{},"finish_reason":"stop"}],"error":{}}`, "[DONE]"),
			wantContent: "ok", wantFinish: "stop",
		},
		{
			name:       "a tool call ends with finish_reason tool_calls",
			body:       sseFrames(toolStart, toolRest, `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`),
			wantFinish: "tool_calls", wantTool: `{"where":"id=1"}`,
		},
		{
			// The non-streamed path returns a "length" stop as an answer whose
			// finish reason says it is partial; streamed, it is the same.
			name:        "finish_reason length is a short answer, not an error",
			body:        sseFrames(hello, `{"choices":[{"delta":{"content":"Ad"},"finish_reason":"length"}]}`, "[DONE]"),
			wantContent: "Hello, Ad", wantFinish: "length",
		},
		{
			name:    "cut off mid-content",
			body:    sseFrames(hello, ada),
			wantErr: "model stream ended before the answer was complete",
		},
		{
			name:    "cut off mid tool-call arguments",
			body:    sseFrames(toolStart),
			wantErr: "model stream ended before the answer was complete",
		},
		{
			name:    "cut off with only usage, which says nothing of the answer",
			body:    sseFrames(hello, usage),
			wantErr: "model stream ended before the answer was complete",
		},
		{
			name:    "an empty stream",
			body:    "",
			wantErr: "model stream ended before the answer was complete",
		},
		{
			name:    "a stream of keep-alive comments and nothing else",
			body:    ": keep-alive\n\n: keep-alive\n\n",
			wantErr: "model stream ended before the answer was complete",
		},
		{
			name:    "an error object mid-stream, followed by [DONE]",
			body:    sseFrames(hello, `{"error":{"message":"The server had an error while processing your request.","type":"server_error","param":null,"code":null}}`, "[DONE]"),
			wantErr: "model stream failed: server_error: The server had an error while processing your request.",
		},
		{
			// OpenRouter's shape: the error with a numeric code beside a
			// choice that finishes with "error".
			name:    "an OpenRouter error frame with finish_reason error",
			body:    sseFrames(hello, `{"error":{"code":502,"message":"Provider returned error"},"choices":[{"delta":{"content":""},"finish_reason":"error"}]}`, "[DONE]"),
			wantErr: "model stream failed: 502: Provider returned error",
		},
		{
			name:    "finish_reason error with no error frame",
			body:    sseFrames(hello, `{"choices":[{"delta":{},"finish_reason":"error"}]}`, "[DONE]"),
			wantErr: "model stream failed: the provider ended the answer with finish reason error",
		},
		{
			name:    "an error given as a bare string",
			body:    sseFrames(hello, `{"error":"upstream timed out"}`),
			wantErr: "model stream failed: upstream timed out",
		},
		{
			name:    "vLLM's error response sent as the frame itself",
			body:    sseFrames(hello, `{"object":"error","message":"maximum context length exceeded","type":"BadRequestError","code":400}`),
			wantErr: "model stream failed: BadRequestError: maximum context length exceeded",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()

			var chunks []string
			response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").Stream(context.Background(),
				ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}},
				func(delta string) { chunks = append(chunks, delta) })

			if test.wantErr != "" {
				if err == nil || err.Error() != test.wantErr {
					t.Fatalf("Stream() = %#v, %v; want error %q", response, err, test.wantErr)
				}
				// The failure carries nothing that could pass for an answer.
				if response.Message.Content != "" || len(response.Message.ToolCalls) != 0 || response.FinishReason != "" {
					t.Fatalf("Stream() failed but returned %#v, want an empty response", response)
				}
				return
			}
			if err != nil {
				t.Fatalf("Stream() error = %v, want the answer", err)
			}
			if response.Message.Content != test.wantContent || strings.Join(chunks, "") != test.wantContent {
				t.Errorf("content = %q (chunks %q), want %q", response.Message.Content, chunks, test.wantContent)
			}
			if response.FinishReason != test.wantFinish {
				t.Errorf("finish reason = %q, want %q", response.FinishReason, test.wantFinish)
			}
			if response.Usage.TotalTokens != test.wantTokens {
				t.Errorf("total tokens = %d, want %d", response.Usage.TotalTokens, test.wantTokens)
			}
			switch {
			case test.wantTool == "" && len(response.Message.ToolCalls) != 0:
				t.Errorf("tool calls = %#v, want none", response.Message.ToolCalls)
			case test.wantTool != "" && (len(response.Message.ToolCalls) != 1 || string(response.Message.ToolCalls[0].Arguments) != test.wantTool):
				t.Errorf("tool calls = %#v, want one with arguments %s", response.Message.ToolCalls, test.wantTool)
			}
		})
	}
}

// A connection that breaks mid-body is a transport failure, reported as one
// rather than as a clean cut-off — even after finish_reason, since the stream
// was still being sent.
func TestOpenAICompatibleStreamBrokenMidBodyIsAReadError(t *testing.T) {
	t.Parallel()

	for name, frames := range map[string]string{
		"mid-content":         sseFrames(`{"choices":[{"delta":{"content":"Hel"}}]}`),
		"after finish_reason": sseFrames(`{"choices":[{"delta":{"content":"Hi"},"finish_reason":"stop"}]}`),
		"before any frame":    "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				// A chunked body that the server abandons without its final
				// chunk: the client reads an unexpected EOF.
				connection, buffered, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Errorf("hijack: %v", err)
					return
				}
				defer connection.Close()
				writeChunkedPrefix(buffered, frames)
			}))
			defer server.Close()

			response, err := ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test").Stream(context.Background(),
				ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}, nil)
			if err == nil || !strings.HasPrefix(err.Error(), "read model stream: ") || errors.Is(err, context.Canceled) {
				t.Fatalf("Stream() = %#v, %v; want the broken read reported", response, err)
			}
		})
	}
}

func writeChunkedPrefix(buffered *bufio.ReadWriter, body string) {
	_, _ = buffered.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n")
	if body != "" {
		_, _ = buffered.WriteString(strconv.FormatInt(int64(len(body)), 16) + "\r\n" + body + "\r\n")
	}
	_ = buffered.Flush()
}

// A run cancelled mid-stream, or past its caller's deadline, ends the read
// itself. That is the caller's cancellation, which the engine recognises by
// context.Canceled, not a provider that cut the answer off.
func TestAStreamEndedByItsCallerReportsTheCancellation(t *testing.T) {
	t.Parallel()

	partial := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sseFrames(`{"choices":[{"delta":{"content":"Hel"}}]}`)))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}
	anthropicPartial := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(anthropicSSE(
			`{"type":"message_start","message":{"usage":{"input_tokens":3,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
		)))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}
	models := map[string]struct {
		handler http.HandlerFunc
		build   func(*httptest.Server) ai.ChatModel
	}{
		"openai": {partial, func(server *httptest.Server) ai.ChatModel {
			return ai.NewOpenAICompatible(server.Client(), server.URL, "sk-test")
		}},
		"anthropic": {anthropicPartial, func(server *httptest.Server) ai.ChatModel {
			return ai.NewAnthropic(server.Client(), server.URL, "k", ai.AnthropicOptions{})
		}},
	}
	for name, model := range models {
		t.Run(name+"/cancelled", func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(model.handler)
			defer server.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			start := time.Now()
			// Cancelled once the first words have arrived, as a user stopping
			// the execution mid-answer does.
			_, err := model.build(server).Stream(ctx,
				ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}},
				func(string) { cancel() })
			if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "ended before") {
				t.Fatalf("Stream() error = %v, want the cancellation", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("a cancelled stream took %s to end", elapsed)
			}
		})
		t.Run(name+"/deadline", func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(model.handler)
			defer server.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			_, err := model.build(server).Stream(ctx,
				ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}}, nil)
			if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "ended before") {
				t.Fatalf("Stream() error = %v, want the caller's deadline", err)
			}
		})
	}
}

// Not every transport turns a cancelled read into an error: a body that just
// stops — io.EOF once the request's context is done — must still read as the
// caller's cancellation, not as a provider that cut the answer off.
func TestAStreamThatEndsCleanlyOnCancellationReportsTheCancellation(t *testing.T) {
	t.Parallel()

	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body:    &eofOnDone{ctx: request.Context(), first: sseFrames(`{"choices":[{"delta":{"content":"Hel"}}]}`)},
			Request: request,
		}, nil
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := ai.NewOpenAICompatible(client, "http://model.test/v1", "sk-test").Stream(ctx,
		ai.ModelRequest{Model: "m", Messages: []ai.Message{{Role: ai.RoleUser, Content: "x"}}},
		func(string) { cancel() })
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "ended before") {
		t.Fatalf("Stream() error = %v, want the cancellation", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (function roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

// eofOnDone serves its first frame, then blocks until the context ends and
// reports a clean end of body.
type eofOnDone struct {
	ctx   context.Context
	first string
}

func (body *eofOnDone) Read(buffer []byte) (int, error) {
	if body.first != "" {
		n := copy(buffer, body.first)
		body.first = body.first[n:]
		return n, nil
	}
	<-body.ctx.Done()
	return 0, io.EOF
}

func (body *eofOnDone) Close() error { return nil }

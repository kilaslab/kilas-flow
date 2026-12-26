package webhook_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/paced"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// patient is a harness whose callers wait long enough for a busy machine.
func (h harness) patient(t *testing.T) harness {
	t.Helper()
	h.handler = webhook.NewHandler(h.workflows, h.runner, h.credentials, h.broker, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second}).
		WithTriggers(mcpTriggers(t)).WithEndpointAnswers(repository.NewEndpointAnswerStore(h.db.DB), 0)
	return h
}

// largeEndpoints activates an endpoint for every way to answer a caller, with an
// answer of so many bytes, and returns their paths.
func (s keyedServer) largeEndpoints(t *testing.T, size int) []string {
	t.Helper()
	text := map[string]any{"mode": "expression", "value": fmt.Sprintf(`{{ "x".repeat(%d) }}`, size)}
	large := workflow.Node{ID: "large", Name: "Large", Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": map[string]any{"text": text}}}
	for path, mode := range map[string]string{"/last": nodes.ResponseModeLastNode, "/stream": nodes.ResponseModeStreaming} {
		s.activate(t, endpointDocument(path, keyedEndpoint(path, map[string]any{"responseMode": mode}), s.step.node("make"), large))
	}
	s.activate(t, endpointDocument("/node", keyedEndpoint("/node", nil), s.step.node("make"), respondNode(text["value"].(string), 200)))
	return []string{"/v1/last", "/v1/stream", "/v1/node"}
}

// call sends a request on a connection of its own, whose buffers are small, and
// reads nothing yet.
func (h harness) call(t *testing.T, server *httptest.Server, request *http.Request) net.Conn {
	t.Helper()
	connection, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	_ = connection.(*net.TCPConn).SetReadBuffer(64 << 10)
	if err := request.Write(connection); err != nil {
		t.Fatal(err)
	}
	return connection
}

// nobodyTakes fails unless the answers to callers who have begun to read, and read
// no more, are counted while they are sent, and let go after a while. Each answer
// has at least size bytes.
func (h harness) nobodyTakes(t *testing.T, calls map[string]net.Conn, size int) {
	t.Helper()
	room := func(bytes int64) (time.Duration, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		began := time.Now()
		done, err := h.runtime.ReadMemory(ctx, bytes)
		if err == nil {
			done()
		}
		return time.Since(began), err
	}
	for name, call := range calls {
		_ = call.SetReadDeadline(time.Now().Add(20 * time.Second))
		begun := make([]byte, 5000)
		if read, err := io.ReadFull(call, begun); err != nil {
			t.Fatalf("%s: %v after %s", name, err, begun[:read])
		}
	}
	if waited, err := room(testReadMemory - int64(len(calls)*size/2)); err != nil || waited < 200*time.Millisecond {
		t.Errorf("answers that nobody has taken are not counted: others get %v after %s", err, waited)
	}
	if waited, err := room(testReadMemory * 9 / 10); err != nil || waited > 15*time.Second {
		t.Errorf("callers who take nothing keep the memory: others get %v after %s", err, waited)
	}
	for name, call := range calls {
		_ = call.SetReadDeadline(time.Now().Add(20 * time.Second))
		rest, err := io.Copy(io.Discard, call)
		if err != nil || rest >= int64(size) {
			t.Errorf("%s: the answer was not cut short: %d bytes, then %v", name, rest, err)
		}
	}
}

// The answer to a caller who takes nothing counts, however it is made, and is
// all that is held of the run. After a while it is let go.
func TestAnAnswerThatNobodyTakesIsLetGo(t *testing.T) {
	defer func(within time.Duration) { paced.HeldWithin = within }(paced.HeldWithin)
	paced.HeldWithin = 3 * time.Second
	const size = 5_000_000
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h.patient(t))
		server := httptest.NewServer(s.router)
		defer server.Close()
		paths, keys := s.largeEndpoints(t, size), []string{"", "with-a-key"}
		calls := map[string]net.Conn{}
		for _, path := range paths {
			for _, key := range keys {
				calls[path+" "+key] = s.call(t, server, s.request(http.MethodPost, path, key, `{}`))
			}
		}
		h.nobodyTakes(t, calls, size)
	})
}

// The same holds for a chat, whether it streams or not, and for the tools of
// an MCP server.
func TestAChatOrToolsAnswerThatNobodyTakesIsLetGo(t *testing.T) {
	defer func(within time.Duration) { paced.HeldWithin = within }(paced.HeldWithin)
	paced.HeldWithin = 3 * time.Second
	const size = 5_000_000
	site := newChatSite(t, nil, webhook.Limits{ResponseTimeout: 30 * time.Second})
	server := httptest.NewServer(site.boundary)
	defer server.Close()
	defer site.working(t)()
	reply := replyNode("reply", "")
	reply.Parameters["assignments"] = map[string]any{"output": map[string]any{"mode": "expression", "value": fmt.Sprintf(`{{ "x".repeat(%d) }}`, size)}}
	calls := map[string]net.Conn{}
	for _, mode := range []string{nodes.ResponseModeLastNode, nodes.ResponseModeStreaming} {
		url := site.url(t, site.activate(t, chatDocument(mode, publicChat(map[string]any{"responseMode": mode}, nil), reply)))
		calls[mode] = site.call(t, server, chatPost(url, helloMessage))
	}
	tool := mcpDocument(map[string]any{"path": "tools"})
	tool.Nodes[1].Parameters["toolDescription"] = strings.Repeat("x", size)
	request := chatPost(site.url(t, site.activate(t, tool)), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	request.Header.Set("Accept", "application/json, text/event-stream")
	calls["the tools"] = site.call(t, server, request)
	site.nobodyTakes(t, calls, size)
}

// A caller who is slow gets all of its answer when nobody needs the memory, also
// when a piece takes longer than the last ones did.
func TestASlowCallerGetsAllOfItsAnswer(t *testing.T) {
	within := paced.HeldWithin
	t.Cleanup(func() { paced.HeldWithin = within })
	paced.HeldWithin = 3 * time.Second
	const size = 8_000_000
	s := newKeyedServer(t, newHarness(t).patient(t))
	server := httptest.NewServer(s.router)
	t.Cleanup(server.Close)
	for _, path := range s.largeEndpoints(t, size) {
		for _, key := range []string{"", "with-a-key"} {
			t.Run(path+" "+key, func(t *testing.T) {
				t.Parallel()
				call := s.call(t, server, s.request(http.MethodPost, path, key, `{}`))
				response, err := http.ReadResponse(bufio.NewReader(call), nil)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				var body strings.Builder
				for {
					if _, err = io.CopyN(&body, response.Body, 400_000); err != nil {
						break
					}
					time.Sleep(200 * time.Millisecond)
				}
				if err != io.EOF || strings.Count(body.String(), "x") < size {
					t.Errorf("a slow caller got %d of %d bytes: %v", body.Len(), size, err)
				}
			})
		}
	}
}

// An answer that has to be read back from the database is read alone, so it finds
// room where the whole run, with what the steps before it put out, would not.
func TestAnAnswerIsReadBackWithoutTheStepsBeforeIt(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h.patient(t))
		step := func(id string, size int) workflow.Node {
			return workflow.Node{ID: id, Name: id, Type: "kilasflow.set", TypeVersion: workflow.V(1), Parameters: map[string]any{
				"include":     "none",
				"assignments": map[string]any{id: map[string]any{"mode": "expression", "value": fmt.Sprintf(`{{ "%s".repeat(%d) }}`, id, size)}},
			}}
		}
		s.activate(t, endpointDocument("Steps", keyedEndpoint("/steps", map[string]any{"responseMode": nodes.ResponseModeLastNode}),
			s.step.node("make"), step("a", 3_000_000), step("b", 3_000_000), step("c", 2_000_000)))
		first := s.post("/v1/steps", "once", `{}`)
		if first.Code != http.StatusOK || strings.Count(first.Body.String(), "c") < 2_000_000 {
			t.Fatalf("the answer = %d with %d bytes: %.200s", first.Code, first.Body.Len(), first.Body)
		}
		settled()
		done, err := h.runtime.ReadMemory(t.Context(), testReadMemory-20_000_000)
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		repeats(t, "a repeat", first, s.post("/v1/steps", "once", `{}`))
		if calls := s.step.calls.Load(); calls != 1 {
			t.Errorf("one request ran %d times", calls)
		}
	})
}

// withoutRoom is an engine that has no memory left to read an answer with.
type withoutRoom struct {
	*recordingRunner
	full atomic.Bool
}

func (runner *withoutRoom) RoomToAnswer(ctx context.Context, bytes int64, first bool) (context.Context, *runmemory.Account, error) {
	if runner.full.Load() {
		return ctx, nil, engine.ErrRunReadBusy
	}
	return runner.recordingRunner.RoomToAnswer(ctx, bytes, first)
}

// A caller whose run succeeded, and whose answer finds no room, is told so and
// not to send its request again. The answer is there for a repeat with its key.
func TestAnAnswerWithoutRoomIsThereForARepeat(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		runner := &withoutRoom{recordingRunner: h.runner}
		runner.full.Store(true)
		h.handler = webhook.NewHandler(h.workflows, runner, h.credentials, h.broker, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second}).
			WithTriggers(mcpTriggers(t)).WithEndpointAnswers(repository.NewEndpointAnswerStore(h.db.DB), 0)
		large := workflow.Node{ID: "large", Name: "Large", Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"assignments": map[string]any{"text": map[string]any{"mode": "expression", "value": `{{ "x".repeat(2000000) }}`}}}}
		h.activate(t, endpointDocument("Last", keyedEndpoint("/last", map[string]any{"responseMode": nodes.ResponseModeLastNode}), large))
		h.activate(t, endpointDocument("Stream", keyedEndpoint("/stream", map[string]any{"responseMode": nodes.ResponseModeStreaming}), large))
		router, base := h.endpointServer(t)
		s := keyedServer{harness: h, router: router, base: base}

		first := h.serveWhileDraining(router, s.request(http.MethodPost, "/v1/last", "once", `{}`))
		if first.Code != http.StatusInsufficientStorage || first.Header().Get("Retry-After") != "" {
			t.Errorf("the first caller is answered %d %v %.300s", first.Code, first.Header(), first.Body)
		}
		runs := runner.executions(t, h)
		if len(runs) != 1 || !strings.Contains(first.Body.String(), "The workflow succeeded") || !strings.Contains(first.Body.String(), runs[0]) {
			t.Errorf("the first caller of %v is told %.300s", runs, first.Body)
		}
		streamed := h.serveWhileDraining(router, s.request(http.MethodPost, "/v1/stream", "", `{}`))
		if body := streamed.Body.String(); !strings.Contains(body, "event: error") || !strings.Contains(body, "The workflow succeeded") {
			t.Errorf("a stream ends with %.300s", body)
		}

		runner.full.Store(false)
		again := s.post("/v1/last", "once", `{}`)
		if again.Code != http.StatusOK || strings.Count(again.Body.String(), "x") < 2_000_000 {
			t.Errorf("a repeat = %d with %d bytes: %.200s", again.Code, again.Body.Len(), again.Body)
		}
		if runs := runner.executions(t, h); len(runs) != 2 {
			t.Errorf("two requests and a repeat ran as %v", runs)
		}
	})
}

// executions are the IDs of all runs there are.
func (runner *withoutRoom) executions(t *testing.T, h harness) []string {
	t.Helper()
	page, err := repository.NewExecutionStore(h.db.DB).List(t.Context(), h.tenant, repository.ExecutionFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, record := range page.Records {
		ids = append(ids, record.ID)
	}
	return ids
}

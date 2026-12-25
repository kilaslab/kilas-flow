package webhook_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

const megabyte = 1 << 20

// roomy is a harness that takes bodies of a megabyte.
func (h harness) roomy(t *testing.T) harness {
	t.Helper()
	h.handler = webhook.NewHandler(h.workflows, h.runner, h.credentials, h.broker, webhook.Limits{MaxBodyBytes: megabyte, ResponseTimeout: 30 * time.Second}).
		WithTriggers(mcpTriggers(t)).WithEndpointAnswers(repository.NewEndpointAnswerStore(h.db.DB), 0)
	return h
}

// impatient has bodies wait for their turn for a moment only.
func impatient(t *testing.T, wait time.Duration) {
	t.Helper()
	before := runmemory.BodyWait
	runmemory.BodyWait = wait
	t.Cleanup(func() { runmemory.BodyWait = before })
}

// busy takes all the turns there are to read a body, or for one to arrive, until
// free is called.
func (h harness) busy(t *testing.T, arriving bool) (free func()) {
	t.Helper()
	body := h.runtime.RequestBody("others", nil)
	take := body.Read
	if arriving {
		take = body.Arrive
	}
	if err := take(t.Context(), testReadMemory); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(body.Close)
	return body.Close
}

// manyObjects is a JSON object with a list of so many small ones.
func manyObjects(count int) string {
	return `{"rows":[` + strings.TrimSuffix(strings.Repeat(`{"a":1},`, count), ",") + `]}`
}

// Whatever a request is for, a large body waits for its turn, and is turned away
// without one: nothing was run, and its sender may come back.
func TestALargeBodyWithoutATurnIsTurnedAway(t *testing.T) {
	impatient(t, 50*time.Millisecond)
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h.roomy(t))
		answer := respondNode(`{{ JSON.stringify({ rows: ($json.body.rows ?? []).length }) }}`, 200)
		s.activate(t, endpointDocument("Open", keyedEndpoint("/open", nil), s.step.node("step"), answer))
		s.activate(t, endpointDocument("Fast", withExecution(keyedEndpoint("/fast", nil), "fast"), s.step.node("step"), answer))
		signed := s.signedOrders(t)
		hook := s.url(t, s.activate(t, webhookDocument("Hook", map[string]any{"path": "hook", "httpMethod": http.MethodPost})))
		form := s.url(t, s.activate(t, formDocument(map[string]any{"path": "form", "formTitle": "Form", "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "name", "fieldType": "text"}}}})))
		tools := s.url(t, s.activate(t, mcpDocument(map[string]any{"path": "tools"})))

		post := func(target, contentType, body string) *httptest.ResponseRecorder {
			request := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
			request.Header.Set("Content-Type", contentType)
			return serve(s.handler, request)
		}
		rows, text := manyObjects(2000), strings.Repeat("x", 200_000)
		sends := map[string]func(body string) *httptest.ResponseRecorder{
			"an endpoint":       func(body string) *httptest.ResponseRecorder { return s.post("/v1/open", "", body) },
			"a fast endpoint":   func(body string) *httptest.ResponseRecorder { return s.post("/v1/fast", "", body) },
			"one with a key":    func(body string) *httptest.ResponseRecorder { return s.post("/v1/open", newKey(), body) },
			"a signed endpoint": func(body string) *httptest.ResponseRecorder { return signed(time.Now().Unix(), "", body) },
			"a webhook":         func(body string) *httptest.ResponseRecorder { return post(hook, "application/json", body) },
			"a text for one":    func(string) *httptest.ResponseRecorder { return post(hook, "text/plain", text) },
			"a form": func(string) *httptest.ResponseRecorder {
				return post(form, "application/x-www-form-urlencoded", "name="+text)
			},
			"a form with a file": func(string) *httptest.ResponseRecorder {
				return post(form, "multipart/form-data; boundary=b", "--b\r\nContent-Disposition: form-data; name=\"name\"\r\n\r\n"+text+"\r\n--b--\r\n")
			},
			"a tool": func(body string) *httptest.ResponseRecorder {
				return post(tools, "application/json", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"calculator","arguments":`+body+`}}`)
			},
		}
		for _, arriving := range []bool{false, true} {
			queued, ran, free := s.queuedCount(), s.step.calls.Load(), s.busy(t, arriving)
			for name, send := range sends {
				if arriving && !strings.Contains(name, "text") && !strings.Contains(name, "form") {
					continue // 16 KB: not large while it arrives.
				}
				answer := send(rows)
				if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" {
					t.Errorf("%s, arriving %v: without a turn it got %d %.200s", name, arriving, answer.Code, answer.Body)
				}
			}
			// Nobody else notices.
			if answer := s.post("/v1/open", "", `{"rows":[1,2,3]}`); answer.Code != http.StatusOK || answer.Body.String() != `{"rows":3}` {
				t.Errorf("a small body beside them got %d %s", answer.Code, answer.Body)
			}
			if queued, ran := s.queuedCount()-queued, s.step.calls.Load()-ran; queued != 0 || ran != 1 {
				t.Errorf("requests that were turned away have %d runs in the queue, and %d ran", queued, ran-1)
			}
			free()
			for _, name := range slices.Sorted(maps.Keys(sends)) {
				if answer := sends[name](rows); answer.Code >= 300 {
					t.Errorf("%s: with a turn it got %d %.200s", name, answer.Code, answer.Body)
				}
			}
		}
		if answer := s.post("/v1/open", "", rows); answer.Body.String() != `{"rows":2000}` {
			t.Errorf("the run got other rows: %s", answer.Body)
		}
	})
}

// newKey is a key no other request has.
func newKey() string {
	return "key-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// Many large bodies at once are read in turns, and their runs start in turns, in
// this process or from the queue. All that is let in is answered, and the memory
// that was taken is given back.
func TestManyLargeBodiesAtOnce(t *testing.T) {
	impatient(t, time.Minute)
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h.roomy(t))
		s.activate(t, endpointDocument("Open", keyedEndpoint("/open", nil), s.step.node("step"),
			respondNode(`{{ JSON.stringify({ rows: $json.body.rows.length }) }}`, 200)))
		server := httptest.NewServer(s.router)
		defer server.Close()
		// 9 MB each once they are read, of the 64 that the test's server has.
		const callers, count = 14, 24_000
		rows, want := manyObjects(count), fmt.Sprintf(`{"rows":%d}`, count)
		var all sync.WaitGroup
		for caller := range callers {
			all.Go(func() {
				key := ""
				if caller%4 == 0 {
					key = newKey() + strconv.Itoa(caller)
				}
				request := s.request(http.MethodPost, "/v1/open", key, rows)
				request.RequestURI, request.URL.Scheme, request.URL.Host = "", "http", server.Listener.Addr().String()
				response, err := http.DefaultClient.Do(request)
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = response.Body.Close() }()
				body, _ := io.ReadAll(response.Body)
				if response.StatusCode != http.StatusOK || string(body) != want {
					t.Errorf("caller %d got %d %.200s", caller, response.StatusCode, body)
				}
			})
		}
		all.Wait()
		// All of it is there again.
		left := h.runtime.RequestBody("others", nil)
		defer left.Close()
		if err := left.Read(t.Context(), testReadMemory); err != nil {
			t.Errorf("memory was kept: %v", err)
		}
	})
}

// A sender who takes their time is left alone, until somebody else waits for the
// memory.
func TestASlowBodyMakesRoomForAnother(t *testing.T) {
	impatient(t, 20*time.Second)
	defer func(slow time.Duration) { runmemory.SlowBody = slow }(runmemory.SlowBody)
	runmemory.SlowBody = 500 * time.Millisecond
	s := newKeyedServer(t, newHarness(t).roomy(t))
	s.activate(t, endpointDocument("Open", keyedEndpoint("/open", nil), respondNode(`{{ $json.body.text.length }}`, 200)))
	server := httptest.NewServer(s.router)
	defer server.Close()
	body := `{"text":"` + strings.Repeat("x", 900_000) + `"}`
	begin := func() net.Conn {
		connection, err := net.Dial("tcp", server.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connection.Close() })
		target, _ := url.Parse(s.base + "/v1/open")
		_, _ = fmt.Fprintf(connection, "POST %s HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", target.Path, len(body), body[:100_000])
		return connection
	}
	answer := func(connection net.Conn) (int, string) {
		_ = connection.SetReadDeadline(time.Now().Add(20 * time.Second))
		response, err := http.ReadResponse(bufio.NewReader(connection), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		text, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(text)
	}
	// Alone it is as slow as it likes.
	alone := begin()
	time.Sleep(time.Second)
	_, _ = io.WriteString(alone, body[100_000:])
	if code, text := answer(alone); code != http.StatusOK || text != "900000" {
		t.Errorf("a slow sender got %d %s", code, text)
	}
	// Three have all the turns there are to arrive.
	var slow []net.Conn
	for range 3 {
		slow = append(slow, begin())
	}
	time.Sleep(200 * time.Millisecond)
	if got := s.post("/v1/open", "", body); got.Code != http.StatusOK {
		t.Errorf("behind slow senders one got %d %s", got.Code, got.Body)
	}
	dropped := 0
	for _, connection := range slow {
		_, _ = io.WriteString(connection, body[100_000:])
		switch code, text := answer(connection); code {
		case http.StatusRequestTimeout:
			dropped++
		case http.StatusOK:
		default:
			t.Errorf("a slow sender got %d %s", code, text)
		}
	}
	if dropped != 1 {
		t.Errorf("%d slow senders were dropped for one other, want 1", dropped)
	}
}

// The same holds for what goes on with a run that waits: the page of a form and
// the text of a chat.
func TestALargeAnswerToAPageWaitsForItsTurn(t *testing.T) {
	impatient(t, 50*time.Millisecond)
	h := newHarness(t)
	site := newFormSite(t, h)
	page := next(t, site.do(t, http.MethodPost, h.url(t, importForm2878(t, h)), url.Values{"Name": {"Ada"}, "Email": {"a@example.com"}}))
	free := h.busy(t, false)
	answer := url.Values{"Notes": {strings.Repeat("x", 200_000)}}
	if got := site.do(t, http.MethodPost, page, answer); got.Code != http.StatusServiceUnavailable || got.Header().Get("Retry-After") == "" {
		t.Errorf("without a turn a page's answer got %d %.300s", got.Code, got.Body)
	}
	free()
	if got := site.do(t, http.MethodPost, page, answer); got.Code == http.StatusServiceUnavailable {
		t.Errorf("with a turn it got %d %.300s", got.Code, got.Body)
	}

	chat := newChatSite(t, nil, webhook.Limits{MaxBodyBytes: megabyte})
	address := chat.url(t, chat.activate(t, chatDocument("Chat", publicChat(nil, nil), replyNode("reply", "Hi"))))
	message, _ := json.Marshal(map[string]any{"action": "sendMessage", "sessionId": "session-1", "chatInput": strings.Repeat("x", 200_000)})
	free = chat.busy(t, false)
	if got := chat.serve(chatPost(address, string(message))); got.Code != http.StatusServiceUnavailable || got.Header().Get("Retry-After") == "" {
		t.Errorf("without a turn a message got %d %.300s", got.Code, got.Body)
	}
	free()
	if got := chat.serve(chatPost(address, string(message))); got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "chatInput is longer") {
		t.Errorf("with a turn it is read and got %d %.300s", got.Code, got.Body)
	}
}

// Who waits for a run holds nothing of the request.
func TestAQueuedRunIsAnsweredWithoutItsInput(t *testing.T) {
	h := newHarness(t)
	stored := h.activate(t, webhookDocument("Hook", map[string]any{"path": "hook", "httpMethod": http.MethodPost}))
	record, err := h.runtime.QueueWebhook(t.Context(), repository.WebhookBinding{
		TenantID: h.tenant.ID, WorkflowID: stored.ID, WorkflowVersionID: stored.ActiveVersion.ID, NodeID: "trigger",
	}, json.RawMessage(`{"body":{"a":1}}`))
	if err != nil || record.ID == "" || record.Input != nil {
		t.Errorf("queueing answered %s with the input %s, %v", record.ID, record.Input, err)
	}
	again, err := h.runtime.Get(t.Context(), h.tenant, record.ID)
	if err != nil || string(again.Input) != `{"body":{"a":1}}` {
		t.Errorf("stored is %s, %v", again.Input, err)
	}
}

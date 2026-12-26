package webhook_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func expr(source string) map[string]any {
	return map[string]any{"mode": "expression", "value": source}
}

// opensStream is the Respond to Webhook node of a workflow that lets its caller
// listen.
func opensStream(channel any, more map[string]any) workflow.Node {
	parameters := map[string]any{"respondWith": nodes.RespondWithEventStream, "channel": channel}
	for name, value := range more {
		parameters[name] = value
	}
	return workflow.Node{ID: "open", Name: "Open", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1), Parameters: parameters}
}

func sendsEvent(parameters map[string]any) workflow.Node {
	return workflow.Node{ID: "send", Name: "Send", Type: nodes.SendEventNodeType, TypeVersion: workflow.V(1), Parameters: parameters}
}

// live is a server whose endpoints open event streams, behind a real listener
// and the shutdown wrapping api.Server gives it.
type live struct {
	harness
	hub  *eventstream.Hub
	url  string
	stop func()
}

func newLive(t *testing.T) live {
	t.Helper()
	hub := eventstream.NewHub()
	h, _ := fastHarness(t, newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.EventStreams = hub }),
		engine.FastOptions{Concurrency: 8}, engine.InlineOptions{Concurrency: 8})
	return serveLive(t, h, hub)
}

func serveLive(t *testing.T, h harness, hub *eventstream.Hub) live {
	t.Helper()
	h.handler.(*webhook.Handler).WithEventStreams(hub)
	router, base := h.endpointServer(t)
	stopping, signal := context.WithCancelCause(context.Background())
	var requests sync.Map
	server := httptest.NewServer(shutdown.Release(stopping, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Store(r.Context(), nil)
		router.ServeHTTP(w, r)
	})))
	// The signal reaches a request that is under way on a goroutine of its own,
	// so a test that stops the server waits until it has reached them all.
	stop := func(cause error) {
		signal(cause)
		requests.Range(func(request, _ any) bool {
			<-request.(context.Context).Done()
			return true
		})
	}
	t.Cleanup(func() {
		stop(shutdown.Cause(time.Now(), time.Second))
		server.Close()
		if open := hub.Open(); open != 0 {
			t.Errorf("%d streams are still held after the server stopped", open)
		}
	})
	return live{harness: h, hub: hub, url: server.URL + base, stop: func() { stop(shutdown.Cause(time.Now(), 10*time.Second)) }}
}

// whenDone sends a request until its key is free. The caller has the stream a
// moment before the run is over, and a repeat inside it is asked to come back.
func whenDone(t *testing.T, send func() (*http.Response, error)) *http.Response {
	t.Helper()
	var response *http.Response
	eventually(t, "the run behind the key to end", func() bool {
		var err error
		if response, err = send(); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusConflict || response.Header.Get("Retry-After") == "" {
			return true
		}
		_ = response.Body.Close()
		return false
	})
	t.Cleanup(func() { _ = response.Body.Close() })
	return response
}

type listening struct {
	*http.Response
	events <-chan heardEvent
	leave  context.CancelFunc
}

type heardEvent struct{ name, data, retry, comment string }

// open connects as EventSource does.
func (l live) open(t *testing.T, path string, header http.Header) listening {
	t.Helper()
	ctx, leave := context.WithCancel(context.Background())
	t.Cleanup(leave)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, l.url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range header {
		request.Header[name] = values
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("GET %s error = %v", path, err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return listening{Response: response, events: readFrames(response.Body), leave: leave}
}

func readFrames(body io.Reader) <-chan heardEvent {
	out := make(chan heardEvent, 1024)
	go func() {
		defer close(out)
		reader := bufio.NewReader(body)
		var current heardEvent
		var data []string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\n")
			field, value, _ := strings.Cut(line, ": ")
			switch {
			case line == "":
				current.data = strings.Join(data, "\n")
				out <- current
				current, data = heardEvent{}, nil
			case field == "event":
				current.name = value
			case field == "data":
				data = append(data, value)
			case field == "retry":
				current.retry = value
			case field == "":
				current.comment = value
			}
		}
	}()
	return out
}

func (listener listening) next(t *testing.T) heardEvent {
	t.Helper()
	select {
	case event, open := <-listener.events:
		if !open {
			t.Fatal("the stream ended")
		}
		return event
	case <-time.After(10 * time.Second):
		t.Fatal("nothing arrived")
	}
	return heardEvent{}
}

// opened checks that the response is a stream and reads what every stream
// begins with.
func (listener listening) opened(t *testing.T) listening {
	t.Helper()
	if listener.StatusCode != http.StatusOK || listener.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
		body := make([]byte, 0)
		for event := range listener.events {
			body = fmt.Append(body, event)
		}
		t.Fatalf("answer = %d %q %s, want an open event stream", listener.StatusCode, listener.Header.Get("Content-Type"), body)
	}
	if first := listener.next(t); first.retry == "" {
		t.Fatalf("the stream begins with %+v, want how soon to reconnect", first)
	}
	return listener
}

func (listener listening) ends(t *testing.T, within time.Duration) {
	t.Helper()
	deadline := time.After(within)
	for {
		select {
		case _, open := <-listener.events:
			if !open {
				return
			}
		case <-deadline:
			t.Fatalf("the stream is still open after %s", within)
		}
	}
}

// call calls an endpoint and returns the status it answered with.
func (l live) call(t *testing.T, path string) int {
	t.Helper()
	response, err := http.Get(l.url + path)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return response.StatusCode
}

// orders activates the two workflows of the guide: one lets a caller listen to
// an order, the other announces what happened to it.
func (l live) orders(t *testing.T, mode string) {
	t.Helper()
	l.activate(t, endpointDocument("Listen "+mode,
		withExecution(map[string]any{"method": http.MethodGet, "version": "v1", "path": "/orders/:id/events"}, mode),
		opensStream(expr("orders-{{ $json.params.id }}"), map[string]any{
			"firstEvent": expr(`{{ JSON.stringify({ hello: $json.params.id }) }}`), "responseHeaders": map[string]any{"X-Shop": "yes", "Content-Type": "text/html", "Content-Length": "3"},
		})))
	l.activate(t, endpointDocument("Send "+mode,
		withExecution(map[string]any{"method": http.MethodGet, "version": "v1", "path": "/orders/:id/ship"}, mode),
		sendsEvent(map[string]any{
			"channel": expr("orders-{{ $json.params.id }}"), "eventName": "status", "send": nodes.SendEventJSON,
			"json": expr(`{{ JSON.stringify({ id: $json.params.id, status: $json.query.status }) }}`),
		}), respondNode("{}", 200)))
}

// The same two workflows on every path a request can take to its run.
func TestAnEndpointOpensAStreamThatAnotherWorkflowSendsTo(t *testing.T) {
	for _, mode := range []string{"durable", "automatic", "fast"} {
		t.Run(mode, func(t *testing.T) {
			l := newLive(t)
			log := l.withRequestLog()
			l.orders(t, mode)

			one := l.open(t, "/v1/orders/7/events", http.Header{"Origin": {"https://shop.example"}}).opened(t)
			for name, want := range map[string]string{
				"X-Accel-Buffering": "no", "Cache-Control": "no-cache, no-transform", "X-Shop": "yes",
				"Access-Control-Allow-Origin": "https://shop.example", "Content-Length": "",
			} {
				if got := one.Header.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if got := one.next(t); got.data != `{"hello":"7"}` || got.name != "" {
				t.Errorf("first event = %+v", got)
			}
			// Recorded while it is open: not when the caller leaves.
			eventually(t, "the request to be recorded", func() bool { log.mu.Lock(); defer log.mu.Unlock(); return len(log.rows) == 1 })
			if row := log.take(t); row.Status != http.StatusOK || row.Pattern != "/v1/orders/:id/events" || row.ExecutionID == "" {
				t.Errorf("recorded = %+v", row)
			}

			two, other := l.open(t, "/v1/orders/7/events", nil).opened(t), l.open(t, "/v1/orders/8/events", nil).opened(t)
			two.next(t)
			other.next(t)
			if status := l.call(t, "/v1/orders/7/ship?status=shipped"); status != http.StatusOK {
				t.Fatalf("ship = %d", status)
			}
			for name, listener := range map[string]listening{"first": one, "second": two} {
				if got := listener.next(t); got.name != "status" || got.data != `{"id":"7","status":"shipped"}` {
					t.Errorf("the %s listener heard %+v", name, got)
				}
			}
			if status := l.call(t, "/v1/orders/8/ship?status=late"); status != http.StatusOK {
				t.Fatalf("ship = %d", status)
			}
			if got := other.next(t); got.data != `{"id":"8","status":"late"}` {
				t.Errorf("order 8 heard %+v, want its own event first", got)
			}

			// One leaves, the other goes on, and leaving is not recorded again.
			log.mu.Lock()
			recorded := len(log.rows)
			log.mu.Unlock()
			one.leave()
			eventually(t, "the listener that left to be let go", func() bool { return l.hub.Open() == 2 })
			settled()
			log.mu.Lock()
			if len(log.rows) != recorded {
				t.Errorf("leaving recorded %d more requests", len(log.rows)-recorded)
			}
			log.mu.Unlock()
			l.call(t, "/v1/orders/7/ship?status=delivered")
			if got := two.next(t); got.data != `{"id":"7","status":"delivered"}` {
				t.Errorf("the one that stayed heard %+v", got)
			}
		})
	}
}

// The runs behind an open stream are over: nothing of theirs waits for the
// caller to leave.
func TestAnOpenStreamHoldsNoRun(t *testing.T) {
	l := newLive(t)
	stored := l.activate(t, endpointDocument("Listen", withExecution(map[string]any{"method": http.MethodGet, "version": "v1", "path": "/events"}, "durable"), opensStream("news", nil)))
	l.open(t, "/v1/events", nil).opened(t)
	eventually(t, "the run to end", func() bool {
		rows := l.rows(t, stored.ID)
		return len(rows) == 1 && rows[0].Status == string(execution.StatusSucceeded)
	})
	if l.hub.Open() != 1 {
		t.Errorf("%d streams are open, want 1", l.hub.Open())
	}
}

// The pipeline that ran the workflow holds the request's body and its item. It has
// returned while the stream is open, however the run was carried out, or every
// open connection would hold them for an hour.
func TestAnOpenStreamHasLeftThePipeline(t *testing.T) {
	l := newLive(t)
	for execution, path := range map[string]string{"fast": "/fast", "automatic": "/automatic", "durable": "/durable"} {
		l.activate(t, endpointDocument(execution, withExecution(map[string]any{"method": http.MethodPost, "version": "v1", "path": path}, execution),
			opensStream("orders", nil)))
		for _, key := range []string{"", "a", "a"} {
			t.Run(execution+"/key="+key, func(t *testing.T) {
				ctx, leave := context.WithCancel(context.Background())
				defer leave()
				response := whenDone(t, func() (*http.Response, error) {
					request, err := http.NewRequestWithContext(ctx, http.MethodPost, l.url+"/v1"+path, strings.NewReader(`{"a":1}`))
					if err != nil {
						return nil, err
					}
					if key != "" {
						request.Header.Set("Idempotency-Key", key)
					}
					return http.DefaultClient.Do(request)
				})
				listening{Response: response, events: readFrames(response.Body), leave: leave}.opened(t)
				stacks := make([]byte, 4<<20)
				stacks = stacks[:runtime.Stack(stacks, true)]
				if !bytes.Contains(stacks, []byte(").serveEventStream(")) {
					t.Fatal("no stream is being served")
				}
				if bytes.Contains(stacks, []byte(").answerBinding(")) {
					t.Error("the stream is served from inside the pipeline")
				}
				leave()
				for wait := time.Now(); l.hub.Open() != 0; time.Sleep(time.Millisecond) {
					if time.Since(wait) > 5*time.Second {
						t.Fatal("the place was not given back")
					}
				}
			})
		}
	}
}

// Over HTTP/2 a write deadline that passes ends the stream, also a quiet one.
func TestAQuietStreamStaysOpenOverHTTP2(t *testing.T) {
	l := newLive(t)
	l.handler.(*webhook.Handler).WithEventStreamTimesForTest(time.Hour, 200*time.Millisecond, 200*time.Millisecond)
	l.activate(t, endpointDocument("Listen", withExecution(map[string]any{"version": "v1", "path": "/orders"}, "fast"), opensStream("orders", nil)))
	router, base := l.endpointServer(t)
	server := httptest.NewUnstartedServer(router)
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+base+"/v1/orders", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.ProtoMajor != 2 || response.Header.Get("Connection") != "" {
		t.Fatalf("answered over %s with %v", response.Proto, response.Header)
	}
	events := readFrames(response.Body)
	for pings := 0; pings < 4; {
		select {
		case event, open := <-events:
			if !open {
				t.Fatalf("the stream ended after %d pings", pings)
			}
			if event.comment != "" {
				pings++
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the stream is silent")
		}
	}
	leave()
	// Closing this server does not wait for its HTTP/2 requests.
	eventually(t, "its place to be given back", func() bool { return l.hub.Open() == 0 })
}

// What the node sets cannot make the answer something other than a stream.
func TestAStreamsHeadersAreItsOwn(t *testing.T) {
	l := newLive(t)
	l.activate(t, endpointDocument("Listen", withExecution(map[string]any{"version": "v1", "path": "/orders"}, "fast"), opensStream("orders", map[string]any{"responseHeaders": map[string]any{
		"Connection": "keep-alive", "Transfer-Encoding": "gzip", "Trailer": "X-End", "Content-Length": "5", "Content-Type": "text/plain",
		"X-Shop": "7", "Set-Cookie": []any{"a=1", "b=2"},
	}})))
	stream := l.open(t, "/v1/orders", nil).opened(t)
	if !stream.Close || len(stream.Trailer) != 0 || !slices.Equal(stream.TransferEncoding, []string{"chunked"}) ||
		!strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Errorf("answered with %v, close %v, transfer encoding %v, trailer %v", stream.Header, stream.Close, stream.TransferEncoding, stream.Trailer)
	}
	if stream.Header.Get("X-Shop") != "7" || len(stream.Header.Values("Set-Cookie")) != 2 {
		t.Errorf("the node's own headers are missing: %v", stream.Header)
	}
}

func TestAStreamDoesNotReachAnotherTenant(t *testing.T) {
	l := newLive(t)
	l.activate(t, endpointDocument("Listen", automaticEndpoint("/events", nil), opensStream("news", nil)))
	other := l
	other.tenant = repository.TenantScope{ID: "tenant-elsewhere"}
	other.activate(t, endpointDocument("Send", automaticEndpoint("/send", nil), sendsEvent(map[string]any{"channel": "news", "send": nodes.SendEventText, "text": "from elsewhere"}), respondNode("{}", 200)))
	l.activate(t, endpointDocument("Send", automaticEndpoint("/send", nil), sendsEvent(map[string]any{"channel": "news", "send": nodes.SendEventText, "text": "from here"}), respondNode("{}", 200)))
	handle, err := l.workflows.EndpointHandle(t.Context(), other.tenant)
	if err != nil {
		t.Fatal(err)
	}
	other.url = l.url[:strings.LastIndex(l.url, "/")+1] + handle

	listener := l.open(t, "/v1/events", nil).opened(t)
	if status := other.call(t, "/v1/send"); status != http.StatusOK {
		t.Fatalf("the other tenant's send = %d", status)
	}
	l.call(t, "/v1/send")
	if got := listener.next(t); got.data != "from here" {
		t.Errorf("heard %+v, want only the own tenant's event", got)
	}
}

// The login is the workflow's to check, and a caller it refuses gets no stream.
func TestACallerTheWorkflowRefusesDoesNotListen(t *testing.T) {
	l := newLive(t)
	document := endpointDocument("Listen", automaticEndpoint("/events", nil))
	document.Nodes = append(document.Nodes,
		workflow.Node{ID: "known", Name: "Known", Type: "kilasflow.if", TypeVersion: workflow.V(1), Parameters: map[string]any{
			"conditions": []any{map[string]any{"field": "query.token", "operator": "equals", "value": "right"}},
		}},
		opensStream("news", nil),
		workflow.Node{ID: "refuse", Name: "Refuse", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"respondWith": "json", "responseCode": float64(401), "responseBodyJSON": `{"error":"log in"}`}})
	link := func(id, from, port, to string) workflow.Connection {
		return workflow.Connection{ID: id, Source: workflow.Endpoint{NodeID: from, Port: port}, Target: workflow.Endpoint{NodeID: to, Port: "main"}, Kind: workflow.ConnectionMain}
	}
	document.Connections = []workflow.Connection{link("a", "trigger", "main", "known"), link("b", "known", "true", "open"), link("c", "known", "false", "refuse")}
	l.activate(t, document)

	if status := l.call(t, "/v1/events?token=wrong"); status != http.StatusUnauthorized || l.hub.Open() != 0 {
		t.Errorf("a wrong token = %d with %d streams open, want 401 and none", status, l.hub.Open())
	}
	l.open(t, "/v1/events?token=right", nil).opened(t)
}

func TestAStreamIsKeptAliveAndEndsAfterItsTime(t *testing.T) {
	l := newLive(t)
	l.handler.(*webhook.Handler).WithEventStreamTimesForTest(700*time.Millisecond, 50*time.Millisecond, time.Second)
	l.activate(t, endpointDocument("Listen", automaticEndpoint("/events", nil), opensStream("news", nil)))
	opened := time.Now()
	listener := l.open(t, "/v1/events", nil).opened(t)
	if got := listener.next(t); got.comment != "ping" {
		t.Errorf("a quiet stream sent %+v, want a comment", got)
	}
	listener.ends(t, 5*time.Second)
	if lived := time.Since(opened); lived < 600*time.Millisecond {
		t.Errorf("the stream ended after %s", lived)
	}
	eventually(t, "its place to be given back", func() bool { return l.hub.Open() == 0 })
}

func TestAStopLetsStreamsGoAtOnceAndOpensNoMore(t *testing.T) {
	l := newLive(t)
	l.activate(t, endpointDocument("Listen", automaticEndpoint("/events", nil), opensStream("news", nil)))
	listener := l.open(t, "/v1/events", nil).opened(t)
	l.stop()
	listener.ends(t, 2*time.Second)
	if response := l.open(t, "/v1/events", nil); response.StatusCode != http.StatusServiceUnavailable || response.Header.Get("Retry-After") == "" {
		t.Errorf("a stopping server answered %d", response.StatusCode)
	}
}

// A run that was already going when the stop came opens no stream either.
func TestAStreamAnsweredDuringAStopAsksToConnectAgain(t *testing.T) {
	l := newLive(t)
	reading := l.reading(t)
	began, goOn := make(chan struct{}), make(chan struct{})
	reading.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		close(began)
		<-goOn
		return workflow.NodeOutput{input["main"]}, nil
	}
	l.activate(t, endpointDocument("Listen", automaticEndpoint("/events", nil), readingNode("wait"), opensStream("news", nil)))
	status := make(chan int, 1)
	go func() { status <- l.call(t, "/v1/events") }()
	<-began
	l.stop()
	close(goOn)
	if got := <-status; got != http.StatusServiceUnavailable {
		t.Errorf("answer = %d, want 503", got)
	}
	if l.hub.Open() != 0 {
		t.Error("a stream was opened")
	}
}

// A caller that stops reading is let go, without holding the others up.
func TestASlowListenerIsLetGo(t *testing.T) {
	l := newLive(t)
	l.handler.(*webhook.Handler).WithEventStreamTimesForTest(time.Hour, time.Minute, 500*time.Millisecond)
	l.activate(t, endpointDocument("Listen", automaticEndpoint("/events", nil), opensStream("news", nil)))
	reading := l.open(t, "/v1/events", nil).opened(t)

	address, err := url.Parse(l.url)
	if err != nil {
		t.Fatal(err)
	}
	connection, err := net.Dial("tcp", address.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_, _ = fmt.Fprintf(connection, "GET %s/v1/events HTTP/1.1\r\nHost: x\r\n\r\n", address.Path)
	eventually(t, "both to listen", func() bool { return l.hub.Open() == 2 })

	data := strings.Repeat("x", eventstream.MaxDataBytes)
	sent := 0
	for deadline := time.Now().Add(20 * time.Second); l.hub.Open() == 2; sent++ {
		if time.Now().After(deadline) {
			t.Fatalf("the listener that does not read is still held after %d events", sent)
		}
		if err := l.hub.Publish(l.tenant.ID, []eventstream.Event{{Channel: "news", Data: data}}); err != nil {
			t.Fatal(err)
		}
		if got := reading.next(t); got.data != data {
			t.Fatalf("the one that reads got %d bytes", len(got.data))
		}
	}
}

func TestWithoutAPlaceTheCallerIsAskedToComeBack(t *testing.T) {
	l := newLive(t)
	l.activate(t, endpointDocument("Listen", automaticEndpoint("/events", nil), opensStream("news", nil)))
	for range eventstream.DefaultTenantStreams {
		listener, err := l.hub.Listen(t.Context(), l.tenant.ID, "other")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
	}
	full := l.open(t, "/v1/events", nil)
	if full.StatusCode != http.StatusTooManyRequests || full.Header.Get("Retry-After") == "" || full.Header.Get("Content-Type") != "application/problem+json" {
		t.Errorf("past the limit = %d %v", full.StatusCode, full.Header)
	}
}

func TestAHeadRequestOpensNoStream(t *testing.T) {
	l := newLive(t)
	l.activate(t, endpointDocument("Listen", automaticEndpoint("/events", nil), opensStream("news", nil)))
	response, err := http.Head(l.url + "/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") || l.hub.Open() != 0 {
		t.Errorf("HEAD = %d %q, %d open", response.StatusCode, response.Header.Get("Content-Type"), l.hub.Open())
	}
}

// Published the moment the caller learns that the stream is open, many times
// over and from many callers at once, an event is never missed.
func TestNoEventAfterTheOpeningIsLost(t *testing.T) {
	l := newLive(t)
	l.activate(t, endpointDocument("Listen", withExecution(map[string]any{"method": http.MethodGet, "version": "v1", "path": "/events/:id"}, "automatic"),
		opensStream(expr("news-{{ $json.params.id }}"), nil)))
	losesNothing(t, l, func(channel, data string) error {
		return l.hub.Publish(l.tenant.ID, []eventstream.Event{{Channel: channel, Data: data}})
	}, 4, 50)
}

func losesNothing(t *testing.T, l live, send func(channel, data string) error, callers, rounds int) {
	t.Helper()
	var all sync.WaitGroup
	for caller := range callers {
		all.Go(func() {
			for round := range rounds {
				id := fmt.Sprintf("%d-%d", caller, round)
				response, err := http.Get(l.url + "/v1/events/" + id)
				if err != nil {
					t.Error(err)
					return
				}
				if err := send("news-"+id, "first"); err != nil {
					t.Error(err)
				}
				frames := readFrames(response.Body)
				<-frames
				select {
				case got := <-frames:
					if got.data != "first" {
						t.Errorf("%s heard %+v (status %d)", id, got, response.StatusCode)
					}
				case <-time.After(10 * time.Second):
					t.Errorf("%s: the event sent when the stream was open never came", id)
				}
				_ = response.Body.Close()
			}
		})
	}
	all.Wait()
}

func TestAWorkflowThatCannotOpenItsStreamIsNotActivated(t *testing.T) {
	l := newLive(t)
	for name, node := range map[string]workflow.Node{
		"no channel":          opensStream("", nil),
		"a status of its own": opensStream("news", map[string]any{"responseCode": float64(201)}),
		"nowhere to send":     sendsEvent(map[string]any{"channel": ""}),
		"a reserved name":     sendsEvent(map[string]any{"channel": "news", "eventName": "open"}),
		"a broken name":       sendsEvent(map[string]any{"channel": "news", "eventName": "a\nb"}),
	} {
		if _, err := workflow.Compile(endpointDocument(name, automaticEndpoint("/x", nil), node), l.registry); err == nil {
			t.Errorf("%s compiles", name)
		}
	}
}

// The published description knows from the binding, which has no document.
func TestABindingSaysThatItsWorkflowOpensAStream(t *testing.T) {
	l := newLive(t)
	extract := webhook.Extract(l.registry, nodes.WebhookPath)
	off := opensStream("news", nil)
	off.Disabled = true
	for name, tc := range map[string]struct {
		node workflow.Node
		want any
	}{"a stream": {opensStream("news", nil), true}, "a stream switched off": {off, nil}, "an ordinary answer": {respondNode("{}", 200), nil}} {
		triggers := extract(endpointDocument(name, automaticEndpoint("/x", nil), tc.node))
		if got := triggers[0].Parameters[webhook.EventStreamParameter]; got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// The endpoint's process and the worker that sends are apart, as in a
// deployment with more than one server.
func TestAnEventSentInAnotherProcessArrivesOnPostgres(t *testing.T) {
	tenant := repository.TenantScope{ID: "drv-event-streams"}
	db, dsn := splitPostgres(t, tenant)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	here := eventstream.NewHub()
	h := newHarnessConfigured(t, db, tenant, func(deps *engine.ServiceDeps) {
		deps.EventStreams, deps.RelaySend = here, repository.Notifier(db.DB)
	})
	listenCtx, deafen := context.WithCancel(ctx)
	defer deafen()
	go func() {
		_ = h.runtime.WatchEventStreams(listenCtx, dsn, "", func(err error) { t.Log(err) }, func(err error) { t.Error(err) })
	}()
	go func() { _ = h.runtime.WatchRemoteEvents(ctx, dsn, "", func(err error) { t.Log(err) }) }()

	there := eventstream.NewHub()
	worker, err := engine.NewService(engine.ServiceDeps{
		Executions: repository.NewExecutionStore(db.DB), Catalog: h.registry, Runner: engine.NewRunner(h.executors),
		Credentials: h.credentials, WorkerID: "event-streams-worker", DefaultTimeout: 30 * time.Second, PollInterval: 10 * time.Millisecond,
		Logger: slog.New(slog.DiscardHandler), Events: events.NewBroker(events.BrokerOptions{}),
		RelaySend: repository.Notifier(db.DB), EventStreams: there,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx, 4); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = worker.Drain(context.Background()) }()

	l := serveLive(t, h, here)
	l.orders(t, "durable")
	listener := l.open(t, "/v1/orders/7/events", nil).opened(t)
	listener.next(t)
	if status := l.call(t, "/v1/orders/7/ship?status=shipped"); status != http.StatusOK {
		t.Fatalf("ship = %d", status)
	}
	if got := listener.next(t); got.name != "status" || got.data != `{"id":"7","status":"shipped"}` {
		t.Errorf("heard %+v", got)
	}

	// Large ones come whole, and the first after the opening is never lost.
	large := strings.Repeat("<é\"\n", eventstream.MaxDataBytes/5)
	if err := there.Publish(tenant.ID, []eventstream.Event{{Channel: "orders-7", Data: large}, {Channel: "orders-7", Data: "after"}}); err != nil {
		t.Fatal(err)
	}
	if got := listener.next(t); got.data != large {
		t.Errorf("a large event arrived with %d bytes, want %d", len(got.data), len(large))
	}
	if got := listener.next(t); got.data != "after" {
		t.Errorf("then %+v", got)
	}
	l.activate(t, endpointDocument("Listen", withExecution(map[string]any{"method": http.MethodGet, "version": "v1", "path": "/events/:id"}, "durable"),
		opensStream(expr("news-{{ $json.params.id }}"), nil)))
	losesNothing(t, l, func(channel, data string) error {
		return there.Publish(tenant.ID, []eventstream.Event{{Channel: channel, Data: data}})
	}, 4, 15)

	// Cut off from the others, this process ends its streams rather than let
	// them miss an event unseen.
	deafen()
	listener.ends(t, 5*time.Second)
}

// A stream that answers a request with an Idempotency-Key goes out as it comes,
// and the request sent again opens one of its own without another run.
func TestAStreamAnswersARequestThatCarriesAKey(t *testing.T) {
	l := newLive(t)
	l.activate(t, endpointDocument("Import", withExecution(map[string]any{"method": http.MethodPost, "version": "v1", "path": "/import"}, "automatic"),
		opensStream(expr("import-{{ $execution.id }}"), map[string]any{"firstEvent": expr("{{ $execution.id }}")})))
	open := func() (listening, string) {
		ctx, leave := context.WithCancel(context.Background())
		t.Cleanup(leave)
		response := whenDone(t, func() (*http.Response, error) {
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, l.url+"/v1/import", strings.NewReader("{}"))
			if err != nil {
				return nil, err
			}
			request.Header.Set("Idempotency-Key", "import-1")
			return http.DefaultClient.Do(request)
		})
		listener := listening{Response: response, events: readFrames(response.Body), leave: leave}.opened(t)
		return listener, listener.next(t).data
	}
	first, run := open()
	again, same := open()
	if same != run || first.Header.Get("Idempotent-Replayed") != "" || again.Header.Get("Idempotent-Replayed") != "true" {
		t.Errorf("the repeat listens to run %q (%v), want %q", same, again.Header, run)
	}
	if err := l.hub.Publish(l.tenant.ID, []eventstream.Event{{Channel: "import-" + run, Data: "half"}}); err != nil {
		t.Fatal(err)
	}
	for name, listener := range map[string]listening{"first": first, "repeat": again} {
		if got := listener.next(t); got.data != "half" {
			t.Errorf("the %s heard %+v", name, got)
		}
	}
	l.stop()
	first.ends(t, 5*time.Second)
	again.ends(t, 5*time.Second)
}

// The workflow checked its caller when it ran. A repeat of the request does not
// ask it again, so it may listen for what is left of that hour and no longer.
func TestARepeatedStreamHasTheTimeOfTheFirst(t *testing.T) {
	const lifetime = 1500 * time.Millisecond
	l := newLive(t)
	l.handler.(*webhook.Handler).WithEventStreamTimesForTest(lifetime, time.Second, time.Second)
	l.activate(t, endpointDocument("Import", withExecution(map[string]any{"method": http.MethodPost, "version": "v1", "path": "/import"}, "automatic"),
		opensStream("orders", nil)))
	ask := func(key string) *http.Response {
		request, err := http.NewRequest(http.MethodPost, l.url+"/v1/import", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Idempotency-Key", key)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = response.Body.Close() })
		return response
	}
	started := time.Now()
	first := ask("one")
	time.Sleep(lifetime / 3)
	again := ask("one")
	if first.StatusCode != http.StatusOK || again.StatusCode != http.StatusOK {
		t.Fatalf("answered %d and %d, want two streams", first.StatusCode, again.StatusCode)
	}
	if _, err := io.Copy(io.Discard, again.Body); err != nil {
		t.Fatal(err)
	}
	if held := time.Since(started); held > lifetime+300*time.Millisecond {
		t.Errorf("the repeat went on until %s after the run, want at most %s", held, lifetime)
	}
	time.Sleep(time.Until(started.Add(lifetime + 100*time.Millisecond)))
	late := ask("one")
	body, _ := io.ReadAll(late.Body)
	if late.StatusCode != http.StatusConflict || !strings.Contains(string(body), "idempotency_stream_over") || late.Header.Get("Idempotent-Replayed") != "" {
		t.Errorf("a repeat after the hour: %d %s", late.StatusCode, body)
	}
	if fresh := ask("two"); fresh.StatusCode != http.StatusOK {
		t.Errorf("a new key: %d", fresh.StatusCode)
	}
}

package mcp

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/inbound"
)

const httpTestToken = "a-test-token-that-is-long-enough-to-mean-it"

func startHTTP(t *testing.T) *httptest.Server {
	t.Helper()
	handler, err := NewServer(Info{Name: "fixture", Version: "1"}, fixture{}).HTTPHandler(httpTestToken)
	if err != nil {
		t.Fatalf("HTTPHandler() error = %v", err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func post(t *testing.T, server *httptest.Server, path, token, body string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer response.Body.Close()
	read, _ := io.ReadAll(response.Body)
	return response, string(read)
}

// The transport answers the same messages the stdio loop does, one per POST,
// and a notification gets 202 with nothing to read.
func TestHTTPAnswersTheProtocol(t *testing.T) {
	server := startHTTP(t)

	response, body := post(t, server, HTTPPath, httpTestToken,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`, nil)
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("initialize = %d %q: %s", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	var answer struct {
		ID     int `json:"id"`
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || answer.ID != 1 || answer.Result.ProtocolVersion != "2025-06-18" {
		t.Fatalf("initialize answer = %s (%v)", body, err)
	}
	if response.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("the stateless transport issued a session id")
	}

	response, body = post(t, server, HTTPPath, httpTestToken, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if response.StatusCode != http.StatusAccepted || body != "" {
		t.Errorf("notification = %d %q, want 202 and no body", response.StatusCode, body)
	}

	response, body = post(t, server, HTTPPath, httpTestToken, `{"jsonrpc":"2.0","id":"call","method":"tools/call","params":{"name":"read","arguments":{}}}`, nil)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, `"read ok"`) || !strings.Contains(body, `"id":"call"`) {
		t.Errorf("tools/call = %d %s", response.StatusCode, body)
	}

	// A protocol error is still an answer, carried in a 200 like any other.
	response, body = post(t, server, HTTPPath, httpTestToken, `{this is not json`, nil)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, "-32700") {
		t.Errorf("malformed message = %d %s, want a parse error answer", response.StatusCode, body)
	}
}

// Every request is refused without the token, before anything about it is
// read, and a wrong token is refused the same way.
func TestHTTPRequiresTheBearerToken(t *testing.T) {
	server := startHTTP(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	for name, token := range map[string]string{
		"no token":    "",
		"wrong token": "a-test-token-that-is-long-enough-to-mean-iT",
		"prefix":      httpTestToken[:10],
	} {
		response, body := post(t, server, HTTPPath, token, ping, nil)
		if response.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(response.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: %d %s, want 401 with a Bearer challenge", name, response.StatusCode, body)
		}
	}
	response, _ := post(t, server, HTTPPath, "", ping, map[string]string{"Authorization": "Basic " + httpTestToken})
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("another scheme = %d, want 401", response.StatusCode)
	}
	// The scheme is case-insensitive, as RFC 9110 has it.
	response, _ = post(t, server, HTTPPath, "", ping, map[string]string{"Authorization": "bearer " + httpTestToken})
	if response.StatusCode != http.StatusOK {
		t.Errorf("lower-case scheme = %d, want 200", response.StatusCode)
	}

	if _, err := NewServer(Info{}, fixture{}).HTTPHandler("  "); err == nil {
		t.Error("HTTPHandler accepted an empty token")
	}
}

func TestHTTPRefusesWhatItDoesNotServe(t *testing.T) {
	server := startHTTP(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	response, _ := post(t, server, "/sse", httpTestToken, ping, nil)
	if response.StatusCode != http.StatusNotFound {
		t.Errorf("another path = %d, want 404", response.StatusCode)
	}

	request, _ := http.NewRequest(http.MethodGet, server.URL+HTTPPath, nil)
	request.Header.Set("Authorization", "Bearer "+httpTestToken)
	request.Header.Set("Accept", "text/event-stream")
	got, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(got.Body)
	got.Body.Close()
	if got.StatusCode != http.StatusMethodNotAllowed || got.Header.Get("Allow") != http.MethodPost ||
		strings.Contains(got.Header.Get("Content-Type"), "event-stream") || !strings.Contains(string(body), "POST") {
		t.Errorf("GET = %d %q %s, want 405 naming POST and no event stream", got.StatusCode, got.Header.Get("Content-Type"), body)
	}

	response, _ = post(t, server, HTTPPath, httpTestToken, ping, map[string]string{"Content-Type": "text/plain"})
	if response.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain = %d, want 415", response.StatusCode)
	}
	response, _ = post(t, server, HTTPPath, httpTestToken, ping, map[string]string{"Content-Type": "application/json; charset=utf-8"})
	if response.StatusCode != http.StatusOK {
		t.Errorf("application/json with a charset = %d, want 200", response.StatusCode)
	}

	// A foreign page, an opaque origin (a sandboxed frame or a file: page
	// sends "null"), and names that only look local are all refused: none is
	// a page served from this machine's loopback interface.
	for _, origin := range []string{"https://evil.example", "null", "http://localhost.evil.example",
		"http://127.0.0.1.nip.io:8765", "http://0.0.0.0:8765", "file://"} {
		if response, _ = post(t, server, HTTPPath, httpTestToken, ping, map[string]string{"Origin": origin}); response.StatusCode != http.StatusForbidden {
			t.Errorf("Origin %q = %d, want 403", origin, response.StatusCode)
		}
	}
	for _, origin := range []string{"http://localhost:5173", "http://127.0.0.1:8080", "http://[::1]:3000"} {
		if response, _ = post(t, server, HTTPPath, httpTestToken, ping, map[string]string{"Origin": origin}); response.StatusCode != http.StatusOK {
			t.Errorf("Origin %s = %d, want 200", origin, response.StatusCode)
		}
	}

	response, _ = post(t, server, HTTPPath, httpTestToken, "   ", nil)
	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("an empty body = %d, want 400", response.StatusCode)
	}
	response, _ = post(t, server, HTTPPath, httpTestToken, `{"jsonrpc":"2.0","id":1,"method":"ping","pad":"`+strings.Repeat("x", maxMessage)+`"}`, nil)
	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized body = %d, want 413", response.StatusCode)
	}
}

// Concurrent requests are each answered, with their own id.
func TestHTTPAnswersConcurrentRequestsSeparately(t *testing.T) {
	server := startHTTP(t)
	var group sync.WaitGroup
	for index := 0; index < 8; index++ {
		group.Add(1)
		go func(id int) {
			defer group.Done()
			body := `{"jsonrpc":"2.0","id":` + string(rune('0'+id)) + `,"method":"tools/call","params":{"name":"read","arguments":{}}}`
			response, answer := post(t, server, HTTPPath, httpTestToken, body, nil)
			if response.StatusCode != http.StatusOK || !strings.Contains(answer, `"id":`+string(rune('0'+id))+`,`) {
				t.Errorf("call %d = %d %s", id, response.StatusCode, answer)
			}
		}(index)
	}
	group.Wait()
}

// The connection that brought a large message receives more while it is read, and ends.
func TestTheConnectionOfALargeMessageEndsWithIt(t *testing.T) {
	handler, err := NewServer(Info{Name: "fixture", Version: "1"}, fixture{}).HTTPHandler(httpTestToken)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	inbound.Bound(server.Config, 64<<10)
	server.Start()
	defer server.Close()
	for size, ends := range map[int]bool{1: false, 200_000: true} {
		response, answer := post(t, server, HTTPPath, httpTestToken, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"`+strings.Repeat("x", size)+`"}}`, nil)
		if response.StatusCode != http.StatusOK || response.Close != ends {
			t.Errorf("%d bytes: %s %s, and the connection ends = %t, want %t", size, response.Status, answer, response.Close, ends)
		}
	}
}

func TestAMessageMustArriveInTime(t *testing.T) {
	admitted, released := make(chan struct{}, 4), make(chan struct{}, 4)
	handler := NewHTTPHandler(func(*http.Request) (*Server, func(), *Refusal) {
		admitted <- struct{}{}

		return NewServer(Info{Name: "test"}, nil), func() { released <- struct{}{} }, nil
	}, 100).(*httpTransport)
	handler.bodyTimeout, handler.answerTimeout = 50*time.Millisecond, 50*time.Millisecond
	server := httptest.NewServer(handler)
	defer server.Close()

	// Let in, and then the rest of the message is held back.
	connection, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	_, _ = io.WriteString(connection, "POST /mcp HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 60\r\n\r\n{")
	<-admitted
	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusRequestTimeout {
		t.Errorf("= %d, want 408", response.StatusCode)
	}
	<-released

	// And a call that takes longer than its message may is still answered on
	// a connection that is used again.
	for range 2 {
		time.Sleep(60 * time.Millisecond)
		response, err := http.Post(server.URL+HTTPPath, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Errorf("= %d", response.StatusCode)
		}
	}

	long, err := http.Post(server.URL+HTTPPath, "application/json", strings.NewReader(`{"pad":"`+strings.Repeat("x", 100)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = long.Body.Close()
	if long.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("too long = %d, want 413", long.StatusCode)
	}
}

// pipes is a listener whose connections hold nothing back: what one side has
// not read, the other is still writing.
type pipes chan net.Conn

func (p pipes) Accept() (net.Conn, error) {
	connection, open := <-p
	if !open {
		return nil, net.ErrClosed
	}

	return connection, nil
}
func (p pipes) Close() error   { close(p); return nil }
func (p pipes) Addr() net.Addr { return &net.TCPAddr{} }

// A client that never reads its answer would hold its place for ever, also
// after its key is revoked.
func TestAnAnswerMustBeTakenInTime(t *testing.T) {
	released := make(chan struct{}, 1)
	handler := NewHTTPHandler(func(*http.Request) (*Server, func(), *Refusal) {
		return NewServer(Info{Name: "test", Instructions: strings.Repeat("x", 1<<16)}, nil), func() { released <- struct{}{} }, nil
	}, 1000).(*httpTransport)
	handler.answerTimeout = 50 * time.Millisecond

	listener := make(pipes)
	server := &http.Server{Handler: handler, ReadHeaderTimeout: time.Minute}
	go func() { _ = server.Serve(listener) }()
	defer func() { _ = server.Close() }()

	client, connection := net.Pipe()
	defer func() { _ = client.Close() }()
	listener <- connection
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize"}`
	_, err := io.WriteString(client, "POST /mcp HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: "+
		strconv.Itoa(len(body))+"\r\n\r\n"+body)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("a client that doesn't read still holds its place")
	}
}

func TestAMessageDoesNotChooseHowLongItsAnswerIs(t *testing.T) {
	server := NewServer(Info{Name: "test"}, nil)
	long := strings.Repeat("x", 5000)
	for name, message := range map[string]string{
		"id":     `{"jsonrpc":"2.0","id":"` + long + `","method":"ping"}`,
		"method": `{"jsonrpc":"2.0","id":1,"method":"` + long + `"}`,
	} {
		answer, ok := server.handle([]byte(message))
		encoded, err := json.Marshal(answer)
		if err != nil || !ok || answer.Error == nil || len(encoded) > 200 {
			t.Errorf("%s: %.200s, %v", name, encoded, err)
		}
	}
}

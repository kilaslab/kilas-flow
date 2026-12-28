package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// credentialSecret is what the seeded credentials carry. The stub answers 401
// to anything else, so a credential that did not survive an upgrade cannot
// look as if it had.
const credentialSecret = "s3cret-from-010"

// Stub is every third party the workflows talk to, on one loopback port: an
// HTTP API that counts its calls, one that checks a credential, a WAHA server
// that keeps a session's webhooks, a receiver for tenant notifications, and a
// chat model.
type Stub struct {
	Endpoint string // host:port
	server   *http.Server

	mu       sync.Mutex
	calls    map[string]int
	waiting  map[string]int       // calls that were not answered yet
	arrived  map[string]time.Time // the first call of each key
	sessions map[string]json.RawMessage
	events   map[string]int // notification id to deliveries accepted

	notificationsDown atomic.Bool
}

// StartStub serves the stub until Close.
func StartStub() (*Stub, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	stub := &Stub{
		Endpoint: listener.Addr().String(),
		calls:    map[string]int{}, waiting: map[string]int{}, arrived: map[string]time.Time{}, sessions: map[string]json.RawMessage{}, events: map[string]int{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/call", stub.call)
	mux.HandleFunc("/secret", stub.secret)
	mux.HandleFunc("/waha/api/sessions/{session}", stub.session)
	mux.HandleFunc("/notify", stub.notify)
	mux.HandleFunc("/model/chat/completions", model)
	mux.HandleFunc("/tool-model/chat/completions", toolModel)
	stub.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = stub.server.Serve(listener) }()
	return stub, nil
}

// Close stops the stub.
func (stub *Stub) Close() { _ = stub.server.Close() }

// URL is the stub's address of a path.
func (stub *Stub) URL(path string) string { return "http://" + stub.Endpoint + path }

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// call counts one call under ?name= and ?key=, after ?ms= milliseconds. It
// counts on arrival: a caller killed while it waited still made the call.
func (stub *Stub) call(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	key := query.Get("name") + "/" + query.Get("key")
	stub.mu.Lock()
	stub.calls[key]++
	if stub.calls[key] == 1 {
		stub.arrived[key] = time.Now()
	}
	count := stub.calls[key]
	stub.waiting[key]++
	stub.mu.Unlock()
	defer func() {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		if stub.waiting[key]--; stub.waiting[key] == 0 {
			delete(stub.waiting, key)
		}
	}()
	if ms, _ := strconv.Atoi(query.Get("ms")); ms > 0 {
		select {
		case <-time.After(time.Duration(min(ms, 180000)) * time.Millisecond):
		case <-r.Context().Done():
			return
		}
	}
	reply(w, http.StatusOK, object{"ok": true, "count": count})
}

func (stub *Stub) secret(w http.ResponseWriter, r *http.Request) {
	user, password, basic := r.BasicAuth()
	if r.Header.Get("X-Api-Key") != credentialSecret && (!basic || user != "owner" || password != credentialSecret) {
		reply(w, http.StatusUnauthorized, object{"ok": false})
		return
	}
	reply(w, http.StatusOK, object{"ok": true})
}

// session is WAHA's session resource: GET answers the stored configuration and
// PUT replaces it.
func (stub *Stub) session(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Api-Key") != credentialSecret {
		reply(w, http.StatusUnauthorized, object{"error": "wrong key"})
		return
	}
	name := r.PathValue("session")
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if r.Method == http.MethodPut {
		body, _ := io.ReadAll(r.Body)
		stub.sessions[name] = body
	}
	stored := stub.sessions[name]
	if stored == nil {
		stored = json.RawMessage(`{"name":"` + name + `","config":{"webhooks":[]}}`)
	}
	reply(w, http.StatusOK, stored)
}

// model is an OpenAI-compatible model that answers every turn with one
// sentence.
func model(w http.ResponseWriter, _ *http.Request) {
	reply(w, http.StatusOK, object{
		"choices": []object{{"message": object{"role": "assistant", "content": "Halo, ada yang bisa dibantu?"}, "finish_reason": "stop"}},
		"usage":   object{"prompt_tokens": 20, "completion_tokens": 8, "total_tokens": 28},
	})
}

// toolModel wants the tool "work" once, and has its last word when it has read
// what became of that.
func toolModel(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&request)
	choice := object{"message": object{"role": "assistant", "content": "", "tool_calls": []object{{
		"id": "call_1", "type": "function", "function": object{"name": "work", "arguments": "{}"},
	}}}, "finish_reason": "tool_calls"}
	for _, message := range request.Messages {
		if message.Role == "tool" {
			choice = object{"message": object{"role": "assistant", "content": "Done."}, "finish_reason": "stop"}
		}
	}
	reply(w, http.StatusOK, object{"choices": []object{choice}, "usage": object{"prompt_tokens": 20, "completion_tokens": 8, "total_tokens": 28}})
}

func (stub *Stub) notify(w http.ResponseWriter, r *http.Request) {
	var event struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&event)
	if stub.notificationsDown.Load() {
		reply(w, http.StatusServiceUnavailable, object{"error": "down"})
		return
	}
	stub.mu.Lock()
	stub.events[event.ID]++
	stub.mu.Unlock()
	reply(w, http.StatusOK, object{"ok": true})
}

// Calls returns how often /call was called under each key of one name.
func (stub *Stub) Calls(name string) map[string]int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return named(stub.calls, name)
}

// Waiting is Calls of those that wait for their answer now.
func (stub *Stub) Waiting(name string) map[string]int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return named(stub.waiting, name)
}

func named(calls map[string]int, name string) map[string]int {
	counts := map[string]int{}
	for call, count := range calls {
		if key, ok := strings.CutPrefix(call, name+"/"); ok && key != "" {
			counts[key] = count
		}
	}
	return counts
}

// Arrived returns when /call was first called under a key of one name.
func (stub *Stub) Arrived(name, key string) time.Time {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return stub.arrived[name+"/"+key]
}

// Forget drops every counted call, for a run too long to keep them all.
func (stub *Stub) Forget(name, key string) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	delete(stub.calls, name+"/"+key)
	delete(stub.arrived, name+"/"+key)
}

// Webhooks returns the webhook entries registered on a WAHA session.
func (stub *Stub) Webhooks(session string) []any {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	var stored struct {
		Config struct {
			Webhooks []any `json:"webhooks"`
		} `json:"config"`
	}
	_ = json.Unmarshal(stub.sessions[session], &stored)
	return stored.Config.Webhooks
}

// Notified reports how many notifications were accepted, by event id.
func (stub *Stub) Notified() map[string]int {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	counts := map[string]int{}
	for id, count := range stub.events {
		counts[id] = count
	}
	return counts
}

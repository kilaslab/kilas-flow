package main

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"
)

func node(id, name, nodeType string, x int, parameters map[string]any) map[string]any {
	return map[string]any{
		"id": id, "name": name, "type": nodeType, "typeVersion": 1,
		"position": map[string]any{"x": x, "y": 0}, "parameters": parameters,
	}
}

func edge(id, source, sourcePort, target string) map[string]any {
	return map[string]any{
		"id": id, "kind": "main",
		"source": map[string]any{"nodeId": source, "port": sourcePort},
		"target": map[string]any{"nodeId": target, "port": "main"},
	}
}

func webhookTrigger() map[string]any {
	// immediate: the delivery answers as soon as the execution is queued, so
	// the HTTP latency the generator sees is the enqueue cost and nothing else.
	return node("hook", "Webhook", "kilasflow.webhook", 0, map[string]any{
		"path": "loadtest", "httpMethod": "POST", "authentication": "none", "responseMode": "immediate",
	})
}

// Workflow returns the document for a named workflow shape.
//
//   - light: Webhook → Set → IF → Set (true) / No-op (false). Five node runs,
//     all in-process and CPU-cheap, so the cost is the engine's own: the
//     claim, the trace writes and the settle.
//   - http50: Webhook → HTTP Request to the loopback stub, which answers after
//     50 ms → Set. A worker is held for the I/O, which is what makes worker
//     concurrency the limit rather than the database.
func Workflow(shape, stubEndpoint string) (map[string]any, error) {
	switch shape {
	case "light":
		return map[string]any{
			"schemaVersion": 1, "name": "loadtest light", "settings": map[string]any{},
			"nodes": []any{
				webhookTrigger(),
				node("set", "Set", "kilasflow.set", 200, map[string]any{"assignments": map[string]any{"seq": "={{ $json.body.seq }}", "kind": "load"}}),
				node("if", "If", "kilasflow.if", 400, map[string]any{"conditions": []any{map[string]any{"field": "kind", "operator": "equals", "value": "load"}}}),
				node("yes", "Yes", "kilasflow.set", 600, map[string]any{"assignments": map[string]any{"branch": "yes"}}),
				node("no", "No", "kilasflow.noOp", 600, map[string]any{}),
			},
			"connections": []any{
				edge("c1", "hook", "main", "set"),
				edge("c2", "set", "main", "if"),
				edge("c3", "if", "true", "yes"),
				edge("c4", "if", "false", "no"),
			},
		}, nil
	case "http50":
		if stubEndpoint == "" {
			return nil, fmt.Errorf("the http50 workflow needs the stub")
		}
		return map[string]any{
			"schemaVersion": 1, "name": "loadtest http50", "settings": map[string]any{},
			"nodes": []any{
				webhookTrigger(),
				node("call", "Call stub", "kilasflow.httpRequest", 200, map[string]any{"method": "GET", "url": "http://" + stubEndpoint + "/delay?ms=50"}),
				node("set", "Set", "kilasflow.set", 400, map[string]any{"assignments": map[string]any{"done": "yes"}}),
			},
			"connections": []any{
				edge("c1", "hook", "main", "call"),
				edge("c2", "call", "main", "set"),
			},
		}, nil
	}
	return nil, fmt.Errorf("unknown workflow shape %q", shape)
}

// StartStub serves GET /delay?ms=N on a loopback port: it waits N
// milliseconds (at most 5 s) and answers a small JSON body. It is the only
// endpoint the server under test is allowed to reach.
func StartStub() (endpoint string, stop func(), err error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /delay", func(w http.ResponseWriter, r *http.Request) {
		ms, _ := strconv.Atoi(r.URL.Query().Get("ms"))
		ms = min(max(ms, 0), 5000)
		time.Sleep(time.Duration(ms) * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return listener.Addr().String(), func() { _ = server.Close() }, nil
}

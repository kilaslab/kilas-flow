package nodes_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// All calls of an item share its session, those of an agent that is a tool and those made
// beside each other included. The next item has another one.
func TestTheCallsOfAnItemShareASession(t *testing.T) {
	t.Parallel()
	site := newMCPSite(t, "alpha")
	outer := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		if len(request.Results()) > 0 {
			return openaitest.Text("done")
		}
		return openaitest.Calls(openaitest.Call{ID: "1", Name: "alpha", Arguments: `{}`}, openaitest.Call{ID: "2", Name: "specialist", Arguments: `{}`},
			openaitest.Call{ID: "3", Name: "alpha", Arguments: `{}`}, openaitest.Call{ID: "4", Name: "specialist", Arguments: `{}`})
	})
	server := map[string]any{"serverUrl": asExpression("{{ $json.server }}")}
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go", "options": map[string]any{"toolConcurrency": 4.0}}).
		items(map[string]any{"server": site.URL}, map[string]any{"server": site.URL}).model("model", "gpt-test", outer).mcp(server).
		attach(workflow.Node{ID: "specialist", Name: "Specialist", Type: nodes.AgentToolNodeType, Parameters: map[string]any{
			"toolName": "specialist", "toolDescription": "Knows", "prompt": "Look it up",
		}}, workflow.ConnectionTool, "tool", "tools").attachTo("specialist", workflow.Node{
		ID: "inner", Name: "Inner", Type: nodes.MCPClientToolNodeType, Parameters: server, Credentials: map[string]string{"httpBearerAuth": "cred-key"},
	}, workflow.ConnectionTool, "tool", "tools")
	secondModel("specialist", callsFirstTool(t))(graph)
	graph.run(t).outputs(t)

	want := slices.Concat(slices.Repeat([]string{"alpha session-1"}, 4), slices.Repeat([]string{"alpha session-2"}, 4))
	if calls := site.calls(); !slices.Equal(calls, want) {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if site.count("tools/list") != 1 || site.count("close") != 2 || site.most != 1 || site.openSessions() != 0 {
		t.Errorf("%q, %d sessions at once and %d left open", site.methods, site.most, site.openSessions())
	}
}

// refusingMCP is an MCP server that refuses one of its methods, and counts.
type refusingMCP struct {
	*httptest.Server

	mu      sync.Mutex
	asked   map[string]int
	opened  []string
	closed  []string
	refuses func(method, session string) (int, string)
}

func newRefusingMCP(t *testing.T, refuses func(method, session string) (int, string)) *refusingMCP {
	t.Helper()
	server := &refusingMCP{asked: map[string]int{}, refuses: refuses}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mu.Lock()
		defer server.mu.Unlock()
		session := r.Header.Get("Mcp-Session-Id")
		if r.Method == http.MethodDelete {
			server.closed = append(server.closed, session)
			return
		}
		var asked struct{ Method string }
		_ = json.NewDecoder(r.Body).Decode(&asked)
		server.asked[asked.Method]++
		if asked.Method == "initialize" {
			session = fmt.Sprint("s", len(server.opened)+1)
			server.opened = append(server.opened, session)
			w.Header().Set("Mcp-Session-Id", session)
		}
		if status, text := server.refuses(asked.Method, session); status != 0 {
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, text)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, map[string]string{
			"initialize": `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`,
			"tools/list": `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"alpha"}]}}`,
			"tools/call": `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"found"}]}}`,
		}[asked.Method])
	}))
	t.Cleanup(server.Close)
	return server
}

// A call that a server refuses is made once, and only a session that is over is replaced. No
// session is left open, a replaced one and one whose handshake failed included.
func TestNoRefusalLeavesAnMCPSessionOpen(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		refuses       func(method, session string) (int, string)
		calls, opened int
		output, fails string
	}{
		"the arguments of a call": {
			func(method, _ string) (int, string) {
				if method == "tools/call" {
					return http.StatusBadRequest, "query is too short"
				}
				return 0, ""
			}, 1, 1, "query is too short", "",
		},
		"a session that the server calls over": {
			func(method, session string) (int, string) {
				if method == "tools/call" && session == "s1" {
					return http.StatusBadRequest, "Bad Request: No valid session ID provided"
				}
				return 0, ""
			}, 2, 2, "found", "",
		},
		"the end of the handshake": {
			func(method, _ string) (int, string) {
				if method == "notifications/initialized" {
					return http.StatusServiceUnavailable, "busy"
				}
				return 0, ""
			}, 0, 1, "", "status 503",
		},
		"the handshake, with a session": {
			func(method, _ string) (int, string) {
				if method == "initialize" {
					return http.StatusOK, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"no such version"}}`
				}
				return 0, ""
			}, 0, 1, "", "no such version",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := newRefusingMCP(t, test.refuses)
			run := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "Go"}).items(map[string]any{"server": server.URL}).
				model("model", "gpt-test", callsFirstTool(t)).mcp(map[string]any{"serverUrl": asExpression("{{ $json.server }}")}).run(t)
			if test.fails != "" {
				if run.err == nil || !strings.Contains(run.err.Error(), test.fails) {
					t.Errorf("error = %v, want %q", run.err, test.fails)
				}
			} else if outputs := run.outputs(t); !strings.Contains(outputs[0], test.output) {
				t.Errorf("output = %q, want %q", outputs, test.output)
			}
			if server.asked["tools/call"] != test.calls || len(server.opened) != test.opened || !slices.Equal(server.opened, server.closed) {
				t.Errorf("%d calls, opened %q and closed %q, want %d calls in %d sessions, all closed", server.asked["tools/call"], server.opened, server.closed, test.calls, test.opened)
			}
		})
	}
}

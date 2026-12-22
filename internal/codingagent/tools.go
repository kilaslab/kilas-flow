package codingagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/mcp"
)

// Tool is one of the workflow's own tools, as an agent is told of it. The tool
// itself, and any credential it uses, stays with the server: the agent asks for
// a call and is given what it answered.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema,omitempty"`
}

// ToolCaller runs one of a request's tools. An error's message is told to the
// agent.
type ToolCaller func(ctx context.Context, name string, arguments json.RawMessage) (string, error)

const (
	maxTools          = 100
	maxToolsBytes     = 2 << 20
	maxToolArguments  = 1 << 20
	maxToolAnswer     = 1 << 20
	toolCallsForATurn = 10
	// maxToolRequests is how many requests are read at once. The server answers
	// one at a time, and holds what the others sent while they wait.
	maxToolRequests = 16
)

// A name both agents pass to the model whole, with their own prefix before it.
var toolPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,50}$`)

func (request Request) checkTools() error {
	if len(request.Tools) > maxTools {
		return failf(CodeRefused, "at most %d tools can be connected", maxTools)
	}
	seen, size := map[string]bool{}, 0
	for _, tool := range request.Tools {
		if !toolPattern.MatchString(tool.Name) {
			return failf(CodeRefused, "the tool name %q must be at most 50 letters, digits, _ and -; rename the tool", clip(tool.Name, 120))
		}
		if seen[tool.Name] {
			return failf(CodeRefused, "two tools are named %q; rename one of them", tool.Name)
		}
		seen[tool.Name] = true
		var schema map[string]any
		if len(tool.Schema) > 0 && json.Unmarshal(tool.Schema, &schema) != nil {
			return failf(CodeRefused, "the tool %q has no usable description of its arguments", tool.Name)
		}
		size += len(tool.Schema) + len(tool.Description)
	}
	if size > maxToolsBytes {
		return failf(CodeRefused, "the tools' descriptions are larger than %d MiB together", maxToolsBytes>>20)
	}
	return nil
}

// toolCalls holds a run to the tools it was given, and to a number of calls: an
// agent that has a shell can call them without its model's say.
type toolCalls struct {
	request Request
	left    atomic.Int64
}

func newToolCalls(request Request) *toolCalls {
	calls := &toolCalls{request: request}
	calls.left.Store(int64(max(request.Limits.MaxTurns, 5) * toolCallsForATurn))
	return calls
}

func (calls *toolCalls) call(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
	if calls.request.CallTool == nil || !slices.ContainsFunc(calls.request.Tools, func(tool Tool) bool { return tool.Name == name }) {
		return "", mcp.ErrUnknownTool
	}
	if len(arguments) > maxToolArguments {
		return "", fmt.Errorf("the arguments are larger than %d KiB", maxToolArguments>>10)
	}
	if calls.left.Add(-1) < 0 {
		return "", errors.New("this run has made all the tool calls it may; finish without them")
	}
	answer, err := calls.request.CallTool(ctx, name, arguments)
	if len(answer) > maxToolAnswer {
		return "", fmt.Errorf("the tool answered more than %d KiB; ask it for less", maxToolAnswer>>10)
	}
	return answer, err
}

// toolServer is the MCP server an agent finds the workflow's tools on. It lives
// as long as the run, and answers whoever holds the run's token.
type toolServer struct {
	*loopback
	token  string
	tools  []mcp.Tool
	calls  *toolCalls
	ctx    context.Context
	cancel context.CancelFunc
	// going lets the run's end wait for a call that is under way: it uses what
	// belongs to the run.
	mu    sync.Mutex
	over  bool
	going sync.WaitGroup
}

// toolServerName is the server's name to the agents, which put it before each
// tool's.
const toolServerName = "kilasflow"

func startToolServer(ctx context.Context, request Request, port int) (*toolServer, error) {
	made := &toolServer{token: randomHex(24), calls: newToolCalls(request)}
	for _, tool := range request.Tools {
		schema := map[string]any{}
		if len(tool.Schema) > 0 {
			if err := json.Unmarshal(tool.Schema, &schema); err != nil {
				return nil, err
			}
		}
		if schema["type"] != "object" {
			schema["type"] = "object"
		}
		made.tools = append(made.tools, mcp.Tool{Name: tool.Name, Description: tool.Description, InputSchema: schema})
	}
	handler, err := mcp.NewServer(mcp.Info{
		Name: toolServerName, Version: "1", Instructions: "Tools the workflow that started this run gives it.",
	}, made).HTTPHandler(made.token)
	if err != nil {
		return nil, err
	}
	made.ctx, made.cancel = context.WithCancel(ctx)
	reading := make(chan struct{}, maxToolRequests)
	bounded := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		select {
		case reading <- struct{}{}:
			defer func() { <-reading }()
		default:
			http.Error(writer, "too many requests at once", http.StatusTooManyRequests)
			return
		}
		request.Body = http.MaxBytesReader(writer, request.Body, maxToolArguments+4<<10)
		handler.ServeHTTP(writer, request)
	})
	if made.loopback, err = listenLoopback(bounded, port); err != nil {
		made.cancel()
		return nil, err
	}
	return made, nil
}

// Tools implements mcp.Handler.
func (server *toolServer) Tools() []mcp.Tool { return server.tools }

// Call implements mcp.Handler.
func (server *toolServer) Call(name string, arguments map[string]any) (mcp.Result, error) {
	server.mu.Lock()
	if server.over {
		server.mu.Unlock()
		return mcp.Text("the run is over", true), nil
	}
	server.going.Add(1)
	server.mu.Unlock()
	defer server.going.Done()
	if arguments == nil {
		arguments = map[string]any{}
	}
	encoded, err := json.Marshal(arguments)
	if err != nil {
		return mcp.Result{}, mcp.BadParamsf("the arguments could not be read")
	}
	answer, err := server.calls.call(server.ctx, name, encoded)
	switch {
	case errors.Is(err, mcp.ErrUnknownTool):
		return mcp.Result{}, err
	case err != nil:
		return mcp.Text("tool failed: "+err.Error(), true), nil
	}
	return mcp.Text(answer, false), nil
}

// Close ends the server, and returns once no call is under way.
func (server *toolServer) Close() {
	server.mu.Lock()
	server.over = true
	server.mu.Unlock()
	server.cancel()
	server.loopback.Close()
	server.going.Wait()
}

// address is where the agent finds the server.
func (server *toolServer) address() string {
	return "http://127.0.0.1:" + itoa(server.Port) + mcp.HTTPPath
}

// claudeTools writes the file Claude Code reads the server's address and token
// from: an argument is there for every process of the machine to read.
func claudeTools(plan launchPlan) (string, error) {
	encoded, err := json.Marshal(map[string]any{"mcpServers": map[string]any{toolServerName: map[string]any{
		"type": "http", "url": plan.ToolsURL, "headers": map[string]string{"Authorization": "Bearer " + plan.ToolsToken},
	}}})
	if err != nil {
		return "", err
	}
	path := filepath.Join(plan.Temp, "tools.json")
	return path, os.WriteFile(path, encoded, 0o600)
}

// milliseconds is a time limit as both agents take one.
func milliseconds(limit time.Duration) string { return strconv.FormatInt(limit.Milliseconds(), 10) }

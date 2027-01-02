package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// mcpSessions are the sessions held with MCP servers for one item of an agent:
// one for each server and credential, used for every call, those of an agent
// that is a tool included, and closed when the item is done. A server may keep
// state in a session, such as an open page or a login, so no other item uses it.
type mcpSessions struct {
	server *MCPClientToolExecutor
	lists  *mcpLists

	mu     sync.Mutex
	open   []*mcpConnection
	closed bool
}

// mcpLists are the tools that the servers of a step listed, each asked once.
type mcpLists struct {
	mu    sync.Mutex
	lists []*mcpList // the oldest first
}

type mcpList struct {
	key string

	mu    sync.Mutex
	tools []mcpListedTool
}

const (
	// maxMCPLists is how many lists a step keeps, where each item may name a
	// server of its own.
	maxMCPLists = 32
	// mcpCloseTimeout is how long closing may hold the step up.
	mcpCloseTimeout = 3 * time.Second
)

// errMCPSessionsClosed is for a call that outlives the item it was made for.
var errMCPSessionsClosed = errors.New("the item that this MCP call was made for is done")

func newMCPSessions(server *MCPClientToolExecutor, lists *mcpLists) *mcpSessions {
	return &mcpSessions{server: server, lists: lists}
}

func (lists *mcpLists) of(key string) *mcpList {
	lists.mu.Lock()
	defer lists.mu.Unlock()
	for _, list := range lists.lists {
		if list.key == key {
			return list
		}
	}
	if len(lists.lists) >= maxMCPLists {
		lists.lists = slices.Delete(lists.lists, 0, 1)
	}
	list := &mcpList{key: key}
	lists.lists = append(lists.lists, list)
	return list
}

// mcpConnection is one server with one credential.
type mcpConnection struct {
	server   *MCPClientToolExecutor
	node     workflow.IRNode
	request  engine.Request
	endpoint string
	key      string
	lists    *mcpLists

	mu      sync.Mutex
	session *mcpSession
	closed  bool
}

func (sessions *mcpSessions) to(node workflow.IRNode, request engine.Request, endpoint string) *mcpConnection {
	encoded, _ := json.Marshal([]any{endpoint, node.Credentials})
	key := string(encoded)
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	for _, connection := range sessions.open {
		if connection.key == key {
			return connection
		}
	}
	connection := &mcpConnection{
		server: sessions.server, node: node, request: request, endpoint: endpoint, key: key, lists: sessions.lists, closed: sessions.closed,
	}
	if !sessions.closed {
		sessions.open = append(sessions.open, connection)
	}
	return connection
}

// use runs call in the connection's session, which the first use opens. A
// server may end a session at any time and then answers 404, or 400 as many do,
// without having done anything, so the call goes once more in a new one. A 400
// that does not say so is the server's answer to the call.
func (connection *mcpConnection) use(ctx context.Context, call func(session mcpSession) error) error {
	connection.mu.Lock()
	before := connection.session
	connection.mu.Unlock()
	session, err := connection.opened(ctx, nil)
	if err != nil {
		return err
	}
	err = call(*session)
	var refused *mcpStatusError
	if session.id == "" || !errors.As(err, &refused) ||
		refused.status != http.StatusNotFound && (refused.status != http.StatusBadRequest || session != before || !mcpSessionOver.MatchString(refused.snippet)) {
		return err
	}
	if session, err = connection.opened(ctx, session); err != nil {
		return err
	}
	return call(*session)
}

// mcpSessionOver is a refusal of the session itself, which comes before the call is
// looked at: "No valid session ID provided", "Session abc not found", "Server not
// initialized". A refusal that only mentions a session is the answer to the call.
var mcpSessionOver = regexp.MustCompile(`(?i)\b(no valid|no such|no active|invalid|unknown|missing|expired|stale)( or (missing|invalid|expired))?( mcp)?[ _-]session` +
	`|\bsession([ _-]?id)?( header)?[ :"']*([\w-]+["']? )?((is|was|has|been|does|already) )*(not found|not exist|not valid|no longer|expired|terminated|closed|ended|invalid|unknown|missing|required)\b` +
	`|\bserver not initialized\b`)

// opened is the session to use, a new one when there is none or it is the lost
// one.
func (connection *mcpConnection) opened(ctx context.Context, lost *mcpSession) (*mcpSession, error) {
	connection.mu.Lock()
	defer connection.mu.Unlock()
	if connection.closed {
		return nil, errMCPSessionsClosed
	}
	if connection.session != nil {
		if connection.session != lost {
			return connection.session, nil
		}
		// The server may have it still, whatever its answer said.
		connection.server.endSession(ctx, connection.node, connection.request, connection.endpoint, *lost)
		connection.session = nil
	}
	session, err := connection.server.openSession(ctx, connection.node, connection.request, connection.endpoint)
	if err != nil {
		return nil, err
	}
	connection.session = &session
	return connection.session, nil
}

// tools is the list of the server's tools, asked for once in a step.
func (connection *mcpConnection) tools(ctx context.Context) ([]mcpListedTool, error) {
	list := connection.lists.of(connection.key)
	list.mu.Lock()
	defer list.mu.Unlock()
	if list.tools != nil {
		return list.tools, nil
	}
	var listed []mcpListedTool
	err := connection.use(ctx, func(session mcpSession) error {
		var err error
		listed, err = connection.server.listSessionTools(ctx, connection.node, connection.request, connection.endpoint, session)
		return err
	})
	if err != nil {
		return nil, err
	}
	list.tools = listed
	return listed, nil
}

// close ends every session, and no other is opened. It also runs for a step that
// was cancelled, whose sessions a server would otherwise keep until they expire.
func (sessions *mcpSessions) close(ctx context.Context) {
	if sessions == nil {
		return
	}
	sessions.mu.Lock()
	open := sessions.open
	sessions.open, sessions.closed = nil, true
	sessions.mu.Unlock()
	var closing sync.WaitGroup
	for _, connection := range open {
		closing.Go(func() { connection.close(ctx) })
	}
	closing.Wait()
}

func (connection *mcpConnection) close(ctx context.Context) {
	connection.mu.Lock()
	session := connection.session
	connection.session, connection.closed = nil, true
	connection.mu.Unlock()
	if session != nil {
		connection.server.endSession(ctx, connection.node, connection.request, connection.endpoint, *session)
	}
}

// endSession tells the server that a session is over. A server that keeps none,
// or that does not let a client end one, is left as it is: nothing that the step
// did depends on the answer.
func (executor *MCPClientToolExecutor) endSession(ctx context.Context, ir workflow.IRNode, request engine.Request, endpoint string, session mcpSession) {
	if session.id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpCloseTimeout)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return
	}
	session.setHeaders(httpRequest.Header)
	if err := request.Authenticate(ctx, ir, httpRequest); err != nil {
		return
	}
	if response, err := awaiting.Do(executor.client, httpRequest); err == nil {
		_ = response.Body.Close()
	}
}

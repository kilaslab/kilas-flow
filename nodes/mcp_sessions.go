package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// mcpSessions are the sessions an agent's step holds with its MCP servers: one
// for each server and credential, used for every call, and for the list of its
// tools where an item names the server, and closed when the step ends. A server
// that is the same for every item was listed before, in a session of its own.
type mcpSessions struct {
	server *MCPClientToolExecutor

	mu   sync.Mutex
	open []*mcpConnection // the oldest first
}

const (
	// maxMCPSessions is how many servers a step is connected to at once. An item
	// that names one more closes the oldest, which is opened again when needed.
	maxMCPSessions = 32
	// mcpCloseTimeout is how long closing may hold the step up.
	mcpCloseTimeout = 3 * time.Second
)

func newMCPSessions(server *MCPClientToolExecutor) *mcpSessions {
	return &mcpSessions{server: server}
}

// mcpConnection is one server with one credential.
type mcpConnection struct {
	server   *MCPClientToolExecutor
	node     workflow.IRNode
	request  engine.Request
	endpoint string
	key      string

	mu      sync.Mutex
	session *mcpSession
	listed  []mcpListedTool
}

func (sessions *mcpSessions) to(ctx context.Context, node workflow.IRNode, request engine.Request, endpoint string) *mcpConnection {
	key, _ := json.Marshal([]any{endpoint, node.Credentials})
	sessions.mu.Lock()
	for _, connection := range sessions.open {
		if connection.key == string(key) {
			sessions.mu.Unlock()
			return connection
		}
	}
	connection := &mcpConnection{server: sessions.server, node: node, request: request, endpoint: endpoint, key: string(key)}
	sessions.open = append(sessions.open, connection)
	var oldest *mcpConnection
	if len(sessions.open) > maxMCPSessions {
		oldest = sessions.open[0]
		sessions.open = slices.Delete(sessions.open, 0, 1)
	}
	sessions.mu.Unlock()
	if oldest != nil {
		closeMCPConnections(ctx, oldest)
	}
	return connection
}

// use runs call in the connection's session, which the first use opens. A
// server may end a session at any time and then answers 404, or 400 as many do,
// without having done anything, so the call goes once more in a new one.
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
		refused.status != http.StatusNotFound && (refused.status != http.StatusBadRequest || session != before) {
		return err
	}
	if session, err = connection.opened(ctx, session); err != nil {
		return err
	}
	return call(*session)
}

// opened is the session to use, a new one when there is none or it is the lost
// one.
func (connection *mcpConnection) opened(ctx context.Context, lost *mcpSession) (*mcpSession, error) {
	connection.mu.Lock()
	defer connection.mu.Unlock()
	if connection.session != nil && connection.session != lost {
		return connection.session, nil
	}
	connection.session = nil
	session, err := connection.server.openSession(ctx, connection.node, connection.request, connection.endpoint)
	if err != nil {
		return nil, err
	}
	connection.session = &session
	return connection.session, nil
}

// tools is the list of the server's tools, asked for once.
func (connection *mcpConnection) tools(ctx context.Context) ([]mcpListedTool, error) {
	connection.mu.Lock()
	listed := connection.listed
	connection.mu.Unlock()
	if listed != nil {
		return listed, nil
	}
	err := connection.use(ctx, func(session mcpSession) error {
		var err error
		listed, err = connection.server.listSessionTools(ctx, connection.node, connection.request, connection.endpoint, session)
		return err
	})
	if err != nil {
		return nil, err
	}
	connection.mu.Lock()
	connection.listed = listed
	connection.mu.Unlock()
	return listed, nil
}

// close ends every session. It also runs for a step that was cancelled, whose
// sessions a server would otherwise keep until they expire.
func (sessions *mcpSessions) close(ctx context.Context) {
	if sessions == nil {
		return
	}
	sessions.mu.Lock()
	open := sessions.open
	sessions.open = nil
	sessions.mu.Unlock()
	closeMCPConnections(ctx, open...)
}

func closeMCPConnections(ctx context.Context, connections ...*mcpConnection) {
	if len(connections) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpCloseTimeout)
	defer cancel()
	var closing sync.WaitGroup
	for _, connection := range connections {
		closing.Go(func() { connection.close(ctx) })
	}
	closing.Wait()
}

// close tells the server that the session is over. A server that keeps none, or
// that does not let a client end one, is left as it is: nothing that the step
// did depends on the answer.
func (connection *mcpConnection) close(ctx context.Context) {
	connection.mu.Lock()
	session := connection.session
	connection.session = nil
	connection.mu.Unlock()
	if session == nil || session.id == "" {
		return
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodDelete, connection.endpoint, nil)
	if err != nil {
		return
	}
	session.setHeaders(httpRequest.Header)
	if err := connection.request.Authenticate(ctx, connection.node, httpRequest); err != nil {
		return
	}
	if response, err := connection.server.client.Do(httpRequest); err == nil {
		_ = response.Body.Close()
	}
}

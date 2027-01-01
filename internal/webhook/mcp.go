package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/paced"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// An MCP Server Trigger's endpoint speaks the Model Context Protocol over the
// Streamable HTTP transport: each POST carries one JSON-RPC message and is
// answered with one JSON object.
//
// The endpoint is a webhook binding like any other, so it is published only
// while its workflow is active, under the opaque per-tenant route activation
// mints, behind the same rate limit, body limit and authentication. Only the
// answering differs: the handshake, ping and notifications are answered here,
// with no run, and tools/list and tools/call each queue one execution whose
// trigger builds the workflow's attached tools and answers. Building them in a run is what makes a published tool the
// agent's own tool — the same executors, the same outbound policy and the same
// credential scopes — and makes every call an execution on the record.

// MCPRequestKey is the key a run of an MCP Server Trigger finds its request
// under, in the trigger's input item.
const MCPRequestKey = "mcp"

// The two methods that run the workflow.
const (
	MCPMethodList = "tools/list"
	MCPMethodCall = "tools/call"
)

// MCPRequest is what one run of an MCP Server Trigger is asked to do.
type MCPRequest struct {
	Method    string         `json:"method"`
	Name      string         `json:"name,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

// MCPAnswer is what the trigger answers with: the body of the response its run
// publishes under engine.ResponseEventName.
type MCPAnswer struct {
	// Tools answers tools/list.
	Tools []mcp.Tool `json:"tools,omitempty"`
	// Result answers a tools/call to a tool that exists, whether it ran or
	// failed.
	Result *mcp.Result `json:"result,omitempty"`
	// UnknownTool answers a tools/call naming no attached tool, which the
	// protocol refuses as invalid params rather than as a failed tool.
	UnknownTool bool `json:"unknownTool,omitempty"`
}

// mcpServerInfo is how the endpoint introduces itself.
var mcpServerInfo = mcp.Info{Name: "kilasflow-workflow", Title: "KilasFlow workflow tools", Version: "1.0.0"}

// The errors a client is told, worded for a caller who is not the workflow's
// author: like a webhook's "Error in workflow", they name no node and carry no
// upstream text. Each is followed by the execution's id once there is one, for
// the owner to look the run up by. A tool that ran and failed is answered by
// the trigger itself, as nodes.MCPToolFailed, under the same rule.
var (
	errMCPWorkflowFailed  = errors.New("the workflow failed before it answered")
	errMCPNoAnswer        = errors.New("the workflow finished without answering")
	errMCPTimeout         = errors.New("the workflow did not answer before the response timeout")
	errMCPQueue           = errors.New("the workflow could not be queued")
	errMCPAnswerUnread    = errors.New("the workflow's answer could not be read")
	errMCPSucceededUnread = errors.New("the workflow succeeded, but its answer could not be read back. Do not call the tool again")
	errMCPTooDeep         = fmt.Errorf("the tool's arguments nest more than %d levels deep", maxBodyDepth)
)

// mcpAuthenticationFailed is the one refusal a caller whose credential an MCP
// endpoint did not accept is given, whatever the endpoint's mode.
const mcpAuthenticationFailed = "Authentication failed."

// serveMCP answers one request to an MCP Server Trigger's endpoint. It is
// reached after routing, the rate limit, CORS and authentication, and after
// the body was read within the body limit.
func (handler *Handler) serveMCP(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, delivery Delivery) {
	if r.Method != http.MethodPost {
		// GET opens a server-sent event stream in both of the protocol's HTTP
		// transports: the legacy one (n8n's MCP trigger before version 2) and
		// Streamable HTTP, where a server that offers no stream answers 405.
		// This one has nothing to push, so the answer is 405 with the reason,
		// which is also what tells a legacy client to move.
		handler.count(binding.TenantID, metrics.WebhookRefused)
		w.Header().Set("Allow", http.MethodPost)
		problem(w, http.StatusMethodNotAllowed, "This MCP endpoint speaks the Streamable HTTP transport: POST one JSON-RPC message to it. "+
			"The legacy HTTP+SSE transport is not supported.")
		return
	}
	// Listing the tools and calling one each queue a run, so a tenant at its
	// queue bound is refused here, as an HTTP 429 a client can back off on,
	// rather than as a JSON-RPC error. The handshake and notifications queue
	// nothing and are still answered.
	if queuesARun(delivery.RawBody) && !handler.admitNewRun(w, r, binding) {
		return
	}
	handler.count(binding.TenantID, metrics.WebhookAccepted)
	// What it says is there until its run is queued, which may answer for long.
	BodyOf(r).keep(nil)
	tools := &mcpTools{handler: handler, ctx: r.Context(), binding: binding, queued: BodyOf(r).Done}
	defer func() { tools.held.Close() }()
	answer, answered := mcp.NewServer(mcpServerInfo, tools).Answer(delivery.RawBody)
	if !answered {
		// A notification takes no answer, and Streamable HTTP acknowledges
		// one with 202 and no body.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if tools.held == nil {
		tools.held = handler.holdAnswer(len(answer))
	}
	if tools.held == nil {
		_, _ = timely{w}.Write(answer)
		return
	}
	tools.held.Keep(int64(cap(answer)))
	paced.Send(w, bytes.NewReader(answer), int64(len(answer)), tools.held)
}

// mcpTools is the workflow's tools as the MCP server sees them, for one HTTP
// request: each list or call is a run.
type mcpTools struct {
	handler *Handler
	ctx     context.Context
	binding repository.WebhookBinding
	// queued is called once the run has the request.
	queued func()
	// held is the memory of the run's answer, if that is large.
	held *runmemory.Account
}

var _ mcp.ToolLister = (*mcpTools)(nil)

// Tools implements mcp.Handler; listing goes through ListTools.
func (tools *mcpTools) Tools() []mcp.Tool {
	listed, _ := tools.ListTools()
	return listed
}

// run asks the workflow. The HTTP request is one message, so at most one answer
// is held.
func (tools *mcpTools) run(request MCPRequest) (mcpRun, error) {
	answer, err := tools.handler.runMCP(tools.ctx, tools.binding, request, tools.queued)
	if answer.held != nil {
		tools.held.Close()
		tools.held = answer.held
	}
	return answer, err
}

// ListTools runs the workflow to build its tools and list them.
func (tools *mcpTools) ListTools() ([]mcp.Tool, error) {
	answer, err := tools.run(MCPRequest{Method: MCPMethodList})
	if err != nil {
		return nil, err
	}
	return answer.Tools, nil
}

// Call runs the workflow to call one of its tools.
func (tools *mcpTools) Call(name string, arguments map[string]any) (mcp.Result, error) {
	answer, err := tools.run(MCPRequest{Method: MCPMethodCall, Name: name, Arguments: arguments})
	if err != nil {
		return mcp.Result{}, err
	}
	if answer.UnknownTool {
		return mcp.Result{}, mcp.ErrUnknownTool
	}
	if answer.Result == nil {
		return mcp.Result{}, answer.referenced(errMCPAnswerUnread)
	}
	return *answer.Result, nil
}

// mcpRun is a trigger's answer and the execution that gave it.
type mcpRun struct {
	MCPAnswer
	executionID string
	held        *runmemory.Account
}

// referenced adds the execution to an error the client is told, so the
// workflow's owner can find the run a client reports. The id is all it adds:
// it opens nothing without the owner's own access, and a webhook caller is
// already handed an execution id.
func (run mcpRun) referenced(err error) error {
	return mcpReferenced(err, run.executionID)
}

func mcpReferenced(err error, executionID string) error {
	if executionID == "" {
		return err
	}
	return fmt.Errorf("%w (reference: %s)", err, executionID)
}

// runMCP queues one execution of the trigger's workflow and waits for the
// trigger's answer. queued is called in between.
func (handler *Handler) runMCP(ctx context.Context, binding repository.WebhookBinding, request MCPRequest, queued func()) (mcpRun, error) {
	payload, err := json.Marshal(map[string]any{MCPRequestKey: request})
	if err != nil {
		return mcpRun{}, errMCPQueue
	}
	// Arguments nested near encoding/json's own limit encode, but the run
	// could never read them back; refuse them before a run is queued.
	if jsonDepth(payload) > maxBodyDepth {
		return mcpRun{}, errMCPTooDeep
	}
	record, err := handler.queueRun(ctx, binding, payload, nil)
	if err != nil {
		handler.logger.Error("an MCP request could not be queued",
			"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "error", err)
		return mcpRun{}, errMCPQueue
	}
	queued()
	response, held, err := handler.awaitMCPAnswer(ctx, binding, record)
	if err != nil {
		return mcpRun{held: held}, mcpReferenced(err, record.ID)
	}
	var answer MCPAnswer
	if err := json.Unmarshal([]byte(response.body), &answer); err != nil {
		return mcpRun{held: held}, mcpReferenced(errMCPAnswerUnread, record.ID)
	}
	return mcpRun{MCPAnswer: answer, executionID: record.ID, held: held}, nil
}

// awaitMCPAnswer waits for the trigger's answer the way awaitResponse waits for
// a Respond node's: the live event when this process has the broker, the
// answer recorded on the trigger's own run otherwise, bounded by the same
// response timeout.
func (handler *Handler) awaitMCPAnswer(ctx context.Context, binding repository.WebhookBinding, record execution.Record) (nodeResponse, *runmemory.Account, error) {
	var subscription *events.Subscription
	if handler.events != nil {
		subscription = handler.events.Subscribe(binding.TenantID, record.ID, 0)
		defer subscription.Close()
	}
	deadline := time.Now().Add(handler.limits.ResponseTimeout)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	tenant := repository.TenantScope{ID: binding.TenantID}
	defer Awaits(handler.runner, tenant, record.WorkflowID, record.ID, record.Status)()
	for {
		var stream <-chan events.Event
		if subscription != nil {
			stream = subscription.Events()
		}
		select {
		case event, open := <-stream:
			if !open {
				subscription = nil
				continue
			}
			if event.NodeID != "" && event.NodeID != binding.NodeID {
				continue
			}
			if response, found := responseFromEvent(event); found {
				return response, handler.holdAnswer(len(response.body)), nil
			}
			continue
		case <-ticker.C:
		case <-ctx.Done():
			return nodeResponse{}, nil, ctx.Err()
		}
		if status, err := handler.executionStatus(ctx, tenant, record.ID); err == nil && terminal(status) {
			finished, held, err := handler.finishedRun(ctx, tenant, record.ID, answerFrom{responses: true, first: true})
			if err != nil && status == execution.StatusSucceeded {
				return nodeResponse{}, nil, errMCPSucceededUnread
			}
			if err != nil {
				return nodeResponse{}, nil, errMCPAnswerUnread
			}
			if response, found := triggerResponse(finished.NodeRuns, binding.NodeID); found {
				return response, held, nil
			}
			if finished.Status != execution.StatusSucceeded {
				return nodeResponse{}, held, errMCPWorkflowFailed
			}
			return nodeResponse{}, held, errMCPNoAnswer
		}
		if time.Now().After(deadline) {
			return nodeResponse{}, nil, fmt.Errorf("%w (%s)", errMCPTimeout, handler.limits.ResponseTimeout)
		}
	}
}

// triggerResponse is the answer the trigger node itself recorded, and no other
// node's.
func triggerResponse(runs []execution.NodeRun, nodeID string) (nodeResponse, bool) {
	ordered := append([]execution.NodeRun(nil), runs...)
	sort.SliceStable(ordered, func(left, right int) bool { return ordered[left].Sequence < ordered[right].Sequence })
	for _, run := range ordered {
		if run.NodeID != nodeID || len(run.Response) == 0 {
			continue
		}
		if response, ok := parseResponse(run.Response); ok {
			return response, true
		}
	}
	return nodeResponse{}, false
}

// queuesARun reports whether one JSON-RPC message lists or calls the tools,
// the MCP methods that queue an execution. A notification (no id) is
// dropped without a run, so it is not refused either. A batch or a body that does not
// parse is left to the server, which refuses it.
func queuesARun(raw []byte) bool {
	var message struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
	}
	if json.Unmarshal(raw, &message) != nil {
		return false
	}
	if len(message.ID) == 0 || string(message.ID) == "null" {
		return false
	}
	return message.Method == "tools/list" || message.Method == "tools/call"
}

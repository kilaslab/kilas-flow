package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tools"
)

// ToolCaller lists and calls the tools a tenant's workflows publish:
// internal/tools' service.
type ToolCaller interface {
	List(ctx context.Context, tenant repository.TenantScope) ([]repository.ToolBinding, error)
	Call(ctx context.Context, tenant repository.TenantScope, name string, call tools.Call) (tools.Outcome, error)
	Outcome(ctx context.Context, tenant repository.TenantScope, executionID string) (tools.Outcome, error)
}

// Tools serves the host's agent: what its tenant's workflows can do, and doing
// it.
type Tools struct {
	caller      ToolCaller
	tenants     TenantResolver
	idempotency *idempotency.Service
	rateLimiter RateLimiter
}

// NewTools builds the handler. A nil caller answers 503.
func NewTools(caller ToolCaller, tenants TenantResolver) *Tools {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Tools{caller: caller, tenants: tenants}
}

// WithIdempotency enables replay on Idempotency-Key. Nil answers a request
// that carries the key with 503.
func (handler *Tools) WithIdempotency(service *idempotency.Service) *Tools {
	handler.idempotency = service
	return handler
}

// WithRateLimiter holds calls to the tenant's run allowance. A nil limiter is
// ignored.
func (handler *Tools) WithRateLimiter(limiter RateLimiter) *Tools {
	if limiter != nil {
		handler.rateLimiter = limiter
	}
	return handler
}

// Register mounts the tool operations.
func (handler *Tools) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-tools", Method: http.MethodGet, Path: "/tools",
		Summary: "List the tools the workspace's workflows publish", Tags: []string{"Tools"},
		Description: "Returns one entry for every Tool Trigger of an active workflow: the name to call, when to use it, and the JSON Schema of its input. " +
			"The three are what a model API takes as a tool definition, so a host can offer them to its own agent as they are.",
	}, handler.List)
	huma.Register(api, huma.Operation{
		OperationID: "call-tool", Method: http.MethodPost, Path: "/tools/{name}/call",
		Summary: "Call a tool", Tags: []string{"Tools"},
		Description: "Runs the active revision of the workflow that publishes the tool and waits for its answer. " +
			"Body.input is what the agent filled in, checked against the tool's schema before anything runs; a mismatch is refused with 422 and one error per field, under body.input. " +
			"Body.context is what the host itself knows about the call, such as who the agent is talking to: the workflow reads it apart from the input, so it can trust one and not the other. " +
			"The answer is what the first Respond to Webhook node sent, or else the first item of the last node that ran. " +
			"A call that has no answer within webhook.response_timeout is answered 202 with status running, and its workflow goes on. " +
			"Send Idempotency-Key to make a retry safe: the same key never runs the workflow twice, and sending it again is also how to ask a running call for its answer. " + idempotencyKeyDoc,
		// The documented responses beside the default: a call still running.
		Responses: map[string]*huma.Response{"202": {Description: "The workflow was started and has not answered yet."}},
	}, handler.Call)
}

// ToolResource is one published tool.
type ToolResource struct {
	Name         string            `json:"name" doc:"The name to call it by, unique in the workspace. Letters, numbers, underscores and dashes, at most 64."`
	Description  string            `json:"description" doc:"What it does and when to use it, as the workflow's author wrote it."`
	InputSchema  map[string]any    `json:"inputSchema" doc:"The JSON Schema of the call's input, always of type object."`
	WorkflowID   string            `json:"workflowId"`
	WorkflowName string            `json:"workflowName"`
	NodeID       string            `json:"nodeId" doc:"The Tool Trigger that publishes it."`
	Metadata     map[string]string `json:"metadata,omitempty" doc:"The workflow's host metadata, as set with the tenant key. Absent when the workflow carries none."`
}

// ToolListResource is every tool of a workspace.
type ToolListResource struct {
	Tools []ToolResource `json:"tools" doc:"The published tools, by name."`
}

type toolListOutput struct {
	Body ToolListResource
}

// List answers list-tools.
func (handler *Tools) List(ctx context.Context, _ *struct{}) (*toolListOutput, error) {
	if handler.caller == nil {
		return nil, handler.unavailable(ctx)
	}
	bindings, err := handler.caller.List(ctx, handler.tenants.Resolve(ctx))
	if err != nil {
		return nil, serverProblem(ctx, "could not list the workspace's tools", err)
	}
	listed := make([]ToolResource, 0, len(bindings))
	for _, binding := range bindings {
		listed = append(listed, ToolResource{
			Name: binding.Name, Description: binding.Description, InputSchema: binding.InputSchema,
			WorkflowID: binding.WorkflowID, WorkflowName: binding.WorkflowName, NodeID: binding.NodeID,
			Metadata: binding.Metadata,
		})
	}
	return &toolListOutput{Body: ToolListResource{Tools: listed}}, nil
}

type callToolInput struct {
	Name           string `path:"name" minLength:"1" maxLength:"64" doc:"The tool's name, as listed."`
	IdempotencyKey string `header:"Idempotency-Key" minLength:"1" maxLength:"255" pattern:"^[!-~]+$" doc:"1-255 printable ASCII characters. A retry carrying the same key and the same request never runs the workflow again: it is answered with what the first call has come to by now, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency."`
	Body           *struct {
		Input   map[string]any `json:"input,omitempty" doc:"What the agent filled in, matching the tool's inputSchema. The workflow reads it as $json.input."`
		Context map[string]any `json:"context,omitempty" doc:"What the host knows about the call and the agent did not choose, such as the customer it is talking to. Not checked; the workflow reads it as $json.context."`
	}
}

// ToolCallResource is what a call came to.
type ToolCallResource struct {
	Status      string `json:"status" enum:"succeeded,failed,running" doc:"succeeded with the result; failed when the workflow failed or was cancelled before it answered; running when it has not answered yet."`
	ExecutionID string `json:"executionId" doc:"The run behind the call."`
	Result      any    `json:"result,omitempty" doc:"The workflow's answer: any JSON value, or text when a Respond to Webhook node answered with text. Absent when it answered nothing."`
	Error       string `json:"error,omitempty" doc:"Set when the call failed. It is safe to show the agent and does not say what failed: the execution does."`
}

type callToolOutput struct {
	Status   int
	Replayed string `header:"Idempotent-Replayed" doc:"true when this response answers an earlier call with the same Idempotency-Key; absent on a first response."`
	Body     ToolCallResource
}

// Call answers call-tool.
func (handler *Tools) Call(ctx context.Context, input *callToolInput) (*callToolOutput, error) {
	if handler.caller == nil {
		return nil, handler.unavailable(ctx)
	}
	tenant := handler.tenants.Resolve(ctx)
	if handler.rateLimiter != nil {
		allowed, retryAfter, err := handler.rateLimiter.Allow(ctx, tenant.ID, ratelimit.BucketRun)
		if err != nil {
			return nil, serverProblem(ctx, "the run rate limiter could not be read", err)
		}
		if !allowed {
			return nil, rateLimitedProblem(retryAfter)
		}
	}
	var call tools.Call
	if input.Body != nil {
		call = tools.Call{Input: input.Body.Input, Context: input.Body.Context}
	}
	run := func(ctx context.Context) (idempotency.Response, error) {
		outcome, err := handler.caller.Call(ctx, tenant, input.Name, call)
		if err != nil {
			return idempotency.Response{}, err
		}
		resource := toolCallResource(outcome)
		// Only the run's identity is kept with the key. The answer may be a
		// customer's data, and a second copy of it would outlive
		// execution.retention; a replay reads it from the run.
		return idempotency.Response{
			Status: toolCallStatus(resource), Body: resource,
			Record: ToolCallResource{Status: resource.Status, ExecutionID: resource.ExecutionID, Error: resource.Error},
		}, nil
	}
	if input.IdempotencyKey == "" {
		response, err := run(ctx)
		if err != nil {
			return nil, handler.problem(ctx, input.Name, err)
		}
		return &callToolOutput{Status: response.Status, Body: response.Body.(ToolCallResource)}, nil
	}
	if handler.idempotency == nil {
		return nil, idempotencyUnavailable()
	}
	result, err := handler.idempotency.Do(ctx, tenant.ID, input.IdempotencyKey, idempotency.Request{
		Operation: "call-tool", Target: input.Name,
		Body: struct {
			Input   map[string]any `json:"input"`
			Context map[string]any `json:"context"`
		}{call.Input, call.Context},
	}, run)
	if err != nil {
		if problem, ok := idempotencyProblem(ctx, err); ok {
			return nil, problem
		}
		return nil, handler.problem(ctx, input.Name, err)
	}
	var resource ToolCallResource
	if err := result.Outcome.Decode(&resource); err != nil {
		return nil, serverProblem(ctx, "the recorded call could not be read", err)
	}
	if result.Replayed {
		outcome, err := handler.caller.Outcome(ctx, tenant, resource.ExecutionID)
		switch {
		case err == nil:
			resource = toolCallResource(outcome)
		case errors.Is(err, repository.ErrNotFound):
			// The run is past execution.retention, or its workflow keeps none:
			// what is left to say is how the first call ended.
		default:
			return nil, serverProblem(ctx, "the call's run could not be read", err)
		}
	}
	return &callToolOutput{Status: toolCallStatus(resource), Replayed: replayedHeader(result.Replayed), Body: resource}, nil
}

func toolCallResource(outcome tools.Outcome) ToolCallResource {
	return ToolCallResource{Status: outcome.Status, ExecutionID: outcome.ExecutionID, Result: outcome.Result, Error: outcome.Error}
}

func toolCallStatus(resource ToolCallResource) int {
	if resource.Status == tools.StatusRunning {
		return http.StatusAccepted
	}
	return http.StatusOK
}

func (handler *Tools) unavailable(ctx context.Context) error {
	return unavailableProblem(ctx, "workflow tools are not available on this instance",
		errors.New("no tool caller was wired at composition"))
}

// toolQueueRetryAfter is what the webhook boundary tells a sender whose
// workspace has too many runs waiting.
const toolQueueRetryAfter = 30 * time.Second

func (handler *Tools) problem(ctx context.Context, name string, err error) error {
	var invalid *tools.InputError
	if errors.As(err, &invalid) {
		problem := &huma.ErrorModel{
			Status: http.StatusUnprocessableEntity, Title: "Unprocessable Entity",
			Detail: "the input does not match the tool's schema",
		}
		for _, field := range invalid.Fields {
			problem.Errors = append(problem.Errors, &huma.ErrorDetail{Message: field.Message, Location: field.Location})
		}
		return problem
	}
	if errors.Is(err, repository.ErrNotFound) {
		return huma.Error404NotFound("no active workflow publishes a tool named " + name)
	}
	if tools.IsQueueFull(err) {
		return rateLimitedProblem(toolQueueRetryAfter)
	}
	return serverProblem(ctx, "the tool could not be called", err)
}

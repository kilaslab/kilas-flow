package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tools"
)

// ToolCaller lists and calls the tools a tenant's workflows publish:
// internal/tools' service.
type ToolCaller interface {
	List(ctx context.Context, tenant repository.TenantScope) ([]repository.ToolBinding, error)
	Start(ctx context.Context, tenant repository.TenantScope, name string, call tools.Call) (string, error)
	Await(ctx context.Context, tenant repository.TenantScope, executionID string) (tools.Outcome, error)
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
			"The answer is the body of the first Respond to Webhook node that ran; a workflow that ends without one succeeds with no result. " +
			"A call that has no answer within webhook.response_timeout, or 25 seconds if that is longer, is answered 202 with status running, and its workflow goes on. " +
			"Send Idempotency-Key to make a retry safe: the same key never runs the workflow twice, and sending it again waits for the first call's answer. " +
			"A repeat whose run is no longer kept is answered 410. " + monthlyLimitDoc + " " + idempotencyKeyDoc,
		// The documented responses beside the default: a call still running.
		Responses: map[string]*huma.Response{"202": {Description: "The workflow was started and has not answered yet."}},
	}, handler.Call)
}

// ToolResource is one published tool.
type ToolResource struct {
	Name         string            `json:"name" doc:"The name to call it by, unique in the workspace. Small letters, numbers and underscores, starting with a letter, at most 64."`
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
	IdempotencyKey string `header:"Idempotency-Key" minLength:"1" maxLength:"255" pattern:"^[!-~]+$" doc:"1-255 printable ASCII characters. A retry carrying the same key and the same request never runs the workflow again: it waits for the first call's answer, and is marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency."`
	Body           *struct {
		Input      map[string]any    `json:"input,omitempty" doc:"What the agent filled in, matching the tool's inputSchema. The workflow reads it as $json.input."`
		Context    map[string]any    `json:"context,omitempty" doc:"What the host knows about the call and the agent did not choose, such as the customer it is talking to. Not checked; the workflow reads it as $json.context."`
		CustomData map[string]string `json:"customData,omitempty" doc:"Labels for the run this call starts, such as the customer it is about: at most 10, with keys of 1 to 50 characters from A-Z, a-z, 0-9 and _, and values cut to 255 characters. They are the run's customData: the run history shows them and GET /executions filters by them. The workflow does not see them. Absent when there is nothing to say."`
	}
}

// ToolCallResource is what a call came to.
type ToolCallResource struct {
	Status      string `json:"status" enum:"succeeded,failed,running" doc:"succeeded with the result; failed when the workflow failed or was cancelled before it answered; running when it has not answered yet."`
	ExecutionID string `json:"executionId" doc:"The run behind the call."`
	Result      any    `json:"result,omitempty" doc:"The workflow's answer: any JSON value, or text when a Respond to Webhook node answered with text. Absent when no Respond to Webhook node answered."`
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
	var (
		call       tools.Call
		customData map[string]string
	)
	if input.Body != nil {
		call = tools.Call{Input: input.Body.Input, Context: input.Body.Context}
		if problem := startCustomDataProblem(input.Body.CustomData); problem != nil {
			return nil, problem
		}
		ctx = repository.WithStartCustomData(ctx, input.Body.CustomData)
		customData = input.Body.CustomData
	}
	executionID, replayed, err := handler.start(ctx, tenant, input, call, customData)
	if err != nil {
		return nil, err
	}
	outcome, err := handler.caller.Await(ctx, tenant, executionID)
	switch {
	case err == nil:
	case errors.Is(err, repository.ErrNotFound):
		// Past execution.retention, deleted, or a workflow that keeps no runs.
		// Saying "running" would have the host ask forever, and "succeeded"
		// would be a guess.
		return nil, huma.Error410Gone("the call ran as execution " + executionID + ", which is no longer kept, so its answer is not known")
	default:
		return nil, serverProblem(ctx, "the call's run could not be read; repeat the call with the same Idempotency-Key", err)
	}
	resource := ToolCallResource{Status: outcome.Status, ExecutionID: outcome.ExecutionID, Error: outcome.Error}
	if len(outcome.Result) > 0 {
		resource.Result = outcome.Result
	}
	return &callToolOutput{Status: toolCallStatus(resource), Replayed: replayedHeader(replayed), Body: resource}, nil
}

// toolCallRecord is what an idempotency key remembers of a call: the run, and
// never the answer. The answer may be a customer's data, and a second copy of
// it would outlive execution.retention.
type toolCallRecord struct {
	ExecutionID string `json:"executionId"`
}

// start queues the call's run, or finds the one an earlier request with the
// same key queued. Only the queueing is under the key: the wait after it is
// repeatable, and holding the key through it would lose the run to a crash.
func (handler *Tools) start(ctx context.Context, tenant repository.TenantScope, input *callToolInput, call tools.Call, customData map[string]string) (string, bool, error) {
	if input.IdempotencyKey == "" {
		executionID, err := handler.caller.Start(ctx, tenant, input.Name, call)
		if err != nil {
			return "", false, handler.problem(ctx, input.Name, err)
		}
		return executionID, false, nil
	}
	if handler.idempotency == nil {
		return "", false, idempotencyUnavailable()
	}
	respond := func(executionID string) idempotency.Response {
		return idempotency.Response{Status: http.StatusAccepted, Body: toolCallRecord{ExecutionID: executionID}}
	}
	result, err := handler.idempotency.Do(ctx, tenant.ID, input.IdempotencyKey, idempotency.Request{
		Operation: "call-tool", Target: input.Name,
		Body: struct {
			Input   map[string]any `json:"input"`
			Context map[string]any `json:"context"`
			// Left out when absent, so that a key from before the field was
			// there still names the same request.
			CustomData map[string]string `json:"customData,omitempty"`
		}{call.Input, call.Context, customData},
		Outcome: func(made any) (idempotency.Response, bool) {
			queued, ok := made.(execution.Record)
			return respond(queued.ID), ok
		},
	}, func(ctx context.Context) (idempotency.Response, error) {
		executionID, err := handler.caller.Start(ctx, tenant, input.Name, call)
		if err != nil {
			return idempotency.Response{}, err
		}
		return respond(executionID), nil
	})
	if err != nil {
		if problem, ok := idempotencyProblem(ctx, err); ok {
			return "", false, problem
		}
		return "", false, handler.problem(ctx, input.Name, err)
	}
	var record toolCallRecord
	if err := result.Outcome.Decode(&record); err != nil {
		return "", false, serverProblem(ctx, "the recorded call could not be read", err)
	}
	return record.ExecutionID, result.Replayed, nil
}

// startCustomDataProblem refuses custom data no run can carry, naming each key
// that is wrong, or answers nil.
func startCustomDataProblem(values map[string]string) error {
	problem := &huma.ErrorModel{
		Status: http.StatusUnprocessableEntity, Title: "Unprocessable Entity",
		Detail: "the customData cannot be saved on a run",
	}
	if len(values) > execution.MaxCustomDataEntries {
		problem.Errors = append(problem.Errors, &huma.ErrorDetail{
			Location: "body.customData",
			Message:  fmt.Sprintf("%d keys, and a run holds at most %d", len(values), execution.MaxCustomDataEntries),
		})
	} else {
		for _, key := range execution.SortedCustomDataKeys(values) {
			if message := execution.CustomDataKeyProblem(key); message != "" {
				problem.Errors = append(problem.Errors, &huma.ErrorDetail{Location: "body.customData", Message: message, Value: key})
			}
		}
	}
	if len(problem.Errors) == 0 {
		return nil
	}
	return problem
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
	if problem := monthlyLimitProblem(err); problem != nil {
		return problem
	}
	if tools.IsQueueFull(err) {
		return rateLimitedProblem(toolQueueRetryAfter)
	}
	return serverProblem(ctx, "the tool could not be called", err)
}

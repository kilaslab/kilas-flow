// Package tools runs a workflow as a tool of the host's own agent.
//
// A host that embeds KilasFlow has an AI agent of its own, and wants some of
// what it does to follow fixed steps: a registration, a status lookup. A
// workflow with a Tool Trigger is one such tool. The host lists its tenant's
// tools, offers them to its model beside its own, and calls the one the model
// picked by name; the workflow's answer is the tool's result.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/apischema"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// DefaultTimeout is how long a call waits for its answer when nothing is
// configured. It is the webhook boundary's own default.
const DefaultTimeout = 30 * time.Second

// The statuses a call is answered with.
const (
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusRunning   = "running"
)

// What a failed call says. It reaches an agent and may be read out to the
// host's customer, so, like an MCP Server Trigger's, it names no node and
// carries no upstream text. The run behind the execution id has the reason.
const (
	failedMessage    = "the workflow failed before it answered"
	cancelledMessage = "the workflow was cancelled before it answered"
)

// Runner queues one run of a tool. *engine.Service satisfies it.
type Runner interface {
	QueueTool(ctx context.Context, tenant repository.TenantScope, workflowID, versionID, triggerNodeID string, input json.RawMessage) (execution.Record, error)
	// AdmitWebhook refuses a tenant whose queue is full with
	// execution.ErrTenantQueueFull.
	AdmitWebhook(ctx context.Context, tenantID string) error
}

// Answers waits for what a run answers. *webhook.Answers satisfies it.
type Answers interface {
	Read(ctx context.Context, tenant repository.TenantScope, executionID string) (webhook.RunAnswer, error)
	Await(ctx context.Context, tenant repository.TenantScope, executionID string, timeout time.Duration) (webhook.RunAnswer, error)
}

// Service lists and calls the tools a tenant's active workflows publish.
type Service struct {
	store   repository.ToolRepository
	runner  Runner
	answers Answers
	timeout time.Duration
}

// NewService builds the service. A non-positive timeout is DefaultTimeout.
func NewService(store repository.ToolRepository, runner Runner, answers Answers, timeout time.Duration) *Service {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Service{store: store, runner: runner, answers: answers, timeout: timeout}
}

// Call is one call of a tool.
type Call struct {
	// Input is what the agent filled in. It is checked against the tool's
	// schema before anything runs.
	Input map[string]any
	// Context is what the host knows about the call and the agent did not
	// choose: who it is talking to, in which conversation. It is carried
	// through unchecked, apart from Input, so a workflow can tell the two
	// apart.
	Context map[string]any
}

// Outcome is what a call came to.
type Outcome struct {
	ExecutionID string
	// Status is StatusSucceeded, StatusFailed or StatusRunning. A running
	// call was started and has not answered yet.
	Status string
	// Result is the workflow's answer, set when Status is StatusSucceeded.
	Result any
	// Error says a failed call failed, in words safe to show an agent.
	Error string
}

// InputError refuses a call whose input does not match the tool's schema.
type InputError struct {
	Fields []apischema.FieldError
}

func (e *InputError) Error() string {
	messages := make([]string, 0, len(e.Fields))
	for _, field := range e.Fields {
		messages = append(messages, field.Location+": "+field.Message)
	}
	return "the tool's input does not match its schema: " + strings.Join(messages, "; ")
}

// List returns every tool the tenant's active workflows publish, by name.
func (service *Service) List(ctx context.Context, tenant repository.TenantScope) ([]repository.ToolBinding, error) {
	return service.store.Tools(ctx, tenant)
}

// Call runs a tool and waits for its answer.
//
// An error means nothing was queued, with one exception that is not returned
// as one: once the run exists, a call that cannot learn its outcome answers
// StatusRunning with the execution's id, because an error there would invite a
// second run of a workflow that may already have acted.
func (service *Service) Call(ctx context.Context, tenant repository.TenantScope, name string, call Call) (Outcome, error) {
	binding, err := service.store.Tool(ctx, tenant, name)
	if err != nil {
		return Outcome{}, err
	}
	input, extra := call.Input, call.Context
	if input == nil {
		input = map[string]any{}
	}
	if extra == nil {
		extra = map[string]any{}
	}
	schema, err := apischema.Compile(binding.InputSchema)
	if err != nil {
		return Outcome{}, fmt.Errorf("read the input schema of tool %q: %w", name, err)
	}
	if failures := schema.Validate("body.input", input); len(failures) > 0 {
		return Outcome{}, &InputError{Fields: failures}
	}
	payload, err := json.Marshal(map[string]any{"input": input, "context": extra})
	if err != nil {
		return Outcome{}, fmt.Errorf("encode the call of tool %q: %w", name, err)
	}
	if err := service.runner.AdmitWebhook(ctx, tenant.ID); err != nil {
		return Outcome{}, err
	}
	record, err := service.runner.QueueTool(ctx, tenant, binding.WorkflowID, binding.WorkflowVersionID, binding.NodeID, payload)
	if err != nil {
		return Outcome{}, err
	}
	answer, err := service.answers.Await(ctx, tenant, record.ID, service.timeout)
	if err != nil {
		return Outcome{ExecutionID: record.ID, Status: StatusRunning}, nil
	}
	return outcomeOf(record.ID, answer), nil
}

// Outcome reads what an earlier call has come to. A run that is no longer
// kept is reported with ErrNotFound.
func (service *Service) Outcome(ctx context.Context, tenant repository.TenantScope, executionID string) (Outcome, error) {
	answer, err := service.answers.Read(ctx, tenant, executionID)
	if err != nil {
		return Outcome{}, err
	}
	return outcomeOf(executionID, answer), nil
}

func outcomeOf(executionID string, answer webhook.RunAnswer) Outcome {
	outcome := Outcome{ExecutionID: executionID}
	switch {
	case answer.Responded:
		// The answer stands whatever the rest of the workflow does after it.
		outcome.Status, outcome.Result = StatusSucceeded, responseResult(answer)
	case answer.Status == execution.StatusSucceeded:
		outcome.Status = StatusSucceeded
		if len(answer.Items) > 0 {
			outcome.Result = answer.Items[0].JSON
		}
	case answer.Status == execution.StatusFailed:
		outcome.Status, outcome.Error = StatusFailed, failedMessage
	case answer.Status == execution.StatusCancelled:
		outcome.Status, outcome.Error = StatusFailed, cancelledMessage
	default:
		outcome.Status = StatusRunning
	}
	return outcome
}

// responseResult reads what a Respond to Webhook node answered: the value its
// JSON body holds, or the text itself when the body is not JSON. A file has no
// form an agent can be given, so it is no result.
func responseResult(answer webhook.RunAnswer) any {
	if answer.ResponseFile || strings.TrimSpace(answer.ResponseBody) == "" {
		return nil
	}
	var value any
	if err := json.Unmarshal([]byte(answer.ResponseBody), &value); err == nil {
		return value
	}
	return answer.ResponseBody
}

// IsQueueFull reports a call refused because the tenant has too many runs
// waiting.
func IsQueueFull(err error) bool { return errors.Is(err, execution.ErrTenantQueueFull) }

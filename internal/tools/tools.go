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

// MaxWait is the longest a call waits for its answer, whatever longer time is
// configured. HTTP clients and gateways commonly give up after 30 seconds, and
// a caller that gave up has learned nothing, not even the run's id.
const MaxWait = 25 * time.Second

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
	// AdmitMonth refuses a tenant that has used its runs for the month with an
	// *execution.MonthlyLimitError.
	AdmitMonth(ctx context.Context, tenantID string) error
}

// Answers waits for what a run answers. *webhook.Answers satisfies it.
type Answers interface {
	Await(ctx context.Context, tenant repository.TenantScope, executionID string, timeout time.Duration) (webhook.RunAnswer, error)
}

// Service lists and calls the tools a tenant's active workflows publish.
type Service struct {
	store   repository.ToolRepository
	runner  Runner
	answers Answers
	wait    time.Duration
}

// NewService builds the service. A call waits up to wait for its answer, and
// never past MaxWait; a non-positive wait is MaxWait.
func NewService(store repository.ToolRepository, runner Runner, answers Answers, wait time.Duration) *Service {
	if wait <= 0 || wait > MaxWait {
		wait = MaxWait
	}
	return &Service{store: store, runner: runner, answers: answers, wait: wait}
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
	// Result is the workflow's answer as JSON, set when Status is
	// StatusSucceeded and a Respond to Webhook node answered. It is kept as
	// the node wrote it: decoding it would round a long number.
	Result json.RawMessage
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

// Start checks a call and queues its run, and returns the run's id. Nothing is
// queued when it returns an error.
//
// It is apart from Await so a caller that makes calls idempotent can record the
// run the moment it exists. A record made only once the answer is in leaves the
// whole wait during which a crash, or a lease that ran out, lets a retry run
// the workflow again.
func (service *Service) Start(ctx context.Context, tenant repository.TenantScope, name string, call Call) (string, error) {
	input, extra := call.Input, call.Context
	if input == nil {
		input = map[string]any{}
	}
	if extra == nil {
		extra = map[string]any{}
	}
	payload, err := json.Marshal(map[string]any{"input": input, "context": extra})
	if err != nil {
		return "", fmt.Errorf("encode the call of tool %q: %w", name, err)
	}
	if err := service.runner.AdmitMonth(ctx, tenant.ID); err != nil {
		return "", err
	}
	if err := service.runner.AdmitWebhook(ctx, tenant.ID); err != nil {
		return "", err
	}
	// The workflow may be published again between reading the tool and queueing
	// the revision it named, which refuses that revision. The tool is still
	// there, at its new one.
	for attempt := 0; ; attempt++ {
		binding, err := service.store.Tool(ctx, tenant, name)
		if err != nil {
			return "", err
		}
		schema, err := apischema.Compile(binding.InputSchema)
		if err != nil {
			return "", fmt.Errorf("read the input schema of tool %q: %w", name, err)
		}
		if failures := schema.Validate("body.input", input); len(failures) > 0 {
			return "", &InputError{Fields: failures}
		}
		record, err := service.runner.QueueTool(ctx, tenant, binding.WorkflowID, binding.WorkflowVersionID, binding.NodeID, payload)
		if errors.Is(err, repository.ErrNotFound) && attempt == 0 {
			continue
		}
		return record.ID, err
	}
}

// Await waits for the answer of a run Start queued. A run that has not
// answered when the wait is over, or when the caller goes away, is
// StatusRunning; one that is no longer kept is ErrNotFound.
func (service *Service) Await(ctx context.Context, tenant repository.TenantScope, executionID string) (Outcome, error) {
	answer, err := service.answers.Await(ctx, tenant, executionID, service.wait)
	if err != nil {
		return Outcome{}, err
	}
	outcome := Outcome{ExecutionID: executionID}
	switch {
	case answer.Responded:
		// The answer stands whatever the rest of the workflow does after it.
		outcome.Status, outcome.Result = StatusSucceeded, resultOf(answer)
	case answer.Status == execution.StatusSucceeded:
		outcome.Status = StatusSucceeded
	case answer.Status == execution.StatusFailed:
		outcome.Status, outcome.Error = StatusFailed, failedMessage
	case answer.Status == execution.StatusCancelled:
		outcome.Status, outcome.Error = StatusFailed, cancelledMessage
	default:
		outcome.Status = StatusRunning
	}
	return outcome, nil
}

// resultOf reads what a Respond to Webhook node answered: its JSON body, or the
// text itself as a JSON string when the body is not JSON. A file has no form an
// agent can be given, so it is no result.
func resultOf(answer webhook.RunAnswer) json.RawMessage {
	body := strings.TrimSpace(answer.Body)
	if answer.File || body == "" {
		return nil
	}
	if json.Valid([]byte(body)) {
		return json.RawMessage(body)
	}
	text, _ := json.Marshal(answer.Body)
	return text
}

// IsQueueFull reports a call refused because the tenant has too many runs
// waiting.
func IsQueueFull(err error) bool { return errors.Is(err, execution.ErrTenantQueueFull) }

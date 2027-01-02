package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"
	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ExecutionController is the narrow runtime service surface exposed to HTTP.
// The concrete worker remains independent from routing and its storage layer.
type ExecutionController interface {
	ExecutionWaker
	Get(context.Context, repository.TenantScope, string) (execution.Record, error)
	Cancel(context.Context, repository.TenantScope, string) (execution.Record, error)
}

// ExecutionEvent is one standardized event as it appears on the live feed.
type ExecutionEvent struct {
	ID          uint64          `json:"id" doc:"Monotonic per execution; send back as Last-Event-ID to resume"`
	Type        string          `json:"type"`
	ExecutionID string          `json:"executionId"`
	WorkflowID  string          `json:"workflowId,omitempty"`
	Environment string          `json:"environment,omitempty" enum:"staging" doc:"staging for a run on the workflow's staging side. Absent for production"`
	NodeID      string          `json:"nodeId,omitempty"`
	Status      string          `json:"status,omitempty"`
	Sequence    int             `json:"sequence,omitempty"`
	RunIndex    *int            `json:"runIndex,omitempty" doc:"On node.completed and node.failed: which run of the node this is, counting from zero. The tries of one run have the same."`
	At          time.Time       `json:"at"`
	Data        json.RawMessage `json:"data,omitempty" doc:"Redacted, type-specific detail"`
	DataOmitted bool            `json:"dataOmitted,omitempty" doc:"The event had data that is not sent here. The run itself has it."`
}

// One Go type per event name.
//
// huma's SSE registration keys the `event:` field by the data's Go type, so
// distinct names need distinct types even though every event shares a shape.
// The payoff is an OpenAPI document that names each event explicitly instead
// of collapsing them into one opaque message.
type (
	ExecutionStartedEvent   ExecutionEvent
	ExecutionCompletedEvent ExecutionEvent
	ExecutionFailedEvent    ExecutionEvent
	ExecutionCancelledEvent ExecutionEvent
	ExecutionWaitingEvent   ExecutionEvent
	NodeStartedEvent        ExecutionEvent
	NodeOutputEvent         ExecutionEvent
	NodeCompletedEvent      ExecutionEvent
	NodeFailedEvent         ExecutionEvent
	WorkflowSavedEvent      ExecutionEvent
	WebhookResponseEvent    ExecutionEvent
	CodeConsoleEvent        ExecutionEvent
	AIModelStartedEvent     ExecutionEvent
	AIModelDeltaEvent       ExecutionEvent
	AIModelCompletedEvent   ExecutionEvent
	AIModelFailedEvent      ExecutionEvent
	AIToolStartedEvent      ExecutionEvent
	AIToolCompletedEvent    ExecutionEvent
	AIToolFailedEvent       ExecutionEvent
	AIToolWaitingEvent      ExecutionEvent
	AIToolProgressEvent     ExecutionEvent
	AIAgentCompletedEvent   ExecutionEvent
	AIAgentFailedEvent      ExecutionEvent
	OtherEvent              ExecutionEvent
)

// OtherEventName is the frame a name with no registration of its own goes out
// under. The event's own name stays in the payload's `type`, so a client that
// listens for it can still tell events apart, and nothing is sent unnamed.
const OtherEventName = "execution.event"

// typedEvent converts one event into the Go type bound to its name.
//
// Every events.Type needs a case here. huma looks the SSE `event:` name up by
// the data's Go type, so a type with no case is sent as an unnamed `message`
// frame — which every client ignores — and huma prints an "unknown event type"
// stack trace to stderr for each one. That is exactly how execution.failed went
// missing for a while: the frame reached the browser with no name, the editor
// never learned the run had failed, and the server log filled with traces.
func typedEvent(event ExecutionEvent, eventType events.Type) any {
	switch eventType {
	case events.ExecutionStarted:
		return ExecutionStartedEvent(event)
	case events.ExecutionCompleted:
		return ExecutionCompletedEvent(event)
	case events.ExecutionFailed:
		return ExecutionFailedEvent(event)
	case events.ExecutionCancelled:
		return ExecutionCancelledEvent(event)
	case engine.EventExecutionWaiting:
		return ExecutionWaitingEvent(event)
	case events.NodeStarted:
		return NodeStartedEvent(event)
	case events.NodeOutput:
		return NodeOutputEvent(event)
	case events.NodeCompleted:
		return NodeCompletedEvent(event)
	case events.NodeFailed:
		return NodeFailedEvent(event)
	case events.WorkflowSaved:
		return WorkflowSavedEvent(event)
	case events.Type(engine.ResponseEventName):
		return WebhookResponseEvent(event)
	case events.Type(engine.ConsoleEventName):
		return CodeConsoleEvent(event)
	case events.Type(ai.EventModelStarted):
		return AIModelStartedEvent(event)
	case events.Type(ai.EventModelDelta):
		return AIModelDeltaEvent(event)
	case events.Type(ai.EventModelCompleted):
		return AIModelCompletedEvent(event)
	case events.Type(ai.EventModelFailed):
		return AIModelFailedEvent(event)
	case events.Type(ai.EventToolStarted):
		return AIToolStartedEvent(event)
	case events.Type(ai.EventToolCompleted):
		return AIToolCompletedEvent(event)
	case events.Type(ai.EventToolFailed):
		return AIToolFailedEvent(event)
	case events.Type(ai.EventToolWaiting):
		return AIToolWaitingEvent(event)
	case events.Type(ai.EventToolProgress):
		return AIToolProgressEvent(event)
	case events.Type(ai.EventAgentCompleted):
		return AIAgentCompletedEvent(event)
	case events.Type(ai.EventAgentFailed):
		return AIAgentFailedEvent(event)
	default:
		return OtherEvent(event)
	}
}

// executionEventSchemas is the SSE registration's name-to-type map.
//
// It is one function rather than a literal inside Register so a test can read
// it: the defect this guards against is a name added to events.Type with no
// entry here, which no compiler and no other test would notice.
func executionEventSchemas() map[string]any {
	return map[string]any{
		string(events.ExecutionStarted):      ExecutionStartedEvent{},
		string(events.ExecutionCompleted):    ExecutionCompletedEvent{},
		string(events.ExecutionFailed):       ExecutionFailedEvent{},
		string(events.ExecutionCancelled):    ExecutionCancelledEvent{},
		string(engine.EventExecutionWaiting): ExecutionWaitingEvent{},
		string(events.NodeStarted):           NodeStartedEvent{},
		string(events.NodeOutput):            NodeOutputEvent{},
		string(events.NodeCompleted):         NodeCompletedEvent{},
		string(events.NodeFailed):            NodeFailedEvent{},
		string(events.WorkflowSaved):         WorkflowSavedEvent{},
		engine.ResponseEventName:             WebhookResponseEvent{},
		engine.ConsoleEventName:              CodeConsoleEvent{},
		string(ai.EventModelStarted):         AIModelStartedEvent{},
		string(ai.EventModelDelta):           AIModelDeltaEvent{},
		string(ai.EventModelCompleted):       AIModelCompletedEvent{},
		string(ai.EventModelFailed):          AIModelFailedEvent{},
		string(ai.EventToolStarted):          AIToolStartedEvent{},
		string(ai.EventToolCompleted):        AIToolCompletedEvent{},
		string(ai.EventToolFailed):           AIToolFailedEvent{},
		string(ai.EventToolWaiting):          AIToolWaitingEvent{},
		string(ai.EventToolProgress):         AIToolProgressEvent{},
		string(ai.EventAgentCompleted):       AIAgentCompletedEvent{},
		string(ai.EventAgentFailed):          AIAgentFailedEvent{},
		OtherEventName:                       OtherEvent{},
	}
}

type executionEventsInput struct {
	ID string `path:"id" minLength:"1" doc:"Execution identifier"`
	// LastEventID follows the SSE standard: a browser resends it automatically
	// on reconnect, so a dropped connection resumes instead of restarting.
	LastEventID string `header:"Last-Event-ID" doc:"Resume after this event ID"`
	From        uint64 `query:"from" doc:"Resume after this event ID when a header cannot be set"`
}

// Executions provides user-requested lifecycle controls for durable runs and
// the read-only execution history.
//
// Reads of persisted history go through the repository; only get and cancel
// need the live worker, because they observe or interrupt in-flight work.
type Executions struct {
	controller ExecutionController
	history    repository.ExecutionRepository
	events     *events.Broker
	tenants    TenantResolver
	// catalog is the node catalogue a retry compiles its revision against,
	// narrowed to the caller's tenant. Required for a retry, because a retry
	// runs a stored graph and only the catalogue answers whether this tenant
	// may still run it.
	catalog workflow.Catalog
	// binaries holds the files executions stored, for reading one back.
	// Optional: without it the binary operation answers 503.
	binaries binary.Store
	// workflows reads the revision an execution ran, so an evaluation can name
	// nodes the way the workflow's own expressions do. Optional: without it an
	// evaluation addresses nodes by the ids the trace shows. A confined
	// caller's retry reads the revision through it too, and is refused
	// without it.
	workflows WorkflowVersionReader
	// credentials reads the scope of each credential a confined caller's
	// retried revision attaches.
	credentials repository.CredentialRepository
	// rateLimiter spends a retry from the tenant's run allowance: a retry
	// queues a run, and a caller refused by `run` must not find a second door
	// here. Nil leaves retries unbounded, as it leaves runs.
	rateLimiter RateLimiter
	// api is the surface this handler registered on, kept so an operation
	// middleware can write the same RFC 9457 problem body every other
	// endpoint does. huma hands the API to Register and to nothing else, and a
	// hand-built body would be the one refusal in the API that a generated
	// client cannot parse.
	api huma.API
	// streams bounds how many event streams one tenant may hold open at once.
	// A stream is a held connection with a goroutine behind it, so without a
	// bound a single caller can pin an unbounded number of them by opening
	// streams for ids it knows exist.
	streams sync.Map
	// largeAnswers counts the answers for runs with much data that are under
	// way, by tenant.
	largeAnswers sync.Map
}

type executionPathInput struct {
	ID string `path:"id" minLength:"1" doc:"Execution identifier"`
}

type getExecutionInput struct {
	ID   string `path:"id" minLength:"1" doc:"Execution identifier"`
	Data bool   `query:"data" default:"true" doc:"false leaves out what the run and its steps took in and gave out, for a caller that waits for the run to end or wants its steps only"`
	// Read by answerLarge.
	MaxDataBytes int64 `query:"maxDataBytes" minimum:"0" doc:"At most this much data in the answer. If the run has more, inputs, outputs and other data of its steps are left out, the largest first, until the rest fits. omitted then says what is missing and how large it is. Without it the answer has everything."`
}

// executionOutliner reads a run without its data. It is optional: without it
// the data is read and left out here.
type executionOutliner interface {
	GetOutline(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
}

func (handler *Executions) read(ctx context.Context, input *getExecutionInput) (execution.Record, error) {
	tenant := handler.tenants.Resolve(ctx)
	if input.Data {
		return handler.controller.Get(ctx, tenant, input.ID)
	}
	if outliner, ok := handler.controller.(executionOutliner); ok {
		return outliner.GetOutline(ctx, tenant, input.ID)
	}
	record, err := handler.controller.Get(ctx, tenant, input.ID)
	return record.Outline(), err
}

type listExecutionsInput struct {
	WorkflowID string `query:"workflowId" doc:"Only list executions of this workflow"`
	// A caller that is held to one workflow is shown production's only.
	Environment string   `query:"environment" enum:"production,staging" doc:"Only list executions of this side of the workflows. Omit for both"`
	Status      []string `query:"status" doc:"Only list executions in these statuses"`
	Trigger     string   `query:"trigger" doc:"Only list executions started by this trigger"`
	// The two bounds are half-open — from the first, up to but not including
	// the second — so consecutive ranges neither overlap nor leave a gap, and
	// a caller filtering by calendar day sends that day's start and the next
	// day's start in its own time zone.
	StartedAfter  time.Time `query:"startedAfter" doc:"Only list executions that started at or after this RFC 3339 time"`
	StartedBefore time.Time `query:"startedBefore" doc:"Only list executions that started before this RFC 3339 time"`
	Limit         int       `query:"limit" minimum:"1" maximum:"100" doc:"Maximum executions to return (default 25)"`
	Cursor        string    `query:"cursor" doc:"Opaque cursor from a previous listing's nextCursor"`
	// CustomData matches what an Execution Data node saved on the run, the
	// way the workflow list's metadata filter matches host metadata.
	CustomData []string `query:"customData,explode" maxItems:"10" doc:"Keep only executions whose custom data matches: key=value for that exact value, or a bare key for any value. Repeat the parameter to require several (all must match). Keys and values compare exactly, case included."`
}

// Resolve completes the request once its parameters are read.
func (input *listExecutionsInput) Resolve(ctx huma.Context) (problems []error) {
	input.CustomData, problems = repeatedFilter(ctx, "customData", input.CustomData, 10)
	return problems
}

type executionListOutput struct {
	Body ExecutionListResource
}

// ExecutionSummary is the compact history row. It deliberately omits input,
// output, error, and the node-run trace: a list must not ship payloads the
// user has not asked to inspect.
type ExecutionSummary struct {
	ID                string            `json:"id"`
	WorkflowID        string            `json:"workflowId"`
	Environment       string            `json:"environment,omitempty" enum:"staging" doc:"staging for a run on the workflow's staging side. Absent for production"`
	WorkflowVersionID string            `json:"workflowVersionId"`
	Status            execution.Status  `json:"status"`
	Trigger           execution.Trigger `json:"trigger"`
	TriggerNodeID     string            `json:"triggerNodeId,omitempty" doc:"The trigger node this run started from, when one workflow declares several"`
	ParentExecutionID string            `json:"parentExecutionId,omitempty" doc:"The execution that called this one, for a sub-workflow run"`
	RetryOf           string            `json:"retryOf,omitempty" doc:"The execution this one retries. The identifier is kept after that execution is deleted, so it may name a run that no longer exists."`
	StartedAt         time.Time         `json:"startedAt"`
	FinishedAt        *time.Time        `json:"finishedAt,omitempty"`
	DurationMs        *int64            `json:"durationMs,omitempty" doc:"Wall-clock duration in milliseconds, once the execution has finished"`
	ActorKind         string            `json:"actorKind,omitempty" enum:"user,key,embed,workflow" doc:"Who queued this run: for a manual run or a retry, user for a signed-in person, key for an API key, embed for an embed session; workflow for a run another workflow started in the background. Absent for other trigger-started runs and runs queued before attribution."`
	ActorLabel        string            `json:"actorLabel,omitempty" doc:"Who queued this run, for a manual run or a retry: the email address, API key name, or embed display name, where one is known; for a run started in the background, the name of the workflow that started it. Absent for other trigger-started runs and runs queued before attribution."`
	ActorKeyID        string            `json:"actorKeyId,omitempty" doc:"Who queued this run, for a manual run or a retry: the identifier of the API key. Absent for trigger-started runs and runs queued before attribution."`
	ActorID           string            `json:"actorId,omitempty" doc:"Who queued this run, for a manual run or a retry: the host's identifier for an embed session's user, host-asserted and not verified; for a run started in the background, the execution that started it. Absent for other trigger-started runs and runs queued before attribution."`
	CustomData        map[string]string `json:"customData,omitempty" doc:"Key/value pairs saved on this run, such as a customer or order ID, by an Execution Data node or by the host that started it. Absent when none was saved."`
}

// ExecutionListResource is one page of execution history, newest first.
type ExecutionListResource struct {
	Items      []ExecutionSummary `json:"items"`
	NextCursor string             `json:"nextCursor,omitempty" doc:"Pass back as ?cursor= to read the next page"`
}

// NewExecutions constructs the execution control and history handler.
//
// The catalogue is passed for the one operation that queues work — a retry —
// because queueing a stored graph means compiling it under the caller's
// tenant's node visibility, the same question `run` answers.
func NewExecutions(controller ExecutionController, history repository.ExecutionRepository, broker *events.Broker, tenants TenantResolver, catalog workflow.Catalog) *Executions {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Executions{controller: controller, history: history, events: broker, tenants: tenants, catalog: catalog}
}

// Register wires execution history reads and the controls that need the live
// runtime service.
func (handler *Executions) Register(api huma.API) {
	handler.api = api
	huma.Register(api, huma.Operation{
		OperationID: "list-executions", Method: http.MethodGet, Path: "/executions",
		Summary: "List workflow executions", Description: "Returns one page of execution history, newest first.", Tags: []string{"Executions"},
	}, handler.List)
	huma.Register(api, huma.Operation{
		OperationID: "get-execution", Method: http.MethodGet, Path: "/executions/{id}",
		Summary: "Get a workflow execution", Description: "Returns durable execution state and its ordered node-run trace.", Tags: []string{"Executions"},
		// A run with much data is answered here, without being in memory whole.
		Middlewares: huma.Middlewares{handler.answerLarge},
	}, handler.Get)
	huma.Register(api, huma.Operation{
		OperationID: "get-execution-document", Method: http.MethodGet, Path: "/executions/{id}/document",
		Summary:     "Get the workflow document an execution ran",
		Description: "Returns the document the execution ran: the revision workflowVersionId names, or, for a run of an unsaved draft (draft: true), the draft itself, which no revision holds.",
		Tags:        []string{"Executions"},
	}, handler.Document)
	huma.Register(api, huma.Operation{
		OperationID: "cancel-execution", Method: http.MethodPost, Path: "/executions/{id}/cancel", DefaultStatus: http.StatusAccepted,
		Summary: "Cancel a workflow execution", Description: "Requests cancellation of queued or running work.", Tags: []string{"Executions"},
	}, handler.Cancel)
	huma.Register(api, huma.Operation{
		OperationID: "delete-execution", Method: http.MethodDelete, Path: "/executions/{id}", DefaultStatus: http.StatusNoContent,
		Summary: "Delete a finished execution",
		Description: "Permanently removes one execution with its node-run trace and the binary payloads it stored. " +
			"An execution that is still queued, running, being cancelled or waiting is refused with 409: cancel it " +
			"first. Only the tenant's own authority may delete — an embed session and a scoped API key are refused. " +
			"A retry of the deleted execution keeps naming it in retryOf.",
		Tags: []string{"Executions"},
	}, handler.Delete)
	huma.Register(api, huma.Operation{
		OperationID: "retry-execution", Method: http.MethodPost, Path: "/executions/{id}/retry", DefaultStatus: http.StatusCreated,
		Summary: "Retry a finished execution",
		Description: "Starts a new execution from a finished one's workflow, revision and input — the revision that ran, " +
			"not the workflow's newest, unless useCurrentRevision asks for the newest — under the trigger the original " +
			"ran under, so a retried webhook run is a webhook " +
			"run again; a retried sub-workflow run has no caller, so it runs as a manual one. The new execution names " +
			"the one it retries in retryOf. A retry is held to everything a run is: the run scope, the caller's own " +
			"workflow, the tenant's run rate limit, and the node catalogue as it stands now. An execution that is still " +
			"queued or running is refused with 409, and so is one " +
			"waiting on an approval: retrying it would run the same input beside itself. " +
			"A retry that counts towards the month is refused like any such run: " + monthlyLimitDoc,
		Tags: []string{"Executions"},
	}, handler.Retry)
	huma.Register(api, huma.Operation{
		OperationID: "reply-to-execution-chat", Method: http.MethodPost, Path: "/executions/{id}/chat-reply", DefaultStatus: http.StatusAccepted,
		Summary: "Answer a run's chat question from the editor",
		Description: "Answers the question a Respond to Chat node set to wait asked in a run the editor's test chat started, " +
			"as the public chat's next message in the session would: the reply becomes the waiting node's output, with the " +
			"text in chatInput, and the run is queued again. Only a manual run queued from the chat (not a retry) is " +
			"answered, and only in the session that started it: a signed-in member answers a member's run, and an " +
			"embed session with workflow:run answers a run of its own workflow that a session with the same actor id " +
			"started (403 otherwise, and for a session that names no actor). An API key answers none. A run that is " +
			"not waiting on the chat, whose wait expired, or whose question another reply answered first is refused with " +
			"409; the wait is consumed in one step, so of two racing replies one resumes the run. Text only: a reply " +
			"carries no files.",
		Tags: []string{"Executions"},
	}, handler.ChatReply)
	huma.Register(api, huma.Operation{
		OperationID: "eval-expression", Method: http.MethodPost, Path: "/executions/{id}/eval",
		Summary: "Evaluate an expression against an execution",
		Description: "Evaluates one expression against the node outputs an execution's trace already stores, under the " +
			"budget a node of that revision is given, and answers the value and its JSON shape. Nothing is written " +
			"and nothing runs: this reads what a field held while the workflow ran. With a nodeId the expression is " +
			"evaluated as that node's parameters were, against one item of one of its runs (run and item pick " +
			"them), so $json is the item the node received. The grammar is the one every " +
			"workflow document is already evaluated with, and $env is the runtime's allowlist rather than the " +
			"process environment.",
		Tags: []string{"Executions"},
	}, handler.EvalExpression)
	handler.registerBinary(api)

	operation := huma.Operation{
		OperationID: "stream-execution-events", Method: http.MethodGet, Path: "/executions/{id}/events",
		Summary: "Stream execution events",
		Description: "Live standardized event feed for one execution. Replays retained events after Last-Event-ID, " +
			"then streams until the execution reaches a terminal state. A run that has already finished answers " +
			"404 when its record is gone, and otherwise replays its outcome and closes.",
		Tags: []string{"Executions"},
		// The record is read before the stream opens, so an unknown or
		// another workflow's execution answers a real 404 rather than a 200
		// stream that never says anything. It has to be an operation
		// middleware: huma commits 200 for an SSE response before the handler
		// runs, so the handler itself can no longer choose a status.
		Middlewares: huma.Middlewares{handler.gateStreamRecord},
	}
	sse.Register(api, operation, executionEventSchemas(), handler.StreamEvents)
}

// streamRecordKey carries the record the gate read into the stream handler.
type streamRecordKey struct{}

// gateStreamRecord refuses a stream for an execution the caller cannot see.
//
// It runs before the SSE machinery commits a response, so a caller learns the
// truth with a status code instead of holding an open connection that emits
// nothing. Two cases are refused the same way: an execution that does not exist
// in this tenant, and one that belongs to a workflow an embed session was not
// granted. Both are 404, because "does not exist" is all an embed session has
// any business learning.
//
// A deployment with no durable history store keeps the previous behaviour and
// opens the stream anyway: the alternative is refusing every stream on an
// installation whose broker is wired but whose repository is not.
func (handler *Executions) gateStreamRecord(ctx huma.Context, next func(huma.Context)) {
	record, found := handler.streamRecord(ctx.Context(), ctx.Param("id"))
	if !found {
		// A store that cannot answer is not the same as a missing execution,
		// and only the second one is a 404.
		if handler.history == nil && handler.controller == nil {
			next(ctx)
			return
		}
		handler.refuseStream(ctx)
		return
	}
	if err := handler.ownsExecution(ctx.Context(), record); err != nil {
		handler.refuseStream(ctx)
		return
	}
	next(huma.WithValue(ctx, streamRecordKey{}, record))
}

// refuseStream answers a stream the caller may not open with the 404 problem
// body. The stream never opens either way; a body that could not be written,
// most often because the client already went away, is logged beside the
// request ID rather than dropped, since there is no response left to put the
// failure in.
func (handler *Executions) refuseStream(ctx huma.Context) {
	if err := huma.WriteErr(handler.api, ctx, http.StatusNotFound, "execution not found"); err != nil {
		slog.WarnContext(ctx.Context(), "writing a refused stream's problem body failed",
			slog.String("request_id", middleware.RequestIDFrom(ctx.Context())),
			slog.String("error", err.Error()),
		)
	}
}

// streamRecord reads the durable execution a stream would describe.
func (handler *Executions) streamRecord(ctx context.Context, executionID string) (execution.Record, bool) {
	if executionID == "" {
		return execution.Record{}, false
	}
	tenant := handler.tenants.Resolve(ctx)
	if handler.history != nil {
		record, err := headOf(ctx, handler.history, tenant, executionID)
		if err == nil {
			return record, true
		}
		if !errors.Is(err, repository.ErrNotFound) {
			return execution.Record{}, false
		}
	}
	if handler.controller != nil {
		record, err := handler.head(ctx, tenant, executionID)
		if err == nil {
			return record, true
		}
	}
	return execution.Record{}, false
}

// streamRecordFrom returns the record the gate read, if it ran.
func streamRecordFrom(ctx context.Context) (execution.Record, bool) {
	record, found := ctx.Value(streamRecordKey{}).(execution.Record)
	return record, found
}

// terminalEventType maps a finished execution's status to the event its stream
// ends on. It reports false for a run that has not finished.
func terminalEventType(status execution.Status) (events.Type, bool) {
	switch status {
	case execution.StatusSucceeded:
		return events.ExecutionCompleted, true
	case execution.StatusFailed:
		return events.ExecutionFailed, true
	case execution.StatusCancelled:
		return events.ExecutionCancelled, true
	default:
		return "", false
	}
}

// syntheticTerminal builds the event a stream ends on when the live feed has
// nothing left to replay.
//
// A finished execution whose events are gone — the process restarted, or the
// broker's bounded history aged out — would otherwise leave a subscriber
// waiting for a terminal frame that can never arrive. The durable record is the
// authority, so the frame is reconstructed from it rather than invented: the
// same status the record already reports over the REST API.
func syntheticTerminal(record execution.Record) (ExecutionEvent, bool) {
	eventType, terminal := terminalEventType(record.Status)
	if !terminal {
		return ExecutionEvent{}, false
	}
	at := record.StartedAt
	if record.FinishedAt != nil {
		at = *record.FinishedAt
	}
	detail := json.RawMessage(nil)
	if eventType == events.ExecutionFailed && len(record.Error) > 0 {
		// Redacted by the broker on publish; the same treatment here, because
		// a failure detail is the one place a credential-shaped value could
		// reach a browser.
		detail = execution.Redact(record.Error)
	}
	workflowID, environment := sideOf(record.WorkflowID)
	return ExecutionEvent{
		Type: string(eventType), ExecutionID: record.ID, WorkflowID: workflowID, Environment: environment,
		Status: string(record.Status), At: at, Data: detail,
	}, true
}

// StreamEvents serves the live feed for one execution.
//
// The subscription is opened before the terminal decision is made, so an event
// published in between is queued rather than missed — and everything the queue
// holds is already there when Subscribe returns, because the broker replays a
// stream's retained history synchronously.
//
// The record the gate read is what keeps a finished execution's stream from
// waiting forever. Without it a stream opened for a run whose events are gone —
// finished before a restart, or aged out of the broker's bounded history —
// emitted heartbeats until the client gave up, which is how a browser tab
// pinned a server connection per abandoned view.
func (handler *Executions) StreamEvents(ctx context.Context, input *executionEventsInput, send sse.Sender) {
	if handler.events == nil {
		_ = send.Comment("execution events are unavailable")
		return
	}
	record, gated := streamRecordFrom(ctx)
	if gated {
		if ok, done := handler.claimStream(ctx, record.TenantID); !ok {
			_ = send.Comment("too many executions are being watched at once")
			return
		} else {
			defer done()
		}
	}
	tenant := handler.tenants.Resolve(ctx)

	subscription := handler.events.Subscribe(tenant.ID, input.ID, resumeFrom(input))
	defer subscription.Close()

	// A comment immediately after connect flushes headers, so a client knows
	// the stream is open even before the first event.
	_ = send(sse.Message{Retry: 2000, Comment: "connected"})

	// lastSent is the newest id this stream has delivered — or the client's
	// resume point, before anything is sent. A reconstructed terminal frame is
	// numbered after it, so a client resuming from that frame resumes forward.
	lastSent := resumeFrom(input)
	sendEvent := func(event events.Event) error {
		message := sse.Message{IDString: sseEventID(uint64(event.ID)), Data: typedEvent(executionEventResource(event), event.Type)}
		if event.Type.Terminal() && (subscription.Lagged() || subscription.Truncated()) {
			// The frame that ends the stream is the one a client reads as "the
			// run is whole", so it carries the loss when there was one.
			message.Comment = lostEventsMarker + ": events before this frame were not delivered; the execution's node runs are the complete record"
		}
		if err := send(message); err != nil {
			return err
		}
		lastSent = max(lastSent, event.ID)
		return nil
	}

	// Everything the broker retained is already in the queue, so the replay is
	// delivered before the live loop starts.
	queued, open := drainQueued(subscription)
	for _, event := range queued {
		if err := sendEvent(event); err != nil {
			return
		}
		if event.Type.Terminal() {
			// Closing on a terminal event is what stops a browser from
			// reconnecting forever to a run that already finished.
			return
		}
	}
	if gated {
		// The replay held no terminal frame — the loop above returns the moment
		// it sends one, so reaching here means none was sent. For a finished run
		// that frame can never arrive from the feed: the durable record says the
		// execution is over, and a run that is over publishes nothing further.
		// The record therefore supplies it, reconstructed from the same status
		// the REST API reports.
		//
		// Gating this on an empty replay was the bug: a replay that kept earlier
		// frames but lost the terminal one — a dropped publication, a released
		// history — left the stream emitting heartbeats forever, which is the
		// held connection this endpoint exists not to hold.
		if terminal, ok := syntheticTerminal(record); ok {
			sendSyntheticTerminal(send, lastSent, terminal)
			return
		}
		// A run that waits publishes nothing either, until somebody answers it. After
		// a restart, or an hour without an event, its reader would be told nothing at all.
		if subscription.Blank() {
			if waiting, ok := handler.syntheticWaiting(ctx, tenant, record); ok {
				_ = send(sse.Message{
					// Without an id: the next event is numbered from the start again, and
					// a client that resumes after this frame has to get it.
					Comment: lostEventsMarker + ": the events before this frame were not retained; the execution's node runs are the complete record",
					Data:    ExecutionWaitingEvent(waiting),
				})
			}
		}
	}
	// released ends a stream the broker dropped: its history was released, or
	// the process is shutting down. A client watching a finished run still
	// needs its outcome, so it gets the same frame a run with no events left
	// would have produced, from a record read again because the run may have
	// ended since the stream opened.
	released := func() {
		if !gated {
			return
		}
		if latest, found := handler.streamRecord(ctx, input.ID); found {
			record = latest
		}
		if terminal, ok := syntheticTerminal(record); ok {
			sendSyntheticTerminal(send, lastSent, terminal)
		}
	}
	if !open {
		released()
		return
	}

	if gated {
		defer webhook.Awaits(handler.controller, tenant, record.WorkflowID, record.ID, record.Status)()
	}

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			// Proxies drop an idle connection; a comment keeps it open without
			// being visible to the client as an event.
			if err := send.Comment("heartbeat"); err != nil {
				return
			}
		case event, stillOpen := <-subscription.Events():
			if !stillOpen {
				released()
				return
			}
			if err := sendEvent(event); err != nil {
				return
			}
			if event.Type.Terminal() {
				return
			}
		}
	}
}

// drainQueued collects everything the broker replayed into a fresh
// subscription.
//
// Subscribe delivers the retained history synchronously, so a non-blocking read
// yields the replay and never a live event that has not happened yet. It
// reports whether the subscription is still open: a closed channel means the
// stream is over, not that the queue is empty.
func drainQueued(subscription *events.Subscription) ([]events.Event, bool) {
	queued := []events.Event{}
	for {
		select {
		case event, open := <-subscription.Events():
			if !open {
				return queued, false
			}
			queued = append(queued, event)
		default:
			return queued, true
		}
	}
}

// lostEventsMarker opens the SSE comment on a frame that ends a stream which
// did not deliver every event. A comment rather than a field keeps the event
// schema unchanged: browsers ignore it, and `exec trace` reads it into its
// `truncated` flag.
const lostEventsMarker = "truncated"

// sendSyntheticTerminal delivers the reconstructed terminal frame, numbered
// after lastSent.
//
// It used to take the client's resume point plus one, which put it behind
// frames the stream had already sent — id 1 after 64 replayed events — so a
// client resuming from it replayed the run from the start. A reconstructed
// frame always stands in for one the feed lost, so it carries the marker.
// sseEventID is the frame's `id:` field. Zero writes none, as the integer
// field huma deprecated in 2.41 did, so a stream's frames are numbered exactly
// as they were before the move to IDString.
func sseEventID(id uint64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}

// activeWaiter is the lookup of the open wait that holds an execution.
type activeWaiter interface {
	ActiveWait(context.Context, repository.TenantScope, string) (repository.Wait, error)
}

// syntheticWaiting builds the event a run published when it began to wait, from the
// wait that holds it. It reports false for a run that does not wait, or not any more.
func (handler *Executions) syntheticWaiting(ctx context.Context, tenant repository.TenantScope, record execution.Record) (ExecutionEvent, bool) {
	waiter, ok := handler.controller.(activeWaiter)
	if !ok || record.Status != execution.StatusWaiting {
		return ExecutionEvent{}, false
	}
	wait, err := waiter.ActiveWait(ctx, tenant, record.ID)
	if err != nil {
		return ExecutionEvent{}, false
	}
	detail := map[string]any{"nodeId": wait.NodeID, "mode": wait.Mode, "expiresAt": wait.ExpiresAt.UTC().Format(time.RFC3339)}
	// The node and the deadline alone, as the engine publishes it: never the link.
	if linker, ok := handler.controller.(waitingLinker); ok {
		if links, found := linker.WaitingLinks(ctx, tenant, record.ID); found && links.ResumeAt != nil &&
			wait.Mode != engine.WaitModeInterval && wait.Mode != engine.WaitModeUntil {
			detail["continuesAtLimit"] = true
		}
	}
	data, _ := json.Marshal(detail)
	return ExecutionEvent{
		Type: string(engine.EventExecutionWaiting), ExecutionID: record.ID, WorkflowID: record.WorkflowID,
		NodeID: wait.NodeID, Status: string(execution.StatusWaiting), At: wait.CreatedAt, Data: data,
	}, true
}

func sendSyntheticTerminal(send sse.Sender, lastSent uint64, terminal ExecutionEvent) {
	_ = send(sse.Message{
		IDString: sseEventID(lastSent + 1),
		Comment:  lostEventsMarker + ": the run's own outcome frame was not retained; this one is rebuilt from the execution record",
		Data:     typedEvent(terminal, events.Type(terminal.Type)),
	})
}

// maxStreamsPerTenant bounds how many event streams one tenant holds open.
//
// A stream is a held connection, a goroutine, and a broker subscription, and
// nothing else bounds them: the endpoint is reachable by any credential the
// tenant holds, so one client looping over execution ids could pin as many as
// it likes and starve everyone sharing the process.
const maxStreamsPerTenant = 32

// claimStream admits one stream per tenant up to the cap.
//
// The counter is never removed from the map. Deleting it on the way to zero
// races with a concurrent claim that already holds the pointer, and that claim
// would then increment a detached counter — resetting the cap for the rest of
// the process. One int32 per tenant the process has served is bounded by the
// number of tenants, which is the smaller problem.
func (handler *Executions) claimStream(ctx context.Context, tenantID string) (bool, func()) {
	key := tenantID
	if key == "" {
		key = handler.tenants.Resolve(ctx).ID
	}
	current, _ := handler.streams.LoadOrStore(key, new(int32))
	count, _ := current.(*int32)
	if count == nil {
		return true, func() {}
	}
	if atomic.AddInt32(count, 1) <= maxStreamsPerTenant {
		return true, func() { atomic.AddInt32(count, -1) }
	}
	atomic.AddInt32(count, -1)
	return false, func() {}
}

// resumeFrom prefers the standard SSE header and falls back to a query
// parameter for clients that cannot set request headers.
func resumeFrom(input *executionEventsInput) uint64 {
	if input.LastEventID != "" {
		if parsed, err := strconv.ParseUint(strings.TrimSpace(input.LastEventID), 10, 64); err == nil {
			return parsed
		}
	}
	return input.From
}

func executionEventResource(event events.Event) ExecutionEvent {
	if event.Type == events.WebhookResponse {
		event.Data = execution.RedactResponse(event.Data)
	}
	workflowID, environment := sideOf(event.WorkflowID)
	resource := ExecutionEvent{
		ID: event.ID, Type: string(event.Type), ExecutionID: event.ExecutionID,
		WorkflowID: workflowID, Environment: environment, NodeID: event.NodeID, Status: string(event.Status),
		Sequence: event.Sequence, At: event.At, Data: event.Data, DataOmitted: event.DataOmitted,
	}
	// Written out for the first run too, which is 0.
	if event.Type == events.NodeCompleted || event.Type == events.NodeFailed {
		run := event.RunIndex
		resource.RunIndex = &run
	}
	return resource
}

// sideOf is the workflow an id belongs to, and the environment an answer names
// beside it: nothing for production, so that a workflow which was never on
// staging looks the way it always has. The id of a staging side never leaves the
// server.
func sideOf(workflowID string) (string, string) {
	production, staging := workflow.ProductionID(workflowID)
	if staging {
		return production, repository.EnvironmentStaging
	}
	return production, ""
}

// List returns one page of tenant-scoped execution history.
func (handler *Executions) List(ctx context.Context, input *listExecutionsInput) (*executionListOutput, error) {
	if handler.history == nil {
		return nil, huma.Error503ServiceUnavailable("execution history unavailable")
	}
	filter := repository.ExecutionFilter{
		WorkflowID: input.WorkflowID, Environment: input.Environment, Limit: input.Limit, Cursor: input.Cursor,
		StartedAfter: input.StartedAfter, StartedBefore: input.StartedBefore,
	}
	if _, confined := boundWorkflow(ctx); confined {
		if input.Environment == repository.EnvironmentStaging {
			return &executionListOutput{Body: ExecutionListResource{Items: []ExecutionSummary{}}}, nil
		}
		// What may be shown is what may be opened: see ownsExecution.
		filter.Environment = repository.EnvironmentProduction
	}
	// A range that ends before it starts matches nothing by construction, and
	// an empty page would read as "no runs that day" rather than as a mistake.
	if !filter.StartedAfter.IsZero() && !filter.StartedBefore.IsZero() && !filter.StartedBefore.After(filter.StartedAfter) {
		// Located the way huma locates its own query failures; fieldProblem
		// is for body fields.
		const detail = "startedBefore must be later than startedAfter"
		return nil, &huma.ErrorModel{
			Status: http.StatusUnprocessableEntity, Title: http.StatusText(http.StatusUnprocessableEntity), Detail: detail,
			Errors: []*huma.ErrorDetail{{Message: detail, Location: "query.startedBefore"}},
		}
	}
	for _, status := range input.Status {
		parsed, ok := parseExecutionStatus(status)
		if !ok {
			return nil, huma.Error422UnprocessableEntity("unsupported execution status " + status)
		}
		filter.Statuses = append(filter.Statuses, parsed)
	}
	if input.Trigger != "" {
		trigger, ok := parseExecutionTrigger(input.Trigger)
		if !ok {
			return nil, huma.Error422UnprocessableEntity("unsupported execution trigger " + input.Trigger)
		}
		filter.Trigger = trigger
	}
	matches, err := customDataMatches(input.CustomData)
	if err != nil {
		return nil, err
	}
	filter.CustomData = matches

	tenant := handler.tenants.Resolve(ctx)
	if server, ok := handler.controller.(historyWriter); ok {
		server.CatchUp(ctx, tenant.ID)
	}
	page, err := handler.history.List(ctx, tenant, filter)
	// A cursor the client did not receive from this API is a bad request, not a
	// server fault, so it must not be reported as a 500.
	if errors.Is(err, repository.ErrInvalidCursor) {
		return nil, huma.Error400BadRequest("execution cursor is invalid")
	}
	if repository.IsInvalidCustomDataMatch(err) {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	if err != nil {
		return nil, serverProblem(ctx, "execution listing failed", err)
	}

	resource := ExecutionListResource{Items: make([]ExecutionSummary, 0, len(page.Records)), NextCursor: page.NextCursor}
	for _, record := range page.Records {
		resource.Items = append(resource.Items, executionSummaryResource(withoutForeignCaller(ctx, record)))
	}
	return &executionListOutput{Body: resource}, nil
}

// customDataMatches reads the customData query conditions: key=value for that
// exact value, or a bare key for any value. A condition that could never match
// a saved pair — a key no Execution Data node can save, or a value longer than
// a saved value can be — is refused rather than answered with an empty page.
func customDataMatches(conditions []string) ([]repository.CustomDataMatch, error) {
	if len(conditions) == 0 {
		return nil, nil
	}
	matches := make([]repository.CustomDataMatch, 0, len(conditions))
	problem := &huma.ErrorModel{Status: http.StatusUnprocessableEntity, Title: http.StatusText(http.StatusUnprocessableEntity)}
	for index, condition := range conditions {
		key, value, hasValue := strings.Cut(condition, "=")
		location := fmt.Sprintf("query.customData[%d]", index)
		if !execution.ValidCustomDataKey(key) {
			problem.Errors = append(problem.Errors, &huma.ErrorDetail{
				Message: fmt.Sprintf("custom data filter %q must be key=value or key, with a key of 1 to %d characters from A-Z, a-z, 0-9 and _",
					condition, execution.MaxCustomDataKeyLength),
				Location: location,
			})
			continue
		}
		if utf8.RuneCountInString(value) > execution.MaxCustomDataValueLength {
			problem.Errors = append(problem.Errors, &huma.ErrorDetail{
				Message:  fmt.Sprintf("custom data filter value of %q must not be longer than %d characters", key, execution.MaxCustomDataValueLength),
				Location: location,
			})
			continue
		}
		matches = append(matches, repository.CustomDataMatch{Key: key, Value: value, AnyValue: !hasValue})
	}
	if len(problem.Errors) > 0 {
		problem.Detail = problem.Errors[0].Message
		return nil, problem
	}
	return matches, nil
}

func parseExecutionStatus(value string) (execution.Status, bool) {
	switch status := execution.Status(value); status {
	case execution.StatusQueued, execution.StatusRunning, execution.StatusCancelling,
		execution.StatusWaiting,
		execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
		return status, true
	default:
		return "", false
	}
}

// parseExecutionTrigger accepts every trigger a run can be recorded with. A
// value the history can hold but this filter refused would leave those runs
// listed and yet impossible to filter for: hostEvent was that value until the
// embedded execution list (FEAT-t58m89) offered every trigger as a filter.
func parseExecutionTrigger(value string) (execution.Trigger, bool) {
	switch trigger := execution.Trigger(value); trigger {
	case execution.TriggerManual, execution.TriggerWebhook, execution.TriggerSchedule, execution.TriggerPoll,
		execution.TriggerQueue, execution.TriggerHostEvent, execution.TriggerTool, execution.TriggerSubworkflow:
		return trigger, true
	default:
		return "", false
	}
}

// ownsExecution confines an embed session to its own workflow's executions,
// and to the sub-workflow runs that workflow started.
//
// Which workflow an execution belongs to is only knowable by loading it, so
// this check cannot live in the routing middleware — it has to happen here,
// against the record. Without it, a session scoped to one workflow could read
// every execution in the tenant by guessing or enumerating IDs.
//
// A scoped API key bound to one workflow is held to the same rule. The routing
// gate narrows its listing to that workflow and refuses it every other
// workflow's routes, so without this an execution id was the one address that
// let it read, cancel or retry a run of a workflow it was never given.
//
// A request with neither is the internal dashboard, or the tenant's own key,
// and is unaffected.
//
// A sub-workflow execution belongs to a *different* workflow, so the plain
// comparison would hide it — leaving an embedded editor showing a parent that
// succeeded with an invisible child, and no way to see why it failed. A child
// whose ancestry reaches this session's own workflow is therefore readable:
// the session started that chain, and a chain a user can start but not inspect
// is worse than one they can read.
func (handler *Executions) ownsExecution(ctx context.Context, record execution.Record) error {
	bound, confined := boundWorkflow(ctx)
	if !confined || bound == record.WorkflowID {
		return nil
	}
	// Only a sub-workflow run has anywhere else to look.
	if record.ParentExecutionID != "" && handler.history != nil {
		ancestors, err := handler.history.Ancestry(ctx, handler.tenants.Resolve(ctx), record.ID)
		if err == nil {
			for _, ancestor := range ancestors {
				if ancestor.WorkflowID == bound {
					return nil
				}
			}
		}
	}
	// 404 rather than 403: an embed session has no business learning that
	// another workflow's execution exists.
	return huma.Error404NotFound("execution not found")
}

// withoutForeignCaller leaves out which workflow started a background run where
// the caller is held to one workflow: that the tenant has another, and what it
// is called, is not theirs to learn. The run itself says it was a workflow.
func withoutForeignCaller(ctx context.Context, record execution.Record) execution.Record {
	if _, confined := boundWorkflow(ctx); confined && record.ActorKind == repository.ActorKindWorkflow {
		record.ActorLabel, record.ActorID = "", ""
	}
	return record
}

// ownsExecutionToAct is ownsExecution for the calls that change or start
// something: retry, cancel and delete. A caller held to one workflow may act
// only on that workflow's own runs.
//
// The ancestry rule in ownsExecution exists so an embedded editor can read
// why a sub-workflow it started failed. It does not stretch to acting on that
// run: a retry of a sub-workflow run queues a fresh top-level run of the
// child's workflow (and with useCurrentRevision, of its latest saved
// revision), which is exactly the run POST /workflows/{child}/run refuses this
// caller. Cancel and delete would likewise reach another workflow's history.
// Like every other refusal here the answer is 404, so the call does not
// confirm the run exists.
func (handler *Executions) ownsExecutionToAct(ctx context.Context, record execution.Record) error {
	bound, confined := boundWorkflow(ctx)
	if !confined || bound == record.WorkflowID {
		return nil
	}
	return huma.Error404NotFound("execution not found")
}

// boundWorkflow reports the one workflow the caller is held to, and whether it
// is held to one at all: an embed session always is, a scoped API key only
// when it was minted for a single workflow.
func boundWorkflow(ctx context.Context) (string, bool) {
	if session, embedded := middleware.EmbedSessionFrom(ctx); embedded {
		return session.WorkflowID, true
	}
	if principal, found := auth.PrincipalFrom(ctx); found && principal.Kind == auth.KindAPIKey && principal.Scoped() && principal.WorkflowID != "" {
		return principal.WorkflowID, true
	}
	return "", false
}

// historyWriter writes down the runs it has answered, so that a caller who
// asks for its run next finds it (engine.Service).
type historyWriter interface {
	CatchUp(ctx context.Context, tenantID string)
}

// waitingLinker is the optional controller half that says how a waiting
// execution continues. Named so a test can hold the engine to it: an
// anonymous assertion that drifts from the engine's signature fails silently
// and every waiting execution loses its links.
type waitingLinker interface {
	WaitingLinks(context.Context, repository.TenantScope, string) (engine.ResumeLinks, bool)
}

// Get returns a tenant-scoped execution record, including its persisted trace.
func (handler *Executions) Get(ctx context.Context, input *getExecutionInput) (*executionOutput, error) {
	if handler.controller == nil {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	record, err := handler.read(ctx, input)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, huma.Error404NotFound("execution not found")
	}
	if err != nil {
		return nil, serverProblem(ctx, "execution lookup failed", err)
	}
	if err := handler.ownsExecution(ctx, record); err != nil {
		return nil, err
	}
	resource := executionResource(withoutForeignCaller(ctx, record))
	handler.addWaitingLinks(ctx, record, &resource)
	return &executionOutput{Body: resource}, nil
}

// addWaitingLinks has a waiting execution answer with how it continues: the
// resume link, the approval page when it waits on a decision, and the resume
// time when it waits on a timer. The lookup is optional so existing controller
// fakes keep compiling: without it the record simply carries no links.
func (handler *Executions) addWaitingLinks(ctx context.Context, record execution.Record, resource *ExecutionResource) {
	if record.Status == execution.StatusWaiting {
		// One lookup of the open wait per poll: its links, or the question a
		// Respond to Chat node asked.
		if linker, ok := handler.controller.(waitingLinker); ok {
			if links, found := linker.WaitingLinks(ctx, handler.tenants.Resolve(ctx), record.ID); found {
				// Either link answers the wait for whoever holds it, with no
				// session or key behind the call, and an embed session or a
				// scoped key may answer none (see the /resume arm of the
				// authority gate).
				if _, _, _, confined := confinedCaller(ctx); !confined {
					resource.ResumeURL = links.ResumeURL
					resource.ResumeMethod = links.ResumeMethod
					resource.ApprovalURL = links.ApprovalURL
				}
				resource.ResumeAt = links.ResumeAt
				resource.WaitingQuestion = links.Question
				if links.ChatWait {
					question := links.ChatMessage
					resource.WaitingChatMessage = &question
				}
			}
		}
	}
}

// ExecutionDocumentResource is the workflow document one execution ran.
type ExecutionDocumentResource struct {
	Document workflow.Document `json:"document" doc:"The document the execution ran"`
	Draft    bool              `json:"draft" doc:"True when the document is an unsaved draft the run was queued with, rather than a saved revision"`
}

type executionDocumentOutput struct {
	Body ExecutionDocumentResource
}

// Document returns the workflow document an execution ran.
//
// It exists for the run of an unsaved draft, whose graph is in no revision:
// without it an inspector would draw the revision recorded beside the run,
// which is a different graph. It answers for every execution, so a reader
// need not branch on which kind it has. The same ownership check as the
// execution itself, because the document is part of it.
func (handler *Executions) Document(ctx context.Context, input *executionPathInput) (*executionDocumentOutput, error) {
	if handler.controller == nil {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	record, err := handler.head(ctx, tenant, input.ID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, huma.Error404NotFound("execution not found")
	}
	if err != nil {
		return nil, serverProblem(ctx, "execution lookup failed", err)
	}
	if err := handler.ownsExecution(ctx, record); err != nil {
		return nil, err
	}
	document, err := handler.documentRan(ctx, tenant, record)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, huma.Error404NotFound("the document this execution ran no longer exists")
	}
	if err != nil {
		return nil, serverProblem(ctx, "execution document lookup failed", err)
	}
	return &executionDocumentOutput{Body: ExecutionDocumentResource{Document: document, Draft: record.Draft}}, nil
}

// Cancel persists a cancellation request and interrupts a local worker when
// that worker owns the execution.
func (handler *Executions) Cancel(ctx context.Context, input *executionPathInput) (*executionRequestOutput, error) {
	if handler.controller == nil {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	// Ownership is settled on a read before anything is cancelled. Checked
	// afterwards, as it was, a caller held to one workflow stopped another
	// workflow's run and was only then told the run did not exist.
	current, err := handler.head(ctx, tenant, input.ID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, huma.Error404NotFound("execution not found")
	}
	if err != nil {
		return nil, serverProblem(ctx, "execution cancellation failed", err)
	}
	if err := handler.ownsExecutionToAct(ctx, current); err != nil {
		return nil, err
	}
	record, err := handler.controller.Cancel(ctx, tenant, input.ID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, huma.Error404NotFound("execution not found")
	}
	if err != nil {
		return nil, serverProblem(ctx, "execution cancellation failed", err)
	}
	return &executionRequestOutput{Status: http.StatusAccepted, Body: executionRequestResource(record)}, nil
}

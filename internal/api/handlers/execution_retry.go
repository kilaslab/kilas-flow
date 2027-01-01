package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// This file holds the two operations that act on one execution's trace: the
// retry that starts it again, and the read-only evaluator that answers what a
// field held while it ran.

// retryExecutionOutput is the new run. It is 201 because a durable execution
// exists as a result of the call, and it carries the whole resource so a caller
// does not have to read the new id back before it can watch the run.
type retryExecutionOutput struct {
	Status int `status:"201"`
	Body   ExecutionResource
}

// retryExecutionInput names the execution to retry and, optionally, which
// revision the retry runs. The body is optional so the call every existing
// client makes — no body at all — keeps meaning what it meant.
type retryExecutionInput struct {
	ID   string `path:"id" minLength:"1" doc:"Execution identifier"`
	Body *struct {
		UseCurrentRevision bool `json:"useCurrentRevision,omitempty" doc:"Run the workflow's newest revision instead of the one this execution ran: the retry to make after fixing the workflow. The original's trigger node must still exist there."`
	}
}

// Retry starts a new execution from a finished one's workflow, revision and
// input, under the trigger the original ran under.
//
// Retrying re-queues the revision the original ran rather than the workflow's
// newest one. Running the latest revision is a different operation — `run` —
// and answering a retry with it would report a run of a graph the caller never
// asked about, which is the one thing a retry must not do.
//
// useCurrentRevision is that other operation's revision with this one's input
// and trigger, asked for by name: the caller says which graph it wants, so
// nothing is reported that it did not ask about.
//
// A run that has not finished is refused with 409 rather than queued beside
// itself: two executions of one input racing each other is a duplicate side
// effect, and the caller's next move — wait, or cancel — is a decision only it
// can make.
//
// A retry is a run, and is held to what a run is held to at the moment it is
// asked for, not at the moment the original ran: the routing gate's run scope,
// the caller's tenant and its one workflow (ownsExecutionToAct: a sub-workflow
// run its own run started is readable to it, never retryable), the tenant's run
// allowance, a confined caller's document check on the revision that would
// execute, and the tenant's node catalogue. A workflow that has since been
// deleted, or a node type the tenant may no longer use, refuses the retry.
func (handler *Executions) Retry(ctx context.Context, input *retryExecutionInput) (*retryExecutionOutput, error) {
	if handler.controller == nil || handler.history == nil || handler.catalog == nil {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	// Spent before anything is read, as `run` spends it: a refused retry
	// tells the caller nothing about the execution it named.
	if handler.rateLimiter != nil {
		allowed, retryAfter, err := handler.rateLimiter.Allow(ctx, tenant.ID, ratelimit.BucketRun)
		if err != nil {
			return nil, serverProblem(ctx, "the run rate limiter could not be read", err)
		}
		if !allowed {
			return nil, rateLimitedProblem(retryAfter)
		}
	}
	options := repository.RetryOptions{
		CurrentRevision: input.Body != nil && input.Body.UseCurrentRevision,
		Test:            testRunsOnly(ctx),
	}
	record, done, err := handler.headAndInput(ctx, tenant, input.ID)
	if err != nil {
		return nil, executionLookupProblem(ctx, err)
	}
	defer done()
	if err := handler.ownsExecutionToAct(ctx, record); err != nil {
		return nil, err
	}
	if !finishedExecution(record.Status) {
		return nil, &huma.ErrorModel{
			Status: http.StatusConflict,
			Title:  "Conflict",
			Detail: "this execution is still " + string(record.Status) + ": wait for it to finish, or cancel it, before retrying",
		}
	}

	if err := handler.confinedRetryProblem(ctx, record, &options); err != nil {
		return nil, err
	}

	// The same queue path a manual run takes, with the revision named instead
	// of resolved: the graph is compiled under this tenant's catalogue and the
	// trigger node is checked against it before anything is queued, so a retry
	// is held to exactly the rules its first run was. It keeps its original's
	// trigger: a retried webhook run is a production run, and keeps the
	// workflow's static data as one. It records who asked for the retry, not
	// who queued the original.
	//
	// A retry of a run that started by itself is one of the month's runs, as it is
	// in the usage. A retry of a manual run is a manual run.
	month, limited := handler.controller.(monthAdmitter)
	if limited = limited && record.Trigger.CountsTowardsMonth(); limited {
		if err := month.AdmitMonth(ctx, tenant.ID); err != nil {
			return nil, monthlyLimitProblem(err)
		}
	}
	created, err := handler.queueRetry(audited(ctx, ""), tenant, record, options)
	if err != nil {
		return nil, handler.retryProblem(ctx, err)
	}
	if limited {
		month.NoteRunOfMonth(tenant.ID)
	}
	handler.controller.Wake()
	return &retryExecutionOutput{Status: http.StatusCreated, Body: executionResource(created)}, nil
}

// filesKeys is where the input of a run names the files its trigger was sent.
var filesKeys = map[string]string{
	nodes.ChatTriggerNodeType: chatfiles.Key,
	nodes.WebhookNodeType:     chatfiles.RequestKey,
	nodes.APIEndpointNodeType: chatfiles.RequestKey,
	nodes.FormTriggerNodeType: chatfiles.RequestKey,
}

// queueRetry queues the retry, with copies of the files that a chat message or
// a request brought.
//
// A stored file belongs to one execution, so the retry gets files of its own:
// deleting the original, by hand or by retention, then takes nothing from the
// retry, and deleting the retry leaves the original whole. Only a webhook run
// of the triggers in filesKeys names files this way, and a called workflow's run
// (see nodes.NamesCallFiles): others (Telegram, an MCP tool) take the sender's own
// fields as their item, and one of those under the same key is that sender's data,
// retried as it arrived.
func (handler *Executions) queueRetry(ctx context.Context, tenant repository.TenantScope, original execution.Record, options repository.RetryOptions) (execution.Record, error) {
	called := nodes.NamesCallFiles(string(original.Trigger), original.RetryOf)
	if original.Trigger != execution.TriggerWebhook && !called ||
		!chatfiles.Carried(original.Input, chatfiles.Key) && !chatfiles.Carried(original.Input, chatfiles.RequestKey) {
		return handler.history.QueueRetry(ctx, tenant, original, options, workflow.CatalogFor(handler.catalog, tenant.ID))
	}
	document, err := handler.history.RanDocument(ctx, tenant, original)
	if err != nil {
		return execution.Record{}, err
	}
	key := ""
	if index := slices.IndexFunc(document.Nodes, func(node workflow.Node) bool { return node.ID == original.TriggerNodeID }); index >= 0 {
		key = filesKeys[document.Nodes[index].Type]
		if called {
			key = ""
			if document.Nodes[index].Type == nodes.ExecuteWorkflowTriggerType {
				key = chatfiles.RequestKey
			}
		}
	}
	if key == "" || !chatfiles.Carried(original.Input, key) {
		return handler.history.QueueRetry(ctx, tenant, original, options, workflow.CatalogFor(handler.catalog, tenant.ID))
	}
	if handler.binaries == nil {
		return execution.Record{}, binary.ErrNotConfigured
	}
	var created execution.Record
	err = chatfiles.Queue(ctx, handler.binaries, tenant.ID,
		func(scope binary.Scope) (json.RawMessage, error) {
			from := binary.Scope{TenantID: original.TenantID, ExecutionID: original.ID}
			return chatfiles.Carry(handler.binaries, from, scope, original.Input, key)
		},
		func(executionID string, input json.RawMessage) (err error) {
			retried := original
			retried.Input, options.ExecutionID = input, executionID
			created, err = handler.history.QueueRetry(ctx, tenant, retried, options, workflow.CatalogFor(handler.catalog, tenant.ID))
			return err
		})
	return created, err
}

// finishedExecution reports whether a status is one no worker will act on again.
//
// The four that are not: queued and running are work in flight, cancelling is
// work being stopped, and waiting is parked on an approval or a timer the run
// will resume from. A retry of any of them would run the same input beside a
// copy of itself.
func finishedExecution(status execution.Status) bool {
	switch status {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
		return true
	default:
		return false
	}
}

// retryProblem maps a queue failure onto the problem the caller sees.
//
// The work a retry would do was already validated once, so a refusal here is
// about the workflow as it exists now: its revision compiled against this
// tenant's catalogue, and the trigger node it started from.
func (handler *Executions) retryProblem(ctx context.Context, err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return huma.Error404NotFound("the workflow this execution ran, or the revision of it, is no longer available")
	}
	var validation *workflow.ValidationErrors
	if errors.As(err, &validation) {
		return compileProblem(validation)
	}
	switch {
	case errors.Is(err, chatfiles.ErrGone):
		return huma.Error409Conflict("this execution started from a message or request with files, and they are no longer " +
			"in this server's binary storage, so it cannot be retried: send the message again")
	case errors.Is(err, binary.ErrTooLarge):
		return huma.Error409Conflict("this execution started from a message or request with a file larger than this server " +
			"now keeps (binary.max_bytes), so it cannot be retried")
	case errors.Is(err, binary.ErrNotConfigured):
		return huma.Error503ServiceUnavailable("this execution started from a message or request with files, and binary storage is not configured on this server")
	}
	return serverProblem(ctx, "workflow execution retry failed", err)
}

// evalExpressionInput is one expression, and the node, run and item whose
// parameters it stands in for.
type evalExpressionInput struct {
	ID   string `path:"id" minLength:"1" doc:"Execution identifier"`
	Body struct {
		Expression string `json:"expression" minLength:"1" maxLength:"4096" doc:"The expression to evaluate. A template carrying {{ }} delimiters is evaluated exactly as a document parameter is; without them the whole text is taken as the expression body."`
		NodeID     string `json:"nodeId,omitempty" doc:"The node whose parameters the expression stands in for: $json is an item the node received, $input its run's input, and every earlier node is read as it stood when that run started. Omit it to read the run through $node alone."`
		Run        *int   `json:"run,omitempty" minimum:"0" doc:"Which run of the node, counted from 0 as $runIndex counts them: a delivery the runner pruned is not a run. Defaults to the last run that received items. Needs nodeId."`
		Item       *int   `json:"item,omitempty" minimum:"0" doc:"Which item of that run's input is $json, counted from 0 as $itemIndex counts them. Defaults to 0. Needs nodeId."`
		Output     *int   `json:"output,omitempty" minimum:"0" doc:"Evaluate as a step connected to this output of the node, counted from 0, instead of as the node itself: $json is an item that run put out there. The step needs no run of its own and need not be in the workflow yet. Needs nodeId."`
	}
}

// EvalExpressionResource is one expression's answer: the value, and the JSON
// shape it had.
type EvalExpressionResource struct {
	Value json.RawMessage `json:"value" doc:"The evaluated result"`
	Type  string          `json:"type" enum:"string,number,boolean,array,object,null" doc:"The JSON shape the value has"`
}

type evalExpressionOutput struct {
	Body EvalExpressionResource
}

// EvalExpression evaluates one expression against an execution's stored trace.
//
// Nothing is written. This is the observe step of the create → validate → run →
// observe → patch loop, and it answers a question re-running cannot: what a
// field held at a node in the run that already happened, without changing the
// workflow or spending another run's side effects.
//
// The execution is loaded under the caller's tenant, so another tenant's id is
// a 404 like every other execution read, and an embed session is held to its
// own workflow by the same ownership rule.
func (handler *Executions) EvalExpression(ctx context.Context, input *evalExpressionInput) (*evalExpressionOutput, error) {
	if handler.controller == nil {
		return nil, huma.Error503ServiceUnavailable("execution runtime unavailable")
	}
	evaluator, ok := handler.controller.(ExecutionEvaluator)
	if !ok {
		return nil, huma.Error503ServiceUnavailable("expression evaluation unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	// Who may read the run is settled before all of its data is read.
	record, err := handler.head(ctx, tenant, input.ID)
	if err != nil {
		return nil, executionLookupProblem(ctx, err)
	}
	if err := handler.ownsExecution(ctx, record); err != nil {
		return nil, err
	}
	done := func() {}
	if reader, ok := handler.controller.(decodedReader); ok {
		if record, done, err = reader.GetDecoded(ctx, tenant, input.ID); err != nil {
			return nil, executionLookupProblem(ctx, err)
		}
	}

	// The revision the run was pinned to, so the names, settings and clock the
	// expression reads are the ones the run read.
	document := handler.ranDocument(ctx, record)

	result, err := evaluator.EvaluateExpression(ctx, record, document, input.Body.Expression, engine.ExpressionTarget{
		NodeID: input.Body.NodeID, Run: input.Body.Run, Item: input.Body.Item, Output: input.Body.Output, Done: done,
	})
	if err != nil {
		return nil, huma.Error422UnprocessableEntity("the expression could not be evaluated: " + err.Error())
	}
	return &evalExpressionOutput{Body: EvalExpressionResource{Value: result.Value, Type: result.Type}}, nil
}

// ExecutionEvaluator is the runtime's read-only expression surface.
//
// It is an optional interface rather than a member of ExecutionController so
// the fakes every existing execution test supplies keep compiling, exactly as
// the waiting-links lookup does: a runtime that cannot evaluate answers 503
// rather than evaluating under some other rule.
type ExecutionEvaluator interface {
	EvaluateExpression(context.Context, execution.Record, workflow.Document, string, engine.ExpressionTarget) (engine.ExpressionEvaluation, error)
}

// WorkflowVersionReader reads the revision an execution ran, and the workflow
// as it stands now for a retry that asks for its newest revision.
type WorkflowVersionReader interface {
	GetVersionByID(context.Context, repository.TenantScope, string, string) (workflow.Version, error)
	Get(context.Context, repository.TenantScope, string) (workflow.StoredWorkflow, error)
}

// WithWorkflowVersions attaches the revision reader the evaluator names nodes
// with. Without it an evaluation still runs, addressing nodes by the ids the
// trace itself shows.
func (handler *Executions) WithWorkflowVersions(workflows WorkflowVersionReader) *Executions {
	handler.workflows = workflows
	return handler
}

// WithRateLimiter spends retries from the tenant's run allowance. A nil
// limiter is ignored.
func (handler *Executions) WithRateLimiter(limiter RateLimiter) *Executions {
	if limiter != nil {
		handler.rateLimiter = limiter
	}
	return handler
}

// WithCredentials gives the handler the credential store a confined caller's
// retry is checked against.
func (handler *Executions) WithCredentials(store repository.CredentialRepository) *Executions {
	handler.credentials = store
	return handler
}

// confinedRetryProblem holds a retry by a confined caller to the same document
// check a run gets.
//
// A retry queues the revision the original ran, which need not be the latest
// one a run would check: an old revision attaching an unscoped credential — or,
// for a session, a credential outside its grant — would otherwise execute
// through this route with the tenant's authority. Without the revision reader
// the document cannot be read, so a confined caller is refused rather than let
// through unchecked.
//
// A chat reply asks it too, with no options: the rest of the run it resumes
// executes the revision the run began on.
//
// The check follows the revision the retry would execute, as a run's does: a
// retry on the current revision is checked against the workflow's latest
// document, the one `run` checks, and options then name that revision.
func (handler *Executions) confinedRetryProblem(ctx context.Context, record execution.Record, options *repository.RetryOptions) error {
	if _, _, caller, confined := confinedCaller(ctx); !confined {
		return nil
	} else if handler.workflows == nil {
		return huma.Error503ServiceUnavailable("workflow revisions unavailable: " + caller + " cannot run a stored revision here")
	}
	tenant := handler.tenants.Resolve(ctx)
	if options.CurrentRevision {
		stored, err := handler.workflows.Get(ctx, tenant, record.WorkflowID)
		if errors.Is(err, repository.ErrNotFound) {
			return huma.Error404NotFound("the workflow this execution ran no longer exists")
		}
		if err != nil {
			return serverProblem(ctx, "workflow lookup failed", err)
		}
		options.CheckedRevision = stored.LatestVersion.ID
		return confinedDocumentProblem(ctx, handler.credentials, tenant, stored.LatestVersion.Document)
	}
	document, err := handler.documentRan(ctx, tenant, record)
	if errors.Is(err, repository.ErrNotFound) {
		return huma.Error404NotFound("the revision this execution ran no longer exists")
	}
	if err != nil {
		return serverProblem(ctx, "execution revision lookup failed", err)
	}
	return confinedDocumentProblem(ctx, handler.credentials, tenant, document)
}

// documentRan reads the document an execution ran: the revision it is pinned
// to, or, for a run of an unsaved draft, the draft kept beside it.
//
// The draft case matters to every caller. A retry re-queues the draft, so the
// confinement check has to read the draft; an inspector draws and evaluates
// against the graph that ran, which for a draft run no revision holds.
func (handler *Executions) documentRan(ctx context.Context, tenant repository.TenantScope, record execution.Record) (workflow.Document, error) {
	if record.Draft {
		if handler.history == nil {
			return workflow.Document{}, errors.New("execution history is not configured")
		}
		return handler.history.RanDocument(ctx, tenant, record)
	}
	if handler.workflows == nil {
		return workflow.Document{}, errors.New("workflow revisions are not configured")
	}
	version, err := handler.workflows.GetVersionByID(ctx, tenant, record.WorkflowID, record.WorkflowVersionID)
	if err != nil {
		return workflow.Document{}, err
	}
	return version.Document, nil
}

// ranDocument reads the revision an execution was pinned to.
//
// A revision that cannot be read is not an error about the evaluation: the
// trace is the data under inspection, and a workflow whose revision is gone
// leaves its nodes addressable by id rather than making the run unreadable.
func (handler *Executions) ranDocument(ctx context.Context, record execution.Record) workflow.Document {
	if record.WorkflowVersionID == "" {
		return workflow.Document{}
	}
	document, err := handler.documentRan(ctx, handler.tenants.Resolve(ctx), record)
	if err != nil {
		return workflow.Document{}
	}
	return document
}

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/activation"
	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/endpointaddr"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// TenantResolver isolates the temporary standalone tenant from future auth or
// embed-session resolution.
type TenantResolver interface {
	Resolve(context.Context) repository.TenantScope
}

type defaultTenantResolver struct{}

func (defaultTenantResolver) Resolve(context.Context) repository.TenantScope {
	return repository.TenantScope{ID: repository.DefaultTenantID}
}

// Workflows provides the REST lifecycle surface over canonical workflow JSON.
type Workflows struct {
	workflows repository.WorkflowRepository
	// address names the API host in the endpoint addresses this handler gives.
	address    endpointaddr.Address
	executions repository.ExecutionRepository
	catalog    workflow.Catalog
	// triggers runs webhook registration around activation. Optional: without
	// it a workflow still activates and routes, it simply never tells a remote
	// service where to deliver.
	triggers TriggerCoordinator
	// advisor names the steps of a switched-on revision that cannot work.
	// Optional: without it an activation carries only its triggers' notices.
	advisor activation.Advisor
	tenants TenantResolver
	waker   ExecutionWaker
	// sessions drops a workflow's retained agent conversations on delete.
	// Optional: without it deletion still removes the workflow, and the
	// conversations age out under retention instead.
	sessions SessionForgetter
	// idempotency makes a retried run replay instead of queueing a second
	// execution. Optional: a nil service refuses a request that carries an
	// Idempotency-Key rather than running it unprotected.
	idempotency *idempotency.Service
	// credentials reads the scope of each credential a confined caller's
	// document attaches. Without it such a document is refused rather than
	// let through unchecked; see confinedDocumentProblem.
	credentials repository.CredentialRepository
	// code builds Go Code nodes for the validate operation only. Optional:
	// without it a dry run checks everything but compilation, as it did before.
	code CodeChecker
	// rateLimiter bounds how many runs one tenant may queue per minute.
	// Optional: nil leaves the run API unlimited, which is what every
	// deployment without the per-tenant limiter wired has always had.
	rateLimiter RateLimiter
	// triggerStatus knows how polling and consuming triggers are doing, and
	// consumersPerTenant is how many of the latter a workspace may have.
	// Optional: without it no trigger is listed.
	triggerStatus repository.TriggerStatusReader
	// listens are the windows in which a webhook trigger takes one test request.
	listens            repository.WebhookListenRepository
	canListen          func(nodeType string) bool
	consumersPerTenant int
}

// SessionForgetter drops a workflow's retained agent conversations. It is a
// one-method interface so the handler never depends on the memory store
// itself, only on the deletion it needs.
type SessionForgetter interface {
	ForgetWorkflow(tenantID, workflowID string)
}

// ExecutionWaker lets the lifecycle API notify idle runtime workers after it
// commits a new durable execution request.
type ExecutionWaker interface {
	Wake()
}

// WorkflowVersionResource is one persisted canonical document snapshot. It
// deliberately omits tenant ownership from the public response.
type WorkflowVersionResource struct {
	ID            string            `json:"id"`
	WorkflowID    string            `json:"workflowId"`
	Revision      int               `json:"revision"`
	SchemaVersion int               `json:"schemaVersion"`
	Document      workflow.Document `json:"document"`
	CreatedAt     time.Time         `json:"createdAt"`
}

// WorkflowResource is the authoritative workflow representation returned by
// create, get, update, activation, and deactivation operations.
type WorkflowResource struct {
	ID            string                   `json:"id"`
	Name          string                   `json:"name"`
	Active        bool                     `json:"active"`
	LatestVersion WorkflowVersionResource  `json:"latestVersion"`
	ActiveVersion *WorkflowVersionResource `json:"activeVersion,omitempty"`
	Metadata      map[string]string        `json:"metadata,omitempty" doc:"The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session."`
	CreatedAt     time.Time                `json:"createdAt"`
	UpdatedAt     time.Time                `json:"updatedAt"`
}

// WorkflowSummary is the compact list representation used by the dashboard.
type WorkflowSummary struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Active         bool      `json:"active"`
	LatestRevision int       `json:"latestRevision"`
	UpdatedAt      time.Time `json:"updatedAt"`
	// Tags is always an array, empty when the workflow has none, so a client
	// never has to tell an absent field from a null one.
	Tags []string `json:"tags" nullable:"false" doc:"The latest revision's tags, in the order they were written; empty when it has none"`
	// FailingTriggers is worth a mark in a list: such a workflow is active and
	// starts no runs.
	FailingTriggers int `json:"failingTriggers,omitempty" doc:"How many triggers of the active workflow do not work now, because a service refuses them or cannot be reached. Absent when there are none. GET /workflows/{id}/triggers says which and why."`
	// Metadata is the host's map. The one embed session the list is served
	// to, a workspace session, is not shown it, as no embed session is.
	Metadata map[string]string `json:"metadata,omitempty" doc:"The host's own key/value labels, as set with the tenant key. Absent when the workflow carries none, and always absent to an embed session."`
}

// ExecutionRequestResource reports the durable request created by a manual
// run or updated by a cancellation request.
type ExecutionRequestResource struct {
	ID                string            `json:"id"`
	WorkflowID        string            `json:"workflowId"`
	WorkflowVersionID string            `json:"workflowVersionId"`
	Status            execution.Status  `json:"status"`
	Trigger           execution.Trigger `json:"trigger"`
	// TriggerNodeID is the trigger this run starts from. It echoes the run
	// request's choice, so a client can tell which branch it queued without
	// reading the execution back; empty means every trigger runs.
	TriggerNodeID string `json:"triggerNodeId,omitempty"`
	// The partial-run and draft-run facts, echoed like the trigger choice.
	DestinationNodeID string          `json:"destinationNodeId,omitempty" doc:"The node this partial run stops at. Absent for a run of the whole graph."`
	DestinationMode   string          `json:"destinationMode,omitempty" enum:"inclusive,exclusive" doc:"Whether a partial run executes its destination node (inclusive) or only the nodes before it (exclusive)."`
	ReusedExecutionID string          `json:"reusedExecutionId,omitempty" doc:"The earlier manual run whose node outputs this partial run may reuse instead of executing those nodes again. Absent when there was none to build on."`
	Draft             bool            `json:"draft,omitempty" doc:"True when the run executes an unsaved draft rather than the revision workflowVersionId names."`
	Test              bool            `json:"test,omitempty" doc:"True when the run was queued as a test run."`
	Input             json.RawMessage `json:"input,omitempty"`
	CreatedAt         time.Time       `json:"createdAt"`
}

// WorkflowValidationIssue is attached to an RFC 9457 error detail's value so
// API clients can map compiler failures back to graph elements without parsing
// a human-readable message.
type WorkflowValidationIssue struct {
	Code         workflow.ErrorCode `json:"code"`
	NodeID       string             `json:"nodeId,omitempty"`
	ConnectionID string             `json:"connectionId,omitempty"`
}

// WorkflowDocumentInput is the editable, canonical document body. Its
// identity is deliberately absent: POST assigns it and PUT takes it from the
// path, so a request can never choose a workflow ID or contradict its URL.
type WorkflowDocumentInput struct {
	SchemaVersion int                        `json:"schemaVersion"`
	Name          string                     `json:"name"`
	Nodes         []workflow.Node            `json:"nodes"`
	Connections   []workflow.Connection      `json:"connections"`
	Settings      map[string]any             `json:"settings"`
	Tags          []string                   `json:"tags,omitempty" maxItems:"20" doc:"Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag="`
	PinData       map[string][]workflow.Item `json:"pinData,omitempty" doc:"Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them"`
	BaseVersionID string                     `json:"baseVersionId,omitempty" doc:"Latest version ID the editor saved from; a save from a stale revision is refused with 409"`
}

func (input WorkflowDocumentInput) document(id string) workflow.Document {
	return workflow.Document{
		ID:            id,
		SchemaVersion: input.SchemaVersion,
		Name:          input.Name,
		Nodes:         input.Nodes,
		Connections:   input.Connections,
		Settings:      input.Settings,
		Tags:          input.Tags,
		PinData:       input.PinData,
	}
}

type createWorkflowInput struct {
	// SkillsUsed is what the caller reported using to make this write. It is
	// recorded on the revision it creates.
	//
	// The header is the KilasFlow analogue of the n8n pack's skillsUsed
	// argument: it is how an installation learns which skills actually get
	// used, so it is read at the only boundary that has the request and stored
	// on the revision the call creates.
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates"`
	Body       workflowCreateInput
}

type workflowPathInput struct {
	ID string `path:"id" minLength:"1" doc:"Workflow identifier"`
}

// workflowWriteInput names a workflow for a write that leaves a publish event
// rather than a revision: activation and deactivation.
type workflowWriteInput struct {
	ID string `path:"id" minLength:"1" doc:"Workflow identifier"`
	// SkillsUsed is what the caller reported using to make this write,
	// recorded on the publish event an activation or a deactivation appends.
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends"`
}

// activateWorkflowInput is workflowWriteInput with the revision the caller
// looked at. The editor saves by itself while somebody types, so what is
// latest may be a draft nobody has finished.
type activateWorkflowInput struct {
	ID         string `path:"id" minLength:"1" doc:"Workflow identifier"`
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends"`
	IfMatch    string `header:"If-Match" doc:"The latest version ID you looked at; when a newer one exists, nothing is activated and the answer is 409"`
}

type workflowVersionPathInput struct {
	ID        string `path:"id" minLength:"1" doc:"Workflow identifier"`
	VersionID string `path:"versionId" minLength:"1" doc:"Workflow revision identifier"`
}

type workflowVersionOutput struct {
	Body WorkflowVersionResource
}

// WorkflowVersionSummaryResource is one row of a workflow's history listing. It
// deliberately omits the document: a listing exists to choose a revision, not
// to ship every graph the workflow has ever had.
type WorkflowVersionSummaryResource struct {
	ID            string    `json:"id"`
	WorkflowID    string    `json:"workflowId"`
	Revision      int       `json:"revision"`
	SchemaVersion int       `json:"schemaVersion"`
	Label         string    `json:"label,omitempty" doc:"What a person called this revision, when one was named"`
	CreatedBy     string    `json:"createdBy,omitempty" doc:"Who saved this revision, where the author is known"`
	ActorKind     string    `json:"actorKind,omitempty" enum:"user,key,embed" doc:"What kind of caller saved this revision: user for a signed-in person, key for an API key, embed for an embed session. Absent when the write predates attribution or arrived unauthenticated."`
	ActorLabel    string    `json:"actorLabel,omitempty" doc:"The actor's email address, API key name, or the display name a host gave its embed session's user, where one is known"`
	ActorKeyID    string    `json:"actorKeyId,omitempty" doc:"Identifier of the API key that saved this revision, so a reused key name still names the key that acted. Absent for a session."`
	ActorID       string    `json:"actorId,omitempty" doc:"The host's identifier for the user an embed session acted for, as the host asserted it when minting the session. Not verified by KilasFlow. Absent for every other kind."`
	ActorMeta     []string  `json:"actorMeta,omitempty" doc:"What the caller reported using to make the write, from the X-KilasFlow-Skills-Used header"`
	CreatedAt     time.Time `json:"createdAt"`
	Draft         bool      `json:"draft" doc:"True for the newest revision, the one an editor is working on"`
	Published     bool      `json:"published" doc:"True for the revision production traffic runs. Stated by the server so a client never infers publication by comparing identifiers."`
}

// WorkflowVersionListResource is one page of workflow history, newest first.
type WorkflowVersionListResource struct {
	Items      []WorkflowVersionSummaryResource `json:"items"`
	NextCursor string                           `json:"nextCursor,omitempty" doc:"Pass back as ?cursor= to read the next page"`
}

// WorkflowPublishEventResource is one entry of the publish audit trail.
type WorkflowPublishEventResource struct {
	WorkflowID string    `json:"workflowId"`
	VersionID  string    `json:"versionId" doc:"For a restore, the revision that was restored from"`
	Action     string    `json:"action" enum:"published,unpublished,restored,staged,unstaged" doc:"staged and unstaged are changes to the workflow's staging side, which leave production as it is"`
	Actor      string    `json:"actor,omitempty" doc:"Who acted, where the actor is known"`
	ActorKind  string    `json:"actorKind,omitempty" enum:"user,key,embed,workflow" doc:"What kind of caller acted: user for a signed-in person, key for an API key, embed for an embed session, workflow for a run of a workflow that activated or deactivated this one through the KilasFlow node (actorLabel names the workflow and execution). Absent when the publish predates attribution or arrived unauthenticated."`
	ActorLabel string    `json:"actorLabel,omitempty" doc:"The actor's email address, API key name, or the display name a host gave its embed session's user, where one is known"`
	ActorKeyID string    `json:"actorKeyId,omitempty" doc:"Identifier of the API key that acted. Absent for a session."`
	ActorID    string    `json:"actorId,omitempty" doc:"The host's identifier for the user an embed session acted for, as the host asserted it when minting the session. Not verified by KilasFlow. Absent for every other kind."`
	ActorMeta  []string  `json:"actorMeta,omitempty" doc:"What the caller reported using to make the write, from the X-KilasFlow-Skills-Used header"`
	Reason     string    `json:"reason,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
}

type listWorkflowVersionsInput struct {
	ID     string `path:"id" minLength:"1" doc:"Workflow identifier"`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" doc:"Maximum revisions to return (default 25)"`
	Cursor string `query:"cursor" doc:"Opaque cursor from a previous listing's nextCursor"`
}

type workflowVersionListOutput struct {
	Body WorkflowVersionListResource
}

type workflowPublishEventListOutput struct {
	Body []WorkflowPublishEventResource
}

// publishVersionInput carries the audit reason. The body is optional because a
// publish is meaningful without an explanation, and requiring one would only
// teach callers to send a placeholder.
type publishVersionInput struct {
	ID        string `path:"id" minLength:"1" doc:"Workflow identifier"`
	VersionID string `path:"versionId" minLength:"1" doc:"Workflow revision identifier"`
	// SkillsUsed is what the caller reported using to make this write. It is
	// recorded on the publish event either action appends, and a restore also
	// records it on the revision it creates.
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the publish event it appends and on the revision a restore creates"`
	Body       *struct {
		Reason string `json:"reason,omitempty" maxLength:"255" doc:"Why this revision was published or restored, recorded in the audit trail"`
	}
}

func (input publishVersionInput) reason() string {
	if input.Body == nil {
		return ""
	}
	return input.Body.Reason
}

type updateWorkflowInput struct {
	ID      string `path:"id" minLength:"1" doc:"Workflow identifier"`
	IfMatch string `header:"If-Match" doc:"Latest version ID the editor saved from; a save from a stale revision is refused with 409"`
	// SkillsUsed is what the caller reported using to make this write. It is
	// recorded on the revision it creates.
	SkillsUsed string `header:"X-KilasFlow-Skills-Used" doc:"Comma-separated names of the skills an agent used to make this call, recorded on the revision it creates"`
	Body       WorkflowDocumentInput
}

type runWorkflowInput struct {
	ID string `path:"id" minLength:"1" doc:"Workflow identifier"`
	// IdempotencyKey is the caller's retry key. Absent and empty are the same
	// thing to the framework, and both mean no idempotency.
	IdempotencyKey string `header:"Idempotency-Key" minLength:"1" maxLength:"255" pattern:"^[!-~]+$" doc:"1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency."`
	Body           *struct {
		Input json.RawMessage `json:"input,omitempty" doc:"The item the run starts with: a JSON object. Omit it, or send null, for an empty item."`
		// TriggerNodeID picks which trigger the run starts from. A workflow
		// that declares several — a webhook beside a nightly schedule is the
		// standard shape — fires only the one named here, with that trigger's
		// item shape. Empty runs every trigger, which is what a single-trigger
		// workflow has always done.
		TriggerNodeID string `json:"triggerNodeId,omitempty" doc:"Trigger node this manual run starts from. Omit to run every trigger, or with destinationNodeId and no input the one the last run started from."`
		// WorkflowVersionID pins the revision to run instead of the newest one,
		// so an agent can reproduce a run against the exact graph it was
		// reading. A version that is not this workflow's reads as 404.
		WorkflowVersionID string `json:"workflowVersionId,omitempty" doc:"Revision to run. Omit to run the workflow's latest revision."`
		// DestinationNodeID makes the run partial: the editor's "Execute
		// step". Only the named node and the nodes it needs run.
		DestinationNodeID string `json:"destinationNodeId,omitempty" doc:"Run only up to this node: the node and the nodes it needs. A node above it whose output from the workflow's last finished manual run still holds (nothing at or above that node changed since, and the run input is the same) is not executed again; its earlier output is fed and its node run reads reused. A pinned node feeds its pinned items. A run without an input, which null and {} are too, starts as that last run did: from its trigger, unless triggerNodeId names one, and with its input. A step after it may still be incomplete: only what the run gets to is checked. Omit to run the whole graph."`
		// DestinationMode says whether the destination itself runs.
		DestinationMode string `json:"destinationMode,omitempty" enum:"inclusive,exclusive" doc:"With destinationNodeId: inclusive (the default) runs the destination node; exclusive runs only the nodes before it."`
		// Test marks the run as a trial (FEAT-mh4e8g).
		Test bool `json:"test,omitempty" doc:"Mark the run as a test run. Every request a node pack makes for it carries X-KilasFlow-Execution-Test: true, expressions read $execution.test as true, and its retries and sub-workflow runs stay test runs, so a host API can answer without real side effects."`
	}
}

// runWorkflowDraftInput is a manual run of a document the caller sends, not of
// a saved revision: the editor's unsaved canvas.
type runWorkflowDraftInput struct {
	ID   string `path:"id" minLength:"1" doc:"Workflow identifier"`
	Body struct {
		Document          WorkflowDocumentInput `json:"document" doc:"The workflow document to run. It is validated and checked exactly as a save of it would be, and it is not saved: no revision is created. baseVersionId is ignored."`
		Input             json.RawMessage       `json:"input,omitempty" doc:"The item the run starts with: a JSON object. Omit it, or send null, for an empty item."`
		TriggerNodeID     string                `json:"triggerNodeId,omitempty" doc:"Trigger node this manual run starts from. Omit to run every trigger, or with destinationNodeId and no input the one the last run started from."`
		DestinationNodeID string                `json:"destinationNodeId,omitempty" doc:"Run only up to this node, as in the run of a saved revision."`
		DestinationMode   string                `json:"destinationMode,omitempty" enum:"inclusive,exclusive" doc:"With destinationNodeId: inclusive (the default) runs the destination node; exclusive runs only the nodes before it."`
		Test              bool                  `json:"test,omitempty" doc:"Mark the run as a test run, as in the run of a saved revision."`
	}
}

type workflowOutput struct {
	Body WorkflowResource
}

type createdWorkflowOutput struct {
	Status   int    `status:"201"`
	Location string `header:"Location"`
	Body     WorkflowResource
}

// listWorkflowsInput is one page request from the dashboard. The bounds match
// the repository's own clamp, so an out-of-range value is refused at the edge
// with a schema error rather than silently clamped behind the caller's back.
type listWorkflowsInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"500" doc:"Maximum workflows to return (default 100)"`
	Cursor string `query:"cursor" doc:"Opaque cursor from the previous page's X-Next-Cursor header"`
	Tag    string `query:"tag" maxLength:"255" doc:"Keep only workflows whose latest revision carries this tag; case is ignored"`
	// Metadata is repeated rather than comma-separated: a value may contain
	// a comma, and an exploded parameter never needs one escaped.
	Metadata []string `query:"metadata,explode" maxItems:"32" doc:"Keep only workflows whose host metadata matches: key=value for that exact value, or a bare key for any value. Repeat the parameter to require several (all must match). Keys and values compare exactly, case included."`
}

// Resolve completes the request once its parameters are read.
func (input *listWorkflowsInput) Resolve(ctx huma.Context) (problems []error) {
	input.Metadata, problems = repeatedFilter(ctx, "metadata", input.Metadata, 32)
	return problems
}

type workflowListOutput struct {
	// NextCursor is empty on the last page. It is a header rather than a body
	// field because the body is the bare array the dashboard has always read.
	NextCursor string `header:"X-Next-Cursor" doc:"Cursor for the next page; empty when there is none"`
	Body       []WorkflowSummary
}

type deletedWorkflowOutput struct {
	Status int `status:"204"`
}

type executionRequestOutput struct {
	Status int `status:"202"`
	Body   ExecutionRequestResource
}

// runWorkflowOutput is the manual run's response. It is a type of its own
// rather than executionRequestOutput because cancellation shares that type and
// has no idempotency key, so it must not advertise the replay header.
type runWorkflowOutput struct {
	Status int `status:"202"`
	// Replayed is empty on a first response, and huma omits an empty header, so
	// the marker is present exactly when the response came from a record.
	Replayed string `header:"Idempotent-Replayed" doc:"true when this response replays an earlier request with the same Idempotency-Key"`
	Body     ExecutionRequestResource
}

// ExecutionNodeRunResource is the externally inspectable trace of one node
// attempt. Payloads were already redacted at the repository boundary.
type ExecutionNodeRunResource struct {
	NodeID   string           `json:"nodeId"`
	Attempt  int              `json:"attempt" doc:"Which try of this run the row is, counting from one: a try that failed and was made again has a row of its own. A node that continues on failure is tried for each item, and the count goes on over all items of the run, so it can be higher than the node's maxTries."`
	RunIndex int              `json:"runIndex" doc:"The Nth time this node ran in the execution, counting from zero. Distinct from attempt, which counts retries of one run."`
	Sequence int              `json:"sequence"`
	Status   execution.Status `json:"status"`
	Input    json.RawMessage  `json:"input,omitempty"`
	Output   json.RawMessage  `json:"output,omitempty"`
	Error    json.RawMessage  `json:"error,omitempty"`
	// Response is the HTTP answer a Respond to Webhook node produced for a
	// waiting caller, persisted with the run so an inspector — or a boundary in
	// another process — can read what the caller received.
	Response json.RawMessage `json:"response,omitempty"`
	// Console is what the node's code printed, persisted with the run so an
	// execution read later, or from another process, still shows it.
	Console json.RawMessage `json:"console,omitempty" doc:"What a Code node's code printed: {lines: [{level, text, at}], truncated}. level is log, info, warn, error or debug; truncated is true when output past the node's console limit was dropped. Absent when the node printed nothing."`
	// AILog is the model and tool calls an AI node made, persisted with the
	// run. It is served wherever the run is, under the same authorization.
	AILog      *AICallLog `json:"aiLog,omitempty" doc:"The model and tool calls an AI node (an AI Agent, a chain, or a provider app node such as OpenAI) made during this run, in the order they started. Absent for a node that called no model. Sizes are bounded: a text field keeps its first 8 KiB, and a node run keeps at most 512 KiB of call payload and 1,000 calls. Secret values of the credentials the node resolved are replaced with [redacted]; request headers and binary data are never recorded."`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Omitted is set where maxDataBytes left a part of the run out.
	Omitted *OmittedNodeRunData `json:"omitted,omitempty" doc:"What was left out because of maxDataBytes, with the size of each in bytes. Absent when nothing was."`
}

// OmittedNodeRunData says how large the parts of a node run are that an answer
// leaves out.
type OmittedNodeRunData struct {
	Input    int64 `json:"input,omitempty"`
	Output   int64 `json:"output,omitempty"`
	Response int64 `json:"response,omitempty"`
	Console  int64 `json:"console,omitempty"`
	AILog    int64 `json:"aiLog,omitempty"`
}

// OmittedExecutionData is the same for the execution itself.
type OmittedExecutionData struct {
	Input  int64 `json:"input,omitempty"`
	Output int64 `json:"output,omitempty"`
}

// AICallLog is the call log of one node run.
type AICallLog struct {
	Entries        []AICall `json:"entries" doc:"The calls, in the order they started. A call names the call it happened inside with parentId."`
	DroppedEntries int      `json:"droppedEntries,omitempty" doc:"How many calls past the 1,000-call limit were made and not recorded."`
}

// AICall is one model call or one tool call of an AI node.
type AICall struct {
	ID               string          `json:"id"`
	ParentID         string          `json:"parentId,omitempty" doc:"The call this one happened inside: the model call that asked for a tool, or the tool call that made a model call of its own."`
	Kind             string          `json:"kind" enum:"model,tool"`
	Name             string          `json:"name" doc:"The model's name, or the tool's."`
	Source           string          `json:"source,omitempty" doc:"The name of the node that provides the tool."`
	Item             int             `json:"item" doc:"The index of the input item the call was made for."`
	Iteration        int             `json:"iteration,omitempty" doc:"The turn of the agent's loop the call belongs to, or the attempt of a chain's answer, counting from one."`
	Purpose          string          `json:"purpose,omitempty" enum:"step,answer,repair,summary" doc:"Why a model call was made: step is a turn of an agent's loop, answer asks for an item's answer, repair asks again because the answer did not match the output schema, summary shortens an agent's long conversation. Absent on a tool call and on a model call a tool made."`
	Status           string          `json:"status" enum:"running,waiting,completed,failed"`
	StartedAt        time.Time       `json:"startedAt"`
	DurationMs       *int64          `json:"durationMs,omitempty" doc:"How long the call took. Absent while it runs."`
	Messages         []AICallMessage `json:"messages,omitempty" doc:"The messages a model call added to the conversation. previousMessages earlier ones were sent too and are listed on the calls before this one."`
	PreviousMessages int             `json:"previousMessages,omitempty"`
	OmittedMessages  int             `json:"omittedMessages,omitempty" doc:"How many of this call's own messages were left out because they did not fit."`
	Response         *AICallMessage  `json:"response,omitempty" doc:"The model's answer."`
	Usage            *AICallUsage    `json:"usage,omitempty" doc:"Token counts, where the provider reported them."`
	FinishReason     string          `json:"finishReason,omitempty" doc:"Why the model stopped, as the provider named it."`
	Input            json.RawMessage `json:"input,omitempty" doc:"A tool call's arguments: the JSON the model sent, or a string when that text was not JSON or was cut."`
	Output           string          `json:"output,omitempty" doc:"What a tool returned."`
	Error            string          `json:"error,omitempty"`
	Truncated        map[string]int  `json:"truncated,omitempty" doc:"The fields that were cut, each with its original size in bytes. The key entry means the whole payload was left out because the node run's log was full."`
}

// AICallMessage is one conversation turn in a call log.
type AICallMessage struct {
	Role       string              `json:"role" enum:"system,user,assistant,tool"`
	Content    string              `json:"content,omitempty"`
	Reasoning  string              `json:"reasoning,omitempty" doc:"The thinking a reasoning model returned beside the turn."`
	ToolCalls  []AICallToolRequest `json:"toolCalls,omitempty" doc:"The tools an assistant turn asked to run."`
	ToolCallID string              `json:"toolCallId,omitempty"`
	Name       string              `json:"name,omitempty" doc:"The tool that produced a tool message."`
	Images     int                 `json:"images,omitempty" doc:"How many images travelled with the turn. Their contents are never recorded."`
	Truncated  map[string]int      `json:"truncated,omitempty" doc:"The fields that were cut, each with its original size in bytes."`
}

// AICallToolRequest is one tool a model asked to run.
type AICallToolRequest struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// AICallUsage is the token accounting of one model call.
type AICallUsage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
}

// aiCallLog decodes a stored call log for the API. The stored bytes are
// redacted again on the way out, as every other part of a node run is.
func aiCallLog(stored json.RawMessage) *AICallLog {
	if len(stored) == 0 {
		return nil
	}
	var log AICallLog
	if err := json.Unmarshal(execution.Redact(stored), &log); err != nil || len(log.Entries) == 0 {
		return nil
	}
	return &log
}

// ExecutionResource surfaces the durable execution state, result, structured
// error, and ordered node-run history through the REST API.
type ExecutionResource struct {
	ID                      string            `json:"id"`
	WorkflowID              string            `json:"workflowId"`
	Environment             string            `json:"environment,omitempty" enum:"staging" doc:"staging for a run on the workflow's staging side. Absent for production"`
	WorkflowVersionID       string            `json:"workflowVersionId"`
	Status                  execution.Status  `json:"status"`
	Trigger                 execution.Trigger `json:"trigger"`
	TriggerNodeID           string            `json:"triggerNodeId,omitempty" doc:"The trigger node this run started from, when one workflow declares several"`
	ParentExecutionID       string            `json:"parentExecutionId,omitempty" doc:"The execution that called this one, for a sub-workflow run"`
	RetryOf                 string            `json:"retryOf,omitempty" doc:"The execution this one retries. The identifier is kept after that execution is deleted, so it may name a run that no longer exists."`
	DestinationNodeID       string            `json:"destinationNodeId,omitempty" doc:"The node a partial manual run stopped at: only that node and what it needed ran. Absent for a run of the whole graph."`
	DestinationMode         string            `json:"destinationMode,omitempty" enum:"inclusive,exclusive" doc:"Whether a partial run executed its destination node (inclusive) or only the nodes before it (exclusive)."`
	ReusedExecutionID       string            `json:"reusedExecutionId,omitempty" doc:"The earlier manual run whose node outputs a partial run was allowed to reuse. A node run with status reused was fed from it."`
	Draft                   bool              `json:"draft,omitempty" doc:"True when the run executed an unsaved draft. workflowVersionId then names the revision that was the latest when it was queued; GET /executions/{id}/document returns the document that ran."`
	Test                    bool              `json:"test,omitempty" doc:"True for a test run: one queued with test, a retry of one, or a sub-workflow run one called. Node pack requests for it carried X-KilasFlow-Execution-Test: true."`
	Input                   json.RawMessage   `json:"input,omitempty"`
	Output                  json.RawMessage   `json:"output,omitempty"`
	Error                   json.RawMessage   `json:"error,omitempty"`
	StartedAt               time.Time         `json:"startedAt"`
	FinishedAt              *time.Time        `json:"finishedAt,omitempty"`
	CancellationRequestedAt *time.Time        `json:"cancellationRequestedAt,omitempty"`
	ActorKind               string            `json:"actorKind,omitempty" enum:"user,key,embed,workflow" doc:"Who queued this run: for a manual run or a retry, user for a signed-in person, key for an API key, embed for an embed session; workflow for a run another workflow started in the background. Absent for other trigger-started runs and runs queued before attribution."`
	ActorLabel              string            `json:"actorLabel,omitempty" doc:"Who queued this run, for a manual run or a retry: the email address, API key name, or embed display name, where one is known; for a run started in the background, the name of the workflow that started it. Absent for other trigger-started runs and runs queued before attribution."`
	ActorKeyID              string            `json:"actorKeyId,omitempty" doc:"Who queued this run, for a manual run or a retry: the identifier of the API key. Absent for trigger-started runs and runs queued before attribution."`
	ActorID                 string            `json:"actorId,omitempty" doc:"Who queued this run, for a manual run or a retry: the host's identifier for an embed session's user, host-asserted and not verified; for a run started in the background, the execution that started it. Absent for other trigger-started runs and runs queued before attribution."`
	// ResumeURL is the machine resume link for a waiting execution,
	// ApprovalURL its human page when it waits on an approval, and ResumeAt
	// when a timer wait continues on its own. All are present only while the
	// execution waits; any other status omits them, and so does an answer to
	// an embed session or a scoped key, which may answer no such wait.
	ResumeURL string `json:"resumeUrl,omitempty" doc:"The link a call resumes a waiting run with. Absent for an embed session and a scoped API key"`
	// ResumeMethod goes with ResumeURL, where that is no page.
	ResumeMethod string     `json:"resumeMethod,omitempty" enum:"POST,GET,PUT,PATCH,DELETE,ANY" doc:"The HTTP method that resumeUrl takes; ANY is each of the others. Absent where resumeUrl is, and where it is a page for a person"`
	ApprovalURL  string     `json:"approvalUrl,omitempty" doc:"The approval page, for a run waiting on an approval only. Absent for an embed session and a scoped API key"`
	ResumeAt     *time.Time `json:"resumeAt,omitempty" doc:"When a waiting run resumes on its own: a timer wait, or a chat question whose wait has a limit"`
	// WaitingChatMessage is the question a Respond to Chat node asked, while
	// the run waits for the chat's reply (POST /executions/{id}/chat-reply
	// answers it from the editor). A pointer, so an empty question is still
	// a chat wait.
	WaitingChatMessage *string                    `json:"waitingChatMessage,omitempty" doc:"The question a Respond to Chat node asked, for a run waiting on the chat's reply only"`
	WaitingQuestion    string                     `json:"waitingQuestion,omitempty" doc:"What a person is asked, for a run waiting on somebody's decision or reply: an agent's tool call that needs a yes, or a node that sent a message and waits for its answer. They answer on the page resumeUrl opens"`
	NodeRuns           []ExecutionNodeRunResource `json:"nodeRuns"`
	CustomData         map[string]string          `json:"customData,omitempty" doc:"Key/value pairs saved on this run, such as a customer or order ID, by an Execution Data node or by the host that started it: at most 10, keys of up to 50 characters, values of up to 255. Absent when none was saved."`
	// Omitted is set where maxDataBytes left the input or the output out.
	Omitted *OmittedExecutionData `json:"omitted,omitempty" doc:"What was left out because of maxDataBytes, with the size of each in bytes. Absent when nothing was."`
}

type executionOutput struct {
	Body ExecutionResource
}

// NewWorkflows constructs the lifecycle handler. Missing dependencies are
// answered as service-unavailable rather than causing startup-time panics in
// narrow API tests.
func NewWorkflows(workflows repository.WorkflowRepository, executions repository.ExecutionRepository, catalog workflow.Catalog, tenants TenantResolver, waker ExecutionWaker) *Workflows {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Workflows{
		workflows: workflows, executions: executions, catalog: catalog, tenants: tenants, waker: waker,
	}
}

// Register wires the documented workflow CRUD and lifecycle operations.
func (handler *Workflows) Register(api huma.API) {
	handler.registerContract(api)
	huma.Register(api, huma.Operation{
		OperationID: "create-workflow", Method: http.MethodPost, Path: "/workflows", DefaultStatus: http.StatusCreated,
		Summary: "Create a workflow draft", Description: "Creates revision 1 of a canonical workflow document. Body.metadata optionally sets the workflow's host metadata in the same request; an embed session and an agent token may not set it.", Tags: []string{"Workflows"},
	}, handler.Create)
	huma.Register(api, huma.Operation{
		OperationID: "list-workflows", Method: http.MethodGet, Path: "/workflows",
		Summary: "List workflows", Description: "Returns one page of workflow summaries, newest first. The next page's cursor is in the X-Next-Cursor response header, empty on the last page. ?tag= and ?metadata= narrow the list; every filter given must match.", Tags: []string{"Workflows"},
	}, handler.List)
	huma.Register(api, huma.Operation{
		OperationID: "get-workflow", Method: http.MethodGet, Path: "/workflows/{id}",
		Summary: "Get a workflow", Description: "Returns the current canonical document and lifecycle metadata.", Tags: []string{"Workflows"},
	}, handler.Get)
	huma.Register(api, huma.Operation{
		OperationID: "list-workflow-webhooks", Method: http.MethodGet, Path: "/workflows/{id}/webhooks",
		Summary:     "List a workflow's webhook URLs",
		Description: "Returns every webhook trigger's public address. The opaque route is minted on first read and reused forever, so the URL is known before activation and unchanged by it.",
		Tags:        []string{"Workflows"},
	}, handler.ListWebhooks)
	handler.registerTriggers(api)
	handler.registerListens(api)
	huma.Register(api, huma.Operation{
		OperationID: "get-workflow-version", Method: http.MethodGet, Path: "/workflows/{id}/versions/{versionId}",
		Summary: "Get one workflow revision", Description: "Returns an immutable revision by ID, so an execution inspector can replay the exact graph that ran.", Tags: []string{"Workflows"},
	}, handler.GetVersion)
	huma.Register(api, huma.Operation{
		OperationID: "list-workflow-versions", Method: http.MethodGet, Path: "/workflows/{id}/versions",
		Summary: "List workflow revisions", Description: "Returns one page of a workflow's version history, newest first. Summaries carry no document.", Tags: []string{"Workflows"},
	}, handler.ListVersions)
	huma.Register(api, huma.Operation{
		OperationID: "publish-workflow-version", Method: http.MethodPost, Path: "/workflows/{id}/versions/{versionId}/publish",
		Summary: "Publish one workflow revision", Description: "Compiles the named revision and pins it as the version production traffic runs, which is how a bad save is rolled back. A trigger the revision has is registered with its service, as activating does; when one cannot be, the call answers 502 and the version that ran before keeps running. Its notices are those of an activation. " + activeWorkflowLimitDoc, Tags: []string{"Workflow lifecycle"},
	}, handler.PublishVersion)
	huma.Register(api, huma.Operation{
		OperationID: "restore-workflow-version", Method: http.MethodPost, Path: "/workflows/{id}/versions/{versionId}/restore",
		Summary: "Restore one workflow revision", Description: "Appends a new revision carrying an older snapshot's document. History is append-only: the restored-from revision is left unchanged.", Tags: []string{"Workflow lifecycle"},
	}, handler.RestoreVersion)
	huma.Register(api, huma.Operation{
		OperationID: "list-workflow-publish-events", Method: http.MethodGet, Path: "/workflows/{id}/publish-events",
		Summary: "List a workflow's publish history", Description: "Returns every publish, unpublish and restore recorded for a workflow, newest first.", Tags: []string{"Workflow lifecycle"},
	}, handler.ListPublishEvents)
	huma.Register(api, huma.Operation{
		OperationID: "update-workflow", Method: http.MethodPut, Path: "/workflows/{id}",
		Summary: "Save a workflow draft", Description: "Appends an immutable revision, including incomplete drafts.", Tags: []string{"Workflows"},
	}, handler.Update)
	huma.Register(api, huma.Operation{
		OperationID: "delete-workflow", Method: http.MethodDelete, Path: "/workflows/{id}",
		Summary: "Delete a workflow", Description: "Soft-deletes a workflow while retaining audit evidence.", Tags: []string{"Workflows"},
	}, handler.Delete)
	huma.Register(api, huma.Operation{
		OperationID: "activate-workflow", Method: http.MethodPost, Path: "/workflows/{id}/activate",
		Summary: "Activate latest workflow revision", Description: "Compiles the latest revision before pinning it as active. Send If-Match to activate only the revision you looked at. The answer's notices say what the workflow still needs: a URL to paste into a service's settings, or a Data table step its table will refuse. The workflow is active either way. " + activeWorkflowLimitDoc, Tags: []string{"Workflow lifecycle"},
	}, handler.Activate)
	huma.Register(api, huma.Operation{
		OperationID: "deactivate-workflow", Method: http.MethodPost, Path: "/workflows/{id}/deactivate",
		Summary: "Deactivate workflow", Description: "Idempotently disables trigger execution while retaining published history.", Tags: []string{"Workflow lifecycle"},
	}, handler.Deactivate)
	huma.Register(api, huma.Operation{
		OperationID: "run-workflow", Method: http.MethodPost, Path: "/workflows/{id}/run", DefaultStatus: http.StatusAccepted,
		Summary: "Queue a manual workflow run", Description: "Validates and queues a saved revision without requiring activation. Body.workflowVersionId pins the revision to run; omit it to run the latest. Body.triggerNodeId selects the trigger to start from; omit it to run every trigger, and a node that cannot start a run is refused with 422. Body.destinationNodeId runs only up to one node, reusing what still holds from the workflow's last manual run. Pinned data replays in a manual run only. Send Idempotency-Key to make a retry safe: " + idempotencyKeyDoc, Tags: []string{"Workflow lifecycle"},
	}, handler.Run)
	huma.Register(api, huma.Operation{
		OperationID: "run-workflow-draft", Method: http.MethodPost, Path: "/workflows/{id}/run-draft", DefaultStatus: http.StatusAccepted,
		Summary: "Queue a manual run of an unsaved draft",
		Description: "Validates and queues the workflow document in the request body as a manual run of this workflow, without saving it: no revision is created, and the document is kept only with the execution it was queued for. " +
			"The document is held to everything a save and a run are held to, so the caller needs both the write and the run scope. " +
			"The execution reads draft: true, and its workflowVersionId names the revision that was the latest when it was queued. It takes no Idempotency-Key: it is the editor's test run, not an integration's.",
		Tags: []string{"Workflow lifecycle"},
	}, handler.RunDraft)
	huma.Register(api, huma.Operation{
		OperationID: "validate-workflow-document", Method: http.MethodPost, Path: "/workflows/validate",
		Summary: "Validate a workflow document",
		Description: "Compiles the supplied document with the same compiler activation uses and answers the diagnostics, " +
			"saving nothing. The catalogue is narrowed to the caller's tenant, so a document that references a node this " +
			"workspace may not use says so here rather than at activation.",
		Tags: []string{"Workflows"},
	}, handler.ValidateDocument)
	huma.Register(api, huma.Operation{
		OperationID: "set-workflow-metadata", Method: http.MethodPut, Path: "/workflows/{id}/metadata",
		Summary: "Set a workflow's host metadata",
		Description: "Replaces the workflow's host metadata — the host's own key/value labels, such as an external reference, " +
			"a folder or a flag — with the map in the body, and answers the workflow. Keys the body leaves out are removed; " +
			"an empty object clears it. No revision is appended and updatedAt is unchanged: metadata is the host's, not part " +
			"of the workflow document. Only the tenant's own key or the dashboard may set it; an embed session and an agent " +
			"token are refused with 403. " + metadataDoc,
		Tags: []string{"Workflows"},
	}, handler.SetMetadata)
	huma.Register(api, huma.Operation{
		OperationID: "duplicate-workflow", Method: http.MethodPost, Path: "/workflows/{id}/duplicate", DefaultStatus: http.StatusCreated,
		Summary: "Duplicate a workflow",
		Description: "Copies a workflow's latest revision, and its host metadata, into a new workflow of the same tenant, named after the source " +
			"with (copy) after it unless the request names one.",
		Tags: []string{"Workflows"},
	}, handler.Duplicate)
}

// Create creates a first immutable draft snapshot with a server-owned ID.
func (handler *Workflows) Create(ctx context.Context, input *createWorkflowInput) (*createdWorkflowOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	document := input.Body.document("")
	metadata := input.Body.Metadata
	// Host metadata is the host's to set: a scoped key that may create a
	// workflow still may not label it. Refused before the document is looked
	// at, since no document change would make the request acceptable.
	if len(metadata) > 0 {
		if err := hostMetadataAuthorityProblem(ctx); err != nil {
			return nil, err
		}
	}
	// A workspace session creates in its folder and nowhere else, so the
	// folder is the new workflow's whole metadata, set here rather than
	// trusted from the body (which may carry none, above). It is the only
	// embed session that reaches this route.
	if folder, confined := sessionWorkspace(ctx); confined {
		metadata = folderMetadata(folder)
	}
	// A scoped key that may write reaches this route, and so does a workspace
	// session, and a new workflow is as good a place to aim a credential as an
	// existing one. The workspace session's document is held to the
	// confinement minted into its token, as a workflow session's save is: the
	// next session the host mints for this workflow derives its own grants
	// from this first revision, so what is checked here bounds it.
	if err := handler.confinedDocumentProblem(ctx, document); err != nil {
		return nil, err
	}
	if err := workflow.ValidateDraftWithServerID(document); err != nil {
		return nil, draftProblem(err)
	}
	if err := workflow.ValidateMetadata(metadata); err != nil {
		return nil, metadataProblem(ctx, err, "body.metadata")
	}
	stored, err := handler.saveNew(audited(ctx, input.SkillsUsed), handler.tenant(ctx), document, metadata)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &createdWorkflowOutput{
		Status: http.StatusCreated, Location: "/api/v1/workflows/" + stored.ID, Body: workflowResource(ctx, stored),
	}, nil
}

// saveNew stores a new workflow's first revision, with its host metadata when
// it has any. A workflow with none goes through the plain save, so a store
// without metadata support still creates every unlabelled workflow.
func (handler *Workflows) saveNew(ctx context.Context, tenant repository.TenantScope, document workflow.Document, metadata map[string]string) (workflow.StoredWorkflow, error) {
	if len(metadata) == 0 {
		return handler.workflows.SaveDraft(ctx, tenant, document)
	}
	store, ok := handler.workflows.(repository.WorkflowMetadataStore)
	if !ok {
		return workflow.StoredWorkflow{}, errNoMetadataStore
	}
	return store.SaveDraftWithMetadata(ctx, tenant, document, metadata)
}

// errNoMetadataStore marks a metadata write to a store that cannot hold it;
// problem answers it with 503 rather than dropping the map.
var errNoMetadataStore = errors.New("workflow storage cannot hold host metadata")

// List returns one page of tenant-scoped workflow summaries.
//
// The body stays a bare array that the dashboard already reads; the cursor for
// the next page rides in a header, so adding pagination did not change the
// response shape a running client depends on.
func (handler *Workflows) List(ctx context.Context, input *listWorkflowsInput) (*workflowListOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	matches, err := metadataMatches(input.Metadata)
	if err != nil {
		return nil, err
	}
	if folder, confined := sessionWorkspace(ctx); confined {
		if matches, err = workspaceFilter(folder, input.Metadata); err != nil {
			return nil, err
		}
	}
	page, err := handler.workflows.ListSummaries(ctx, handler.tenant(ctx), repository.WorkflowFilter{
		Limit: input.Limit, Cursor: input.Cursor, Tag: input.Tag, Metadata: matches,
	})
	// A cursor the client did not receive from this API is a bad request, not a
	// server fault, so it must not be reported as a 500.
	if errors.Is(err, repository.ErrInvalidCursor) {
		return nil, huma.Error400BadRequest("workflow cursor is invalid")
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	failing := handler.failingTriggers(ctx, handler.tenant(ctx), page.Workflows)
	items := make([]WorkflowSummary, 0, len(page.Workflows))
	for _, item := range page.Workflows {
		items = append(items, WorkflowSummary{
			ID: item.ID, Name: item.Name, Active: item.Active, LatestRevision: item.LatestRevision, UpdatedAt: item.UpdatedAt,
			Tags: tagsOrEmpty(item.Tags), Metadata: visibleMetadata(ctx, item.Metadata), FailingTriggers: failing[item.ID],
		})
	}
	return &workflowListOutput{Body: items, NextCursor: page.NextCursor}, nil
}

// tagsOrEmpty keeps a summary's tags a JSON array when a workflow has none.
func tagsOrEmpty(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

// Get returns the stored canonical document and lifecycle state.
func (handler *Workflows) Get(ctx context.Context, input *workflowPathInput) (*workflowOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	stored, err := handler.workflows.Get(ctx, handler.tenant(ctx), input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	if err := handler.workspaceMember(ctx, stored); err != nil {
		return nil, err
	}
	return &workflowOutput{Body: workflowResource(ctx, stored)}, nil
}

type workflowWebhookListOutput struct {
	Body []WebhookRouteResource
}

// ListWebhooks mints — or reads back — each trigger's public route.
//
// Minting here rather than only at activation reuses repository.WebhookRouteMinter
// exactly as POST /workflows/import does (internal/api/handlers/interop.go:214):
// routes are keyed by (tenant, workflow, node) and reused forever, so a GET that
// mints once is idempotent and the URL it reports is the URL that will answer.
func (handler *Workflows) ListWebhooks(ctx context.Context, input *workflowPathInput) (*workflowWebhookListOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	tenant := handler.tenant(ctx)
	stored, err := handler.workflows.Get(ctx, tenant, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	minter, ok := handler.workflows.(repository.WebhookRouteMinter)
	if !ok {
		return nil, huma.Error503ServiceUnavailable("workflow storage cannot resolve webhook addresses")
	}
	bindings, err := minter.EnsureWebhookRoutes(ctx, tenant, stored.ID, stored.LatestVersion.Document)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	// An empty array rather than null: a workflow with no trigger has an empty
	// list of addresses, not an absent one.
	resources, err := webhookRouteResources(ctx, handler.workflows, handler.address, tenant, bindings)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &workflowWebhookListOutput{Body: resources}, nil
}

// GetVersion returns one immutable revision by ID.
func (handler *Workflows) GetVersion(ctx context.Context, input *workflowVersionPathInput) (*workflowVersionOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	version, err := handler.workflows.GetVersionByID(ctx, handler.tenant(ctx), input.ID, input.VersionID)
	if _, _, _, confined := confinedCaller(ctx); errors.Is(err, repository.ErrNotFound) && !confined {
		// The revision a staging run names is its staging side's: the same graph,
		// with the credentials staging uses.
		version, err = handler.workflows.GetVersionByID(ctx, handler.tenant(ctx), workflow.StagingID(input.ID), input.VersionID)
		version.WorkflowID, _ = workflow.ProductionID(version.WorkflowID)
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &workflowVersionOutput{Body: workflowVersionResource(version)}, nil
}

// ListVersions returns one page of a workflow's revision history.
func (handler *Workflows) ListVersions(ctx context.Context, input *listWorkflowVersionsInput) (*workflowVersionListOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	page, err := handler.workflows.ListVersions(ctx, handler.tenant(ctx), input.ID, repository.VersionFilter{
		Limit: input.Limit, Cursor: input.Cursor,
	})
	// A cursor the client did not receive from this API is a bad request, not a
	// server fault, so it must not be reported as a 500.
	if errors.Is(err, repository.ErrInvalidCursor) {
		return nil, huma.Error400BadRequest("workflow version cursor is invalid")
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	resource := WorkflowVersionListResource{
		Items:      make([]WorkflowVersionSummaryResource, 0, len(page.Versions)),
		NextCursor: page.NextCursor,
	}
	for _, summary := range page.Versions {
		resource.Items = append(resource.Items, WorkflowVersionSummaryResource{
			ID: summary.ID, WorkflowID: summary.WorkflowID, Revision: summary.Revision,
			SchemaVersion: summary.SchemaVersion, Label: summary.Label, CreatedBy: summary.CreatedBy,
			ActorKind: summary.ActorKind, ActorLabel: summary.ActorLabel, ActorKeyID: summary.ActorKeyID,
			ActorID: summary.ActorID, ActorMeta: summary.ActorMeta,
			CreatedAt: summary.CreatedAt, Draft: summary.Draft, Published: summary.Published,
		})
	}
	return &workflowVersionListOutput{Body: resource}, nil
}

// PublishVersion pins one named revision as the version production traffic
// runs.
func (handler *Workflows) PublishVersion(ctx context.Context, input *publishVersionInput) (*activationOutput, error) {
	if err := handler.available(true); err != nil {
		return nil, err
	}
	if err := handler.confinedVersionProblem(ctx, input.ID, input.VersionID); err != nil {
		return nil, err
	}
	// The catalogue is narrowed to the publishing tenant: a revision that
	// references a node this tenant may not use is refused here, before it
	// becomes the version production traffic runs.
	tenant := handler.tenant(ctx)
	// Through the lifecycle, so that a trigger only this revision has is
	// registered with its service, as an activation registers it.
	stored, notices, err := handler.lifecycle().Publish(audited(ctx, input.SkillsUsed), tenant, input.ID, input.VersionID, input.reason())
	if problem := triggerProblem(err); problem != nil {
		return nil, problem
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &activationOutput{Body: activationResource(ctx, stored, notices)}, nil
}

// triggerProblem answers an activation or a publish whose trigger could not
// register, and nil for any other error.
//
// Half-registered is worse than inactive, because the user believes the
// workflow is listening, so it was rolled back.
func triggerProblem(err error) error {
	var triggerErr *activation.TriggerError
	if !errors.As(err, &triggerErr) {
		return nil
	}
	if !triggerErr.RolledBack {
		return huma.Error500InternalServerError(
			"a trigger could not register and the workflow could not be rolled back", triggerErr.Err)
	}
	return huma.Error502BadGateway(triggerErr.Err.Error())
}

// RestoreVersion appends a new revision carrying an older snapshot's document.
func (handler *Workflows) RestoreVersion(ctx context.Context, input *publishVersionInput) (*workflowOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	if err := handler.confinedVersionProblem(ctx, input.ID, input.VersionID); err != nil {
		return nil, err
	}
	stored, err := handler.workflows.RestoreVersion(audited(ctx, input.SkillsUsed), handler.tenant(ctx), input.ID, input.VersionID, input.reason())
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &workflowOutput{Body: workflowResource(ctx, stored)}, nil
}

// ListPublishEvents returns a workflow's publish audit trail.
func (handler *Workflows) ListPublishEvents(ctx context.Context, input *workflowPathInput) (*workflowPublishEventListOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	events, err := handler.workflows.ListPublishEvents(ctx, handler.tenant(ctx), input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	items := make([]WorkflowPublishEventResource, 0, len(events))
	for _, event := range events {
		items = append(items, WorkflowPublishEventResource{
			WorkflowID: event.WorkflowID, VersionID: event.VersionID, Action: string(event.Action),
			Actor: event.Actor, ActorKind: event.ActorKind, ActorLabel: event.ActorLabel, ActorKeyID: event.ActorKeyID,
			ActorID: event.ActorID, ActorMeta: event.ActorMeta, Reason: event.Reason, CreatedAt: event.CreatedAt,
		})
	}
	return &workflowPublishEventListOutput{Body: items}, nil
}

// Update appends a new immutable draft revision for an existing workflow.
//
// A save names the revision it was taken from, in `If-Match` or
// `baseVersionId`. A save from a stale revision is refused with 409 before
// anything is written, so two tabs can never silently overwrite each other —
// the loser reloads or retries against the newer revision.
func (handler *Workflows) Update(ctx context.Context, input *updateWorkflowInput) (*workflowOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	stored, err := handler.workflows.Get(ctx, handler.tenant(ctx), input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	base := input.baseVersion()
	if base != "" && base != stored.LatestVersion.ID {
		return nil, staleSaveProblem(base, stored.LatestVersion.ID)
	}
	document := input.Body.document(input.ID)
	// A confined caller is refused before the compiler is consulted: what it
	// may put in the document is a question about its authority, and answering
	// it first keeps a refusal from arriving as a graph error the guest cannot
	// act on.
	if err := handler.confinedDocumentProblem(ctx, document); err != nil {
		return nil, err
	}
	if err := workflow.ValidateDraft(document); err != nil {
		return nil, draftProblem(err)
	}
	saved, err := handler.saveOver(audited(ctx, input.SkillsUsed), handler.tenant(ctx), base, document)
	if errors.Is(err, repository.ErrRevisionChanged) {
		// Somebody saved between the check above and this save.
		latest := "a newer one"
		if stored, err := handler.workflows.Get(ctx, handler.tenant(ctx), input.ID); err == nil {
			latest = stored.LatestVersion.ID
		}
		return nil, staleSaveProblem(base, latest)
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &workflowOutput{Body: workflowResource(ctx, saved)}, nil
}

// saveOver saves an edit. With the revision it was made from, the store holds
// it to that one while it saves: a check before the save lets two people who
// save at the same moment both pass it.
func (handler *Workflows) saveOver(ctx context.Context, tenant repository.TenantScope, base string, document workflow.Document) (workflow.StoredWorkflow, error) {
	if guard, ok := handler.workflows.(repository.WorkflowDraftGuard); ok && base != "" {
		return guard.SaveDraftFrom(ctx, tenant, base, document)
	}
	return handler.workflows.SaveDraft(ctx, tenant, document)
}

// staleActivationProblem refuses to put live a revision the caller has not
// seen: it named the one it looked at, and somebody saved since.
func staleActivationProblem(base, latest string) error {
	return &huma.ErrorModel{
		Status: http.StatusConflict,
		Title:  "Conflict",
		Detail: "Nothing changed: you named revision " + base + ", and the latest is " + latest +
			". Somebody saved this workflow since you read it. Read the latest version, then activate that one.",
	}
}

// staleSaveProblem refuses a save made from a revision that is not the latest.
func staleSaveProblem(base, latest string) error {
	return &huma.ErrorModel{
		Status: http.StatusConflict,
		Title:  "Conflict",
		Detail: "This workflow changed since you loaded it (expected revision " + base + ", latest is " + latest + "). Reload and save again.",
	}
}

// baseVersion prefers the header form; the body field covers generated clients
// that cannot set headers per call.
func (input *updateWorkflowInput) baseVersion() string {
	if input == nil {
		return ""
	}
	if input.IfMatch != "" {
		return input.IfMatch
	}
	return input.Body.BaseVersionID
}

// Delete removes a workflow from future tenant-scoped reads.
func (handler *Workflows) Delete(ctx context.Context, input *workflowPathInput) (*deletedWorkflowOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	tenant := handler.tenant(ctx)
	// An active workflow's trigger is told to unregister before the delete
	// drops its bindings, exactly as Deactivate does: the hook needs the route
	// to tell the service which registration to remove. Deactivated never
	// returns an error — a failure is logged by the coordinator and never
	// blocks the request, because a user deleting a workflow must not be stuck
	// because somebody else's service is down.
	if handler.triggers != nil {
		stored, err := handler.workflows.Get(ctx, tenant, input.ID)
		if err != nil {
			return nil, handler.problem(ctx, err)
		}
		if stored.Active {
			handler.triggers.Deactivated(ctx, tenant.ID, input.ID, handler.lifecycle().LifecycleIDs())
		}
	}
	if err := handler.workflows.Delete(ctx, tenant, input.ID); err != nil {
		return nil, handler.problem(ctx, err)
	}
	// The conversations die with the workflow: a deleted workflow's sessions
	// would otherwise linger until retention aged them out, addressable by
	// nothing. Forgetting is best-effort after the commit — the store is a
	// working buffer, and a failed drop must not fail a completed delete.
	if handler.sessions != nil {
		handler.sessions.ForgetWorkflow(tenant.ID, input.ID)
	}
	return &deletedWorkflowOutput{Status: http.StatusNoContent}, nil
}

// Activate validates and pins the latest saved revision.
//
// An embed session holding workflow:activate reaches this handler too, and
// takes the same compile and catalogue checks the dashboard does. It is also
// held to its confinement first, the way a publish and a run are: activation
// pins the latest revision, which may have been saved outside what the
// session's minted confinement allows. A scoped key holding the scope is held
// to the same check, and to the workflows it made (ownActivationProblem). What
// goes live for either is the revision that was checked: a save that lands in
// between is a 409.
func (handler *Workflows) Activate(ctx context.Context, input *activateWorkflowInput) (*activationOutput, error) {
	if err := handler.available(true); err != nil {
		return nil, err
	}
	checked, err := handler.checkedActivationRevision(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	ctx, err = handler.ownActivationProblem(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	tenant := handler.tenant(ctx)
	if base := strings.TrimSpace(input.IfMatch); base != "" {
		latest := checked
		if latest == "" {
			stored, err := handler.workflows.Get(ctx, tenant, input.ID)
			if err != nil {
				return nil, handler.problem(ctx, err)
			}
			latest = stored.LatestVersion.ID
		}
		if base != latest {
			return nil, staleActivationProblem(base, latest)
		}
		checked = base
	}
	// The one activation path, the KilasFlow node's too: the repository's
	// checks, then the trigger hooks after the commit, never inside it — a
	// remote call can block for seconds against somebody else's API while
	// holding a row lock, and it cannot be rolled back. The brief window where
	// the workflow is active but the service has not been told is harmless:
	// an unregistered webhook delivers nothing.
	var stored workflow.StoredWorkflow
	var notices []webhook.Notice
	if checked == "" {
		stored, notices, err = handler.lifecycle().Activate(audited(ctx, input.SkillsUsed), tenant, input.ID)
	} else {
		stored, notices, err = handler.lifecycle().ActivateRevision(audited(ctx, input.SkillsUsed), tenant, input.ID, checked)
	}
	if problem := triggerProblem(err); problem != nil {
		return nil, problem
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	// The workflow is active either way. A notice is a thing the user now has
	// to do — paste a URL into someone else's console — and an activation that
	// only said "active" would leave a trigger that receives nothing looking
	// exactly like one that is listening.
	return &activationOutput{Body: activationResource(ctx, stored, notices)}, nil
}

// ActivationResource is a workflow plus anything activation could not do for
// the user.
type ActivationResource struct {
	WorkflowResource
	// Notices are empty for a workflow whose triggers need nothing.
	Notices []ActivationNotice `json:"notices"`
}

// ActivationNotice names one trigger and what it needs.
type ActivationNotice struct {
	NodeID   string `json:"nodeId"`
	NodeType string `json:"nodeType"`
	Message  string `json:"message"`
}

type activationOutput struct {
	Body ActivationResource
}

func activationResource(ctx context.Context, stored workflow.StoredWorkflow, notices []webhook.Notice) ActivationResource {
	resource := ActivationResource{WorkflowResource: workflowResource(ctx, stored), Notices: []ActivationNotice{}}
	for _, notice := range notices {
		resource.Notices = append(resource.Notices, ActivationNotice{
			NodeID: notice.NodeID, NodeType: notice.NodeType, Message: notice.Message,
		})
	}
	return resource
}

// Deactivate is idempotent and retains the previously pinned active revision.
func (handler *Workflows) Deactivate(ctx context.Context, input *workflowWriteInput) (*workflowOutput, error) {
	if err := handler.available(false); err != nil {
		return nil, err
	}
	ctx, err := handler.ownActivationProblem(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	// Unregistering runs before the bindings are dropped; see
	// activation.Manager.Deactivate.
	stored, err := handler.lifecycle().Deactivate(audited(ctx, input.SkillsUsed), handler.tenant(ctx), input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &workflowOutput{Body: workflowResource(ctx, stored)}, nil
}

// lifecycle is the activation path this handler switches workflows by, the
// one the KilasFlow node uses too.
func (handler *Workflows) lifecycle() *activation.Manager {
	var triggers activation.Triggers
	if handler.triggers != nil {
		triggers = handler.triggers
	}
	return activation.New(handler.workflows, handler.catalog, triggers).WithAdvisor(handler.advisor)
}

// Run validates the latest draft and records a queued manual request. The
// engine consumes queued records in the dependent execution-runtime ticket.
//
// An embed session is checked against the revision this call would compile
// before anything is queued: a session can only reach this route carrying its
// own token, and a run is where a document that escaped the save-time check —
// an older revision, saved before the check existed — would otherwise execute
// with the tenant's authority.
//
// The body may name the trigger to start from. A workflow that declares several
// — a webhook beside a nightly schedule — otherwise fires all of them with the
// same item, which sends duplicate writes and hands trigger-shaped expressions
// the wrong payload; and the run is refused by name when the node cannot start
// one.
//
// A caller that sends Idempotency-Key gets the first request's outcome back
// instead of a second queued run. The confinement check runs before the key is
// read, so a replay is held to the same rules as the request it replays.
func (handler *Workflows) Run(ctx context.Context, input *runWorkflowInput) (*runWorkflowOutput, error) {
	run := repository.ManualRun{WorkflowID: input.ID}
	if input.Body != nil {
		run.Input = input.Body.Input
		run.TriggerNodeID = strings.TrimSpace(input.Body.TriggerNodeID)
		run.VersionID = strings.TrimSpace(input.Body.WorkflowVersionID)
		run.DestinationNodeID = strings.TrimSpace(input.Body.DestinationNodeID)
		run.Exclusive = input.Body.DestinationMode == execution.DestinationExclusive
		run.Test = input.Body.Test
	}
	return handler.queueRun(ctx, input.IdempotencyKey, run)
}

// RunDraft queues a manual run of the document in the request instead of a
// saved revision: Execute on the editor's unsaved canvas.
//
// Nothing is saved, so nothing a save checks may be skipped: the routing
// middleware requires the write scope beside the run scope for this path, and
// the document goes through the same confinement check, the same draft
// validation and the same compile under the tenant's catalogue that a save
// followed by a run would put it through. It takes the workflow's id from the
// path, as a save does, so a request cannot run a document as another
// workflow.
func (handler *Workflows) RunDraft(ctx context.Context, input *runWorkflowDraftInput) (*runWorkflowOutput, error) {
	document := input.Body.Document.document(input.ID)
	return handler.queueRun(ctx, "", repository.ManualRun{
		WorkflowID:        input.ID,
		Input:             input.Body.Input,
		TriggerNodeID:     strings.TrimSpace(input.Body.TriggerNodeID),
		DestinationNodeID: strings.TrimSpace(input.Body.DestinationNodeID),
		Exclusive:         input.Body.DestinationMode == execution.DestinationExclusive,
		Test:              input.Body.Test,
		Draft:             &document,
	})
}

// testRunsOnly reports a caller whose every run is a test run: an embed
// session its host minted with testRuns.
func testRunsOnly(ctx context.Context) bool {
	session, embedded := middleware.EmbedSessionFrom(ctx)
	return embedded && session.TestRuns
}

// queueRun is the one body of a manual run, of a saved revision or of a draft.
//
// Every check is here, in one order, so the two operations cannot drift into
// holding a run to different rules: the rate limit, the confinement of the
// document that would execute, the draft's own validation, the idempotency
// key, then the queue transaction that compiles the document under the
// tenant's catalogue. An empty idempotencyKey means no idempotency, which is
// all a draft run offers.
func (handler *Workflows) queueRun(ctx context.Context, idempotencyKey string, run repository.ManualRun) (*runWorkflowOutput, error) {
	if err := handler.available(true); err != nil {
		return nil, err
	}
	run.Test = run.Test || testRunsOnly(ctx)
	// The tenant's allowance is spent before anything else happens: a refused
	// run reads no workflow and claims no idempotency key, so the retry the
	// Retry-After names starts clean.
	if handler.rateLimiter != nil {
		allowed, retryAfter, err := handler.rateLimiter.Allow(ctx, handler.tenant(ctx).ID, ratelimit.BucketRun)
		if err != nil {
			return nil, serverProblem(ctx, "the run rate limiter could not be read", err)
		}
		if !allowed {
			return nil, rateLimitedProblem(retryAfter)
		}
	}
	// The confinement check is about the document this call would execute, so
	// it follows the document the call names: a draft is checked itself, a
	// pinned run against its revision, an ordinary one against the latest.
	var checked string
	switch {
	case run.Draft != nil:
		if err := handler.confinedDocumentProblem(ctx, *run.Draft); err != nil {
			return nil, err
		}
		// What a save answers for a malformed draft, before anything is queued.
		if err := workflow.ValidateDraft(*run.Draft); err != nil {
			return nil, draftProblem(err)
		}
	case run.VersionID == "":
		var err error
		if checked, err = handler.confinedStoredProblem(ctx, run.WorkflowID); err != nil {
			return nil, err
		}
	default:
		if err := handler.confinedVersionProblem(ctx, run.WorkflowID, run.VersionID); err != nil {
			return nil, err
		}
	}
	// An input no run can start from is refused here, on its field. It used to
	// be queued: the caller got its 202, and the reason sat in a failed run.
	if err := engine.CheckRunInput(run.Input); err != nil {
		return nil, fieldProblem(http.StatusUnprocessableEntity, "input", err.Error())
	}
	// queue is the side effect, and it wakes a worker exactly once: a replay
	// returns the recorded outcome without running this.
	respond := func(created execution.Record) idempotency.Response {
		resource := executionRequestResource(created)
		// The recorded form drops the input echo. It is the durable identity a
		// replay needs, and keeping a copy of the caller's payload in a second
		// table would outlive execution.retention.
		replay := resource
		replay.Input = nil
		return idempotency.Response{Status: http.StatusAccepted, Body: resource, Record: replay}
	}
	queue := func(ctx context.Context) (idempotency.Response, error) {
		tenant := handler.tenant(ctx)
		// Named here and not above, where the idempotency fingerprint would
		// take it for something the caller asked for.
		if checked != "" {
			run.VersionID = checked
		}
		// The catalogue is narrowed at the call site rather than into a local
		// first: the guardrail that holds every queue path to a tenant-scoped
		// catalogue reads the argument, and a variable it cannot follow would
		// be an obligation it cannot check.
		// The run records who queued it. The actor is not part of the
		// idempotency fingerprint: a replay returns the run as first recorded.
		created, err := handler.executions.QueueManualRun(audited(ctx, ""), tenant, workflow.CatalogFor(handler.catalog, tenant.ID), run)
		if err != nil {
			return idempotency.Response{}, err
		}
		if handler.waker != nil {
			handler.waker.Wake()
		}
		return respond(created), nil
	}

	if idempotencyKey == "" {
		response, err := queue(ctx)
		if err != nil {
			return nil, handler.problem(ctx, err)
		}
		return &runWorkflowOutput{Status: response.Status, Body: response.Body.(ExecutionRequestResource)}, nil
	}
	if handler.idempotency == nil {
		return nil, idempotencyUnavailable()
	}
	// The fingerprint keeps the three fields it has always had, in the order
	// it has always had them, and adds the new ones only when a request names
	// them: a key recorded before they existed still matches its retry. Only
	// the run of a saved revision takes a key, so no draft is fingerprinted.
	fingerprint := struct {
		Input             json.RawMessage `json:"input"`
		TriggerNodeID     string          `json:"triggerNodeId"`
		WorkflowVersionID string          `json:"workflowVersionId"`
		DestinationNodeID string          `json:"destinationNodeId,omitempty"`
		Exclusive         bool            `json:"exclusive,omitempty"`
		Test              bool            `json:"test,omitempty"`
	}{
		Input: run.Input, TriggerNodeID: run.TriggerNodeID, WorkflowVersionID: run.VersionID,
		DestinationNodeID: run.DestinationNodeID, Exclusive: run.Exclusive, Test: run.Test,
	}
	result, err := handler.idempotency.Do(ctx, handler.tenant(ctx).ID, idempotencyKey, idempotency.Request{
		Operation: "run-workflow",
		Target:    run.WorkflowID,
		Body:      fingerprint,
		Outcome: func(made any) (idempotency.Response, bool) {
			created, ok := made.(execution.Record)
			return respond(created), ok
		},
	}, queue)
	if err != nil {
		if problem, ok := idempotencyProblem(ctx, err); ok {
			return nil, problem
		}
		return nil, handler.problem(ctx, err)
	}
	var resource ExecutionRequestResource
	if err := result.Outcome.Decode(&resource); err != nil {
		return nil, serverProblem(ctx, "the recorded run outcome could not be read", err)
	}
	return &runWorkflowOutput{Status: result.Outcome.Status, Replayed: replayedHeader(result.Replayed), Body: resource}, nil
}

func (handler *Workflows) tenant(ctx context.Context) repository.TenantScope {
	return handler.tenants.Resolve(ctx)
}

// audited returns ctx carrying the identity the write it precedes is attributed
// to: the request's principal, plus whatever the caller reported using.
//
// It is one function rather than a line in every handler so the vocabulary —
// which authentication path becomes which actor kind — has exactly one
// definition, and so an installation with authentication disabled records the
// same nothing everywhere rather than a different guess per verb.
func audited(ctx context.Context, skillsUsed string) context.Context {
	return repository.WithActor(ctx, reportedActor(ctx, skillsUsed))
}

func (handler *Workflows) available(needsExecution bool) error {
	if handler.workflows == nil || (needsExecution && (handler.executions == nil || handler.catalog == nil)) {
		return huma.Error503ServiceUnavailable("workflow service unavailable")
	}
	return nil
}

// problem maps a repository failure onto the problem a caller sees.
//
// The ctx is passed rather than reconstructed because the cause is logged
// here: a 500 whose reason is discarded leaves an operator with a status code
// and a path, which is how the review found 49,014 unexplained execution
// failures in one shared log.
func (handler *Workflows) problem(ctx context.Context, err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return huma.Error404NotFound("workflow not found")
	}
	// Somebody saved while a confined caller was activating.
	if errors.Is(err, repository.ErrRevisionChanged) {
		return &huma.ErrorModel{Status: http.StatusConflict, Title: "Conflict",
			Detail: "Somebody saved this workflow while it was being activated, so nothing changed. Read the latest version, then activate it again."}
	}
	// A webhook path another workflow already claimed is a conflict, not a
	// server fault: the operator can see which endpoint is taken and change
	// one of the two paths. Answering 500 sent them to the logs for a mistake
	// they could have fixed from the response.
	// A confined caller is not told which workflow holds the path: it may not
	// open that workflow, and an id it cannot open is still one it should not
	// learn exists.
	_, _, caller, confined := confinedCaller(ctx)
	var conflict *repository.WebhookConflictError
	if errors.As(err, &conflict) {
		detail := "another workflow already serves this webhook path: change the path on one of them"
		if conflict.WorkflowID != "" && !confined {
			detail = "workflow " + conflict.WorkflowID + " already serves this webhook path: change the path on one of them"
		}
		return &huma.ErrorModel{Status: http.StatusConflict, Title: "Conflict", Detail: detail}
	}
	// The same mistake for an API endpoint: another workflow of the workspace
	// already answers this method on a pattern matching the same requests.
	var endpointConflict *repository.EndpointConflictError
	if errors.As(err, &endpointConflict) {
		detail := "another workflow already serves " + endpointConflict.Method + " " + endpointConflict.Pattern + ": change the path or method on one of them"
		if endpointConflict.Overlap {
			detail = endpointConflict.Method + " " + endpointConflict.Pattern + " would take requests another workflow already serves: change the path or method"
		} else if endpointConflict.WorkflowID != "" && !confined {
			detail = "workflow " + endpointConflict.WorkflowID + " already serves " + endpointConflict.Method + " " + endpointConflict.Pattern + ": change the path or method on one of them"
		}
		return &huma.ErrorModel{Status: http.StatusConflict, Title: "Conflict", Detail: detail}
	}
	// And for a published tool: the host calls it by name alone.
	var toolConflict *repository.ToolConflictError
	if errors.As(err, &toolConflict) {
		detail := "another workflow already publishes a tool named " + toolConflict.Name + ": rename one of them"
		if toolConflict.WorkflowID != "" && !confined {
			detail = "workflow " + toolConflict.WorkflowID + " already publishes a tool named " + toolConflict.Name + ": rename one of them"
		}
		return &huma.ErrorModel{Status: http.StatusConflict, Title: "Conflict", Detail: detail}
	}
	var unanchored *repository.EndpointUnanchoredError
	if errors.As(err, &unanchored) {
		return huma.Error403Forbidden(caller + " cannot activate " + unanchored.Method + " " + unanchored.Pattern +
			": a path made only of parameters answers every path of its length, so start it with a fixed segment")
	}
	var validation *workflow.ValidationErrors
	if errors.As(err, &validation) {
		return compileProblem(validation)
	}
	// The store checks a metadata map again before writing it; the handler
	// checked it first, so this is reached only by a caller that skipped it.
	var metadata *workflow.MetadataError
	if errors.As(err, &metadata) {
		return metadataProblem(ctx, err, "body.metadata")
	}
	if errors.Is(err, errNoMetadataStore) {
		return huma.Error503ServiceUnavailable(errNoMetadataStore.Error())
	}
	// A Schedule Trigger whose cron never fires is a document the caller wrote,
	// not a server fault: syncSchedules discovers it mid-activation, inside the
	// same transaction that would otherwise just pin the new revision, but the
	// answer belongs with every other "fix your cron" refusal at 422.
	if errors.Is(err, repository.ErrNeverFires) {
		return huma.Error422UnprocessableEntity(err.Error())
	}
	// A sub-workflow call whose target is missing or not active is a document
	// the caller wrote, like a cron that never fires: the fix is theirs, and
	// the node and the child it needs are in the refusal. Answering 500 left
	// both in the server log.
	var subworkflow *repository.SubworkflowRefusalError
	if errors.As(err, &subworkflow) {
		return subworkflowProblem(subworkflow)
	}
	// The tenant's plan, not the document: an activation past
	// limits.maxActiveWorkflows.
	var quota *repository.ActiveWorkflowLimitError
	if errors.As(err, &quota) {
		return activeWorkflowLimitProblem(quota)
	}
	return serverProblem(ctx, "workflow operation failed", err)
}

// subworkflowProblem is a 422 whose detail is the whole sentence (every
// sentence, when several nodes are refused), so a client that only reads the
// headline (the CLI envelope's error.message, an MCP tool result) still gets the
// nodes and the children, plus one config.invalid issue per node that the editor
// can place on it.
func subworkflowProblem(refused *repository.SubworkflowRefusalError) error {
	problem := &huma.ErrorModel{Status: http.StatusUnprocessableEntity, Detail: refused.Error()}
	for _, refusal := range refused.Refusals {
		problem.Errors = append(problem.Errors, &huma.ErrorDetail{
			Message:  refusal.Error(),
			Location: "body" + refusal.Path,
			Value:    WorkflowValidationIssue{Code: workflow.ErrorInvalidConfig, NodeID: refusal.NodeID},
		})
	}
	return problem
}

func draftProblem(err error) error {
	return &huma.ErrorModel{
		Status: http.StatusUnprocessableEntity,
		Detail: "workflow draft is invalid",
		Errors: []*huma.ErrorDetail{{Message: err.Error(), Location: "body"}},
	}
}

func compileProblem(validation *workflow.ValidationErrors) error {
	problem := &huma.ErrorModel{Status: http.StatusUnprocessableEntity, Detail: "workflow validation failed"}
	for _, issue := range validation.Issues {
		problem.Errors = append(problem.Errors, &huma.ErrorDetail{
			Message:  issue.Message,
			Location: "body" + issue.Path,
			Value: WorkflowValidationIssue{
				Code: issue.Code, NodeID: issue.NodeID, ConnectionID: issue.ConnectionID,
			},
		})
	}
	return problem
}

// workflowResource renders a stored workflow for the caller in ctx. The caller
// matters for one field: an embed session is never shown host metadata.
func workflowResource(ctx context.Context, stored workflow.StoredWorkflow) WorkflowResource {
	resource := WorkflowResource{
		ID: stored.ID, Name: stored.Name, Active: stored.Active,
		LatestVersion: workflowVersionResource(stored.LatestVersion), CreatedAt: stored.CreatedAt, UpdatedAt: stored.UpdatedAt,
		Metadata: visibleMetadata(ctx, stored.Metadata),
	}
	if stored.ActiveVersion != nil {
		version := workflowVersionResource(*stored.ActiveVersion)
		resource.ActiveVersion = &version
	}
	return resource
}

func workflowVersionResource(version workflow.Version) WorkflowVersionResource {
	return WorkflowVersionResource{
		ID: version.ID, WorkflowID: version.WorkflowID, Revision: version.Revision,
		SchemaVersion: version.SchemaVersion, Document: version.Document, CreatedAt: version.CreatedAt,
	}
}

func executionRequestResource(record execution.Record) ExecutionRequestResource {
	workflowID, _ := sideOf(record.WorkflowID)
	return ExecutionRequestResource{
		ID: record.ID, WorkflowID: workflowID, WorkflowVersionID: record.WorkflowVersionID,
		Status: record.Status, Trigger: record.Trigger, TriggerNodeID: record.TriggerNodeID,
		DestinationNodeID: record.DestinationNodeID, DestinationMode: record.DestinationMode,
		ReusedExecutionID: record.ReusedExecutionID, Draft: record.Draft, Test: record.Test,
		Input: execution.Redact(chatfiles.Strip(record.Input)), CreatedAt: record.StartedAt,
	}
}

// executionSummaryResource is the compact history row. Duration is computed
// here rather than stored so it stays consistent with the timestamps a client
// can already see.
func executionSummaryResource(record execution.Record) ExecutionSummary {
	workflowID, environment := sideOf(record.WorkflowID)
	summary := ExecutionSummary{
		ID: record.ID, WorkflowID: workflowID, Environment: environment, WorkflowVersionID: record.WorkflowVersionID,
		Status: record.Status, Trigger: record.Trigger, TriggerNodeID: record.TriggerNodeID,
		ParentExecutionID: record.ParentExecutionID, RetryOf: record.RetryOf,
		StartedAt: record.StartedAt, FinishedAt: record.FinishedAt,
		ActorKind: record.ActorKind, ActorLabel: record.ActorLabel,
		ActorKeyID: record.ActorKeyID, ActorID: record.ActorID,
		CustomData: record.CustomData,
	}
	if record.FinishedAt != nil {
		duration := record.FinishedAt.Sub(record.StartedAt).Milliseconds()
		summary.DurationMs = &duration
	}
	return summary
}

func executionResource(record execution.Record) ExecutionResource {
	workflowID, environment := sideOf(record.WorkflowID)
	resource := ExecutionResource{
		ID: record.ID, WorkflowID: workflowID, Environment: environment, WorkflowVersionID: record.WorkflowVersionID,
		Status: record.Status, Trigger: record.Trigger, TriggerNodeID: record.TriggerNodeID,
		ParentExecutionID: record.ParentExecutionID, RetryOf: record.RetryOf,
		DestinationNodeID: record.DestinationNodeID, DestinationMode: record.DestinationMode,
		ReusedExecutionID: record.ReusedExecutionID, Draft: record.Draft, Test: record.Test,
		// Redacting again on the way out keeps the guarantee even for records
		// written before this boundary existed, or by a future in-memory path
		// that never touched durable storage.
		Input: execution.Redact(chatfiles.Strip(record.Input)), Output: execution.Redact(record.Output),
		Error: execution.Redact(record.Error), StartedAt: record.StartedAt, FinishedAt: record.FinishedAt,
		CancellationRequestedAt: record.CancellationRequestedAt,
		ActorKind:               record.ActorKind, ActorLabel: record.ActorLabel,
		ActorKeyID: record.ActorKeyID, ActorID: record.ActorID,
		CustomData: record.CustomData,
		NodeRuns:   make([]ExecutionNodeRunResource, 0, len(record.NodeRuns)),
	}
	for _, nodeRun := range record.NodeRuns {
		resource.NodeRuns = append(resource.NodeRuns, nodeRunResource(nodeRun))
	}
	return resource
}

func nodeRunResource(nodeRun execution.NodeRun) ExecutionNodeRunResource {
	return ExecutionNodeRunResource{
		NodeID: nodeRun.NodeID, Attempt: nodeRun.Attempt, RunIndex: nodeRun.RunIndex, Sequence: nodeRun.Sequence,
		Status: nodeRun.Status, Input: execution.Redact(nodeRun.Input),
		Output: execution.Redact(nodeRun.Output), Error: execution.Redact(nodeRun.Error),
		Response: execution.RedactResponse(nodeRun.Response), Console: execution.Redact(nodeRun.Console),
		AILog:     aiCallLog(nodeRun.AILog),
		StartedAt: nodeRun.StartedAt, FinishedAt: nodeRun.FinishedAt,
	}
}

// TriggerCoordinator registers and unregisters a workflow's triggers with the
// remote services they depend on.
//
// Declared here rather than taking *webhook.Coordinator so the handler package
// does not depend on the webhook package, and so a test can supply one.
type TriggerCoordinator interface {
	Activated(ctx context.Context, tenantID, workflowID string, declared map[string]string) ([]webhook.Notice, error)
	Deactivated(ctx context.Context, tenantID, workflowID string, declared map[string]string)
}

// WithSessionMemory attaches the agent conversation store, so deleting a
// workflow also drops its sessions.
func (handler *Workflows) WithSessionMemory(sessions SessionForgetter) *Workflows {
	handler.sessions = sessions
	return handler
}

// WithTriggers attaches the lifecycle coordinator.
func (handler *Workflows) WithTriggers(coordinator TriggerCoordinator) *Workflows {
	handler.triggers = coordinator
	return handler
}

// WithActivationAdvisor adds what an advisor says about a revision to the
// notices of its activation.
func (handler *Workflows) WithActivationAdvisor(advisor activation.Advisor) *Workflows {
	handler.advisor = advisor
	return handler
}

// WithIdempotency attaches the request idempotency service. Without it a
// request that carries an Idempotency-Key is refused rather than run
// unprotected.
func (handler *Workflows) WithIdempotency(service *idempotency.Service) *Workflows {
	handler.idempotency = service
	return handler
}

// WithCredentials gives the handler the credential store a confined caller's
// document is checked against.
func (handler *Workflows) WithCredentials(store repository.CredentialRepository) *Workflows {
	handler.credentials = store
	return handler
}

// WithRateLimiter bounds the run API per tenant. A nil limiter is ignored.
func (handler *Workflows) WithRateLimiter(limiter RateLimiter) *Workflows {
	if limiter != nil {
		handler.rateLimiter = limiter
	}
	return handler
}

// WithEndpointAddress names the API host in the endpoint addresses this
// handler gives.
func (handler *Workflows) WithEndpointAddress(address endpointaddr.Address) *Workflows {
	handler.address = address
	return handler
}

// WithCodeChecker lets the validate operation compile Go Code nodes.
func (handler *Workflows) WithCodeChecker(checker CodeChecker) *Workflows {
	handler.code = checker
	return handler
}

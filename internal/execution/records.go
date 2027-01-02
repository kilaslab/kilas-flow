// Package execution owns durable workflow-run and node-run records.
package execution

import (
	"encoding/json"
	"time"
)

// Status is shared by executions and node runs.
type Status string

// DestinationInclusive and DestinationExclusive are the two ways a partial run
// treats its destination node.
const (
	DestinationInclusive = "inclusive"
	DestinationExclusive = "exclusive"
)

const (
	StatusQueued     Status = "queued"
	StatusRunning    Status = "running"
	StatusCancelling Status = "cancelling"
	// StatusWaiting is a suspended execution: it holds no worker and no
	// lease, and ClaimNext cannot see it until a resume re-queues it.
	// Non-terminal, so the live event feed stays open across the wait
	// rather than closing and forcing a reconnect.
	StatusWaiting   Status = "waiting"
	StatusSucceeded Status = "succeeded"
	// StatusSkipped is a node the runner never invoked because no incoming item
	// channel delivered anything — the untaken arm of a branch. It is neither a
	// success nor a failure, and recording it as either would misread a pruned
	// branch as one that ran.
	StatusSkipped Status = "skipped"
	// StatusPinned is a node the runner never invoked because the workflow
	// pins its data: the pinned items were fed as its output. A success the
	// node did not earn would hide that it never ran at all.
	StatusPinned Status = "pinned"
	// StatusReused is a node a partial run never invoked because the output it
	// produced in an earlier run still held: that output was fed as its own.
	// Like pinned, a success the node did not earn in this run, and marked so.
	StatusReused    Status = "reused"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// Trigger identifies how a workflow execution was requested.
type Trigger string

const (
	TriggerManual   Trigger = "manual"
	TriggerWebhook  Trigger = "webhook"
	TriggerSchedule Trigger = "schedule"
	// TriggerPoll is a run a trigger that polls started, such as Gmail's.
	TriggerPoll Trigger = "poll"
	// TriggerQueue is a run started by a message a trigger consumed from a
	// message broker, such as RabbitMQ's or Kafka's.
	TriggerQueue Trigger = "queue"
	// TriggerHostEvent is a run the host started by publishing an event
	// through POST /api/v1/events.
	//
	// Its own value rather than reusing webhook: a host event arrives
	// authenticated as the tenant rather than over a minted route, and a
	// history that labelled it "webhook" would send a reader looking for a
	// delivery that never happened.
	TriggerHostEvent Trigger = "hostEvent"
	// TriggerTool is a run the host's own agent started by calling the
	// workflow as a tool, through POST /api/v1/tools/{name}/call.
	TriggerTool Trigger = "tool"
	// TriggerSubworkflow is a run another workflow started.
	//
	// Its own value rather than reusing manual: a sub-workflow run has a parent
	// and is not something a person asked for directly, and a history that
	// labelled it "manual" would be telling the reader a lie about who ran it.
	TriggerSubworkflow Trigger = "subworkflow"
)

// EndedWait is an answered wait that nobody goes on from any more, or none when its ID is
// zero. Left is what stays in the place of its run's data.
type EndedWait struct {
	ID   uint
	Left []byte
}

// Record is a redaction-ready execution record pinned to one immutable
// workflow revision. Input, output, and error must already be safe to persist.
type Record struct {
	ID                string  `json:"id"`
	TenantID          string  `json:"tenantId"`
	WorkflowID        string  `json:"workflowId"`
	WorkflowVersionID string  `json:"workflowVersionId"`
	Status            Status  `json:"status"`
	Trigger           Trigger `json:"trigger"`
	// TriggerNodeID names the trigger node this run started from.
	//
	// A workflow may declare several trigger roots and only one fires on a
	// given run, so `trigger` alone — manual, webhook or schedule — no longer
	// says which. It is empty for a run that starts from every root, which is
	// what a manual run means.
	TriggerNodeID string `json:"triggerNodeId,omitempty"`
	// DestinationNodeID is the node a partial manual run stops at: only that
	// node and what it needs ran. Empty for a run of the whole graph.
	DestinationNodeID string `json:"destinationNodeId,omitempty"`
	// DestinationMode says whether the destination itself ran: "inclusive",
	// or "exclusive" for a run of only the nodes before it. Empty with no
	// destination.
	DestinationMode string `json:"destinationMode,omitempty"`
	// ReusedExecutionID is the earlier run whose node outputs a partial run
	// was allowed to reuse instead of executing those nodes again. Empty when
	// there was none to build on.
	ReusedExecutionID string `json:"reusedExecutionId,omitempty"`
	// Draft marks a run of a document that was never saved as a revision: the
	// editor's unsaved canvas. WorkflowVersionID then names the revision that
	// was the latest when the run was queued, not the document that ran.
	Draft bool `json:"draft,omitempty"`
	// Test is true for a manual run its caller marked as a trial: the pack
	// requests it makes carry X-KilasFlow-Execution-Test: true and
	// $execution.test reads true, so a host API can answer without acting.
	// A sub-workflow or error workflow a test run starts is a test run too.
	Test bool `json:"test,omitempty"`
	// FromStaging is true for a run that a run on staging started, at any depth:
	// a sub-workflow or an error workflow has a side of its own only where it
	// names something the whole workspace shares, such as an event channel.
	FromStaging bool `json:"-"`
	// Recovered is set only on the record a claim hands its worker, and only
	// when that claim took the run over from a worker whose lease expired. It
	// is a fact about one claim, not about the run, so it is never stored or
	// served.
	Recovered bool `json:"-"`
	// ParentExecutionID is the run that called this one, for a sub-workflow.
	//
	// Empty for every other kind. It is what makes a chain of calls readable
	// in history: without it a sub-workflow execution is an orphan that appears
	// beside its parent with nothing saying they belong together.
	ParentExecutionID string `json:"parentExecutionId,omitempty"`
	// RetryOf is the execution this one retries.
	//
	// Empty for every run nobody asked to retry. It is an identifier and not a
	// foreign key: deleting the original must not take its retries with it,
	// so a retry may name a run that is no longer there.
	RetryOf string          `json:"retryOf,omitempty"`
	Input   json.RawMessage `json:"input,omitempty"`
	// InputLeftOut is how many bytes of input a claimed run has that were not read with
	// it, because they are many. Input is empty then.
	InputLeftOut            int64           `json:"-"`
	Output                  json.RawMessage `json:"output,omitempty"`
	Error                   json.RawMessage `json:"error,omitempty"`
	StartedAt               time.Time       `json:"startedAt"`
	FinishedAt              *time.Time      `json:"finishedAt,omitempty"`
	CancellationRequestedAt *time.Time      `json:"cancellationRequestedAt,omitempty"`
	NodeRuns                []NodeRun       `json:"nodeRuns,omitempty"`
	// ActorKind, ActorLabel, ActorKeyID and ActorID are who queued a manual run
	// or a retry: "user", "key" or "embed", with the label, key identifier, or
	// host user identifier beside it. Empty for a trigger-started run and for
	// every run queued before attribution existed.
	ActorKind  string `json:"actorKind,omitempty"`
	ActorLabel string `json:"actorLabel,omitempty"`
	ActorKeyID string `json:"actorKeyId,omitempty"`
	ActorID    string `json:"actorId,omitempty"`
	// CustomData is what the workflow said about its own run with an
	// Execution Data node, and the host when it started it: at most MaxCustomDataEntries keys. It is stored
	// beside the execution rather than in its row, read with it, and deleted
	// with it. Nil when the run saved none.
	CustomData map[string]string `json:"customData,omitempty"`
	// StaticData is what a run that ends leaves in its workflow's static data, and
	// nil when it changed nothing. It is set only to be stored with the end, unless
	// the run was cancelled by then: whatever starts once the run is over finds it.
	StaticData json.RawMessage `json:"-"`
	// LastWait is the wait that a run which ends went on from last, and is set only to be
	// stored with the end, as StaticData is.
	LastWait EndedWait `json:"-"`
	// LeaseOwner is an internal fencing token copied from durable storage when
	// a worker claims a record. It is intentionally never part of the API.
	LeaseOwner string `json:"-"`
	// redactedOutput is Output where an ItemEncoder wrote it (see
	// SetRedactedOutput).
	redactedOutput Redacted
}

// SetRedactedOutput sets the output from a text that holds no credential, so
// neither the store nor the live event need look for one in it again.
func (record *Record) SetRedactedOutput(output Redacted) {
	record.Output, record.redactedOutput = output.JSON(), output
}

// RedactedOutput returns what SetRedactedOutput was given. Output may have
// been replaced since; RedactOnce tells.
func (record *Record) RedactedOutput() Redacted { return record.redactedOutput }

// Outline returns the run without what it and its steps took in and gave out.
func (record Record) Outline() Record {
	record.Input, record.Output, record.redactedOutput = nil, nil, Redacted{}
	runs := make([]NodeRun, len(record.NodeRuns))
	for index, run := range record.NodeRuns {
		run.Input, run.Output, run.Response, run.Console, run.AILog = nil, nil, nil, nil, nil
		run.redactedInput, run.redactedOutput = Redacted{}, Redacted{}
		runs[index] = run
	}
	record.NodeRuns = runs

	return record
}

// NodeRun is one attempt to execute a node inside an execution. The sequence
// keeps logs deterministic even when later scheduling becomes concurrent.
type NodeRun struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenantId"`
	ExecutionID string `json:"executionId"`
	NodeID      string `json:"nodeId"`
	Attempt     int    `json:"attempt"`
	// RunIndex is the Nth time this node ran in the execution, distinct from
	// Attempt, which counts retries of one run.
	RunIndex   int             `json:"runIndex"`
	Sequence   int             `json:"sequence"`
	Status     Status          `json:"status"`
	Input      json.RawMessage `json:"input,omitempty"`
	Output     json.RawMessage `json:"output,omitempty"`
	Error      json.RawMessage `json:"error,omitempty"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
	// Response is the HTTP answer this node produced for a caller waiting on
	// the run — a Respond to Webhook node's status, headers and body.
	//
	// It lives on the run rather than in the item stream, because n8n passes a
	// Respond node's items through unchanged and a `$response` field on them
	// reached every downstream node's `$json`. It is persisted rather than only
	// published because the cross-process event relay carries identifiers
	// alone: a boundary running in another process never sees the event's data,
	// and without this column a split api+worker deployment answered a
	// responseNode webhook with an empty 200 (BUG-cq4yk3).
	Response json.RawMessage `json:"response,omitempty"`
	// Console is what the node's code printed — a Code node's console lines,
	// with a flag for output past its console limit that was dropped.
	//
	// It is persisted with the trace row for the same reason Response is: the
	// live event reaches only this process's subscribers, and an execution
	// read later, or from another process, still has to show it.
	Console json.RawMessage `json:"console,omitempty"`
	// AILog is the model and tool calls an AI node made while it ran: each
	// call's messages or input, its response or output, token usage and
	// duration, bounded in size and scrubbed of the node's resolved secrets
	// before it reaches here (see internal/ai's CallLog).
	//
	// It is a column of the node run's own row, so it is tenant-scoped, read,
	// retained, deleted and purged exactly as the run is.
	AILog json.RawMessage `json:"aiLog,omitempty"`
	// LeaseOwner fences trace writes to the worker claim that produced them.
	LeaseOwner string `json:"-"`
	// redactedInput and redactedOutput are Input and Output where an
	// ItemEncoder wrote them (see SetRedacted).
	redactedInput, redactedOutput Redacted
}

// SetRedacted sets the input and output from texts that hold no credential, so
// the store need not look for one in them again.
func (nodeRun *NodeRun) SetRedacted(input, output Redacted) {
	nodeRun.Input, nodeRun.redactedInput = input.JSON(), input
	nodeRun.Output, nodeRun.redactedOutput = output.JSON(), output
}

// Redacted returns what SetRedacted was given. Input and Output may have been
// replaced since; RedactOnce tells.
func (nodeRun *NodeRun) Redacted() (input, output Redacted) {
	return nodeRun.redactedInput, nodeRun.redactedOutput
}

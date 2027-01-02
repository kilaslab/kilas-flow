// Package engine executes compiled KilasFlow workflow graphs.
package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// WorkflowCall is one Execute Workflow node's request.
type WorkflowCall struct {
	// WorkflowID is the workflow to run. It is always resolved inside the
	// calling execution's tenant, so an ID from another tenant does not exist.
	WorkflowID string
	// Items are what the sub-workflow's trigger emits.
	Items []workflow.Item
	// Wait is whether the caller needs the sub-workflow's output.
	//
	// Without it the child still runs to completion first; its items are simply
	// not handed back.
	Wait bool
	// Detach queues the sub-workflow as a run of its own and returns at once,
	// with the run's ID and no items. Whether it succeeds is not the caller's
	// to know: it is retried, recorded and reported as any other run is.
	Detach bool
	// Key tells this call from the node's others in the same run. A detached
	// call made again with the same key and input starts nothing new.
	Key string
}

// WorkflowCallResult is what a sub-workflow handed back.
type WorkflowCallResult struct {
	ExecutionID string
	Items       []workflow.Item
}

// WorkflowInvoker runs another workflow of the same tenant.
type WorkflowInvoker interface {
	InvokeWorkflow(ctx context.Context, parent ExecutionContext, call WorkflowCall) (WorkflowCallResult, error)
}

// WorkflowDescriber reads the trigger another workflow of the same tenant
// starts from when it is called, so a caller can learn what it expects before
// calling it: an agent's Workflow Tool offers the model the inputs the target
// declares instead of an open object the model has to guess the names for.
//
// Optional beside WorkflowInvoker rather than part of it, because only that
// tool reads it. False with no error means the target starts from no
// sub-workflow trigger of its own; a target that is not active reports
// repository.ErrNotFound, the same refusal a call to it gets.
type WorkflowDescriber interface {
	SubworkflowTrigger(ctx context.Context, parent ExecutionContext, workflowID string) (workflow.Node, bool, error)
}

// SubworkflowError is a sub-workflow that was found and ran, and failed.
//
// Typed so a caller can tell it from a call that never started — a target that
// is not active, a cycle, the depth limit — which is the author's to fix. This
// one may be the caller's own input: an agent hands the model the child's
// error so it can retry with other arguments rather than give up.
type SubworkflowError struct {
	WorkflowID string
	Err        error
}

func (failure *SubworkflowError) Error() string {
	// Named with the workflow, because "node X failed" inside a sub-workflow
	// reads as a failure of the caller otherwise.
	return fmt.Sprintf("sub-workflow %q failed: %v", failure.WorkflowID, failure.Err)
}

func (failure *SubworkflowError) Unwrap() error { return failure.Err }

// ExecutionContext is the identity a node may read: the `$execution`
// expression root exposes ID, Mode and the resume links, while tenant and
// workflow are available to executors that need to scope storage, such as
// agent memory.
type ExecutionContext struct {
	ID   string
	Mode string
	// Test marks a run its caller flagged as a trial ($execution.test). Every
	// pack request carries it as X-KilasFlow-Execution-Test, and a
	// sub-workflow or error workflow the run starts inherits it.
	Test       bool
	TenantID   string
	WorkflowID string
	// ResumeURL is the per-run machine resume link ($execution.resumeUrl). It
	// is minted before the graph runs so a workflow can send it before
	// suspending; a run that never suspends discards its token and the link
	// answers 404. Empty when the service composed no links.
	ResumeURL string
	// ApprovalURL is the human page for the same token
	// ($execution.approvalUrl). Empty alongside ResumeURL.
	ApprovalURL string
	// ResumeFormURL is the hosted form page for the same token
	// ($execution.resumeFormUrl): where a Wait set to resume on a form, or a
	// Form node's next page, is filled in. Empty alongside ResumeURL.
	ResumeFormURL string
	// questionSecret is what this leg's question URLs are derived from
	// (QuestionURL). Unexported, so no executor and no expression reads it.
	questionSecret string
	// claims is who the run is to the history of its Remove Duplicates nodes, and
	// those of the sub-workflows it calls (DedupeClaimant).
	claims *runClaims
	// ParentID is the execution that called this one, for a sub-workflow run.
	ParentID string
	// RetryOf is the execution this run retries, for a retry: it starts from
	// the original's trigger item, but nobody who sent that item is waiting
	// on it any more (Respond to Chat refuses to wait in one).
	RetryOf string
	// ActorKind is who queued a manual run or a retry (execution.Record's
	// ActorKind): user for a signed-in person, key for an API key, embed for
	// an embed session. Empty for trigger-started runs.
	ActorKind string
	// ActorID is the host's identifier for the user an embed session acted
	// for, empty when the host named none and for every other kind.
	ActorID string
	// Stack is the workflow IDs already on the call chain, outermost first,
	// including this one.
	//
	// A stack beside a depth counter rather than instead of one. A counter alone
	// lets A→B→A→B run all the way to the limit and spend the whole budget
	// before failing; the stack refuses the second A immediately and can name
	// the cycle in the error, which is the difference between a message someone
	// can act on and a message that says a number was exceeded. Chains of
	// distinct workflows that never repeat are still capped by
	// MaxWorkflowCallDepth.
	Stack []string
	// Staging is what a run on a workflow's staging side may reach in place of
	// what its workflow names. Nil in production, where a run uses what it
	// names. Whatever finds a credential, data table, collection or workflow for
	// a node asks it.
	Staging *workflow.StagingScope
	// FromStaging is set on staging and in every run that one starts, at any
	// depth. A called workflow has credentials and data of its own, and no
	// Staging, but what the workspace shares by name keeps the caller's side.
	FromStaging bool
}

// NodeEvent is a nested occurrence an executor publishes while it runs, such
// as an agent's model turn or tool call.
//
// It exists so a long-running node can report progress through the one
// standardized execution event channel instead of inventing its own.
type NodeEvent struct {
	NodeID string
	Name   string
	Detail json.RawMessage
}

// ResponseEventName is the nested event under which a node hands over the HTTP
// answer it produced for a caller waiting on this run.
//
// The name lives here rather than in the boundary that reads it because the
// runner is what makes the answer durable: it is captured while the node runs
// and written with the node's own trace row. That copy is what a boundary in
// another process answers from, since the cross-process relay carries event
// identifiers alone — a node's data can exceed PostgreSQL's NOTIFY payload cap.
const ResponseEventName = string(events.WebhookResponse)

// ConsoleEventName is the nested event under which a Code node hands over what
// its code printed. Like a response it is captured while the node runs and
// written with the node's own trace row, so an execution read later, or from
// another process, still shows it.
const ConsoleEventName = "code.console"

// ChatMessageEventName is the nested event under which a Respond to Chat node
// hands over the message it sends. It is captured into the node's trace row
// as its Response, as a webhook answer is, so the public chat reads the
// message from the run's record, in whichever process the run ran.
const ChatMessageEventName = "chat.message"

// ConsoleLine is one line a node's code printed.
type ConsoleLine struct {
	// Level is log, info, warn, error or debug.
	Level string    `json:"level"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
}

// ConsoleDetail is a ConsoleEventName event's detail, and the shape of
// NodeRun.Console.
type ConsoleDetail struct {
	Lines []ConsoleLine `json:"lines"`
	// Truncated reports that output past the node's console limit was dropped.
	Truncated bool `json:"truncated,omitempty"`
}

// NodeEventSink receives nested node events. It must never block the run: an
// implementation that cannot keep up drops rather than stalls, because event
// delivery is never allowed to gate execution.
type NodeEventSink func(NodeEvent)

// Emit is nil-safe so an executor need not guard every publish.
func (sink NodeEventSink) Emit(event NodeEvent) {
	if sink == nil {
		return
	}
	sink(event)
}

// responseCapture collects the HTTP answer a node produced while it ran.
//
// The runner wraps the run's event sink for one invocation, so the answer is
// available to attach to that node's trace row: the sink reaches this process's
// live broker, the row reaches every other process, and a split api+worker
// deployment has only the latter. The first answer wins, matching the boundary,
// which answers the caller from the first response the execution produced.
//
// It collects console output the same way, from every console event the node
// emits: a node resolved one item at a time emits one per item, and the trace
// row shows them all, in order.
//
// And an AI node's call log, from the entry each of its ai.* events carries:
// the events are the live view, and the log folded from them is what the row
// keeps (see ai.CallLog for its bounds).
type responseCapture struct {
	response json.RawMessage
	console  ConsoleDetail
	printed  bool
	// warned holds the warnings kept so far, and consoleBytes how much console
	// was: see keepConsole.
	warned       map[string]struct{}
	consoleBytes int
	calls        ai.CallLog
	called       bool
	// item is the position of the item a per-item run is resolving. The
	// executor is handed that item alone, so the calls it logs name item 0;
	// the capture moves them to the item's place in the run, or every item's
	// calls would read as the first item's.
	item int
	// whole is the input that a per-item run takes its items from.
	whole *wholeInput
	// retried is how many failed tries at the items before this one have rows.
	// Every try of a per-item run is an attempt of that one run, so its rows
	// count on from there: counted afresh for each item, two rows of one run
	// had one number, and the store told them apart by calling them two runs.
	retried int
	// secrets are the credentials each attempt of the node resolved, so a
	// logged call can be scrubbed of their values. Key-based redaction cannot
	// see a key pasted into a prompt.
	secrets []*resolvedSecrets
}

// aiEventPrefix is the namespace of the nested events an AI node publishes.
const aiEventPrefix = "ai."

// secretValues is every secret value the node has resolved so far.
func (capture *responseCapture) secretValues() []string {
	var values []string
	for _, secrets := range capture.secrets {
		values = append(values, secrets.snapshot()...)
	}
	return values
}

// sink returns the event sink the executor is handed: it records the answer and
// forwards every event, so wrapping a node's sink never costs a live update.
func (capture *responseCapture) sink(next NodeEventSink) NodeEventSink {
	return func(event NodeEvent) {
		if (event.Name == ResponseEventName || event.Name == ChatMessageEventName) && len(event.Detail) > 0 && capture.response == nil {
			capture.response = append(json.RawMessage(nil), event.Detail...)
		}
		if event.Name == ConsoleEventName && len(event.Detail) > 0 {
			var detail ConsoleDetail
			if json.Unmarshal(event.Detail, &detail) == nil && !capture.keepConsole(detail, len(event.Detail)) {
				return
			}
		}
		if strings.HasPrefix(event.Name, aiEventPrefix) && len(event.Detail) > 0 {
			// Scrubbed before it is forwarded as well as before it is kept:
			// the live feed and the stored log show the same thing.
			event.Detail = credentials.ScrubResolved(event.Detail, capture.secretValues())
			var detail struct {
				Call   *ai.CallEntry  `json:"call"`
				Nested []ai.CallEntry `json:"nested"`
			}
			if json.Unmarshal(event.Detail, &detail) == nil {
				if capture.item > 0 && (detail.Call != nil || len(detail.Nested) > 0) {
					event.Detail = rebaseCallItems(event.Detail, detail.Call, detail.Nested, capture.item)
				}
				if detail.Call != nil {
					capture.calls.Apply(*detail.Call)
					capture.called = true
				}
				for _, nested := range detail.Nested {
					capture.calls.Apply(nested)
				}
			}
		}
		next.Emit(event)
	}
}

// rebaseCallItems moves the calls an event carries to the item a per-item run
// is resolving, in the entries the capture keeps and in the event it
// forwards, so the live feed and the stored log name the same item. An event
// whose detail cannot be rewritten is forwarded as it came: the stored log is
// still right, and a live row on the wrong item beats a lost event.
func rebaseCallItems(raw json.RawMessage, call *ai.CallEntry, nested []ai.CallEntry, item int) json.RawMessage {
	if call != nil {
		call.Item += item
	}
	for index := range nested {
		nested[index].Item += item
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	if call != nil {
		encoded, err := json.Marshal(call)
		if err != nil {
			return raw
		}
		fields["call"] = encoded
	}
	if len(nested) > 0 {
		encoded, err := json.Marshal(nested)
		if err != nil {
			return raw
		}
		fields["nested"] = encoded
	}
	rewritten, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return rewritten
}

// aiLogOutput is the call log for the node's trace row, or nil when the node
// made no logged call. It is scrubbed once more with every secret the node
// resolved by the time it finished: a tool resolves its credential when it is
// invoked, which is after the event that carried its input.
func (capture *responseCapture) aiLogOutput() json.RawMessage {
	if capture == nil || !capture.called {
		return nil
	}
	encoded, err := json.Marshal(capture.calls)
	if err != nil {
		return nil
	}
	return credentials.ScrubResolved(encoded, capture.secretValues())
}

// maxCapturedConsole bounds the console kept for one node run when it arrives in
// many events. A node bounds what it prints at a time (a Code node by
// code.javascript_max_console_bytes), but one that tolerates failures runs once
// per item, and the number of items is whatever a caller sent.
const maxCapturedConsole = 1 << 20

// keepConsole adds what a node printed to its run's console and reports whether
// it did. A warning the run already carries is not repeated for each item it is
// true of, and past the bound the console says it was cut. What is not kept is
// not published live either, so the live view and the record agree. The first
// event is always kept: it is within the node's own bound.
func (capture *responseCapture) keepConsole(detail ConsoleDetail, size int) bool {
	if len(detail.Lines) == 1 && detail.Lines[0].Level == "warn" {
		if _, repeated := capture.warned[detail.Lines[0].Text]; repeated {
			return false
		}
	}
	if capture.printed && capture.consoleBytes+size > maxCapturedConsole {
		capture.console.Truncated = true
		return false
	}
	for _, line := range detail.Lines {
		if line.Level != "warn" {
			continue
		}
		if capture.warned == nil {
			capture.warned = map[string]struct{}{}
		}
		capture.warned[line.Text] = struct{}{}
	}
	capture.console.Lines = append(capture.console.Lines, detail.Lines...)
	capture.console.Truncated = capture.console.Truncated || detail.Truncated
	capture.consoleBytes += size
	capture.printed = true
	return true
}

// takeAILog is aiLogOutput, after which the capture starts empty again, for
// the reason takeConsole does: each attempt's row keeps its own calls.
func (capture *responseCapture) takeAILog() json.RawMessage {
	output := capture.aiLogOutput()
	if capture != nil {
		capture.calls, capture.called = ai.CallLog{}, false
	}
	return output
}

// takeConsole is consoleOutput, after which the capture starts empty again:
// a failed attempt's row keeps its own lines, and the next attempt's row
// starts with none of them. runPerItem shares one capture across its items,
// so a node split per item that printed and retried moves the earlier items'
// lines onto the failed attempt's row. A Data table node's warnings are the one
// case today, and they are read across every row of the node's run.
func (capture *responseCapture) takeConsole() json.RawMessage {
	output := capture.consoleOutput()
	if capture != nil {
		capture.console, capture.printed = ConsoleDetail{}, false
		capture.warned, capture.consoleBytes = nil, 0
	}
	return output
}

// consoleOutput is the console detail for the node's trace row, or nil when
// the node printed nothing.
func (capture *responseCapture) consoleOutput() json.RawMessage {
	if capture == nil || !capture.printed {
		return nil
	}
	encoded, err := json.Marshal(capture.console)
	if err != nil {
		return nil
	}
	return encoded
}

// Scrub is ScrubSecrets, or the text unchanged when there is nothing to scrub
// with.
func (request Request) Scrub(text string) string {
	if request.ScrubSecrets == nil {
		return text
	}
	return request.ScrubSecrets(text)
}

// CredentialResolver hands an executor the decrypted fields of a credential
// the node references.
//
// Executors never reach into storage themselves: keeping resolution behind
// this interface is what lets the runtime enforce tenant ownership, type, and
// domain scope in one place before a secret is ever handed out.
type CredentialResolver interface {
	ResolveCredential(ctx context.Context, credentialID string) (Credential, error)
}

// Credential is one resolved secret plus the scope that governs its use.
type Credential struct {
	ID             string
	Name           string
	Type           string
	Fields         map[string]string
	AllowedDomains []string
}

// TriggerNode is the trigger a run started from: its type and its
// parameters, read only.
type TriggerNode struct {
	Type       string
	Parameters map[string]any
}

// Request is runtime input supplied by the trigger that starts a graph, plus
// the ambient context an executor needs to resolve expressions and
// authenticate.
type Request struct {
	Input     workflow.Item
	Execution ExecutionContext
	// Partial narrows the run to what one node needs; see Partial. Nil runs
	// the whole graph of the trigger, which is what every run but an editor's
	// "Execute step" does.
	Partial *Partial
	// Env is the allowlisted environment exposed as `$env`. The runtime decides
	// what enters it; nothing reads os.Environ during execution.
	Env map[string]string
	// Vars is the tenant's variables, exposed as `$vars`. Read once when the
	// execution starts and shared, never written, by every node run.
	Vars map[string]any
	// Binaries stores and reads item payloads.
	//
	// Threaded here alongside the credential resolver and for the same reason:
	// an executor must not reach into storage on its own, so the runtime stays
	// the single place tenant scoping is enforced.
	Binaries    BinaryStore
	Credentials CredentialResolver
	// BeforeEffects is called before the run does anything a crash must not
	// make it forget; see Request.Effects. Nil for a run that is stored
	// already, which is every one but an inline run.
	BeforeEffects func(context.Context) error
	// OpenTransaction takes the transaction the node being executed has
	// started. The runner sets it for a node that is one, and ends it.
	OpenTransaction func(Transaction)
	// ReportsFailure says that the run starts an error workflow if it fails.
	ReportsFailure bool
	// Workflows runs another workflow of the same tenant.
	//
	// Threaded here beside the credential resolver and for the same reason: an
	// executor must never reach into storage itself, so the runtime stays the
	// single place tenant scoping and the call stack are enforced. Nil leaves
	// an Execute Workflow node failing with a clear message rather than
	// silently doing nothing.
	Workflows WorkflowInvoker
	// Events publishes nested progress from inside a node.
	Events NodeEventSink
	// ScrubSecrets withholds the secret values of the credentials this node
	// has resolved from a piece of text. An executor that publishes text a
	// model or a tool produced runs it through this before cutting it to a
	// size limit, since a secret cut in half no longer matches. Nil outside a
	// node invocation; use Scrub, which is nil-safe.
	ScrubSecrets func(text string) string
	// NodeRunSink is called with every trace row the moment it is appended,
	// with its index in completion order, so a service can persist progress
	// while the execution is still running. Nil is a no-op.
	NodeRunSink func(index int, run NodeRun)
	// NodeStartSink is called with a node's ID just before its executor runs,
	// so a service can announce a node that has started — the half of live
	// progress a completed-row sink cannot report. Nil is a no-op.
	NodeStartSink func(nodeID string)
	// Now is the clock trace rows are timed against, so a node run says when
	// it started and when it finished. Nil reads the wall clock; the service
	// passes its own, which a test moves by hand.
	Now func() time.Time
	// Log is where the runner reports a panic. Nil is the default logger.
	Log *slog.Logger
	// NodeOutputs maps a completed node's display name to its first output
	// item, backing the `$node` expression root. The runner fills it as the
	// graph progresses, so a node only ever sees nodes that ran before it.
	NodeOutputs map[string]map[string]any
	// NodeItems is the same nodes with their `json` wrapper and their whole
	// item list, backing `$('Name')` and `$node["Name"].json.…`. It is filled
	// alongside NodeOutputs rather than replacing it, so an expression written
	// either way resolves.
	NodeItems map[string]expression.NodeItem
	// lineage is the run's recorded outputs, which `$('X').item` walks back
	// through item by item (see lineageView). The runner sets it; a request
	// built anywhere else has none and pairs by origin alone, as before.
	lineage *lineageView
	// inputs is what $input reads, made once for each invocation. A request
	// built anywhere else has none and makes it for every item.
	inputs *inputView
	// results counts what the expressions of the run made, its sub-workflows'
	// too.
	results *expression.Results
	// done is when the node's time is up or its run is cancelled, which ends an
	// expression that is still being worked out.
	done <-chan struct{}
	// NodeBranches is, by name, the output of each earlier node that the node
	// being executed is connected to, which `$('Name').all()`, `.first()` and
	// `.last()` read when not told another: n8n's default. A node missing
	// from it reads its first output. The runner sets it per invocation.
	NodeBranches map[string]int
	// previous is the node that leads to the one being executed, for an item that
	// does not say where it came from.
	previous *expression.PreviousNode
	// ParameterLabel names a place in the parameters of the node being
	// executed the way the editor labels it, so an expression that fails
	// there names the field (`Fields to Set → x`) rather than its stored path.
	// The runner sets it per invocation, from the node's definition; nil keeps
	// the stored path. See expression.Context.ParameterLabel.
	ParameterLabel func(path []any, template string) string
	// memory counts what the node's expressions make.
	memory *expression.Memory
	// Workflow identifies the workflow, backing `$workflow`.
	Workflow expression.WorkflowContext
	// Trigger is the node this run started from, for a node that answers its
	// trigger and must know how (Respond to Chat reads the Chat Trigger's
	// response mode). Empty for a run whose trigger the document no longer
	// holds. A called sub-workflow carries its own trigger (the one its call
	// selected, normally an Execute Workflow Trigger), never its caller's.
	Trigger TriggerNode
	// NodeState is per-node memory the runner owns for the whole execution,
	// keyed by node ID.
	//
	// A node that needs to remember something between its own invocations — a
	// loop's cursor is the one node that does — reads and writes its entry
	// here. Keeping it in the runner rather than on the items the node emits
	// is what makes it survive a body node that replaces an item's fields
	// entirely, which is exactly how n8n's Split In Batches keeps its cursor in
	// node context. An executor may mutate its own node's map in place; the
	// runner passes the same map to every invocation of that node and persists
	// it with the wait checkpoint.
	NodeState map[string]map[string]any
	// TriggerNodeID names the trigger this execution starts from.
	//
	// A workflow may declare several — a webhook beside a nightly schedule is
	// the standard shape — and only one of them fires on any given run. Without
	// this, every root's executor would run seeded with the same item, so a
	// schedule trigger would fire on a webhook delivery.
	//
	// Empty means every root, which is the default a manual run keeps and what
	// preserves today's behaviour for a single-root graph. A manual run that
	// names a trigger carries the user's choice here instead, so a workflow
	// that declares several runs the one they picked rather than all of them.
	TriggerNodeID string
	// inputCounted is set where the run's memory has the input already.
	inputCounted bool
	// RunIndex is the Nth time the node being executed runs in this
	// execution, counting from zero, backing `$runIndex`. The runner sets it
	// per invocation.
	RunIndex int
	// TolerateItemFailures reports that the node's failures are tolerated
	// (its onError is not stop). A whole-batch node that runs its items one
	// at a time then runs every item and reports which failed as
	// ItemOutcomes, rather than stopping at the first failure. The runner
	// sets it per invocation.
	TolerateItemFailures bool
	// ItemOffset is where the first item of this call stands in the node's
	// whole input: zero, unless the runner hands over one item at a time. A
	// node that names its work by item adds it to the item's own index.
	ItemOffset int
	// whole is that input, for expressions: `$itemIndex` and `$input` read the same
	// whether the node gets its items together or one at a time.
	whole *wholeInput
	// ToolItemIndex is the place of the item that an agent is answering among the
	// agent's items, for a call of one of its tools. The tool is handed that item
	// alone, and `$itemIndex` and the pairing by position go by its place. Zero for
	// every other call.
	ToolItemIndex int
	// ToolItems are those items of the agent, for a tool that names another one than
	// its own. Nil where they are not known.
	ToolItems []workflow.Item
	// StaticData is the workflow's static data for this execution, shared by
	// every node that reads it. The runner gives a request without one an
	// empty handle that lives as long as the run.
	StaticData *StaticData
	// Dedupe keeps what Remove Duplicates nodes saw in earlier executions of
	// the workflow, under Execution's tenant and workflow. Nil means this
	// server keeps no such history, and a node that needs it fails saying so.
	Dedupe DedupeStore
	// CustomData saves what an Execution Data node says about this run, on
	// the execution Execution names. Nil means this server keeps no custom
	// execution data, and such a node fails saying so.
	CustomData CustomDataStore
	// SendEvents publishes to the event streams that are open in the run's own
	// tenant, for the Send Event node. Nil means this server has none, and
	// such a node fails saying so.
	SendEvents func(events []eventstream.Event) error
	// Workspace is the tenant this run belongs to, its workflows and
	// executions, for the KilasFlow node. The runtime binds it to
	// Execution's tenant; nil means this server lets no workflow manage its
	// workspace, and such a node fails saying so.
	Workspace Workspace
	// FromAIArguments is what an AI agent supplied for the one tool call this
	// request serves, when an agent runs an ordinary node's executor as a tool.
	// ExpressionContext hands it to every expression the node resolves, so
	// `$fromAI('key')` reads the model's value as data. The runner never sets
	// it: outside a tool call `$fromAI` stays an error. It is non-nil for every
	// tool call, even one with no arguments, so an executor can tell it is
	// running as a tool (the Gmail node then skips its item fallbacks).
	FromAIArguments map[string]any
	// Resumed is set for the one execution that continues a wait the node
	// asked for with SuspendError.Reenter. The executor goes on from the state
	// it left instead of starting its work over. Nil for every other one.
	Resumed *ResumedCall
}

// ResumedCall is what a node that asked to be run again after its wait is
// given.
type ResumedCall struct {
	// State is SuspendError.Reenter as the node left it.
	State json.RawMessage
	// Answer is what ended the wait: the fields a hosted page recorded, or the
	// call the resume URL received.
	Answer map[string]any
	// Expired says the deadline passed and nobody answered; Answer is empty.
	Expired bool
}

// BinaryStore is the slice of the payload store an executor may use.
//
// Scoped to this execution by the runtime before an executor sees it, so a node
// cannot read another tenant's payload even by holding its reference.
type BinaryStore interface {
	Put(name, mediaType string, body io.Reader) (workflow.BinaryRef, error)
	Get(id string) (io.ReadCloser, workflow.BinaryRef, error)
}

// Executor runs one registered node using its compiled configuration.
type Executor interface {
	Execute(context.Context, workflow.IRNode, workflow.NodeInput, Request) (workflow.NodeOutput, error)
}

// ExecutorFunc adapts a function to Executor.
type ExecutorFunc func(context.Context, workflow.IRNode, workflow.NodeInput, Request) (workflow.NodeOutput, error)

func (fn ExecutorFunc) Execute(ctx context.Context, node workflow.IRNode, input workflow.NodeInput, request Request) (workflow.NodeOutput, error) {
	return fn(ctx, node, input, request)
}

// Registry maps opaque, server-owned executor IDs to implementations.
type Registry struct {
	executors map[string]Executor
}

// NewRegistry creates an empty immutable-at-runtime executor registry.
func NewRegistry() *Registry {
	return &Registry{executors: make(map[string]Executor)}
}

// Register binds an executor ID during application composition.
func (registry *Registry) Register(id string, executor Executor) error {
	if registry == nil || id == "" || executor == nil {
		return fmt.Errorf("engine executor ID and implementation are required")
	}
	if _, found := registry.executors[id]; found {
		return fmt.Errorf("engine executor %q is already registered", id)
	}
	registry.executors[id] = executor
	return nil
}

// Lookup returns a registered executor. It is exported so a test can run the
// exact binding the engine would, rather than constructing an executor a
// different way and asserting on something the engine never uses.
// Registered lists every bound executor ID, in a stable order.
//
// It exists so a test can assert the reverse of the binding invariant: an
// executor nobody points at is dead code left behind by a rename.
func (registry *Registry) Registered() []string {
	if registry == nil {
		return nil
	}
	ids := make([]string, 0, len(registry.executors))
	for id := range registry.executors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (registry *Registry) Lookup(id string) (Executor, bool) {
	if registry == nil {
		return nil, false
	}
	executor, found := registry.executors[id]
	return executor, found
}

// NodeRun is the deterministic in-memory result of one node invocation.
// Durable storage is injected later at the service boundary.
type NodeRun struct {
	NodeID string
	Input  workflow.NodeInput
	Output workflow.NodeOutput
	Error  error
	// texts is how long the texts of Input and Output are, if known.
	texts rowTexts
	// Attempt is 1 for a first try and increments per retry. Every attempt is
	// its own row: the persistence layer has carried an Attempt column with a
	// unique index on (execution, node, attempt) since V1, and the service
	// hardcoded 1 into it.
	Attempt int
	// RunIndex is the Nth time this node ran in this execution, counting from
	// zero. It is deliberately separate from Attempt: attempt means "this is
	// retry N of the same run", run index means "this is the Nth time the node
	// ran", and conflating them makes a retry inside a loop unrepresentable.
	RunIndex int
	// Skipped marks a node the runner did not invoke because no incoming item
	// channel delivered anything — the untaken arm of a branch.
	//
	// It is recorded rather than omitted. A node that simply vanished from the
	// trace would make an execution look as though the branch never existed,
	// and the difference between "did not run" and "ran and produced nothing"
	// is exactly what someone reading a branch needs to see.
	Skipped bool
	// Pinned marks a node the runner did not invoke because the workflow pins
	// its data: the pinned items were fed as its output. Like Skipped, it is
	// recorded rather than omitted, so a trace reader can tell a node that
	// never ran from one that did.
	Pinned bool
	// Reused marks a node a partial run did not invoke because an earlier
	// run's output for it still holds: that output was fed as its own.
	Reused    bool
	ErrorCode string
	// Response is the HTTP answer this node produced for a caller waiting on
	// the run, captured from the node's own ResponseEventName event so it can
	// be persisted with the run. It is what a boundary in another process
	// answers from — the live relay carries identifiers, not data.
	Response json.RawMessage
	// Console is what the node's code printed, a ConsoleDetail captured from
	// its ConsoleEventName events. Nil when it printed nothing.
	Console json.RawMessage
	// AILog is the model and tool calls an AI node made, an ai.CallLog
	// captured from its ai.* events. Nil when it made none.
	AILog json.RawMessage
	// StartedAt and FinishedAt are when the invocation this row records began
	// and ended, on the request's clock. The runner stamps them because it is
	// the only place that sees the node start: the service renders the row
	// after the node has finished, and stamping it there is what gave every
	// node, a 30 s agent included, a duration of 0 ms. A row for something
	// that never ran — a skipped branch, a refused resume — takes no time, and
	// starts when it finishes.
	StartedAt  time.Time
	FinishedAt time.Time
}

// Result contains node data in execution order and outputs of graph leaves.
type Result struct {
	NodeRuns []NodeRun
	Output   map[string]workflow.NodeOutput
	// StaticData is the run's handle on the workflow's static data, which
	// the service saves when the run qualifies.
	StaticData *StaticData
	// memory counts what the run holds, this result included.
	memory *runMemory
}

// Runner schedules a compiled DAG. Nodes inside one execution run in stable
// topological order, eliminating race-dependent item concatenation while the
// service can still run independent executions concurrently.
type Runner struct {
	executors *Registry
}

// The errors of a node whose executor panicked, and of a run that did so
// anywhere else.
var (
	errNodePanicked = fmt.Errorf("the node %w", panics.ErrStopped)
	errRunPanicked  = fmt.Errorf("the run %w", panics.ErrStopped)
)

func NewRunner(executors *Registry) *Runner {
	return &Runner{executors: executors}
}

// preparedGraph is the scheduling shape of one compiled run: the live nodes and
// their edges partitioned both ways. Both lists are sorted once, here, because
// the scheduler reads them in the order n8n would.
// Partial is a run that stops at one node: the editor's "Execute step" and
// "execute previous nodes".
//
// Only the destination and the nodes it needs execute. The walk goes back
// from the destination and stops at a node whose output is already known — a
// pinned one, or one named in Reused — which then starts the run by replaying
// that output instead of executing, so nothing above it runs either.
type Partial struct {
	// DestinationNodeID is the node the run stops at.
	DestinationNodeID string
	// Exclusive stops before the destination: its item inputs are produced
	// and the destination itself is left alone.
	Exclusive bool
	// Reused is, by node ID, the whole output a node produced in an earlier
	// run of the same graph. The caller decides which outputs still hold; the
	// runner only replays them.
	Reused map[string]workflow.NodeOutput
}

type preparedGraph struct {
	nodes    map[string]workflow.IRNode
	incoming map[string][]workflow.IREdge
	outgoing map[string][]workflow.IREdge
	// fedBy is the nodes that feed each node's items on the canvas, where incoming does
	// not say: in a partial run nothing feeds a replayed node, and a preview has no more.
	fedBy map[string][]string
	// listed is each edge's position in the compiled graph, which keeps the
	// order the workflow lists its connections in. Delivery does not follow
	// it, so a cosmetic reordering of the saved JSON cannot reorder an agent's
	// tools; the `$('X')` walk does, because n8n's does (connectedOutputs).
	listed map[workflow.IREdge]int
	// polls maps each Wait a loop passes through to the nodes of that loop
	// (workflow.PollGroups): the Waits whose passes the runner counts.
	polls map[string]map[string]bool
	// repeats maps each node of a loop that ends through a branch, with no
	// Wait or Loop Over Items to bound it, to the nodes of that loop
	// (workflow.RepeatGroups): the nodes whose runs the runner counts.
	repeats map[string]map[string]bool
	// bodies maps each Loop Over Items node to the nodes that loop with it
	// (workflow.LoopBodies): the polls and repeats whose counts its batches
	// start afresh.
	bodies map[string]map[string]bool
	// steps maps each transaction to the nodes that run in it
	// (workflow.TransactionSteps).
	steps map[string]map[string]bool
	// attached is steps with the models and tools they use, which may start
	// while the transaction is open.
	attached map[string]map[string]bool
	// plans is how each node is run.
	plans map[string]*nodePlan
	// roots are the nodes nothing feeds, in the order they start (see seed).
	roots []string
	// acting and branches are worked out ahead for a graph that many runs share
	// (Prepared.forMany), and nil in one that is made for a single run. acting has
	// the nodes that are not harmless, and branches the connectedOutputs of each.
	acting   map[string]bool
	branches map[string]map[string]int
	roundsOf
}

// delivers reports whether an edge hands its target the items that start it, as
// opposed to configuring it.
//
// A main edge does. So does a document edge into a node that takes no items,
// which is how a data loader hands what it read to a vector store: the store has
// nothing else that could start it, so it runs when documents arrive, once for
// each batch of them, and not at all when none do. A model, a memory, a tool or
// an embeddings node is configuration, and its edge never delivers.
func (graph preparedGraph) delivers(edge workflow.IREdge) bool {
	return edge.Kind == workflow.ConnectionMain || edge.Hands(graph.nodes[edge.Target.NodeID].Definition)
}

// collects reports a node that several document edges deliver to, such as a
// store with two loaders. It waits for all of them, because started once per
// loader a store that clears itself first would drop what the other one stored.
// A loader that can no longer run does not hold it up; see late.
func (graph preparedGraph) collects(nodeID string) bool {
	sources := 0
	for _, edge := range graph.incoming[nodeID] {
		if edge.Kind == workflow.ConnectionDocument && graph.delivers(edge) {
			sources++
		}
	}
	return sources > 1
}

// prepareGraph builds the scheduling shape Run and Resume share from a
// compiled graph: only the trigger's own subgraph executes, so a node fed by
// two triggers waits only on the one that fired.
func prepareGraph(ir workflow.IR, triggerNodeID string, partial *Partial) (preparedGraph, error) {
	if len(ir.Nodes) == 0 {
		return preparedGraph{}, fmt.Errorf("compiled workflow graph is empty")
	}
	// Only the part of the graph belonging to this run's trigger executes. The
	// rest is not skipped node by node — it is absent, so a node fed by both
	// triggers waits only on the one that fired rather than deadlocking on the
	// one that did not.
	active, err := activeNodes(ir, triggerNodeID)
	if err != nil {
		return preparedGraph{}, err
	}
	// A partial run keeps only what its destination needs, and the nodes it
	// replays start it: nothing feeds them here, whatever feeds them on the
	// canvas.
	var replayed map[string]struct{}
	if partial != nil && partial.DestinationNodeID != "" {
		if active, replayed, err = narrowToDestination(ir, active, *partial); err != nil {
			return preparedGraph{}, err
		}
	}
	nodes := make(map[string]workflow.IRNode, len(active))
	for _, node := range ir.Nodes {
		if _, live := active[node.ID]; live {
			nodes[node.ID] = node
		}
	}
	if triggerNodeID != "" {
		if trigger, found := nodes[triggerNodeID]; found && trigger.Disabled {
			return preparedGraph{}, fmt.Errorf("execution names trigger node %q, which is disabled", triggerNodeID)
		}
	}
	incoming := make(map[string][]workflow.IREdge, len(nodes))
	outgoing := make(map[string][]workflow.IREdge, len(nodes))
	listed := make(map[workflow.IREdge]int, len(ir.Edges))
	for index, edge := range ir.Edges {
		if _, sourceLive := active[edge.Source.NodeID]; !sourceLive {
			continue
		}
		if _, targetLive := active[edge.Target.NodeID]; !targetLive {
			continue
		}
		if _, starts := replayed[edge.Target.NodeID]; starts {
			continue
		}
		listed[edge] = index
		incoming[edge.Target.NodeID] = append(incoming[edge.Target.NodeID], edge)
		outgoing[edge.Source.NodeID] = append(outgoing[edge.Source.NodeID], edge)
	}
	for nodeID := range incoming {
		sort.Slice(incoming[nodeID], func(left, right int) bool {
			a, b := incoming[nodeID][left], incoming[nodeID][right]
			if a.Target.Port != b.Target.Port {
				return a.Target.Port < b.Target.Port
			}
			if a.Source.NodeID != b.Source.NodeID {
				return a.Source.NodeID < b.Source.NodeID
			}
			if a.SourceOutputIndex != b.SourceOutputIndex {
				return a.SourceOutputIndex < b.SourceOutputIndex
			}
			return a.ID < b.ID
		})
	}
	// Outgoing edges are ordered the way n8n schedules them: by output index,
	// then by where the target sits on the canvas (top to bottom, left to
	// right), and by node ID only as a tie-breaker. Imported workflows keep
	// n8n's random UUIDs, so an ID-ordered run visits parallel branches in an
	// order nobody drew — and a whole branch does not finish before the next
	// one starts.
	for nodeID := range outgoing {
		sort.Slice(outgoing[nodeID], func(left, right int) bool {
			a, b := outgoing[nodeID][left], outgoing[nodeID][right]
			if a.SourceOutputIndex != b.SourceOutputIndex {
				return a.SourceOutputIndex < b.SourceOutputIndex
			}
			first, second := nodes[a.Target.NodeID].Position, nodes[b.Target.NodeID].Position
			if first.Y != second.Y {
				return first.Y < second.Y
			}
			if first.X != second.X {
				return first.X < second.X
			}
			return a.Target.NodeID < b.Target.NodeID
		})
	}
	var fedBy map[string][]string
	if len(replayed) > 0 {
		fedBy = make(map[string][]string, len(nodes))
		for _, edge := range ir.Edges {
			if edge.Kind == workflow.ConnectionMain {
				fedBy[edge.Target.NodeID] = append(fedBy[edge.Target.NodeID], edge.Source.NodeID)
			}
		}
	}
	graph := preparedGraph{nodes: nodes, incoming: incoming, outgoing: outgoing, fedBy: fedBy, listed: listed, polls: workflow.PollGroups(ir), repeats: workflow.RepeatGroups(ir), bodies: workflow.LoopBodies(ir), steps: workflow.TransactionSteps(ir)}
	if len(graph.steps) > 0 {
		graph.attached = make(map[string]map[string]bool, len(graph.steps))
		for nodeID, steps := range graph.steps {
			graph.attached[nodeID] = workflow.WithAttachments(ir, steps)
		}
	}
	graph.roundsOf = graph.rounds()
	graph.plans = make(map[string]*nodePlan, len(nodes))
	for nodeID, node := range nodes {
		graph.plans[nodeID] = planOf(node)
	}
	graph.roots = graph.starts()
	return graph, nil
}

// Run executes every node of one compiled graph exactly once.
func (runner *Runner) Run(ctx context.Context, ir workflow.IR, request Request) (Result, error) {
	if runner == nil || runner.executors == nil {
		return Result{}, errNoExecutors
	}
	request.Partial = request.Partial.withoutSteps(workflow.TransactionSteps(ir)).withoutLoaders(ir)
	prepared, err := prepare(ir, request.TriggerNodeID, request.Partial)
	if err != nil {
		return Result{}, err
	}
	return runner.run(ctx, prepared, request)
}

func (runner *Runner) run(ctx context.Context, prepared *Prepared, request Request) (Result, error) {
	graph := prepared.graph
	// `$workflow` reads the compiled graph's identity: the caller supplies what
	// only it knows (whether the workflow is active), and the runner fills in
	// the rest rather than leaving `$workflow.name` empty in every production
	// run.
	request.Workflow = prepared.forRun(request.Workflow)
	state := newRunState(graph, &request)
	state.memory = runMemoryOf(ctx)
	state.result.memory = state.memory
	if request.inputCounted {
		state.memory.has(request.Input)
	}
	request.lineage = state.lineageView(graph)
	ctx, request.results = withResults(ctx)
	suspended, err := runner.runLoop(ctx, graph, &request, state)
	if err != nil {
		return *state.result, err
	}
	if suspended != nil {
		return *state.result, suspended
	}
	return *state.result, nil
}

// pendingInvocation is one invocation the scheduler owes: a node, and the items
// a single upstream run delivered to it.
type pendingInvocation struct {
	nodeID string
	input  workflow.NodeInput
	// skipped marks a delivery that carried nothing: the node is not run, and
	// the trace records that a branch reached it and produced no items. It is
	// recorded when the delivery happens rather than at the end of the run, so
	// a node inside a loop keeps one pruned row per iteration.
	skipped bool
	// within is the transaction this delivery is part of, empty for none.
	within string
	// back marks what a batch hands back to the loop it came from.
	back bool
	// from is the run that made the delivery (see step).
	from *step
}

// runState is the live scheduling state of one pass: what has run, what the run
// still owes, and the trace being built.
type runState struct {
	memory    *runMemory
	completed map[string]workflow.NodeOutput
	runs      map[string][]workflow.NodeOutput
	// executions counts each node's runs that actually executed, which is
	// what `$runIndex` reads. runs cannot say: it also records the
	// deliveries a branch skipped.
	executions map[string]int
	// passes counts how often each poll's Wait has been reached since its poll
	// was last entered afresh (see countPass).
	passes map[string]int
	// lastRun is which of its runs a node last executed, the one completed
	// holds. A delivery a branch skipped adds to runs and not to it.
	lastRun map[string]int
	// batches is, for each Loop Over Items, how many runs each node of its
	// scope had when the batch it is on began.
	batches map[string]map[string]int
	// floors is where the stack stood when the batch each loop is on began. What
	// is below it is not of the batch.
	floors map[string]int
	// returned is what came back into each loop for the batch it is on.
	returned map[string]loopReturn
	// asked and finishing are the loops that stalled and finishBatch are at.
	asked, finishing map[string]bool
	result           *Result
	// pending is the execution stack, newest first. The branch the run is
	// already on sits on top, which is what makes the order depth-first.
	pending []pendingInvocation
	// branches caches connectedOutputs by node ID.
	branches map[string]map[string]int
	// resumed is handed to the next execution of a node, which is the one a
	// resume runs again (Checkpoint.Reenter), and to no other.
	resumed *resumedInvocation
	// transaction is the node of the transaction that is open, empty for none.
	transaction string
	// arms is the runs of each node that no later one came in place of, one for
	// each branch that led to it.
	arms map[string][]*step
	// from is the run that led to the node that is running, back whether that is
	// a batch coming back to its loop, and at the run that ended last.
	from, at *step
	back     bool
}

// resumedInvocation is one execution a resume continues.
type resumedInvocation struct {
	call ResumedCall
	// attempt is the one the wait interrupted.
	attempt int
}

// newRunState allocates the live state of one pass and seeds the execution
// stack with every node nothing feeds.
func newRunState(graph preparedGraph, request *Request) *runState {
	state := emptyRunState(graph)
	ensureRequestMaps(request, graph)
	state.result.StaticData = request.StaticData
	state.seed(graph)
	return state
}

// emptyRunState allocates the live state of one pass without scheduling
// anything, which is what a resumed run needs: its work comes from the
// checkpoint.
func emptyRunState(graph preparedGraph) *runState {
	return &runState{
		completed:  make(map[string]workflow.NodeOutput, len(graph.nodes)),
		runs:       make(map[string][]workflow.NodeOutput, len(graph.nodes)),
		executions: make(map[string]int, len(graph.nodes)),
		passes:     make(map[string]int),
		lastRun:    make(map[string]int, len(graph.nodes)),
		result:     &Result{NodeRuns: make([]NodeRun, 0, len(graph.nodes)), Output: make(map[string]workflow.NodeOutput)},
	}
}

// ensureRequestMaps gives the run the expression views and the per-node state
// every executor expects to find.
func ensureRequestMaps(request *Request, graph preparedGraph) {
	// `$node["Name"]` reads the first item a completed node produced. Building
	// it as the graph progresses keeps the lookup ordered by actual execution,
	// so a node can never observe one that has not run yet.
	if request.NodeOutputs == nil {
		request.NodeOutputs = make(map[string]map[string]any, len(graph.nodes))
	}
	if request.NodeItems == nil {
		request.NodeItems = make(map[string]expression.NodeItem, len(graph.nodes))
	}
	if request.StaticData == nil {
		request.StaticData = NewStaticData(nil)
	}
	if request.NodeState == nil {
		request.NodeState = make(map[string]map[string]any)
	}
	// A node that remembers something gets its own state entry up front, because
	// an executor mutates it in place: a node that replaces its entry would write
	// to a copy the runner never sees.
	for nodeID, node := range graph.nodes {
		if _, exists := request.NodeState[nodeID]; !exists && node.Definition.LoopEntry {
			request.NodeState[nodeID] = map[string]any{}
		}
	}
}

// starts is the nodes a run starts from: the ones nothing feeds, in canvas
// order so the topmost of them runs first.
//
// A disabled trigger is not among them. A workflow routinely carries a trigger
// its author switched off, and starting from it would run the very thing they
// turned off.
//
// Nor is a node with no ports at all. A sticky note is documentation on the
// canvas: nothing feeds it, but it is not a start either, and seeding it ran
// its no-op executor and listed it among the run's nodes as a success.
func (graph preparedGraph) starts() []string {
	roots := make([]string, 0, 4)
	for nodeID, node := range graph.nodes {
		if len(graph.incoming[nodeID]) > 0 || node.Disabled {
			continue
		}
		if annotation(node) {
			continue
		}
		roots = append(roots, nodeID)
	}
	sort.Slice(roots, func(left, right int) bool {
		first, second := graph.nodes[roots[left]].Position, graph.nodes[roots[right]].Position
		if first.Y != second.Y {
			return first.Y < second.Y
		}
		if first.X != second.X {
			return first.X < second.X
		}
		return roots[left] < roots[right]
	})
	return roots
}

// seed schedules the nodes a run starts from.
func (state *runState) seed(graph preparedGraph) {
	for index := len(graph.roots) - 1; index >= 0; index-- {
		state.pending = append(state.pending, pendingInvocation{nodeID: graph.roots[index], input: workflow.NodeInput{}})
	}
}

// annotation reports a node with no ports at all: a sticky note, which is
// documentation on the canvas and never a step. Nothing feeds it, so without
// this both the seed and the fallback below would read it as ready.
func annotation(node workflow.IRNode) bool {
	return len(node.Definition.Inputs) == 0 && len(node.Definition.Outputs) == 0
}

// next returns the invocation to run next.
//
// The stack is what gives the run n8n's v1 order: a node pushes the branches it
// feeds, and the topmost of those runs to its end before the next one starts.
// The nodes a stack cannot carry are started when it has nothing to offer; see
// startable.
//
// A Loop Over Items that a batch came back to waits for the rest of that batch;
// see holds.
func (state *runState) next(graph preparedGraph) (pendingInvocation, bool, error) {
	if invocation, found, err := state.topmost(graph, ""); found || err != nil {
		return invocation, found, err
	}
	nodeID, short := state.startable(graph, nil, nil)
	if nodeID == "" || short {
		nodeID = state.beforeIt(graph, "", nodeID)
	}
	return state.start(graph, nodeID)
}

// topmost is the first of the stack that may run, among what is of the batch
// that the loop given is on, or among all of it when none is.
func (state *runState) topmost(graph preparedGraph, loop string) (pendingInvocation, bool, error) {
	steps, scope, floor := graph.attached[state.transaction], graph.scopes[loop], 0
	if loop != "" {
		floor = state.floors[loop]
	}
	for index := len(state.pending) - 1; index >= floor; index-- {
		candidate := state.pending[index]
		// An open transaction runs to its end first: what is left of it, and
		// the model or the tool one of its steps still needs.
		if state.transaction != "" && candidate.within != state.transaction && !steps[candidate.nodeID] {
			continue
		}
		if loop != "" && (candidate.nodeID == loop || !scope[candidate.nodeID]) {
			continue
		}
		if invocation, found, err := state.offer(graph, index); found || err != nil {
			return invocation, found, err
		}
	}
	return pendingInvocation{}, false, nil
}

// offer takes one of the stack if it may run, or what has to run before it.
func (state *runState) offer(graph preparedGraph, index int) (pendingInvocation, bool, error) {
	candidate := state.pending[index]
	if !state.configReady(graph, candidate.nodeID) {
		return pendingInvocation{}, false, nil
	}
	if state.holds(graph, candidate) {
		return state.finishBatch(graph, candidate.nodeID)
	}
	return state.take(graph, index)
}

// start is a node that is not on the stack, with what has arrived for it. None
// is found for an empty nodeID.
func (state *runState) start(graph preparedGraph, nodeID string) (pendingInvocation, bool, error) {
	if nodeID == "" {
		return pendingInvocation{}, false, nil
	}
	// One the graph starts may be waiting for its turn on the stack.
	if !graph.fed(nodeID) {
		for index := range state.pending {
			if state.pending[index].nodeID == nodeID {
				return state.take(graph, index)
			}
		}
	}
	input, err := state.gather(graph, nodeID)
	if err != nil {
		return pendingInvocation{}, false, fmt.Errorf("build node %q input: %w", nodeID, err)
	}
	return pendingInvocation{nodeID: nodeID, input: input}, true, nil
}

// take removes one invocation from the stack to run it.
//
// It carries the items one branch delivered. Everything else the node reads,
// its chat model, its memory, its tools, arrives on typed ports from nodes that
// have already run.
func (state *runState) take(graph preparedGraph, index int) (pendingInvocation, bool, error) {
	invocation := state.pending[index]
	if err := state.mergeConfigInputs(graph, &invocation); err != nil {
		return pendingInvocation{}, false, err
	}
	state.unstack(index)
	return invocation, true, nil
}

// delivered reports whether anything reached a node's item inputs.
//
// A node with no item input at all is not gated: a trigger and a sub-node are
// started by the graph, not by items. A node that declares one is started only
// when a branch delivered to it, which is the same rule the stack applies when
// it pushes a branch — the difference is that this one is read from the
// completed map, so it also covers the convergence nodes the stack leaves
// alone.
//
// One input that received items is enough, unless the node's definition names
// the inputs it cannot run without; then every one of those must have.
func delivered(graph preparedGraph, nodeID string, completed map[string]workflow.NodeOutput) bool {
	target := graph.nodes[nodeID]
	received := make(map[string]bool, 1)
	fed := false
	for _, edge := range graph.incoming[nodeID] {
		if !graph.delivers(edge) {
			continue
		}
		fed = true
		output := completed[edge.Source.NodeID]
		if edge.SourceOutputIndex >= 0 && edge.SourceOutputIndex < len(output) && len(output[edge.SourceOutputIndex]) > 0 {
			received[edge.Target.Port] = true
		}
	}
	// Nothing delivers to a trigger or to a sub-node, which the graph starts. Nor
	// to a node whose item port has no incoming edge at all, and the compiler
	// already refuses that graph; running it keeps the executors' empty-item
	// substitution reachable rather than changing what a hand-written document
	// does.
	if !fed {
		return true
	}
	if len(received) == 0 {
		return false
	}
	return requiredInputsReceived(target, received)
}

// requiredInputsReceived reports whether every item input a node's definition
// says it cannot run without received items.
//
// This is n8n's rule for a node whose inputs did not all receive items: it
// runs on the ones that did, unless its type requires some of the others. A
// Merge choosing between two branches is the case in point — run on one side,
// it would hand that side on as the author's choice.
func requiredInputsReceived(target workflow.IRNode, received map[string]bool) bool {
	if target.Definition.RequiredInputsFor == nil {
		return true
	}
	for _, port := range target.Definition.RequiredInputsFor(target.Parameters, target.TypeVersion) {
		if !received[port] {
			return false
		}
	}
	return true
}

// deliveredNothing reports whether a scheduled invocation of a node that is fed
// items carries none, which is what a branch that delivered nothing leaves on
// the stack.
//
// A node nothing delivers to is never one: a trigger or a root is scheduled
// with an empty input because nothing feeds it, not because a branch came up
// empty.
func deliveredNothing(graph preparedGraph, nodeID string, input workflow.NodeInput) bool {
	fed := false
	for _, edge := range graph.incoming[nodeID] {
		if !graph.delivers(edge) {
			continue
		}
		if len(input[edge.Target.Port]) > 0 {
			return false
		}
		fed = true
	}
	return fed
}

// mergeConfigInputs fills a scheduled invocation's typed inputs from the nodes
// that have already run.
//
// An attachment edge carries configuration rather than items, so it is never
// part of what a branch delivers: an agent started by its trigger still has to
// find its model on the model port, and a scheduled invocation that carried
// only the trigger's items would leave every attachment empty.
func (state *runState) mergeConfigInputs(graph preparedGraph, invocation *pendingInvocation) error {
	for _, edge := range graph.incoming[invocation.nodeID] {
		if graph.delivers(edge) {
			continue
		}
		output := state.completed[edge.Source.NodeID]
		if edge.SourceOutputIndex < 0 || edge.SourceOutputIndex >= len(output) {
			return fmt.Errorf("source node %q did not return output port %q", edge.Source.NodeID, edge.Source.Port)
		}
		invocation.input[edge.Target.Port] = append(invocation.input[edge.Target.Port], shareItems(output[edge.SourceOutputIndex])...)
	}
	return nil
}

// configReady reports whether a scheduled invocation may run: every typed
// attachment edge into the node must have delivered, because a chat model, a
// memory and a tool supply configuration rather than items, and an agent
// started before its model has run would resolve nothing.
//
// Item edges deliberately do not gate this. The invocation already carries the
// items one branch delivered, which is what makes a node fed by two branches
// run once for each of them, as n8n does.
func (state *runState) configReady(graph preparedGraph, nodeID string) bool {
	for _, edge := range graph.incoming[nodeID] {
		if graph.delivers(edge) {
			continue
		}
		if _, done := state.completed[edge.Source.NodeID]; !done {
			return false
		}
	}
	return true
}

// complete records one finished invocation: its trace row, the expression view
// of the node, and the branches it feeds.
//
// The error is that of a run whose row, or answer, would end the server.
func (state *runState) complete(graph preparedGraph, node workflow.IRNode, input workflow.NodeInput, output workflow.NodeOutput, run NodeRun, request *Request) error {
	// Every path a finished invocation takes comes through here, whoever
	// stamped its lineage, so a fan-out is recognised once, for all of them.
	anchorFanOuts(node, output, len(state.runs[node.ID]))
	if err := state.memory.ends(input, output, state.otherEnds(graph, node.ID)); err != nil {
		state.record(NodeRun{NodeID: node.ID, Error: err, Attempt: run.Attempt, RunIndex: len(state.runs[node.ID]), ErrorCode: "node.failed",
			Console: run.Console, AILog: run.AILog, StartedAt: run.StartedAt}, request)
		return nodeFailure(node, err)
	}
	state.memory.hold(output)
	_, loops := graph.scopes[node.ID]
	if loops {
		again := state.onBatch(graph, node.ID)
		if again && graph.joins[node.ID] {
			state.turnBatch(graph, node.ID)
		}
		if portHasItems(node, output, loopPortName) {
			state.beginBatch(graph, node.ID, !again)
		}
		state.noteReturn(node, len(state.runs[node.ID]), input, output)
	}
	state.completed[node.ID] = output
	state.runs[node.ID] = append(state.runs[node.ID], output)
	state.lastRun[node.ID] = len(state.runs[node.ID]) - 1
	state.arrive(graph, node.ID, state.lastRun[node.ID])
	state.executions[node.ID]++
	run.RunIndex = len(state.runs[node.ID]) - 1
	run.Output = output
	if first, ok := firstItem(output); ok {
		request.NodeOutputs[node.Name] = first
	}
	item := nodeItemFor(node, output, run.RunIndex)
	item.Executions = state.executions[node.ID]
	if loops {
		item.Context, _ = request.NodeState[node.ID][LoopContextKey].(map[string]any)
	}
	request.NodeItems[node.Name] = item
	state.record(run, request)
	if len(graph.outgoing[node.ID]) == 0 {
		state.result.Output[node.ID] = output
	}
	state.push(graph, node, output)
	return nil
}

// record appends one trace row and hands it to the run's progress sink, which
// is how a running execution is visible before it finishes.
//
// A row is finished the moment it is recorded, so its finish is stamped here,
// on the one path every row takes. Its start is the caller's, who saw the node
// begin; a row with none took no time.
func (state *runState) record(run NodeRun, request *Request) {
	if run.FinishedAt.IsZero() {
		run.FinishedAt = request.clock()
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = run.FinishedAt
	}
	state.memory.row(&run)
	state.result.NodeRuns = append(state.result.NodeRuns, run)
	if request.NodeRunSink == nil {
		return
	}
	request.NodeRunSink(len(state.result.NodeRuns)-1, run)
}

// push schedules the branches this run feeds.
//
// One invocation per target, carrying the items this run delivered on the ports
// it delivered them on. That is what makes a node fed by two branches run once
// per branch instead of once with both streams concatenated, and a port that
// carried nothing delivers nothing, which is how the untaken arm of an IF
// prunes itself without a second traversal.
//
// Children are pushed in reverse, so the stack pops them in canvas order and
// each branch runs to its end before the next one starts.
func (state *runState) push(graph preparedGraph, node workflow.IRNode, output workflow.NodeOutput) {
	// Whether this run of a loop entry dispatched a batch. A node below the
	// loop's `done` port is not reached while it has: an empty `done` on a
	// dispatch is not a branch that produced nothing, it is a branch that has
	// not run yet, and recording it would put a pruned row in the trace for
	// every iteration.
	dispatched := node.Definition.LoopEntry && portHasItems(node, output, loopPortName)

	byTarget := make(map[string]*pendingInvocation, 2)
	ordered := make([]*pendingInvocation, 0, 2)
	for _, edge := range graph.outgoing[node.ID] {
		if !graph.delivers(edge) {
			continue
		}
		if dispatched && unfinished(node, output, edge.Source.Port) {
			continue
		}
		target := graph.nodes[edge.Target.NodeID]
		// A node with several item inputs is a convergence point: it needs
		// every branch's items at once, so it is left to startable rather than
		// started with one side of its input.
		if graph.meets[target.ID] {
			continue
		}
		items := []workflow.Item{}
		if edge.SourceOutputIndex >= 0 && edge.SourceOutputIndex < len(output) {
			items = output[edge.SourceOutputIndex]
		}
		// Nothing on this port is nothing to deliver, and a node nothing was
		// delivered to does not run. That holds whatever the target's own
		// settings say: Always Output Data decides what a node that ran hands
		// on, never whether a node runs, which is n8n's rule too. Running the
		// target anyway made it invent an item out of no input, and on a loop
		// body that item went back into the loop as new work, so the loop
		// never finished.
		//
		// A loop entry is not exempt either. It is invoked by the data its
		// body returns, and an empty return means the body produced nothing to
		// iterate: starting the next batch on it would both mis-order a nested
		// loop — the inner loop's `done` is empty on every iteration it has not
		// finished — and hand the outer loop work it never received.
		empty := len(items) == 0
		entry, found := byTarget[edge.Target.NodeID]
		if !found {
			entry = &pendingInvocation{nodeID: edge.Target.NodeID, input: workflow.NodeInput{}, skipped: empty, within: state.transaction,
				back: state.comesBack(graph, edge), from: state.at}
			byTarget[edge.Target.NodeID] = entry
			ordered = append(ordered, entry)
		}
		if len(items) > 0 {
			entry.input[edge.Target.Port] = append(entry.input[edge.Target.Port],
				deliveredItems(edge, len(state.runs[node.ID])-1, items)...)
			entry.skipped = false
		}
	}
	for index := len(ordered) - 1; index >= 0; index-- {
		state.pending = append(state.pending, *ordered[index])
	}
}

// recordSkips writes a row for every node this run never reached.
//
// A node is reached by a branch delivering items to it, so one that nothing
// delivered to did not run. Recording it as skipped is what keeps the
// difference between "did not run" and "ran and produced nothing" visible in
// the trace. A sticky note is neither: it is not a step, and is not listed.
func (state *runState) recordSkips(graph preparedGraph, request *Request) {
	skipped := make([]string, 0, len(graph.nodes))
	for nodeID, node := range graph.nodes {
		if _, done := state.completed[nodeID]; done || annotation(node) || state.executions[nodeID] > 0 {
			continue
		}
		skipped = append(skipped, nodeID)
	}
	sort.Strings(skipped)
	for _, nodeID := range skipped {
		node := graph.nodes[nodeID]
		empty := make(workflow.NodeOutput, len(node.Definition.Outputs))
		for index := range empty {
			empty[index] = []workflow.Item{}
		}
		state.completed[nodeID] = empty
		state.runs[nodeID] = append(state.runs[nodeID], cloneOutput(empty))
		state.record(NodeRun{NodeID: nodeID, Skipped: true, Output: empty}, request)
		if len(graph.outgoing[nodeID]) == 0 {
			state.result.Output[nodeID] = cloneOutput(empty)
		}
	}
}

// snapshotCheckpoint is the live run state at a suspension. Its maps and lists
// are its own, since writing a large checkpoint puts references into them, and
// the data of the items is the run's: it is written out before anything else
// runs, and is only read until then.
func snapshotCheckpoint(nodeID, mode string, input workflow.NodeInput, attempt int, state *runState, request *Request) Checkpoint {
	checkpoint := Checkpoint{
		SuspendNode: nodeID, SuspendAttempt: attempt, SuspendRun: len(state.runs[nodeID]), Mode: mode,
		TriggerNodeID: request.TriggerNodeID,
		Input:         shareInput(input),
		Completed:     make(map[string]workflow.NodeOutput, len(state.completed)),
		Runs:          make(map[string][]workflow.NodeOutput, len(state.runs)),
		Executions:    make(map[string]int, len(state.executions)),
		NodeOutputs:   make(map[string]map[string]any, len(request.NodeOutputs)),
		NodeItems:     make(map[string]expression.NodeItem, len(request.NodeItems)),
		NodeState:     shareNodeState(request.NodeState),
		Output:        make(map[string]workflow.NodeOutput, len(state.result.Output)),
		Pending:       make([]PendingNode, 0, len(state.pending)),
	}
	for id, output := range state.completed {
		checkpoint.Completed[id] = shareOutput(output)
	}
	for id, count := range state.executions {
		checkpoint.Executions[id] = count
	}
	if len(state.passes) > 0 {
		checkpoint.Passes = make(map[string]int, len(state.passes))
		for id, count := range state.passes {
			checkpoint.Passes[id] = count
		}
	}
	for id, last := range state.lastRun {
		if len(state.batches) > 0 || last != len(state.runs[id])-1 {
			checkpoint.LastRun = maps.Clone(state.lastRun)
			break
		}
	}
	if len(state.batches) > 0 {
		checkpoint.Batches = make(map[string]map[string]int, len(state.batches))
		for loop, began := range state.batches {
			checkpoint.Batches[loop] = maps.Clone(began)
		}
	}
	checkpoint.Floors, checkpoint.Returned = maps.Clone(state.floors), maps.Clone(state.returned)
	for id, outputs := range state.runs {
		restored := make([]workflow.NodeOutput, 0, len(outputs))
		for _, output := range outputs {
			restored = append(restored, shareOutput(output))
		}
		checkpoint.Runs[id] = restored
	}
	for name, fields := range request.NodeOutputs {
		checkpoint.NodeOutputs[name] = fields
	}
	for name, item := range request.NodeItems {
		checkpoint.NodeItems[name] = withOwnItems(item)
	}
	for id, output := range state.result.Output {
		checkpoint.Output[id] = shareOutput(output)
	}
	// The stack is the work the run still owes. Without it a resumed run would
	// lose every branch that was waiting behind the one that suspended, and the
	// branch that continues would look like the whole graph.
	ways, place := state.ways()
	checkpoint.Ways = ways
	for _, invocation := range state.pending {
		checkpoint.Pending = append(checkpoint.Pending, PendingNode{
			NodeID: invocation.nodeID, Input: shareInput(invocation.input), Back: invocation.back, From: place(invocation.from),
		})
	}
	return checkpoint
}

// suspendWithCheckpoint attaches the checkpoint a suspended run continues from.
//
// The caller takes the checkpoint rather than invoke, because only the caller
// knows the run the suspension interrupted. A node resolved one item at a time
// still owes the items after the one that waited and holds what the items
// before it produced; partial carries both, and without it they would vanish
// from the run silently. Nil for a node that runs its items as one invocation.
func suspendWithCheckpoint(ctx context.Context, suspended *SuspendError, node workflow.IRNode, input workflow.NodeInput, attempt int, state *runState, request *Request, partial *PartialOutput, capture *responseCapture) (*SuspendError, error) {
	checkpoint := snapshotCheckpoint(node.ID, suspended.Mode, input, attempt, state, request)
	checkpoint.StaticData = request.StaticData.carried()
	checkpoint.Claims = request.Execution.claims.carried()
	checkpoint.Partial = partial
	if len(suspended.Reenter) > 0 {
		checkpoint.Reenter = suspended.Reenter
		if partial == nil {
			checkpoint.Captured = &CapturedRun{Response: capture.response, Console: capture.consoleOutput(), AILog: capture.aiLogOutput()}
		}
	}
	checkpoint.Page = suspended.Page
	checkpoint.ChatMessage = suspended.ChatMessage
	checkpoint.ContinueAtLimit = suspended.ContinueAtLimit
	checkpoint.ResumeMethod = suspended.ResumeMethod
	if err := state.memory.pause(&checkpoint); err != nil {
		state.record(NodeRun{NodeID: node.ID, Input: input, Error: err, Attempt: attempt, ErrorCode: "node.failed"}, request)
		return nil, nodeFailure(node, err)
	}
	// Turned away above, the run may start again. From here on it is kept as it is.
	if err := request.Effects(ctx); err != nil {
		return nil, err
	}
	raw, err := marshalCheckpoint(checkpoint)
	if err != nil {
		return nil, err
	}
	suspended.NodeID = node.ID
	suspended.Checkpoint = raw
	return suspended, nil
}

// Resume continues a run suspended at checkpoint.SuspendNode, completing that
// node with resumeOutput and then running the same pass Run would have. Nodes
// completed before suspension never execute again: their outputs arrive in
// the checkpoint, not from a second run.
//
// A resume refused before anything runs fails on the suspended node, refusals
// that leave the graph unreadable included: see failedResume.
func (runner *Runner) Resume(ctx context.Context, ir workflow.IR, request Request, checkpoint Checkpoint, resumeOutput workflow.NodeOutput) (Result, error) {
	if runner == nil || runner.executors == nil {
		return failedResume(checkpoint, errNoExecutors)
	}
	if checkpoint.TriggerNodeID != request.TriggerNodeID {
		return failedResume(checkpoint, fmt.Errorf("wait checkpoint is for a different trigger"))
	}
	request.Partial = request.Partial.withoutSteps(workflow.TransactionSteps(ir)).withoutLoaders(ir)
	graph, err := prepareGraph(ir, request.TriggerNodeID, request.Partial)
	if err != nil {
		return failedResume(checkpoint, err)
	}
	node, found := graph.nodes[checkpoint.SuspendNode]
	if !found {
		return failedResume(checkpoint, fmt.Errorf("suspended node %q is not in the compiled graph", checkpoint.SuspendNode))
	}
	// Keyed by run, not by node: a wait inside a loop has completed runs from
	// every batch before the one it suspended on, and refusing on those failed
	// the throttle pattern on its second batch. Only a completed run at the
	// index the suspension interrupted means this resume would run it twice.
	if len(checkpoint.Runs[checkpoint.SuspendNode]) > checkpoint.SuspendRun {
		return failedResume(checkpoint, fmt.Errorf("suspended node %q already completed", checkpoint.SuspendNode))
	}
	if got, want := len(resumeOutput), expectedPorts(node); got != want {
		return failedResume(checkpoint, fmt.Errorf("resume output for node %q has %d streams, want %d", checkpoint.SuspendNode, got, want))
	}
	request.Workflow = workflowContextFor(ir, request.Workflow)
	// Not seeded: a resumed run continues the stack the checkpoint recorded,
	// and pushing the graph's roots again would run the trigger a second time.
	state := &runState{
		completed:  make(map[string]workflow.NodeOutput, len(graph.nodes)),
		runs:       make(map[string][]workflow.NodeOutput, len(graph.nodes)),
		executions: make(map[string]int, len(graph.nodes)),
		passes:     make(map[string]int),
		lastRun:    make(map[string]int, len(graph.nodes)),
		result:     &Result{NodeRuns: make([]NodeRun, 0, len(graph.nodes)), Output: make(map[string]workflow.NodeOutput)},
	}
	state.memory = runMemoryOf(ctx)
	state.result.memory = state.memory
	if request.inputCounted {
		state.memory.has(request.Input)
	}
	state.memory.resumed(checkpoint)
	ensureRequestMaps(&request, graph)
	request.lineage = state.lineageView(graph)
	if err := request.StaticData.carry(checkpoint.StaticData); err != nil {
		return failedResume(checkpoint, err)
	}
	request.Execution.claims.carry(checkpoint.Claims)
	ctx, request.results = withResults(ctx)
	state.result.StaticData = request.StaticData
	for id, output := range checkpoint.Completed {
		state.completed[id] = output
	}
	for id, outputs := range checkpoint.Runs {
		state.runs[id] = outputs
		// A checkpoint written before executions were counted has only the
		// runs, which is what the count was read from then.
		if checkpoint.Executions == nil {
			state.executions[id] = len(outputs)
		}
	}
	for id, count := range checkpoint.Executions {
		state.executions[id] = count
	}
	for id, count := range checkpoint.Passes {
		state.passes[id] = count
	}
	maps.Copy(state.lastRun, checkpoint.LastRun)
	if checkpoint.LastRun == nil {
		for id := range checkpoint.Completed {
			state.lastRun[id] = len(checkpoint.Runs[id]) - 1
		}
	}
	state.floors, state.returned = maps.Clone(checkpoint.Floors), maps.Clone(checkpoint.Returned)
	for loop, began := range checkpoint.Batches {
		if state.batches == nil {
			state.batches = make(map[string]map[string]int, len(checkpoint.Batches))
		}
		state.batches[loop] = maps.Clone(began)
	}
	for name, fields := range checkpoint.NodeOutputs {
		request.NodeOutputs[name] = fields
	}
	for name, item := range checkpoint.NodeItems {
		request.NodeItems[name] = withOutputLengths(item, graph)
	}
	// Loop state comes back with the run: a loop that suspended inside its body
	// must resume on the batch it was on, not start again from the first one.
	for id, fields := range checkpoint.NodeState {
		request.NodeState[id] = cloneStateFields(fields)
	}
	for id, output := range checkpoint.Output {
		state.result.Output[id] = output
	}
	if checkpoint.Ways == nil {
		// Written before they were kept. A way that begins here can't be told from a
		// branch: a node that is gone back to would count once more for what it had
		// waiting. So the run ends as it would have, with the last run of each alone.
		graph.parted = false
	}
	// The work the suspended run had not reached, restored below the branch the
	// suspended node is about to continue.
	//
	// A checkpoint does not say which of those entries were skipped deliveries,
	// so it is read back from the input itself: an entry that carries no items
	// for a node that is fed items is a branch that delivered nothing, and it is
	// recorded as skipped rather than run on no input. Reading it from the
	// input rather than storing a flag also covers checkpoints written before
	// this was considered.
	way := state.restoreWays(checkpoint.Ways)
	for _, invocation := range checkpoint.Pending {
		state.pending = append(state.pending, pendingInvocation{
			nodeID: invocation.NodeID, input: cloneInput(invocation.Input),
			skipped: deliveredNothing(graph, invocation.NodeID, invocation.Input), back: invocation.Back,
			from: way(invocation.From),
		})
	}
	// The suspending node completes here, mirroring a normal completion:
	// provenance, expression state, the trace row, and the branch it feeds all
	// behave as if the node had just run. A per-item run completes once its
	// remaining items are resolved too.
	output := withErrorPort(node, cloneOutput(resumeOutput))
	attempt := checkpoint.SuspendAttempt
	if attempt < 1 {
		attempt = 1
	}
	if len(checkpoint.Reenter) > 0 {
		suspended, err := runner.reenter(ctx, graph, &request, state, node, checkpoint, resumeOutput, attempt)
		if err != nil {
			return *state.result, err
		}
		if suspended != nil {
			return *state.result, suspended
		}
	} else if partial := checkpoint.Partial; partial != nil {
		// A per-item run: the resumed item takes its place among the items
		// before it, and the run goes on to the items after it. The node
		// completes once, when its last item is resolved — here, on a later
		// resume, or not at all if an item after this one fails the run.
		progress := resumedProgress(state, graph, node, checkpoint, partial, output)
		progress.started = request.clock()
		suspended, err := runner.resolveItems(ctx, graph, &request, state, node, partial.Input,
			graph.plans[node.ID].policy, progress)
		if err != nil {
			return *state.result, err
		}
		if suspended != nil {
			return *state.result, suspended
		}
	} else {
		state.stampProvenance(node, graph.incoming[checkpoint.SuspendNode], checkpoint.Input, output)
		state.memory.gave(output)
		if err := state.complete(graph, node, checkpoint.Input, output, NodeRun{
			NodeID: node.ID, Input: cloneInput(checkpoint.Input), Attempt: attempt,
		}, &request); err != nil {
			return *state.result, err
		}
	}
	suspended, err := runner.runLoop(ctx, graph, &request, state)
	if err != nil {
		return *state.result, err
	}
	if suspended != nil {
		return *state.result, suspended
	}
	return *state.result, nil
}

// reenter executes a suspended node again with the answer to its wait, on the
// input it had and under the settings it has. The row the node writes when it
// ends shows what it did before the wait as well as after.
func (runner *Runner) reenter(ctx context.Context, graph preparedGraph, request *Request, state *runState, node workflow.IRNode, checkpoint Checkpoint, answer workflow.NodeOutput, attempt int) (*SuspendError, error) {
	if _, found := runner.executors.Lookup(node.Definition.ExecutorID); !found {
		return nil, fmt.Errorf("node %q executor %q is not registered", node.ID, node.Definition.ExecutorID)
	}
	call := ResumedCall{State: checkpoint.Reenter, Answer: map[string]any{}}
	if item, found := firstItem(answer); found {
		if expired, _ := item[expiredAnswerKey].(bool); expired && len(item) == 1 {
			call.Expired = true
		} else {
			call.Answer = item
		}
	}
	state.resumed = &resumedInvocation{call: call, attempt: attempt}
	started := request.clock()
	if request.NodeStartSink != nil {
		request.NodeStartSink(node.ID)
	}
	policy := graph.plans[node.ID].policy
	if partial := checkpoint.Partial; partial != nil {
		progress := perItemProgress{
			next: partial.Position, failed: partial.Failed, started: started,
			assembled: withErrorPort(node, cloneOutput(partial.Output)),
			capture:   restoredCapture(partial.Response, partial.Console, partial.AILog),
		}
		progress.capture.retried = partial.Retried
		if partial.Error != "" {
			progress.firstCause = errors.New(partial.Error)
		}
		return runner.resolveItems(ctx, graph, request, state, node, partial.Input, policy, progress)
	}
	captured := checkpoint.Captured
	if captured == nil {
		captured = &CapturedRun{}
	}
	return runner.runInvocation(ctx, graph, request, state, node, cloneInput(checkpoint.Input), policy, started,
		restoredCapture(captured.Response, captured.Console, captured.AILog))
}

// expiredAnswerKey marks the answer the sweep gives a wait nobody answered in
// time (SuspendError.Reenter), where it is the only key. An answer from
// outside never is: a hosted page answers under `data`, a resume URL under
// `body`, and a chat's reply arrives on the item the node was given, which may
// hold a field of this name, beside the reply's own fields.
const expiredAnswerKey = "expired"

// restoredCapture is a capture that starts with what a node run had collected
// before it was suspended.
func restoredCapture(response, console, aiLog json.RawMessage) *responseCapture {
	capture := &responseCapture{response: response}
	if len(console) > 0 {
		var printed ConsoleDetail
		if json.Unmarshal(console, &printed) == nil {
			capture.keepConsole(printed, len(console))
		}
	}
	if len(aiLog) > 0 && json.Unmarshal(aiLog, &capture.calls) == nil {
		capture.called = true
	}
	return capture
}

// resumedProgress is where a per-item run stands once its suspended item is
// resumed: the items before it, then the resumed item's output, port by port
// and in the order the items were given, and the next item after it to
// resolve.
//
// The resumed item is stamped where it lands, as resolveItems stamps each item
// it appends: its lineage names its position after the items before it, not
// position 0 of an output of its own.
func resumedProgress(state *runState, graph preparedGraph, node workflow.IRNode, checkpoint Checkpoint, partial *PartialOutput, resumed workflow.NodeOutput) perItemProgress {
	// What the items before the suspension printed stays on the run's row.
	progress := perItemProgress{next: partial.Position + 1, failed: partial.Failed, capture: restoredCapture(partial.Response, partial.Console, partial.AILog)}
	progress.capture.retried = partial.Retried + max(checkpoint.SuspendAttempt, 1) - 1
	if partial.Error != "" {
		progress.firstCause = errors.New(partial.Error)
	}
	assembled := withErrorPort(node, cloneOutput(partial.Output))
	for len(assembled) < len(resumed) {
		assembled = append(assembled, []workflow.Item{})
	}
	before := make([]int, len(assembled))
	for index, port := range assembled {
		before[index] = len(port)
	}
	mergeOutput(assembled, resumed)
	var item workflow.Item
	if items := checkpoint.Input[mainPortName]; len(items) > 0 {
		item = items[0]
	}
	state.stampPerItem(node, lineageSources(graph.incoming[node.ID], checkpoint.Input), item, assembled, before)
	progress.assembled = assembled
	return progress
}

// failedResume is the result of a resume refused at the node it was to
// continue: that node's failed run, carrying the refusal.
//
// The service writes a failed run's rows before it fails the execution, so the
// row is what makes the replay mark the node the run stopped on. Without it a
// refused resume failed the execution with every node it had reached shown as
// succeeded, the wait included, and an error that pointed at nothing a reader
// could open. The run index is the one the resume would have completed.
//
// Every refusal of a resume goes through here, the service's as well as
// Resume's, so none of them leaves the replay all green.
func failedResume(checkpoint Checkpoint, cause error) (Result, error) {
	if checkpoint.SuspendNode == "" {
		// No node to mark: a row with no node is one the replay cannot draw.
		return Result{}, cause
	}
	attempt := checkpoint.SuspendAttempt
	if attempt < 1 {
		attempt = 1
	}
	if checkpoint.Partial != nil {
		attempt += checkpoint.Partial.Retried
	}
	run := NodeRun{
		NodeID: checkpoint.SuspendNode, Input: cloneInput(checkpoint.Input), Error: cause,
		Attempt: attempt, RunIndex: len(checkpoint.Runs[checkpoint.SuspendNode]), ErrorCode: "node.failed",
	}
	return Result{NodeRuns: []NodeRun{run}, Output: map[string]workflow.NodeOutput{}}, cause
}

// runLoop schedules every node the graph still owes. It is the single pass
// Run and Resume share: Run starts it with the graph's roots, Resume starts it
// from a checkpoint. A suspension returns the signal with the checkpoint
// attached, alongside the runs produced so far; any other error fails the run.
func (runner *Runner) runLoop(ctx context.Context, graph preparedGraph, request *Request, state *runState) (suspended *SuspendError, err error) {
	// Between nodes: what ran until then stays in the run's trace.
	defer func() {
		if value := recover(); value != nil {
			panics.Log(request.Log, "a run", value, "execution", request.Execution.ID, "workflow", request.Execution.WorkflowID)
			suspended, err = nil, errRunPanicked
		}
	}()
	for {
		// Cancellation floor. A holder in another process learns about
		// Cancel by polling the row and interrupting this context; the
		// check here is what turns that interrupt into a stop between
		// nodes. An executor that ignores its context still finishes its
		// current node, but the next node never starts: without this, a
		// cancelled run would execute every remaining node and only be
		// relabelled cancelled when the terminal write raced the request.
		if err := ctx.Err(); err != nil {
			return nil, overRunLimit(ctx, err)
		}
		invocation, found, err := state.next(graph)
		if err != nil {
			return nil, err
		}
		if !found {
			break
		}
		suspended, err := runner.runNode(ctx, graph, request, state, invocation)
		if err != nil {
			return nil, err
		}
		if suspended != nil {
			return suspended, nil
		}
	}
	state.recordSkips(graph, request)
	return nil, nil
}

// runNode executes one scheduled invocation.
func (runner *Runner) runNode(ctx context.Context, graph preparedGraph, request *Request, state *runState, invocation pendingInvocation) (*SuspendError, error) {
	node := graph.nodes[invocation.nodeID]
	// The steps of a transaction run while it does.
	defer func(from *step, back bool) { state.from, state.back = from, back }(state.from, state.back)
	state.from, state.back = invocation.from, invocation.back
	// A delivery that carried nothing reaches the node without running it: the
	// untaken arm of a branch is recorded, and pruned the same way further
	// down, rather than vanishing from the trace.
	if invocation.skipped {
		state.skip(graph, invocation, request)
		return nil, nil
	}
	// Counted before the disabled, pinned and reused shortcuts below: a poll
	// whose Wait is switched off goes round with no pause at all, which is
	// exactly the loop the cap is for.
	if err := state.countPass(graph, node, invocation, request); err != nil {
		return nil, err
	}
	// A disabled node is never invoked. It passes its first main input through,
	// which is what n8n does: switching a node off in the middle of a chain
	// leaves the chain working, with that node's own edit missing.
	if node.Disabled {
		return nil, state.completeUnrun(ctx, graph, node, passThrough(node, invocation.input), NodeRun{
			NodeID: node.ID, Input: invocation.input,
		}, nil, request)
	}
	// A pinned node is never invoked either. Its pinned items are its output,
	// which is what n8n's P key promises: the data the author recorded replays
	// instead of the call, on the first output and nothing on the others. The
	// trace row is marked, because a node that never ran must not read as one
	// that did.
	if node.Pinned != nil {
		return nil, state.completeUnrun(ctx, graph, node, withoutHops(pinnedOutput(node, node.Pinned)), NodeRun{
			NodeID: node.ID, Input: invocation.input, Pinned: true,
		}, nil, request)
	}
	// Nor is a node a partial run reuses: the output it produced in the run
	// this one builds on is fed again, and the row says so.
	if output, reused := request.reused(node.ID); reused {
		return nil, state.completeUnrun(ctx, graph, node, withoutHops(cloneOutput(output)), NodeRun{
			NodeID: node.ID, Input: invocation.input, Reused: true,
		}, nil, request)
	}
	if state.transaction == "" && stepOfAny(graph.steps, node.ID) {
		// What it writes would be saved on its own.
		return nil, fmt.Errorf("node %q is a step of a transaction, and none is open", node.Name)
	}
	if _, found := runner.executors.Lookup(node.Definition.ExecutorID); !found {
		return nil, fmt.Errorf("node %q executor %q is not registered", node.ID, node.Definition.ExecutorID)
	}
	if request.BeforeEffects != nil && state.mustBeStored(graph, node, request.ReportsFailure) {
		if err := request.Effects(ctx); err != nil {
			return nil, err
		}
	}
	// The node starts here, and every row this invocation writes keeps the
	// moment: a retried success reads the time its retries took with it, as
	// n8n counts a node's execution time.
	started := request.clock()
	if request.NodeStartSink != nil {
		request.NodeStartSink(node.ID)
	}
	plan := graph.plans[node.ID]
	policy, input := plan.policy, invocation.input
	if plan.executeOnce {
		// Execute Once means the node sees the first item, not the batch.
		input = firstItemOnly(graph, node.ID, input)
	}
	if node.Definition.Transaction {
		return nil, runner.runTransaction(ctx, graph, request, state, node, input, policy, started)
	}
	if node.Definition.LoopEntry && !invocation.back && state.onBatch(graph, node.ID) {
		state.beginAnew(graph, node, request)
	}
	return runner.runInvocation(ctx, graph, request, state, node, input, policy, started, &responseCapture{})
}

// otherEnds answers how long the run's output is so far besides this node's, or
// is nil for a node whose output is none of it.
func (state *runState) otherEnds(graph preparedGraph, nodeID string) func() int64 {
	if len(graph.outgoing[nodeID]) > 0 {
		return nil
	}
	return func() int64 {
		size := int64(0)
		for ended, output := range state.result.Output {
			if ended != nodeID {
				size += state.memory.roomOf(output)
			}
		}
		return size
	}
}

// completeUnrun completes a node that has its output without being invoked,
// or put together from what its items gave, unless there is no room for it. made has
// what putting it together took.
func (state *runState) completeUnrun(ctx context.Context, graph preparedGraph, node workflow.IRNode, output workflow.NodeOutput, run NodeRun, made *runmemory.Step, request *Request) error {
	if err := state.memory.keep(ctx, run.Input, output, state.otherEnds(graph, node.ID), made); err != nil {
		state.record(NodeRun{NodeID: node.ID, Input: run.Input, Error: err, ErrorCode: "node.failed"}, request)
		return nodeFailure(node, err)
	}
	return state.complete(graph, node, run.Input, output, run, request)
}

// runInvocation executes one node on its input and completes it. capture holds
// what a resumed node had collected for its row before it was suspended, and
// is empty for every other.
func (runner *Runner) runInvocation(ctx context.Context, graph preparedGraph, request *Request, state *runState, node workflow.IRNode, input workflow.NodeInput, policy retry, started time.Time, capture *responseCapture) (*SuspendError, error) {
	// A node that tolerates failures is resolved one item at a time, because
	// n8n resolves continueOnFail inside the item loop: one failing item must
	// not discard the items that already succeeded or skip the ones after it.
	if graph.plans[node.ID].perItem && len(input[mainPortName]) > 0 {
		return runner.runPerItem(ctx, graph, request, state, node, input, policy, started, capture)
	}

	output, cause, code, attempt, suspended, err := runner.invoke(ctx, graph, node, input, request, state, policy, capture)
	if err != nil {
		return nil, err
	}
	if suspended != nil {
		return suspendWithCheckpoint(ctx, suspended, node, input, attempt, state, request, nil, capture)
	}
	if cause != nil {
		// A whole-batch node that ran its items one at a time and says which
		// failed continues past them, as n8n does inside its item loop.
		if outcomes, ok := toleratedOutcomes(cause, policy, input); ok && policy.goesOn(cause) {
			// Stamped item by item as it is assembled, as runPerItem stamps.
			sources := lineageSources(graph.incoming[node.ID], input)
			making, step := state.memory.step(ctx)
			defer step.End()
			if err := state.memory.make(making, input, outcomes.size(node, input[mainPortName], policy.onError), state.otherEnds(graph, node.ID), 0); err != nil {
				state.record(NodeRun{NodeID: node.ID, Input: input, Error: err, Attempt: attempt, ErrorCode: "node.failed",
					Console: capture.consoleOutput(), AILog: capture.aiLogOutput(), StartedAt: started}, request)
				return nil, nodeFailure(node, err)
			}
			assembled := state.assembleOutcomes(node, sources, input, outcomes, policy.onError)
			state.withEmptyItem(node, sources, input, assembled)
			first := outcomes.first()
			if errors.Is(cause, context.Canceled) && !errors.Is(first, context.Canceled) {
				first = fmt.Errorf("%w (%w)", first, context.Canceled)
			}
			run := NodeRun{NodeID: node.ID, Input: input, Error: first, Attempt: attempt, ErrorCode: "node.partial",
				Response: capture.response, Console: capture.consoleOutput(), AILog: capture.aiLogOutput(), StartedAt: started}
			if outcomes.failed() == len(outcomes) {
				run.ErrorCode = "node.failed"
			}
			return nil, state.completeUnrun(ctx, graph, node, assembled, run, step, request)
		}
		var kept error
		if policy.goesOn(cause) {
			// Tolerated: the node emits error items rather than aborting, and the
			// run carries on. The items are not the input passed through — a
			// downstream node has to be able to tell a tolerated failure from a
			// success.
			output, kept = state.memory.keepFailed(ctx, input, state.otherEnds(graph, node.ID), func(withInput bool) madeSize {
				return failedItems(node, input[mainPortName], cause, withInput && policy.onError == errorBranch)
			}, func(withInput bool) workflow.NodeOutput {
				return toleratedOutput(node, input, cause, policy.onError, withInput)
			})
		}
		if !policy.goesOn(cause) || kept != nil {
			// The console is kept on a failure too: what the code printed
			// before it failed is usually how its author finds out why.
			cause = cmp.Or(kept, cause)
			state.record(NodeRun{NodeID: node.ID, Input: input, Error: cause, Attempt: attempt, RunIndex: len(state.runs[node.ID]), ErrorCode: code,
				Console: capture.consoleOutput(), AILog: capture.aiLogOutput(), StartedAt: started}, request)
			return nil, nodeFailure(node, cause)
		}
		if node.Definition.LoopEntry {
			// It is over, and the next items it gets are a list of their own.
			clear(request.NodeState[node.ID])
		}
		// A failure routed to the error output leaves the first output empty,
		// and Always Output Data treats that as it would a success that
		// returned nothing there.
		state.withEmptyItem(node, lineageSources(graph.incoming[node.ID], input), input, output)
		// Stamped exactly as a success would have been: each error item stands
		// for the input item that failed, and pairs with it.
		state.stampProvenance(node, graph.incoming[node.ID], input, output)
		return nil, state.complete(graph, node, input, output, NodeRun{
			NodeID: node.ID, Input: input, Error: cause, Attempt: attempt, ErrorCode: code,
			Response: capture.response, Console: capture.consoleOutput(), AILog: capture.aiLogOutput(), StartedAt: started,
		}, request)
	}

	if got, want := len(output), expectedPorts(node); got != want {
		return nil, fmt.Errorf("node %q returned %d output streams, want %d", node.ID, got, want)
	}
	output = withErrorPort(node, shareOutput(output))
	state.withEmptyItem(node, lineageSources(graph.incoming[node.ID], input), input, output)
	// Provenance the executor did not set is inferred by position, but only
	// when that inference is actually sound: exactly one incoming item port
	// that delivered, and a matching item count. An executor that reorders or
	// filters must set its own, which is why IF and Merge do.
	state.stampProvenance(node, graph.incoming[node.ID], input, output)
	return nil, state.complete(graph, node, input, output, NodeRun{
		NodeID: node.ID, Input: input, Attempt: attempt,
		Response: capture.response, Console: capture.consoleOutput(), AILog: capture.aiLogOutput(), StartedAt: started,
	}, request)
}

// invoke runs one node invocation with its retry budget.
//
// It returns the output on success, or the last cause with the code that
// classifies it. A suspension is neither: it ends the run with no retry and no
// failure row, and the caller hands the signal back to the service.
//
// The suspended signal leaves without a checkpoint: the caller attaches it
// (suspendWithCheckpoint), because the stack a checkpoint carries is the
// caller's. A node that suspends one item at a time still owes the items after
// it, and only the loop that ran them knows which ones those are.
func (runner *Runner) invoke(ctx context.Context, graph preparedGraph, node workflow.IRNode, input workflow.NodeInput, request *Request, state *runState, policy retry, capture *responseCapture) (workflow.NodeOutput, error, string, int, *SuspendError, error) {
	executor, _ := runner.executors.Lookup(node.Definition.ExecutorID)
	var (
		output  workflow.NodeOutput
		cause   error
		code    string
		attempt int
	)
	// A resumed execution is one attempt. The answer it was given stands for
	// one try: retried, a payment a person allowed once could be made twice.
	resumed := state.resumed
	state.resumed = nil
	// The rows recorded here are of the run that complete will number so.
	run, retried := len(state.runs[node.ID]), 0
	if capture != nil {
		retried = capture.retried
	}
	first := 1
	if resumed != nil {
		first, policy.attempts = resumed.attempt, resumed.attempt
	}
	for attempt = first; attempt <= policy.attempts; attempt++ {
		// A failed attempt's row is timed from its own start, so a reader
		// sees what each try took rather than each one reading the same
		// start as the first.
		attemptStarted := request.clock()
		// The per-node context is rebuilt each time round, because its cancel
		// must fire per attempt rather than once for all of them — a shared
		// deadline would make the second attempt inherit the first one's
		// remaining time.
		nodeCtx, cancel, timeout, err := nodeContext(ctx, node)
		if err != nil {
			state.record(NodeRun{NodeID: node.ID, Input: input, Error: err, Attempt: retried + attempt, RunIndex: run, ErrorCode: "config.invalid", StartedAt: attemptStarted}, request)
			return nil, nil, "", attempt, nil, err
		}
		execution := cloneRequest(*request)
		// How many times the node has run in this execution, which `$runIndex`
		// reads. The trace row's own RunIndex also counts the deliveries a
		// skipped branch recorded, so the two differ after a skip.
		execution.RunIndex = state.executions[node.ID]
		execution.TolerateItemFailures = policy.onError != errorStop
		// Which output of each earlier node `$('X').all()` reads is this
		// node's, so it is set here rather than kept on the shared request.
		execution.NodeBranches = state.connectedOutputsFor(graph, node.ID)
		execution.previous = connectedNode(graph, execution.NodeItems, node.ID)
		execution.ParameterLabel = graph.plans[node.ID].label
		if resumed != nil {
			execution.Resumed = &resumed.call
		}
		// The node's events are wrapped so an answer it produces is captured
		// for its trace row. A nil capture (a caller that wants none) leaves
		// the sink exactly as it was.
		if capture != nil {
			execution.Events = capture.sink(execution.Events)
			execution.ItemOffset, execution.whole = capture.item, capture.whole
		}
		// The credentials this attempt resolves are noted so its error can be
		// scrubbed of their secrets before anything records it; see
		// resolvedSecrets.
		secrets := &resolvedSecrets{}
		execution.Credentials = secrets.recording(execution.Credentials)
		execution.ScrubSecrets = secrets.scrubText
		if capture != nil {
			capture.secrets = append(capture.secrets, secrets)
		}
		execution.done = nodeCtx.Done()
		stepCtx, step := state.memory.step(nodeCtx)
		execution.memory = state.memory.expressions(stepCtx)
		if err = state.memory.input(stepCtx, input); err == nil {
			handed := cloneInput(input)
			if execution.whole != nil {
				execution.whole = execution.whole.without(handed)
			}
			output, err = executeNode(stepCtx, executor, node, handed, execution, request.Log)
		}
		cancel()
		jsonNumbers(output)
		if err == nil {
			// The run is about to hold what the node put out, until it ends.
			if err = state.memory.keep(ctx, input, output, state.otherEnds(graph, node.ID), step); err != nil {
				output = nil
			}
		}
		step.End()
		awaiting.Kept(ctx)
		err = secrets.scrub(err)
		if refused := state.memory.turnedAway(); refused != nil {
			output, err = nil, refused
		}
		if errors.Is(err, expression.ErrStopped) && errors.Is(ctx.Err(), context.Canceled) {
			// The run was cancelled, or the server is shutting down: neither is
			// a failure of the node.
			err = fmt.Errorf("%w (%w)", err, ctx.Err())
		}
		var suspended *SuspendError
		if err != nil && errors.As(err, &suspended) {
			return nil, nil, "", attempt, suspended, nil
		}
		if err == nil {
			return output, nil, "", attempt, nil, nil
		}
		cause, code = err, "node.failed"
		// Items that failed while the node continues on failure are its
		// answer, not a failed attempt: n8n catches them inside its item loop
		// and never retries the node for them.
		var outcomes ItemOutcomes
		if policy.onError != errorStop && errors.As(err, &outcomes) {
			return output, cause, code, attempt, nil, nil
		}
		// Not tried again: nobody knows how far a node got that panicked, and
		// what it sent would be sent twice. A sub-workflow's panic counts too.
		// Nor would a node whose output there is no room for do better.
		if errors.Is(err, panics.ErrStopped) || runmemory.Refused(err) {
			return output, cause, code, attempt, nil, nil
		}
		// The run's time first: when it is over, the step's own is as well.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cause, code = overRunLimit(ctx, err), "execution.timeout"
		} else if timeout > 0 && errors.Is(nodeCtx.Err(), context.DeadlineExceeded) {
			cause, code = overStepLimit(timeout, err), "node.timeout"
		}
		// A batch that failed as a whole while the node continues on failure
		// is its answer too: n8n's Code node catches that failure itself. It
		// keeps its code, so a tolerated timeout still reads as one.
		var batch *BatchFailure
		if policy.onError != errorStop && errors.As(err, &batch) {
			return output, cause, code, attempt, nil, nil
		}
		// A failed attempt is a row of its own, so a reader can see that a node
		// succeeded on its third try rather than only that it succeeded.
		if attempt < policy.attempts {
			// Each attempt's row keeps what that attempt printed.
			state.record(NodeRun{NodeID: node.ID, Input: input, Error: cause, Attempt: retried + attempt, RunIndex: run, ErrorCode: code,
				Console: capture.takeConsole(), AILog: capture.takeAILog(), StartedAt: attemptStarted}, request)
			if !sleepBetweenAttempts(ctx, policy.wait) {
				// The execution was cancelled while waiting, or its time was over;
				// stop here rather than burning the remaining attempts.
				cause, code = overRunLimit(ctx, ctx.Err()), "execution.cancelled"
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					code = "execution.timeout"
				}
				state.record(NodeRun{NodeID: node.ID, Input: input, Error: cause, Attempt: retried + attempt + 1, RunIndex: run, ErrorCode: code}, request)
				return nil, nil, "", attempt, nil, nodeFailure(node, cause)
			}
		}
	}
	return output, cause, code, attempt - 1, nil, nil
}

// executeNode runs a node's executor. A panic in it is the node's error like any
// other, with its row, its error output and the run's error workflow; it used
// to end the server.
func executeNode(ctx context.Context, executor Executor, node workflow.IRNode, input workflow.NodeInput, request Request, log *slog.Logger) (output workflow.NodeOutput, err error) {
	defer func() {
		if value := recover(); value != nil {
			panics.Log(log, "a node", value, "execution", request.Execution.ID, "workflow", request.Execution.WorkflowID, "node", node.ID, "type", node.Type)
			output, err = nil, errNodePanicked
		}
	}()
	return executor.Execute(ctx, node, input, request)
}

// runPerItem runs a node once per input item, so a tolerated failure costs the
// failing item and nothing else.
func (runner *Runner) runPerItem(ctx context.Context, graph preparedGraph, request *Request, state *runState, node workflow.IRNode, input workflow.NodeInput, policy retry, started time.Time, capture *responseCapture) (*SuspendError, error) {
	assembled := make(workflow.NodeOutput, len(node.Definition.Outputs))
	for index := range assembled {
		assembled[index] = []workflow.Item{}
	}
	return runner.resolveItems(ctx, graph, request, state, node, input, policy, perItemProgress{assembled: assembled, capture: capture, started: started})
}

// perItemProgress is how far one per-item run has got: the next item to
// resolve, and what the items before it produced. A run that suspends on an
// item carries it across the suspension, so the resume continues the same run
// rather than starting another.
type perItemProgress struct {
	next       int
	assembled  workflow.NodeOutput
	failed     int
	firstCause error
	// One capture for the whole run, so a Respond node resolved item by item
	// answers the caller from the first item — the same item the boundary
	// answers from.
	capture *responseCapture
	// started is when the run's first item began, which its one row is timed
	// from. A run resumed from a checkpoint is timed from the resume, as n8n
	// times a node that continues after a wait: the time spent suspended is
	// the execution's, not the node's.
	started time.Time
}

// resolveItems resolves a per-item run's items from progress.next on, and
// completes the node once, with every item's outcome, when the last is done.
//
// An item that suspends ends the pass, and the run goes into the checkpoint
// whole — the invocation's input, the position that waited, and what the items
// before it produced — rather than as a finished piece plus a fresh invocation
// for the rest. Completing each piece on its own made one run into several: the
// node's trace row, `$runIndex`, the branch below it and the execution's
// output all saw pieces, the output keeping only the last, and a loop body got
// one return per piece instead of one per batch.
func (runner *Runner) resolveItems(ctx context.Context, graph preparedGraph, request *Request, state *runState, node workflow.IRNode, input workflow.NodeInput, policy retry, progress perItemProgress) (*SuspendError, error) {
	items := input[mainPortName]
	assembled := progress.assembled
	errorPort := errorPortIndex(node)
	sources := lineageSources(graph.incoming[node.ID], input)
	firstCause, failed, capture := progress.firstCause, progress.failed, progress.capture
	if len(items) > 1 && !request.Workflow.NullsAsText {
		// A workflow saved before 0.2.0 goes on reading each item as the only one.
		capture.whole = &wholeInput{input: input, view: &inputView{}}
	}
	defer state.memory.byItem(input, assembled)()
	for position := progress.next; position < len(items); position++ {
		item := items[position]
		// Where this item's output will start on each port, so what it adds
		// is stamped against this item alone.
		before := make([]int, len(assembled))
		for index, port := range assembled {
			before[index] = len(port)
		}

		itemInput := singleItemInput(input, item)
		capture.item = position
		output, cause, _, attempt, suspended, err := runner.invoke(ctx, graph, node, itemInput, request, state, policy, capture)
		if err != nil {
			return nil, err
		}
		if suspended != nil {
			// The checkpoint is the only thing a resumed run reads its work
			// from, and the items before this one exist only here: they are
			// finished, so nothing schedules them. A suspension on the only
			// item has nothing to carry and writes the checkpoint it always
			// did.
			var partial *PartialOutput
			if len(items) > 1 {
				partial = &PartialOutput{
					Output: shareOutput(assembled), Failed: failed, Retried: capture.retried,
					Input: shareInput(input), Position: position,
					Response: capture.response, Console: capture.consoleOutput(), AILog: capture.aiLogOutput(),
				}
				if firstCause != nil {
					partial.Error = firstCause.Error()
				}
			}
			return suspendWithCheckpoint(ctx, suspended, node, itemInput, attempt, state, request, partial, capture)
		}
		// Every try but the last left a row of its own.
		capture.retried += max(attempt, 1) - 1
		if cause != nil {
			failed++
			if firstCause == nil {
				firstCause = cause
			}
			var failedItem workflow.NodeOutput
			kept := cause
			if policy.goesOn(cause) {
				failedItem, kept = state.memory.keepFailed(ctx, itemInput, state.otherEnds(graph, node.ID), func(withInput bool) madeSize {
					return failedItems(node, itemInput[mainPortName], cause, withInput && policy.onError == errorBranch)
				}, func(withInput bool) workflow.NodeOutput {
					return workflow.NodeOutput{{errorItem(node, item, cause, withInput && policy.onError == errorBranch)}}
				})
			}
			if kept != nil {
				state.record(NodeRun{NodeID: node.ID, Input: input, Error: kept, Attempt: capture.retried + 1, RunIndex: len(state.runs[node.ID]), ErrorCode: "node.failed",
					Console: capture.consoleOutput(), AILog: capture.aiLogOutput(), StartedAt: progress.started}, request)
				return nil, nodeFailure(node, kept)
			}
			switch {
			case errorPort >= 0 && policy.onError == errorBranch:
				assembled[errorPort] = append(assembled[errorPort], failedItem[0]...)
			case policy.onError == errorRegular && len(failedItem[0]) == 1:
				layRegularFailure(node, assembled, item, failedItem[0][0])
			default:
				assembled[0] = append(assembled[0], failedItem[0]...)
			}
		} else {
			mergeOutput(assembled, output)
		}
		state.stampPerItem(node, sources, item, assembled, before)
	}
	// Always Output Data looks at the run, not at one item's call: a node
	// whose every item went to its error output still ran, and its first
	// output is empty.
	state.withEmptyItem(node, sources, input, assembled)
	run := NodeRun{NodeID: node.ID, Input: input, Error: firstCause, Attempt: capture.retried + 1, Response: capture.response, Console: capture.consoleOutput(), AILog: capture.aiLogOutput(),
		StartedAt: progress.started}
	if firstCause != nil {
		run.ErrorCode = "node.partial"
		if failed == len(items) {
			run.ErrorCode = "node.failed"
		}
	}
	return nil, state.complete(graph, node, input, assembled, run, request)
}

// skip records a node a branch reached with no items, and passes the same
// emptiness on: the cascade downstream falls out of this one rule instead of
// needing a second traversal.
func (state *runState) skip(graph preparedGraph, invocation pendingInvocation, request *Request) {
	node := graph.nodes[invocation.nodeID]
	empty := make(workflow.NodeOutput, len(node.Definition.Outputs))
	for index := range empty {
		empty[index] = []workflow.Item{}
	}
	state.runs[node.ID] = append(state.runs[node.ID], cloneOutput(empty))
	state.record(NodeRun{NodeID: node.ID, Input: invocation.input, Skipped: true, Output: empty}, request)
	// A node an earlier pass of a loop ran keeps that run as its result: the
	// If that ends a loop sends nothing back on its last pass, and taking that
	// as the node's output would hand a Merge after the loop an empty input
	// in place of the node's last real one, and the run would report success
	// having dropped it. The skipped pass is still a row in the trace.
	if _, done := state.completed[node.ID]; done && state.executions[node.ID] > 0 {
		return
	}
	state.completed[node.ID] = empty
	if len(graph.outgoing[node.ID]) == 0 {
		state.result.Output[node.ID] = cloneOutput(empty)
	}
	// Deliberately not pushed on: emptiness travels no further than the node it
	// reached. Everything below an unreached node is recorded as skipped at the
	// end of the run, and pushing emptiness around a loop's back edge would
	// never stop.
}

// passThrough is what a disabled node emits: its first main input, unchanged.
func passThrough(node workflow.IRNode, input workflow.NodeInput) workflow.NodeOutput {
	output := make(workflow.NodeOutput, len(node.Definition.Outputs))
	for index := range output {
		output[index] = []workflow.Item{}
	}
	// Items passed through are not documents. A data loader is switched off to
	// stop what it reads being stored, so it hands over nothing.
	if len(output) == 0 || node.Definition.Outputs[0].Kind == workflow.ConnectionDocument {
		return output
	}
	// The first declared item input is the one n8n forwards. A disabled node
	// with no item input has nothing to pass and simply does not run.
	for _, port := range node.Definition.Inputs {
		if port.Kind != workflow.ConnectionMain {
			continue
		}
		output[0] = shareItems(input[port.Name])
		break
	}
	return output
}

// withoutHops drops the hops (PairedItem.From) of items that come from
// outside this run — a pinned node's recorded items, or the output a partial
// run reuses from an earlier execution. A hop names a run of this execution by
// number, and the same number in another execution is another item; walked
// here, it would pair with whatever this run happens to hold there. The
// output is the caller's own copy, so it is changed in place.
func withoutHops(output workflow.NodeOutput) workflow.NodeOutput {
	for _, port := range output {
		for index := range port {
			if port[index].Paired == nil || port[index].Paired.From == nil {
				continue
			}
			paired := *port[index].Paired
			paired.From, paired.Between, paired.Shared = nil, nil, false
			port[index].Paired = &paired
		}
	}
	return output
}

// pinnedOutput is what a pinned node emits: its pinned items on the first
// output, nothing on the others — the same shape passThrough gives a disabled
// node, so every downstream delivery sees a whole output either way.
func pinnedOutput(node workflow.IRNode, items []workflow.Item) workflow.NodeOutput {
	output := make(workflow.NodeOutput, len(node.Definition.Outputs))
	for index := range output {
		output[index] = []workflow.Item{}
	}
	if len(output) == 0 {
		return output
	}
	output[0] = cloneItems(items)
	return output
}

// singleItemInput is one invocation's input for a single item (or a run of
// them): the item ports other than the main one are configuration and stay as
// they are.
func singleItemInput(input workflow.NodeInput, items ...workflow.Item) workflow.NodeInput {
	single := make(workflow.NodeInput, len(input))
	for port, portItems := range input {
		if port == mainPortName {
			continue
		}
		single[port] = portItems
	}
	single[mainPortName] = cloneItems(items)
	return single
}

// mergeOutput appends one invocation's streams onto the assembled result, port
// by port: a node that routes an item to its second port, such as an IF, has to
// have both ports collected across the items it was given.
func mergeOutput(assembled workflow.NodeOutput, output workflow.NodeOutput) {
	for index, port := range output {
		if index >= len(assembled) {
			break
		}
		assembled[index] = append(assembled[index], port...)
	}
}

// withEmptyItem is Always Output Data, applied to a node that ran: when its
// first output has no items, one empty item goes there, so the branch on that
// output does not silently stop.
//
// Only the first output is looked at, and only it gets the item, which is
// n8n's rule: an IF that sent everything to `false` also runs its `true`
// branch on the empty item, and a node whose items all went to its error
// output also runs its success branch. The other outputs stay as the node
// returned them.
//
// The item stands for the node's whole input, as n8n's does. One input item
// is the item it descends from; several have no single one, and the lineage
// says so rather than naming the first.
func (state *runState) withEmptyItem(node workflow.IRNode, sources []workflow.IREdge, input workflow.NodeInput, output workflow.NodeOutput) {
	if !settingBool(node.Settings, "alwaysOutputData") || len(output) == 0 || len(output[0]) > 0 {
		return
	}
	var from *workflow.Item
	if port, single := onlyPort(sources); single {
		if incoming := input[port]; len(incoming) == 1 {
			from = &incoming[0]
		}
	}
	output[0] = []workflow.Item{{JSON: map[string]any{}, Paired: state.lineageOf(node, sources, 0, from)}}
}

// firstItemOnly is Execute Once: the node sees the first item of each main input
// rather than the batch. What configures it, such as the tools of an agent, is no
// batch and stays whole.
func firstItemOnly(graph preparedGraph, nodeID string, input workflow.NodeInput) workflow.NodeInput {
	first := maps.Clone(input)
	for _, edge := range graph.incoming[nodeID] {
		if items := input[edge.Target.Port]; edge.Kind == workflow.ConnectionMain && len(items) > 1 {
			first[edge.Target.Port] = items[:1]
		}
	}
	return first
}

// The two ports a loop node declares, named as the node declares them.
const (
	donePortName = "done"
	loopPortName = "loop"
)

// portHasItems reports whether one of a node's declared output ports carried
// items in this run.
func portHasItems(node workflow.IRNode, output workflow.NodeOutput, port string) bool {
	return len(portItems(node, output, port)) > 0
}

// errorPortName is the extra output a node that continues on a separate error
// branch declares. The compiler appends it from the node's own setting, so a
// workflow with a wired error branch compiles and runs.
const errorPortName = "error"

// errorPortIndex is where that port sits, or -1 when the node has none.
func errorPortIndex(node workflow.IRNode) int {
	if onErrorMode(node.Settings) != errorBranch {
		return -1
	}
	last := len(node.Definition.Outputs) - 1
	if last >= 0 && node.Definition.Outputs[last].Name == errorPortName {
		return last
	}
	return -1
}

// expectedPorts is how many streams the executor returns. The error port is the
// runner's, not the executor's: an executor knows nothing about error routing.
func expectedPorts(node workflow.IRNode) int {
	if index := errorPortIndex(node); index >= 0 {
		return index
	}
	return len(node.Definition.Outputs)
}

// withErrorPort pads a run's output to the declared arity, leaving the error
// port empty when nothing failed.
func withErrorPort(node workflow.IRNode, output workflow.NodeOutput) workflow.NodeOutput {
	index := errorPortIndex(node)
	if index < 0 || index < len(output) {
		return output
	}
	padded := make(workflow.NodeOutput, index+1)
	copy(padded, output)
	for position := len(output); position <= index; position++ {
		padded[position] = []workflow.Item{}
	}
	return padded
}

// errorItem is one tolerated failure in n8n's shape: the error itself on the
// main output, and the input item plus the error on the error output, so an
// imported check such as `{{ $json.error }}` matches.
//
// The error is the {message, node} object, or the message alone for a node
// whose definition says n8n's writes it that way (the Code node); see
// itemMessageOf for that text.
//
// Its lineage is left to the runner, which stamps it exactly as it stamps the
// item that would have succeeded in its place. Copying the input item's own
// stamp carried a lost one along, which said the error item had no lineage
// when it descends from exactly one item: the one that failed.
func errorItem(node workflow.IRNode, item workflow.Item, cause error, withInput bool) workflow.Item {
	fields := make(map[string]any, len(item.JSON)+1)
	if withInput {
		for key, value := range item.JSON {
			fields[key] = cloneValue(value)
		}
	}
	if node.Definition.ErrorAsMessage {
		fields[ErrorItemKey] = itemMessageOf(node, cause)
	} else {
		descriptor := map[string]any{}
		var detailed itemErrorFields
		if errors.As(cause, &detailed) {
			for key, value := range detailed.ItemErrorFields() {
				descriptor[key] = value
			}
		}
		// The message and the node are the runner's, and an error's own
		// fields never stand in for them.
		descriptor["message"] = cause.Error()
		descriptor["node"] = node.Name
		fields[ErrorItemKey] = descriptor
	}
	return workflow.Item{JSON: fields, Binary: item.Binary}
}

// itemErrorFields is an error that knows more about itself than its text. An
// HTTP Request's failed status does: n8n's error item carries the status as
// `httpCode` and the service's answer beside the message, and a flow branches
// on them, so they are written into the error object with it. Only text
// values are scrubbed of a node's secrets (scrubbedError.As), so an error
// puts anything a service answered in a string.
type itemErrorFields interface {
	ItemErrorFields() map[string]any
}

// itemMessage is an error that knows the text its error item carries when
// that is the message alone. The JavaScript runtime's errors do: n8n's Code
// node writes the message and the line, without the error's type, which the
// run's own error text keeps.
type itemMessage interface {
	ItemMessage() string
}

// maxPollPasses is how often one execution may go round a poll: a loop
// through a Wait, which has no batch count to end it. It is also how often a
// node of a loop that ends through a branch may run in one execution. A poll every five
// minutes reaches it after about eight hours, past which a Schedule Trigger
// that checks once per run is the better shape. It is kept low because a
// suspended run stores every pass it has made, and rewrites them all on each
// pause.
var maxPollPasses = 100

// countPass counts one arrival at a poll's Wait and fails the run once the
// poll has gone round maxPollPasses times.
//
// A poll has no batch count to end it: it ends when the condition inside it
// says so. A Wait that pauses keeps such a loop slow, but a pause of zero, a
// Wait switched off, or a condition that is never met would go round for as
// long as the run is allowed to. The cap ends it with a message that says
// what happened, instead of a timeout that does not.
//
// The count is per poll, not per execution: a Loop Over Items outside the
// poll starts it afresh, so a poll inside a loop's body gets its full count
// for every batch. A Wait that only throttles a Loop Over Items is no poll
// and is never counted; its batches end it.
//
// A loop with neither a Wait nor a Loop Over Items, one that ends through a
// branch (workflow.RepeatGroups), is capped the same way, by counting every
// run of each of its nodes: such a loop may hold smaller loops inside it that
// skip any one node, so no single node sees every pass.
func (state *runState) countPass(graph preparedGraph, node workflow.IRNode, invocation pendingInvocation, request *Request) error {
	if node.Definition.LoopEntry {
		// A batch starts the count of every poll and repeat inside the loop's
		// body afresh, and of nothing else: a loop that feeds the batches, or
		// runs after them, would otherwise lose its count on every batch and
		// never reach the cap.
		body := graph.bodies[node.ID]
		for wait := range graph.polls {
			if body[wait] {
				delete(state.passes, wait)
			}
		}
		for member := range graph.repeats {
			if body[member] {
				delete(state.passes, member)
			}
		}
		for transaction := range graph.steps {
			if transaction != node.ID && body[transaction] {
				delete(state.passes, transaction)
			}
		}
		if node.Definition.Transaction {
			return state.countTransaction(node, invocation, request)
		}
		return nil
	}
	if _, repeats := graph.repeats[node.ID]; repeats {
		if state.passes[node.ID] >= maxPollPasses {
			cause := fmt.Errorf("ran %d times in one execution going round its loop, the most a node may in a loop "+
				"without a Wait or a Loop Over Items; check the condition that should end the loop, or process "+
				"the items with Loop Over Items", maxPollPasses)
			state.record(NodeRun{NodeID: node.ID, Input: invocation.input, Error: cause, ErrorCode: "node.failed",
				RunIndex: len(state.runs[node.ID]), StartedAt: request.clock()}, request)
			return nodeFailure(node, cause)
		}
		state.passes[node.ID]++
		return nil
	}
	if _, polls := graph.polls[node.ID]; !polls {
		return nil
	}
	if state.passes[node.ID] >= maxPollPasses {
		cause := fmt.Errorf("went round its loop %d times in one execution, the most a loop through a Wait may; "+
			"for a longer poll, start the workflow on a Schedule Trigger and check once per run", maxPollPasses)
		state.record(NodeRun{NodeID: node.ID, Input: invocation.input, Error: cause, ErrorCode: "node.failed",
			RunIndex: len(state.runs[node.ID]), StartedAt: request.clock()}, request)
		return nodeFailure(node, cause)
	}
	state.passes[node.ID]++
	// A pass of the poll starts afresh the count of a repeat inside it, the
	// way a batch does: a retry that may go round on every pass would
	// otherwise use up its count over the poll's passes.
	for member := range graph.repeats {
		if graph.polls[node.ID][member] {
			delete(state.passes, member)
		}
	}
	return nil
}

// nodeFailure is the run's error for a node that stopped it, naming the node
// by the name its author gave it. The id is an internal key — "n2", or an n8n
// UUID on an imported workflow — and reads as nothing to the person looking at
// the canvas. Most executors already open their error with the node's name, so
// that is not said twice.
func nodeFailure(node workflow.IRNode, cause error) error {
	if strings.HasPrefix(cause.Error(), fmt.Sprintf("node %q: ", node.Name)) {
		return fmt.Errorf("execute %w", cause)
	}
	return fmt.Errorf("execute node %q: %w", node.Name, cause)
}

// failedItemOutput is the node's FailedItemOutput as it is configured.
func failedItemOutput(node workflow.IRNode) string {
	if node.Definition.FailedItemOutputFor != nil {
		return node.Definition.FailedItemOutputFor(node.Parameters)
	}
	return node.Definition.FailedItemOutput
}

// layRegularFailure lays an item the node failed on where continueRegularOutput
// sends it. A node with a FailedItemOutput hands the item on as it came in, or
// lets it go; every other node lays the error item on its first output.
func layRegularFailure(node workflow.IRNode, assembled workflow.NodeOutput, item workflow.Item, failed workflow.Item) {
	switch port := failedItemOutput(node); port {
	case "":
		if len(assembled) > 0 {
			assembled[0] = append(assembled[0], failed)
		}
	case workflow.FailedItemDropped:
	default:
		for index, output := range node.Definition.Outputs {
			if output.Name == port && index < len(assembled) {
				assembled[index] = append(assembled[index], cloneItems([]workflow.Item{item})...)
				return
			}
		}
		if len(assembled) > 0 {
			assembled[0] = append(assembled[0], failed)
		}
	}
}

// itemMessageOf is the message-alone text of a tolerated failure: what the
// error says its item carries, or else its text without the node's name the
// run's error starts with.
func itemMessageOf(node workflow.IRNode, cause error) string {
	var described itemMessage
	if errors.As(cause, &described) {
		return described.ItemMessage()
	}
	return strings.TrimPrefix(cause.Error(), fmt.Sprintf("node %q: ", node.Name))
}

// toleratedOutput is a node-level tolerated failure: one error item per input
// item, so downstream item counts and paired-item lineage survive, and a single
// item when the node had no input to pair against or failed as a whole batch
// (a BatchFailure). That one has the first input item's fields on the error output, as
// n8n's has.
func toleratedOutput(node workflow.IRNode, input workflow.NodeInput, cause error, mode errorMode, withInput bool) workflow.NodeOutput {
	withInput = withInput && mode == errorBranch
	output := make(workflow.NodeOutput, len(node.Definition.Outputs))
	for index := range output {
		output[index] = []workflow.Item{}
	}
	items := make([]workflow.Item, 0, len(input[mainPortName]))
	var batch *BatchFailure
	failed := input[mainPortName]
	if errors.As(cause, &batch) {
		failed = failed[:min(len(failed), 1)]
		if !withInput || workflow.KeepsOldResults(node.Settings) {
			failed = nil
		}
	}
	for _, item := range failed {
		items = append(items, errorItem(node, item, cause, withInput))
	}
	if port := failedItemOutput(node); mode == errorRegular && port != "" && (len(items) > 0 || port == workflow.FailedItemDropped) {
		for index := range items {
			layRegularFailure(node, output, failed[index], items[index])
		}
		return output
	}
	if len(items) == 0 {
		items = []workflow.Item{errorItem(node, workflow.Item{JSON: map[string]any{}}, cause, withInput)}
	}
	if index := errorPortIndex(node); index >= 0 && mode == errorBranch {
		output[index] = items
		return output
	}
	if len(output) > 0 {
		output[0] = items
	}
	return output
}

// firstItem returns the first item of a node's first non-empty output port,
// which is what `$node["Name"]` exposes.
func firstItem(output workflow.NodeOutput) (map[string]any, bool) {
	for _, items := range output {
		if len(items) > 0 {
			return items[0].JSON, true
		}
	}
	return nil, false
}

func nodeContext(parent context.Context, node workflow.IRNode) (context.Context, context.CancelFunc, time.Duration, error) {
	value, found := node.Settings["timeoutSeconds"]
	if !found || value == nil {
		return parent, func() {}, 0, nil
	}
	seconds, err := timeoutSeconds(value)
	if err != nil {
		return parent, func() {}, 0, err
	}
	if seconds == 0 {
		return parent, func() {}, 0, nil
	}
	timeout := time.Duration(seconds * float64(time.Second))
	ctx, cancel := awaiting.Limit(parent, timeout)
	return ctx, cancel, timeout, nil
}

// settingNumber coerces a node setting to a number.
//
// Settings arrive from JSON, so an integer is a float64 and a json.Number is
// possible depending on how the document was decoded. One helper rather than a
// switch per setting: three copies of this had already started to appear.
func settingNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

// settingBool coerces a node setting to a boolean, tolerating the string forms
// a hand-written document or an import can produce.
func settingBool(settings map[string]any, key string) bool {
	value, found := settings[key]
	if !found || value == nil {
		return false
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return typed == "true"
	default:
		return false
	}
}

func timeoutSeconds(value any) (float64, error) {
	seconds, ok := settingNumber(value)
	if !ok {
		return 0, fmt.Errorf("timeoutSeconds must be numeric")
	}
	if seconds < 0 {
		return 0, fmt.Errorf("timeoutSeconds must not be negative")
	}
	return seconds, nil
}

// dependenciesComplete reports that every upstream node has reached a terminal
// state — run or skipped. It decides *when* a node may be considered, not
// whether it runs.
func dependenciesComplete(edges []workflow.IREdge, completed map[string]workflow.NodeOutput) bool {
	for _, edge := range edges {
		if _, found := completed[edge.Source.NodeID]; !found {
			return false
		}
	}
	return true
}

// deliveredItems is items as one edge delivers them from run run of its
// source: copies, each recording on its PairedItem the exact item of that run
// and output it is (From). Delivery is the one moment the runner knows that
// address for certain — which node, which output, which run, which position —
// and nothing an executor does later can know it again: IF, Filter, Merge and
// a loop hand items on with the lineage they arrived with, and a branch the
// stack holds behind a loop is delivered from a run that is no longer the
// latest by the time it runs. Recording it here is what lets `$('X').item`
// walk back through those nodes to the item it descends from instead of
// guessing from a position.
//
// An item with no PairedItem is left without one: there is nothing it could
// be paired through, and inventing a stamp for it would change how the
// routing executors treat it.
func deliveredItems(edge workflow.IREdge, run int, items []workflow.Item) []workflow.Item {
	cloned := shareItems(items)
	for index := range cloned {
		// shareItems gave each copy a PairedItem of its own, so setting its
		// hop changes no other item's.
		if cloned[index].Paired == nil {
			continue
		}
		cloned[index].Paired.Between, cloned[index].Paired.Shared = nil, false
		cloned[index].Paired.From = []workflow.ItemRef{{
			NodeID: edge.Source.NodeID, Port: edge.Source.Port, Output: edge.SourceOutputIndex,
			Run: run, Index: index,
		}}
	}
	return cloned
}

// clock reads the time a trace row is stamped with, in UTC as the store keeps
// it.
func (request *Request) clock() time.Time {
	if request.Now != nil {
		return request.Now().UTC()
	}
	return time.Now().UTC()
}

// cloneRequest is what each executor is handed.
//
// Every field an expression can read has to be here. `NodeItems`, `Workflow`
// and `TriggerNodeID` were not, which meant `$('Name')` — the form every
// imported n8n workflow uses to read an earlier node — resolved to "that node
// has not produced output in this run" no matter what had run. The evaluator
// was right and the data never reached it.
func cloneRequest(request Request) Request {
	cloned := Request{
		// Shared, not copied, as NodeOutputs and NodeItems below are: what a
		// node recorded is read by everything after it and written by nothing.
		Input:         request.Input,
		Execution:     request.Execution,
		TriggerNodeID: request.TriggerNodeID,
		BeforeEffects: request.BeforeEffects, ReportsFailure: request.ReportsFailure,
		OpenTransaction: request.OpenTransaction,
		// Shared, not copied: nothing writes a partial run's plan once it starts.
		Partial:  request.Partial,
		Workflow: request.Workflow,
		// Shared, not copied: nothing writes the trigger's parameters.
		Trigger:       request.Trigger,
		Binaries:      request.Binaries,
		Credentials:   request.Credentials,
		Events:        request.Events,
		NodeRunSink:   request.NodeRunSink,
		NodeStartSink: request.NodeStartSink,
		Now:           request.Now,
		Workflows:     request.Workflows,
		// Shared, not copied: every node run of the execution reads and
		// writes the one handle.
		StaticData: request.StaticData,
		Dedupe:     request.Dedupe,
		CustomData: request.CustomData,
		SendEvents: request.SendEvents,
		Workspace:  request.Workspace,
		Env:        maps.Clone(request.Env),
		// Shared, not copied: nothing writes the map once the run starts.
		Vars:        request.Vars,
		NodeOutputs: maps.Clone(request.NodeOutputs),
		// A shallow copy of the map: the runner replaces whole entries as the graph
		// progresses rather than mutating one in place, so an executor holding this
		// map cannot see a half-written node.
		NodeItems: maps.Clone(request.NodeItems),
		// The outer map is copied so one node cannot swap another's state entry out
		// from under the runner, but the inner maps are shared deliberately: a
		// node's own state is meant to be mutated across its invocations, and a
		// copy here would throw away every write a loop makes.
		NodeState: maps.Clone(request.NodeState),
		// Shared, not copied: the runner only appends runs between
		// invocations, and a walk reads runs that are already recorded.
		lineage: request.lineage,
		inputs:  &inputView{},
		results: request.results,
	}
	return cloned
}

// shareNodeState is every node's state for a checkpoint: maps and lists of its
// own, over the same data.
func shareNodeState(source map[string]map[string]any) map[string]map[string]any {
	shared := make(map[string]map[string]any, len(source))
	for id, fields := range source {
		own := make(map[string]any, len(fields))
		for key, value := range fields {
			if items, ok := value.([]workflow.Item); ok {
				// What a loop holds between batches, in memory.
				own[key] = shareItems(items)
				continue
			}
			own[key] = cloneValue(value)
		}
		shared[id] = own
	}
	return shared
}

func cloneStateFields(fields map[string]any) map[string]any {
	if fields == nil {
		return map[string]any{}
	}
	cloned := make(map[string]any, len(fields))
	for key, value := range fields {
		if items, ok := value.([]workflow.Item); ok {
			// What a loop holds between batches, in memory.
			cloned[key] = cloneItems(items)
			continue
		}
		cloned[key] = cloneValue(value)
	}
	return cloned
}

func cloneInput(input workflow.NodeInput) workflow.NodeInput {
	cloned := make(workflow.NodeInput, len(input))
	for port, items := range input {
		cloned[port] = cloneItems(items)
	}
	return cloned
}

func shareInput(input workflow.NodeInput) workflow.NodeInput {
	shared := make(workflow.NodeInput, len(input))
	for port, items := range input {
		shared[port] = shareItems(items)
	}
	return shared
}

func cloneOutput(output workflow.NodeOutput) workflow.NodeOutput {
	cloned := make(workflow.NodeOutput, len(output))
	for index, items := range output {
		cloned[index] = cloneItems(items)
	}
	return cloned
}

// shareOutput is shareItems for every port of an output.
func shareOutput(output workflow.NodeOutput) workflow.NodeOutput {
	shared := make(workflow.NodeOutput, len(output))
	for index, items := range output {
		shared[index] = shareItems(items)
	}
	return shared
}

// shareItems is a list of its own over the same data: each item has its own
// place and its own PairedItem, which the runner stamps, and reads the JSON
// and the files of the item it was made from.
//
// Data a node produced is written once and only read from then on: by the
// trace, by every expression that names the node, and by the nodes it feeds,
// each of which is handed a deep copy (invoke) because an executor may change
// its input in place. Copying it at every one of those steps instead copied a
// large body some eight times for each node it passed.
func shareItems(items []workflow.Item) []workflow.Item {
	shared := make([]workflow.Item, len(items))
	for index, item := range items {
		if item.Paired != nil {
			paired := *item.Paired
			item.Paired = &paired
		}
		if item.JSON == nil {
			item.JSON = map[string]any{}
		}
		shared[index] = item
	}
	return shared
}

func cloneItems(items []workflow.Item) []workflow.Item {
	cloned := make([]workflow.Item, len(items))
	for index, item := range items {
		cloned[index] = cloneItem(item)
	}
	return cloned
}

// cloneItem is the choke point every item passes through, which is why
// provenance is copied here rather than at each call site: missing it here is
// the kind of failure that stays invisible until one specific graph shape hits
// it.
func cloneItem(item workflow.Item) workflow.Item {
	cloned := workflow.Item{JSON: cloneMap(item.JSON), Binary: item.Binary}
	if item.Paired != nil {
		paired := *item.Paired
		cloned.Paired = &paired
	}
	return cloned
}

func cloneMap(source map[string]any) map[string]any {
	if source == nil {
		return map[string]any{}
	}
	cloned := make(map[string]any, len(source))
	for key, value := range source {
		cloned[key] = cloneValue(value)
	}
	return cloned
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneMap(typed)
	case []any:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = cloneValue(item)
		}
		return cloned
	default:
		return value
	}
}

// activeNodes is the part of a compiled graph that one execution runs.
//
// A workflow may declare several trigger roots and only one of them fires on
// any given run, so starting from a named trigger means walking from that node
// alone. The walk is the compiler's (workflow.IR.ReachFrom): forward over the
// item channel, and into a node that takes only attachments, such as the vector
// store a data loader hands its documents to. Attachment providers — a chat
// model, a memory, a tool — are then walked *backwards* from whatever was
// reached, since they are upstream of the node they configure rather than
// downstream of a trigger, and would otherwise be excluded from every run.
// This used to be a second walk here that knew only the item channel, so a
// store fed by a loader never ran and the run still read succeeded.
//
// An empty trigger runs everything, which is what a manual run of a workflow
// means and what keeps a single-root graph behaving exactly as before —
// everything except the disabled nodes no root reaches (workflow.IR.Stranded).
// No trigger's walk ever reaches those, and leaving them in a manual run would
// let an edge out of one hold up the live node it feeds, waiting for a node
// that never runs.
func activeNodes(ir workflow.IR, triggerNodeID string) (map[string]struct{}, error) {
	if triggerNodeID == "" {
		active := make(map[string]struct{}, len(ir.Nodes))
		stranded := ir.Stranded()
		for _, node := range ir.Nodes {
			if stranded[node.ID] {
				continue
			}
			active[node.ID] = struct{}{}
		}
		return active, nil
	}

	var known bool
	for _, node := range ir.Nodes {
		if node.ID == triggerNodeID {
			known = true
		}
	}
	if !known {
		return nil, fmt.Errorf("execution names trigger node %q, which is not in this workflow", triggerNodeID)
	}

	return ir.ReachFrom(triggerNodeID), nil
}

// errorMode is how a node handles a failure it could not retry away.
type errorMode int

const (
	// errorStop fails the execution. It is the default, and what n8n's
	// stopWorkflow means.
	errorStop errorMode = iota
	// errorRegular passes an error item on the node's own main output and keeps
	// the run going. It is what legacy continueOnFail and n8n's
	// continueRegularOutput both mean.
	errorRegular
	// errorBranch routes failed items to the node's own error output, so a
	// workflow can handle them without stopping.
	errorBranch
)

// onErrorMode reads the node's error handling.
//
// n8n 1.x writes onError; the 0.x UI wrote continueOnFail, and imported
// documents still carry it. They are the same setting under two names, and the
// importer maps the old one onto the new, so both are read here.
func onErrorMode(settings map[string]any) errorMode {
	if value, ok := settings["onError"].(string); ok {
		switch value {
		case "continueRegularOutput":
			return errorRegular
		case "continueErrorOutput":
			return errorBranch
		case "stopWorkflow":
			return errorStop
		}
	}
	if settingBool(settings, "continueOnFail") {
		return errorRegular
	}
	return errorStop
}

// retry is how a node handles its own failure.
type retry struct {
	// attempts is the total number of tries, so 1 means no retry at all.
	attempts int
	// wait is the delay between attempts.
	wait time.Duration
	// onError is what happens when every attempt failed.
	onError errorMode
}

// defaultRetryWait is used when retryOnFail is on and no delay was given.
//
// It is non-zero deliberately: without it, ticking Retry on Fail against a
// rate-limited API sends every attempt inside a millisecond, turning one
// failing request into a burst against an upstream that is already struggling.
const defaultRetryWait = time.Second

// retryPolicy reads the settings every node declares.
//
// The compiler has already refused an out-of-range value, so this clamps rather
// than errors: a document that reached the runner has valid settings, and a
// second error path here would only be reachable if that stopped being true.
func retryPolicy(settings map[string]any) retry {
	policy := retry{attempts: 1, wait: 0, onError: onErrorMode(settings)}
	if !settingBool(settings, "retryOnFail") {
		return policy
	}
	policy.attempts = 3
	if value, found := settings["maxTries"]; found && value != nil {
		if tries, ok := settingNumber(value); ok && tries >= 1 {
			policy.attempts = int(tries)
			if policy.attempts > workflow.MaxRetryAttempts {
				policy.attempts = workflow.MaxRetryAttempts
			}
		}
	}
	policy.wait = defaultRetryWait
	if value, found := settings["waitBetweenTries"]; found && value != nil {
		if milliseconds, ok := settingNumber(value); ok && milliseconds >= 0 {
			if milliseconds > workflow.MaxRetryWaitMilliseconds {
				milliseconds = workflow.MaxRetryWaitMilliseconds
			}
			policy.wait = time.Duration(milliseconds) * time.Millisecond
		}
	}
	return policy
}

// sleepBetweenAttempts waits, and reports false when the execution was
// cancelled instead — a retry loop must not outlive the run it belongs to.
func sleepBetweenAttempts(ctx context.Context, wait time.Duration) bool {
	return awaiting.Pause(ctx, wait) == nil
}

// ErrorItemKey is the field a tolerated failure writes on each item it emits.
//
// It is n8n's own name for it. Imported checks read `{{ $json.error }}`, so a
// descriptor under any other key matches nothing and the branch silently takes
// the wrong arm.
const ErrorItemKey = "error"

// mainPortName is the item channel every executor reads its work from. The
// document spells it, the compiler resolves ports against it, and the runner
// has to know which of a node's ports carries items when it hands an executor
// one item at a time.
const mainPortName = "main"

// itemInputPorts counts the item channels a node declares.
func itemInputPorts(node workflow.IRNode) int {
	ports := 0
	for _, port := range node.Definition.Inputs {
		if port.Kind == workflow.ConnectionMain {
			ports++
		}
	}
	return ports
}

// perItemTolerance reports whether this node's tolerated failures are resolved
// one item at a time.
//
// n8n resolves continueOnFail inside the node's item loop, so one failing item
// must not discard the items that already succeeded or skip the ones after it.
// Resolving it per item is only sound where an item is the unit of work: a
// single item input, no batching setting, and not a loop entry, whose state
// machine dispatches batches rather than items.
func perItemTolerance(node workflow.IRNode, policy retry) bool {
	if policy.onError == errorStop {
		return false
	}
	// A whole-batch node's items are one input: split into one-item calls, a
	// Code node that sums its items would sum one at a time and return a
	// plausible wrong answer for every item.
	if node.Definition.LoopEntry || node.Definition.WholeBatch || settingBool(node.Settings, "executeOnce") {
		return false
	}
	// A send and wait asks once for its whole input: run item by item it would
	// mail the question once per item and wait for every answer in turn.
	if batch := node.Definition.WholeBatchFor; batch != nil && batch(node.Parameters) {
		return false
	}
	return itemInputPorts(node) == 1
}

// stampProvenance fills in the lineage an executor did not set.
//
// Inference by position is a convenience, never the contract. It applies only
// when a node has exactly one incoming item port and produced exactly as many
// items as it consumed, which is the shape every one-to-one node has — Set,
// HTTP, a database query, a model call. A node that reorders, filters or
// aggregates must set its own provenance, because guessing there would produce
// a confident answer that happens to be wrong, which is the worst failure mode
// an imported workflow can have.
func (state *runState) stampProvenance(node workflow.IRNode, edges []workflow.IREdge, input workflow.NodeInput, output workflow.NodeOutput) {
	sources := lineageSources(edges, input)
	for portIndex := range output {
		// One in, one out, same count: the item at position N descends from
		// the item at position N. A port that a loop leads back to has several
		// edges, and each item it delivered carries its own hop.
		var incoming []workflow.Item
		oneToOne := false
		if port, single := onlyPort(sources); single {
			incoming = input[port]
			oneToOne = len(incoming) == len(output[portIndex])
		}
		for itemIndex := range output[portIndex] {
			if paired := output[portIndex][itemIndex].Paired; paired != nil {
				if joined(paired) {
					output[portIndex][itemIndex].Paired = state.joinedStamp(node, itemIndex, paired)
				}
				continue // The executor knew better.
			}
			var from *workflow.Item
			if oneToOne {
				from = &incoming[itemIndex]
			}
			stamp := state.lineageOf(node, sources, itemIndex, from)
			if itemIndex == 0 && !oneToOne && len(incoming) == 1 && incoming[0].Paired != nil && stamp.From == nil {
				// Whatever one item gave was made from it. The first says so for all:
				// a hop on each of 50,000 rows would be megabytes.
				stamp.From, stamp.Shared = incoming[0].Paired.From, true
			}
			output[portIndex][itemIndex].Paired = stamp
		}
	}
}

// stampPerItem fills in the lineage of what one per-item invocation added to
// the assembled output, which starts at before on each port.
//
// The invocation consumed exactly one item, so whatever it produced descends
// from that item: a port it gave one item to pairs that item with it, and a
// port it gave several to changed the count like any other node. Stamping the
// assembled output once instead compared the node's whole input with each
// port, and a node with an error output never has as many items on either port
// as it was given — so every item on both was marked lost.
func (state *runState) stampPerItem(node workflow.IRNode, sources []workflow.IREdge, item workflow.Item, assembled workflow.NodeOutput, before []int) {
	for portIndex := range assembled {
		added := assembled[portIndex][before[portIndex]:]
		var from *workflow.Item
		if len(added) == 1 {
			from = &item
		}
		for offset := range added {
			if added[offset].Paired != nil {
				continue // The executor knew better.
			}
			stamp := state.lineageOf(node, sources, before[portIndex]+offset, from)
			// Several items from one: their origin is lost like any other
			// count change, but the invocation was given this item alone, so
			// each of them was made from it — the hop n8n records for a node
			// run item by item.
			if from == nil && item.Paired != nil && stamp.From == nil {
				stamp.From = item.Paired.From
			}
			added[offset].Paired = stamp
		}
	}
}

// lineageOf is the lineage of an output item its executor left unset: the item
// at index of its own port, made from the incoming item from, or from nil when
// no single incoming item made it.
func (state *runState) lineageOf(node workflow.IRNode, sources []workflow.IREdge, index int, from *workflow.Item) *workflow.PairedItem {
	stamp := state.originOf(node, sources, index, from)
	// Whatever the origin says, an item made from one incoming item took one
	// exact hop from it, which is what `$('X').item` walks. An inherited
	// origin already carries it; a pointer or a lost stamp is new and is
	// given it here, so a count the origin lost upstream does not also lose
	// the hop.
	if from != nil && from.Paired != nil && stamp.From == nil {
		stamp.From = from.Paired.From
	}
	return stamp
}

// originOf is the origin half of lineageOf: what the item descends from, by
// the flat origin the expression layer compares.
func (state *runState) originOf(node workflow.IRNode, sources []workflow.IREdge, index int, from *workflow.Item) *workflow.PairedItem {
	runIndex := len(state.runs[node.ID])
	// A trigger has no input to descend from, so its items originate here
	// rather than having lost anything.
	if len(sources) == 0 {
		return &workflow.PairedItem{SourceNodeID: node.ID, RunIndex: runIndex, ItemIndex: index}
	}
	if len(sources) != 1 || from == nil {
		// Several inputs, or a changed item count: the correspondence is
		// genuinely unknown and saying so is the honest answer.
		return &workflow.PairedItem{SourceNodeID: node.ID, RunIndex: runIndex, ItemIndex: index, Lost: true}
	}
	// The item inherits the origin its incoming item already carried rather
	// than pointing at the node that delivered it.
	if origin := from.Paired; origin != nil && !origin.Lost {
		inherited := *origin
		return &inherited
	}
	if pointer := pointerInto(sources[0], *from); pointer != nil {
		return pointer
	}
	// The incoming item's lineage was lost further upstream and nothing on it
	// names the item of the node that delivered it, so this item's is lost too.
	return &workflow.PairedItem{SourceNodeID: node.ID, RunIndex: runIndex, ItemIndex: index, Lost: true}
}

// joined reports an item an executor combined from several (Merge by
// position, by fields, or every combination): it knows which items went into
// it, and says so with their hops, but no single one of them is the origin it
// descends from, so it names no node and leaves the stamp to the runner.
func joined(paired *workflow.PairedItem) bool {
	return paired.Lost && paired.SourceNodeID == "" && len(paired.From) > 0
}

// joinedStamp completes a joined item's stamp the way lineageOf stamps any
// item whose origin is lost — this node, run and position — keeping the hops
// the executor recorded, so the next node can still point at this item and a
// walk can still follow each item it was made from.
func (state *runState) joinedStamp(node workflow.IRNode, index int, paired *workflow.PairedItem) *workflow.PairedItem {
	from, between := fewHops(state.runs, paired.From)
	stamp := &workflow.PairedItem{SourceNodeID: node.ID, RunIndex: len(state.runs[node.ID]), ItemIndex: index, Lost: true, From: from}
	if len(between) > 0 {
		passed := between // so that only an item that has some takes the room
		stamp.Between = &passed
	}
	return stamp
}

// maxLineageDepth bounds how many origins one item's lineage holds: its own
// and those of the fan-outs it came through. Each fan-out adds one level, so
// without a bound a loop that splits items on every pass would grow every
// item's stamp with every pass.
const maxLineageDepth = 16

// anchorFanOuts gives each item of a fan-out an origin of its own.
//
// A fan-out is several items of one node's finished output that share one
// origin: Split Out splitting one item's list, a Code node returning several
// items for one input, a query returning several rows for one item. Left with
// that shared origin, the items are told apart only by their position, and
// the first node that reorders or filters them (Sort, Filter, a Code node that
// sorts) makes the position a confident wrong answer. So each of them becomes
// its own origin — this node, run, port and position — with the origin they
// shared as its Parent. Whatever copies the item further down, the runner or
// an executor, copies that stamp with it, so no node that reorders has to do
// anything for its items to keep their pairing.
//
// It runs on the whole output, across ports: a node that sends one item to two
// ports (a Switch sending to every matching output) has made two items of it
// as surely as Split Out has. Items whose origin is unique are left as they
// are, so a one-to-one chain keeps the flat origins it always had, and so do
// lost ones, which have no origin to share.
func anchorFanOuts(node workflow.IRNode, output workflow.NodeOutput, runIndex int) {
	keys := make([][]string, len(output))
	shared := map[string]int{}
	for portIndex, port := range output {
		keys[portIndex] = make([]string, len(port))
		for itemIndex, item := range port {
			key := originKeyOf(item.Paired)
			keys[portIndex][itemIndex] = key
			if key != "" {
				shared[key]++
			}
		}
	}
	for portIndex, port := range output {
		var portName string
		if portIndex < len(node.Definition.Outputs) {
			portName = node.Definition.Outputs[portIndex].Name
		}
		for itemIndex := range port {
			if key := keys[portIndex][itemIndex]; key == "" || shared[key] < 2 {
				continue
			}
			port[itemIndex].Paired = &workflow.PairedItem{
				SourceNodeID: node.ID, SourcePort: portName, RunIndex: runIndex, ItemIndex: itemIndex,
				Parent: boundedLineage(port[itemIndex].Paired, maxLineageDepth-1),
				// The item is a new origin, but it was still made from the
				// item it was made from.
				From: port[itemIndex].Paired.From,
			}
		}
	}
}

// boundedLineage is origin with at most limit levels, itself included.
//
// A longer lineage keeps its nearest levels and its root and drops the levels
// between them. The nearest are the fan-outs a read most likely names; the root
// is what the item carried before fan-outs had origins of their own, so a read
// the kept levels cannot answer is answered exactly as it was before. The
// levels are copied rather than cut in place, because other items share them.
func boundedLineage(origin *workflow.PairedItem, limit int) *workflow.PairedItem {
	var levels []*workflow.PairedItem
	for level := origin; level != nil; level = level.Parent {
		levels = append(levels, level)
	}
	if len(levels) <= limit {
		return origin
	}
	kept := append(levels[:limit-1:limit-1], levels[len(levels)-1])
	var bounded *workflow.PairedItem
	for index := len(kept) - 1; index >= 0; index-- {
		level := *kept[index]
		level.Parent = bounded
		bounded = &level
	}
	return bounded
}

// pointerInto names the item of the delivering node X that an incoming item
// is, or returns nil.
//
// It names one only when the incoming item carries a lost stamp naming X. Only
// the runner writes lost stamps (lineageOf, above), and it writes X's on X's
// own output items with X's run and each item's index on its port, so that
// stamp is X's item exactly, wherever the item has travelled since. The
// pointer takes X's run from it, not the run of the node stamping it: the two
// differ whenever they ran a different number of times, as a branch the stack
// held behind a loop does.
//
// Any other incoming item — one IF, Set, Merge or a loop handed on with the
// stamp it arrived with, naming whichever node lost it upstream — records
// neither X's run nor where it sat in X's output, so it gets nil and is
// stamped lost. Working out its place from its position in this invocation
// paired items with another batch's or another run's, silently; the exact
// answer needs the delivering run and position recorded when the items are
// delivered.
func pointerInto(source workflow.IREdge, incoming workflow.Item) *workflow.PairedItem {
	own := incoming.Paired
	if own == nil || !own.Lost || own.SourceNodeID != source.Source.NodeID {
		return nil
	}
	return &workflow.PairedItem{
		SourceNodeID: source.Source.NodeID, SourcePort: source.Source.Port,
		RunIndex: own.RunIndex, ItemIndex: own.ItemIndex,
	}
}

// lineageSources is the item edges an invocation actually read.
//
// Only the ports that delivered count. A node fed by two branches runs once per
// branch, each time carrying one branch's items, so counting the edges instead
// would mark every item of both runs as lost.
func lineageSources(edges []workflow.IREdge, input workflow.NodeInput) []workflow.IREdge {
	var sources []workflow.IREdge
	for _, edge := range edges {
		if edge.Kind != workflow.ConnectionMain {
			continue
		}
		if items, delivered := input[edge.Target.Port]; !delivered || len(items) == 0 {
			continue
		}
		sources = append(sources, edge)
	}
	return sources
}

// onlyPort is the one item port all of sources lead to, if they share one.
func onlyPort(sources []workflow.IREdge) (port string, single bool) {
	for index, source := range sources {
		if index > 0 && source.Target.Port != port {
			return "", false
		}
		port = source.Target.Port
	}
	return port, len(sources) > 0
}

// withOutputLengths rebuilds OutputLengths for a node recorded before it
// existed, from its named ports' lengths in the order its definition gives
// its outputs. A layout that does not account for every item is left
// unknown, which reads as one output.
func withOutputLengths(item expression.NodeItem, graph preparedGraph) expression.NodeItem {
	if item.OutputLengths != nil || item.PortLengths == nil {
		return item
	}
	node, found := graph.nodes[item.NodeID]
	if !found {
		return item
	}
	lengths, total := make([]int, 0, len(node.Definition.Outputs)), 0
	for _, port := range node.Definition.Outputs {
		lengths = append(lengths, item.PortLengths[port.Name])
		total += item.PortLengths[port.Name]
	}
	if total == len(item.Items) {
		item.OutputLengths = lengths
	}
	return item
}

// nodeItemFor exposes one completed node to expressions.
//
// It publishes the node's whole run — items plus, per item, the canonical name
// of the origin that item descends from — and deliberately does not pick `.item`
// here. Which item is "the" paired one depends on the item being processed,
// which this function has never seen; PairNodeItems makes that choice per
// evaluation.
func nodeItemFor(node workflow.IRNode, output workflow.NodeOutput, runIndex int) expression.NodeItem {
	item := expression.NodeItem{
		// The node's own configuration, which `$('X').params` reads.
		Parameters: cloneMap(node.Parameters),
		NodeID:     node.ID,
		RunIndex:   runIndex,
	}
	for portIndex, port := range output {
		item.OutputLengths = append(item.OutputLengths, len(port))
		// A port is named by the definition, and an origin names the port
		// rather than its position, because that is what an edge carries.
		if portIndex < len(node.Definition.Outputs) {
			if item.PortOffsets == nil {
				item.PortOffsets = make(map[string]int, len(output))
				item.PortLengths = make(map[string]int, len(output))
			}
			name := node.Definition.Outputs[portIndex].Name
			item.PortOffsets[name] = len(item.Items)
			item.PortLengths[name] = len(port)
		}
		for _, entry := range port {
			item.Items = append(item.Items, entry.JSON)
			item.ItemOrigins = append(item.ItemOrigins, originKeyOf(entry.Paired))
		}
	}
	item.Files = outputFiles(output, len(item.Items))
	if len(item.Items) > 0 {
		item.JSON, item.Binary = item.Items[0], item.FilesAt(0).Metadata()
		// A single item is unambiguous on its own, and every caller that
		// evaluates an expression without a per-item context — a webhook
		// response, an agent's tool parameters — still reads `.item` from here.
		// PairNodeItems overrides this the moment a current item is known.
		if len(item.Items) == 1 {
			item.Paired, item.PairedFiles = item.Items[0], item.FilesAt(0)
			return item
		}
		item.LineageReason = fmt.Sprintf("node %q produced %d items; use .all(), .first() or .last() to choose one", node.Name, len(item.Items))
		return item
	}
	item.LineageReason = fmt.Sprintf("node %q produced no items", node.Name)
	return item
}

// outputFiles is what `.binary` reads of every item a node produced, in the
// order NodeItem.Items has them, or nil when none has a file.
func outputFiles(output workflow.NodeOutput, total int) []workflow.ItemFiles {
	var files []workflow.ItemFiles
	start := 0
	for _, port := range output {
		if metadata := workflow.FilesOf(port); metadata != nil {
			if files == nil {
				files = make([]workflow.ItemFiles, total)
			}
			copy(files[start:], metadata)
		}
		start += len(port)
	}
	return files
}

// PairNodeItems resolves `.item` for the item being evaluated.
//
// n8n's `$('X').item` is the item of X that the current item descends from,
// found by following paired-item lineage. Every item the runner produces is
// stamped with the origin it descends from, so the correspondence is mostly an
// equality of two origin names: the current item's, and each of X's items'.
//
// Five answers, in order, because they are increasingly weaker:
//
//  1. The current item's origin names X's own item — X, its run, the port and
//     the position — because X's items had no origin to pass on. That item is
//     the answer, and it is the only way to reach a node that changed the item
//     count, such as a Code node that made three items from one: its items
//     have no origin, so comparing origins could never find one of them.
//  2. A unique item of X descends from the same origin as this one. That is the
//     answer, and it covers a one-to-one chain where each item carries its own
//     origin (A -> Set -> B over three items). After a fan-out each item is an
//     origin of its own that remembers the one it was made from
//     (anchorFanOuts), so the comparison is made at the item's own origin and
//     then at each of those parents in turn: X after the fan-out shares the
//     first, X before it the second. That is what keeps the pairing right
//     through a Sort or a Filter after Split Out, where the position is not.
//  3. A node that produced exactly one item is unambiguous whatever the
//     lineage says: every single-item reference has always resolved to it.
//  4. The origin is shared by several of X's items, and the current item sits
//     at position N of its own run, so X's item at position N is taken as the
//     one it descends from. Fan-outs no longer produce this — their items are
//     origins of their own — so it is left for items recorded before they
//     were, and for lineage no fan-out stamped.
//  5. Otherwise the correspondence is genuinely unknown and saying so beats
//     guessing: a confident wrong item is the failure mode this exists to
//     prevent.
//
// The map is rebuilt rather than mutated because `Request.NodeItems` is the
// runner's live view of the run and must not carry one item's pairing into the
// next item's evaluation.
func PairNodeItems(items map[string]expression.NodeItem, current workflow.Item, itemIndex int) map[string]expression.NodeItem {
	return pairNodeItems(nil, items, current, itemIndex)
}

// pairNodeItems is PairNodeItems with the run's recorded outputs to walk, which
// the runner's own requests have and a stored trace does not.
func pairNodeItems(view *lineageView, items map[string]expression.NodeItem, current workflow.Item, itemIndex int) map[string]expression.NodeItem {
	if len(items) == 0 {
		return items
	}
	key := originKeyOf(current.Paired)
	paired := make(map[string]expression.NodeItem, len(items))
	for name, item := range items {
		paired[name] = pairNodeItem(view, name, item, key, current.Paired, itemIndex)
	}
	return paired
}

func pairNodeItem(view *lineageView, name string, item expression.NodeItem, key string, origin *workflow.PairedItem, itemIndex int) expression.NodeItem {
	item.Paired, item.PairedFiles, item.PairedBefore, item.LineageReason = nil, workflow.ItemFiles{}, false, ""
	index, reason := pairIndex(view, name, item, key, origin, itemIndex)
	if index < 0 {
		item.LineageReason = reason
		return item
	}
	item.Paired, item.PairedFiles, item.PairedBefore = item.Items[index], item.FilesAt(index), reason == pairedBefore
	return item
}

// PairedIndex answers which of a node's items the item being processed
// descends from: an index into item.Items, or -1 and the reason there is no
// single one. It is PairNodeItems for one node, answering with a position, so
// the JavaScript Code node pairs `$('X').item` by exactly the rules an
// expression does.
func PairedIndex(name string, item expression.NodeItem, current workflow.Item, itemIndex int) (int, string) {
	return pairIndex(nil, name, item, originKeyOf(current.Paired), current.Paired, itemIndex)
}

// PairedIndex is the package function of the same name, answered with the
// run's recorded outputs to walk when the request is the runner's own, so a
// Code node pairs through IF, Merge or a loop exactly as an expression does. A reason
// beside an index says that the item is of the loop's round before (pairedBefore).
func (request Request) PairedIndex(name string, item expression.NodeItem, current workflow.Item, itemIndex int) (int, string) {
	return pairIndex(request.lineage, name, item, originKeyOf(current.Paired), current.Paired, itemIndex)
}

func pairIndex(view *lineageView, name string, item expression.NodeItem, key string, origin *workflow.PairedItem, itemIndex int) (int, string) {
	// The exact answer first: the item's recorded hops, walked back to the
	// referenced node. When the walk settles it — an item of that node, or a
	// reason there is none — nothing weaker is consulted, because every rule
	// below can name an item the walk has just shown is not the one.
	if index, reason, decided := view.pair(name, item, origin); decided {
		return index, reason
	}
	if position, named := namedItemPosition(item, origin); named {
		return position, ""
	}
	if len(item.Items) == 0 {
		return -1, fmt.Sprintf("node %q produced no items", name)
	}
	if len(item.Items) == 1 && (item.RunIndex == 0 || view == nil) {
		return 0, ""
	}
	if key == "" {
		// The item being processed records no origin of its own: an executor
		// built it from scratch, or its correspondence was already lost.
		if origin != nil && origin.Lost {
			return -1, "the item being processed lost its lineage upstream, so there is no single item to pair with"
		}
		return -1, "the item being processed did not record where it came from"
	}

	// The current item's own origin first, then each fan-out's parent in
	// turn, nearest first: X after the last fan-out shares the item's own
	// origin, X before it shares the parent, and so on up. A level X knows
	// nothing of says only that X lies further up; a level several of X's
	// items share is a fan-out no parent can tell apart, and the fallbacks
	// below decide it as they always have.
	match, matches, unknown := findOrigin(item, key)
	for level := origin; matches == 0 && level.Parent != nil; {
		level = level.Parent
		if position, named := namedItemPosition(item, level); named {
			return position, ""
		}
		if parentKey := originKeyOf(level); parentKey != "" {
			match, matches, unknown = findOrigin(item, parentKey)
		}
	}
	switch {
	case matches == 1:
		return match, ""
	case matches > 1 && itemIndex >= 0 && itemIndex < len(item.Items):
		// A fan-out gave several of X's items the same origin. Position is the
		// answer n8n uses for a same-order chain; outside the run it is not an
		// answer at all.
		return itemIndex, ""
	case matches > 1:
		return -1, fmt.Sprintf("node %q produced several items paired with this one; use .all(), .first() or .last() to choose one", name)
	case unknown == 0:
		// Every item of X has an origin and none has this one's. The position is
		// no evidence either: a step between them may have dropped or sorted some.
		return -1, fmt.Sprintf("no item of node %q descends from the item being processed; use .all(), .first() or .last()", name)
	default:
		return -1, fmt.Sprintf("node %q changed the item correspondence, so there is no single item to pair with", name)
	}
}

// findOrigin looks for key among X's items: the first that carries it, how
// many do, and how many carry no origin at all.
func findOrigin(item expression.NodeItem, key string) (match, matches, unknown int) {
	match = -1
	for index, candidate := range item.ItemOrigins {
		if candidate == "" {
			unknown++
			continue
		}
		if candidate != key {
			continue
		}
		matches++
		if match < 0 {
			match = index
		}
	}
	return match, matches, unknown
}

// namedItemPosition finds the item of X that an origin names directly: the
// pointer the runner stamps on an item made from one of X's items when that
// item had no origin of its own to pass on.
//
// It is read only where it can be a pointer. The origin has to name X's run as
// well as X, because an item of an earlier run is not in Items; and X's item at
// that position has to have no origin of its own, because that is the only item
// a pointer is ever written for. An origin that names X for any other reason —
// Split Out stamping its own name with the position of the item it split, which
// is a position in its input rather than its output — is left to the origin
// comparison.
func namedItemPosition(item expression.NodeItem, origin *workflow.PairedItem) (int, bool) {
	if origin == nil || origin.Lost || item.NodeID == "" {
		return 0, false
	}
	if origin.SourceNodeID != item.NodeID || origin.RunIndex != item.RunIndex {
		return 0, false
	}
	// Bounded by its own port: the ports sit end to end in Items, and an index
	// past the end of one would read the next one's items.
	offset, named := item.PortOffsets[origin.SourcePort]
	length, counted := item.PortLengths[origin.SourcePort]
	if !named || !counted || origin.ItemIndex < 0 || origin.ItemIndex >= length {
		return 0, false
	}
	position := offset + origin.ItemIndex
	if position >= len(item.Items) || position >= len(item.ItemOrigins) || item.ItemOrigins[position] != "" {
		return 0, false
	}
	return position, true
}

// originKeyOf names the origin an item descends from, in the exact form the
// expression package compares. An item with no usable origin — one an executor
// built from scratch, or one whose correspondence was lost — has no name, and
// never matches another item.
func originKeyOf(origin *workflow.PairedItem) string {
	if origin == nil || origin.Lost {
		return ""
	}
	key := expression.OriginKey(origin.SourceNodeID, origin.SourcePort, origin.RunIndex, origin.ItemIndex)
	if origin.Parent != nil {
		// A fan-out's item names its own position in that node's output. Split
		// Out's stamp for an item whose input carried no origin names the same
		// node with the position of the item it split, in its input, and the
		// two can hold the same numbers; they must never compare equal.
		key += "\x00fan-out"
	}
	return key
}

// workflowContextFor exposes the compiled workflow to `$workflow`.
//
// The caller may have supplied identity the engine cannot know — whether the
// workflow is active, for one — so anything already set is left alone and only
// the fields the compiled graph carries are filled in.
func workflowContextFor(ir workflow.IR, provided expression.WorkflowContext) expression.WorkflowContext {
	if provided.ID == "" {
		provided.ID = ir.WorkflowID
	}
	if provided.Name == "" {
		provided.Name = ir.Name
	}
	if provided.Timezone == "" {
		if timezone, ok := ir.Settings["timezone"].(string); ok {
			provided.Timezone = timezone
		}
	}
	provided.NullsAsText = workflow.KeepsOldResults(ir.Settings)
	// Always the compiled graph's: it is what `$('Name')` is checked against
	// when the node it names has no output, and a caller's list could only be
	// staler.
	provided.NodeNames = make([]string, 0, len(ir.Nodes))
	for _, node := range ir.Nodes {
		provided.NodeNames = append(provided.NodeNames, node.Name)
	}
	return provided
}

// parameterLabeller is Request.ParameterLabel for one node: its definition's
// labels, read against its own parameters. Nil when the definition has none.
//
// It names only a template this node's parameters hold at that path. A
// request is copied into the tools an agent calls, and a tool's parameters
// labelled by the agent's definition would name a field of the wrong node; a
// tree it does not recognise keeps its stored path instead.
func parameterLabeller(node workflow.IRNode) func(path []any, template string) string {
	label := node.Definition.ParameterLabel
	if label == nil {
		return nil
	}
	return func(path []any, template string) string {
		if !holdsTemplate(node.Parameters, path, template) {
			return ""
		}
		return label(node.Parameters, node.TypeVersion, path)
	}
}

// holdsTemplate reports whether the parameters hold an expression with this
// text at this path.
func holdsTemplate(parameters map[string]any, path []any, template string) bool {
	var value any = parameters
	for _, step := range path {
		switch key := step.(type) {
		case string:
			object, ok := value.(map[string]any)
			if !ok {
				return false
			}
			value = object[key]
		case int:
			list, ok := value.([]any)
			if !ok || key < 0 || key >= len(list) {
				return false
			}
			value = list[key]
		default:
			return false
		}
	}
	if !expression.IsExpression(value) {
		return false
	}
	text, _ := value.(map[string]any)["value"].(string)
	return text == template
}

// reused is the earlier output a partial run feeds for a node instead of
// executing it.
func (request *Request) reused(nodeID string) (workflow.NodeOutput, bool) {
	if request.Partial == nil {
		return nil, false
	}
	return request.Partial.reused(nodeID)
}

// reused is the earlier output the plan feeds for a node. The destination a
// run was asked to execute never has one: "Execute step" runs that step,
// whatever it produced before.
func (partial Partial) reused(nodeID string) (workflow.NodeOutput, bool) {
	if nodeID == partial.DestinationNodeID && !partial.Exclusive {
		return nil, false
	}
	output, found := partial.Reused[nodeID]
	return output, found
}

// narrowToDestination keeps the part of the trigger's graph a partial run
// executes, and names the nodes that start it by replaying a known output.
//
// The walk goes back from the destination over every kind of connection, so
// an agent keeps its model and its tools. It stops at a node whose output is
// known without running it, pinned or reused, because nothing above such a
// node can change what it emits. A disabled node is walked through: it passes
// its input on, so what feeds it still has to run.
func narrowToDestination(ir workflow.IR, active map[string]struct{}, partial Partial) (needed, replayed map[string]struct{}, err error) {
	destination := partial.DestinationNodeID
	if _, live := active[destination]; !live {
		return nil, nil, fmt.Errorf("execution names destination node %q, which is not in the graph this run starts", destination)
	}
	nodes := make(map[string]workflow.IRNode, len(active))
	for _, node := range ir.Nodes {
		if _, live := active[node.ID]; live {
			nodes[node.ID] = node
		}
	}
	sources := make(map[string][]workflow.IREdge, len(active))
	for _, edge := range ir.Edges {
		if _, live := active[edge.Source.NodeID]; !live {
			continue
		}
		if _, live := active[edge.Target.NodeID]; live {
			sources[edge.Target.NodeID] = append(sources[edge.Target.NodeID], edge)
		}
	}
	needed = make(map[string]struct{}, len(active))
	replayed = make(map[string]struct{})
	transactions := workflow.TransactionSteps(ir)
	pending := []string{destination}
	if partial.Exclusive {
		// Only what delivers items to the destination: its model and its tools
		// are part of running it, and it is not being run.
		pending = pending[:0]
		for _, edge := range sources[destination] {
			if edge.Kind == workflow.ConnectionMain {
				pending = append(pending, edge.Source.NodeID)
			}
		}
		if len(pending) == 0 {
			return nil, nil, fmt.Errorf("destination node %q has no previous nodes to execute", destination)
		}
	}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if _, seen := needed[current]; seen {
			continue
		}
		needed[current] = struct{}{}
		node := nodes[current]
		_, reused := partial.reused(current)
		// A pinned step of a transaction does not start the run: the steps
		// after it would run without the transaction.
		if !node.Disabled && (node.Pinned != nil || reused) && !stepOfAny(transactions, current) {
			replayed[current] = struct{}{}
			continue
		}
		for _, edge := range sources[current] {
			// A run that stops at a step does not go on to the end of the
			// transaction, which would save it.
			if steps := transactions[current]; steps[destination] && steps[edge.Source.NodeID] {
				continue
			}
			pending = append(pending, edge.Source.NodeID)
		}
		// One that goes past the transaction runs all of it, a step that does
		// not lead back included: it is saved as a whole or not at all.
		if steps := transactions[current]; !steps[destination] {
			for step := range steps {
				if _, live := active[step]; live {
					pending = append(pending, step)
				}
			}
		}
	}
	return needed, replayed, nil
}

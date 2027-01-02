package engine

import (
	"encoding/json"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// checkpointVersion is the newest checkpoint encoding this binary reads and
// writes. Bumped when the shape below changes; a resumed run carrying a
// version it does not know fails loudly rather than continuing on state it
// cannot read.
//
// Version 2 is a checkpoint carrying Partial. A binary that predates it would
// read the field as absent and resume a per-item run with the resumed item
// alone, silently dropping every other item; the bump makes it refuse the
// resume instead. A checkpoint without Partial is still written as version 1,
// the same bytes older binaries write and read.
//
// Version 3 is a checkpoint carrying Reenter. A binary that predates it would
// complete the node with the answer itself, so an agent asked "may I refund
// this?" would hand the approval on as its output; the bump makes it refuse.
//
// Version 4 is a large checkpoint, whatever it carries, written with each piece
// of its data once (marshalShared).
const (
	checkpointVersion               = checkpointVersionShared
	checkpointVersionReenter        = 3
	checkpointVersionPartial        = 2
	checkpointVersionWithoutPartial = 1
)

// Checkpoint is the exact run state a suspended execution continues from. It
// carries the completed outputs — including values whose keys look sensitive
// — so it is stored verbatim in the waits table, never through the redacting
// payload() path, and never served on any read surface.
type Checkpoint struct {
	Version int `json:"version"`
	// SuspendNode is the node that asked to suspend. The resumed run
	// completes it first, then continues the same pass: no completed node
	// runs twice.
	SuspendNode string `json:"suspendNode"`
	// SuspendAttempt is the attempt the suspension interrupted, so the
	// resumed run's trace row keeps the attempt sequence without colliding
	// with failures recorded before the suspend.
	SuspendAttempt int `json:"suspendAttempt"`
	// SuspendRun is the run the suspension interrupted: how many runs of
	// SuspendNode had completed when it suspended. A node inside a loop, or
	// one resolved item by item, has completed runs from the batches and items
	// before this one, so a completed run of the node is not a reason to
	// refuse the resume; only a completed run at this index is. Checkpoints
	// written before the field existed read 0, which is exact for the first
	// suspension of a node and refuses every later one, as they always did.
	SuspendRun    int    `json:"suspendRun"`
	Mode          string `json:"mode"`
	TriggerNodeID string `json:"triggerNodeId"`
	// Input is what the suspending node was about to run against. Stored so
	// the resumed run records the same input and timer resumes can pass it
	// through unchanged.
	Input     workflow.NodeInput               `json:"input"`
	Completed map[string]workflow.NodeOutput   `json:"completed"`
	Runs      map[string][]workflow.NodeOutput `json:"runs"`
	// Executions counts each node's executed runs, for `$runIndex`. Nil in a
	// checkpoint written before it existed.
	Executions map[string]int `json:"executions,omitempty"`
	// Passes counts how often each poll's Wait has been reached, so a poll
	// that suspends on every pass is still capped (see countPass). Nil in a
	// checkpoint written before it existed, which starts the count afresh.
	Passes map[string]int `json:"passes,omitempty"`
	// LastRun and Batches say which runs belong to the batch a Loop Over Items
	// is on (runState), where branches meet in one. Nil in every other
	// checkpoint, and in one written before they existed.
	LastRun map[string]int            `json:"lastRun,omitempty"`
	Batches map[string]map[string]int `json:"batches,omitempty"`
	// Floors is runState's.
	Floors map[string]int `json:"floors,omitempty"`
	// Ways is how each run was reached, where a node that branches meet in may be
	// behind one that runs for each of them. Nil in every other checkpoint, and in
	// one written before it existed, where such a node gets the last run alone.
	Ways *CheckpointWays `json:"ways,omitempty"`
	// Returned is runState's.
	Returned map[string]loopReturn `json:"returned,omitempty"`

	NodeOutputs map[string]map[string]any      `json:"nodeOutputs"`
	NodeItems   map[string]expression.NodeItem `json:"nodeItems"`
	// NodeState is the per-execution memory a node keeps between its own
	// invocations, keyed by node ID. A loop's cursor belongs here rather than
	// on the items it dispatches: a body node that replaces an item's fields
	// (an HTTP call, an aggregate) would otherwise destroy the loop's own
	// state and restart it.
	NodeState map[string]map[string]any `json:"nodeState"`
	// Output holds the terminal outputs reached before suspension, so the
	// resumed run's final output merges them instead of dropping branches
	// that finished early.
	Output map[string]workflow.NodeOutput `json:"output"`
	// Pending is the work the suspended run had not reached: the branches it
	// was holding behind the one that suspended. Without it a resumed run
	// would lose every waiting branch and look as though the branch that
	// continues were the whole graph.
	Pending []PendingNode `json:"pending"`
	// ChatMessage is the message a Respond to Chat node sent before it
	// suspended to wait for the reply (SuspendError.ChatMessage).
	ChatMessage string `json:"chatMessage,omitempty"`
	// ContinueAtLimit says a chat wait's deadline continues the run rather
	// than failing it (SuspendError.ContinueAtLimit). Read by whoever settles
	// the deadline, never by the resumed run, so it needs no version bump.
	ContinueAtLimit bool `json:"continueAtLimit,omitempty"`
	// ResumeMethod is the method a call to the resume URL has to have
	// (SuspendError.ResumeMethod). The resumed run never reads it either.
	ResumeMethod string `json:"resumeMethod,omitempty"`
	// Partial is the run a node resolved one item at a time was in the middle
	// of when one of its items suspended: the whole invocation's input, the
	// position that waited, and what the items before it produced. The resume
	// puts the resumed item in its place, resolves the items after it, and
	// completes the node once — one run, however many of its items waited.
	//
	// Absent for a node that runs its items as one invocation, for a per-item
	// node given a single item, and in every checkpoint written before the
	// field existed. Those older checkpoints scheduled the items after the
	// wait as a pending invocation of their own and kept nothing of the items
	// before it; they still resume that way.
	Partial *PartialOutput `json:"partial,omitempty"`
	// Page is the hosted form page the suspension serves (SuspendError.Page),
	// kept here because the checkpoint is the wait's one durable body. Not a
	// resume input — the resumed run never reads it — so it needs no version
	// bump: a binary that predates it ignores the field and resumes the same.
	Page json.RawMessage `json:"page,omitempty"`
	// Reenter is the state the node asked to be given back when it runs again
	// (SuspendError.Reenter). With it the resume executes the node on Input
	// rather than completing it.
	Reenter json.RawMessage `json:"reenter,omitempty"`
	// Captured is what the interrupted execution had put on its trace row so
	// far, which the row of the finished one shows too. Set beside Reenter
	// when there is no Partial, which holds the same.
	Captured *CapturedRun `json:"captured,omitempty"`
	// StaticData is what the run changed in its workflow's static data and does
	// not leave there: a manual or test run's own copy.
	StaticData json.RawMessage `json:"staticData,omitempty"`
	// Claims are the attempts at the run that let something through a Remove
	// Duplicates node and are part of what goes on here (runClaims). One that is not
	// among them was broken off after the last wait, and its items come again.
	Claims []string `json:"claims,omitempty"`
	// taken is what the run asked for to read this one. What it holds of it is
	// counted instead once it goes on.
	taken int64
}

// CapturedRun is what a node run collects for its trace row while it runs.
type CapturedRun struct {
	Response json.RawMessage `json:"response,omitempty"`
	Console  json.RawMessage `json:"console,omitempty"`
	AILog    json.RawMessage `json:"aiLog,omitempty"`
}

// PartialOutput is a per-item run caught at the item that suspended.
type PartialOutput struct {
	// Input is the invocation the run was resolving; its main port holds
	// every item, before and after Position, the one that waited.
	Input    workflow.NodeInput `json:"input"`
	Position int                `json:"position"`
	// Output is every port's items from the items before Position, lineage
	// already stamped, in the node's declared arity (the error port included
	// when it has one).
	Output workflow.NodeOutput `json:"output"`
	// Failed counts the tolerated failures among them, and Error is the first
	// one's message: the row written when the node completes is the whole
	// run's, and has to say it partly failed just as the row of a run that
	// never waited does.
	Failed int    `json:"failed,omitempty"`
	Error  string `json:"error,omitempty"`
	// Retried counts the failed tries at them that have rows, which the rows of
	// the items after Position count on from.
	Retried int `json:"retried,omitempty"`
	// Response and Console are what the row would have captured from those
	// items: the first answer the node produced, and what it printed.
	Response json.RawMessage `json:"response,omitempty"`
	Console  json.RawMessage `json:"console,omitempty"`
	// AILog is the calls those items made, kept for the same row.
	AILog json.RawMessage `json:"aiLog,omitempty"`
}

// PendingNode is one scheduled invocation carried across a suspension: the node
// to run, and the items the branch had delivered to it.
type PendingNode struct {
	NodeID string             `json:"nodeId"`
	Input  workflow.NodeInput `json:"input"`
	// Back marks what a batch handed back to its loop.
	Back bool `json:"back,omitempty"`
	// From is the way to it, as CheckpointWays counts them.
	From int `json:"from,omitempty"`
}

func marshalCheckpoint(checkpoint Checkpoint) ([]byte, error) {
	checkpoint.Version = checkpointVersionWithoutPartial
	if checkpoint.Partial != nil {
		checkpoint.Version = checkpointVersionPartial
	}
	if len(checkpoint.Reenter) > 0 {
		checkpoint.Version = checkpointVersionReenter
	}
	write := func(checkpoint Checkpoint) ([]byte, error) { return json.Marshal(checkpoint) }
	if checkpoint.large() {
		write = marshalShared
	}
	raw, err := write(checkpoint)
	if err != nil {
		return nil, fmt.Errorf("encode wait checkpoint: %w", err)
	}
	return raw, nil
}

func unmarshalCheckpoint(raw []byte) (Checkpoint, error) {
	var checkpoint Checkpoint
	shared, rest, err := readShared(raw)
	if err == nil {
		err = decodeItems(rest, &checkpoint)
	}
	if err != nil {
		return Checkpoint{}, fmt.Errorf("decode wait checkpoint: %w", err)
	}
	if err := checkCheckpoint(checkpoint.Version, checkpoint.SuspendNode, checkpoint.Partial != nil, len(checkpoint.Reenter) > 0); err != nil {
		return Checkpoint{}, err
	}
	if err := checkpoint.withShared(shared); err != nil {
		return Checkpoint{}, fmt.Errorf("decode wait checkpoint: %w", err)
	}
	if checkpoint.Completed == nil {
		checkpoint.Completed = map[string]workflow.NodeOutput{}
	}
	if checkpoint.Runs == nil {
		checkpoint.Runs = map[string][]workflow.NodeOutput{}
	}
	if checkpoint.NodeOutputs == nil {
		checkpoint.NodeOutputs = map[string]map[string]any{}
	}
	if checkpoint.NodeItems == nil {
		checkpoint.NodeItems = map[string]expression.NodeItem{}
	}
	if checkpoint.NodeState == nil {
		checkpoint.NodeState = map[string]map[string]any{}
	}
	if checkpoint.Pending == nil {
		checkpoint.Pending = []PendingNode{}
	}
	if checkpoint.Output == nil {
		checkpoint.Output = map[string]workflow.NodeOutput{}
	}
	return checkpoint, nil
}

// checkCheckpoint refuses a checkpoint this binary cannot continue from.
func checkCheckpoint(version int, suspendNode string, partial, reenter bool) error {
	if version < checkpointVersionWithoutPartial || version > checkpointVersion {
		return fmt.Errorf("wait checkpoint version %d is not supported", version)
	}
	// A partial run is only ever written as version 2, with its input and its
	// waiting position. A version-1 checkpoint carrying one has a shape this
	// binary cannot resume from — resuming it would run the node over an empty
	// input and let the pending remainder complete it a second time — so it is
	// refused rather than read as far as it goes.
	if version == checkpointVersionWithoutPartial && partial {
		return fmt.Errorf("wait checkpoint version %d carries a partial run, which only version %d may", version, checkpointVersionPartial)
	}
	if version < checkpointVersionReenter && reenter {
		return fmt.Errorf("wait checkpoint version %d carries a node to run again, which only version %d may", version, checkpointVersionReenter)
	}
	if suspendNode == "" {
		return fmt.Errorf("wait checkpoint names no suspending node")
	}
	return nil
}

// checkpointHead is what a checkpoint says about its wait, without the data of
// the run, which is nearly all of it. It is refused where the whole one is.
type checkpointHead struct {
	Version     int                `json:"version"`
	SuspendNode string             `json:"suspendNode"`
	Partial     present            `json:"partial"`
	Reenter     present            `json:"reenter"`
	Input       workflow.NodeInput `json:"input"`
	// InputLeftOut is set in what shortCheckpoint makes of one with a large
	// input.
	InputLeftOut bool            `json:"inputLeftOut"`
	ChatMessage  string          `json:"chatMessage"`
	ResumeMethod string          `json:"resumeMethod"`
	Page         json.RawMessage `json:"page"`
}

// present is whether a field is there and not null, whatever it holds.
type present bool

func (is *present) UnmarshalJSON(text []byte) error {
	*is = string(text) != "null"
	return nil
}

func readCheckpointHead(raw []byte) (checkpointHead, error) {
	var head checkpointHead
	shared, rest, err := readShared(raw)
	if err == nil {
		err = decodeItems(rest, &head)
	}
	if err != nil {
		return checkpointHead{}, fmt.Errorf("decode wait checkpoint: %w", err)
	}
	if err := checkCheckpoint(head.Version, head.SuspendNode, bool(head.Partial), bool(head.Reenter)); err != nil {
		return head, err
	}
	input := Checkpoint{Version: head.Version, Input: head.Input}
	if err := input.withShared(shared); err != nil {
		return checkpointHead{}, fmt.Errorf("decode wait checkpoint: %w", err)
	}
	return head, nil
}

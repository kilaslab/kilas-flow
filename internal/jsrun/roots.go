package jsrun

import (
	"context"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Roots are what a body's globals read beyond its own input items: the
// workflow, the execution, and the nodes that ran before it. The node that
// runs the code builds them from the same request an expression reads, so a
// Code node and an expression see the same data.
//
// Nodes are reached through functions rather than copied in, because a body
// that never names another node should not pay to serialise every node that
// ran before it.
//
// The data fields cross into a worker process with a Job; the functions stay
// with the server, which answers them through a Host.
type Roots struct {
	Workflow  WorkflowInfo  `json:"workflow"`
	Execution ExecutionInfo `json:"execution"`
	// Env is the allowlisted environment, backing $env.
	Env map[string]string `json:"env,omitempty"`
	// Vars is the tenant's variables, backing $vars: the same map an
	// expression in the same run reads.
	Vars map[string]any `json:"vars,omitempty"`
	// RunIndex is the Nth time this node runs in the execution, backing
	// $runIndex.
	RunIndex int `json:"runIndex"`
	// FirstItem is the $itemIndex of the first input item: not zero in the tool of
	// an agent, which is handed the one item the agent is answering.
	FirstItem int `json:"firstItem,omitempty"`
	// NodeVersion is the node's type version, backing $nodeVersion.
	NodeVersion float64 `json:"nodeVersion"`
	// Timezone is the workflow's time zone, which DateTime, $now and $today
	// default to, as in n8n. Empty means UTC.
	Timezone string `json:"timezone,omitempty"`
	// Node returns a node that ran earlier in this execution, by name,
	// backing $('Name') and $node['Name']. Nil means no node has run.
	Node func(name string) (NodeView, bool) `json:"-"`
	// Pair answers which item of the named node the input item at index
	// descends from: an index into that node's Items, or -1 and the reason
	// there is none. A reason beside an index says that the item is of a loop's round
	// before, which $node['Name'] does not read. It backs $('Name').item and .itemMatching(index), which may
	// name an item that the code was not handed: one before the first is below 0.
	Pair func(name string, index int) (int, string) `json:"-"`
	// Previous is the node that handed over the input item at index, backing
	// $prevNode. Nil means none did.
	Previous func(index int) *PreviousNode `json:"-"`
	// Helpers answer this.helpers and $getWorkflowStaticData. Nil leaves the
	// helpers unavailable and the static data empty and unsaved.
	Helpers Helpers `json:"-"`
}

// WorkflowInfo backs $workflow.
type WorkflowInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// ExecutionInfo backs $execution.
type ExecutionInfo struct {
	ID   string `json:"id"`
	Mode string `json:"mode"`
	// Test backs $execution.test: true for a run its caller marked as a
	// trial, which code reads to keep from acting for real.
	Test        bool   `json:"test"`
	ResumeURL   string `json:"resumeUrl"`
	ApprovalURL string `json:"approvalUrl"`
	// ResumeFormURL backs $execution.resumeFormUrl, the hosted form a Wait or
	// Form node is waiting on.
	ResumeFormURL string `json:"resumeFormUrl"`
}

// NodeView is one node that ran, as a body sees it.
type NodeView struct {
	// Items are the JSON of every item the node produced. The code gets them when it
	// asks for them (see Host.Items).
	Items []map[string]any `json:"-"`
	// Files are the files of each of Items, or nil when none has one. The code
	// gets what it gets of its input's files, and may pass them on like those.
	Files []map[string]workflow.BinaryRef `json:"-"`
	// Params are the node's own parameters, backing .params.
	Params map[string]any `json:"params"`
	// Outputs are how many of Items each output produced, in output order,
	// so a read of one output (.all(branch), $items(name, output)) takes
	// only its items. Empty reads as one output holding every item.
	Outputs []int `json:"outputs,omitempty"`
	// Branch is the output the running node is connected to, which .all(),
	// .first() and .last() read when not told another, as n8n's do.
	Branch int `json:"branch,omitempty"`
	// RunIndex is which run of the node Items are: its latest, the only one
	// kept. A read may name that run, and no earlier one.
	RunIndex int `json:"runIndex"`
	// Context is how far a Loop Over Items is, backing .context. It is empty for any
	// other node.
	Context map[string]any `json:"context,omitempty"`
}

// PreviousNode backs $prevNode: a node, and which of its outputs and runs.
type PreviousNode struct {
	Name        string `json:"name"`
	OutputIndex int    `json:"outputIndex"`
	RunIndex    int    `json:"runIndex"`
}

// Host answers what a job's code asks of the server while it runs. In a
// worker process its answers come over the pipe from the server.
type Host struct {
	// Node returns a node's NodeView as JSON, without the items but with their
	// count, or false when it has not run.
	Node func(name string) (string, bool)
	// Items returns the node's item at index, or with AllItems all of them, as JSON
	// with the IDs of the files in it, and false when there is none.
	Items func(name string, index int) (items string, fileIDs []string, found bool)
	// Weigh is about how much memory those take, here and in the code's hands.
	// Only the server's host has it.
	Weigh func(name string, index int) int64
	// Waited is how long the server waited for memory before it gave the last answer
	// of Items. The code's time does not run then. Nil where the server never waits.
	Waited func() time.Duration
	// Pair is Roots.Pair.
	Pair func(name string, index int) (int, string)
	// Previous is Roots.Previous, as a JSON object that is empty where no node
	// handed the item over.
	Previous func(index int) string
	// StaticData returns the workflow's static data of one kind, "global" or
	// "node", as a JSON object.
	StaticData func(kind string) (string, error)
	// Call answers one helper's request. It blocks until the answer is
	// ready, so the runtime calls it on a goroutine of its own and the code
	// runs on meanwhile; several calls may be in flight at once. Nil answers
	// every helper as unavailable.
	Call func(ctx context.Context, request HostRequest) HostAnswer
}

// AllItems asks Host.Items for every item of a node.
const AllItems = -1

// host is what the roots call back into the server for while the code runs.
type host struct {
	// node and items are Host.Node and Host.Items.
	node  func(name string) (string, bool)
	items func(name string, index int) (items string, fileIDs []string, found bool)
	// pair is Roots.Pair.
	pair func(name string, index int) (int, string)
	// previous is Host.Previous.
	previous func(index int) string
	// staticData is Host.StaticData, and call is Host.Call.
	staticData func(kind string) (string, error)
	call       func(ctx context.Context, request HostRequest) HostAnswer
	// console keeps one printed line and reports whether there is room for
	// more.
	console func(level, text string) bool
}

// snapshot is the part of the roots that crosses into the VM whole.
type snapshot struct {
	Workflow    WorkflowInfo      `json:"workflow"`
	Execution   ExecutionInfo     `json:"execution"`
	Env         map[string]string `json:"env"`
	Vars        map[string]any    `json:"vars"`
	RunIndex    int               `json:"runIndex"`
	FirstItem   int               `json:"firstItem"`
	NodeVersion float64           `json:"nodeVersion"`
	Advice      string            `json:"advice"`
	Caps        callCaps          `json:"caps"`
	// Timezone is the workflow's zone, which Luxon and $now use.
	Timezone string `json:"timezone"`
	// Modules is moduleOrder; Requirable maps require() names to modules;
	// Libraries lists the libraries require() may load, and Preload the ones
	// to load before the code runs.
	Modules    []string          `json:"modules"`
	Requirable map[string]string `json:"requirable"`
	Libraries  []string          `json:"libraries"`
	Preload    []string          `json:"preload"`
}

// callCaps carries the per-call bounds into the VM.
type callCaps struct {
	Elements   int `json:"elements"`
	Characters int `json:"characters"`
	Bytes      int `json:"bytes"`
	Query      int `json:"query"`
}

func (roots Roots) snapshot(preload []string) snapshot {
	env := roots.Env
	if env == nil {
		env = map[string]string{}
	}
	vars := roots.Vars
	if vars == nil {
		vars = map[string]any{}
	}
	version := roots.NodeVersion
	if version == 0 {
		version = 1
	}
	return snapshot{
		Workflow: roots.Workflow, Execution: roots.Execution, Env: env,
		// $vars reads the tenant's variables, the same map an expression
		// sees; empty when the tenant has defined none.
		Vars:     vars,
		RunIndex: roots.RunIndex, FirstItem: roots.FirstItem, NodeVersion: version, Advice: UnsupportedAdvice,
		Caps:     callCaps{Elements: MaxElementsPerCall, Characters: MaxCharactersPerCall, Bytes: MaxBytesPerCall, Query: MaxQueryBytes},
		Timezone: roots.Timezone, Modules: moduleOrder, Requirable: requirable,
		Libraries: libraryNames(), Preload: preload,
	}
}

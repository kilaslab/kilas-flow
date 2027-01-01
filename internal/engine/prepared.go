package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Prepared is a compiled workflow with everything worked out that is the same
// for each run from one of its triggers: which nodes are live, what feeds what
// and in which order, which loops there are, and how each node treats a failure.
//
// Runs share it, at the same time too, so nothing in it changes once it is made.
type Prepared struct {
	graph    preparedGraph
	workflow expression.WorkflowContext
}

// Prepare makes ir ready for any number of runs from a trigger, or from every one
// for an empty ID.
func Prepare(ir workflow.IR, triggerNodeID string) (*Prepared, error) {
	prepared, err := prepare(ir, triggerNodeID, nil)
	if err != nil {
		return nil, err
	}
	prepared.forMany()
	return prepared, nil
}

// prepare makes ir ready for one run.
func prepare(ir workflow.IR, triggerNodeID string, partial *Partial) (*Prepared, error) {
	graph, err := prepareGraph(ir, triggerNodeID, partial)
	if err != nil {
		return nil, err
	}
	return &Prepared{graph: graph, workflow: workflowContextFor(ir, expression.WorkflowContext{})}, nil
}

// forMany works out what a single run does only when it gets there, and not at
// all for a node it does not run.
func (prepared *Prepared) forMany() {
	graph := &prepared.graph
	graph.acting = make(map[string]bool, len(graph.nodes))
	for nodeID, node := range graph.nodes {
		if !harmless(node) {
			graph.acting[nodeID] = true
		}
	}
	if len(graph.nodes) <= mostBranchesKept {
		graph.branches = make(map[string]map[string]int, len(graph.nodes))
		for nodeID := range graph.nodes {
			graph.branches[nodeID] = connectedOutputs(*graph, nodeID)
		}
	}
}

// mostBranchesKept is up to how many nodes preparedGraph.branches is kept: it names
// every node before each node.
const mostBranchesKept = 100

// nodePlan is what a node's settings say about running it.
type nodePlan struct {
	policy      retry
	executeOnce bool
	// perItem is perItemTolerance.
	perItem bool
	// label is the node's parameterLabeller.
	label func(path []any, template string) string
}

func planOf(node workflow.IRNode) *nodePlan {
	plan := &nodePlan{policy: retryPolicy(node.Settings), executeOnce: settingBool(node.Settings, "executeOnce"), label: parameterLabeller(node)}
	plan.perItem = perItemTolerance(node, plan.policy)
	return plan
}

// RunPrepared is Run for a workflow that is prepared already, from the trigger it
// was prepared for.
func (runner *Runner) RunPrepared(ctx context.Context, prepared *Prepared, request Request) (Result, error) {
	if runner == nil || runner.executors == nil {
		return Result{}, errNoExecutors
	}
	if request.Partial != nil {
		return Result{}, fmt.Errorf("a partial run has a graph of its own")
	}
	return runner.run(ctx, prepared, request)
}

var errNoExecutors = errors.New("engine executor registry is required")

// preparedVersions holds a compiled version prepared for each trigger that a run
// started from.
type preparedVersions struct {
	mu        sync.Mutex
	byTrigger map[string]*Prepared
}

// prepared is the version ready to run from a trigger. What cannot be prepared is
// tried again for the next run, which fails with the same error.
func (version fastVersion) prepared(triggerNodeID string) (*Prepared, error) {
	version.plans.mu.Lock()
	defer version.plans.mu.Unlock()
	if found := version.plans.byTrigger[triggerNodeID]; found != nil {
		return found, nil
	}
	made, err := Prepare(version.ir, triggerNodeID)
	if err != nil {
		return nil, err
	}
	if version.plans.byTrigger == nil {
		version.plans.byTrigger = map[string]*Prepared{}
	}
	version.plans.byTrigger[triggerNodeID] = made
	return made, nil
}

// preparedBytes is about what a workflow takes prepared for each of its triggers.
// The texts and the parameters are the compiled workflow's.
func preparedBytes(ir workflow.IR) int64 {
	starts := int64(0)
	for _, node := range ir.Nodes {
		if len(node.Definition.Inputs) == 0 && !annotation(node) {
			starts++
		}
	}
	nodes, edges := int64(len(ir.Nodes)), int64(len(ir.Edges))
	size := nodes*(2*int64(unsafe.Sizeof(workflow.IRNode{}))+preparedNode) + edges*(5*int64(unsafe.Sizeof(workflow.IREdge{})))
	if nodes <= mostBranchesKept {
		// Each node names those before it.
		size += nodes * nodes * preparedBranch / 2
	}
	return max(starts, 1) * size
}

const (
	preparedNode   = 1 << 10
	preparedBranch = 60
)

// forRun is `$workflow` of a run: what the caller alone knows, and the rest from
// the compiled workflow.
func (prepared *Prepared) forRun(provided expression.WorkflowContext) expression.WorkflowContext {
	made := prepared.workflow
	if provided.ID == "" {
		provided.ID = made.ID
	}
	if provided.Name == "" {
		provided.Name = made.Name
	}
	if provided.Timezone == "" {
		provided.Timezone = made.Timezone
	}
	// Always the compiled graph's: it is what `$('Name')` is checked against when
	// the node it names has no output, and a caller's list could only be staler.
	provided.NodeNames = made.NodeNames
	provided.NullsAsText = made.NullsAsText
	return provided
}

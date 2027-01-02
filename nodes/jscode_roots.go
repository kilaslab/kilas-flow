package nodes

import (
	"fmt"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// jsRootsOf builds a JavaScript Code node's roots from the request an
// expression reads, so `$('X').item` in code and in a `{{ }}` field of the
// same node pair with the same item, by the same rules.
//
// Other nodes are handed over through functions rather than copied, so a
// body that never names another node never pays to serialise it.
func jsRootsOf(ir workflow.IRNode, input workflow.NodeInput, request engine.Request) jsrun.Roots {
	items := input["main"]
	// The files of a node's items are looked up once, however often a loop asks for one.
	files := map[string][]map[string]workflow.BinaryRef{}
	var mu sync.Mutex
	filesOf := func(name string, node expression.NodeItem) []map[string]workflow.BinaryRef {
		if workflow.KeepsOldResults(ir.Settings) {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		known, asked := files[name]
		if !asked {
			known = request.FilesOf(node)
			files[name] = known
		}
		return known
	}
	return jsrun.Roots{
		Workflow: jsrun.WorkflowInfo{ID: request.Workflow.ID, Name: request.Workflow.Name, Active: request.Workflow.Active},
		Execution: jsrun.ExecutionInfo{
			ID: request.Execution.ID, Mode: request.Execution.Mode, Test: request.Execution.Test,
			ResumeURL: request.Execution.ResumeURL, ApprovalURL: request.Execution.ApprovalURL,
			ResumeFormURL: request.Execution.ResumeFormURL,
		},
		Env:         request.Env,
		Vars:        request.Vars,
		RunIndex:    request.RunIndex,
		FirstItem:   request.ItemPlace(0),
		NodeVersion: ir.TypeVersion.Float(),
		// The workflow's settings.timezone, which $now and $today read in an
		// expression too; Luxon and the Intl date formatting default to it.
		Timezone: request.Workflow.Timezone,
		Node: func(name string) (jsrun.NodeView, bool) {
			node, ok := request.NodeItems[name]
			if !ok {
				return jsrun.NodeView{}, false
			}
			return jsrun.NodeView{Items: node.Items, Files: filesOf(name, node), Params: node.Parameters, Outputs: node.OutputLengths,
				Branch: request.NodeBranches[name], RunIndex: node.LatestRun(), Context: node.Context}, true
		},
		Pair: func(name string, index int) (int, string) {
			node, ok := request.NodeItems[name]
			if !ok {
				return -1, "node \"" + name + "\" has not run in this execution"
			}
			place := request.ItemPlace(index)
			if index >= 0 && index < len(items) {
				return request.PairedIndex(name, node, items[index], place)
			}
			current, known := request.StepItem(place)
			position, reason := request.PairedIndex(name, node, current, place)
			if position < 0 && !known && request.ItemPlace(0) > 0 {
				reason = fmt.Sprintf("this code was not given item %d, only item %d; use .item, .all() or .first()", place, request.ItemPlace(0))
			}
			return position, reason
		},
		Previous: func(index int) *jsrun.PreviousNode {
			var current workflow.Item
			if index >= 0 && index < len(items) {
				current = items[index]
			}
			previous := request.PreviousNode(current)
			if previous == nil {
				return nil
			}
			return &jsrun.PreviousNode{Name: previous.Name, OutputIndex: previous.OutputIndex, RunIndex: previous.RunIndex}
		},
	}
}

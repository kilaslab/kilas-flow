package nodes

import (
	"github.com/kilaslab/kilas-flow/internal/engine"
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
		FirstItem:   request.ToolItemIndex,
		NodeVersion: ir.TypeVersion.Float(),
		// The workflow's settings.timezone, which $now and $today read in an
		// expression too; Luxon and the Intl date formatting default to it.
		Timezone: request.Workflow.Timezone,
		Node: func(name string) (jsrun.NodeView, bool) {
			node, ok := request.NodeItems[name]
			if !ok {
				return jsrun.NodeView{}, false
			}
			return jsrun.NodeView{Items: node.Items, Params: node.Parameters, Outputs: node.OutputLengths,
				Branch: request.NodeBranches[name], RunIndex: node.LatestRun()}, true
		},
		Pair: func(name string, index int) (int, string) {
			node, ok := request.NodeItems[name]
			if !ok {
				return -1, "node \"" + name + "\" has not run in this execution"
			}
			var current workflow.Item
			if index >= 0 && index < len(items) {
				current = items[index]
			}
			return request.PairedIndex(name, node, current, request.ToolItemIndex+index)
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

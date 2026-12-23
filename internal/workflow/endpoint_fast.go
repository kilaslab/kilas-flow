package workflow

import (
	"fmt"
	"slices"
	"strings"
)

// The ways an API Endpoint's workflow runs: queued and saved step by step, or
// in the memory of the process that took the request. Automatic leaves the
// choice to the server, which always queues today. An endpoint without the
// option is automatic, so that an author who chose Durable stays
// distinguishable from one who chose nothing.
const (
	EndpointExecutionAutomatic = "automatic"
	EndpointExecutionDurable   = "durable"
	EndpointExecutionFast      = "fast"
)

// EndpointRunsFast reports whether an API Endpoint's author chose the fast
// path. It has a meaning only where the caller waits for the run: an endpoint
// that answers at once has nothing but the queue to keep what it accepted, and
// a stream is read from the events of a queued run.
func EndpointRunsFast(parameters map[string]any) bool {
	options, _ := parameters["options"].(map[string]any)
	if execution, _ := options["execution"].(string); execution != EndpointExecutionFast {
		return false
	}
	switch mode, _ := parameters["responseMode"].(string); mode {
	case "", "responseNode", "lastNode":
		return true
	default:
		return false
	}
}

// validateFastEndpoints refuses a fast endpoint that leads to a node whose run
// may be parked. Such a run would fail when it got there, after the nodes
// before it had done their work.
func validateFastEndpoints(ir IR, definitions map[string]NodeDefinition, issues *ValidationErrors) {
	var next map[string][]string
	for index, node := range ir.Nodes {
		if node.Type != apiEndpointNodeType || node.Disabled || !EndpointRunsFast(node.Parameters) {
			continue
		}
		if next == nil {
			next = make(map[string][]string, len(ir.Nodes))
			for _, edge := range ir.Edges {
				next[edge.Source.NodeID] = append(next[edge.Source.NodeID], edge.Target.NodeID)
				if edge.Kind != ConnectionMain {
					// A tool or model hangs off the node that uses it.
					next[edge.Target.NodeID] = append(next[edge.Target.NodeID], edge.Source.NodeID)
				}
			}
		}
		reached, queue := map[string]bool{node.ID: true}, []string{node.ID}
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]
			for _, id := range next[current] {
				if !reached[id] {
					reached[id] = true
					queue = append(queue, id)
				}
			}
		}
		var pausing []string
		for _, candidate := range ir.Nodes {
			if !reached[candidate.ID] || candidate.Disabled {
				continue
			}
			operation, _ := candidate.Parameters["operation"].(string)
			if definitions[candidate.ID].Pauses || operation == "sendAndWait" {
				pausing = append(pausing, fmt.Sprintf("%q", candidate.Name))
			}
		}
		if len(pausing) == 0 {
			continue
		}
		slices.Sort(pausing)
		issues.add(ValidationError{
			Code: ErrorInvalidConfig, Path: fmt.Sprintf("/nodes/%d/parameters/options/execution", index), NodeID: node.ID,
			Message: fmt.Sprintf("a fast endpoint's run cannot be paused, and %s can pause it: set Execution to Durable", strings.Join(pausing, ", ")),
		})
	}
}

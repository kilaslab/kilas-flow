package workflow

import (
	"fmt"
	"maps"
)

// StepsPort is the output a loop entry hands its work out on. A transaction
// hands its steps their items on the same one, so the canvas draws both alike.
const StepsPort = "loop"

// TransactionSteps maps each transaction of a compiled workflow to its steps:
// the nodes its loop output leads to until the items come back to it. One that
// is switched off has none: it passes its items on, past them.
func TransactionSteps(ir IR) map[string]map[string]bool {
	var transactions map[string]map[string]bool
	for _, node := range ir.Nodes {
		if !node.Definition.Transaction || node.Disabled {
			continue
		}
		steps := map[string]bool{}
		queue := []string{node.ID}
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]
			for _, edge := range ir.Edges {
				if edge.Kind != ConnectionMain || edge.Source.NodeID != current || edge.Target.NodeID == node.ID || steps[edge.Target.NodeID] {
					continue
				}
				if current == node.ID && edge.Source.Port != StepsPort {
					continue
				}
				steps[edge.Target.NodeID] = true
				queue = append(queue, edge.Target.NodeID)
			}
		}
		if transactions == nil {
			transactions = map[string]map[string]bool{}
		}
		transactions[node.ID] = steps
	}
	return transactions
}

// WithAttachments is steps and the models, tools and other attachments they
// use, which a node outside of the transaction may use as well.
func WithAttachments(ir IR, steps map[string]bool) map[string]bool {
	all := maps.Clone(steps)
	for grew := true; grew; {
		grew = false
		for _, edge := range ir.Edges {
			if edge.Kind != ConnectionMain && all[edge.Target.NodeID] && !all[edge.Source.NodeID] {
				all[edge.Source.NodeID], grew = true, true
			}
		}
	}
	return all
}

// validateTransactions refuses a transaction that could not keep its word: all
// of its steps are saved, or none is.
func validateTransactions(ir IR, definitions map[string]NodeDefinition, issues *ValidationErrors) {
	transactions := TransactionSteps(ir)
	if len(transactions) == 0 {
		return
	}
	indexes := make(map[string]int, len(ir.Nodes))
	names := make(map[string]string, len(ir.Nodes))
	for index, node := range ir.Nodes {
		indexes[node.ID], names[node.ID] = index, node.Name
	}
	refuse := func(nodeID, format string, arguments ...any) {
		issues.add(ValidationError{
			Code: ErrorInvalidTopology, Path: fmt.Sprintf("/nodes/%d", indexes[nodeID]), NodeID: nodeID,
			Message: fmt.Sprintf(format, arguments...),
		})
	}
	for _, transaction := range ir.Nodes {
		steps, found := transactions[transaction.ID]
		if !found {
			continue
		}
		returns := false
		for _, edge := range ir.Edges {
			if edge.Kind != ConnectionMain {
				continue
			}
			if edge.Target.NodeID == transaction.ID && steps[edge.Source.NodeID] {
				returns = true
			}
			if steps[edge.Target.NodeID] && !steps[edge.Source.NodeID] && (edge.Source.NodeID != transaction.ID || edge.Source.Port != StepsPort) {
				refuse(edge.Target.NodeID, "%q is a step of the transaction %q and also follows %q, which is outside it. Give each its own node, "+
					"or connect the last step back to the transaction and go on from its done output",
					names[edge.Target.NodeID], transaction.Name, names[edge.Source.NodeID])
			}
		}
		if len(steps) == 0 {
			refuse(transaction.ID, "the transaction %q has no steps: connect its loop output to the first one, and the last one back to it", transaction.Name)
			continue
		}
		if !returns {
			refuse(transaction.ID, "the transaction %q never ends: connect its last step back to its input", transaction.Name)
		}
		attached := WithAttachments(ir, steps)
		for _, node := range ir.Nodes {
			if !attached[node.ID] || node.Disabled {
				continue
			}
			switch definition := definitions[node.ID]; {
			case definition.Transaction:
				refuse(node.ID, "%q is a transaction inside the transaction %q, and one cannot start inside another", node.Name, transaction.Name)
			case nodePauses(node, definition):
				refuse(node.ID, "%q can pause the run, and the transaction %q cannot be held open meanwhile. Put it before the transaction or after its done output",
					node.Name, transaction.Name)
			case definition.Answers:
				refuse(node.ID, "%q would answer before the transaction %q has saved anything. Put it after the transaction's done output",
					node.Name, transaction.Name)
			}
		}
	}
}

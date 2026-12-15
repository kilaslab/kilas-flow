package n8n

import (
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// strandedReason is the note an imported node gets when the import switched
// it off because no trigger reaches it.
const strandedReason = "This node is not connected to any trigger, so n8n never ran it. " +
	"It was imported switched off, so it does not stop this workflow from running; " +
	"connect it to a trigger and switch it on if it should run."

// switchOffStranded switches off every node of an imported workflow that no
// trigger reaches, and notes each one.
//
// n8n saves and runs a workflow with nodes beside its flow — a leftover
// branch, an example next to the real thing, a model or tool attached to an
// agent nothing feeds, a chain whose trigger was deleted — and those nodes
// simply never run. The compiler refuses an enabled node no trigger reaches,
// because in a workflow built here it is most likely a missing wire, but it
// accepts a disabled one (workflow.IR.Stranded). Switching the import's
// stranded nodes off keeps what n8n ran, runs nothing n8n did not, and lets
// the workflow activate.
//
// Reachability is the compiler's own (workflow.ReachOf), so the import
// switches off exactly what activation would otherwise refuse as
// disconnected. Nothing is done unless a trigger reaches at least one node
// besides itself: a sub-workflow whose Execute Workflow Trigger is missing, or
// a lone trigger beside the chain that was meant to follow it, is a workflow
// whose flow is the "stranded" part, and switching all of it off would leave
// nothing that runs. Those keep today's blocking report, which tells the
// author to connect it.
//
// A node n8n already had switched off stays as it was and is not noted: its
// flag crossed intact. A node switched off here is the import's choice, so
// the blocking issues about its own configuration — a credential to attach, a
// placeholder to replace — no longer stop the workflow and are downgraded to
// lossy; they come back the moment the author switches it on.
//
// A node is only switched off when the n8n workflow itself does not reach it
// either. An edge the import could not carry — held back for a port the node
// lacks, or on a channel with no equivalent — can leave a node unreached here
// that n8n did run; switching that one off would let the workflow activate
// doing less than it did in n8n, so it keeps its blocking report instead.
//
// The n8n-side walk starts from more than the compiler's roots: a trigger the
// import could not carry becomes the placeholder, which has an item input and
// so is no root here, yet n8n ran its flow whenever it fired. Every
// placeholder n8n fed no items is a root of that walk (see sourceStarts), so
// such a trigger and everything after it stay switched on and keep blocking.
func switchOffStranded(nodes []workflow.Node, connections []workflow.Connection, source Connections, catalog workflow.Catalog, issues []ImportIssue) ([]workflow.Node, []ImportIssue) {
	reach := workflow.ReachOf(workflow.Document{Nodes: nodes, Connections: connections}, catalog)
	if len(reach.Unreached) == 0 || len(reach.Reached) <= len(reach.Roots) {
		return nodes, issues
	}
	nameByID := make(map[string]string, len(nodes))
	for _, node := range nodes {
		nameByID[node.ID] = node.Name
	}
	rootNames := make([]string, 0, len(reach.Roots))
	for _, id := range reach.Roots {
		rootNames = append(rootNames, nameByID[id])
	}
	takesItems := make(map[string]bool, len(nodes))
	for id, takes := range reach.TakesItems {
		takesItems[nameByID[id]] = takes
	}
	rootNames = append(rootNames, sourceStarts(source, nodes)...)
	reachedInN8N := sourceReach(source, rootNames, takesItems)
	unreached := make(map[string]bool, len(reach.Unreached))
	for _, id := range reach.Unreached {
		if !reachedInN8N[nameByID[id]] {
			unreached[id] = true
		}
	}
	switched := map[string]bool{}
	switchedNames := map[string]bool{}
	var notes []ImportIssue
	for index := range nodes {
		node := &nodes[index]
		if !unreached[node.ID] || node.Disabled {
			continue
		}
		node.Disabled = true
		switched[node.ID] = true
		switchedNames[node.Name] = true
		notes = append(notes, ImportIssue{
			Severity: SeverityLossy, NodeName: node.Name, NodeID: node.ID, Field: "disabled",
			Reason: strandedReason,
		})
	}
	for index := range issues {
		issue := &issues[index]
		if issue.Severity != SeverityBlocking {
			continue
		}
		if switched[issue.NodeID] || (issue.NodeID == "" && issue.NodeName != "" && switchedNames[issue.NodeName]) {
			issue.Severity = SeverityLossy
		}
	}
	return nodes, append(issues, notes...)
}

// sourceReach walks the n8n workflow's own connections, by node name, from the
// given roots: forward over the item channel and over any other channel into a
// node that takes no items, then backwards over every other channel from what
// was reached, and from what that reached. It is the compiler's walk
// (workflow.ReachOf) over the edges n8n drew rather than the edges the import
// carried.
func sourceReach(source Connections, roots []string, takesItems map[string]bool) map[string]bool {
	reached := make(map[string]bool, len(roots))
	queue := make([]string, 0, len(roots))
	for _, root := range roots {
		if !reached[root] {
			reached[root] = true
			queue = append(queue, root)
		}
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		for kind, slots := range source[name] {
			for _, targets := range slots {
				for _, target := range targets {
					if kind != string(workflow.ConnectionMain) && takesItems[target.Node] {
						continue
					}
					if !reached[target.Node] {
						reached[target.Node] = true
						queue = append(queue, target.Node)
					}
				}
			}
		}
	}
	// Backwards over every channel but items, from everything reached: an
	// agent's model, memory and tools, and a provider attached to another.
	attachedTo := map[string][]string{}
	for sourceName, kinds := range source {
		for kind, slots := range kinds {
			if kind == string(workflow.ConnectionMain) {
				continue
			}
			for _, targets := range slots {
				for _, target := range targets {
					attachedTo[target.Node] = append(attachedTo[target.Node], sourceName)
				}
			}
		}
	}
	for name := range reached {
		queue = append(queue, name)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		for _, sourceName := range attachedTo[name] {
			if !reached[sourceName] {
				reached[sourceName] = true
				queue = append(queue, sourceName)
			}
		}
	}
	return reached
}

// sourceStarts is every node the import turned into the placeholder that
// n8n fed no items. Its n8n type is unknown here and it may be a trigger: a
// type with no equivalent (GitHub Trigger) or one refused for a setting
// (Google Calendar Trigger). Switching off a trigger n8n fired would drop its
// whole flow without a word, while keeping a stray placeholder on only keeps
// today's blocking report. Every trigger the import did carry is already one
// of the compiler's roots.
func sourceStarts(source Connections, nodes []workflow.Node) []string {
	fed := map[string]bool{}
	for _, kinds := range source {
		for _, targets := range kinds[string(workflow.ConnectionMain)] {
			for _, target := range targets {
				fed[target.Node] = true
			}
		}
	}
	var starts []string
	for _, node := range nodes {
		if node.Type == UnsupportedNodeType && !fed[node.Name] {
			starts = append(starts, node.Name)
		}
	}
	return starts
}

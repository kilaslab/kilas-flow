package workflow

// isRoot reports a node a run can begin from: a node with no inputs that
// emits items (a trigger), or an attachment root, a trigger whose only inputs
// take attachments. A chat model, a memory or a tool also has no inputs, but
// it configures the node it attaches to rather than beginning a run.
func isRoot(definition NodeDefinition) bool {
	if len(definition.Inputs) == 0 {
		return producesItems(definition.Outputs)
	}
	return definition.AttachmentRoot && !producesItems(definition.Inputs)
}

// reachFromRoots walks a graph the way a run does: forward from every root,
// then backwards over attachment edges from what was reached and from what
// that reached, so an agent's model, memory and tools — and a provider
// attached to another provider — count as part of the run. It returns the
// roots, in node order, and every node reached.
//
// The forward walk follows every item edge, and an attachment edge only into
// a node that takes no items: a data loader fed items hands its documents to
// an insert-mode vector store, which is reached that way and no other. A node
// that takes items is reached by items or not at all: one reached only through
// an attachment would have its item input fed by nothing that runs.
func reachFromRoots(nodes []IRNode, edges []IREdge) ([]string, map[string]struct{}) {
	roots := make([]string, 0, 1)
	for _, node := range nodes {
		if isRoot(node.Definition) {
			roots = append(roots, node.ID)
		}
	}
	return roots, reachFrom(nodes, edges, false, roots...)
}

// ReachFrom is every node a run that starts at the named node runs, by the walk
// Compile measures the graph with. The runner asks it what one trigger's run is
// made of.
//
// It is stricter than Compile about attachments in one way: only documents
// start a node. A store is entered from the data loader that hands it something,
// never from an embeddings node that is also a step, and it does not pull in the
// loader of another trigger, which nothing in this run feeds.
func (ir IR) ReachFrom(start string) map[string]struct{} {
	return reachFrom(ir.Nodes, ir.Edges, true, start)
}

// Hands reports an edge that hands documents to a node with no item input,
// which only the arrival of documents can start.
func (edge IREdge) Hands(target NodeDefinition) bool {
	return edge.Kind == ConnectionDocument && !producesItems(target.Inputs)
}

// reachFrom is the walk itself: forward from the starts, then backwards over
// attachment edges. running asks for what a run executes, see ReachFrom, and
// not for what the graph connects.
func reachFrom(nodes []IRNode, edges []IREdge, running bool, starts ...string) map[string]struct{} {
	definitions := make(map[string]NodeDefinition, len(nodes))
	for _, node := range nodes {
		definitions[node.ID] = node.Definition
	}
	adjacent := make(map[string][]string, len(nodes))
	attachedTo := make(map[string][]string, len(nodes))
	for _, edge := range edges {
		if edge.Kind != ConnectionMain {
			target := definitions[edge.Target.NodeID]
			hands := edge.Hands(target)
			if !running || !hands {
				attachedTo[edge.Target.NodeID] = append(attachedTo[edge.Target.NodeID], edge.Source.NodeID)
			}
			if producesItems(target.Inputs) || running && !hands {
				continue
			}
		}
		adjacent[edge.Source.NodeID] = append(adjacent[edge.Source.NodeID], edge.Target.NodeID)
	}
	reachable := make(map[string]struct{}, len(nodes))
	walk := func(queue []string, next map[string][]string) {
		for len(queue) > 0 {
			nodeID := queue[0]
			queue = queue[1:]
			for _, id := range next[nodeID] {
				if _, found := reachable[id]; found {
					continue
				}
				reachable[id] = struct{}{}
				queue = append(queue, id)
			}
		}
	}
	for _, start := range starts {
		reachable[start] = struct{}{}
	}
	walk(starts, adjacent)
	reached := make([]string, 0, len(reachable))
	for nodeID := range reachable {
		reached = append(reached, nodeID)
	}
	walk(reached, attachedTo)
	return reachable
}

// strandedDisabled is the set of disabled nodes no root reaches.
//
// Such a node can never run: nothing a trigger starts flows to it, and the
// runner never seeds a disabled node. n8n keeps nodes like this — a leftover
// branch, an example beside the main flow, a chain whose trigger was deleted —
// and simply never runs them, so the compiler does not hold them to the rules
// a node that runs must meet. An enabled node in the same position is still an
// error: whoever left it there most likely meant it to run.
//
// A graph with no root at all has nothing to measure reachability from, so
// the set is empty and the graph is refused as it always was.
func strandedDisabled(nodes []IRNode, edges []IREdge) map[string]bool {
	roots, reachable := reachFromRoots(nodes, edges)
	if len(roots) == 0 {
		return nil
	}
	stranded := map[string]bool{}
	for _, node := range nodes {
		if !node.Disabled || isAnnotation(node.Definition) {
			continue
		}
		if _, found := reachable[node.ID]; !found {
			stranded[node.ID] = true
		}
	}
	return stranded
}

// Stranded is the set of nodes in a compiled graph that can never run: the
// disabled nodes no trigger root reaches. A manual run leaves them out of its
// graph entirely, as a run started from a trigger already does, so an edge out
// of one can never hold up the node it feeds.
func (ir IR) Stranded() map[string]bool {
	return strandedDisabled(ir.Nodes, ir.Edges)
}

// resolved is a document's graph as far as the catalogue knows its nodes.
func resolved(document Document, catalog Catalog) ([]IRNode, []IREdge) {
	nodes := make(map[string]Node, len(document.Nodes))
	definitions := make(map[string]NodeDefinition, len(document.Nodes))
	irNodes := make([]IRNode, 0, len(document.Nodes))
	for _, node := range document.Nodes {
		definition, found := resolveDefinition(catalog, node)
		if !found {
			continue
		}
		nodes[node.ID] = node
		definitions[node.ID] = definition
		irNodes = append(irNodes, IRNode{ID: node.ID, Disabled: node.Disabled, Definition: definition})
	}
	edges := make([]IREdge, 0, len(document.Connections))
	for _, connection := range document.Connections {
		if edge, _, fault := resolveEdge(connection, nodes, definitions); fault == edgeResolved {
			edges = append(edges, edge)
		}
	}
	return irNodes, edges
}

// Reach is how a document's nodes relate to its trigger roots, by the rules
// Compile applies.
type Reach struct {
	// Roots are the nodes a run can begin from, in document order.
	Roots []string
	// Reached is every node a root reaches, roots included, in document order.
	Reached []string
	// Unreached is every other node, in document order: those no root
	// reaches. A node whose type the catalogue does not resolve is in neither
	// list, because without its ports nothing can be said about it, and an
	// annotation is in neither because it takes part in no connection.
	Unreached []string
	// TakesItems is, by node id, whether the node has an item input, which
	// decides whether an attachment edge into it reaches it (see
	// reachFromRoots).
	TakesItems map[string]bool
}

// ReachOf measures a document's reachability from its trigger roots, using
// the compiler's own rules (see reachFromRoots), so an importer that switches
// off what a run can never reach switches off exactly what Compile would
// otherwise refuse as disconnected.
func ReachOf(document Document, catalog Catalog) Reach {
	document = ReadTexts(document, catalog)
	irNodes, edges := resolved(document, catalog)
	roots, reachable := reachFromRoots(irNodes, edges)
	reach := Reach{Roots: roots, TakesItems: make(map[string]bool, len(irNodes))}
	for _, node := range irNodes {
		reach.TakesItems[node.ID] = producesItems(node.Definition.Inputs)
		if isAnnotation(node.Definition) {
			continue
		}
		if _, found := reachable[node.ID]; found {
			reach.Reached = append(reach.Reached, node.ID)
		} else {
			reach.Unreached = append(reach.Unreached, node.ID)
		}
	}
	return reach
}

// RunsFrom is every node that a run started at one of the named nodes may run,
// in a document that need not compile. A node whose type the catalogue does not
// know is not among them.
func RunsFrom(document Document, catalog Catalog, starts ...string) map[string]struct{} {
	nodes, edges := resolved(document, catalog)
	return reachFrom(nodes, edges, true, starts...)
}

// withoutStranded drops every edge that touches a stranded node: a loop among
// nodes that can never run is not a loop any run takes.
func withoutStranded(edges []IREdge, stranded map[string]bool) []IREdge {
	if len(stranded) == 0 {
		return edges
	}
	kept := make([]IREdge, 0, len(edges))
	for _, edge := range edges {
		if stranded[edge.Source.NodeID] || stranded[edge.Target.NodeID] {
			continue
		}
		kept = append(kept, edge)
	}
	return kept
}

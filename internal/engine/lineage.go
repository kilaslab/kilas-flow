package engine

import (
	"fmt"
	"slices"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// lineageView is a run's recorded outputs as `$('X').item` reads them: every
// run of every node, in the order the runs were recorded, which is the order
// the run numbers in an ItemRef count. It is the runner's own map, not a copy,
// so it sees each run the moment the runner records it.
//
// This is n8n's pairing, item by item. Each item records the item one hop up
// that it is, or was made from (PairedItem.From): the runner writes it when it
// delivers an item, and it is carried from an item a node was handed to what
// the node made of it. Walking those hops back from the item being processed
// reaches the item of X it descends from exactly — through IF, Filter, Set,
// Merge and a loop alike, and from whichever run delivered it — which the flat
// origin cannot: an origin can be shared by two ports, two runs or two items
// of one run, and choosing among those by position read other batches' items.
type lineageView struct {
	runs  map[string][]workflow.NodeOutput
	graph preparedGraph
	// returned is what came back into a loop for the batch it is on. Nil knows of none.
	returned func(loop string) (loopReturn, bool)
	// upstream caches, by node ID, every node that can deliver items to it,
	// directly or not. It is filled as walks need it, and walks may run on an
	// executor's goroutines, hence the lock.
	mu       sync.Mutex
	upstream map[string]map[string]bool
	// walked is what walks from items made of several found: every item behind such
	// a one comes by it, and walks on alike.
	walked map[walkFrom]lineageWalk
}

// walkFrom is a walk from one item to a node.
type walkFrom struct {
	ref    workflow.ItemRef
	target string
}

// maxWalked bounds the walks that are kept.
const maxWalked = 1 << 10

func (view *lineageView) remembered(from walkFrom) (lineageWalk, bool) {
	view.mu.Lock()
	defer view.mu.Unlock()
	walk, found := view.walked[from]
	return walk, found
}

func (view *lineageView) remember(from walkFrom, walk lineageWalk) {
	view.mu.Lock()
	defer view.mu.Unlock()
	if view.walked == nil || len(view.walked) >= maxWalked {
		view.walked = map[walkFrom]lineageWalk{}
	}
	view.walked[from] = walk
}

// lineageView is the view of this run's recorded outputs.
func (state *runState) lineageView(graph preparedGraph) *lineageView {
	return &lineageView{runs: state.runs, graph: graph, upstream: map[string]map[string]bool{}, returned: state.returnedInto}
}

// FilesOf is the files of each item of a node that ran, in the order of its Items,
// or nil when none has one.
func (request Request) FilesOf(node expression.NodeItem) []map[string]workflow.BinaryRef {
	if request.lineage == nil {
		return nil
	}
	runs := request.lineage.runs[node.NodeID]
	if node.RunIndex < 0 || node.RunIndex >= len(runs) {
		return nil
	}
	var files []map[string]workflow.BinaryRef
	at := 0
	for _, port := range runs[node.RunIndex] {
		for _, item := range port {
			if len(item.Binary) > 0 && at < len(node.Items) {
				if files == nil {
					files = make([]map[string]workflow.BinaryRef, len(node.Items))
				}
				files[at] = item.Binary
			}
			at++
		}
	}
	return files
}

// feeds reports whether items can reach nodeID from target along the graph's
// item edges: whether target lies upstream of it. A lineage path that ends at
// nodeID can only have hidden an item of target if it does.
func (view *lineageView) feeds(target, nodeID string) bool {
	view.mu.Lock()
	defer view.mu.Unlock()
	above, known := view.upstream[nodeID]
	if !known {
		above = map[string]bool{}
		queue := []string{nodeID}
		for len(queue) > 0 {
			current := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			for _, source := range view.graph.fedBy[current] {
				if !above[source] {
					above[source] = true
					queue = append(queue, source)
				}
			}
			for _, edge := range view.graph.incoming[current] {
				if edge.Kind != workflow.ConnectionMain || above[edge.Source.NodeID] {
					continue
				}
				above[edge.Source.NodeID] = true
				queue = append(queue, edge.Source.NodeID)
			}
		}
		view.upstream[nodeID] = above
	}
	return above[target]
}

// maxLineageWalk bounds how many items one walk reads. A hop always points at
// an item recorded earlier, so a walk cannot go round in circles, but a loop
// built from an IF and a back edge adds hops on every pass; past the bound the
// item is refused rather than the walk left to run.
const maxLineageWalk = 1 << 14

// lineageWalk is what walking an item's hops back towards one node found.
type lineageWalk struct {
	// found is how many distinct items of the node were reached, and ref the
	// first of them. A walk stops at the node on each path it takes, so an
	// item that came round a loop is paired with its nearest pass through the
	// node, which is the item it was handed on from.
	found int
	ref   workflow.ItemRef
	// spread is that they are of several runs or outputs of the node.
	spread bool
	// lost is a path that ended at an item whose lineage was lost — a node
	// that changed the item count — so whatever lies beyond it is unknown.
	// Like untraced, it is counted only where the node walked for lies
	// upstream of where the path ended.
	lost bool
	// untraced is a path that ended at an item that recorded no hop and
	// whose lineage is not marked lost: an item written before hops were, or
	// one an executor stamped from scratch. The origin comparison may still
	// know. A trigger's item ends a path too, but nothing feeds a trigger, so
	// it never hides the node a walk is looking for and is not counted.
	untraced bool
	// exhausted is a walk that hit maxLineageWalk.
	exhausted bool
}

// item reads the item a ref names, or reports that the run holds none there.
func (view *lineageView) item(ref workflow.ItemRef) (workflow.Item, bool) {
	runs := view.runs[ref.NodeID]
	if ref.Run < 0 || ref.Run >= len(runs) {
		return workflow.Item{}, false
	}
	output := runs[ref.Run]
	if ref.Output < 0 || ref.Output >= len(output) {
		return workflow.Item{}, false
	}
	port := output[ref.Output]
	if ref.Index < 0 || ref.Index >= len(port) {
		return workflow.Item{}, false
	}
	return port[ref.Index], true
}

// hops are the items that the item at ref was made from, and the nodes between.
func (view *lineageView) hops(ref workflow.ItemRef, item workflow.Item) (from []workflow.ItemRef, between []string) {
	if item.Paired == nil {
		return nil, nil
	}
	if len(item.Paired.From) == 0 && item.Paired.Lost && ref.Index > 0 {
		ref.Index = 0
		if first, _ := view.item(ref); first.Paired != nil && first.Paired.Shared {
			return first.Paired.From, nil
		}
	}
	return item.Paired.From, item.Paired.Passed()
}

// walk follows hops back from start until each path reaches target or ends.
//
// Almost every lineage is a chain, one hop per item, and is walked with no
// bookkeeping. An item combined from several (Merge by position or by fields)
// forks it; from there each item is read once, so a diamond of merges costs
// the items in it rather than the paths through it.
func (view *lineageView) walk(start []workflow.ItemRef, target string) lineageWalk {
	var result lineageWalk
	// The first item made of several, when all there is comes from it.
	var fork *walkFrom
	defer func() {
		if fork != nil {
			view.remember(*fork, result)
		}
	}()
	queue := append(make([]workflow.ItemRef, 0, len(start)), start...)
	var seen map[workflow.ItemRef]bool
	if len(start) > 1 {
		seen = make(map[workflow.ItemRef]bool, len(start))
		for _, ref := range start {
			seen[ref] = true
		}
	}
	for steps := 0; len(queue) > 0; steps++ {
		if steps == maxLineageWalk {
			result.exhausted = true
			return result
		}
		ref := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if ref.NodeID == target {
			// Refs are deduplicated once the walk forks, and before it forks
			// there is one path, so each one reached here is a distinct item.
			if result.found == 0 {
				result.ref = ref
			}
			result.spread = result.spread || ref.Run != result.ref.Run || ref.Port != result.ref.Port
			result.found++
			continue
		}
		item, recorded := view.item(ref)
		hops, between := view.hops(ref, item)
		if slices.Contains(between, target) {
			result.lost = true
		}
		if len(hops) == 0 {
			// The path ends here. It hides nothing of target unless target
			// is upstream of this node: a path that ended at a node target
			// cannot deliver to could never have reached it.
			switch {
			case !view.feeds(target, ref.NodeID):
			case recorded && item.Paired != nil && item.Paired.Lost:
				result.lost = true
			default:
				result.untraced = true
			}
			continue
		}
		if len(hops) > 1 && seen == nil {
			if from := (walkFrom{ref, target}); !result.lost {
				if known, found := view.remembered(from); found {
					return known
				}
				fork = &from
			}
			seen = make(map[workflow.ItemRef]bool, len(hops))
		}
		for _, hop := range hops {
			if seen != nil {
				if seen[hop] {
					continue
				}
				seen[hop] = true
			}
			queue = append(queue, hop)
		}
	}
	return result
}

// pair answers `$('name').item` from the item being processed's hops: the
// position in node.Items of the item it descends from, or -1 and why there is
// none. decided is false when the hops cannot say — the item recorded none, or
// none of its paths reached the node and nothing on them rules it out — and
// the origin comparison is left to answer as it did before hops were recorded.
//
// What it decides is exact or a refusal, never a position: it pairs only with
// the one item of the node every recorded path leads to, and only within the
// run the node exposes. An item from an earlier run of the node — a branch
// the stack held behind a loop while the node ran again — is refused rather
// than read from the latest run, where the item at its position is another
// batch's.
func (view *lineageView) pair(name string, node expression.NodeItem, current *workflow.PairedItem) (int, string, bool) {
	if view == nil || current == nil || len(current.From) == 0 || node.NodeID == "" {
		return 0, "", false
	}
	walk := view.walk(current.From, node.NodeID)
	// A node that ran once and put out one item has no other an item could be from.
	onlyItem := node.RunIndex == 0 && len(node.Items) == 1
	switch {
	case walk.exhausted:
		return -1, fmt.Sprintf("the item being processed passed through too many nodes to follow back to node %q; use .all(), .first() or .last()", name), true
	case walk.found > 1:
		return -1, fmt.Sprintf("the item being processed was combined from %d items of node %q; use .all(), .first() or .last() to choose one", walk.found, name), true
	case walk.found == 1 && (walk.lost || walk.untraced) && !onlyItem:
		// Only a forked walk gets here: one of the items this one was
		// combined from leads to the node, and another cannot be followed, so
		// it may lead to another of the node's items too.
		return -1, fmt.Sprintf("the item being processed was combined from items that cannot all be traced, so it may descend from more than one item of node %q", name), true
	case walk.found == 1:
		return positionOf(name, node, walk.ref)
	case walk.lost && onlyItem:
		// A step on the way made its items from scratch, such as a Code step.
		return 0, "", true
	case walk.lost:
		return -1, fmt.Sprintf("the item being processed lost its lineage after node %q, so there is no single item to pair with", name), true
	case !walk.untraced && view.upstreamOfAny(node.NodeID, current.From):
		// Every path was followed to its end and none passed the node,
		// though the node does deliver to where the item came from: the item
		// came round it, down IF's other arm or Merge's other input. The
		// origin comparison would still name an item of the node — one that
		// shares a trigger item with this one, or simply the one at the same
		// position — and that is not an item this one descends from. n8n
		// refuses here too, but in a loop, whose last round counts.
		if position, reason, decided := view.lastRound(name, node, current); decided {
			return position, reason, true
		}
		return -1, fmt.Sprintf("the item being processed did not pass through node %q, so no item of it is paired with this one; use .all(), .first() or .last()", name), true
	}
	return 0, "", false
}

// upstreamOfAny reports whether target can deliver items to the node any of
// refs was read from.
func (view *lineageView) upstreamOfAny(target string, refs []workflow.ItemRef) bool {
	for _, ref := range refs {
		if view.feeds(target, ref.NodeID) {
			return true
		}
	}
	return false
}

// positionOf is where the item ref names sits in node.Items, which holds the
// node's latest run with its outputs end to end.
func positionOf(name string, node expression.NodeItem, ref workflow.ItemRef) (int, string, bool) {
	if ref.Run != node.RunIndex {
		return -1, fmt.Sprintf("the item being processed came from an earlier run of node %q, and only its latest run is kept; use .all(), .first() or .last()", name), true
	}
	offset, named := node.PortOffsets[ref.Port]
	length, counted := node.PortLengths[ref.Port]
	if !named || !counted {
		// A port the definition does not name: find the output by position.
		start, count, ok := outputBounds(node.OutputLengths, ref.Output)
		if !ok {
			return -1, fmt.Sprintf("node %q has no output %q to pair with", name, ref.Port), true
		}
		offset, length = start, count
	}
	if ref.Index < 0 || ref.Index >= length || offset+ref.Index >= len(node.Items) {
		return -1, fmt.Sprintf("the item node %q handed on is not in its recorded output", name), true
	}
	return offset + ref.Index, "", true
}

// outputBounds is where output number output starts in a node's items and how
// many it holds, from the lengths in output order.
func outputBounds(lengths []int, output int) (int, int, bool) {
	if output < 0 || output >= len(lengths) {
		return 0, 0, false
	}
	start := 0
	for _, length := range lengths[:output] {
		start += length
	}
	return start, lengths[output], true
}

// HandedTo are the items that the step before was handed and made the given items
// of, each once, in the order of the items: the chunks of a data loader come from
// fewer items than there are chunks. It is nil when that is not known of one of
// them, as with a loader whose data is pinned.
func (request Request) HandedTo(items []workflow.Item) []workflow.Item {
	if request.lineage == nil {
		return nil
	}
	var sources []workflow.Item
	seen := map[workflow.ItemRef]bool{}
	for _, item := range items {
		made, known := request.lineage.behind(item)
		if !known {
			return nil
		}
		source, known := request.lineage.behind(made)
		if !known {
			return nil
		}
		if ref := made.Paired.From[0]; !seen[ref] {
			seen[ref] = true
			// Its own hop, so that $('X').item can name the node that gave it.
			source.Paired = made.Paired
			sources = append(sources, source)
		}
	}
	return sources
}

// behind is the one item that another is a copy of or was made from.
func (view *lineageView) behind(item workflow.Item) (workflow.Item, bool) {
	if item.Paired == nil || len(item.Paired.From) != 1 || len(item.Paired.Passed()) > 0 {
		return workflow.Item{}, false
	}
	return view.item(item.Paired.From[0])
}

// maxJoinedHops is how many items an item made of several names one by one.
const maxJoinedHops = 8

// fewHops are the hops of an item made of several, where an Aggregate of 10,000 rows
// would have that many. Past a few it names what those rows were made from instead,
// one step further back at a time until there are few, such as the row of a form that
// all of them came from, and the nodes it went past: several of their items went into
// this one, so there is no single one of them to pair with.
func fewHops(runs map[string][]workflow.NodeOutput, from []workflow.ItemRef) (hops []workflow.ItemRef, between []string) {
	if len(from) <= maxJoinedHops {
		return from, nil
	}
	view, places := lineageView{runs: runs}, &itemPlaces{}
	for _, hop := range from {
		if _, recorded := view.item(hop); !recorded {
			return nil, nil
		}
		places.add(hop)
	}
	for range maxLineageDepth {
		if places.count <= maxJoinedHops {
			return places.refs(), between
		}
		above := &itemPlaces{}
		for _, hop := range places.all() {
			item, _ := view.item(hop)
			origins, past := view.hops(hop, item)
			if len(origins) == 0 {
				return nil, nil
			}
			for _, name := range append([]string{hop.NodeID}, past...) {
				if !slices.Contains(between, name) {
					between = append(between, name)
				}
			}
			for _, origin := range origins {
				if _, recorded := view.item(origin); !recorded {
					return nil, nil
				}
				above.add(origin)
			}
		}
		places = above
	}
	return nil, nil
}

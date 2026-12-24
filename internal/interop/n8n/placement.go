package n8n

import (
	"cmp"
	"slices"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Both editors save the top left corner of an ordinary tile, and both draw a
// taller tile for a node with many item ports. They grow it another way: n8n
// downwards from that corner, KilasFlow as much above as below, so that the
// wire into the middle stays where it was. Taken over as it is written, a
// Switch with many outputs reached up into the name of the step above it, for
// which its author had left no room, and sat higher than what it is wired to.

const (
	// n8nPortsOnATile is how many ports a side of n8n's ordinary tile holds.
	n8nPortsOnATile = 2
	// n8nMiddlePerPort is how much lower the middle of the tile lies for each
	// port past those: n8n adds 32 to the height for one.
	n8nMiddlePerPort = 16
)

// belowCorner is, per node, how far below its corner n8n draws the middle of its
// tile, compared with that of an ordinary one.
func belowCorner(nodes []workflow.Node, connections []workflow.Connection, catalog workflow.Catalog) []float64 {
	type side struct{ outputs, inputs map[string]int }
	placeholders := map[string]side{}
	ports := make(map[string]int, len(nodes))
	for _, node := range nodes {
		inputs := inputIndexesFor(catalog, node.Type, node.TypeVersion, node.Parameters)
		if node.Type == UnsupportedNodeType {
			// It declares more ports than its original may have had: the ones
			// that are wired are known.
			placeholders[node.ID] = side{outputs: placeholderOutputIndexes(node), inputs: inputs}
			continue
		}
		outputs := outputIndexesFor(catalog, node.Type, node.TypeVersion, node.Parameters)
		count := len(outputs)
		if _, declared := outputs[errorPortName]; !declared && node.Settings["onError"] == workflow.OnErrorContinueBranch {
			count++
		}
		ports[node.ID] = max(count, len(inputs))
	}
	for _, connection := range connections {
		source, target := connection.Source, connection.Target
		if position, found := placeholders[source.NodeID].outputs[source.Port]; found {
			ports[source.NodeID] = max(ports[source.NodeID], position+1)
		}
		if position, found := placeholders[target.NodeID].inputs[target.Port]; found {
			ports[target.NodeID] = max(ports[target.NodeID], position+1)
		}
	}
	below := make([]float64, len(nodes))
	for index, node := range nodes {
		below[index] = float64(max(0, ports[node.ID]-n8nPortsOnATile) * n8nMiddlePerPort)
	}
	return below
}

// moveToMiddle moves the nodes n8n draws taller to where KilasFlow puts their
// middle, or with back set, from there to the corner n8n saves.
func moveToMiddle(nodes []workflow.Node, connections []workflow.Connection, catalog workflow.Catalog, back bool) []workflow.Position {
	moves := belowCorner(nodes, connections, catalog)
	at := make(map[string]int, len(nodes))
	for index, node := range nodes {
		at[node.ID] = index
	}
	// The nodes whose places are compared to order a run: the targets of one
	// output, and the ones nothing feeds.
	together := map[workflow.Endpoint][]int{}
	fed := make([]bool, len(nodes))
	for _, connection := range connections {
		if index, found := at[connection.Target.NodeID]; found && connection.Kind == workflow.ConnectionMain {
			fed[index] = true
			together[connection.Source] = append(together[connection.Source], index)
		}
	}
	for index := range nodes {
		if !fed[index] {
			together[workflow.Endpoint{}] = append(together[workflow.Endpoint{}], index)
		}
	}
	for _, siblings := range together {
		slices.SortFunc(siblings, func(left, right int) int {
			first, second := nodes[left], nodes[right]
			return cmp.Or(cmp.Compare(first.Position.Y, second.Position.Y), cmp.Compare(first.Position.X, second.Position.X), cmp.Compare(first.ID, second.ID))
		})
		siblings = slices.Compact(siblings)
		for order := 1; order < len(siblings); order++ {
			upper, lower := siblings[order-1], siblings[order]
			moving := upper
			if back {
				moving = lower
			}
			room := max(0, nodes[lower].Position.Y-nodes[upper].Position.Y-1)
			moves[moving] = min(moves[moving], room)
		}
	}
	places := make([]workflow.Position, len(nodes))
	for index, node := range nodes {
		places[index] = node.Position
		if back {
			places[index].Y -= moves[index]
		} else {
			places[index].Y += moves[index]
		}
	}
	return places
}

package n8n

import (
	"fmt"
	"sort"
	"strings"
)

// mergeTypeN8N is n8n's Merge node.
const mergeTypeN8N = "n8n-nodes-base.merge"

// compactMergeInputs closes the gaps in an appending Merge's inputs.
//
// n8n lets a Merge declare more inputs than are wired (ten inputs, nine
// feeds) and, in append mode, runs on whichever inputs received items, so an
// unwired input contributes nothing. KilasFlow's compiler requires every
// declared input to be wired, which refused those workflows outright. For an
// append, an empty input and a missing one give the same output, and the
// output is the inputs concatenated in port order, so renumbering the wired
// inputs onto 1..k in their original order and declaring k inputs changes
// nothing the node does.
//
// Only append is compacted. In every other mode an input's position carries
// meaning (the branch to keep, which side of a join), so renumbering would
// change the result; those keep their gaps and the compiler's refusal.
// A Merge with fewer than two wired inputs is left alone too: it cannot be
// declared with fewer than two.
//
// A switched-off Merge, and one with an edge into an input past the ones it
// declares, are left alone too.
//
// It rewrites source in place, before anything reads its connections, and
// returns the note to report on each Merge it changed, keyed by node name.
func compactMergeInputs(source *Document) map[string]string {
	notes := map[string]string{}
	for index := range source.Nodes {
		node := &source.Nodes[index]
		// A switched-off Merge passes its first input through, so which input
		// is first matters; it is left as it is.
		if node.Type != mergeTypeN8N || node.Disabled || !mergeAppends(node.Parameters) {
			continue
		}
		declared := 2
		if count, ok := numberParameter(node.Parameters, "numberInputs"); ok {
			declared = int(count)
		}
		used := wiredMainInputs(source.Connections, node.Name)
		// n8n reads only the inputs it declares; an edge into an input past
		// them carries nothing there, and is left for the compiler to refuse
		// rather than renumbered into one that would append its items.
		if len(used) < 2 || used[len(used)-1] >= declared || contiguousFromZero(used, declared) {
			continue
		}
		renumber := make(map[int]int, len(used))
		for position, original := range used {
			renumber[original] = position
		}
		for _, byType := range source.Connections {
			for kind, outputs := range byType {
				if kind != "main" {
					continue
				}
				for _, targets := range outputs {
					for at := range targets {
						if targets[at].Node != node.Name || (targets[at].Type != "" && targets[at].Type != "main") {
							continue
						}
						if moved, ok := renumber[targets[at].Index]; ok {
							targets[at].Index = moved
						}
					}
				}
			}
		}
		if node.Parameters == nil {
			node.Parameters = map[string]any{}
		}
		node.Parameters["numberInputs"] = float64(len(used))
		notes[node.Name] = fmt.Sprintf(
			"this Merge declared %d inputs and %d are connected (%s); it appends, so the unconnected inputs added nothing "+
				"and were removed: it now has %d inputs, in the same order, and exports that way",
			declared, len(used), inputList(used), len(used))
	}
	return notes
}

// mergeAppends reports whether an n8n Merge's parameters select append, the
// default in every version.
func mergeAppends(parameters map[string]any) bool {
	mode := strings.TrimSpace(stringParameter(parameters, "mode"))
	if mode != "" && mode != "append" {
		return false
	}
	return stringParameter(parameters, "combinationMode") == "" && stringParameter(parameters, "combineBy") == ""
}

// wiredMainInputs lists, ascending, the input indexes of the named node that
// at least one main connection feeds.
func wiredMainInputs(connections Connections, name string) []int {
	seen := map[int]bool{}
	for _, byType := range connections {
		for kind, outputs := range byType {
			if kind != "main" {
				continue
			}
			for _, targets := range outputs {
				for _, target := range targets {
					if target.Node == name && (target.Type == "" || target.Type == "main") && target.Index >= 0 {
						seen[target.Index] = true
					}
				}
			}
		}
	}
	used := make([]int, 0, len(seen))
	for index := range seen {
		used = append(used, index)
	}
	sort.Ints(used)
	return used
}

// contiguousFromZero reports whether used is exactly 0..declared-1.
func contiguousFromZero(used []int, declared int) bool {
	if len(used) != declared {
		return false
	}
	for position, index := range used {
		if index != position {
			return false
		}
	}
	return true
}

func inputList(used []int) string {
	names := make([]string, len(used))
	for position, index := range used {
		names[position] = fmt.Sprintf("input %d", index+1)
	}
	return strings.Join(names, ", ")
}

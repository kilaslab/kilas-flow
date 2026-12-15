package engine

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func lineageDepth(origin *workflow.PairedItem) int {
	depth := 0
	for level := origin; level != nil; level = level.Parent {
		depth++
	}
	return depth
}

// A loop that splits its items on every pass must not grow every item's stamp
// with every pass: a fan-out adds a level only up to maxLineageDepth, and what
// it drops is the middle, never the item's own origin, the nearest fan-outs or
// the root.
func TestAFanOutAddsALevelOnlyUpToTheBound(t *testing.T) {
	root := &workflow.PairedItem{SourceNodeID: "trigger", SourcePort: "main", ItemIndex: 3}
	origin := root
	var nearest []string
	for pass := 0; pass < 3*maxLineageDepth; pass++ {
		node := workflow.IRNode{ID: fmt.Sprintf("split-%d", pass), Definition: workflow.NodeDefinition{
			Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		}}
		output := workflow.NodeOutput{{{Paired: origin}, {Paired: origin}}}
		before := lineageDepth(origin)
		anchorFanOuts(node, output, 0)
		if lineageDepth(origin) != before {
			t.Fatalf("pass %d changed the lineage it was given, which other items share", pass)
		}
		origin = output[0][1].Paired
		if origin.SourceNodeID != node.ID || origin.ItemIndex != 1 {
			t.Fatalf("pass %d: the split item is %+v, want item 1 of %s", pass, origin, node.ID)
		}
		nearest = append([]string{node.ID}, nearest...)
	}

	if got := lineageDepth(origin); got != maxLineageDepth {
		t.Fatalf("lineage depth = %d after %d fan-outs, want the bound %d", got, 3*maxLineageDepth, maxLineageDepth)
	}
	level := origin
	for index := 0; index < maxLineageDepth-1; index++ {
		if level.SourceNodeID != nearest[index] {
			t.Fatalf("level %d names %s, want the fan-out %s", index, level.SourceNodeID, nearest[index])
		}
		level = level.Parent
	}
	if !reflect.DeepEqual(*level, *root) {
		t.Fatalf("the last level is %+v, want the root %+v", level, root)
	}
}

// An item whose origin is its own is left alone: a one-to-one chain keeps the
// flat origins it always had.
func TestAnchorFanOutsLeavesUniqueAndLostOriginsAlone(t *testing.T) {
	node := workflow.IRNode{ID: "set", Definition: workflow.NodeDefinition{
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
	}}
	first := &workflow.PairedItem{SourceNodeID: "trigger", ItemIndex: 0}
	second := &workflow.PairedItem{SourceNodeID: "trigger", ItemIndex: 1}
	lost := &workflow.PairedItem{SourceNodeID: "code", ItemIndex: 0, Lost: true}
	output := workflow.NodeOutput{{{Paired: first}, {Paired: second}, {Paired: lost}, {Paired: lost}, {}}}
	anchorFanOuts(node, output, 0)
	for index, want := range []*workflow.PairedItem{first, second, lost, lost, nil} {
		if output[0][index].Paired != want {
			t.Errorf("item %d stamped %+v, want it left as %+v", index, output[0][index].Paired, want)
		}
	}
}

// A walk that would read more items than maxLineageWalk refuses rather than
// running on: an IF with a back edge adds hops on every pass.
func TestALineageWalkPastItsBoundRefuses(t *testing.T) {
	const runs = maxLineageWalk + 10
	recorded := make([]workflow.NodeOutput, runs)
	for run := range recorded {
		paired := &workflow.PairedItem{SourceNodeID: "trigger"}
		if run > 0 {
			paired.From = []workflow.ItemRef{{NodeID: "step", Port: "main", Run: run - 1}}
		}
		recorded[run] = workflow.NodeOutput{{{JSON: map[string]any{}, Paired: paired}}}
	}
	view := &lineageView{runs: map[string][]workflow.NodeOutput{"step": recorded}, upstream: map[string]map[string]bool{}}
	current := &workflow.PairedItem{SourceNodeID: "trigger", From: []workflow.ItemRef{{NodeID: "step", Port: "main", Run: runs - 1}}}
	index, reason, decided := view.pair("X", expression.NodeItem{NodeID: "x", Items: []map[string]any{{}, {}}}, current)
	if !decided || index != -1 || reason == "" {
		t.Fatalf("pair = %d, %q, decided %v; want a refusal", index, reason, decided)
	}
}

// A pinned node's items and a reused node's output come from outside the run,
// so the hops they carry name another execution's runs and are dropped; their
// origins are kept.
func TestWithoutHopsDropsOnlyTheHops(t *testing.T) {
	shared := &workflow.PairedItem{SourceNodeID: "fan", ItemIndex: 2, Lost: true,
		From: []workflow.ItemRef{{NodeID: "if", Port: "true", Run: 3, Index: 1}}}
	output := workflow.NodeOutput{{{Paired: shared}, {}}}
	withoutHops(output)
	got := output[0][0].Paired
	if got.From != nil || got.SourceNodeID != "fan" || got.ItemIndex != 2 || !got.Lost {
		t.Errorf("stripped stamp = %+v, want the same origin with no hops", got)
	}
	if shared.From == nil {
		t.Error("withoutHops changed a PairedItem other items may share")
	}
	if output[0][1].Paired != nil {
		t.Error("an item with no lineage was given some")
	}
}

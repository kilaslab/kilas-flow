package workflow_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestWhatANodeMadeIsPairedWithTheItemItCameFrom(t *testing.T) {
	t.Parallel()
	hop := func(index int) []workflow.ItemRef {
		return []workflow.ItemRef{{NodeID: "up", Port: "main", Index: index}}
	}
	known := workflow.Item{Paired: &workflow.PairedItem{SourceNodeID: "start", ItemIndex: 4, From: hop(0)}}
	lost := workflow.Item{Paired: &workflow.PairedItem{SourceNodeID: "up", Lost: true, From: hop(1)}}
	bare := workflow.Item{}
	own := &workflow.PairedItem{SourceNodeID: "own"}
	fromLost := &workflow.PairedItem{SourceNodeID: "node", SourcePort: "main", ItemIndex: 1, From: hop(1)}
	for name, test := range map[string]struct {
		items, made []workflow.Item
		ends        []int
		want        []*workflow.PairedItem
	}{
		"some, one and none": {[]workflow.Item{known, lost, bare}, make([]workflow.Item, 3), []int{2, 3, 3}, []*workflow.PairedItem{known.Paired, known.Paired, fromLost}},
		"none for the first": {[]workflow.Item{known, lost}, make([]workflow.Item, 2), []int{0, 2}, []*workflow.PairedItem{fromLost, fromLost}},
		"one for each":       {[]workflow.Item{known, lost}, make([]workflow.Item, 2), []int{1, 2}, []*workflow.PairedItem{nil, nil}},
		"and one of no item": {[]workflow.Item{known, lost}, make([]workflow.Item, 3), []int{1, 2}, []*workflow.PairedItem{known.Paired, fromLost, {Lost: true}}},
		"one of its own":     {[]workflow.Item{known, lost}, []workflow.Item{{Paired: own}, {}, {}}, []int{2, 3}, []*workflow.PairedItem{own, known.Paired, fromLost}},
		"a single item":      {[]workflow.Item{known}, make([]workflow.Item, 2), []int{2}, []*workflow.PairedItem{nil, nil}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			workflow.PairMade("node", test.items, test.made, test.ends)
			for index, item := range test.made {
				if !reflect.DeepEqual(item.Paired, test.want[index]) {
					t.Errorf("item %d is paired with %+v, want %+v", index, item.Paired, test.want[index])
				}
			}
		})
	}
}

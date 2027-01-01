package engine

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestInputViewFollowsTheListItIsGiven(t *testing.T) {
	list := func(values ...float64) []workflow.Item {
		items := make([]workflow.Item, 0, len(values))
		for _, value := range values {
			items = append(items, workflow.Item{JSON: map[string]any{"n": value}})
		}
		return items
	}
	view := &inputView{}
	three := list(1, 2, 3)
	first, _ := view.of(workflow.NodeInput{"main": three})
	if again, _ := view.of(workflow.NodeInput{"main": three}); &again["main"][0] != &first["main"][0] {
		t.Error("the view of the same list was made twice")
	}
	for name, test := range map[string]struct {
		input workflow.NodeInput
		want  int
		value float64
	}{
		"fewer of its items":   {workflow.NodeInput{"main": three[:2]}, 2, 2},
		"another list":         {workflow.NodeInput{"main": list(4, 5, 6)}, 3, 6},
		"another list, a port": {workflow.NodeInput{"main": three, "second": list(7)}, 3, 3},
	} {
		ports, _ := view.of(test.input)
		if len(ports) != len(test.input) || len(ports["main"]) != test.want || ports["main"][test.want-1]["n"] != test.value {
			t.Errorf("%s: the view is %v", name, ports)
		}
	}
	if ports, _ := view.of(workflow.NodeInput{"main": nil}); len(ports["main"]) != 0 {
		t.Errorf("no items: the view is %v", ports)
	}

	// Its files are the list's too, each at its item's place.
	three[1].Binary = map[string]workflow.BinaryRef{"data": {ID: "bin_1", FileName: "a.pdf"}}
	if _, files := (&inputView{}).of(workflow.NodeInput{"main": three, "second": list(7)}); len(files) != 1 || len(files["main"]) != 3 || !files["main"][0].IsZero() || files["main"][1].Metadata()["data"] == nil {
		t.Errorf("the files are %v, want those of the second item at its place", files)
	}
}

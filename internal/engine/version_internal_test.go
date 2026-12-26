package engine

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What a kept workflow is counted as decides how many are kept. Too much only has
// one compiled again; too little fills a small container, wherever its author put
// the text.
func TestAKeptWorkflowIsCountedAsAboutWhatItTakesOrMore(t *testing.T) {
	const steps = 40
	for name, fill := range map[string]func(document *workflow.Document, node *workflow.Node, own string){
		"many small steps": func(_ *workflow.Document, node *workflow.Node, own string) {
			node.Parameters = map[string]any{"assignments": map[string]any{"x": own}}
		},
		"long parameters": func(_ *workflow.Document, node *workflow.Node, own string) {
			node.Parameters = map[string]any{"code": strings.Repeat(own, 2_000)}
		},
		"long step settings": func(_ *workflow.Document, node *workflow.Node, own string) {
			node.Settings = map[string]any{"notes": strings.Repeat(own, 2_000)}
		},
		"many small settings": func(_ *workflow.Document, node *workflow.Node, own string) {
			node.Settings = map[string]any{}
			for index := range 200 {
				node.Settings["setting "+strconv.Itoa(index)] = own + strconv.Itoa(index)
			}
		},
		"many connections": func(document *workflow.Document, node *workflow.Node, own string) {
			for index := range max(0, len(document.Nodes)-1) {
				from := "step " + strconv.Itoa(index)
				document.Connections = append(document.Connections, connect(from, node.ID, own+from))
			}
		},
		"workflow settings": func(document *workflow.Document, _ *workflow.Node, own string) {
			document.Settings[own] = strings.Repeat(own, 2_000)
		},
		"pinned data": func(document *workflow.Document, node *workflow.Node, own string) {
			document.PinData[node.ID] = []workflow.Item{{JSON: map[string]any{"x": strings.Repeat(own, 2_000)}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := node.NewRegistry()
			main := []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}
			for _, definition := range []node.Definition{
				{Type: "test.start", Group: []node.NodeGroup{node.GroupTrigger}, Outputs: main},
				{Type: "test.step", Group: []node.NodeGroup{node.GroupTransform}, Inputs: main, Outputs: main},
			} {
				definition.Version, definition.DisplayName, definition.Category, definition.ExecutorID = workflow.V(1), "Step", "Test", "test"
				if err := catalog.Register(definition); err != nil {
					t.Fatal(err)
				}
			}
			one := func(copy int) fastVersion {
				document := workflow.Document{
					SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "Kept",
					Settings: map[string]any{}, PinData: map[string][]workflow.Item{},
				}
				for index := range steps {
					id := "step " + strconv.Itoa(index)
					step := workflow.Node{ID: id, Name: id, Type: "test.step", TypeVersion: workflow.V(1)}
					if index == 0 {
						step.Type = "test.start"
					} else {
						document.Connections = append(document.Connections, connect("step "+strconv.Itoa(index-1), id, "after "+id))
					}
					fill(&document, &step, "copy "+strconv.Itoa(copy)+" "+id+" ")
					document.Nodes = append(document.Nodes, step)
				}
				ir, err := workflow.CompileAdmittedUnpinned(document, catalog)
				if err != nil {
					t.Fatal(err)
				}
				return newVersion(document, ir, nil)
			}
			counted, took := one(0).bytes, int64(0)
			// The heap is the whole process's: what other tests left goes first,
			// and enough copies are made to stand out from the rest.
			kept := make([]fastVersion, max(8, int(16<<20/counted)))
			before := liveHeap()
			for index := range kept {
				kept[index] = one(index)
			}
			took = (liveHeap() - before) / int64(len(kept))
			runtime.KeepAlive(kept)
			if counted < took*9/10 {
				t.Errorf("counted as %d bytes and takes %d", counted, took)
			}
			t.Logf("counted as %d bytes, takes %d", counted, took)
		})
	}
}

func connect(from, to, id string) workflow.Connection {
	return workflow.Connection{
		ID: id, Kind: workflow.ConnectionMain,
		Source: workflow.Endpoint{NodeID: from, Port: "main"}, Target: workflow.Endpoint{NodeID: to, Port: "main"},
	}
}

func liveHeap() int64 {
	var stats runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&stats)
	return int64(stats.HeapAlloc)
}

// One workflow is kept for all its triggers. A run may be parked if a pause is on
// its own way, not on that of the trigger that ran first.
func TestAPauseCountsForTheTriggerThatLeadsToIt(t *testing.T) {
	kept := newVersion(workflow.Document{}, workflow.IR{
		Nodes: []workflow.IRNode{{ID: "quick"}, {ID: "slow"}, {ID: "wait", Definition: workflow.NodeDefinition{Pauses: true}}},
		Edges: []workflow.IREdge{{Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "slow"}, Target: workflow.Endpoint{NodeID: "wait"}}},
	}, nil)
	if kept.mayPause("quick") || !kept.mayPause("slow") {
		t.Errorf("mayPause: quick %v, slow %v; want only slow", kept.mayPause("quick"), kept.mayPause("slow"))
	}
}

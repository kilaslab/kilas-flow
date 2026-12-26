package engine

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// version is a workflow of so many steps, each with a text of its own.
func version(t *testing.T, steps, text int) fastVersion {
	t.Helper()
	document := workflow.Document{ID: "wf", Name: "Many", Settings: map[string]any{}}
	ir := workflow.IR{WorkflowID: "wf"}
	for index := range steps {
		id := "step " + strconv.Itoa(index)
		own := strings.Repeat("a", text) + id
		document.Nodes = append(document.Nodes, workflow.Node{ID: id, Name: id, Type: "set", Parameters: map[string]any{"assignments": map[string]any{"x": own}}})
		ir.Nodes = append(ir.Nodes, workflow.IRNode{ID: id, Name: id, Type: "set", Parameters: map[string]any{"assignments": map[string]any{"x": own}}})
	}
	return newVersion(document, ir, nil)
}

// What a kept workflow is counted as decides how many are kept, so it has to be
// near what it takes, for one long script as for many small steps.
func TestAKeptWorkflowIsCountedAsWhatItTakes(t *testing.T) {
	for name, shape := range map[string]struct{ steps, text int }{
		"many small steps": {40, 100},
		"long texts":       {25, 40_000},
	} {
		kept := make([]fastVersion, 40)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		counted := int64(0)
		for index := range kept {
			kept[index] = version(t, shape.steps, shape.text)
			counted += kept[index].bytes
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		took := int64(after.HeapAlloc) - int64(before.HeapAlloc)
		if counted < took*2/3 || counted > took*3 {
			t.Errorf("%s: %d bytes counted for %d taken", name, counted, took)
		}
		runtime.KeepAlive(kept)
	}

	pinned := workflow.Document{PinData: map[string][]workflow.Item{"in": {{JSON: map[string]any{"x": strings.Repeat("a", 1<<20)}}}}}
	if got := newVersion(pinned, workflow.IR{}, nil).bytes; got < 1<<20 {
		t.Errorf("a megabyte of pinned data is counted as %d bytes", got)
	}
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

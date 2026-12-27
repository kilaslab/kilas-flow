package engine

import (
	"runtime"
	"strings"
	"testing"
	"weak"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What a node put out is not measured again as the input of the next one, and a list
// with other data is, also where only an item in the middle differs.
func TestWhatOneNodePutsOutIsMeasuredOnce(t *testing.T) {
	list := func() []workflow.Item {
		items := make([]workflow.Item, 100)
		for index := range items {
			items[index].JSON = map[string]any{"text": strings.Repeat("x", 100)}
		}
		return items
	}
	memory, items := &runMemory{}, list()
	size := memory.roomOf(workflow.NodeOutput{items})
	if size != runmemory.Room(items) {
		t.Fatalf("%d bytes, not %d", size, runmemory.Room(items))
	}
	// Nothing changes data that a node put out, so this shows who looks at it again.
	for _, item := range items {
		item.JSON["text"] = ""
	}
	handedOn := append([]workflow.Item(nil), items...)
	handedOn[0].Paired = &workflow.PairedItem{SourceNodeID: "before"}
	if again := memory.inputRoom(workflow.NodeInput{"main": handedOn}); again != size {
		t.Errorf("it was measured again: %d bytes, not %d", again, size)
	}
	other := append([]workflow.Item(nil), items...)
	other[50].JSON = map[string]any{"text": strings.Repeat("y", 1000)}
	if got := memory.roomOf(workflow.NodeOutput{other}); got != runmemory.Room(other) {
		t.Errorf("another list has %d bytes, not %d", got, runmemory.Room(other))
	}
	for range 3 * mostMeasured {
		memory.roomOf(workflow.NodeOutput{list(), nil})
	}
	if len(memory.measured) != mostMeasured {
		t.Errorf("%d lists are kept", len(memory.measured))
	}
}

// A list goes once its step is over. What the run keeps of it is the items' data.
func TestAMeasuredListIsNotKept(t *testing.T) {
	memory := &runMemory{}
	list := func() weak.Pointer[workflow.Item] {
		items := make([]workflow.Item, 1000)
		for index := range items {
			items[index].JSON = map[string]any{"n": index}
		}
		memory.roomOf(workflow.NodeOutput{items})
		return weak.Make(&items[0])
	}()
	runtime.GC()
	if list.Value() != nil {
		t.Error("the run holds the list")
	}
	runtime.KeepAlive(memory)
}

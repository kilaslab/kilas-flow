package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// sharedCheckpoint names each of the pieces of data everywhere a checkpoint can.
func sharedCheckpoint(pieces ...map[string]any) Checkpoint {
	items := func() []workflow.Item {
		items := make([]workflow.Item, len(pieces))
		for index, data := range pieces {
			items[index] = workflow.Item{JSON: data, Paired: &workflow.PairedItem{SourceNodeID: "start", ItemIndex: index}}
		}
		return items
	}
	list := func() []map[string]any { return append([]map[string]any(nil), pieces...) }
	held := func() []any {
		held := make([]any, len(pieces))
		for index, data := range pieces {
			held[index] = map[string]any{"json": data, "pairedItem": map[string]any{"itemIndex": float64(index)}}
		}
		return held
	}
	return Checkpoint{
		SuspendNode: "hold", SuspendAttempt: 1, Mode: "interval", TriggerNodeID: "start", ChatMessage: "hello",
		Input:       workflow.NodeInput{"main": items()},
		Completed:   map[string]workflow.NodeOutput{"start": {items()}, "a": {nil, items()}},
		Runs:        map[string][]workflow.NodeOutput{"start": {{items()}}, "a": {{nil, items()}, {items(), items()}}},
		NodeOutputs: map[string]map[string]any{"Start": pieces[0]},
		NodeItems: map[string]expression.NodeItem{
			"Start": {JSON: pieces[0], Items: list(), ItemOrigins: []string{"x"}, Paired: pieces[len(pieces)/2]},
			"Empty": {},
		},
		NodeState: map[string]map[string]any{"loop": {"iteration": 2.0, "pending": held()}},
		Output:    map[string]workflow.NodeOutput{"end": {items()}},
		Pending:   []PendingNode{{NodeID: "b", Input: workflow.NodeInput{"main": items()}, Back: true}},
		Partial:   &PartialOutput{Input: workflow.NodeInput{"main": items()}, Position: 1, Output: workflow.NodeOutput{items()}},
		Reenter:   json.RawMessage(`{"round":1}`),
	}
}

func largeData(name string) map[string]any {
	return map[string]any{"name": name, "text": strings.Repeat(name+` <"\ é`+"\n", 30<<10), "deep": map[string]any{"list": []any{1.0, "two", nil, map[string]any{"three": true}}}}
}

func TestALargeCheckpointHoldsEachPieceOfDataOnce(t *testing.T) {
	first, second := largeData("first"), largeData("second")
	// The same content in a map of its own, as after a node that changed nothing.
	again := cloneMap(second)
	pieces := []map[string]any{first, second, again, {"id": int64(9007199254740993), "text": first["text"]}, {"id": 1.0}, {}}
	data := 0
	for index, piece := range pieces {
		if index != 2 {
			text, _ := json.Marshal(piece)
			data += len(text)
		}
	}

	raw, err := marshalCheckpoint(sharedCheckpoint(pieces...))
	if err != nil {
		t.Fatalf("marshalCheckpoint() error = %v", err)
	}
	if len(raw) > data+10<<10 {
		t.Errorf("the checkpoint takes %d bytes for %d bytes of data", len(raw), data)
	}
	back, err := unmarshalCheckpoint(raw)
	if err != nil {
		t.Fatalf("unmarshalCheckpoint() error = %v", err)
	}
	if back.Version != checkpointVersionShared {
		t.Errorf("version = %d, want %d", back.Version, checkpointVersionShared)
	}
	want := sharedCheckpoint(pieces...)
	want.Version = back.Version
	if !reflect.DeepEqual(back, want) {
		t.Error("the checkpoint came back as another one")
	}
	head, err := readCheckpointHead(raw)
	if err != nil {
		t.Fatalf("readCheckpointHead() error = %v", err)
	}
	if !reflect.DeepEqual(head.Input, want.Input) || head.ChatMessage != "hello" {
		t.Error("the head of the checkpoint does not hold the input of its wait")
	}
}

// What servers before version 4 read stays what it was: all but large
// checkpoints, and those whose items are all small.
func TestAnyOtherCheckpointIsWrittenAsBefore(t *testing.T) {
	small := make([]map[string]any, 4000)
	for index := range small {
		small[index] = map[string]any{"id": float64(index), "name": "item"}
	}
	for name, pieces := range map[string][]map[string]any{
		"little data": {{"text": strings.Repeat("x", 10<<10)}, {"$shared": 0.0}},
		"small items": small,
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := marshalCheckpoint(sharedCheckpoint(pieces...))
			if err != nil {
				t.Fatalf("marshalCheckpoint() error = %v", err)
			}
			want := sharedCheckpoint(pieces...)
			want.Version = checkpointVersionReenter
			text, _ := json.Marshal(want)
			if !bytes.Equal(raw, text) {
				t.Error("the checkpoint is not the one servers before version 4 read")
			}
			back, err := unmarshalCheckpoint(raw)
			if err != nil {
				t.Fatalf("unmarshalCheckpoint() error = %v", err)
			}
			if !reflect.DeepEqual(back, want) {
				t.Error("the checkpoint came back as another one")
			}
		})
	}
}

// A node's own types count as well: embeddings are lists of numbers, not of
// values, and were taken for eight bytes each.
func TestACheckpointOfEmbeddingsIsALargeOne(t *testing.T) {
	pieces := make([]map[string]any, 200)
	for index := range pieces {
		vector := make([]float64, 1536)
		for at := range vector {
			vector[at] = 1 / float64(index*len(vector)+at+3)
		}
		pieces[index] = map[string]any{"text": "short", "embedding": vector}
	}
	raw, err := marshalCheckpoint(sharedCheckpoint(pieces...))
	if err != nil {
		t.Fatal(err)
	}
	if once, _ := json.Marshal(pieces); !bytes.HasPrefix(raw, []byte(sharedPrefix)) || len(raw) > len(once)*5/4 {
		t.Errorf("the checkpoint takes %d bytes for %d bytes of data", len(raw), len(once))
	}
}

// Data of a run may look like a reference, and must come back as it was.
func TestDataThatLooksLikeAReferenceIsNotOne(t *testing.T) {
	pieces := []map[string]any{
		largeData("large"), {"$shared": 0.0}, {"$shared": 1.0}, {"$shared": 99.0, "more": true}, {"$shared": nil},
		{"json": map[string]any{"$shared": 0.0}}, {"shared": []any{map[string]any{"$shared": 0.0}}},
	}
	raw, err := marshalCheckpoint(sharedCheckpoint(pieces...))
	if err != nil {
		t.Fatalf("marshalCheckpoint() error = %v", err)
	}
	back, err := unmarshalCheckpoint(raw)
	if err != nil {
		t.Fatalf("unmarshalCheckpoint() error = %v", err)
	}
	want := sharedCheckpoint(pieces...)
	want.Version = checkpointVersionShared
	if !reflect.DeepEqual(back, want) {
		t.Error("the checkpoint came back as another one")
	}
}

func TestADamagedLargeCheckpointIsRefused(t *testing.T) {
	written := func(list, input string, version int) string {
		return fmt.Sprintf(`{%s"version":%d,"suspendNode":"hold","input":{"main":[{"json":%s}]},"completed":{}}`, list, version, input)
	}
	const list = `"shared":[{"a":"]}\\\"{"},{"b":2}],`
	if _, err := unmarshalCheckpoint([]byte(written(list, `{"$shared":1}`, 4))); err != nil {
		t.Fatalf("the undamaged one: error = %v", err)
	}
	for name, raw := range map[string]string{
		"a reference past the list":       written(list, `{"$shared":2}`, 4),
		"a negative reference":            written(list, `{"$shared":-1}`, 4),
		"half a reference":                written(list, `{"$shared":0.5}`, 4),
		"a huge reference":                written(list, `{"$shared":1e300}`, 4),
		"a reference that is a text":      written(list, `{"$shared":"0"}`, 4),
		"a reference to nothing":          written(list, `{"$shared":null}`, 4),
		"a reference with more beside it": written(list, `{"$shared":0,"a":1}`, 4),
		"no list":                         written(``, `{"$shared":0}`, 4),
		"an empty list":                   written(`"shared":[],`, `{"a":1}`, 4),
		"a list that does not end":        written(`"shared":[{"a":1},`, `{"$shared":0}`, 4),
		"a list of something else":        written(`"shared":[1,2],`, `{"$shared":0}`, 4),
		"a null in the list":              written(`"shared":[{"a":1},null],`, `{"$shared":1}`, 4),
		"broken data in the list":         written(`"shared":[{"a":x}],`, `{"$shared":0}`, 4),
		"a list in an older version":      written(list, `{"$shared":0}`, 3),
		"a version still to come":         written(list, `{"$shared":0}`, 5),
	} {
		if checkpoint, err := unmarshalCheckpoint([]byte(raw)); err == nil {
			t.Errorf("%s: read as %+v, want it refused", name, checkpoint.Input)
		}
		if head, err := readCheckpointHead([]byte(raw)); err == nil {
			t.Errorf("%s: head read as %+v, want it refused", name, head.Input)
		}
	}

	whole, err := marshalCheckpoint(sharedCheckpoint(largeData("first"), map[string]any{"b": strings.Repeat("b", 100)}))
	if err != nil {
		t.Fatalf("marshalCheckpoint() error = %v", err)
	}
	for cut := 0; cut < len(whole); cut += 1 + min(cut, len(whole)-cut)/40 {
		if _, err := unmarshalCheckpoint(whole[:cut]); err == nil {
			t.Fatalf("the first %d of %d bytes were read as a checkpoint", cut, len(whole))
		}
	}
}

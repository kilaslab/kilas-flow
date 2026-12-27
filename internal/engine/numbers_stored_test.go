package engine

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestAStoredIntegerComesBackAsItWas(t *testing.T) {
	was := map[string]any{
		"id": int64(9007199254740993), "negative": int64(-9007199254740995), "most": int64(math.MaxInt64), "unsigned": uint64(math.MaxUint64),
		"inside": map[string]any{"list": []any{int64(9223372036854775807), 1.0, "9007199254740993"}},
		// Floats, written without a point.
		"nanoseconds": 1.8e18, "large": 1.2345678901234567e20, "even": float64(1 << 53), "small": 42.0, "part": 0.1234567890123456, "none": nil, "yes": true,
	}
	items := []workflow.Item{{JSON: was}}
	checkpoint := Checkpoint{
		SuspendNode: "hold", Input: workflow.NodeInput{"main": items}, Completed: map[string]workflow.NodeOutput{"a": {items}},
		Runs: map[string][]workflow.NodeOutput{"a": {{items}}}, NodeOutputs: map[string]map[string]any{"A": was},
		NodeItems: map[string]expression.NodeItem{}, NodeState: map[string]map[string]any{"loop": {"left": []any{was}}},
		Output: map[string]workflow.NodeOutput{}, Pending: []PendingNode{{NodeID: "b", Input: workflow.NodeInput{"main": items}}},
		Partial: &PartialOutput{Input: workflow.NodeInput{"main": items}, Output: workflow.NodeOutput{items}},
	}
	raw, err := marshalCheckpoint(checkpoint)
	if err != nil {
		t.Fatalf("marshalCheckpoint() error = %v", err)
	}
	back, err := unmarshalCheckpoint(raw)
	if err != nil {
		t.Fatalf("unmarshalCheckpoint() error = %v", err)
	}
	checkpoint.Version = back.Version
	if !reflect.DeepEqual(back, checkpoint) {
		t.Errorf("the checkpoint came back as\n%#v\nwant\n%#v", back.Input, checkpoint.Input)
	}
}

// Where no integer is too large, decodeItems is json.Unmarshal.
func TestDecodeItemsIsUnmarshalForEverythingElse(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		number := math.Float64frombits(random.Uint64())
		if math.IsNaN(number) || math.IsInf(number, 0) {
			continue
		}
		if random.IntN(2) == 0 {
			number = math.Trunc(math.Mod(number, 1e22))
		}
		raw, err := json.Marshal(map[string]any{"n": number, "pad": "1234567890123456"})
		if err != nil {
			t.Fatal(err)
		}
		var got, want any
		if err := decodeItems(raw, &got); err != nil {
			t.Fatalf("decodeItems(%s) error = %v", raw, err)
		}
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("decodeItems(%s) = %#v, want %#v", raw, got, want)
		}
	}
	// The data of an item, and what is no item, with the errors a caller is told.
	for _, raw := range []string{`{"a":[1,"b",null,{"c":1.5}]}`, `{}`, `null`, `[1]`, `"a"`, `1`, ``, `{"a":1`, `{"a":1} {}`, `{"a":1e999}`, `{"a":"\ud83d"}`} {
		var got, want map[string]any
		gotErr, wantErr := decodeItems([]byte(raw), &got), json.Unmarshal([]byte(raw), &want)
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotErr, wantErr) {
			t.Errorf("decodeItems(%s) = %#v, %v, want %#v, %v", raw, got, gotErr, want, wantErr)
		}
	}
	for _, broken := range []string{`{"n":1234567890123456`, `{"n":1234567890123456} {}`, `{"n":1e999,"pad":"1234567890123456"}`, `[1234567890123456]`} {
		var got map[string]any
		if err := decodeItems([]byte(broken), &got); err == nil {
			t.Errorf("decodeItems(%s) = %v, want an error", broken, got)
		}
	}
}

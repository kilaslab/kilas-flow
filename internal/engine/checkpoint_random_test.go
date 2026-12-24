package engine

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Whatever the data is, a checkpoint in the form of version 4 is read as the
// same one in the older form is, and so is its head.
func TestARandomCheckpointReadsTheSameInBothForms(t *testing.T) {
	t.Parallel()
	for seed := range int64(400) {
		checkpoint := randomCheckpoint(rand.New(rand.NewSource(seed)))
		checkpoint.Version = checkpointVersionWithoutPartial
		if checkpoint.Partial != nil {
			checkpoint.Version = checkpointVersionPartial
		}
		if len(checkpoint.Reenter) > 0 {
			checkpoint.Version = checkpointVersionReenter
		}
		plain, err := json.Marshal(checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		want, err := unmarshalCheckpoint(plain)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := marshalCheckpoint(checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		got, err := unmarshalCheckpoint(raw)
		if err != nil || got.Version != checkpointVersionShared || !json.Valid(raw) {
			t.Fatalf("seed %d: version %d, %v", seed, got.Version, err)
		}
		head, err := readCheckpointHead(raw)
		if err != nil || !reflect.DeepEqual(head.Input, got.Input) {
			t.Fatalf("seed %d: its head reads another input, %v", seed, err)
		}
		if got.Version = want.Version; !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: the two forms differ", seed)
		}
	}
}

// odd writes itself as what a reference looks like.
type odd struct{}

func (odd) MarshalJSON() ([]byte, error) { return []byte(`{"$shared":3}`), nil }

var oddKeys = []string{"a", "$shared", "json", "shared", "version", "", "é", "<k>", "\u2028", "\xff", "$SHARED", "$shared ", "input", "id", `q"\`}

func randomValue(r *rand.Rand, depth int) any {
	k := r.Intn(19)
	if depth <= 0 && k < 4 {
		k += 4
	}
	switch k {
	case 0, 1:
		return randomData(r, depth-1)
	case 2, 3:
		l := make([]any, r.Intn(4))
		for i := range l {
			l[i] = randomValue(r, depth-1)
		}
		return l
	case 4:
		return nil
	case 5:
		return r.Intn(2) == 0
	case 6:
		return float64(r.Intn(5))
	case 7:
		return r.NormFloat64() * 1e200
	case 8:
		return int64(9007199254740993) + int64(r.Intn(1000))
	case 9:
		return r.Intn(100)
	case 10:
		return strings.Repeat(`\`, r.Intn(9)) + `"` + strings.Repeat(`\`, r.Intn(9))
	case 11:
		return "}],\"version\":4,{[" + strings.Repeat("é<&>\u2028\x00\xff", r.Intn(20))
	case 12:
		return json.RawMessage(`{"$shared":0}`)
	case 13:
		return odd{}
	case 14:
		return []string{"x", "$shared"}
	case 15:
		return []map[string]any{{"$shared": 1}, {"json": map[string]any{"$shared": 0}}}
	case 16:
		return time.Unix(int64(r.Intn(1e9)), 5)
	case 17:
		return []byte("abc")
	default:
		return strings.Repeat("t", r.Intn(200))
	}
}

func randomData(r *rand.Rand, depth int) map[string]any {
	n := r.Intn(4)
	m := make(map[string]any, n)
	for range n {
		m[oddKeys[r.Intn(len(oddKeys))]] = randomValue(r, depth)
	}
	return m
}

func randomCheckpoint(r *rand.Rand) Checkpoint {
	pool := make([]map[string]any, 1+r.Intn(8))
	for i := range pool {
		pool[i] = randomData(r, 3)
	}
	big := map[string]any{"big": strings.Repeat("b", 256<<10)}
	pool = append(pool, big, map[string]any{}, nil)
	pick := func() map[string]any {
		d := pool[r.Intn(len(pool))]
		if r.Intn(4) == 0 && d != nil {
			d = cloneMap(d)
		}
		return d
	}
	items := func() []workflow.Item {
		if r.Intn(8) == 0 {
			return nil
		}
		out := make([]workflow.Item, r.Intn(4))
		for i := range out {
			out[i].JSON = pick()
			if r.Intn(2) == 0 {
				out[i].Paired = &workflow.PairedItem{SourceNodeID: "$shared", ItemIndex: r.Intn(4)}
			}
			if r.Intn(3) == 0 {
				out[i].Binary = map[string]workflow.BinaryRef{"$shared": {}}
			}
		}
		return out
	}
	in := func() workflow.NodeInput {
		return workflow.NodeInput{"main": items(), "$shared": items(), "json": items()}
	}
	output := func() workflow.NodeOutput { return workflow.NodeOutput{items(), items()} }
	list := func() []map[string]any {
		l := make([]map[string]any, r.Intn(3))
		for i := range l {
			l[i] = pick()
		}
		return l
	}
	c := Checkpoint{SuspendNode: "hold", Mode: "interval", Input: in(),
		Completed:   map[string]workflow.NodeOutput{"$shared": output(), "a": output()},
		Runs:        map[string][]workflow.NodeOutput{"a": {output(), output()}, "json": {}},
		NodeOutputs: map[string]map[string]any{"$shared": pick(), "b": pick()},
		NodeItems:   map[string]expression.NodeItem{"$shared": {JSON: pick(), Items: list(), Paired: pick(), Parameters: pick(), Binary: pick()}, "n": {}},
		NodeState: map[string]map[string]any{"loop": {"iteration": 1.0, "pending": items(), "collected": items()},
			"$shared": {"$shared": 0.0, "x": "json"}},
		Output:      map[string]workflow.NodeOutput{"end": output()},
		Pending:     []PendingNode{{NodeID: "b", Input: in()}},
		ChatMessage: `{"$shared":0}`,
		Page:        json.RawMessage(`{"$shared":0}`),
		StaticData:  json.RawMessage(`{"$shared":0}`),
	}
	if r.Intn(2) == 0 {
		c.Partial = &PartialOutput{Input: in(), Position: 1, Output: output(), Console: json.RawMessage(`{"$shared":0}`)}
	}
	if r.Intn(3) == 0 {
		c.Reenter = json.RawMessage(`{"$shared":0}`)
	}
	c.Input["big"] = []workflow.Item{{JSON: big}}
	return c
}

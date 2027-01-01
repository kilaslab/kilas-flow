package docedit_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/docedit"
)

const noteType = "kilasflow.stickyNote"

// examples are the workflows the repository ships.
func examples(t *testing.T) map[string]docedit.Document {
	t.Helper()
	found := map[string]docedit.Document{}
	for _, folder := range []string{"templates", "workflows"} {
		files, err := filepath.Glob(filepath.Join("..", "..", "examples", folder, "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			document := read(t, raw)
			if inside, ok := document["document"].(map[string]any); ok {
				document = inside
			}
			if document["nodes"] != nil {
				found[filepath.Base(file)] = document
			}
		}
	}
	if len(found) < 20 {
		t.Fatalf("only %d example workflows were found", len(found))
	}
	return found
}

func read(t *testing.T, raw []byte) docedit.Document {
	t.Helper()
	document, err := docedit.Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	return document
}

type box struct {
	name                     string
	left, top, right, bottom float64
}

// boxes are the tiles with their names, without the notes.
func boxes(t *testing.T, document docedit.Document) map[string]box {
	t.Helper()
	found := map[string]box{}
	for _, entry := range document["nodes"].([]any) {
		node := entry.(map[string]any)
		if node["type"] == noteType {
			continue
		}
		position := node["position"].(map[string]any)
		x, err := position["x"].(json.Number).Float64()
		if err != nil {
			t.Fatal(err)
		}
		y, err := position["y"].(json.Number).Float64()
		if err != nil {
			t.Fatal(err)
		}
		found[node["id"].(string)] = box{name: fmt.Sprint(node["name"]), left: x, top: y, right: x + 72, bottom: y + 90}
	}
	return found
}

func checkLayout(t *testing.T, document docedit.Document) {
	t.Helper()
	placed := boxes(t, document)
	for one, left := range placed {
		for other, right := range placed {
			if one < other && left.left < right.right && right.left < left.right && left.top < right.bottom && right.top < left.bottom {
				t.Errorf("%q at %v,%v lies on %q at %v,%v", left.name, left.left, left.top, right.name, right.left, right.top)
			}
		}
	}
}

func TestTidyPutsNoTileOnAnother(t *testing.T) {
	for name, document := range examples(t) {
		t.Run(name, func(t *testing.T) {
			before := clone(t, document)
			docedit.Tidy(document)
			checkLayout(t, document)
			if docedit.Tidy(document) {
				t.Error("a tidy workflow was moved again")
			}
			again := clone(t, before)
			docedit.Tidy(again)
			if !reflect.DeepEqual(again, document) {
				t.Error("the same workflow was laid out in two ways")
			}
			if diff := docedit.Compare(before, document); !diff.Identical && !diff.CosmeticOnly {
				t.Errorf("more than positions changed: %+v", diff)
			}
		})
	}
}

func clone(t *testing.T, document docedit.Document) docedit.Document {
	t.Helper()
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return read(t, raw)
}

// graph builds a workflow of nodes named a, b, c and so on from "a>b" and
// "a:port>b" wires, and "m~a" for m attached under a.
func graph(t *testing.T, nodes int, wires ...[3]string) docedit.Document {
	t.Helper()
	document := map[string]any{"name": "graph", "nodes": []any{}, "connections": []any{}}
	for index := range nodes {
		id := fmt.Sprintf("n%d", index)
		document["nodes"] = append(document["nodes"].([]any), map[string]any{
			"id": id, "name": id, "type": "kilasflow.set", "position": map[string]any{"x": 0, "y": 0},
		})
	}
	for _, wire := range wires {
		kind, port := "main", wire[1]
		if port == "model" {
			kind = "ai_languageModel"
		}
		document["connections"] = append(document["connections"].([]any), map[string]any{
			"kind": kind, "source": map[string]any{"nodeId": wire[0], "port": port}, "target": map[string]any{"nodeId": wire[2], "port": "main"},
		})
	}
	return clone(t, document)
}

func TestTidyReadsFromLeftToRight(t *testing.T) {
	document := graph(t, 9,
		[3]string{"n0", "main", "n1"},
		[3]string{"n1", "false", "n3"}, [3]string{"n1", "true", "n2"},
		[3]string{"n2", "main", "n4"}, [3]string{"n3", "main", "n4"},
		[3]string{"n4", "done", "n6"}, [3]string{"n4", "loop", "n5"}, [3]string{"n5", "main", "n4"},
		[3]string{"n7", "model", "n6"}, [3]string{"n8", "main", "n6"},
	)
	if !docedit.Tidy(document) {
		t.Fatal("nothing moved")
	}
	checkLayout(t, document)
	at := boxes(t, document)
	for _, pair := range [][2]string{{"n0", "n1"}, {"n1", "n2"}, {"n1", "n3"}, {"n2", "n4"}, {"n4", "n5"}, {"n4", "n6"}} {
		if at[pair[0]].right >= at[pair[1]].left {
			t.Errorf("%s leads to %s and stands at %v, %v", pair[0], pair[1], at[pair[0]], at[pair[1]])
		}
	}
	if at["n0"].top != at["n1"].top {
		t.Errorf("a step with one way out is not level with the next: %v, %v", at["n0"], at["n1"])
	}
	if at["n2"].top >= at["n3"].top || at["n6"].top >= at["n5"].top {
		t.Error("the first output does not lead to the upper step")
	}
	if at["n7"].top <= at["n6"].bottom || at["n7"].left != at["n6"].left {
		t.Errorf("the model %v does not hang under its agent %v", at["n7"], at["n6"])
	}
	if at["n8"].left != at["n4"].left {
		t.Errorf("a second start stands at %v, not in the column before what it leads to", at["n8"])
	}
}

func TestTidyTakesANoteAlong(t *testing.T) {
	document := read(t, []byte(`{"name":"n","nodes":[
		{"id":"a","name":"a","type":"kilasflow.set","position":{"x":1000,"y":1000}},
		{"id":"note","name":"note","type":"kilasflow.stickyNote","position":{"x":980,"y":960},"parameters":{"width":300,"height":200}},
		{"id":"b","name":"b","type":"kilasflow.set","position":{"x":1010,"y":1010}},
		{"id":"far","name":"far","type":"kilasflow.stickyNote","position":{"x":-500,"y":-500}}],"connections":[
		{"kind":"main","source":{"nodeId":"a","port":"main"},"target":{"nodeId":"b","port":"main"}}]}`))
	docedit.Tidy(document)
	nodes := document["nodes"].([]any)
	at := func(index int) string { return fmt.Sprint(nodes[index].(map[string]any)["position"]) }
	// b moves by 142 and -10, and the note behind both by half of that.
	if at(0) != "map[x:1000 y:1000]" || at(2) != "map[x:1152 y:1000]" || at(1) != "map[x:1051 y:955]" || at(3) != "map[x:-500 y:-500]" {
		t.Errorf("the steps are at %s and %s, their note at %s, the other note at %s", at(0), at(2), at(1), at(3))
	}
}

// Whatever is joined with what, the layout ends, and lays no tile on another.
func TestTidyOfAnyGraph(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 400 {
		nodes := 1 + random.IntN(40)
		var wires [][3]string
		for range random.IntN(nodes * 2) {
			port := []string{"main", "main", "true", "false", "0", "1", "2", "3", "error", "model", "model"}[random.IntN(11)]
			wires = append(wires, [3]string{fmt.Sprintf("n%d", random.IntN(nodes)), port, fmt.Sprintf("n%d", random.IntN(nodes))})
		}
		document := graph(t, nodes, wires...)
		docedit.Tidy(document)
		if checkLayout(t, document); t.Failed() {
			t.Fatalf("with %v", wires)
		}
	}
}

func BenchmarkTidy(b *testing.B) {
	wires := make([]any, 0, 1000)
	nodes := make([]any, 0, 1000)
	for index := range 1000 {
		nodes = append(nodes, map[string]any{"id": fmt.Sprint(index), "type": "x", "position": map[string]any{}})
		for _, to := range []int{index + 1, index + 7} {
			wires = append(wires, map[string]any{"kind": "main", "source": map[string]any{"nodeId": fmt.Sprint(index), "port": "main"},
				"target": map[string]any{"nodeId": fmt.Sprint(to), "port": "main"}})
		}
	}
	for b.Loop() {
		docedit.Tidy(map[string]any{"nodes": nodes, "connections": wires})
	}
}

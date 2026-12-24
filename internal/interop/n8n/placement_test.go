package n8n_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// n8n grows a tile with many outputs downwards from the corner it saves, and
// KilasFlow grows it both ways from its middle: the middle has to be where the
// author saw it, and to go back to where it came from.
func TestATallTileStaysWhereN8NDrawsIt(t *testing.T) {
	catalog := registry(t)
	rules := func(count int) string {
		rows := make([]string, count)
		for index := range rows {
			rows[index] = fmt.Sprintf(`{"outputKey":"r%d","conditions":{"options":{"version":2},"combinator":"and","conditions":[{"id":"c%d","leftValue":"={{ $json.kind }}","rightValue":"k%d","operator":{"type":"string","operation":"equals"}}]}}`, index, index, index)
		}
		return strings.Join(rows, ",")
	}
	// Two outputs fit n8n's ordinary tile; each one more moves its middle 16 down.
	for _, test := range []struct {
		outputs int
		onError string
		want    float64
	}{{2, "", 400}, {3, "", 416}, {8, "", 496}, {3, `,"onError":"continueErrorOutput"`, 432}} {
		source := fmt.Sprintf(`{"name":"Dense","nodes":[
			{"id":"t","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,400],"parameters":{}},
			{"id":"s","name":"Switch","type":"n8n-nodes-base.switch","typeVersion":3.2,"position":[220,400],"parameters":{"rules":{"values":[%s]},"options":{}}%s}
		],"connections":{"Start":{"main":[[{"node":"Switch","type":"main","index":0}]]}}}`, rules(test.outputs), test.onError)
		imported, err := n8n.Import([]byte(source), catalog)
		if err != nil {
			t.Fatal(err)
		}
		if start, tall := imported.Document.Nodes[0].Position.Y, imported.Document.Nodes[1].Position.Y; start != 400 || tall != test.want {
			t.Errorf("%d outputs%s: the trigger is at %v and the Switch at %v, want 400 and %v", test.outputs, test.onError, start, tall, test.want)
		}
		exported, err := n8n.Export(imported.Document, catalog)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range exported.Document.Nodes {
			if node.Position[1] != 400 {
				t.Errorf("%d outputs%s: %s went back to n8n at %v, want 400", test.outputs, test.onError, node.Name, node.Position)
			}
		}
	}
}

// A node KilasFlow does not have is drawn with the outputs its wires use.
func TestAPlaceholderWithManyOutputsStaysWhereN8NDrawsIt(t *testing.T) {
	branch := `[{"node":"End","type":"main","index":0}]`
	source := fmt.Sprintf(`{"name":"Router","nodes":[
		{"id":"r","name":"Router","type":"n8n-nodes-somebody.router","typeVersion":1,"position":[0,0],"parameters":{}},
		{"id":"e","name":"End","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[220,0],"parameters":{}}
	],"connections":{"Router":{"main":[%s]}}}`, strings.Join([]string{branch, branch, branch, branch, branch, branch}, ","))
	imported, err := n8n.Import([]byte(source), registry(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := imported.Document.Nodes[0].Position.Y; got != 64 {
		t.Errorf("the router is at %v, want 64", got)
	}
	exported, err := n8n.Export(imported.Document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := exported.Document.Nodes[0].Position[1]; got != 0 {
		t.Errorf("the router went back to n8n at %v, want 0", got)
	}
}

// Of the nodes one output feeds, the topmost runs first. Moving the Switch down
// must not put it after one its author drew below its corner.
func TestATallTileKeepsItsTurn(t *testing.T) {
	branch := `[{"node":"End","type":"main","index":0}]`
	source := fmt.Sprintf(`{"name":"Turns","nodes":[
		{"id":"t","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
		{"id":"r","name":"Router","type":"n8n-nodes-somebody.router","typeVersion":1,"position":[220,0],"parameters":{}},
		{"id":"f","name":"Far right","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[660,48],"parameters":{}},
		{"id":"e","name":"End","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[440,10],"parameters":{}}
	],"connections":{
		"Start":{"main":[[{"node":"Router","type":"main","index":0},{"node":"Far right","type":"main","index":0}]]},
		"Router":{"main":[%s]}}}`, strings.Join([]string{branch, branch, branch, branch, branch, branch, branch, branch}, ","))
	imported, err := n8n.Import([]byte(source), registry(t))
	if err != nil {
		t.Fatal(err)
	}
	if router, far := imported.Document.Nodes[1].Position.Y, imported.Document.Nodes[2].Position.Y; router != 47 || far != 48 {
		t.Errorf("the router is at %v and the node after it at %v, want 47 and 48", router, far)
	}

	// Made here and taken to n8n: the way up stops below the node before it.
	document := imported.Document
	document.Nodes[1].Position.Y, document.Nodes[2].Position.Y = 100, 60
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	if router, far := exported.Document.Nodes[1].Position[1], exported.Document.Nodes[2].Position[1]; router != 61 || far != 60 {
		t.Errorf("the router went to n8n at %v after the node at %v, want 61 and 60", router, far)
	}
}

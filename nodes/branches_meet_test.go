package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// meeting runs workflows whose branches meet again. Next to the real nodes it
// has some of its own: mark writes its ID on every item, odd puts out the items
// whose n is odd on yes and the others on no, fail refuses the odd ones, fixed
// puts out one item whose n is 9, down takes one from n, above sends what is over 0 to
// yes and the others to no, and pause suspends the run, which goes on from
// its stored checkpoint.
type meeting struct {
	t         *testing.T
	catalog   *node.Registry
	executors *engine.Registry
	// before has a run go on from a checkpoint as it was written before Ways.
	before bool
}

func newMeeting(t *testing.T) *meeting {
	t.Helper()
	bench := &meeting{t: t, catalog: node.NewRegistry(), executors: engine.NewRegistry()}
	if err := nodes.RegisterAll(bench.catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	if err := nodes.RegisterExecutors(bench.executors, answerToolPolicy(t, ""), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	main := []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}
	own := map[string]engine.ExecutorFunc{
		"test.mark": func(_ context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			output := make([]workflow.Item, 0, len(input["main"]))
			for _, item := range input["main"] {
				fields := map[string]any{"by": ir.ID}
				for key, value := range item.JSON {
					fields[key] = value
				}
				by, _ := item.JSON["by"].(string)
				fields["by"] = strings.TrimPrefix(by+">"+ir.ID, ">")
				output = append(output, workflow.Item{JSON: fields, Paired: item.Paired})
			}
			return workflow.NodeOutput{output}, nil
		},
		"test.odd": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			output := workflow.NodeOutput{{}, {}}
			for _, item := range input["main"] {
				n, _ := item.JSON["n"].(float64)
				port := (int(n) + 1) % 2
				output[port] = append(output[port], item)
			}
			return output, nil
		},
		"test.down": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			output := make([]workflow.Item, 0, len(input["main"]))
			for _, item := range input["main"] {
				n, _ := item.JSON["n"].(float64)
				output = append(output, workflow.Item{JSON: map[string]any{"n": n - 1}, Paired: item.Paired})
			}
			return workflow.NodeOutput{output}, nil
		},
		"test.above": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			output := workflow.NodeOutput{{}, {}}
			for _, item := range input["main"] {
				port := 1
				if n, _ := item.JSON["n"].(float64); n > 0 {
					port = 0
				}
				output[port] = append(output[port], item)
			}
			return output, nil
		},
		"test.fail": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			for _, item := range input["main"] {
				if n, _ := item.JSON["n"].(float64); int(n)%2 == 1 {
					return nil, errors.New("odd")
				}
			}
			return workflow.NodeOutput{input["main"]}, nil
		},
		"test.fixed": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{{JSON: map[string]any{"n": 9.0}}}}, nil
		},
		"test.pause": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return nil, &engine.SuspendError{Mode: engine.WaitModeApproval}
		},
	}
	for id, executor := range own {
		outputs := main
		if id == "test.odd" || id == "test.above" {
			outputs = []workflow.Port{{Name: "yes", Kind: workflow.ConnectionMain}, {Name: "no", Kind: workflow.ConnectionMain}}
		}
		if err := bench.catalog.Register(node.Definition{Type: id, Version: workflow.V(1), DisplayName: id, Category: "Test",
			Group: []node.NodeGroup{node.GroupTransform}, Inputs: main, Outputs: outputs, ExecutorID: id}); err != nil {
			t.Fatalf("Register(%s) error = %v", id, err)
		}
		if err := bench.executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%s) error = %v", id, err)
		}
	}
	return bench
}

// graph is a document of the connections, written "source.port>target.port",
// with main where no port is named. A node is what its ID begins with.
func (bench *meeting) graph(wires ...string) workflow.Document {
	bench.t.Helper()
	kinds := []struct {
		prefix, kind string
		parameters   map[string]any
	}{
		{"start", "kilasflow.manual", nil},
		{"numbers", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "n"}},
		{"loop", nodes.LoopNodeType, nil},
		{"merge", "kilasflow.merge", map[string]any{"mode": nodes.MergeAppend}},
		{"join", "kilasflow.merge", map[string]any{"mode": nodes.MergeCombineAll}},
		{"choose", "kilasflow.merge", map[string]any{"mode": nodes.MergeChooseBranch, "chooseBranch": 1.0}},
		{"compare", nodes.CompareDatasetsNodeType, map[string]any{"mergeByFields": map[string]any{"values": []any{map[string]any{"field1": "n", "field2": "n"}}},
			"options": map[string]any{"skipFields": "by"}}},
		{"odd", "test.odd", nil},
		{"down", "test.down", nil},
		{"above", "test.above", nil},
		{"pause", "test.pause", nil},
		{"fixed", "test.fixed", nil},
		{"fail", "test.fail", nil},
		{"switch", nodes.SwitchNodeType, map[string]any{"rules": []any{numberRule(1), numberRule(2)}, "fallbackOutput": "extra"}},
	}
	document := workflow.Document{ID: "wf-meet", SchemaVersion: workflow.CurrentSchemaVersion, Name: "Branches meet", Settings: map[string]any{}}
	placed := map[string]bool{}
	endpoint := func(text string) workflow.Endpoint {
		id, port, found := strings.Cut(text, ".")
		if !found {
			port = "main"
		}
		if !placed[id] {
			placed[id] = true
			added := plainNode(id, "test.mark", nil)
			for _, kind := range kinds {
				if strings.HasPrefix(id, kind.prefix) {
					added = plainNode(id, kind.kind, kind.parameters)
				}
			}
			if strings.HasPrefix(id, "fail") {
				added.Settings = map[string]any{"onError": "continueErrorOutput"}
			}
			added.Position = workflow.Position{X: float64(len(placed) * 100), Y: float64(len(placed) * 10)}
			document.Nodes = append(document.Nodes, added)
		}
		return workflow.Endpoint{NodeID: id, Port: port}
	}
	for index, wire := range wires {
		source, target, _ := strings.Cut(wire, ">")
		document.Connections = append(document.Connections, workflow.Connection{ID: fmt.Sprintf("c%d", index), Kind: workflow.ConnectionMain,
			Source: endpoint(source), Target: endpoint(target)})
	}
	return document
}

func numberRule(n float64) map[string]any {
	return map[string]any{"conditions": []any{map[string]any{"field": "n", "operator": "equals", "value": n}}}
}

// batches has every loop of the document hand out that many items at a time.
func batches(document workflow.Document, size float64) workflow.Document {
	for index := range document.Nodes {
		if document.Nodes[index].Type == nodes.LoopNodeType {
			document.Nodes[index].Parameters = map[string]any{"batchSize": size}
		}
	}
	return document
}

func switchedOff(document workflow.Document, nodeID string) workflow.Document {
	for index := range document.Nodes {
		if document.Nodes[index].ID == nodeID {
			document.Nodes[index].Disabled = true
		}
	}
	return document
}

// ran is the nodes that ran, in order.
func ran(runs []engine.NodeRun) string {
	var ids []string
	for _, run := range runs {
		if !run.Skipped {
			ids = append(ids, run.NodeID)
		}
	}
	return strings.Join(ids, " ")
}

// run runs the document on the numbers and returns every node that ran, in
// order, with what it put out: "merge[1:a 1:b]". A pause is answered with the
// items it was given.
func (bench *meeting) run(document workflow.Document, numbers ...any) []engine.NodeRun {
	bench.t.Helper()
	ir, err := workflow.Compile(document, bench.catalog)
	if err != nil {
		bench.t.Fatalf("Compile() error = %v", err)
	}
	runner := engine.NewRunner(bench.executors)
	request := func() engine.Request {
		return engine.Request{Input: workflow.Item{JSON: map[string]any{"n": numbers}}, TriggerNodeID: "start"}
	}
	result, err := runner.Run(context.Background(), ir, request())
	runs := result.NodeRuns
	for {
		var suspended *engine.SuspendError
		if !errors.As(err, &suspended) {
			break
		}
		var checkpoint engine.Checkpoint
		if err := json.Unmarshal(suspended.Checkpoint, &checkpoint); err != nil {
			bench.t.Fatalf("decode the checkpoint: %v", err)
		}
		if bench.before {
			checkpoint.Ways = nil
			for index := range checkpoint.Pending {
				checkpoint.Pending[index].From = 0
			}
		}
		request := request()
		request.TriggerNodeID = checkpoint.TriggerNodeID
		result, err = runner.Resume(context.Background(), ir, request, checkpoint, workflow.NodeOutput{checkpoint.Input["main"]})
		runs = append(runs, result.NodeRuns...)
	}
	for _, run := range runs {
		if run.Error != nil && run.ErrorCode != "node.failed" {
			bench.t.Fatalf("%s failed: %v", run.NodeID, run.Error)
		}
	}
	if err != nil {
		bench.t.Fatalf("the run failed: %v", err)
	}
	return runs
}

func written(items []workflow.Item) string {
	texts := make([]string, len(items))
	for index, item := range items {
		by, _ := item.JSON["by"].(string)
		texts[index] = strings.TrimSuffix(fmt.Sprintf("%v:%s", item.JSON["n"], by), ":")
	}
	return "[" + strings.Join(texts, " ") + "]"
}

// outputs is what one output of a node put out, a run at a time.
func outputs(runs []engine.NodeRun, nodeID string, port int) string {
	var texts []string
	for _, run := range runs {
		if run.NodeID == nodeID && !run.Skipped {
			texts = append(texts, written(run.Output[port]))
		}
	}
	return strings.Join(texts, " ")
}

// A branch that is not taken holds nobody up, however long it is.
func TestBranchesMeetWithoutTheArmNotTaken(t *testing.T) {
	bench := newMeeting(t)
	for _, test := range []struct {
		name  string
		wires []string
		node  string
		want  string
	}{
		{"two steps long", []string{"odd.yes>a", "odd.no>b", "b>c", "a>merge.input1", "c>merge.input2", "merge>end"}, "end", "[1:a>end]"},
		{"the first input's", []string{"odd.yes>a", "odd.no>b", "b>c", "c>d", "a>merge.input2", "d>merge.input1", "merge>end"}, "end", "[1:a>end]"},
		{"a Merge that needs both", []string{"odd.yes>a", "odd.no>b", "b>c", "a>choose.input1", "c>choose.input2", "choose>end"}, "end", ""},
		{"an error output", []string{"numbers>fail", "fail>a", "a>b", "fail.error>c", "b>merge.input1", "c>merge.input2", "merge>end"}, "end", "[1:c>end]"},
		{"a Switch", []string{"numbers>switch", "switch.0>a", "switch.1>b", "b>c", "switch.2>d", "d>e", "a>merge1.input1", "c>merge1.input2", "merge1>merge2.input1", "e>merge2.input2", "merge2>end"}, "end", "[1:a>end]"},
		{"a Switch with every arm into one input", []string{"numbers>switch", "switch.0>a", "a>b", "switch.1>c", "c>d", "switch.2>e", "b>merge.input1", "d>merge.input1", "e>merge.input2", "merge>end"}, "end", "[1:a>b>end]"},
		{"nothing for the first of two Merges", []string{"odd.yes>a", "odd.no>b", "b>c", "c>merge1.input1", "b>merge1.input2", "merge1>d", "d>merge2.input1", "a>merge2.input2", "merge2>end"}, "end", "[1:a>end]"},
		{"Compare Datasets", []string{"odd.yes>a", "odd.no>b", "b>c", "a>compare.input1", "c>compare.input2", "compare.onlyInA>end"}, "end", "[1:a>end]"},
		{"behind a node that is off", []string{"odd.yes>a", "odd.no>b", "b>off", "off>c", "a>merge.input1", "c>merge.input2", "merge>end"}, "end", "[1:a>end]"},
		{"a pause before it", []string{"odd.yes>pause", "pause>a", "odd.no>b", "b>c", "a>merge.input1", "c>merge.input2", "merge>end"}, "end", "[1:a>end]"},
		{"a pause after it", []string{"odd.yes>a", "odd.no>b", "b>c", "a>merge1.input1", "c>merge1.input2", "merge1>pause", "pause>merge2.input1", "c>merge2.input2", "merge2>end"}, "end", "[1:a>end]"},
		{"after a loop", []string{"numbers>loop", "loop.loop>a", "a>loop", "loop.done>odd2", "odd2.yes>b", "odd2.no>c", "c>d", "b>merge.input1", "d>merge.input2", "merge>end"}, "end", "[1:a>b>end]"},
		{"one Merge before the other", []string{"odd.yes>a", "odd.no>b", "b>c", "a>merge2.input1", "c>merge2.input2", "merge2>d", "b>e", "e>f",
			"d>merge1.input1", "f>merge1.input2", "a>merge1.input2", "merge1>end"}, "end", "[1:a>d>end 1:a>end]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bench.t = t
			runs := bench.run(switchedOff(bench.graph(append([]string{"start>numbers", "numbers>odd"}, test.wires...)...), "off"), 1.0)
			if got := outputs(runs, test.node, 0); got != test.want {
				t.Errorf("%s put out %s, want %s", test.node, got, test.want)
			}
		})
	}
}

// A node that two branches feed runs once for each, and a Merge behind it gets what
// every one of those runs put out. It got the last one alone, and the items of the
// other branch were gone without a word. A node that a loop went back to still
// gives its last pass.
func TestAMergeGetsEveryBranchThatANodeBeforeItRanFor(t *testing.T) {
	bench := newMeeting(t)
	parts := []string{"odd.yes>a", "odd.no>b", "a>x", "b>x"}
	for _, test := range []struct {
		name  string
		wires []string
		want  string
	}{
		{"right before it", []string{"x>merge.input1", "numbers>merge.input2", "merge>end"}, "[1:a>x>end 3:a>x>end 2:b>x>end 1:end 2:end 3:end]"},
		{"a step further", []string{"x>y", "y>merge.input1", "numbers>merge.input2", "merge>end"}, "[1:a>x>y>end 3:a>x>y>end 2:b>x>y>end 1:end 2:end 3:end]"},
		{"a pause after one of them", []string{"x>y", "y>merge.input1", "numbers>c", "c>pause", "pause>merge.input2", "merge>end"},
			"[1:a>x>y>end 3:a>x>y>end 2:b>x>y>end 1:c>end 2:c>end 3:c>end]"},
		{"a pause in each of them", []string{"x>pause", "pause>y", "y>merge.input1", "numbers>merge.input2", "merge>end"},
			"[1:a>x>y>end 3:a>x>y>end 2:b>x>y>end 1:end 2:end 3:end]"},
		{"one of them from a Merge", []string{"a>merge1.input1", "b>merge1.input2", "merge1>y", "numbers>c", "c>y", "y>merge2.input1", "numbers>merge2.input2", "merge2>end"},
			"[1:c>y>end 2:c>y>end 3:c>y>end 1:a>y>end 3:a>y>end 2:b>y>end 1:end 2:end 3:end]"},
		{"a loop that both start", []string{"x>loop", "loop.loop>c", "c>loop", "loop.done>y", "y>merge.input1", "numbers>merge.input2", "merge>end"},
			"[1:a>x>c>y>end 3:a>x>c>y>end 2:b>x>c>y>end 1:end 2:end 3:end]"},
		{"Compare Datasets", []string{"x>compare.input1", "numbers>odd2", "odd2.yes>compare.input2", "compare.onlyInA>end"}, "[2:b>x>end]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bench.t = t
			document := bench.graph(append(append([]string{"start>numbers", "numbers>odd"}, parts...), test.wires...)...)
			if got := outputs(bench.run(document, 1.0, 2.0, 3.0), "end", 0); got != test.want {
				t.Errorf("the node after put out %s, want %s", got, test.want)
			}
		})
	}
	// Every batch of a loop has its own, and after the loop it is the last one's.
	for _, test := range []struct {
		name  string
		wires []string
		want  string
	}{
		{"in the loop", []string{"x>merge.input1", "loop.loop>merge.input2", "merge>loop", "loop.done>end"},
			"[1:a>x>end 2:b>x>end 1:end 2:end 3:a>x>end 4:b>x>end 3:end 4:end]"},
		{"after the loop", []string{"x>loop", "x>merge.input1", "loop.done>c", "c>merge.input2", "merge>end"},
			"[3:a>x>end 4:b>x>end 1:a>x>c>end 2:b>x>c>end 3:a>x>c>end 4:b>x>c>end]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bench.t = t
			document := batches(bench.graph(append(append([]string{"start>numbers", "numbers>loop", "loop.loop>odd"}, parts...), test.wires...)...), 2)
			if got := outputs(bench.run(document, 1.0, 2.0, 3.0, 4.0), "end", 0); got != test.want {
				t.Errorf("the node after put out %s, want %s", got, test.want)
			}
		})
	}
}

// A run that waited while the server was updated has no ways in its checkpoint. It ends as
// it would have before, and does not give a Merge anything twice: here, what is gone
// back to until it is done.
func TestARunParkedBeforeTheUpdateEndsAsItWouldHave(t *testing.T) {
	bench := newMeeting(t)
	bench.before = true
	document := bench.graph("start>numbers", "numbers>down", "down>above", "above.yes>pause", "pause>down", "above.no>ready", "ready>merge.input1", "numbers>merge.input2", "merge>end")
	if got, want := outputs(bench.run(document, 1.0, 2.0, 3.0), "merge", 0), "[0:ready 1 2 3]"; got != want {
		t.Errorf("the Merge put out %s, want %s", got, want)
	}
}

// However branches part and meet, every item reaches the end once by every way that
// leads there. The cases above are single shapes; this draws them.
func TestNoItemIsLostOnItsWayToAMerge(t *testing.T) {
	bench := newMeeting(t)
	for seed := range uint64(300) {
		draw := rand.New(rand.NewPCG(seed, 7))
		// What has come out of each port so far: every item with the nodes it went through.
		arrived := map[string][]string{"numbers": {"1", "2", "3"}}
		ports, wires := []string{"numbers"}, []string{"start>numbers"}
		into := func(target string, most int) (items []string) {
			for _, at := range draw.Perm(len(ports))[:min(len(ports), 1+draw.IntN(most))] {
				wires = append(wires, ports[at]+">"+target)
				items = append(items, arrived[ports[at]]...)
			}
			return items
		}
		through := func(id string, items []string) []string {
			marked := make([]string, 0, len(items))
			for _, item := range items {
				separator := ">"
				if !strings.Contains(item, ":") {
					separator = ":"
				}
				marked = append(marked, item+separator+id)
			}
			return marked
		}
		for step := range 9 {
			switch kind := draw.IntN(5); {
			case kind == 0:
				id := fmt.Sprintf("odd%d", step)
				for _, item := range into(id, 1) {
					port := id + ".no"
					if item[0] != '2' {
						port = id + ".yes"
					}
					arrived[port] = append(arrived[port], item)
				}
				ports = append(ports, id+".yes", id+".no")
			case kind == 1 && len(ports) > 1:
				id := fmt.Sprintf("merge%d", step)
				arrived[id] = append(into(id+".input1", 2), into(id+".input2", 2)...)
				ports = append(ports, id)
			default:
				id := string(rune('a' + step))
				arrived[id] = through(id, into(id, 2))
				ports = append(ports, id)
			}
		}
		last := append(into("merge.input1", 3), into("merge.input2", 3)...)
		wires = append(wires, "merge>end")
		want := through("end", last)
		var got []string
		for _, run := range bench.run(bench.graph(wires...), 1.0, 2.0, 3.0) {
			if run.NodeID == "end" {
				for _, item := range run.Output[0] {
					got = append(got, fmt.Sprintf("%v:%v", item.JSON["n"], item.JSON["by"]))
				}
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("seed %d: the end got %d items, want %d\n%v\n%v\nof %v", seed, len(got), len(want), got, want, wires)
		}
	}
}

// Of several Merges that wait, the one that leads to the others runs first, also
// over a step that leads to both.
func TestAMergeWaitsForTheOneBeforeIt(t *testing.T) {
	bench := newMeeting(t)
	runs := bench.run(bench.graph("start>numbers", "numbers>merge1.input1", "numbers>a", "a>merge1.input2", "merge1>b", "b>c", "b>merge2.input1",
		"numbers>merge2.input2", "merge2>c", "c>x", "numbers>x", "x>merge.input1", "numbers>merge.input2", "merge>end"), 1.0)
	if got, want := ran(runs), "start numbers a x merge1 b c x merge2 c x merge end"; got != want {
		t.Errorf("ran %s, want %s", got, want)
	}
	if got, want := outputs(runs, "merge2", 0), "[1:b 1:a>b 1]"; got != want {
		t.Errorf("the second Merge put out %s, want %s", got, want)
	}
}

// Switched off, a Merge passes its first input on, as every node does.
func TestBranchesMeetInAMergeThatIsSwitchedOff(t *testing.T) {
	bench := newMeeting(t)
	for _, test := range []struct {
		wires []string
		off   string
		want  string
	}{
		{[]string{"numbers>a", "numbers>b", "a>merge.input1", "b>merge.input2", "merge>end"}, "merge", "[1:a>end]"},
		{[]string{"numbers>odd", "odd.yes>choose.input1", "odd.no>choose.input2", "choose>end"}, "choose", "[1:end]"},
		{[]string{"numbers>odd", "odd.yes>a", "odd.no>b", "b>c", "a>merge.input1", "c>merge.input2", "merge>end"}, "merge", "[1:a>end]"},
	} {
		document := switchedOff(bench.graph(append([]string{"start>numbers"}, test.wires...)...), test.off)
		if got := outputs(bench.run(document, 1.0), "end", 0); got != test.want {
			t.Errorf("%v: the node after put out %s, want %s", test.wires, got, test.want)
		}
	}
}

// A Merge does not start a loop again that is over, nor does it take what is
// there for the whole when a loop before it stopped halfway.
func TestAMergeStartsNoLoopAgain(t *testing.T) {
	bench := newMeeting(t)
	for _, test := range []struct {
		name  string
		wires []string
		want  string
	}{
		{"it never had what it needs", []string{"loop.loop>odd", "odd.yes>loop", "odd.no>loop", "odd.yes>merge.input1", "odd.no>x", "x>y", "y>merge.input2",
			"merge>loop", "loop.done>end"}, "[1:end 1:end 3:end 3:end]"},
		{"it is switched off", []string{"loop.loop>a", "loop.loop>b", "a>off.input1", "b>off.input2", "off>loop", "b>loop", "loop.done>end"}, "[1:b>end 1:a>end 3:b>end 3:a>end]"},
		{"the loop before it stopped", []string{"loop.loop>odd", "odd.no>loop", "loop.done>x", "x>merge.input1", "numbers>y", "y>merge.input2", "merge>end"}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			bench.t = t
			document := bench.graph(append([]string{"start>numbers", "numbers>loop"}, test.wires...)...)
			for index := range document.Nodes {
				if document.Nodes[index].ID == "off" {
					document.Nodes[index].Type, document.Nodes[index].Parameters = "kilasflow.merge", map[string]any{"mode": nodes.MergeAppend}
				}
			}
			if got := outputs(bench.run(switchedOff(document, "off"), 1.0, 3.0), "end", 0); got != test.want {
				t.Errorf("end put out %s, want %s", got, test.want)
			}
		})
	}
}

// A transaction on the way back from a Merge saves once for the batch, before the
// loop goes on.
func TestAMergeBeforeATransactionInALoop(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		one := plainNode("if", "kilasflow.if", map[string]any{"conditions": []any{map[string]any{"field": "n", "operator": "equals", "value": 1.0}}})
		document := wired([]workflow.Node{trigger, plainNode("loop", nodes.LoopNodeType, nil), one, plainNode("a", nodes.NoOpNodeType, nil),
			plainNode("b", nodes.NoOpNodeType, nil), plainNode("c", nodes.NoOpNodeType, nil), plainNode("merge", "kilasflow.merge", map[string]any{"mode": nodes.MergeAppend}),
			bench.transaction(nil), bench.execute("take", "UPDATE tx_accounts SET balance = 70 WHERE id = 1"), plainNode("end", nodes.NoOpNodeType, nil)},
			"start>loop", "loop.loop>if", "if.true>a", "if.false>b", "b>c", "a>merge", "c>merge", "merge>tx", "tx.loop>take", "take>tx", "tx.done>loop",
			"a>loop", "c>loop", "loop.done>end")
		for index := range document.Connections {
			if target := &document.Connections[index].Target; target.NodeID == "merge" {
				target.Port = map[string]string{"a": "input1", "c": "input2"}[document.Connections[index].Source.NodeID]
			}
		}
		result, err := bench.run(context.Background(), document, map[string]any{"n": 1.0})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got, want := ran(result.NodeRuns), "start loop if a merge tx take tx loop end"; got != want {
			t.Errorf("the nodes that ran are %s, want %s", got, want)
		}
		if got := bench.balances(); got != "1:70 2:0" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// Branches that meet in a transaction do so before it is saved, whichever arm
// was not taken.
func TestBranchesMeetInATransaction(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		odd := plainNode("if", "kilasflow.if", map[string]any{"conditions": []any{map[string]any{"field": "n", "operator": "equals", "value": 1.0}}})
		document := wired([]workflow.Node{trigger, bench.transaction(nil), odd,
			bench.execute("take", "UPDATE tx_accounts SET balance = 70 WHERE id = 1"), bench.execute("other", "UPDATE tx_accounts SET balance = 0 WHERE id = 1"),
			plainNode("more", nodes.NoOpNodeType, nil), plainNode("merge", "kilasflow.merge", map[string]any{"mode": nodes.MergeAppend}),
			bench.execute("give", "UPDATE tx_accounts SET balance = 30 WHERE id = 2"), plainNode("after", nodes.NoOpNodeType, nil)},
			"start>tx", "tx.loop>if", "if.true>take", "if.false>other", "other>more", "take>merge", "more>merge", "merge>give", "give>tx", "tx.done>after")
		for index := range document.Connections {
			if target := &document.Connections[index].Target; target.NodeID == "merge" {
				target.Port = map[string]string{"take": "input1", "more": "input2"}[document.Connections[index].Source.NodeID]
			}
		}
		result, err := bench.run(context.Background(), document, map[string]any{"n": 1.0})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got, want := ran(result.NodeRuns), "start tx if take merge give tx after"; got != want {
			t.Errorf("the nodes that ran are %s, want %s", got, want)
		}
		if got := bench.balances(); got != "1:70 2:30" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// A loop among the steps of a transaction gives its Merge what comes from beside
// it in every batch, and a transaction in a loop runs all its steps in every
// batch, one that does not lead back to it among them.
func TestTransactionsAndLoopsWithAMerge(t *testing.T) {
	ports := func(document workflow.Document) workflow.Document {
		inputs := map[string]int{}
		for index := range document.Connections {
			if target := &document.Connections[index].Target; strings.HasPrefix(target.NodeID, "merge") {
				inputs[target.NodeID]++
				target.Port = fmt.Sprintf("input%d", inputs[target.NodeID])
			}
		}
		return document
	}
	merge := func(id string) workflow.Node {
		return plainNode(id, "kilasflow.merge", map[string]any{"mode": nodes.MergeAppend})
	}
	list := plainNode("list", nodes.JSCodeNodeType, map[string]any{"jsCode": "return [1, 2, 3].map((n) => ({ json: { n } }));"})
	step := func(id string) workflow.Node { return plainNode(id, nodes.NoOpNodeType, nil) }
	loop := plainNode("loop", nodes.LoopNodeType, map[string]any{"batchSize": 1.0})
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		add := bench.execute("add", "UPDATE tx_accounts SET balance = balance + 1 WHERE id = 2")
		result, err := bench.run(context.Background(), ports(wired([]workflow.Node{trigger, bench.transaction(nil), list, step("beside"), loop, merge("merge"), add, step("end")},
			"start>tx", "tx.loop>list", "tx.loop>beside", "list>loop", "loop.loop>merge", "beside>merge", "merge>add", "add>loop", "loop.done>tx", "tx.done>end")))
		if err != nil {
			t.Fatalf("a loop in a transaction: Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:6" {
			t.Errorf("a loop in a transaction: %s\nthe balances are %s, want two items added in each of 3 batches", ran(result.NodeRuns), got)
		}

		result, err = bench.run(context.Background(), ports(wired([]workflow.Node{trigger, bench.transaction(nil), step("a"), step("b"), merge("merge1"), merge("merge2"), step("end")},
			"start>tx", "tx.loop>a", "tx.loop>b", "a>merge1", "b>merge1", "merge1>merge2", "b>merge2", "merge2>tx", "tx.done>end")))
		if err != nil {
			t.Fatalf("two Merges in a row in a transaction: Run() error = %v", err)
		}
		if got, want := ran(result.NodeRuns), "start tx a b merge1 merge2 tx end"; got != want {
			t.Errorf("two Merges in a row in a transaction: %s ran, want %s", got, want)
		}

		odd := plainNode("if", "kilasflow.if", map[string]any{"conditions": []any{map[string]any{"field": "n", "operator": "equals", "value": 2.0}}})
		result, err = bench.run(context.Background(), ports(wired([]workflow.Node{trigger, list, loop, bench.transaction(nil), step("a"), odd, step("b"), step("c"), merge("merge"), add, step("end")},
			"start>list", "list>loop", "loop.loop>tx", "tx.loop>a", "a>tx", "a>if", "if.true>b", "b>c", "a>merge", "c>merge", "merge>add", "tx.done>loop", "loop.done>end")))
		if err != nil {
			t.Fatalf("a transaction in a loop: Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:10" {
			t.Errorf("a transaction in a loop: %s\nthe balances are %s, want one, two and one item added", ran(result.NodeRuns), got)
		}
	})
}

// Many workflows of branches that part and meet, each checked against what its
// connections say: a step runs once if anything reaches it, on all that does.
func TestBranchesThatPartAndMeetRunWhatTheyReach(t *testing.T) {
	bench := newMeeting(t)
	for seed := range uint64(1500) {
		random := rand.New(rand.NewPCG(seed, 11))
		wires := []string{"start>numbers"}
		// open is the outputs nothing is connected to yet, and what each puts out.
		type end struct {
			port  string
			items []string
		}
		open := []end{{"numbers", []string{"1:", "2:", "3:"}}}
		want := map[string]string{}
		take := func() end {
			index := random.IntN(len(open))
			taken := open[index]
			if random.IntN(4) > 0 || len(open) == 1 && random.IntN(2) == 0 {
				open = slices.Delete(open, index, index+1)
			}
			return taken
		}
		for step := 0; step < 4+random.IntN(12) && len(open) > 0; step++ {
			kind := random.IntN(6)
			id := fmt.Sprintf("%s%d", []string{"m", "m", "odd", "pause", "merge", "merge"}[kind], step)
			// Named so that the order of their IDs is not the order they run in.
			if random.IntN(2) == 0 && kind < 2 {
				id = "a" + id
			}
			first := take()
			switch kind {
			case 0, 1:
				wires = append(wires, first.port+">"+id)
				var items []string
				for _, item := range first.items {
					items = append(items, strings.Replace(item+">"+id, ":>", ":", 1))
				}
				open, want[id] = append(open, end{id, items}), strings.Join(items, " ")
			case 2:
				wires = append(wires, first.port+">"+id)
				var yes, no []string
				for _, item := range first.items {
					if item[0] == '2' {
						no = append(no, item)
					} else {
						yes = append(yes, item)
					}
				}
				open = append(open, end{id + ".yes", yes}, end{id + ".no", no})
			case 3:
				wires = append(wires, first.port+">"+id)
				open = append(open, end{id, first.items})
			default:
				if len(open) == 0 {
					continue
				}
				id = fmt.Sprintf("merge%d", 99-step)
				second := take()
				wires = append(wires, first.port+">"+id+".input1", second.port+">"+id+".input2")
				items := append(slices.Clone(first.items), second.items...)
				open, want[id] = append(open, end{id, items}), strings.Join(items, " ")
			}
		}
		runs := bench.run(bench.graph(wires...), 1.0, 2.0, 3.0)
		for id, items := range want {
			expected := "[" + strings.TrimSuffix(strings.ReplaceAll(items, ": ", " "), ":") + "]"
			if items == "" {
				expected = ""
			}
			if got := outputs(runs, id, 0); got != expected {
				t.Fatalf("seed %d, %s: %s put out %s, want %s", seed, strings.Join(wires, " "), id, got, expected)
			}
		}
	}
}

func TestBranchesMeetOnceForEveryBatch(t *testing.T) {
	bench := newMeeting(t)
	list := []string{"start>numbers", "numbers>loop"}
	for _, test := range []struct {
		name  string
		wires []string
		// want is what the nodes put out, by node ID.
		want map[string]string
	}{
		{"two branches", []string{"loop.loop>a", "loop.loop>b", "a>merge.input1", "b>merge.input2", "merge>loop", "loop.done>end"},
			map[string]string{"merge": "[1:a 1:b] [2:a 2:b] [3:a 3:b]", "end": "[1:a>end 1:b>end 2:a>end 2:b>end 3:a>end 3:b>end]"}},
		{"the batch itself and a branch", []string{"loop.loop>merge.input1", "loop.loop>a", "a>merge.input2", "merge>loop", "loop.done>end"},
			map[string]string{"merge": "[1 1:a] [2 2:a] [3 3:a]", "end": "[1:end 1:a>end 2:end 2:a>end 3:end 3:a>end]"}},
		{"the arms of an IF, one of them longer", []string{"loop.loop>odd", "odd.yes>a", "odd.no>b", "b>c", "a>merge.input1", "c>merge.input2", "merge>loop", "loop.done>end"},
			map[string]string{"merge": "[1:a] [2:b>c] [3:a]", "end": "[1:a>end 2:b>c>end 3:a>end]"}},
		{"two in a row", []string{"loop.loop>a", "loop.loop>b", "loop.loop>c", "a>merge2.input1", "b>merge2.input2", "merge2>merge1.input1", "c>merge1.input2", "merge1>loop", "loop.done>end"},
			map[string]string{"merge1": "[1:a 1:b 1:c] [2:a 2:b 2:c] [3:a 3:b 3:c]"}},
		{"beside the way back", []string{"loop.loop>a", "a>loop", "a>b", "a>c", "b>merge.input1", "c>merge.input2", "merge>sent", "loop.done>end"},
			map[string]string{"sent": "[1:a>b>sent 1:a>c>sent] [2:a>b>sent 2:a>c>sent] [3:a>b>sent 3:a>c>sent]", "end": "[1:a>end 2:a>end 3:a>end]"}},
		{"beside the way back, with an arm not taken", []string{"loop.loop>a", "a>loop", "a>odd", "odd.yes>b", "odd.no>c", "c>d", "b>merge.input1", "d>merge.input2", "merge>sent"},
			map[string]string{"sent": "[1:a>b>sent] [2:a>c>d>sent] [3:a>b>sent]"}},
		{"Compare Datasets", []string{"loop.loop>a", "loop.loop>odd", "a>compare.input1", "odd.yes>compare.input2", "compare.same>back", "compare.onlyInA>back", "back>loop", "loop.done>end"},
			map[string]string{"back": "[1:a>back] [2:a>back] [3:a>back]"}},
		{"an error output", []string{"loop.loop>fail", "fail>a", "fail.error>b", "b>c", "a>merge.input1", "c>merge.input2", "merge>loop", "loop.done>end"},
			map[string]string{"end": "[1:b>c>end 2:a>end 3:b>c>end]"}},
		{"a Switch", []string{"loop.loop>switch", "switch.0>a", "switch.1>b", "switch.2>c", "a>merge1.input1", "b>merge1.input2", "merge1>merge2.input1", "c>merge2.input2", "merge2>loop", "loop.done>end"},
			map[string]string{"merge2": "[1:a] [2:b] [3:c]", "end": "[1:a>end 2:b>end 3:c>end]"}},
		{"a pause in one branch", []string{"loop.loop>a", "loop.loop>pause", "pause>b", "a>merge.input1", "b>merge.input2", "merge>loop", "loop.done>end"},
			map[string]string{"merge": "[1:a 1:b] [2:a 2:b] [3:a 3:b]", "end": "[1:a>end 1:b>end 2:a>end 2:b>end 3:a>end 3:b>end]"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			bench.t = t
			runs := bench.run(bench.graph(append(slices.Clone(list), test.wires...)...), 1.0, 2.0, 3.0)
			for nodeID, want := range test.want {
				if got := outputs(runs, nodeID, 0); got != want {
					t.Errorf("%s put out %s, want %s", nodeID, got, want)
				}
			}
		})
	}
}

// What comes from outside the loop is there for every batch, and a node after
// the loop waits for its end.
func TestABranchFromOutsideTheLoop(t *testing.T) {
	bench := newMeeting(t)
	t.Run("into the loop", func(t *testing.T) {
		runs := bench.run(bench.graph("start>settings", "start>numbers", "numbers>loop", "loop.loop>a", "a>join.input1", "settings>join.input2",
			"join>loop", "loop.done>end"), 1.0, 2.0, 3.0)
		if got := len(slices.DeleteFunc(slices.Clone(runs), func(run engine.NodeRun) bool { return run.NodeID != "join" || run.Skipped })); got != 3 {
			t.Errorf("the Merge ran %d times for 3 batches", got)
		}
		if got := strings.Count(outputs(runs, "end", 0), ":"); got != 3 {
			t.Errorf("the loop put out %s", outputs(runs, "end", 0))
		}
	})
	t.Run("into the loop, for a batch with nothing left", func(t *testing.T) {
		runs := bench.run(bench.graph("start>numbers", "numbers>loop", "numbers>z", "loop.loop>a", "a>loop", "a>odd", "odd.yes>b", "z>merge.input2", "b>merge.input1", "merge>sent"),
			1.0, 2.0, 3.0)
		if got, want := outputs(runs, "merge", 0), "[1:a>b 1:z 2:z 3:z] [3:a>b 1:z 2:z 3:z]"; got != want {
			t.Errorf("the Merge put out %s, want %s", got, want)
		}
	})
	t.Run("into the loop, joined before it", func(t *testing.T) {
		runs := bench.run(bench.graph("start>numbers", "numbers>loop", "start>fixed1", "start>fixed2", "fixed1>merge1.input1", "fixed2>merge1.input2",
			"loop.loop>a", "a>loop", "a>merge2.input1", "merge1>merge2.input2", "merge2>sent"), 1.0, 2.0)
		if got, want := outputs(runs, "merge2", 0), "[1:a 9 9] [2:a 9 9]"; got != want {
			t.Errorf("the Merge put out %s, want %s", got, want)
		}
	})
	t.Run("into the loop, to a step of its body", func(t *testing.T) {
		for _, wires := range [][]string{
			{"start>numbers", "start>fixed", "numbers>loop", "fixed>x"},
			{"start>fixed", "fixed>x", "start>numbers", "numbers>loop"},
		} {
			runs := bench.run(bench.graph(append(wires, "loop.loop>a", "loop.loop>odd", "odd.no>x", "a>merge.input1", "x>merge.input2", "merge>loop")...), 1.0, 2.0, 3.0)
			if got, want := outputs(runs, "merge", 0), "[1:a 9:x] [2:a 2:x] [3:a]"; got != want {
				t.Errorf("the Merge put out %s, want %s", got, want)
			}
		}
	})
	t.Run("beside a loop that had nothing for it", func(t *testing.T) {
		wires := []string{"start>numbers", "numbers>loop", "numbers>merge.input1", "loop.loop>odd", "loop.loop>a", "a>loop", "odd.yes>merge.input2", "merge>report"}
		runs := bench.run(bench.graph(wires...), 2.0, 4.0)
		if got, want := outputs(runs, "report", 0), "[2:report 4:report]"; got != want {
			t.Errorf("the report put out %s, want %s", got, want)
		}
	})
	t.Run("two loops beside each other", func(t *testing.T) {
		runs := bench.run(bench.graph("start>numbers", "numbers>odd", "odd.yes>loop1", "odd.no>loop2", "loop1.loop>a", "a>loop1", "loop2.loop>b", "b>loop2",
			"a>merge.input1", "b>merge.input2", "merge>sent"), 1.0, 2.0, 3.0)
		if got, want := outputs(runs, "merge", 0), "[1:a] [3:a] [2:b]"; got != want {
			t.Errorf("the Merge put out %s, want %s", got, want)
		}
	})
	t.Run("after the loop", func(t *testing.T) {
		runs := bench.run(bench.graph("start>numbers", "numbers>loop", "numbers>z", "loop.loop>a", "loop.loop>b", "a>merge1.input1", "b>merge1.input2",
			"merge1>loop", "loop.done>merge2.input1", "z>merge2.input2", "merge2>end"), 1.0, 2.0)
		if got, want := outputs(runs, "merge2", 0), "[1:a 1:b 2:a 2:b 1:z 2:z]"; got != want {
			t.Errorf("the Merge after the loop put out %s, want %s", got, want)
		}
	})
	t.Run("after the loop, with a step of its body", func(t *testing.T) {
		runs := bench.run(bench.graph("start>numbers", "numbers>loop", "loop.loop>a", "loop.loop>b", "a>merge1.input1", "b>merge1.input2",
			"merge1>loop", "loop.done>merge2.input1", "a>merge2.input2", "merge2>end"), 1.0, 2.0)
		if got, want := outputs(runs, "merge2", 0), "[1:a 1:b 2:a 2:b 2:a]"; got != want {
			t.Errorf("the Merge after the loop put out %s, want %s", got, want)
		}
	})
}

// Shapes in which a loop used to go on for ever, to stop early or to lose a
// batch.
func TestALoopWithAMergeEndsAsItShould(t *testing.T) {
	bench := newMeeting(t)
	for _, test := range []struct {
		name    string
		wires   []string
		numbers []any
		batch   float64
		// want is what the nodes put out, by node ID.
		want map[string]string
	}{
		{"a loop that starts after a Merge in another", []string{"numbers>loop", "loop.loop>merge.input1", "start>settings", "settings>merge.input2", "merge>loop1", "loop1.loop>a", "a>odd",
			"odd.yes>loop1", "odd.no>loop", "loop1.done>loop", "loop.done>end"}, []any{1.0, 3.0}, 1,
			map[string]string{"merge": "[1 [1 3]:settings] [3 [1 3]:settings]"}},
		{"a choice of branches without the one chosen", []string{"numbers>loop", "loop.loop>odd", "odd.yes>choose.input1", "loop.loop>choose.input2", "choose>send", "loop.loop>loop", "loop.done>end"},
			[]any{2.0, 4.0}, 1, map[string]string{"send": "", "end": "[2:end 4:end]"}},
		{"the only way back of a loop, beside a loop in it", []string{"numbers>loop1", "loop1.loop>lines", "lines>loop2", "lines>merge.input1", "loop2.loop>odd", "loop2.loop>a", "a>loop2",
			"odd.yes>merge.input2", "merge>loop1", "loop1.done>end"}, []any{2.0, 4.0}, 1, map[string]string{"merge": "[2:lines] [4:lines]", "end": "[2:lines>end 4:lines>end]"}},
		{"a loop entered from two places", []string{"numbers>odd", "odd.yes>x", "x>loop", "odd.no>y", "y>loop", "loop.loop>a", "loop.loop>b", "a>merge.input1", "b>merge.input2", "merge>loop", "loop.done>end"},
			[]any{1.0, 2.0, 3.0}, 1, map[string]string{"merge": "[1:x>a 1:x>b] [3:x>a 3:x>b] [2:y>a 2:y>b]", "end": "[1:x>a>end 1:x>b>end 3:x>a>end 3:x>b>end] [2:y>a>end 2:y>b>end]"}},
		{"two ways out of a loop in it, and a branch from outside both", []string{"numbers>loop", "start>fixed1", "loop.loop>loop2", "loop2.loop>merge.input1", "fixed1>merge.input2", "merge>odd",
			"odd.no>loop2", "odd.yes>loop", "loop2.done>loop", "loop.done>end"}, []any{2.0, 4.0}, 1, map[string]string{"merge": "[2 9] [4 9]"}},
		{"that waits for the end of a loop beside it", []string{"numbers>loop1", "numbers>loop2", "loop1.loop>a", "loop1.loop>b", "a>merge1.input1", "b>merge1.input2", "merge1>loop1",
			"loop2.loop>merge2.input1", "loop1.done>merge2.input2", "loop2.loop>y", "y>loop2"}, []any{1.0, 2.0}, 1,
			map[string]string{"merge2": "[1 1:a 1:b 2:a 2:b] [2 1:a 1:b 2:a 2:b]"}},
		{"that waits for the end of a loop after it", []string{"numbers>loop2", "numbers>loop1", "loop1.loop>a", "loop1.loop>b", "a>merge1.input1", "b>merge1.input2", "merge1>loop1",
			"loop2.loop>merge2.input1", "loop1.done>merge2.input2", "loop2.loop>y", "y>loop2"}, []any{1.0, 2.0}, 1,
			map[string]string{"merge2": "[1 1:a 1:b 2:a 2:b] [2 1:a 1:b 2:a 2:b]"}},
		{"two Merges that no batch had anything for, before a third", []string{"numbers>loop", "numbers>z", "loop.loop>x", "x>loop", "loop.loop>odd", "odd.no>merge1.input1", "z>merge1.input2",
			"odd.no>merge2.input1", "z>merge2.input2", "merge1>merge3.input1", "merge2>merge3.input2"}, []any{1.0, 3.0}, 1, map[string]string{"merge3": "[1:z 3:z 1:z 3:z]"}},
		{"a choice of branches in a batch without the other", []string{"numbers>loop", "loop.loop>a", "a>loop", "a>choose.input1", "a>odd", "odd.yes>choose.input2", "choose>send"},
			[]any{1.0, 2.0, 3.0}, 1, map[string]string{"send": "[1:a>send] [3:a>send]"}},
		{"after a loop in it that stopped halfway in another batch", []string{"numbers>loop1", "loop1.loop>x", "x>loop1", "loop1.loop>odd", "odd.no>loop2", "loop2.loop>f", "odd.yes>merge.input1",
			"loop2.done>merge.input2"}, []any{1.0, 2.0, 3.0}, 1, map[string]string{"merge": "[1] [3]"}},
		{"a step of the body that also runs before the loop", []string{"numbers>loop", "loop.loop>x", "x>loop", "numbers>x", "loop.done>end"}, []any{1.0, 2.0}, 1,
			map[string]string{"end": "[1:x>end 2:x>end] [1:x>x>end 2:x>x>end]"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			bench.t = t
			runs := bench.run(batches(bench.graph(append([]string{"start>numbers"}, test.wires...)...), test.batch), test.numbers...)
			for nodeID, want := range test.want {
				if got := outputs(runs, nodeID, 0); got != want {
					t.Errorf("%s put out %s, want %s", nodeID, got, want)
				}
			}
			if t.Failed() {
				t.Log(ran(runs))
			}
		})
	}
}

func TestBranchesMeetInNestedLoops(t *testing.T) {
	bench := newMeeting(t)
	// Every order has lines; both loops merge, and the inner one also takes a
	// branch of the outer.
	document := bench.graph("start>numbers", "numbers>loop", "loop.loop>order", "loop.loop>lines", "lines>loop2",
		"loop2.loop>a", "loop2.loop>b", "a>merge1.input1", "b>merge1.input2", "merge1>loop2",
		"loop2.done>merge2.input1", "order>merge2.input2", "merge2>loop", "loop.done>end")
	for index := range document.Nodes {
		if document.Nodes[index].ID == "lines" {
			document.Nodes[index].Type = nodes.JSCodeNodeType
			document.Nodes[index].Parameters = map[string]any{"jsCode": "return $input.all().flatMap((item) => [1, 2].map((line) => ({ json: { n: item.json.n * 10 + line } })));"}
		}
	}
	runs := bench.run(document, 1.0, 2.0)
	if got, want := outputs(runs, "merge1", 0), "[11:a 11:b] [12:a 12:b] [21:a 21:b] [22:a 22:b]"; got != want {
		t.Errorf("the inner Merge put out %s, want %s", got, want)
	}
	if got, want := outputs(runs, "merge2", 0), "[11:a 11:b 12:a 12:b 1:order] [21:a 21:b 22:a 22:b 2:order]"; got != want {
		t.Errorf("the outer Merge put out %s, want %s", got, want)
	}

	document = bench.graph("start>numbers", "numbers>loop", "loop.loop>order", "order>lines", "lines>loop2",
		"loop2.loop>a", "a>merge1.input1", "order>merge1.input2", "merge1>loop2", "loop2.done>loop", "loop.done>end")
	runs = bench.run(document, 1.0, 2.0)
	if got, want := outputs(runs, "merge1", 0), "[1:order>lines>a 1:order] [2:order>lines>a 2:order]"; got != want {
		t.Errorf("the inner Merge put out %s, want %s", got, want)
	}
}

// A loop that was left in the middle of a list begins with the next one it gets.
// It took the new items for what came back, so they left by done without having
// been through its body, and the rest of the old list went on in their place.
// Apart from the test before this one, which has loops that come to their end.
func TestALoopThatWasLeftBeginsAnew(t *testing.T) {
	bench := newMeeting(t)
	for _, test := range []struct {
		name    string
		wires   []string
		numbers []any
		// What its body got, and what came out at done.
		body, done string
	}{
		// The next order comes although a line of this one failed.
		{"by an error output", []string{"numbers>loop", "loop.loop>lines", "lines>loop2", "loop2.loop>fail", "fail>loop2", "fail.error>loop", "loop2.done>loop"},
			[]any{2.0, 1.0, 2.0}, "[20] [21] [10] [20] [21]", "[10]"},
		{"by a step that dropped its items", []string{"numbers>loop", "loop.loop>lines", "lines>loop2", "loop.loop>x", "x>loop", "loop2.loop>odd", "odd.no>loop2"},
			[]any{2.0, 1.0}, "[20] [21] [10]", "[10]"},
		{"by a step that dropped its items, with a Merge", []string{"numbers>loop", "loop.loop>x", "x>loop", "loop.loop>lines", "lines>loop2", "loop2.loop>odd",
			"odd.no>a", "odd.no>merge.input1", "a>merge.input2", "merge>loop2"}, []any{2.0, 1.0}, "[20] [21] [10]", "[10 10:a]"},
		{"with no loop around it", []string{"numbers>a", "numbers>b", "a>loop2", "b>loop2", "loop2.loop>odd", "odd.yes>loop2"}, []any{2.0, 1.0}, "[2:a] [2:b]", ""},
		{"because it failed", []string{"numbers>loop", "loop.loop>lines", "lines>loop2", "loop2.loop>a", "a>loop2", "loop2.error>loop", "loop2.done>loop"},
			[]any{3.0, 1.0, 2.0}, "[30] [31] [10] [20] [21]", "[10:a] [20:a 21:a]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bench.t = t
			document := bench.graph(append([]string{"start>numbers"}, test.wires...)...)
			for index := range document.Nodes {
				switch node := &document.Nodes[index]; node.ID {
				case "lines":
					node.Type = nodes.JSCodeNodeType
					node.Parameters = map[string]any{"jsCode": "return $input.all().flatMap((item) => Array.from({ length: item.json.n }, (_, line) => ({ json: { n: item.json.n * 10 + line } })));"}
				case "loop2":
					node.Parameters = map[string]any{"maxIterations": 2.0}
					if test.name == "because it failed" {
						node.Settings = map[string]any{"onError": "continueErrorOutput"}
					}
				}
			}
			runs := bench.run(document, test.numbers...)
			done := strings.Join(strings.Fields(strings.ReplaceAll(outputs(runs, "loop2", 0), "[]", "")), " ")
			if body := outputs(runs, "loop2", 1); strings.Join(strings.Fields(strings.ReplaceAll(body, "[]", "")), " ") != test.body || done != test.done {
				t.Errorf("the body got %s, want %s\ndone gave %s, want %s\nin %s", body, test.body, done, test.done, ran(runs))
			}
		})
	}
}

// A batch that comes back by several ways has come back once, whether or not
// the ways meet first. Every item goes through the body one time, and what
// follows the loop runs one time.
func TestABatchComesBackOnce(t *testing.T) {
	bench := newMeeting(t)
	for _, test := range []struct {
		name  string
		size  float64
		wires []string
		want  string
	}{
		{"by both arms of an IF", 2, []string{"loop.loop>odd", "odd.yes>a", "odd.no>b", "a>loop", "b>loop"}, "[1:a>end 2:b>end 3:a>end 4:b>end 5:a>end]"},
		{"by two branches", 1, []string{"loop.loop>a", "loop.loop>b", "a>loop", "b>loop"},
			"[1:a>end 1:b>end 2:a>end 2:b>end 3:a>end 3:b>end 4:a>end 4:b>end 5:a>end 5:b>end]"},
		{"past a Merge and through it", 1, []string{"loop.loop>odd", "odd.no>a", "a>merge.input1", "loop.loop>merge.input2", "odd.yes>loop", "merge>b", "b>loop"},
			"[1:end 1:b>end 2:a>b>end 2:b>end 3:end 3:b>end 4:a>b>end 4:b>end 5:end 5:b>end]"},
		{"straight, beside a Merge", 1, []string{"loop.loop>loop", "loop.loop>a", "loop.loop>merge.input1", "a>merge.input2", "merge>sent"}, "[1:end 2:end 3:end 4:end 5:end]"},
		{"by a branch with a pause", 2, []string{"loop.loop>a", "loop.loop>pause", "a>loop", "pause>loop"},
			"[1:a>end 2:a>end 1:end 2:end 3:a>end 4:a>end 3:end 4:end 5:a>end 5:end]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bench.t = t
			document := batches(bench.graph(append([]string{"start>numbers", "numbers>loop", "loop.done>end"}, test.wires...)...), test.size)
			runs := bench.run(document, 1.0, 2.0, 3.0, 4.0, 5.0)
			if got := outputs(runs, "end", 0); got != test.want {
				t.Errorf("the loop put out %s, want %s, in %s", got, test.want, ran(runs))
			}
		})
	}
}

// Nothing of a loop's bookkeeping starts a node a second time that has its turn
// yet to come.
func TestANodeBesideALoopRunsOnce(t *testing.T) {
	bench := newMeeting(t)
	runs := bench.run(bench.graph("start>numbers", "numbers>loop", "start>x", "x>effect", "effect>merge.input2", "loop.loop>a", "a>loop", "a>merge.input1", "merge>sent"), 1.0, 2.0)
	if got := strings.Count(ran(runs), "effect"); got != 1 {
		t.Errorf("effect ran %d times: %s", got, ran(runs))
	}
	if got := strings.Count(ran(runs), "sent"); got != 2 {
		t.Errorf("sent ran %d times for 2 batches: %s", got, ran(runs))
	}
}

// Whatever a loop's body looks like, a batch goes through it as it would on its
// own: the random bodies here are run in a loop, and without one for each batch.
func TestABatchGoesThroughABodyAsItWouldAlone(t *testing.T) {
	bench := newMeeting(t)
	for seed := range uint64(400) {
		random := rand.New(rand.NewPCG(seed, 7))
		var wires []string
		open := []string{"loop.loop"}
		// What comes from outside the loop, some of it through a Merge.
		outside := []string{"start>fixed1", "start>fixed2", "fixed1>mergex.input1", "fixed2>mergex.input2"}
		pick := func() string { return open[random.IntN(len(open))] }
		for step := range 3 + random.IntN(6) {
			switch kind := random.IntN(11); {
			case kind < 3:
				id := fmt.Sprintf("odd%d", step)
				wires = append(wires, pick()+">"+id)
				open = append(open, id+".yes", id+".no")
			case kind < 6:
				id := fmt.Sprintf("merge%d", step)
				wires = append(wires, pick()+">"+id+".input1", pick()+">"+id+".input2")
				open = append(open, id)
			case kind == 6:
				id := fmt.Sprintf("pause%d", step)
				wires = append(wires, pick()+">"+id)
				open = append(open, id)
			case kind == 10:
				id := fmt.Sprintf("choose%d", step)
				wires = append(wires, pick()+">"+id+".input1", []string{"fixed1", "mergex"}[random.IntN(2)]+">"+id+".input2")
				open = append(open, id)
			case kind == 7:
				// A loop of its own, whose Merge also takes a branch from around it.
				id := fmt.Sprintf("loop%d", step)
				merge := fmt.Sprintf("merge%dm", step)
				wires = append(wires, pick()+">"+id, id+".loop>"+merge+".input1", pick()+">"+merge+".input2", merge+">"+id)
				open = append(open, id+".done")
			default:
				id := fmt.Sprintf("x%d", step)
				wires = append(wires, pick()+">"+id)
				if again := pick() + ">" + id; random.IntN(4) == 0 && again != wires[len(wires)-1] {
					wires = append(wires, again)
				}
				open = append(open, id)
			}
		}
		// One way back, which has something to bring in every batch.
		wires = append(wires, "loop.loop>merge.input1", open[len(open)-1]+">merge.input2")

		looped := bench.run(bench.graph(append(slices.Concat(wires, outside), "start>numbers", "numbers>loop", "merge>loop", "loop.done>end")...), 1.0, 2.0, 3.0, 4.0)
		alone := map[string]int{}
		var back []string
		for _, number := range []any{1.0, 2.0, 3.0, 4.0} {
			body := make([]string, len(wires))
			for index, wire := range wires {
				body[index] = strings.Replace(wire, "loop.loop>", "numbers>", 1)
			}
			runs := bench.run(bench.graph(append(append(body, outside...), "start>numbers")...), number)
			for _, run := range runs {
				if !run.Skipped {
					alone[run.NodeID]++
				}
			}
			back = append(back, outputs(runs, "merge", 0))
		}
		if got, want := outputs(looped, "merge", 0), strings.Join(back, " "); got != want {
			t.Fatalf("seed %d, %v:\nin a loop the batches came back as %s\nalone as %s", seed, wires, got, want)
		}
		inLoop := map[string]int{}
		for _, run := range looped {
			if !run.Skipped {
				inLoop[run.NodeID]++
			}
		}
		for nodeID, want := range alone {
			if !slices.Contains([]string{"start", "numbers", "fixed1", "fixed2", "mergex"}, nodeID) && inLoop[nodeID] != want {
				t.Fatalf("seed %d, %v:\n%s ran %d times in the loop and %d times alone", seed, wires, nodeID, inLoop[nodeID], want)
			}
		}
	}
}

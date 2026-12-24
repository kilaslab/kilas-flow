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
// puts out one item whose n is 9, and pause suspends the run, which goes on from
// its stored checkpoint.
type meeting struct {
	t         *testing.T
	catalog   *node.Registry
	executors *engine.Registry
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
		if id == "test.odd" {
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
func TestAMergeLeavesALoopAsItWas(t *testing.T) {
	bench := newMeeting(t)
	for _, test := range []struct {
		name  string
		wires []string
		want  string
	}{
		{"it never had what it needs", []string{"loop.loop>odd", "odd.yes>loop", "odd.no>loop", "odd.yes>merge.input1", "odd.no>x", "x>y", "y>merge.input2",
			"merge>loop", "loop.done>end"}, "[1:end 3:end]"},
		{"it is switched off", []string{"loop.loop>a", "loop.loop>b", "a>off.input1", "b>off.input2", "off>loop", "b>loop", "loop.done>end"}, "[1:b>end 3:b>end]"},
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

// Nor through a transaction on the way back, which would save something once
// more.
func TestAMergeBeforeATransactionLeavesALoopAsItWas(t *testing.T) {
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
		if got, want := ran(result.NodeRuns), "start loop if a loop end"; got != want {
			t.Errorf("the nodes that ran are %s, want %s", got, want)
		}
		if got := bench.balances(); got != "1:100 2:0" {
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

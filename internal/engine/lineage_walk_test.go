package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// FEAT-9yr3tt: `$('X').item` walks the hop each item records (PairedItem.From)
// back through IF, Set, Filter, Sort, Merge and a loop to the item it descends
// from, and pairs exactly or refuses — never by position.

// readsProbe evaluates every expression in reads for each item it is given
// and tallies each separately against the label want gives for that
// expression and item. An empty want is an item that must be refused.
func readsProbe(reads map[string]string, want func(name string, item workflow.Item) string, tallies map[string]*pairingTally) engine.ExecutorFunc {
	for name := range reads {
		if tallies[name] == nil {
			tallies[name] = &pairingTally{}
		}
	}
	return func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		for index, item := range input["main"] {
			for name, text := range reads {
				tally := tallies[name]
				expected := want(name, item)
				resolved, err := expression.Resolve(map[string]any{
					"read": map[string]any{"mode": "expression", "value": text},
				}, request.ExpressionContext(item, input, index))
				switch {
				case err != nil && expected == "":
					tally.refused++
				case err != nil:
					tally.wrong = append(tally.wrong, fmt.Sprintf("%s was refused (%v)", expected, err))
				case expected == "":
					tally.wrong = append(tally.wrong, fmt.Sprintf("an item to refuse read %v", resolved["read"]))
				case fmt.Sprint(resolved["read"]) == expected:
					tally.paired = append(tally.paired, expected)
				default:
					tally.wrong = append(tally.wrong, fmt.Sprintf("%s read %v", expected, resolved["read"]))
				}
			}
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
}

// fanOut is a Fan executor: one item in, one item per label out, so the count
// changes and every item's own origin is lost — which is exactly the shape a
// positional guess got wrong.
func fanOut(labels ...string) engine.ExecutorFunc {
	return func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		items := make([]workflow.Item, 0, len(labels))
		for index, label := range labels {
			keep := "yes"
			if index%2 == 1 {
				keep = "no"
			}
			items = append(items, workflow.Item{JSON: map[string]any{"u": label, "n": float64(index), "keep": keep}})
		}
		return workflow.NodeOutput{items}, nil
	}
}

func checkTallies(t *testing.T, tallies map[string]*pairingTally, want map[string]string) {
	t.Helper()
	names := make([]string, 0, len(tallies))
	for name := range tallies {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		tally := tallies[name]
		if len(tally.wrong) > 0 {
			t.Errorf("%s: %s", name, strings.Join(tally.wrong, "; "))
		}
		if got := fmt.Sprintf("%s refused %d", strings.Join(tally.paired, ","), tally.refused); got != want[name] {
			t.Errorf("%s: paired %s, want %s", name, got, want[name])
		}
	}
}

// TestDollarItemWalksBackThroughIfSetFilterSortAndMerge is the shape the
// ticket names: Fan changes the count, so its items' own lineage is lost, and
// every node after it hands items on — IF splits them, Set rebuilds the true
// ones, Merge appends both arms, Sort reverses them and Filter drops one.
// Before hops were recorded, every read below was refused behind the first
// pass-through node; now each pairs with the item the probed one came from.
func TestDollarItemWalksBackThroughIfSetFilterSortAndMerge(t *testing.T) {
	catalog := testCatalog(t, stepType("test.fanOut", "Fan"), stepType("test.probe", "Probe"))
	into := func(id, source, sourcePort, target, port string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: sourcePort},
			Target: workflow.Endpoint{NodeID: target, Port: port}}
	}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_walk_pass_through", Name: "Pass-through nodes after a count change",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "fan", Name: "Fan", Type: "test.fanOut", TypeVersion: workflow.V(1)},
			{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"conditions": []any{map[string]any{"field": "keep", "operator": "equals", "value": "yes"}}}},
			{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"arm": "true"}}},
			{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mode": "append"}},
			{ID: "sort", Name: "Sort", Type: nodes.SortNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"type": "simple", "sortFieldsUI": "n:desc"}},
			{ID: "filter", Name: "Filter", Type: nodes.FilterNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"conditions": []any{map[string]any{"field": "u", "operator": "notEquals", "value": "x2"}}}},
			{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			into("c1", "manual", "main", "fan", "main"),
			into("c2", "fan", "main", "if", "main"),
			into("c3", "if", "true", "set", "main"),
			into("c4", "set", "main", "merge", "input1"),
			into("c5", "if", "false", "merge", "input2"),
			into("c6", "merge", "main", "sort", "main"),
			into("c7", "sort", "main", "filter", "main"),
			into("c8", "filter", "main", "probe", "main"),
		},
		Settings: map[string]any{},
	})

	reads := map[string]string{}
	for _, name := range []string{"Fan", "IF", "Merge", "Sort", "Filter"} {
		reads[name] = fmt.Sprintf("{{ $('%s').item.json.u }}", name)
	}
	// Set ran only on IF's true arm, so an item that came down the false arm
	// has no item of Set to pair with, and is refused.
	reads["Set"] = "{{ $('Set').item.json.u }}"
	tallies := map[string]*pairingTally{}
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.fanOut": fanOut("x0", "x1", "x2", "x3"),
		"test.probe": readsProbe(reads, func(name string, item workflow.Item) string {
			if name == "Set" && item.JSON["arm"] != "true" {
				return ""
			}
			return fmt.Sprint(item.JSON["u"])
		}, tallies),
	})
	if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	// Sorted by n descending, x2 filtered out: x3, x1, x0.
	checkTallies(t, tallies, map[string]string{
		"Fan": "x3,x1,x0 refused 0", "IF": "x3,x1,x0 refused 0", "Merge": "x3,x1,x0 refused 0",
		"Sort": "x3,x1,x0 refused 0", "Filter": "x3,x1,x0 refused 0", "Set": "x0 refused 2",
	})
}

// TestDollarItemWalksBackThroughALoop covers Split in Batches: Fan's items
// enter the loop, the body routes each batch through IF and a probe, and After
// reads the done items. Inside the body every read names the run that is
// current; after the loop, Fan and the loop's done items pair exactly, and the
// body's IF — whose latest run is the last batch's — pairs only that batch's
// items and refuses the earlier ones rather than reading the latest run.
func TestDollarItemWalksBackThroughALoop(t *testing.T) {
	catalog := testCatalog(t, stepType("test.fanOut", "Fan"), stepType("test.probe", "Probe"),
		stepType("test.copy", "Copy"))
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_walk_loop", Name: "A loop after a count change",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "fan", Name: "Fan", Type: "test.fanOut", TypeVersion: workflow.V(1)},
			{ID: "loop", Name: "Loop", Type: nodes.LoopNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"batchSize": float64(2), "maxIterations": float64(10)}},
			{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"conditions": []any{map[string]any{"field": "u", "operator": "notEquals", "value": "x2"}}}},
			{ID: "inside", Name: "Inside", Type: "test.probe", TypeVersion: workflow.V(1)},
			{ID: "body", Name: "Body", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"seen": "yes"}}},
			{ID: "after", Name: "After", Type: "test.copy", TypeVersion: workflow.V(1)},
			{ID: "outside", Name: "Outside", Type: "test.probe", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "manual", "main", "fan"),
			mainEdge("c2", "fan", "main", "loop"),
			mainEdge("c3", "loop", "loop", "if"),
			mainEdge("c4", "if", "true", "inside"),
			mainEdge("c5", "inside", "main", "body"),
			mainEdge("c6", "body", "main", "loop"),
			mainEdge("c7", "loop", "done", "after"),
			mainEdge("c8", "after", "main", "outside"),
		},
		Settings: map[string]any{},
	})

	own := func(_ string, item workflow.Item) string { return fmt.Sprint(item.JSON["u"]) }
	inside, outside := map[string]*pairingTally{}, map[string]*pairingTally{}
	insideReads := map[string]string{
		"Fan": "{{ $('Fan').item.json.u }}", "Loop": "{{ $('Loop').item.json.u }}", "IF": "{{ $('IF').item.json.u }}",
	}
	outsideReads := map[string]string{
		"Fan": "{{ $('Fan').item.json.u }}", "Loop": "{{ $('Loop').item.json.u }}",
		"Body": "{{ $('Body').item.json.u }}",
	}
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.fanOut": fanOut("x0", "x1", "x2", "x3"),
		"test.copy":   copyWithoutLineage,
		"test.probe": func(ctx context.Context, node workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
			if node.ID == "inside" {
				return readsProbe(insideReads, own, inside)(ctx, node, input, request)
			}
			// The body ran last on the second batch, x2 and x3, of which
			// IF passed only x3; the first batch's Body run is gone.
			return readsProbe(outsideReads, func(name string, item workflow.Item) string {
				if name == "Body" && item.JSON["u"] != "x3" {
					return ""
				}
				return own(name, item)
			}, outside)(ctx, node, input, request)
		},
	})
	if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	checkTallies(t, outside, map[string]string{
		"Fan": "x0,x1,x3 refused 0", "Loop": "x0,x1,x3 refused 0", "Body": "x3 refused 2",
	})
	// Inside ran once per batch, each time against the runs that batch made.
	checkTallies(t, inside, map[string]string{
		"Fan": "x0,x1,x3 refused 0", "Loop": "x0,x1,x3 refused 0", "IF": "x0,x1,x3 refused 0",
	})
}

// A node that a loop leads back to has two edges into the same port, and each
// of its runs reads one of them. Its items stand for the ones it was given all
// the same, in each pass, whatever order the loop hands them back in, and on
// its error output too.
func TestDollarItemWalksBackThroughANodeALoopLeadsBackTo(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("fails=%t", fails), func(t *testing.T) {
			send := stepType("test.send", "Send")
			send.WholeBatch = true
			catalog := testCatalog(t, stepType("test.fanOut", "Fan"), send,
				stepType("test.reverse", "Reverse"), stepType("test.probe", "Probe"))
			ir := compileDoc(t, catalog, workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion,
				ID:            "wf_walk_back_edge", Name: "Try again until it is through",
				Nodes: []workflow.Node{
					{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
					{ID: "fan", Name: "Fan", Type: "test.fanOut", TypeVersion: workflow.V(1)},
					{ID: "send", Name: "Send", Type: "test.send", TypeVersion: workflow.V(1), Settings: map[string]any{"onError": "continueErrorOutput"}},
					{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1),
						Parameters: map[string]any{"conditions": []any{map[string]any{"field": "try", "operator": "equals", "value": "3"}}}},
					{ID: "reverse", Name: "Reverse", Type: "test.reverse", TypeVersion: workflow.V(1)},
					{ID: "through", Name: "Through", Type: "test.probe", TypeVersion: workflow.V(1)},
					{ID: "failed", Name: "Failed", Type: "test.probe", TypeVersion: workflow.V(1)},
				},
				Connections: []workflow.Connection{
					mainEdge("c1", "manual", "main", "fan"),
					mainEdge("c2", "fan", "main", "send"),
					mainEdge("c3", "send", "main", "if"),
					mainEdge("c4", "send", "error", "failed"),
					mainEdge("c5", "if", "true", "through"),
					mainEdge("c6", "if", "false", "reverse"),
					mainEdge("c7", "reverse", "main", "send"),
				},
				Settings: map[string]any{},
			})
			reads := map[string]string{"Fan": "{{ $('Fan').item.json.u }}", "Send": "{{ $('Send').item.json.u }}"}
			tallies := map[string]map[string]*pairingTally{"through": {}, "failed": {}}
			tries := 0
			executors := withExecutors(t, map[string]engine.ExecutorFunc{
				"test.fanOut": fanOut("x0", "x1", "x2"),
				"test.send": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
					if tries++; fails && tries == 3 {
						return nil, errors.New("not taken")
					}
					var sent []workflow.Item
					for _, item := range input["main"] {
						sent = append(sent, workflow.Item{JSON: map[string]any{"u": item.JSON["u"], "try": fmt.Sprint(tries)}})
					}
					return workflow.NodeOutput{sent}, nil
				},
				"test.reverse": func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
					items := input["main"]
					slices.Reverse(items)
					return workflow.NodeOutput{items}, nil
				},
				"test.probe": func(ctx context.Context, node workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
					own := func(_ string, item workflow.Item) string { return fmt.Sprint(item.JSON["u"]) }
					return readsProbe(reads, own, tallies[node.ID])(ctx, node, input, request)
				},
			})
			if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			reached := "through"
			if fails {
				reached = "failed"
			}
			checkTallies(t, tallies[reached], map[string]string{"Fan": "x0,x1,x2 refused 0", "Send": "x0,x1,x2 refused 0"})
			if tries != 3 {
				t.Errorf("sent %d times, want 3", tries)
			}
		})
	}
}

// TestDollarItemFollowsTheParentOnThePathFromTheNode covers an item Merge
// combined from two, which n8n pairs with both. Input 1 is Set A's copy of
// Fan's items and input 2 is Fan's items sorted the other way, so merged item
// i was made from Set A's item i and from Sort's item i, which is Fan's item
// 2-i. Set A and Sort each lie on one path only, and pair exactly. Fan lies on
// both, and both paths lead to the same item of it only in the middle: there
// it pairs, and at either end, where they lead to two items, it is refused.
func TestDollarItemFollowsTheParentOnThePathFromTheNode(t *testing.T) {
	catalog := testCatalog(t, stepType("test.fanOut", "Fan"), stepType("test.probe", "Probe"))
	into := func(id, source, target, port string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"},
			Target: workflow.Endpoint{NodeID: target, Port: port}}
	}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_walk_merge_by_position", Name: "Merge by position of two paths from Fan",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "fan", Name: "Fan", Type: "test.fanOut", TypeVersion: workflow.V(1)},
			{ID: "a", Name: "Set A", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{
					"left": map[string]any{"mode": "expression", "value": "{{ $json.u }}"},
				}}},
			{ID: "sort", Name: "Sort", Type: nodes.SortNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"type": "simple", "sortFieldsUI": "n:desc"}},
			{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mode": "combine", "combineBy": nodes.MergeByPosition}},
			{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			into("c1", "manual", "fan", "main"),
			into("c2", "fan", "a", "main"),
			into("c3", "fan", "sort", "main"),
			into("c4", "a", "merge", "input1"),
			into("c5", "sort", "merge", "input2"),
			into("c6", "merge", "probe", "main"),
		},
		Settings: map[string]any{},
	})

	reads := map[string]string{
		"Set A": "{{ $('Set A').item.json.left }}",
		"Sort":  "{{ $('Sort').item.json.u }}",
		"Fan":   "{{ $('Fan').item.json.u }}",
	}
	tallies := map[string]*pairingTally{}
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.fanOut": fanOut("x0", "x1", "x2"),
		"test.probe": readsProbe(reads, func(name string, item workflow.Item) string {
			left, right := fmt.Sprint(item.JSON["left"]), fmt.Sprint(item.JSON["u"])
			switch {
			case name == "Set A":
				return left
			case name == "Sort":
				return right
			case left == right:
				return left
			}
			return ""
		}, tallies),
	})
	if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	checkTallies(t, tallies, map[string]string{
		"Set A": "x0,x1,x2 refused 0", "Sort": "x2,x1,x0 refused 0", "Fan": "x1 refused 2",
	})
}

// withoutRecordedHops rewrites a checkpoint as code from before FEAT-9yr3tt
// wrote it: every PairedItem without its hops.
func withoutRecordedHops(t *testing.T, raw []byte) []byte {
	t.Helper()
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode checkpoint: %v", err)
	}
	var strip func(any)
	strip = func(value any) {
		switch typed := value.(type) {
		case map[string]any:
			if _, paired := typed["sourceNodeId"]; paired {
				delete(typed, "from")
			}
			for _, child := range typed {
				strip(child)
			}
		case []any:
			for _, child := range typed {
				strip(child)
			}
		}
	}
	strip(decoded)
	rewritten, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("encode checkpoint: %v", err)
	}
	if strings.Contains(string(rewritten), `"from"`) {
		t.Fatal("the rewritten checkpoint still records hops")
	}
	return rewritten
}

// TestDollarItemRefusesAfterResumingACheckpointWithoutHops covers an
// execution suspended before hops were recorded and resumed after.
//
// Fan changed the count and IF handed its items on, so their stamps name Fan,
// not IF, and the checkpoint holds no hops. Nothing the upgraded runner reads
// says which of IF's items an approved item is, and no hop it records later
// can say either, so `$('IF').item` and `$('Fan').item` are refused, exactly as
// before the upgrade — never paired by position. The same run resumed from the
// checkpoint as it is now written pairs every item with its own.
func TestDollarItemRefusesAfterResumingACheckpointWithoutHops(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.fanOut", "Fan"),
		stepType("test.approve", "Approve"), stepType("test.probe", "Probe"))
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_walk_old_checkpoint", Name: "Approve behind an IF",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "fan", Name: "Fan", Type: "test.fanOut", TypeVersion: workflow.V(1)},
			{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"conditions": []any{map[string]any{"field": "u", "operator": "notEquals", "value": "none"}}}},
			{ID: "approve", Name: "Approve", Type: "test.approve", TypeVersion: workflow.V(1),
				Settings: map[string]any{"onError": "continueRegularOutput"}},
			{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			mainEdge("c1", "start", "main", "fan"),
			mainEdge("c2", "fan", "main", "if"),
			mainEdge("c3", "if", "true", "approve"),
			mainEdge("c4", "approve", "main", "probe"),
		},
		Settings: map[string]any{},
	})

	for _, expressionText := range []string{"{{ $('IF').item.json.u }}", "{{ $('Fan').item.json.u }}"} {
		for _, upgraded := range []bool{true, false} {
			executors, reads := approvalProbe(t, expressionText)
			runner := engine.NewRunner(executors)
			request := engine.Request{Input: workflow.Item{JSON: map[string]any{}}}
			_, err := runner.Run(context.Background(), ir, request)
			for resumes := 0; ; resumes++ {
				var suspended *engine.SuspendError
				if !errors.As(err, &suspended) {
					if err != nil {
						t.Fatalf("run error = %v", err)
					}
					break
				}
				if resumes == 5 {
					t.Fatal("the run was still suspending after 5 approvals")
				}
				raw := suspended.Checkpoint
				// Only the first suspension predates the upgrade; later ones
				// are written by the upgraded runner from what it resumed.
				if !upgraded && resumes == 0 {
					raw = withoutRecordedHops(t, raw)
				}
				var checkpoint engine.Checkpoint
				if decodeErr := json.Unmarshal(raw, &checkpoint); decodeErr != nil {
					t.Fatalf("decode checkpoint: %v", decodeErr)
				}
				_, err = runner.Resume(context.Background(), ir, request, checkpoint,
					workflow.NodeOutput{{{JSON: map[string]any{"approved": true}}}})
			}
			want := "x0,x1"
			if !upgraded {
				want = "refused,refused"
			}
			if got := strings.Join(*reads, ","); got != want {
				t.Errorf("%s, resumed from a checkpoint %s: read %s, want %s", expressionText,
					map[bool]string{true: "with hops", false: "without hops"}[upgraded], got, want)
			}
		}
	}
}

// TestAPairedItemWithoutHopsDecodesAsUnrecorded pins the format: a PairedItem
// written before hops has no From at all, and a recorded hop to run 0, item 0
// is still a recorded hop.
func TestAPairedItemWithoutHopsDecodesAsUnrecorded(t *testing.T) {
	var old, recorded workflow.PairedItem
	if err := json.Unmarshal([]byte(`{"sourceNodeId":"fan","runIndex":0,"itemIndex":0,"lost":true}`), &old); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if old.From != nil {
		t.Errorf("an old stamp decoded with hops %v, want none recorded", old.From)
	}
	if err := json.Unmarshal([]byte(`{"sourceNodeId":"fan","runIndex":0,"itemIndex":0,"from":[{"nodeId":"if","port":"true","output":0,"run":0,"index":0}]}`), &recorded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if want := []workflow.ItemRef{{NodeID: "if", Port: "true"}}; len(recorded.From) != 1 || recorded.From[0] != want[0] {
		t.Errorf("a hop to run 0, item 0 decoded as %v, want %v", recorded.From, want)
	}
	encoded, err := json.Marshal(old)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if strings.Contains(string(encoded), "from") {
		t.Errorf("a stamp with no hops encodes as %s, want no from field", encoded)
	}
}

// TestDollarItemRefusesANodeTheItemCameRound covers an item that reached the
// probe without passing the node it names, though that node does feed the
// probe: down IF's other arm, or Merge's other input. Its hops were followed
// to the trigger and never met the node, so it descends from none of the
// node's items. The origin comparison used to answer anyway — with the item
// at the same position once Sort moved the false arm's items first, and with
// the item that shares a trigger item when both Merge inputs carry the
// trigger's items — and both are items this one does not descend from.
func TestDollarItemRefusesANodeTheItemCameRound(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.probe", "Probe"))
	into := func(id, source, sourcePort, target, port string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: sourcePort},
			Target: workflow.Endpoint{NodeID: target, Port: port}}
	}
	shared := []workflow.Node{
		{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
		{ID: "set", Name: "Set", Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"assignments": map[string]any{"arm": "set"}}},
		{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"mode": "append"}},
		// Descending, so the items that did not pass Set come first and sit
		// at positions Set has items at.
		{ID: "sort", Name: "Sort", Type: nodes.SortNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"type": "simple", "sortFieldsUI": "u:desc"}},
		{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
	}
	tail := []workflow.Connection{
		into("c6", "merge", "main", "sort", "main"),
		into("c7", "sort", "main", "probe", "main"),
	}
	cases := []struct {
		name        string
		nodes       []workflow.Node
		connections []workflow.Connection
		want        string
	}{{
		name: "IF's false arm",
		nodes: append([]workflow.Node{{ID: "if", Name: "IF", Type: "kilasflow.if", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"conditions": []any{map[string]any{"field": "keep", "operator": "equals", "value": "yes"}}}}}, shared...),
		connections: append([]workflow.Connection{
			into("c1", "start", "main", "if", "main"),
			into("c2", "if", "true", "set", "main"),
			into("c3", "set", "main", "merge", "input1"),
			into("c4", "if", "false", "merge", "input2"),
		}, tail...),
		want: "x2,x0 refused 2",
	}, {
		name:  "Merge's other input, from the same trigger items",
		nodes: shared,
		connections: append([]workflow.Connection{
			into("c2", "start", "main", "set", "main"),
			into("c3", "set", "main", "merge", "input1"),
			into("c4", "start", "main", "merge", "input2"),
		}, tail...),
		want: "x3,x2,x1,x0 refused 4",
	}}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			ir := compileDoc(t, catalog, workflow.Document{
				SchemaVersion: workflow.CurrentSchemaVersion,
				ID:            "wf_walk_came_round", Name: "An item that came round Set",
				Nodes: testCase.nodes, Connections: testCase.connections, Settings: map[string]any{},
			})
			tallies := map[string]*pairingTally{}
			executors := withExecutors(t, map[string]engine.ExecutorFunc{
				"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					items := []workflow.Item{}
					for index, keep := range []string{"yes", "no", "yes", "no"} {
						items = append(items, workflow.Item{JSON: map[string]any{"u": fmt.Sprintf("x%d", index), "keep": keep}})
					}
					return workflow.NodeOutput{items}, nil
				},
				"test.probe": readsProbe(map[string]string{"Set": "{{ $('Set').item.json.u }}"}, func(_ string, item workflow.Item) string {
					if item.JSON["arm"] != "set" {
						return ""
					}
					return fmt.Sprint(item.JSON["u"])
				}, tallies),
			})
			if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			checkTallies(t, tallies, map[string]string{"Set": testCase.want})
		})
	}
}

// TestDollarItemPairsEachOutputOfASwitchSendingToAllMatching covers a Switch
// that sends one item to two outputs. Output 0 holds x0 and x2, output 1 holds
// all four, so the same item sits at a different position on each, and its
// copies are two items of the Switch. Each copy records the output it left
// by, and pairs with the Switch's item on that output: read by position in
// the wrong output, x1 at position 1 of output 1 would read x2. Set A ran only
// on output 0, so a copy that left by output 1 came round it and is refused.
func TestDollarItemPairsEachOutputOfASwitchSendingToAllMatching(t *testing.T) {
	catalog := testCatalog(t, startType("test.start", "Start"), stepType("test.probe", "Probe"))
	into := func(id, source, sourcePort, target, port string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: sourcePort},
			Target: workflow.Endpoint{NodeID: target, Port: port}}
	}
	rule := func(field, operation, value string) map[string]any {
		return map[string]any{"conditions": map[string]any{
			"combinator": "and",
			"conditions": []any{map[string]any{
				"leftValue":  map[string]any{"mode": "expression", "value": "{{ $json." + field + " }}"},
				"operator":   map[string]any{"type": "string", "operation": operation},
				"rightValue": value,
			}},
		}}
	}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_walk_switch", Name: "A Switch sending to every matching output",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "test.start", TypeVersion: workflow.V(1)},
			{ID: "switch", Name: "Switch", Type: nodes.SwitchNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"allMatchingOutputs": true, "rules": []any{
					rule("keep", "equals", "yes"), rule("u", "notEquals", "none"),
				}}},
			{ID: "a", Name: "Set A", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"arm": "0"}}},
			{ID: "b", Name: "Set B", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"arm": "1"}}},
			{ID: "merge", Name: "Merge", Type: "kilasflow.merge", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mode": "append"}},
			{ID: "sort", Name: "Sort", Type: nodes.SortNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"type": "simple", "sortFieldsUI": "u:desc"}},
			{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			into("c1", "start", "main", "switch", "main"),
			into("c2", "switch", "0", "a", "main"),
			into("c3", "switch", "1", "b", "main"),
			into("c4", "a", "main", "merge", "input1"),
			into("c5", "b", "main", "merge", "input2"),
			into("c6", "merge", "main", "sort", "main"),
			into("c7", "sort", "main", "probe", "main"),
		},
		Settings: map[string]any{},
	})
	reads := map[string]string{
		"Switch": "{{ $('Switch').item.json.u }}",
		"Set A":  "{{ $('Set A').item.json.u }}",
	}
	tallies := map[string]*pairingTally{}
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.start": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			items := []workflow.Item{}
			for index, keep := range []string{"yes", "no", "yes", "no"} {
				items = append(items, workflow.Item{JSON: map[string]any{"u": fmt.Sprintf("x%d", index), "keep": keep}})
			}
			return workflow.NodeOutput{items}, nil
		},
		"test.probe": readsProbe(reads, func(name string, item workflow.Item) string {
			if name == "Set A" && item.JSON["arm"] != "0" {
				return ""
			}
			return fmt.Sprint(item.JSON["u"])
		}, tallies),
	})
	if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	// Sorted by u descending, stable: x3, x2 (output 0), x2, x1, x0 (output 0), x0.
	checkTallies(t, tallies, map[string]string{
		"Switch": "x3,x2,x2,x1,x0,x0 refused 0", "Set A": "x2,x0 refused 4",
	})
}

// TestDollarItemWalksBackThroughCompareDatasetsAfterLostLineage covers Compare
// Datasets' Different output after a fan-out. Fan A's items lost their own
// lineage, so the difference item built from each A item cannot inherit it,
// but it records the hop to that A item, and `$('Fan A').item` pairs with it
// where it used to be refused.
func TestDollarItemWalksBackThroughCompareDatasetsAfterLostLineage(t *testing.T) {
	catalog := testCatalog(t, stepType("test.fanA", "Fan A"), stepType("test.fanB", "Fan B"), stepType("test.probe", "Probe"))
	into := func(id, source, sourcePort, target, port string) workflow.Connection {
		return workflow.Connection{ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: sourcePort},
			Target: workflow.Endpoint{NodeID: target, Port: port}}
	}
	ir := compileDoc(t, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_walk_compare", Name: "Compare Datasets after a fan-out",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "fanA", Name: "Fan A", Type: "test.fanA", TypeVersion: workflow.V(1)},
			{ID: "fanB", Name: "Fan B", Type: "test.fanB", TypeVersion: workflow.V(1)},
			{ID: "compare", Name: "Compare", Type: nodes.CompareDatasetsNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"mergeByFields": map[string]any{"values": []any{
					map[string]any{"field1": "u", "field2": "u"},
				}}}},
			{ID: "probe", Name: "Probe", Type: "test.probe", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			into("c1", "manual", "main", "fanA", "main"),
			into("c2", "manual", "main", "fanB", "main"),
			into("c3", "fanA", "main", "compare", nodes.CompareInputA),
			into("c4", "fanB", "main", "compare", nodes.CompareInputB),
			into("c5", "compare", nodes.CompareDiffers, "probe", "main"),
		},
		Settings: map[string]any{},
	})
	tallies := map[string]*pairingTally{}
	executors := withExecutors(t, map[string]engine.ExecutorFunc{
		"test.fanA": fanOut("x0", "x1", "x2", "x3"),
		// The same keys in the other order, with every item differing in keep.
		"test.fanB": func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			items := []workflow.Item{}
			for _, label := range []string{"x3", "x2", "x1", "x0"} {
				items = append(items, workflow.Item{JSON: map[string]any{"u": label, "keep": "changed"}})
			}
			return workflow.NodeOutput{items}, nil
		},
		"test.probe": readsProbe(map[string]string{"Fan A": "{{ $('Fan A').item.json.u }}"}, func(_ string, item workflow.Item) string {
			keys, _ := item.JSON["keys"].(map[string]any)
			return fmt.Sprint(keys["u"])
		}, tallies),
	})
	if _, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	checkTallies(t, tallies, map[string]string{"Fan A": "x0,x1,x2,x3 refused 0"})
}

package n8n_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// mergeWithInputs is a manual trigger feeding three No Ops, each wired into
// the Merge "Gather" at the input index given, in the order given.
func mergeWithInputs(parameters string, indexes [3]int) string {
	feeds := []string{"Alpha", "Beta", "Gamma"}
	nodesJSON := []string{
		`{"id":"t","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}`,
		fmt.Sprintf(`{"id":"m","name":"Gather","type":"n8n-nodes-base.merge","typeVersion":3.1,"position":[400,0],"parameters":%s}`, parameters),
	}
	connections := map[string]any{}
	startTargets := []map[string]any{}
	for position, feed := range feeds {
		nodesJSON = append(nodesJSON, fmt.Sprintf(
			`{"id":"f%d","name":%q,"type":"n8n-nodes-base.noOp","typeVersion":1,"position":[200,%d],"parameters":{}}`,
			position, feed, position*100))
		startTargets = append(startTargets, map[string]any{"node": feed, "type": "main", "index": 0})
		connections[feed] = map[string]any{"main": [][]map[string]any{{{"node": "Gather", "type": "main", "index": indexes[position]}}}}
	}
	connections["Start"] = map[string]any{"main": [][]map[string]any{startTargets}}
	wired, _ := json.Marshal(connections)
	return fmt.Sprintf(`{"name":"Gaps","nodes":[%s],"connections":%s}`, strings.Join(nodesJSON, ","), wired)
}

// compileMergeFixture compiles an imported fixture under a workflow id.
func compileMergeFixture(t *testing.T, result n8n.ImportResult) (workflow.IR, error) {
	t.Helper()
	document := result.Document
	document.ID = "wf_merge_gaps"
	return workflow.Compile(document, registry(t))
}

// inputOf names the Merge input each feed reaches in a compiled workflow.
func inputOf(t *testing.T, ir workflow.IR, document workflow.Document) map[string]string {
	t.Helper()
	nameByID := map[string]string{}
	for _, node := range document.Nodes {
		nameByID[node.ID] = node.Name
	}
	reached := map[string]string{}
	for _, edge := range ir.Edges {
		if nameByID[edge.Target.NodeID] == "Gather" {
			reached[nameByID[edge.Source.NodeID]] = edge.Target.Port
		}
	}
	return reached
}

// n8n lets an appending Merge declare more inputs than are wired and adds
// nothing for the empty ones. The import closes the gaps in the wired order,
// so the workflow compiles and the Merge appends exactly what n8n's would.
func TestAnAppendingMergeWithUnwiredInputsImportsRunnable(t *testing.T) {
	t.Parallel()

	result := importFixture(t, mergeWithInputs(`{"numberInputs":6}`, [3]int{4, 0, 2}))
	gather := nodeByName(result.Document, "Gather")
	if gather.Parameters["numberInputs"] != float64(3) {
		t.Fatalf("numberInputs = %#v, want 3", gather.Parameters["numberInputs"])
	}
	var notes []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Gather" {
			notes = append(notes, issue)
		}
	}
	if len(notes) != 1 || notes[0].Severity != n8n.SeverityLossy || notes[0].Field != "numberInputs" ||
		!strings.Contains(notes[0].Reason, "declared 6 inputs and 3 are connected (input 1, input 3, input 5)") {
		t.Fatalf("issues on the Merge = %+v, want one lossy numberInputs note naming inputs 1, 3 and 5", notes)
	}

	ir, err := compileMergeFixture(t, result)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	// The order on the canvas follows the old input numbers: Beta was input 1,
	// Gamma input 3, Alpha input 5.
	want := map[string]string{"Beta": "input1", "Gamma": "input2", "Alpha": "input3"}
	if got := inputOf(t, ir, result.Document); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Merge inputs = %v, want %v", got, want)
	}

	// And the compiled node appends in that order.
	var compiled workflow.IRNode
	for _, node := range ir.Nodes {
		if node.Name == "Gather" {
			compiled = node
		}
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup("core.merge")
	item := func(from string) workflow.Item { return workflow.Item{JSON: map[string]any{"from": from}} }
	output, err := executor.Execute(context.Background(), compiled, workflow.NodeInput{
		"input1": {item("Beta")}, "input2": {item("Gamma")}, "input3": {item("Alpha")},
	}, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var order []string
	for _, appended := range output[0] {
		order = append(order, appended.JSON["from"].(string))
	}
	if strings.Join(order, ",") != "Beta,Gamma,Alpha" {
		t.Fatalf("the Merge appended %v, want Beta, Gamma, Alpha", order)
	}

	// Export writes what now runs: three inputs, wired 0, 1 and 2.
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var merge n8n.Node
	for _, node := range exported.Document.Nodes {
		if node.Name == "Gather" {
			merge = node
		}
	}
	if merge.Parameters["numberInputs"] != float64(3) {
		t.Errorf("exported numberInputs = %#v, want 3", merge.Parameters["numberInputs"])
	}
	for feed, index := range map[string]int{"Beta": 0, "Gamma": 1, "Alpha": 2} {
		targets := exported.Document.Connections[feed]["main"]
		if len(targets) != 1 || len(targets[0]) != 1 || targets[0][0].Index != index {
			t.Errorf("exported %s → Gather = %+v, want input index %d", feed, targets, index)
		}
	}
}

// Wherever an input's position means something, a gap stays a gap: the import
// does not renumber, and the compiler still names the unwired input.
func TestOnlyAnAppendingMergeHasItsInputsClosedUp(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		"choose branch":      `{"mode":"chooseBranch","numberInputs":6,"useDataOfInput":5}`,
		"combine by fields":  `{"mode":"combine","combineBy":"combineByPosition","numberInputs":6}`,
		"expression mode":    `{"mode":"={{ $json.mode }}","numberInputs":6}`,
		"v2 combination":     `{"mode":"append","combinationMode":"mergeByPosition","numberInputs":6}`,
		"combineBy leftover": `{"mode":"append","combineBy":"combineByPosition","numberInputs":6}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, mergeWithInputs(parameters, [3]int{4, 0, 2}))
			gather := nodeByName(result.Document, "Gather")
			if gather.Parameters["numberInputs"] != float64(6) {
				t.Errorf("numberInputs = %#v, want the declared 6", gather.Parameters["numberInputs"])
			}
			for _, issue := range result.Unsupported {
				if issue.Field == "numberInputs" && issue.NodeName == "Gather" {
					t.Errorf("unexpected note %q", issue.Reason)
				}
			}
			// An expression mode is refused for its mode before the topology is
			// read; the others name the unwired input.
			_, err := compileMergeFixture(t, result)
			if err == nil || (name != "expression mode" && !strings.Contains(err.Error(), `requires an incoming "input2" connection`)) {
				t.Errorf("Compile() error = %v, want the unwired input2 refused", err)
			}
		})
	}
}

// A Merge already wired 1..n is not touched, and one with a single wired
// input is left for the compiler to refuse: a Merge has at least two inputs.
func TestAMergeNeedingNoChangeIsLeftAlone(t *testing.T) {
	t.Parallel()

	contiguous := importFixture(t, mergeWithInputs(`{"numberInputs":3}`, [3]int{2, 0, 1}))
	if got := nodeByName(contiguous.Document, "Gather").Parameters["numberInputs"]; got != float64(3) {
		t.Errorf("contiguous numberInputs = %#v, want 3", got)
	}
	for _, issue := range contiguous.Unsupported {
		if issue.NodeName == "Gather" {
			t.Errorf("unexpected issue on a fully wired Merge: %+v", issue)
		}
	}
	if _, err := compileMergeFixture(t, contiguous); err != nil {
		t.Errorf("Compile() error = %v", err)
	}

	single := importFixture(t, mergeWithInputs(`{"numberInputs":4}`, [3]int{3, 3, 3}))
	if got := nodeByName(single.Document, "Gather").Parameters["numberInputs"]; got != float64(4) {
		t.Errorf("single-input numberInputs = %#v, want the declared 4", got)
	}
	if _, err := compileMergeFixture(t, single); err == nil {
		t.Error("a Merge with one wired input compiled")
	}
}

// Two Merges that append are still left alone: a switched-off one passes its
// first input through, so its input numbers matter, and one wired into an
// input past those it declares would otherwise append items n8n never reads.
func TestAMergeThatAppendsIsLeftAloneWhenRenumberingWouldChangeIt(t *testing.T) {
	t.Parallel()

	disabled := strings.Replace(mergeWithInputs(`{"numberInputs":6}`, [3]int{4, 1, 2}),
		`"name":"Gather",`, `"name":"Gather","disabled":true,`, 1)
	beyond := mergeWithInputs(`{"numberInputs":3}`, [3]int{0, 2, 5})
	for name, fixture := range map[string]string{"switched off": disabled, "edge past the declared inputs": beyond} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, fixture)
			gather := nodeByName(result.Document, "Gather")
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Gather" && issue.Field == "numberInputs" {
					t.Errorf("unexpected note %q", issue.Reason)
				}
			}
			if name == "switched off" {
				if !gather.Disabled || gather.Parameters["numberInputs"] != float64(6) {
					t.Errorf("disabled=%v numberInputs=%#v, want the switched-off Merge unchanged", gather.Disabled, gather.Parameters["numberInputs"])
				}
				return
			}
			if gather.Parameters["numberInputs"] != float64(3) {
				t.Errorf("numberInputs = %#v, want the declared 3", gather.Parameters["numberInputs"])
			}
			if _, err := compileMergeFixture(t, result); err == nil {
				t.Error("a Merge wired past its declared inputs compiled")
			}
		})
	}
}

// Only item connections count as wiring a Merge input.
func TestOnlyMainConnectionsWireAMergeInput(t *testing.T) {
	t.Parallel()

	fixture := mergeWithInputs(`{"numberInputs":4}`, [3]int{0, 2, 3})
	// Gamma's edge into input 4 becomes a non-item edge: only inputs 1 and 3
	// are then wired by items.
	fixture = strings.Replace(fixture, `"Gamma":{"main":[[{"index":3,"node":"Gather","type":"main"}]]}`,
		`"Gamma":{"main":[[{"index":3,"node":"Gather","type":"ai_tool"}]]}`, 1)
	if !strings.Contains(fixture, `"type":"ai_tool"`) {
		t.Fatalf("the fixture was not rewritten: %s", fixture)
	}
	result := importFixture(t, fixture)
	var note string
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Gather" && issue.Field == "numberInputs" {
			note = issue.Reason
		}
	}
	if !strings.Contains(note, "declared 4 inputs and 2 are connected (input 1, input 3)") {
		t.Fatalf("note = %q, want inputs 1 and 3 counted and the non-item edge ignored", note)
	}
}

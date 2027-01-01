package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// What a run that shares its preparation does has to be, row by row, what one
// that prepares the workflow for itself does.

type preparedBench struct {
	catalog *node.Registry
	runner  *engine.Runner
}

func newPreparedBench(t *testing.T) preparedBench {
	t.Helper()
	bench := preparedBench{catalog: node.NewRegistry()}
	if err := nodes.RegisterAll(bench.catalog); err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	bench.runner = engine.NewRunner(executors)
	return bench
}

// printedAt is the time of a console line, which is the wall clock's.
var printedAt = regexp.MustCompile(`"at":"[^"]*"`)

// told is everything of a run that somebody can see.
func told(result engine.Result, err error) string {
	type row struct {
		NodeID, Error, ErrorCode          string
		Input                             workflow.NodeInput
		Output                            workflow.NodeOutput
		Attempt, RunIndex                 int
		Skipped, Pinned, Reused           bool
		Response, Console, AILog, Lineage json.RawMessage
	}
	rows := make([]row, 0, len(result.NodeRuns))
	for _, run := range result.NodeRuns {
		entry := row{NodeID: run.NodeID, ErrorCode: run.ErrorCode, Input: run.Input, Output: run.Output, Attempt: run.Attempt, RunIndex: run.RunIndex,
			Skipped: run.Skipped, Pinned: run.Pinned, Reused: run.Reused, Response: run.Response, Console: run.Console, AILog: run.AILog}
		if run.Error != nil {
			entry.Error = run.Error.Error()
		}
		for _, port := range run.Output {
			for _, item := range port {
				paired, _ := json.Marshal(item.Paired)
				entry.Lineage = append(entry.Lineage, paired...)
			}
		}
		if len(entry.Lineage) > 0 {
			entry.Lineage, _ = json.Marshal(string(entry.Lineage))
		}
		rows = append(rows, entry)
	}
	text, failed := json.Marshal(map[string]any{"rows": rows, "output": result.Output, "error": fmt.Sprint(err)})
	if failed != nil {
		return failed.Error()
	}
	return printedAt.ReplaceAllString(string(text), "")
}

func (bench preparedBench) compare(t *testing.T, document workflow.Document, from string, inputs ...map[string]any) {
	t.Helper()
	ir, err := workflow.Compile(document, bench.catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	clock := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	request := func(tenant int, input map[string]any) engine.Request {
		var own map[string]any
		text, _ := json.Marshal(input)
		_ = json.Unmarshal(text, &own)
		return engine.Request{Input: workflow.Item{JSON: own}, TriggerNodeID: from, Now: func() time.Time { return clock },
			Execution: engine.ExecutionContext{ID: fmt.Sprintf("exec-%d", tenant), TenantID: fmt.Sprintf("tenant-%d", tenant), WorkflowID: "wf-same"}, Vars: map[string]any{"rate": float64(3 + tenant)}}
	}
	prepared, err := engine.Prepare(ir, from)
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	var all sync.WaitGroup
	// All at the same time, each with its own input, tenant and variables.
	for tenant, input := range inputs {
		want := told(bench.runner.Run(t.Context(), ir, request(tenant, input)))
		for range 4 {
			all.Go(func() {
				if got := told(bench.runner.RunPrepared(context.Background(), prepared, request(tenant, input))); got != want {
					at := 0
					for at < min(len(got), len(want)) && got[at] == want[at] {
						at++
					}
					from := max(0, at-200)
					t.Errorf("from a shared preparation the run is\n%.500s\nwant\n%.500s", got[from:], want[from:])
				}
			})
		}
	}
	all.Wait()
}

func text(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

func setting(id string, fields ...any) workflow.Node {
	assignments := []any{}
	for index := 0; index < len(fields); index += 2 {
		assignments = append(assignments, map[string]any{"id": fields[index], "name": fields[index], "type": "string", "value": fields[index+1]})
	}
	return plainNode(id, "kilasflow.set", map[string]any{"mode": "manual", "includeOtherFields": true, "assignments": map[string]any{"assignments": assignments}})
}

func deciding(id, left string, right float64) workflow.Node {
	return plainNode(id, "kilasflow.if", map[string]any{"conditions": map[string]any{"combinator": "and", "conditions": []any{
		map[string]any{"leftValue": text(left), "rightValue": right, "operator": map[string]any{"type": "number", "operation": "gt"}}}}})
}

func with(node workflow.Node, settings map[string]any) workflow.Node {
	node.Settings = settings
	return node
}

func TestARunFromASharedPreparationIsTheSameRun(t *testing.T) {
	t.Parallel()
	bench := newPreparedBench(t)
	rows := func(count int) map[string]any {
		list := make([]any, count)
		for index := range list {
			list[index] = map[string]any{"n": float64(index), "name": strings.Repeat("x", index%50)}
		}
		return map[string]any{"rows": list, "n": float64(count)}
	}
	split := plainNode("split", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "rows"})
	disabled := setting("off", "gone", "yes")
	disabled.Disabled = true
	script := func(id, code string) workflow.Node {
		return plainNode(id, nodes.JSCodeNodeType, map[string]any{"mode": "runOnceForAllItems", "jsCode": code})
	}
	for name, flow := range map[string]struct {
		document workflow.Document
		inputs   []map[string]any
	}{
		"expressions": {wired([]workflow.Node{trigger, setting("one", "a", text("{{ $json.n * $vars.rate }}"), "where", text("{{ $workflow.name }} {{ $execution.id }}")),
			setting("two", "b", text("{{ $('one').item.json.a + 1 }}"), "params", text("{{ JSON.stringify($('one').params) }}"), "run", text("{{ $runIndex }}"))},
			"start>one", "one>two"), []map[string]any{{"n": 1.0}, {"n": 2.5}, {}}},
		"an expression that fails": {wired([]workflow.Node{trigger, setting("one", "a", text("{{ $('nobody').item.json.a }}"))}, "start>one"), []map[string]any{{}}},
		"branches that meet": {ported([]workflow.Node{trigger, deciding("gate", "{{ $json.n }}", 1), setting("yes", "side", "yes"), setting("no", "side", "no"),
			plainNode("meet", "kilasflow.merge", map[string]any{"mode": "append"}), setting("after", "from", text("{{ $('gate').all().length }}"), "side", text("{{ $('yes').isExecuted }}"))},
			"start>gate", "gate.true>yes", "gate.false>no", "yes>meet/input1", "no>meet/input2", "meet>after"), []map[string]any{{"n": 0.0}, {"n": 2.0}}},
		"a loop": {wired([]workflow.Node{trigger, split, plainNode("loop", nodes.LoopNodeType, map[string]any{"batchSize": 3.0}), setting("each", "turn", text("{{ $runIndex }}")), setting("done", "of", text("{{ $('each').all().length }}"))},
			"start>split", "split>loop", "loop.loop>each", "each>loop", "loop.done>done"), []map[string]any{rows(1), rows(10)}},
		"failures that are tolerated": {wired([]workflow.Node{trigger, split,
			with(script("bad", "if ($input.all().length > 2) throw new Error('too many'); return $input.all()"), map[string]any{"onError": "continueRegularOutput"}),
			with(setting("odd", "x", text("{{ $json.name.length.nope.nope }}")), map[string]any{"onError": "continueErrorOutput", "retryOnFail": true, "maxTries": 2.0, "waitBetweenTries": 0.0}),
			setting("ok", "came", "ok"), setting("error", "came", "error")},
			"start>split", "split>bad", "split>odd", "odd.main>ok", "odd.error>error"), []map[string]any{rows(2), rows(4)}},
		"settings": {wired([]workflow.Node{trigger, split, disabled, with(setting("first", "only", "one"), map[string]any{"executeOnce": true}),
			with(deciding("none", "{{ $json.n }}", 1e9), map[string]any{"alwaysOutputData": true}), setting("empty", "came", text("{{ $itemIndex }}"))},
			"start>split", "split>off", "off>first", "first>none", "none.true>empty"), []map[string]any{rows(3)}},
		"scripts": {wired([]workflow.Node{trigger, split, script("sum", "console.log('rows', $input.all().length); return [{json: {sum: $input.all().reduce((sum, item) => sum + item.json.n, 0), first: $('start').first().json.n}}]")},
			"start>split", "split>sum"), []map[string]any{rows(5), rows(2), rows(9)}},
		"a loop around a script": {wired([]workflow.Node{trigger, split, plainNode("loop", nodes.LoopNodeType, map[string]any{"batchSize": 2.0}), setting("each", "turn", text("{{ $runIndex * $vars.rate }}"), "who", text("{{ $execution.id }}")),
			script("sum", "const items = $input.all(); items[0].json.extra = $('split').all().length; return items"), setting("done", "of", text("{{ $('sum').all().length }}"))},
			"start>split", "split>loop", "loop.loop>each", "each>sum", "sum>loop", "loop.done>done"), []map[string]any{rows(1), rows(4), rows(7)}},
		"large values": {wired([]workflow.Node{trigger, split, setting("copy", "long", text("{{ 'y'.repeat(2000) + $json.n }}"))}, "start>split", "split>copy"), []map[string]any{rows(1000)}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bench.compare(t, flow.document, "start", flow.inputs...)
			bench.compare(t, flow.document, "", flow.inputs...)
		})
	}
}

// Any graph the compiler takes, whatever it is good for.
func TestRunsOfRandomWorkflowsAreTheSameFromASharedPreparation(t *testing.T) {
	t.Parallel()
	bench := newPreparedBench(t)
	tried := 0
	for seed := uint64(1); tried < 150; seed++ {
		random := rand.New(rand.NewPCG(seed, 7))
		document := randomWorkflow(random)
		if _, err := workflow.Compile(document, bench.catalog); err != nil {
			continue
		}
		tried++
		rows := make([]any, random.IntN(6))
		for index := range rows {
			rows[index] = map[string]any{"n": float64(random.IntN(5))}
		}
		bench.compare(t, document, "start", map[string]any{"n": float64(random.IntN(4)), "rows": rows})
		if t.Failed() {
			text, _ := json.Marshal(document)
			t.Fatalf("seed %d: %s", seed, text)
		}
	}
}

func randomWorkflow(random *rand.Rand) workflow.Document {
	list := []workflow.Node{trigger, plainNode("split", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "rows"})}
	wires := []string{"start>split"}
	outputs := []string{"start", "split"}
	for index := range 3 + random.IntN(9) {
		id := fmt.Sprintf("n%d", index)
		from := outputs[random.IntN(len(outputs))]
		earlier := list[random.IntN(len(list))].ID
		var made workflow.Node
		switch random.IntN(7) {
		case 0, 1:
			made = setting(id, "n", text("{{ Number($json.n ?? 0) + 1 }}"), "seen", text("{{ $('"+earlier+"').all().length }}"))
			outputs = append(outputs, id)
		case 2:
			made = setting(id, "paired", text("{{ $('"+earlier+"').item.json.n }}"))
			outputs = append(outputs, id)
		case 3:
			made = deciding(id, "{{ Number($json.n ?? 0) }}", float64(random.IntN(4)))
			outputs = append(outputs, id+".true", id+".false")
		case 4:
			made = plainNode(id, "kilasflow.merge", map[string]any{"mode": "append"})
			wires = append(wires, outputs[random.IntN(len(outputs))]+">"+id+"/input2")
			outputs = append(outputs, id)
		case 5:
			made = plainNode(id, nodes.LoopNodeType, map[string]any{"batchSize": float64(1 + random.IntN(3))})
			body := id + "b"
			list = append(list, setting(body, "turn", text("{{ $runIndex }}")))
			wires = append(wires, id+".loop>"+body, body+">"+id)
			outputs = append(outputs, id+".done", body)
		default:
			made = plainNode(id, "kilasflow.noOp", nil)
			outputs = append(outputs, id)
		}
		made.Position = workflow.Position{X: float64(random.IntN(5)), Y: float64(random.IntN(5))}
		switch random.IntN(8) {
		case 0:
			made.Settings = map[string]any{"onError": "continueRegularOutput"}
		case 1:
			made.Settings = map[string]any{"executeOnce": true}
		case 2:
			made.Settings = map[string]any{"alwaysOutputData": true}
		case 3:
			made.Disabled = random.IntN(2) == 0
		}
		if made.Type == "kilasflow.merge" {
			id += "/input1"
		}
		list, wires = append(list, made), append(wires, from+">"+id)
	}
	return ported(list, wires...)
}

// ported is wired with an input named in "source>target/port".
func ported(list []workflow.Node, wires ...string) workflow.Document {
	document := wired(list, wires...)
	for index := range document.Connections {
		target := &document.Connections[index].Target
		if id, port, found := strings.Cut(target.NodeID, "/"); found {
			target.NodeID, target.Port = id, port
		}
	}
	return document
}

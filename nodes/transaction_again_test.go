package nodes_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func fieldValue(field string) map[string]any {
	return map[string]any{"mode": "expression", "value": "{{ $json." + field + " }}"}
}

// A loop among the steps starts from its beginning in every transaction. The
// lines left over from one that was rolled back belong to nobody.
func TestALoopInATransactionStartsAfreshAfterARollback(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		orders := plainNode("orders", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "orders"})
		each := plainNode("each", nodes.LoopNodeType, nil)
		lines := plainNode("lines", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "lines"})
		line := plainNode("line", nodes.LoopNodeType, nil)
		write := bench.execute("write", "INSERT INTO tx_accounts VALUES ("+bench.bind(1)+", 7)", fieldValue("lines"))
		_, err := bench.run(context.Background(), wired([]workflow.Node{trigger, orders, each,
			bench.transaction(map[string]any{"onError": "continueErrorOutput"}), lines, line, write},
			"start>orders", "orders>each", "each.loop>tx", "tx.loop>lines", "lines>line", "line.loop>write", "write>line",
			"line.done>tx", "tx.done>each", "tx.error>each"),
			map[string]any{"orders": []any{
				map[string]any{"lines": []any{10.0, 2.0, 11.0}}, // 2 is taken
				map[string]any{"lines": []any{20.0, 21.0}},
			}})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:0 20:7 21:7" {
			t.Errorf("the balances are %s, want the second order alone", got)
		}
	})
}

// A Merge among the steps joins what this transaction's branches returned, and
// runs again in the next one.
func TestAMergeInATransactionRunsInEveryTransaction(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		orders := plainNode("orders", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "orders"})
		each := plainNode("each", nodes.LoopNodeType, nil)
		one := bench.execute("one", "INSERT INTO tx_accounts VALUES ("+bench.bind(1)+", 1)", fieldValue("orders"))
		two := bench.execute("two", "INSERT INTO tx_accounts VALUES ("+bench.bind(1)+" + 100, 2)", fieldValue("orders"))
		merge := plainNode("merge", "kilasflow.merge", nil)
		document := wired([]workflow.Node{trigger, orders, each, bench.transaction(nil), one, two, merge},
			"start>orders", "orders>each", "each.loop>tx", "tx.loop>one", "tx.loop>two", "tx.done>each", "merge>tx")
		for index, side := range []string{"one", "two"} {
			document.Connections = append(document.Connections, workflow.Connection{ID: "merge-" + side, Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: side, Port: "main"}, Target: workflow.Endpoint{NodeID: "merge", Port: []string{"input1", "input2"}[index]}})
		}
		if _, err := bench.run(context.Background(), document, map[string]any{"orders": []any{10.0, 11.0, 12.0}}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:0 10:1 11:1 12:1 110:2 111:2 112:2" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// Trying a step twice: the second run is given what the first one stored, the
// transaction's own row among it.
func TestAStepThatIsTriedAgainSavesNothing(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		last := bench.execute("last", "UPDATE tx_accounts SET balance = 5 WHERE id = 2")
		ir, err := workflow.Compile(wired([]workflow.Node{trigger, bench.transaction(nil), take, last},
			"start>tx", "tx.loop>take", "take>last", "last>tx"), bench.catalog)
		if err != nil {
			t.Fatalf("Compile() error = %v", err)
		}
		reused := map[string]workflow.NodeOutput{}
		for range 2 {
			result, err := engine.NewRunner(bench.executors).Run(context.Background(), ir, engine.Request{
				Credentials: bench.resolver, Execution: engine.ExecutionContext{ID: "exec-tx", TenantID: "acme"},
				Partial: &engine.Partial{DestinationNodeID: "take", Reused: reused},
			})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if got := bench.balances(); got != "1:100 2:0" {
				t.Errorf("the balances are %s", got)
			}
			for _, run := range result.NodeRuns {
				reused[run.NodeID] = run.Output
			}
		}
	})
}

// Running up to a node after the transaction runs all of its steps, also one
// that leads nowhere.
func TestARunPastATransactionRunsAllOfIt(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		audit := bench.execute("audit", "INSERT INTO tx_accounts VALUES (50, 1)")
		ir, err := workflow.Compile(wired([]workflow.Node{trigger, bench.transaction(nil), take, audit, plainNode("after", "kilasflow.noOp", nil)},
			"start>tx", "tx.loop>take", "take>tx", "take>audit", "tx.done>after"), bench.catalog)
		if err != nil {
			t.Fatalf("Compile() error = %v", err)
		}
		if _, err := engine.NewRunner(bench.executors).Run(context.Background(), ir, engine.Request{
			Credentials: bench.resolver, Execution: engine.ExecutionContext{ID: "exec-tx", TenantID: "acme"},
			Partial: &engine.Partial{DestinationNodeID: "after"},
		}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:1 2:0 50:1" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// Connected back to itself, a transaction does not run for as long as the run
// may take. One in a Loop Over Items has a full count for every batch.
func TestATransactionDoesNotGoRoundForEver(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		add := bench.execute("add", "UPDATE tx_accounts SET balance = balance + 1 WHERE id = 2")
		if _, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), add},
			"start>tx", "tx.loop>add", "add>tx", "tx.done>tx")); err == nil || !strings.Contains(err.Error(), "ran 100 times") {
			t.Errorf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:100" {
			t.Errorf("the balances are %s", got)
		}
		orders := make([]any, 130)
		for index := range orders {
			orders[index] = float64(index)
		}
		if _, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), add,
			plainNode("orders", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "orders"}), plainNode("each", nodes.LoopNodeType, map[string]any{"maxIterations": 200.0})},
			"start>orders", "orders>each", "each.loop>tx", "tx.loop>add", "add>tx", "tx.done>each"), map[string]any{"orders": orders}); err != nil {
			t.Errorf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:230" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// What leaves on the saved output is saved: the setting that would put the
// error there is refused.
func TestATransactionHasNoErrorOnItsSavedOutput(t *testing.T) {
	bench := &transactionBench{t: t, database: "postgres", nodeType: nodes.PostgresNodeType}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	for setting, refused := range map[string]bool{"continueRegularOutput": true, "continueErrorOutput": false, "stopWorkflow": false} {
		_, err := workflow.Compile(wired([]workflow.Node{trigger, bench.transaction(map[string]any{"onError": setting}), bench.query("step", "SELECT 1")},
			"start>tx", "tx.loop>step", "step>tx"), catalog)
		if (err != nil) != refused || refused && !strings.Contains(err.Error(), "only what was saved") {
			t.Errorf("%s: Compile() error = %v", setting, err)
		}
	}
}

// A statement that ran out of time takes the connection with it, so nothing can
// be saved any more, whatever the step's own setting is. The reason says so.
func TestAStatementThatRunsOutOfTimeEndsTheTransaction(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		sleep, found := map[string]string{"postgres": "SELECT pg_sleep(3)", "mysql": "SELECT SLEEP(3)"}[bench.database]
		if !found {
			t.Skip("SQLite has no statement that waits")
		}
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		slow := bench.query("slow", sleep)
		slow.Parameters["statementTimeoutSeconds"] = 1.0
		slow.Settings = map[string]any{"onError": "continueRegularOutput"}
		_, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), take, slow}, "start>tx", "tx.loop>take", "take>slow", "slow>tx"))
		if err == nil || !strings.Contains(err.Error(), "deadline") {
			t.Errorf("Run() error = %v, want the time limit of the statement", err)
		}
		if got := bench.balances(); got != "1:100 2:0" {
			t.Errorf("the balances are %s", got)
		}
	})
}

// A model that a step shares with a node before the transaction runs for that
// node, and the step it is attached to waits for the transaction.
func TestAStepMayShareItsModelWithANodeOutside(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		model := func(name string) workflow.Port {
			return workflow.Port{Name: name, Kind: workflow.ConnectionLanguageModel, Required: true}
		}
		main := workflow.Port{Name: "main", Kind: workflow.ConnectionMain}
		register := func(nodeType string, inputs, outputs []workflow.Port) {
			if err := bench.catalog.Register(node.Definition{
				Type: nodeType, Version: workflow.V(1), DisplayName: nodeType, Category: "Test", Group: []node.NodeGroup{node.GroupTransform},
				Icon: &node.NodeIcon{Light: "builtin:box"}, Inputs: inputs, Outputs: outputs, ExecutorID: nodeType,
			}); err != nil {
				t.Fatalf("Register() error = %v", err)
			}
			if err := bench.executors.Register(nodeType, engine.ExecutorFunc(func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
				if len(input["main"]) > 0 {
					return workflow.NodeOutput{input["main"]}, nil
				}
				return workflow.NodeOutput{{{JSON: map[string]any{"model": "one"}}}}, nil
			})); err != nil {
				t.Fatalf("Register() error = %v", err)
			}
		}
		register("test.model", nil, []workflow.Port{model("model")})
		register("test.selector", []workflow.Port{model("model")}, []workflow.Port{model("model")})
		register("test.agent", []workflow.Port{main, model("model")}, []workflow.Port{main})
		document := wired([]workflow.Node{trigger, plainNode("model", "test.model", nil), plainNode("selector", "test.selector", nil),
			plainNode("before", "test.agent", nil), bench.transaction(nil), plainNode("step", "test.agent", nil),
			bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")},
			"start>before", "before>tx", "tx.loop>step", "step>take", "take>tx")
		for source, targets := range map[string][]string{"model": {"selector"}, "selector": {"before", "step"}} {
			for _, target := range targets {
				document.Connections = append(document.Connections, workflow.Connection{ID: source + "-" + target, Kind: workflow.ConnectionLanguageModel,
					Source: workflow.Endpoint{NodeID: source, Port: "model"}, Target: workflow.Endpoint{NodeID: target, Port: "model"}})
			}
		}
		result, err := bench.run(context.Background(), document)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:1 2:0" || len(lastOutput(result, "before", 0)) != 1 {
			t.Errorf("the balances are %s, and the node before the transaction returned %v", got, lastOutput(result, "before", 0))
		}
	})
}

// One that is switched off passes its items on. Its steps are ordinary nodes,
// which nothing leads to.
func TestATransactionThatIsSwitchedOffPassesItsItemsOn(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		off := bench.transaction(nil)
		off.Disabled = true
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		result, err := bench.run(context.Background(), wired([]workflow.Node{trigger, off, take, plainNode("after", "kilasflow.noOp", nil)},
			"start>tx", "tx.loop>take", "take>tx", "tx.done>after"))
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:0" || len(lastOutput(result, "after", 0)) != 1 {
			t.Errorf("the balances are %s, and the node after it got %v", got, lastOutput(result, "after", 0))
		}
	})
}

// The row of a transaction that ends the run says which of the node's runs it
// was, as every other node's does. It was always the first.
func TestATransactionThatFailsTheRunNamesItsRun(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		orders := plainNode("orders", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "orders"})
		each := plainNode("each", nodes.LoopNodeType, nil)
		write := bench.execute("write", "INSERT INTO tx_accounts VALUES ("+bench.bind(1)+", 7)", fieldValue("orders"))
		result, err := bench.run(context.Background(), wired([]workflow.Node{trigger, orders, each, bench.transaction(nil), write},
			"start>orders", "orders>each", "each.loop>tx", "tx.loop>write", "write>tx", "tx.done>each"),
			map[string]any{"orders": []any{10.0, 11.0, 2.0}}) // 2 is taken
		if err == nil {
			t.Fatal("Run() succeeded, want the third order refused")
		}
		var runs []int
		for _, row := range result.NodeRuns {
			if row.NodeID == "tx" {
				runs = append(runs, row.RunIndex)
			}
		}
		// Two for each order: it starts its steps, and it saves or fails.
		if !slices.Equal(runs, []int{0, 1, 2, 3, 4, 5}) {
			t.Errorf("the transaction's rows are of runs %v, want 0 to 5", runs)
		}
	})
}

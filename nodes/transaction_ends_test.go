package nodes_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// withStep registers a node type whose work is act.
func (bench *transactionBench) withStep(act func(ctx context.Context, request engine.Request) error) workflow.Node {
	bench.t.Helper()
	if err := bench.catalog.Register(node.Definition{
		Type: "test.act", Version: workflow.V(1), DisplayName: "Act", Category: "Test", Group: []node.NodeGroup{node.GroupTransform}, Icon: &node.NodeIcon{Light: "builtin:box"},
		Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}, ExecutorID: "test.act",
	}); err != nil {
		bench.t.Fatalf("Register() error = %v", err)
	}
	if err := bench.executors.Register("test.act", engine.ExecutorFunc(func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		return workflow.NodeOutput{input["main"]}, act(ctx, request)
	})); err != nil {
		bench.t.Fatalf("Register() error = %v", err)
	}
	return plainNode("act", "test.act", nil)
}

// However a transaction ends other than by a commit, nothing of it is saved,
// and the connection is free for the next run.
func TestATransactionThatIsInterruptedSavesNothing(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		var act func(ctx context.Context, request engine.Request) error
		step := bench.withStep(func(ctx context.Context, request engine.Request) error { return act(ctx, request) })
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		run := func(ctx context.Context, settings map[string]any) error {
			transaction := bench.transaction(settings)
			transaction.Parameters["timeLimitSeconds"] = 1.0
			_, err := bench.run(ctx, wired([]workflow.Node{trigger, transaction, take, step}, "start>tx", "tx.loop>take", "take>act", "act>tx"))
			if got := bench.balances(); got != "1:100 2:0" {
				t.Errorf("the balances are %s", got)
			}
			return err
		}

		act = func(ctx context.Context, _ engine.Request) error { <-ctx.Done(); return ctx.Err() }
		if err := run(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "took longer than 1s") {
			t.Errorf("past the time limit: error = %v", err)
		}
		// One that does not look at its context, and succeeds too late.
		act = func(context.Context, engine.Request) error { time.Sleep(1200 * time.Millisecond); return nil }
		if err := run(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "took longer than 1s") {
			t.Errorf("past the time limit unnoticed: error = %v", err)
		}

		// A stopped run is stopped, whatever the transaction's On Error says.
		ctx, cancel := context.WithCancel(context.Background())
		act = func(context.Context, engine.Request) error { cancel(); return nil }
		if err := run(ctx, map[string]any{"onError": "continueRegularOutput"}); !errors.Is(err, context.Canceled) {
			t.Errorf("a cancelled run: error = %v", err)
		}

		act = func(context.Context, engine.Request) error { panic("a step") }
		if err := run(context.Background(), nil); !errors.Is(err, panics.ErrStopped) {
			t.Errorf("a step that panics: error = %v", err)
		}

		act = func(context.Context, engine.Request) error { return &engine.SuspendError{} }
		if err := run(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "wants to pause the run") {
			t.Errorf("a step that pauses: error = %v", err)
		}
		if err := run(context.Background(), map[string]any{"onError": "continueRegularOutput"}); err != nil {
			t.Errorf("a step that pauses, handled: error = %v", err)
		}
	})
}

// Every branch of the steps runs before anything is saved, a loop among them
// goes round, and what the branches return leaves together.
func TestATransactionWaitsForAllBranchesOfItsSteps(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		var seen string
		step := bench.withStep(func(context.Context, engine.Request) error {
			if bench.database != "sqlite" {
				seen += bench.balances() + ";"
			}
			return nil
		})
		one := bench.execute("one", "INSERT INTO tx_accounts VALUES (10, 1)")
		list := plainNode("list", "kilasflow.splitOut", map[string]any{"fieldToSplitOut": "orders"})
		loop := plainNode("loop", nodes.LoopNodeType, nil)
		each := bench.execute("each", "INSERT INTO tx_accounts VALUES ("+bench.bind(1)+", 2)", map[string]any{"mode": "expression", "value": "{{ $json.orders }}"})
		after := plainNode("after", "kilasflow.noOp", nil)
		result, err := bench.run(context.Background(), wired([]workflow.Node{trigger, bench.transaction(nil), one, list, loop, each, step, after},
			"start>tx", "tx.loop>one", "one>tx", "tx.loop>list", "list>loop", "loop.loop>each", "each>loop", "loop.done>act", "act>tx", "tx.done>after"),
			map[string]any{"orders": []any{float64(20), float64(21)}})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := bench.balances(); got != "1:100 2:0 10:1 20:2 21:2" {
			t.Errorf("the balances are %s", got)
		}
		if bench.database != "sqlite" && seen != "1:100 2:0;" {
			t.Errorf("before the end others saw %s", seen)
		}
		if items := lastOutput(result, "after", 0); len(items) != 3 {
			t.Errorf("the transaction returned %d items, want one of the first branch and two of the loop", len(items))
		}
	})
}

// "Execute step" on a step runs it in the transaction, with the steps before
// it, and saves nothing. The results of an earlier run are not taken for theirs.
func TestAStepThatIsTriedAloneSavesNothing(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		take := bench.execute("take", "UPDATE tx_accounts SET balance = 1 WHERE id = 1")
		read := bench.query("read", "SELECT balance FROM tx_accounts WHERE id = 1")
		last := bench.execute("last", "UPDATE tx_accounts SET balance = 5 WHERE id = 2")
		ir, err := workflow.Compile(wired([]workflow.Node{trigger, bench.transaction(nil), take, read, last},
			"start>tx", "tx.loop>take", "take>read", "read>last", "last>tx"), bench.catalog)
		if err != nil {
			t.Fatalf("Compile() error = %v", err)
		}
		earlier := workflow.NodeOutput{{{JSON: map[string]any{"rowsAffected": 1.0}}}}
		result, err := engine.NewRunner(bench.executors).Run(context.Background(), ir, engine.Request{
			Credentials: bench.resolver, Execution: engine.ExecutionContext{ID: "exec-tx", TenantID: "acme"},
			Partial: &engine.Partial{DestinationNodeID: "read", Reused: map[string]workflow.NodeOutput{"take": earlier}},
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if items := lastOutput(result, "read", 0); len(items) != 1 || items[0].JSON["balance"] != float64(1) && items[0].JSON["balance"] != int64(1) {
			t.Errorf("the step read %v, want what the step before it wrote", items)
		}
		if got := bench.balances(); got != "1:100 2:0" {
			t.Errorf("the balances are %s", got)
		}
	})
}

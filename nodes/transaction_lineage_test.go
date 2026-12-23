package nodes_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// readBy reads what each run of a node put out, one list for each run.
func readBy(t *testing.T, bench *transactionBench, document workflow.Document, nodeID string) string {
	t.Helper()
	result, err := bench.run(context.Background(), document, map[string]any{"names": []any{"a", "b", "c"}, "order": "7"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	read := []any{}
	for _, run := range result.NodeRuns {
		if run.NodeID != nodeID || run.Skipped {
			continue
		}
		var names []any
		for _, item := range run.Output[0] {
			names = append(names, fmt.Sprintf("%v of %v", item.JSON["name"], item.JSON["order"]))
		}
		read = append(read, names)
	}
	return fmt.Sprint(read)
}

func readsBack(id string) workflow.Node {
	return plainNode(id, "kilasflow.set", map[string]any{"assignments": map[string]any{
		"name":  map[string]any{"mode": "expression", "value": "{{ $('split').item.json.names }}"},
		"order": map[string]any{"mode": "expression", "value": "{{ $('start').item.json.order }}"},
	}})
}

// What a transaction that was taken back puts out stands for the items it was
// given, so a node after it can still look up what came before. The steps lead
// back to it, so it has two ways in.
func TestARefusedItemStillKnowsWhereItCameFrom(t *testing.T) {
	split := plainNode("split", nodes.SplitOutNodeType, map[string]any{"fieldToSplitOut": "names"})
	onEachDatabase(t, func(t *testing.T, bench *transactionBench) {
		refused := bench.execute("bad", "INSERT INTO nowhere VALUES (1)")
		t.Run("all at once", func(t *testing.T) {
			got := readBy(t, bench, wired([]workflow.Node{trigger, split, bench.transaction(map[string]any{"onError": "continueErrorOutput"}), refused, readsBack("after")},
				"start>split", "split>tx", "tx.loop>bad", "bad>tx", "tx.error>after"), "after")
			if want := "[[a of 7 b of 7 c of 7]]"; got != want {
				t.Errorf("read %s, want %s", got, want)
			}
		})
		// One order at a time, and the steps kept only some of the items.
		t.Run("in a loop", func(t *testing.T) {
			loop := plainNode("loop", nodes.LoopNodeType, map[string]any{"batchSize": float64(2), "maxIterations": float64(5)})
			only := plainNode("only", nodes.FilterNodeType, map[string]any{"conditions": []any{map[string]any{"field": "names", "operator": "notEquals", "value": "a"}}})
			got := readBy(t, bench, wired([]workflow.Node{trigger, split, loop, bench.transaction(map[string]any{"onError": "continueErrorOutput"}), only, refused, readsBack("after")},
				"start>split", "split>loop", "loop.loop>tx", "tx.loop>only", "only>bad", "bad>tx", "tx.error>after", "after>loop"), "after")
			if want := "[[a of 7 b of 7] [c of 7]]"; got != want {
				t.Errorf("read %s, want %s", got, want)
			}
		})
	})
}

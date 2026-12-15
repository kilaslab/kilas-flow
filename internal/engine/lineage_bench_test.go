package engine_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// benchFan emits count items from the one it is handed, so the count changes
// and every item's own origin is lost: only the recorded hops can pair them.
func benchFan(count int) engine.ExecutorFunc {
	return func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		items := make([]workflow.Item, 0, count)
		for index := 0; index < count; index++ {
			items = append(items, workflow.Item{JSON: map[string]any{"u": fmt.Sprintf("x%d", index), "keep": "yes"}})
		}
		return workflow.NodeOutput{items}, nil
	}
}

// pairEveryNode pairs every item it is handed with Fan and with every node
// between, the way ExpressionContext does for each item, and fails on the
// first item paired with the wrong one or refused.
func pairEveryNode(names []string, spent *time.Duration) engine.ExecutorFunc {
	return func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
		started := time.Now()
		defer func() { *spent += time.Since(started) }()
		for index, item := range input["main"] {
			for _, name := range names {
				node := request.NodeItems[name]
				position, reason := request.PairedIndex(name, node, item, index)
				if position < 0 {
					return nil, fmt.Errorf("%s refused item %d: %s", name, index, reason)
				}
				if got := node.Items[position]["u"]; got != item.JSON["u"] {
					return nil, fmt.Errorf("%s paired item %v with %v", name, item.JSON["u"], got)
				}
			}
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
}

// benchmarkPairing runs Fan, then depth nodes that each hand every item on
// (an IF and a copy, alternately), then pairs each of count items with every
// one of them. The walk reads one item per hop, so the cost per item grows
// with depth and not with count: ns/pairing, the time spent pairing alone
// divided by the pairings made, should not grow with count.
func benchmarkPairing(b *testing.B, count, depth int) {
	catalog := testCatalog(b, stepType("test.fanOut", "Fan"), stepType("test.copy", "Copy"), stepType("test.pair", "Pair"))
	nodeList := []workflow.Node{
		{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
		{ID: "fan", Name: "Fan", Type: "test.fanOut", TypeVersion: workflow.V(1)},
	}
	connections := []workflow.Connection{mainEdge("c0", "manual", "main", "fan")}
	names := []string{"Fan"}
	previous, previousPort := "fan", "main"
	for level := 0; level < depth; level++ {
		id, name := fmt.Sprintf("n%d", level), fmt.Sprintf("Node %d", level)
		node := workflow.Node{ID: id, Name: name, Type: "test.copy", TypeVersion: workflow.V(1)}
		port := "main"
		if level%2 == 0 {
			node.Type = "kilasflow.if"
			node.Parameters = map[string]any{"conditions": []any{map[string]any{"field": "keep", "operator": "equals", "value": "yes"}}}
			port = "true"
		}
		nodeList = append(nodeList, node)
		connections = append(connections, mainEdge(fmt.Sprintf("c%d", level+1), previous, previousPort, id))
		names = append(names, name)
		previous, previousPort = id, port
	}
	nodeList = append(nodeList, workflow.Node{ID: "pair", Name: "Pair", Type: "test.pair", TypeVersion: workflow.V(1)})
	connections = append(connections, mainEdge("cz", previous, previousPort, "pair"))
	ir := compileDoc(b, catalog, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_bench_pairing", Name: "Pairing many items",
		Nodes: nodeList, Connections: connections, Settings: map[string]any{},
	})
	var spent time.Duration
	runner := engine.NewRunner(withExecutors(b, map[string]engine.ExecutorFunc{
		"test.fanOut": benchFan(count), "test.copy": copyWithoutLineage, "test.pair": pairEveryNode(names, &spent),
	}))
	b.ResetTimer()
	for range b.N {
		if _, err := runner.Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(spent.Nanoseconds())/float64(b.N)/float64(count*len(names)), "ns/pairing")
}

// BenchmarkDollarItemPairing measures `$('X').item` pairing at 10k items.
func BenchmarkDollarItemPairing(b *testing.B) {
	for _, count := range []int{5000, 10000} {
		for _, depth := range []int{4, 16} {
			b.Run(fmt.Sprintf("items=%d/depth=%d", count, depth), func(b *testing.B) { benchmarkPairing(b, count, depth) })
		}
	}
}

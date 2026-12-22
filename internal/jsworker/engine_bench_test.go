package jsworker

import (
	"context"
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The three shapes of a Code node that decide which engine suits a workflow:
// one that only passes its items on, where the cost is the job itself; one
// that reshapes a couple of hundred items; and one that computes, where an
// engine with a compiler is worth having.
var engineBenchmarks = []struct {
	name, source string
	items        int
}{
	{"trivial", "return items", 1},
	{"items", `const rows = $input.all().map(item => ({ ...item.json, total: item.json.price * item.json.quantity }))
rows.sort((a, b) => b.total - a.total)
const byCity = rows.reduce((sums, row) => { sums[row.city] = (sums[row.city] || 0) + row.total; return sums }, {})
return rows.map(row => ({ json: { ...row, share: row.total / byCity[row.city] } }))`, 200},
	{"arithmetic", `let sum = 0
for (let i = 1; i <= 5000000; i++) sum = (sum + i * i % 7) % 1000003
return [{ json: { sum } }]`, 1},
}

// BenchmarkEngines runs each through the worker pool, on a worker already
// warm, as in a server that runs Code nodes all day.
func BenchmarkEngines(b *testing.B) {
	engines := []struct {
		name string
		node *NodeRuntime
	}{{name: "goja"}}
	if node, err := testNode(); err == nil {
		engines = append(engines, struct {
			name string
			node *NodeRuntime
		}{"node", node})
	}
	for _, engine := range engines {
		b.Run(engine.name, func(b *testing.B) {
			for _, bench := range engineBenchmarks {
				b.Run(bench.name, func(b *testing.B) {
					pool := New(Options{MaxConcurrent: 1, Node: engine.node})
					defer pool.Close()
					input := make([]workflow.Item, bench.items)
					for index := range input {
						input[index] = workflow.Item{JSON: map[string]any{
							"id": index, "name": fmt.Sprintf("Customer %d", index), "city": []string{"Jakarta", "Bandung", "Medan"}[index%3],
							"price": float64(index%17) + 0.5, "quantity": index % 9, "active": index%2 == 0,
						}}
					}
					task := jsrun.Task{Source: bench.source, Items: input}
					for range 5 {
						if _, err := pool.Run(context.Background(), task); err != nil {
							b.Fatal(err)
						}
					}
					for b.Loop() {
						if _, err := pool.Run(context.Background(), task); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

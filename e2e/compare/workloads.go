package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// Workload is one workflow both engines run from the same exported JSON, the
// request that starts it and the answer it must give. The document is written
// by hand in the portable export format: n8n loads it directly and KilasFlow
// through POST /workflows/import, so the graph cannot differ between the two.
type Workload struct {
	Key   string
	Title string
	// Why records what the workload is meant to expose.
	Why      string
	Document func(stub string) map[string]any
	// Child is a workflow the document calls, by the ID childID stands for.
	Child func() map[string]any
	// Credential is one a node of the document needs.
	Credential *Credential
	Payload    any
	Expect     any
}

// Credential is made in each engine before the workflow. The types and fields
// carry the same names in both.
type Credential struct {
	Node, Type string
	Fields     func(stub string) map[string]string
}

// childID stands in a document for the ID Child is given when it is loaded.
const childID = "CHILD-WORKFLOW-ID"

type parameters = map[string]any

func exportNode(id, name, nodeType string, version float64, x int, values parameters) map[string]any {
	return map[string]any{
		"id": id, "name": name, "type": nodeType, "typeVersion": version,
		"position": []int{x, 0}, "parameters": values,
	}
}

func webhook(path string) map[string]any {
	node := exportNode("hook", "Webhook", "n8n-nodes-base.webhook", 2, 0, parameters{
		"httpMethod": "POST", "path": path, "responseMode": "responseNode", "options": parameters{},
	})
	node["webhookId"] = "hook-" + path
	return node
}

func respond(with string) map[string]any {
	return exportNode("respond", "Respond", "n8n-nodes-base.respondToWebhook", 1, 2000, parameters{
		"respondWith": with, "options": parameters{},
	})
}

type assignment struct{ name, kind, value string }

func set(id, name string, x int, keepOthers bool, assignments ...assignment) map[string]any {
	rows := make([]any, 0, len(assignments))
	for index, entry := range assignments {
		rows = append(rows, parameters{
			"id": fmt.Sprintf("%s-%d", id, index), "name": entry.name, "type": entry.kind, "value": entry.value,
		})
	}
	return exportNode(id, name, "n8n-nodes-base.set", 3.4, x, parameters{
		"mode": "manual", "assignments": parameters{"assignments": rows},
		"includeOtherFields": keepOthers, "options": parameters{},
	})
}

func code(id, name string, x int, script string) map[string]any {
	return exportNode(id, name, "n8n-nodes-base.code", 2, x, parameters{
		"mode": "runOnceForAllItems", "language": "javaScript", "jsCode": script,
	})
}

func condition(kind, operation, left string, right any) parameters {
	return parameters{
		"options": parameters{"caseSensitive": true, "leftValue": "", "typeValidation": "strict", "version": 2},
		"conditions": []any{parameters{
			"id": "c1", "leftValue": left, "rightValue": right,
			"operator": parameters{"type": kind, "operation": operation},
		}},
		"combinator": "and",
	}
}

func link(target string) map[string]any {
	return map[string]any{"node": target, "type": "main", "index": 0}
}

// outputs lists, per output index, the node that output feeds ("" for none).
func outputs(targets ...string) map[string]any {
	main := make([]any, 0, len(targets))
	for _, target := range targets {
		if target == "" {
			main = append(main, []any{})
			continue
		}
		main = append(main, []any{link(target)})
	}
	return map[string]any{"main": main}
}

func document(key string, nodes []any, connections map[string]any) map[string]any {
	return map[string]any{
		"name": "Compare " + key, "nodes": nodes, "connections": connections,
		// Both engines keep every run's full data. -progress has n8n write each
		// step as it happens, which KilasFlow does on PostgreSQL either way.
		"settings": map[string]any{
			"executionOrder": "v1", "saveDataSuccessExecution": "all",
			"saveDataErrorExecution": "all", "saveExecutionProgress": false,
		},
	}
}

func chain(names ...string) map[string]any {
	connections := map[string]any{}
	for index := 0; index < len(names)-1; index++ {
		connections[names[index]] = outputs(names[index+1])
	}
	return connections
}

// orders are the rows the data workloads work on.
func orders(count int) []any {
	rows := make([]any, count)
	for index := range rows {
		rows[index] = map[string]any{
			"id": index, "name": fmt.Sprintf("customer %d", index), "price": 10 + index%90, "qty": 1 + index%5,
			"note": "a line of ordinary text that travels with the row",
		}
	}
	return rows
}

const itemsScript = `const out = [];
for (const item of $input.all()) {
  const row = item.json;
  out.push({ json: { id: row.id, slug: row.name.toLowerCase().replace(/\s+/g, '-'), total: row.price * row.qty } });
}
out.sort((a, b) => b.json.total - a.json.total || a.json.id - b.json.id);
return [{ json: { count: out.length, top: out[0].json.slug, sum: out.reduce((s, i) => s + i.json.total, 0) } }];`

const primeLimit = 30000

const primesScript = `let count = 0;
for (let n = 2; n < 30000; n++) {
  let prime = true;
  for (let d = 2; d * d <= n; d++) {
    if (n % d === 0) { prime = false; break; }
  }
  if (prime) count++;
}
return [{ json: { count } }];`

func countPrimes(limit int) int {
	count := 0
	for n := 2; n < limit; n++ {
		prime := true
		for d := 2; d*d <= n; d++ {
			if n%d == 0 {
				prime = false
				break
			}
		}
		if prime {
			count++
		}
	}
	return count
}

func field(row any, name string) int { return row.(map[string]any)[name].(int) }

// Workloads returns the fixed set, in report order.
func Workloads() []Workload {
	list := []Workload{
		{
			Key: "webhook", Title: "Webhook, Set, Respond",
			Why: "the smallest useful run, so the time is the engine's own overhead",
			Document: func(string) map[string]any {
				return document("webhook", []any{
					webhook("webhook"), set("set", "Set", 200, false, assignment{"v", "string", "={{ $json.body.word }}"}), respond("firstIncomingItem"),
				}, chain("Webhook", "Set", "Respond"))
			},
			Payload: map[string]any{"word": "ok"}, Expect: map[string]any{"v": "ok"},
		},
		{
			Key: "branch", Title: "If branch",
			Why: "a condition and two paths of which one runs",
			Document: func(string) map[string]any {
				connections := chain("Webhook", "Set", "If")
				connections["If"] = outputs("Hit", "Miss")
				connections["Hit"] = outputs("Respond")
				connections["Miss"] = outputs("Respond")
				return document("branch", []any{
					webhook("branch"), set("set", "Set", 200, false, assignment{"v", "number", "={{ $json.body.amount }}"}),
					exportNode("if", "If", "n8n-nodes-base.if", 2.2, 400, parameters{"conditions": condition("number", "gt", "={{ $json.v }}", 10), "options": parameters{}}),
					set("hit", "Hit", 600, true, assignment{"path", "string", "hit"}), set("miss", "Miss", 600, true, assignment{"path", "string", "miss"}),
					respond("firstIncomingItem"),
				}, connections)
			},
			Payload: map[string]any{"amount": 42}, Expect: map[string]any{"v": 42, "path": "hit"},
		},
	}

	rows := orders(1000)
	sum, count := 0, 0
	for _, row := range rows {
		if total := field(row, "price") * field(row, "qty"); total > 100 {
			sum += total
			count++
		}
	}
	list = append(list, Workload{
		Key: "transform", Title: "Transform 1,000 items",
		Why: "expressions evaluated once per item: split out, two computed fields, a filter, a total",
		Document: func(string) map[string]any {
			return document("transform", []any{
				webhook("transform"),
				exportNode("split", "Split", "n8n-nodes-base.splitOut", 1, 200, parameters{"fieldToSplitOut": "body.rows", "options": parameters{}}),
				set("set", "Set", 400, true, assignment{"total", "number", "={{ $json.price * $json.qty }}"}, assignment{"label", "string", "={{ $json.name.toUpperCase() }}"}),
				exportNode("filter", "Filter", "n8n-nodes-base.filter", 2.2, 600, parameters{"conditions": condition("number", "gt", "={{ $json.total }}", 100), "options": parameters{}}),
				exportNode("sum", "Summarize", "n8n-nodes-base.summarize", 1.1, 800, parameters{
					"fieldsToSummarize": parameters{"values": []any{
						parameters{"aggregation": "sum", "field": "total"}, parameters{"aggregation": "count", "field": "id"},
					}}, "options": parameters{},
				}),
				respond("firstIncomingItem"),
			}, chain("Webhook", "Split", "Set", "Filter", "Summarize", "Respond"))
		},
		Payload: map[string]any{"rows": rows}, Expect: map[string]any{"sum_total": sum, "count_id": count},
	})

	small := make([]any, 100)
	looped := make([]any, 100)
	for index := range small {
		small[index] = map[string]any{"n": index}
		looped[index] = map[string]any{"n": index, "seen": index * 2}
	}
	list = append(list, Workload{
		Key: "loop", Title: "Loop 100 items, batches of 10",
		Why: "ten trips round a loop, so 24 node runs in one execution",
		Document: func(string) map[string]any {
			connections := chain("Webhook", "Split", "Loop")
			connections["Loop"] = outputs("Respond", "Body")
			connections["Body"] = outputs("Loop")
			return document("loop", []any{
				webhook("loop"),
				exportNode("split", "Split", "n8n-nodes-base.splitOut", 1, 200, parameters{"fieldToSplitOut": "body.rows", "options": parameters{}}),
				exportNode("loop", "Loop", "n8n-nodes-base.splitInBatches", 3, 400, parameters{"batchSize": 10, "options": parameters{}}),
				set("body", "Body", 600, true, assignment{"seen", "number", "={{ $json.n * 2 }}"}),
				respond("allIncomingItems"),
			}, connections)
		},
		Payload: map[string]any{"rows": small}, Expect: looped,
	})

	codeRows := orders(200)
	codeSum, best, top := 0, math.MinInt, ""
	for _, row := range codeRows {
		total := field(row, "price") * field(row, "qty")
		codeSum += total
		if total > best {
			best = total
			top = strings.ReplaceAll(row.(map[string]any)["name"].(string), " ", "-")
		}
	}
	list = append(list,
		Workload{
			Key: "code", Title: "Code node, 200 items",
			Why: "the everyday JavaScript Code node: map, sort and reduce over the input",
			Document: func(string) map[string]any {
				return document("code", []any{
					webhook("code"),
					exportNode("split", "Split", "n8n-nodes-base.splitOut", 1, 200, parameters{"fieldToSplitOut": "body.rows", "options": parameters{}}),
					code("code", "Code", 400, itemsScript), respond("firstIncomingItem"),
				}, chain("Webhook", "Split", "Code", "Respond"))
			},
			Payload: map[string]any{"rows": codeRows}, Expect: map[string]any{"count": 200, "top": top, "sum": codeSum},
		},
		Workload{
			Key: "cpu", Title: "Code node, heavy arithmetic",
			Why: "raw JavaScript speed, where a JIT compiler should beat an interpreter",
			Document: func(string) map[string]any {
				return document("cpu", []any{webhook("cpu"), code("code", "Code", 200, primesScript), respond("firstIncomingItem")}, chain("Webhook", "Code", "Respond"))
			},
			Payload: map[string]any{}, Expect: map[string]any{"count": countPrimes(primeLimit)},
		},
		Workload{
			Key: "http", Title: "HTTP call that takes 50 ms",
			Why: "a run that mostly waits for another service",
			Document: func(stub string) map[string]any {
				return document("http", []any{
					webhook("http"),
					exportNode("call", "Call", "n8n-nodes-base.httpRequest", 4.2, 200, parameters{"method": "GET", "url": stub + "/delay", "options": parameters{}}),
					set("set", "Set", 400, true, assignment{"done", "string", "yes"}), respond("firstIncomingItem"),
				}, chain("Webhook", "Call", "Set", "Respond"))
			},
			Payload: map[string]any{}, Expect: map[string]any{"ok": true, "done": "yes"},
		},
	)

	big := orders(3500)
	list = append(list, Workload{
		Key: "payload", Title: "500 KB in and out",
		Why: "a large body parsed, carried through three nodes, stored and sent back",
		Document: func(string) map[string]any {
			return document("payload", []any{
				webhook("payload"), set("set", "Set", 200, false, assignment{"rows", "array", "={{ $json.body.rows }}"}), respond("firstIncomingItem"),
			}, chain("Webhook", "Set", "Respond"))
		},
		Payload: map[string]any{"rows": big}, Expect: map[string]any{"rows": big},
	})
	return list
}

func splitRows() map[string]any {
	return exportNode("split", "Split", "n8n-nodes-base.splitOut", 1, 200, parameters{"fieldToSplitOut": "body.rows", "options": parameters{}})
}

func total(id string, x int, field, aggregation string) map[string]any {
	return exportNode(id, "Summarize", "n8n-nodes-base.summarize", 1.1, x, parameters{
		"fieldsToSummarize": parameters{"values": []any{parameters{"aggregation": aggregation, "field": field}}}, "options": parameters{},
	})
}

// LargeWorkloads are runs of a size people complain about in n8n: many items,
// many fields, long loops, a called workflow per item, a file of rows. One
// takes from tenths of a second to several seconds, so they are measured apart
// from the others, with few callers.
func LargeWorkloads() []Workload {
	rows := func(count int) ([]any, int) {
		list, sum := make([]any, count), 0
		for index := range list {
			list[index] = map[string]any{"id": index, "name": fmt.Sprintf("customer %d", index), "qty": 1 + index%5}
			sum += 1 + index%5
		}
		return list, sum
	}
	tenThousand, tenThousandSum := rows(10000)
	thousand, thousandSum := rows(1000)
	hundred, hundredSum := rows(100)
	fiveThousand, fiveThousandSum := rows(5000)

	return []Workload{
		{
			Key: "items", Title: "10,000 items through five nodes",
			Why: "a list of ten thousand rows, one computed field, a filter and a total",
			Document: func(string) map[string]any {
				return document("items", []any{
					webhook("items"), splitRows(),
					set("set", "Set", 400, true, assignment{"double", "number", "={{ $json.qty * 2 }}"}),
					exportNode("filter", "Filter", "n8n-nodes-base.filter", 2.2, 600, parameters{"conditions": condition("number", "gt", "={{ $json.double }}", 0), "options": parameters{}}),
					set("again", "Again", 700, true, assignment{"label", "string", "={{ $json.name }}"}),
					total("sum", 800, "double", "sum"), respond("firstIncomingItem"),
				}, chain("Webhook", "Split", "Set", "Filter", "Again", "Summarize", "Respond"))
			},
			Payload: map[string]any{"rows": tenThousand}, Expect: map[string]any{"sum_double": 2 * tenThousandSum},
		},
		{
			Key: "fields", Title: "1,000 items, 30 computed fields each",
			Why: "30,000 expressions in one node",
			Document: func(string) map[string]any {
				assignments := make([]assignment, 30)
				for index := range assignments {
					assignments[index] = assignment{fmt.Sprintf("f%d", index), "number", fmt.Sprintf("={{ $json.qty + %d }}", index)}
				}
				return document("fields", []any{
					webhook("fields"), splitRows(), set("set", "Set", 400, false, assignments...), total("sum", 800, "f29", "sum"), respond("firstIncomingItem"),
				}, chain("Webhook", "Split", "Set", "Summarize", "Respond"))
			},
			Payload: map[string]any{"rows": thousand}, Expect: map[string]any{"sum_f29": thousandSum + 29*1000},
		},
		{
			Key: "longloop", Title: "Loop 1,000 items one at a time",
			Why: "a thousand trips round a loop, so over 2,000 node runs in one execution",
			Document: func(string) map[string]any {
				connections := chain("Webhook", "Split", "Loop")
				connections["Loop"] = outputs("Summarize", "Body")
				connections["Body"] = outputs("Loop")
				connections["Summarize"] = outputs("Respond")
				return document("longloop", []any{
					webhook("longloop"), splitRows(),
					exportNode("loop", "Loop", "n8n-nodes-base.splitInBatches", 3, 400, parameters{"batchSize": 1, "options": parameters{}}),
					set("body", "Body", 600, true, assignment{"double", "number", "={{ $json.qty * 2 }}"}),
					total("sum", 800, "double", "sum"), respond("firstIncomingItem"),
				}, connections)
			},
			Payload: map[string]any{"rows": thousand}, Expect: map[string]any{"sum_double": 2 * thousandSum},
		},
		{
			Key: "called", Title: "Call another workflow for each of 100 items",
			Why: "a sub-workflow per item, each an execution of its own",
			Document: func(string) map[string]any {
				return document("called", []any{
					webhook("called"), splitRows(),
					exportNode("call", "Call", "n8n-nodes-base.executeWorkflow", 1.1, 400, parameters{
						"source": "database", "workflowId": parameters{"__rl": true, "mode": "id", "value": childID}, "mode": "each", "options": parameters{},
					}),
					total("sum", 800, "double", "sum"), respond("firstIncomingItem"),
				}, chain("Webhook", "Split", "Call", "Summarize", "Respond"))
			},
			Child: func() map[string]any {
				return document("called child", []any{
					exportNode("start", "Start", "n8n-nodes-base.executeWorkflowTrigger", 1.1, 0, parameters{"inputSource": "passthrough"}),
					set("set", "Set", 200, true, assignment{"double", "number", "={{ $json.qty * 2 }}"}),
				}, chain("Start", "Set"))
			},
			Payload: map[string]any{"rows": hundred}, Expect: map[string]any{"sum_double": 2 * hundredSum},
		},
		{
			Key: "csv", Title: "5,000 rows to CSV and back",
			Why: "a file written from items and read into items again",
			Document: func(string) map[string]any {
				return document("csv", []any{
					webhook("csv"), splitRows(),
					exportNode("write", "Write", "n8n-nodes-base.convertToFile", 1.1, 400, parameters{"operation": "csv", "binaryPropertyName": "data", "options": parameters{}}),
					exportNode("read", "Read", "n8n-nodes-base.extractFromFile", 1, 600, parameters{"operation": "csv", "binaryPropertyName": "data", "options": parameters{}}),
					set("set", "Set", 700, false, assignment{"qty", "number", "={{ Number($json.qty) }}"}),
					total("sum", 800, "qty", "sum"), respond("firstIncomingItem"),
				}, chain("Webhook", "Split", "Write", "Read", "Set", "Summarize", "Respond"))
			},
			Payload: map[string]any{"rows": fiveThousand}, Expect: map[string]any{"sum_qty": fiveThousandSum},
		},
		{
			Key: "scripts", Title: "Ten Code nodes in a row, 200 items",
			Why: "what each further Code node adds",
			Document: func(string) map[string]any {
				nodes, names := []any{webhook("scripts"), splitRows()}, []string{"Webhook", "Split"}
				for index := range 10 {
					name := fmt.Sprintf("Code %d", index)
					nodes = append(nodes, code(fmt.Sprintf("code%d", index), name, 400+index*100, "return $input.all().map((item) => ({ json: { ...item.json, qty: item.json.qty + 1 } }));"))
					names = append(names, name)
				}
				return document("scripts", append(nodes, total("sum", 1500, "qty", "sum"), respond("firstIncomingItem")), chain(append(names, "Summarize", "Respond")...))
			},
			Payload: map[string]any{"rows": thousand[:200]}, Expect: map[string]any{"sum_qty": 600 + 10*200},
		},
	}
}

// canonical re-encodes a JSON text so two answers that differ only in key
// order or spacing compare equal.
func canonical(raw []byte) (string, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(value)
	return string(encoded), err
}

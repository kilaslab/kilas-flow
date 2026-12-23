package nodes

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
)

// harmless is a promise about losing a run. A name in it that no node has
// would be a promise about whatever takes that name later.
func TestHarmlessNamesNodesThatExist(t *testing.T) {
	registry := node.NewRegistry()
	if err := RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, definition := range registry.List() {
		known[definition.Type] = true
		if definition.Pauses && definition.Harmless != nil {
			t.Errorf("%s may wait and is called harmless", definition.Type)
		}
	}
	for name := range harmless {
		if !known[name] {
			t.Errorf("no node has the type %q", name)
		}
	}
}

func TestWhatANodeIsAskedToDoDecidesWhetherItIsHarmless(t *testing.T) {
	for _, test := range []struct {
		name       string
		nodeType   string
		parameters map[string]any
		want       bool
	}{
		{"code", JSCodeNodeType, map[string]any{"jsCode": "return items"}, true},
		{"code that asks somebody", JSCodeNodeType, map[string]any{"jsCode": "await this.helpers.httpRequest({url})"}, false},
		{"code that keeps something", JSCodeNodeType, map[string]any{"jsCode": "$getWorkflowStaticData('global').n++; return items"}, false},
		{"code from an expression", JSCodeNodeType, map[string]any{"jsCode": 7}, false},
		{"no code", JSCodeNodeType, nil, false},
		{"a select", PostgresNodeType, map[string]any{"operation": PostgresOperationSelect}, true},
		{"a query that reads", PostgresNodeType, map[string]any{"operation": PostgresOperationExecuteQuery, "query": "SELECT 1"}, true},
		{"a query that writes", PostgresNodeType, map[string]any{"operation": PostgresOperationExecuteQuery, "query": "DELETE FROM orders"}, false},
		{"a query that calls something", PostgresNodeType, map[string]any{"operation": PostgresOperationExecuteQuery, "query": "SELECT charge(1)"}, false},
		{"a query put together", PostgresNodeType, map[string]any{"operation": PostgresOperationExecuteQuery, "query": "={{ $json.sql }}"}, false},
		{"a query with a part put in", PostgresNodeType, map[string]any{"operation": PostgresOperationExecuteQuery, "query": "=SELECT * FROM orders WHERE {{ $json.clause }}"}, false},
		{"an insert", PostgresNodeType, map[string]any{"operation": "insert"}, false},
		{"an operation from an expression", PostgresNodeType, map[string]any{"operation": "={{ $json.do }}"}, false},
		{"a cache read", RedisNodeType, map[string]any{"operation": redisOperationGet}, true},
		{"a cache write", RedisNodeType, map[string]any{"operation": "set"}, false},
		{"a counter", RedisNodeType, map[string]any{"operation": "incr"}, false},
		{"redis by default", RedisNodeType, nil, false},
		{"rows read", DatastoreNodeType, map[string]any{"operation": DatastoreOperationGet}, true},
		{"rows added", DatastoreNodeType, map[string]any{"operation": DatastoreOperationInsert}, false},
	} {
		if got := harmless[test.nodeType](test.parameters); got != test.want {
			t.Errorf("%s: harmless = %v, want %v", test.name, got, test.want)
		}
	}
	for _, reaches := range []string{"kilasflow.httpRequest", ExecuteWorkflowNodeType, EmailSendNodeType, WaitNodeType} {
		if harmless[reaches] != nil {
			t.Errorf("%s is called harmless", reaches)
		}
	}
}

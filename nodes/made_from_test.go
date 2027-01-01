package nodes_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// fewerWorkflows is a called workflow that gives one item less than the n it is sent.
type fewerWorkflows struct{}

func (fewerWorkflows) InvokeWorkflow(_ context.Context, _ engine.ExecutionContext, call engine.WorkflowCall) (engine.WorkflowCallResult, error) {
	return engine.WorkflowCallResult{Items: make([]workflow.Item, int(call.Items[0].JSON["n"].(float64))-1)}, nil
}

// A step that gives no item for the first of three, one for the second and two for the
// third gives as many as it got. Which came from which is not their position.
func TestStepsThatGiveAnyNumberOfItemsSayWhichItemEachCameFrom(t *testing.T) {
	t.Parallel()
	server := servePages(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		count, _ := strconv.Atoi(r.URL.Query().Get("n"))
		rows := "[]"
		if r.URL.Query().Get("page") != "2" {
			rows = [...]string{"[]", "[]", `[{"id":1}]`, `[{"id":1},{"id":2}]`}[count]
		}
		_, _ = io.WriteString(w, rows)
	})
	store := datastoreEngine(t)
	table := datastoreTable(t, store, "Metrics")
	for _, score := range []float64{1, 2} {
		runDatastore(t, store, datastoreNode(t, datastoreRowParams(table, nodes.DatastoreOperationInsert, map[string]any{
			"columns": datastoreManualColumns(map[string]any{"title": "row", "score": score}),
		}), nil), workflow.NodeInput{})
	}
	credentials := manyCredentials{"lite": sqliteCredential(filepath.Join(t.TempDir(), "shop.db")).credential}
	guard := sqlnode.Guard{SQLite: sqlnode.SQLiteFiles{Unconfined: true}}
	const fewer = "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 3) SELECT x FROM c WHERE x < "

	steps := map[string]workflow.Node{
		"HTTP Request":            plainNode("step", "kilasflow.httpRequest", map[string]any{"method": "GET", "url": expr(server.URL + "/?n={{ $json.n }}")}),
		"HTTP Request with pages": plainNode("step", "kilasflow.httpRequest", byPage("", map[string]any{"url": expr(server.URL + "/?n={{ $json.n }}")})),
		"SQLite": {ID: "step", Name: "step", Type: nodes.SQLiteNodeType, TypeVersion: workflow.V(1), Credentials: map[string]string{"sqlite": "lite"},
			Parameters: map[string]any{"operation": "query", "statement": fewer + "?", "parameters": []any{expr("{{ $json.n }}")}}},
		"Data table": plainNode("step", nodes.DatastoreNodeType, datastoreRowParams(table, nodes.DatastoreOperationGet, map[string]any{
			"returnAll": true, "filters": datastoreConditions(map[string]any{"keyName": "score", "condition": "lt", "keyValue": expr("{{ $json.n }}")}),
		})),
		"Execute Sub-workflow": plainNode("step", nodes.ExecuteWorkflowNodeType, map[string]any{"workflowId": "wf_few", "itemsPerCall": "eachItem"}),
	}
	t.Run("Postgres", func(t *testing.T) {
		credential := liveCredential(t, "KILASFLOW_TEST_POSTGRES_DSN", "postgres").credential
		credentials["pg"] = credential
		guard.Policy.AllowedPrivateEndpoints = []string{credential.Fields["host"] + ":" + credential.Fields["port"]}
		steps["Postgres"] = workflow.Node{ID: "step", Name: "step", Type: nodes.PostgresNodeType, TypeVersion: workflow.V(2), Credentials: map[string]string{"postgres": "pg"},
			Parameters: map[string]any{"operation": "executeQuery", "query": "SELECT x FROM generate_series(1, $1::int - 1) AS x", "queryParameters": []any{expr("{{ $json.n }}")}}}
		steps["Postgres, together"] = withParameter(steps["Postgres"], "options", map[string]any{"queryBatching": "transaction"})
	})

	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Register(node.Definition{
		Type: "test.list", Version: workflow.V(1), DisplayName: "List", Category: "Test", Group: []node.NodeGroup{node.GroupTransform}, Icon: &node.NodeIcon{Light: "builtin:box"},
		Inputs:  []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}, ExecutorID: "test.list",
	}); err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), guard, nil, nil, nil, nodes.WithDatastoreEngine(store)); err != nil {
		t.Fatal(err)
	}
	numbers := []any{map[string]any{"n": 1.0}, map[string]any{"n": 2.0}, map[string]any{"n": 3.0}}
	if err := executors.Register("test.list", engine.ExecutorFunc(func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
		var items []workflow.Item
		for _, number := range numbers {
			items = append(items, workflow.Item{JSON: number.(map[string]any)})
		}
		return workflow.NodeOutput{items}, nil
	})); err != nil {
		t.Fatal(err)
	}

	for source, list := range map[string]workflow.Node{
		"Split Out": plainNode("list", nodes.SplitOutNodeType, map[string]any{"fieldToSplitOut": "numbers"}),
		// Its items have lost their origin, as the rows of one request have.
		"a list of its own": plainNode("list", "test.list", nil),
	} {
		for name, step := range steps {
			t.Run(name+" after "+source, func(t *testing.T) {
				read := plainNode("read", "kilasflow.set", map[string]any{"assignments": map[string]any{"n": expr("{{ $('list').item.json.n }}")}})
				ir, err := workflow.Compile(wired([]workflow.Node{trigger, list, step, read}, "start>list", "list>step", "step>read"), catalog)
				if err != nil {
					t.Fatal(err)
				}
				request := datastoreRequest()
				request.Input, request.Credentials, request.Workflows = workflow.Item{JSON: map[string]any{"numbers": numbers}}, credentials, fewerWorkflows{}
				result, err := engine.NewRunner(executors).Run(t.Context(), ir, request)
				if err != nil {
					t.Fatal(err)
				}
				var got []any
				for _, item := range lastOutput(result, "read", 0) {
					got = append(got, item.JSON["n"])
				}
				want := "[2 3 3]"
				if strings.HasPrefix(name, "Postgres") {
					// A statement without a row gives an item that says so.
					want = "[1 2 3 3]"
				}
				if fmt.Sprint(got) != want {
					t.Errorf("the items read %v, want %s", got, want)
				}
			})
		}
	}
}

func withParameter(step workflow.Node, key string, value any) workflow.Node {
	parameters := map[string]any{key: value}
	for name, kept := range step.Parameters {
		parameters[name] = kept
	}
	step.Parameters = parameters
	return step
}

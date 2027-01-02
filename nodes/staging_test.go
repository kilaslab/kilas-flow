package nodes_test

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func stagingNode(id, kind string, parameters map[string]any, credentials map[string]string) workflow.Node {
	return workflow.Node{ID: id, Name: strings.ToUpper(id), Type: kind, TypeVersion: workflow.V(1), Parameters: parameters, Credentials: credentials}
}

func TestStagingNeedsNamesWhatEachNodeUses(t *testing.T) {
	expression := map[string]any{"mode": "expression", "value": "{{ $json.id }}"}
	off := stagingNode("off", nodes.ExecuteCommandNodeType, nil, map[string]string{"httpHeaderAuth": "cred_off"})
	off.Disabled = true
	document := workflow.Document{Nodes: []workflow.Node{
		stagingNode("ask", "kilasflow.httpRequest", nil, map[string]string{"httpHeaderAuth": "cred_1", "httpBasicAuth": " "}),
		stagingNode("again", "kilasflow.httpRequest", nil, map[string]string{"httpHeaderAuth": "cred_1"}),
		stagingNode("table", nodes.DatastoreNodeType, map[string]any{"dataTableId": datastoreLocator("list", "ds_1")}, nil),
		stagingNode("named", nodes.DatastoreNodeType, map[string]any{"dataTableId": datastoreLocator("name", "Orders")}, nil),
		stagingNode("tool", nodes.DatastoreToolNodeType, map[string]any{"dataTableId": datastoreLocator("id", "ds_1")}, nil),
		stagingNode("chosen", nodes.DatastoreNodeType, map[string]any{"dataTableId": map[string]any{"__rl": true, "mode": "id", "value": expression}}, nil),
		stagingNode("blank", nodes.DatastoreNodeType, nil, nil),
		stagingNode("call", nodes.ExecuteWorkflowNodeType, map[string]any{"workflowId": datastoreLocator("id", "wf_2")}, nil),
		stagingNode("vectors", nodes.VectorStoreNodeType, map[string]any{"collection": "docs"}, nil),
		stagingNode("any", nodes.VectorStoreNodeType, map[string]any{"collection": expression}, nil),
		stagingNode("self", nodes.KilasFlowNodeType, nil, nil),
		stagingNode("file", nodes.ReadWriteFileNodeType, nil, nil),
		stagingNode("shell", nodes.ExecuteCommandNodeType, nil, nil),
		stagingNode("coder", nodes.CodingAgentNodeType, nil, nil),
		off,
	}}
	used := func(ids ...string) []nodes.StagingNeedNode {
		var users []nodes.StagingNeedNode
		for _, id := range ids {
			users = append(users, nodes.StagingNeedNode{ID: id, Name: strings.ToUpper(id)})
		}
		return users
	}
	want := []nodes.StagingNeed{
		{Kind: workflow.StagingCredential, ID: "cred_1", CredentialType: "httpHeaderAuth", Nodes: used("ask", "again")},
		{Kind: workflow.StagingDataTable, ID: "ds_1", Nodes: used("table", "tool")},
		{Kind: workflow.StagingDataTable, ID: "Orders", ByName: true, Nodes: used("named")},
		{Kind: workflow.StagingDataTable, Nodes: used("chosen")},
		{Kind: workflow.StagingWorkflow, ID: "wf_2", Nodes: used("call")},
		{Kind: workflow.StagingCollection, ID: "docs", Nodes: used("vectors")},
		{Kind: workflow.StagingCollection, Nodes: used("any")},
		{Kind: workflow.StagingShared, ID: workflow.StagingSharesWorkspace, Nodes: used("self")},
		{Kind: workflow.StagingShared, ID: workflow.StagingSharesFiles, Nodes: used("file")},
		{Kind: workflow.StagingShared, ID: workflow.StagingSharesCommands, Nodes: used("shell", "coder")},
	}
	got := nodes.StagingNeeds(document)
	if len(got) != len(want) {
		t.Fatalf("needs = %+v", got)
	}
	for index := range want {
		if !reflect.DeepEqual(got[index], want[index]) {
			t.Errorf("need %d = %+v, want %+v", index, got[index], want[index])
		}
	}
}

// Whatever a server hands the nodes to work with is either kept apart on staging
// or has a reason not to be. A new option fails here until somebody has thought
// about it.
func TestEveryStoreTheNodesAreGivenIsKeptApartOnStaging(t *testing.T) {
	known := map[string]string{
		"WithDatastoreEngine": "gate: stagedDatastoreStore",
		"WithVectorStore":     "gate: StagingScope.Collection",
		"WithFilesRoot":       "named by StagingNeeds: files",
		"WithCommands":        "named by StagingNeeds: commands",
		"WithCodingAgents":    "named by StagingNeeds: commands",
		"WithRedisPool":       "connections, each made from a credential the engine gates",
		"WithNodeCatalog":     "holds no data",
		"WithJSRunner":        "holds no data",
		"WithoutJavaScript":   "holds no data",
		"WithPython":          "holds no data",
		"WithoutPython":       "holds no data",
		"WithCodeCaches":      "compiled code, by what it says",
		"WithDatabaseCeiling": "a limit",
		"WithModelTimeout":    "a limit",
	}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), source, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range file.Decls {
			function, is := declaration.(*ast.FuncDecl)
			if !is || function.Recv != nil || function.Type.Results == nil || len(function.Type.Results.List) != 1 {
				continue
			}
			if result, is := function.Type.Results.List[0].Type.(*ast.Ident); !is || result.Name != "ExecutorOption" {
				continue
			}
			found++
			if known[function.Name.Name] == "" {
				t.Errorf("%s gives the nodes something: say what keeps staging out of production's, or why nothing has to", function.Name.Name)
			}
		}
	}
	if found != len(known) {
		t.Errorf("found %d options, and know %d", found, len(known))
	}
}

func stagingRequest(scope workflow.StagingScope) engine.Request {
	request := datastoreRequest()
	request.Execution.Staging = &scope
	return request
}

func datastoreTitles(t *testing.T, store *datastore.Engine, id string) string {
	t.Helper()
	page, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	titles := make([]string, 0, len(page.Rows))
	for _, row := range page.Rows {
		title, _ := row["title"].(string)
		titles = append(titles, title)
	}
	return strings.Join(titles, ",")
}

// Every operation of the Data table node works on the stand-in, whether the
// workflow names the table by its id or its name, and production's rows stay.
func TestTheDataTableNodeWorksOnTheStandIn(t *testing.T) {
	store := datastoreEngine(t)
	ctx := context.Background()
	live, test, other := datastoreTable(t, store, "Orders"), datastoreTable(t, store, "Orders test"), datastoreTable(t, store, "Customers")
	seed := func(id, title string) {
		if _, err := store.Insert(ctx, "tenant-a", id, map[string]any{"title": title, "score": 1}); err != nil {
			t.Fatal(err)
		}
	}
	seed(live, "live")
	seed(other, "other")
	scope := workflow.StagingScope{DataTables: map[string]string{live: test}}
	run := func(parameters map[string]any, scope workflow.StagingScope) (workflow.NodeOutput, error) {
		return nodes.NewDatastoreExecutor(store).Execute(ctx, datastoreNode(t, parameters, nil), workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, stagingRequest(scope))
	}
	matching := func(title string) map[string]any {
		return datastoreConditions(map[string]any{"keyName": "title", "condition": "eq", "keyValue": title})
	}
	byName := datastoreRowParams("", nodes.DatastoreOperationInsert, map[string]any{
		"dataTableId": datastoreLocator("name", "Orders"), "columns": datastoreManualColumns(map[string]any{"title": "named"}),
	})
	steps := []struct {
		name       string
		parameters map[string]any
		rows       string
	}{
		{"insert", datastoreRowParams(live, nodes.DatastoreOperationInsert, map[string]any{"columns": datastoreManualColumns(map[string]any{"title": "live"})}), "live"},
		{"insert by name", byName, "live,named"},
		{"update", datastoreRowParams(live, nodes.DatastoreOperationUpdate, map[string]any{"filters": matching("live"), "columns": datastoreManualColumns(map[string]any{"title": "changed"})}), "changed,named"},
		{"upsert", datastoreRowParams(live, nodes.DatastoreOperationUpsert, map[string]any{"filters": matching("new"), "columns": datastoreManualColumns(map[string]any{"title": "new"})}), "changed,named,new"},
		{"delete", datastoreRowParams(live, nodes.DatastoreOperationDelete, map[string]any{"filters": matching("changed")}), "named,new"},
		{"clear", map[string]any{"resource": "table", "operation": nodes.DatastoreOperationClearTable, "dataTableId": datastoreLocator("id", live)}, ""},
	}
	for _, step := range steps {
		if _, err := run(step.parameters, scope); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := datastoreTitles(t, store, test); got != step.rows {
			t.Errorf("after %s the test table has %q, want %q", step.name, got, step.rows)
		}
		if got := datastoreTitles(t, store, live); got != "live" {
			t.Fatalf("after %s production's table has %q", step.name, got)
		}
	}
	// What nobody chose for is refused, read or written, and so is a new table.
	refused := map[string]map[string]any{
		"another table":   datastoreRowParams(other, nodes.DatastoreOperationGet, nil),
		"another by name": datastoreRowParams("", nodes.DatastoreOperationGet, map[string]any{"dataTableId": datastoreLocator("name", "Customers")}),
		"rename":          {"resource": "table", "operation": nodes.DatastoreOperationRenameTable, "dataTableId": datastoreLocator("id", other), "name": "Mine"},
		"drop":            {"resource": "table", "operation": nodes.DatastoreOperationDeleteTable, "dataTableId": datastoreLocator("id", other)},
		"create":          {"resource": "table", "operation": nodes.DatastoreOperationCreateTable, "name": "New", "columns": map[string]any{"column": []any{map[string]any{"name": "a", "type": "string"}}}},
	}
	for name, parameters := range refused {
		if output, err := run(parameters, scope); !errors.Is(err, workflow.ErrStagingRefused) {
			t.Errorf("%s: %v, %v; want it refused", name, output, err)
		}
	}
	if got := datastoreTitles(t, store, other); got != "other" {
		t.Errorf("the table nobody chose has %q", got)
	}
	// Shared on purpose, it is production's own.
	shared := datastoreRowParams(live, nodes.DatastoreOperationInsert, map[string]any{"columns": datastoreManualColumns(map[string]any{"title": "on purpose"})})
	if _, err := run(shared, workflow.StagingScope{DataTables: map[string]string{live: live}}); err != nil {
		t.Fatal(err)
	}
	if got := datastoreTitles(t, store, live); got != "live,on purpose" {
		t.Errorf("the shared table has %q", got)
	}
}

// An agent's data table tool is bound to the stand-in when it is made, and again
// when the model calls it.
func TestTheDataTableToolWorksOnTheStandIn(t *testing.T) {
	store := datastoreToolCustomers()
	store.addTable("tenant-a", "ds_test", "customers test", datastoreToolColumnsFor("name", "city", "plan"), nil)
	scope := &workflow.StagingScope{DataTables: map[string]string{"ds_customers": "ds_test"}}
	request := func(scope *workflow.StagingScope) engine.Request {
		return engine.Request{Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a", WorkflowID: "wf_tool~staging", Staging: scope}}
	}
	ir := datastoreToolIR(t, "Customers", datastoreToolParams(nodes.DatastoreOperationInsert, map[string]any{"columns": datastoreManualColumns(map[string]any{"name": datastoreToolFromAI("$fromAI('name')")})}))
	executor := nodes.NewDatastoreToolExecutor(store)
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{}, request(scope))
	if err != nil {
		t.Fatal(err)
	}
	descriptor, _ := output[0][0].JSON["$ai"].(map[string]any)
	if _, err := executor.Execute(context.Background(), ir, workflow.NodeInput{}, request(&workflow.StagingScope{})); !errors.Is(err, workflow.ErrStagingRefused) {
		t.Errorf("a tool on a table nobody chose: %v", err)
	}

	if _, _, err := datastoreToolAgentOn(t, store, descriptor, `{"name":"Dewi"}`, scope); err != nil {
		t.Fatal(err)
	}
	if test, live := store.rowsOf("tenant-a", "ds_test"), store.rowsOf("tenant-a", "ds_customers"); len(test) != 1 || test[0]["name"] != "Dewi" || len(live) != 3 {
		t.Errorf("the test table has %v, production's %d rows", test, len(live))
	}
	// A descriptor made for production does not open production's table.
	production := datastoreToolDescriptor(t, store, ir, "tenant-a")
	_, _, _ = datastoreToolAgentOn(t, store, production, `{"name":"Dewi"}`, &workflow.StagingScope{DataTables: map[string]string{"ds_other": "ds_test"}})
	if live := store.rowsOf("tenant-a", "ds_customers"); len(live) != 3 {
		t.Errorf("production's table has %d rows after a staging call", len(live))
	}
}

// recordedVectors remembers which collection it was asked for.
type recordedVectors struct {
	nodes.VectorStore
	asked []string
}

func (store *recordedVectors) CheckAvailable(context.Context) error { return nil }

func (store *recordedVectors) Delete(_ context.Context, _, collection string, _ []string) (int64, error) {
	store.asked = append(store.asked, collection)
	return 1, nil
}

func TestTheVectorStoreWorksOnTheStandIn(t *testing.T) {
	store := &recordedVectors{VectorStore: nodes.NewDisabledVectorStore("only deletes")}
	executor := nodes.NewVectorStoreExecutor(store)
	run := func(scope *workflow.StagingScope, operation string) error {
		request := vectorTenantRequest(nil)
		request.Execution.Staging = scope
		ir := vectorRequest(nodes.VectorStoreNodeType, map[string]any{"operation": operation, "collection": "docs", "ids": `["a"]`}, nil)
		_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
		return err
	}
	for _, operation := range []string{"delete", "search", "insert"} {
		if err := run(&workflow.StagingScope{}, operation); !errors.Is(err, workflow.ErrStagingRefused) {
			t.Errorf("%s in a collection nobody chose for: %v", operation, err)
		}
	}
	for _, scope := range []*workflow.StagingScope{{Collections: map[string]string{"docs": "docs-test"}}, nil} {
		if err := run(scope, "delete"); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(store.asked, ","); got != "docs-test,docs" {
		t.Errorf("asked for %s", got)
	}
}

func TestTheKilasFlowNodeIsRefusedOnStaging(t *testing.T) {
	executor := flowExecutor(t, nodes.KilasFlowExecutorID)
	for _, allowed := range []bool{false, true} {
		scope := &workflow.StagingScope{}
		if allowed {
			scope.Allow = []string{workflow.StagingSharesWorkspace}
		}
		request := engine.Request{Execution: engine.ExecutionContext{TenantID: "tenant-a", WorkflowID: "wf_self", Staging: scope}, Workspace: kilasFlowFixture()}
		_, err := executor.Execute(context.Background(), flowNode(t, nodes.KilasFlowNodeType, map[string]any{}), workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, request)
		if errors.Is(err, workflow.ErrStagingRefused) == allowed || allowed && err != nil {
			t.Errorf("allowed %v: %v", allowed, err)
		}
	}
}

package nodes_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func datastoreEngine(t *testing.T) *datastore.Engine {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "node-datastore.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	store, err := datastore.NewEngine(db, "")
	if err != nil {
		t.Fatalf("datastore.NewEngine() error = %v", err)
	}
	return store
}

func datastoreTable(t *testing.T, store *datastore.Engine, name string) string {
	t.Helper()
	definition, err := store.Create(context.Background(), "tenant-a", name,
		[]datastore.ColumnInput{{Name: "title", Type: "string"}, {Name: "score", Type: "number"}})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	return definition.ID
}

func datastoreNode(t *testing.T, parameters map[string]any, settings map[string]any) workflow.IRNode {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Lookup(nodes.DatastoreNodeType, workflow.V(1))
	if !found {
		t.Fatalf("node type %q is not registered", nodes.DatastoreNodeType)
	}
	return workflow.IRNode{
		ID: "ds-1", Name: "Data table", Type: nodes.DatastoreNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Settings: settings, Definition: definition,
	}
}

func datastoreRequest() engine.Request {
	return engine.Request{Execution: engine.ExecutionContext{TenantID: "tenant-a"}}
}

func datastoreLocator(mode, value string) map[string]any {
	return property.WriteLocator(property.Locator{Mode: mode, Value: value})
}

func datastoreConditions(rows ...map[string]any) map[string]any {
	list := make([]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, row)
	}
	return map[string]any{"conditions": list}
}

func datastoreRowParams(id string, operation string, extra map[string]any) map[string]any {
	parameters := map[string]any{
		"resource": "row", "operation": operation, "dataTableId": datastoreLocator("id", id),
	}
	for key, value := range extra {
		parameters[key] = value
	}
	return parameters
}

func datastoreManualColumns(values map[string]any) map[string]any {
	return map[string]any{"mappingMode": property.MappingManual, "value": values}
}

func runDatastore(t *testing.T, store *datastore.Engine, ir workflow.IRNode, input workflow.NodeInput) workflow.NodeOutput {
	t.Helper()
	executor := nodes.NewDatastoreExecutor(store)
	output, err := executor.Execute(context.Background(), ir, input, datastoreRequest())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	return output
}

func TestDatastoreNodeResolvesWithItsExecutorBound(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Resolve(nodes.DatastoreNodeType, workflow.V(1))
	if !found {
		t.Fatalf("node type %q is not registered", nodes.DatastoreNodeType)
	}
	if definition.Version.Compare(workflow.V(1)) != 0 {
		t.Fatalf("version = %v, want 1", definition.Version)
	}
	if definition.ExecutorID != nodes.DatastoreExecutorID {
		t.Fatalf("executor = %q, want %q", definition.ExecutorID, nodes.DatastoreExecutorID)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, nil, nil, nil,
		nodes.WithDatastoreEngine(datastoreEngine(t))); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	if _, found := executors.Lookup(nodes.DatastoreExecutorID); !found {
		t.Fatalf("executor %q is not bound", nodes.DatastoreExecutorID)
	}
}

// A limit of 0, such as what is left of a quota, read the 50 rows of the default.
func TestDatastoreGetTakesTheLimitItsExpressionGives(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Customers")
	for index := range 60 {
		if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"score": float64(index)}); err != nil {
			t.Fatal(err)
		}
	}
	marker := func(template string) any { return map[string]any{"mode": "expression", "value": template} }
	for name, test := range map[string]struct {
		limit any
		all   bool
		rows  int
		err   string
	}{
		"nothing left":  {marker("{{ $json.quota - $json.sent }}"), false, 0, ""},
		"some left":     {marker("{{ $json.quota - $json.sent + 7 }}"), false, 7, ""},
		"a text":        {marker("{{ '7' }}"), false, 7, ""},
		"below 0":       {marker("{{ $json.sent - 101 }}"), false, 0, `"Limit per input row" must be a number of 0 or more, not "-1"`},
		"not there":     {marker("{{ $json.gone }}"), false, 0, `"Limit per input row" must be a number of 0 or more, not empty`},
		"a word":        {marker("{{ 'ten' }}"), false, 0, `"Limit per input row" must be a number of 0 or more, not "ten"`},
		"return all":    {marker("{{ $json.gone }}"), true, 60, ""},
		"more than all": {marker("{{ 1e19 }}"), false, 60, ""},
		"typed 0":       {0.0, false, 50, ""},
		"typed -1":      {-1.0, false, 50, ""},
		"an empty box":  {"", false, 50, ""},
		"no such value": {nil, false, 50, ""},
	} {
		output, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet,
			map[string]any{"limitPerInputRow": test.limit, "returnAll": test.all}), nil),
			workflow.NodeInput{"main": {{JSON: map[string]any{"quota": 100.0, "sent": 100.0}}}}, datastoreRequest())
		if test.err != "" {
			if err == nil || !strings.Contains(err.Error(), test.err) {
				t.Errorf("%s: error = %v, want %s", name, err, test.err)
			}
			continue
		}
		if err != nil || len(output[0]) != test.rows {
			t.Errorf("%s: %d rows, %v, want %d", name, len(output[0]), err, test.rows)
		}
	}
}

// A limit written into the node that no read could honour is refused when it is
// saved: at run it was replaced by 50, or by every row.
func TestDatastoreGetRefusesALimitItCannotHonourWhenSaved(t *testing.T) {
	// Beside TestDatastoreGetTakesTheLimitItsExpressionGives, which runs the
	// node and never validates it.
	t.Parallel()
	definition := datastoreNode(t, nil, nil).Definition
	validate := func(limit any, returnAll bool) error {
		return checkOnTheWayIn(definition.Validate, definition.ValidateNew, workflow.Node{Parameters: datastoreRowParams("ds", nodes.DatastoreOperationGet,
			map[string]any{"limitPerInputRow": limit, "returnAll": returnAll})})
	}
	for _, limit := range []any{"abc", 0.0, -1.0, 1.5, "0"} {
		if err := validate(limit, false); err == nil || !strings.Contains(err.Error(), "limitPerInputRow must be a whole number") {
			t.Errorf("Validate(limit %#v) = %v, want it refused", limit, err)
		}
		if err := validate(limit, true); err != nil {
			t.Errorf("Validate(limit %#v, return all) = %v, want the hidden limit ignored", limit, err)
		}
	}
	for _, limit := range []any{1.0, 50, "7", "", nil, map[string]any{"mode": "expression", "value": "{{ 0 }}"}} {
		if err := validate(limit, false); err != nil {
			t.Errorf("Validate(limit %#v) = %v, want it accepted", limit, err)
		}
	}
	// A data table tool takes its limit from the model and never reads this one.
	parameters := datastoreToolParams("get", map[string]any{"limitPerInputRow": 0.0})
	if err := datastoreToolIR(t, "find", parameters).Definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
		t.Errorf("Validate(tool) = %v, want a limit it ignores accepted", err)
	}
}

// Get with Order By returns rows in the panel's order, ties by id, and the
// per-row limit takes the first rows of that order.
func TestDatastoreGetOrderBy(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Metrics")
	for _, row := range []map[string]any{
		{"title": "c", "score": 2.0}, {"title": "a", "score": 9.0}, {"title": "b", "score": 2.0}, {"title": "d"},
	} {
		runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
			"columns": datastoreManualColumns(row),
		}), nil), workflow.NodeInput{})
	}
	orderBy := map[string]any{"values": []any{
		map[string]any{"keyName": "score", "direction": "desc"},
		map[string]any{"keyName": "title"},
	}}
	titles := func(out workflow.NodeOutput) string {
		var got []string
		for _, item := range out[0] {
			got = append(got, fmt.Sprint(item.JSON["title"]))
		}
		return strings.Join(got, ",")
	}
	all := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet, map[string]any{
		"orderBy": orderBy, "returnAll": true,
	}), nil), workflow.NodeInput{})
	if got := titles(all); got != "a,b,c,d" {
		t.Fatalf("ordered get = %s, want a,b,c,d (score desc, empty last, then title)", got)
	}
	top := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet, map[string]any{
		"orderBy": orderBy, "limitPerInputRow": 2,
	}), nil), workflow.NodeInput{})
	if got := titles(top); got != "a,b" {
		t.Fatalf("top 2 = %s, want a,b", got)
	}
	for name, bad := range map[string]any{
		"unknown column": map[string]any{"values": []any{map[string]any{"keyName": "nope"}}},
		"bad direction":  map[string]any{"values": []any{map[string]any{"keyName": "title", "direction": "up"}}},
		"no column":      map[string]any{"values": []any{map[string]any{"direction": "asc"}}},
	} {
		_, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet, map[string]any{
			"orderBy": bad, "returnAll": true,
		}), nil), workflow.NodeInput{}, datastoreRequest())
		if err == nil {
			t.Errorf("%s: accepted, want an error", name)
		}
	}
}

func TestDatastoreRowInsertGetUpdateUpsertDelete(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Metrics")

	inserted := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
		"columns": datastoreManualColumns(map[string]any{"title": "hello", "score": 3.0}),
	}), nil), workflow.NodeInput{})
	if len(inserted[0]) != 1 || inserted[0][0].JSON["title"] != "hello" {
		t.Fatalf("insert output = %+v, want the hello row", inserted)
	}

	got := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet, map[string]any{
		"match": "any",
		"filters": datastoreConditions(map[string]any{
			"keyName": "title", "condition": "eq", "keyValue": "hello",
		}),
		"returnAll": true,
	}), nil), workflow.NodeInput{})
	if len(got[0]) != 1 || got[0][0].JSON["score"] != 3.0 {
		t.Fatalf("get output = %+v, want the one hello row", got)
	}

	updated := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationUpdate, map[string]any{
		"match": "all",
		"filters": datastoreConditions(map[string]any{
			"keyName": "title", "condition": "eq", "keyValue": "hello",
		}),
		"columns": datastoreManualColumns(map[string]any{"score": 9.0}),
	}), nil), workflow.NodeInput{})
	if len(updated[0]) != 1 || updated[0][0].JSON["score"] != 9.0 {
		t.Fatalf("update output = %+v, want score 9", updated)
	}

	upserted := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationUpsert, map[string]any{
		"match": "any",
		"filters": datastoreConditions(map[string]any{
			"keyName": "title", "condition": "eq", "keyValue": "fresh",
		}),
		"columns": datastoreManualColumns(map[string]any{"title": "fresh", "score": 1.0}),
	}), nil), workflow.NodeInput{})
	if len(upserted[0]) != 1 || upserted[0][0].JSON["title"] != "fresh" {
		t.Fatalf("upsert output = %+v, want the inserted fresh row", upserted)
	}

	deleted := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationDelete, map[string]any{
		"match": "any",
		"filters": datastoreConditions(map[string]any{
			"keyName": "title", "condition": "eq", "keyValue": "fresh",
		}),
	}), nil), workflow.NodeInput{})
	if len(deleted[0]) != 1 {
		t.Fatalf("delete output = %+v, want the removed row", deleted)
	}
	remaining, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(remaining.Rows) != 1 || remaining.Rows[0]["title"] != "hello" {
		t.Fatalf("remaining rows = %+v, want only hello", remaining.Rows)
	}
}

func TestDatastoreRowBranchesRouteToTheirPort(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Branches")
	if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"title": "present"}); err != nil {
		t.Fatalf("Insert() error = %v", err)
	}
	branch := func(operation, title string) workflow.NodeOutput {
		return runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, operation, map[string]any{
			"match": "any",
			"filters": datastoreConditions(map[string]any{
				"keyName": "title", "condition": "eq", "keyValue": title,
			}),
		}), nil), workflow.NodeInput{})
	}
	exists := branch(nodes.DatastoreOperationIfExists, "present")
	if len(exists) != 2 || len(exists[0]) != 1 || len(exists[1]) != 0 {
		t.Fatalf("if-exists on a present row = %v items per port, want 1 and 0", portSizes(exists))
	}
	missing := branch(nodes.DatastoreOperationIfExists, "absent")
	if len(missing) != 2 || len(missing[0]) != 0 || len(missing[1]) != 1 {
		t.Fatalf("if-exists on an absent row = %v items per port, want 0 and 1", portSizes(missing))
	}
	// If Not Exists is the same fork with its test inverted: the item passes
	// on the first port when the table holds no match, and on the second when
	// it does. Either way the tested item is what leaves, since there is no
	// matched row to emit.
	notExists := branch(nodes.DatastoreOperationIfNotExists, "absent")
	if len(notExists) != 2 || len(notExists[0]) != 1 || len(notExists[1]) != 0 {
		t.Fatalf("if-not-exists on an absent row = %v items per port, want 1 and 0", portSizes(notExists))
	}
	notExistsPresent := branch(nodes.DatastoreOperationIfNotExists, "present")
	if len(notExistsPresent) != 2 || len(notExistsPresent[0]) != 0 || len(notExistsPresent[1]) != 1 {
		t.Fatalf("if-not-exists on a present row = %v items per port, want 0 and 1", portSizes(notExistsPresent))
	}
}

func portSizes(output workflow.NodeOutput) []int {
	sizes := make([]int, 0, len(output))
	for _, port := range output {
		sizes = append(sizes, len(port))
	}
	return sizes
}

func TestDatastoreTableCreateListRenameClearDelete(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	executor := nodes.NewDatastoreExecutor(store)
	run := func(parameters map[string]any) workflow.NodeOutput {
		t.Helper()
		output, err := executor.Execute(context.Background(),
			datastoreNode(t, parameters, nil), workflow.NodeInput{}, datastoreRequest())
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		return output
	}
	table := func(operation string, extra map[string]any) map[string]any {
		parameters := map[string]any{"resource": "table", "operation": operation}
		for key, value := range extra {
			parameters[key] = value
		}
		return parameters
	}

	created := run(table(nodes.DatastoreOperationCreateTable, map[string]any{"name": "Lifecycle"}))
	id, _ := created[0][0].JSON["id"].(string)
	if id == "" {
		t.Fatalf("create output = %+v, want an id", created)
	}
	listed := run(table(nodes.DatastoreOperationListTables, nil))
	if len(listed[0]) != 1 || listed[0][0].JSON["name"] != "Lifecycle" {
		t.Fatalf("list output = %+v, want the Lifecycle table", listed)
	}
	renamed := run(table(nodes.DatastoreOperationRenameTable, map[string]any{
		"dataTableId": datastoreLocator("id", id), "name": "Renamed",
	}))
	if renamed[0][0].JSON["name"] != "Renamed" {
		t.Fatalf("rename output = %+v, want Renamed", renamed)
	}
	// A table create is name-only, so the column arrives through its own
	// call before the By-Name insert below proves the name locator.
	if err := store.AddColumn(context.Background(), "tenant-a", id, datastore.ColumnInput{Name: "title", Type: "string"}); err != nil {
		t.Fatalf("AddColumn() error = %v", err)
	}
	byName := runDatastore(t, store, datastoreNode(t, datastoreRowParams("", nodes.DatastoreOperationInsert, map[string]any{
		"dataTableId": datastoreLocator("name", "Renamed"),
		"columns":     datastoreManualColumns(map[string]any{"title": "v"}),
	}), nil), workflow.NodeInput{})
	if len(byName[0]) != 1 || byName[0][0].JSON["title"] != "v" {
		t.Fatalf("by-name insert = %+v, want the v row", byName)
	}
	cleared := run(table(nodes.DatastoreOperationClearTable, map[string]any{
		"dataTableId": datastoreLocator("id", id),
	}))
	if cleared[0][0].JSON["deleted"] != 1.0 {
		t.Fatalf("clear output = %+v, want deleted 1", cleared)
	}
	dropped := run(table(nodes.DatastoreOperationDeleteTable, map[string]any{
		"dataTableId": datastoreLocator("id", id),
	}))
	if dropped[0][0].JSON["id"] != id {
		t.Fatalf("delete output = %+v, want the id", dropped)
	}
	if _, err := store.GetDatastore(context.Background(), "tenant-a", id); err == nil {
		t.Fatal("GetDatastore after drop = nil, want unknown")
	}
}

func TestDatastoreAutoMappingTakesTheItemsColumns(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Auto")
	output := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
		"columns": map[string]any{"mappingMode": property.MappingAuto},
	}), nil), workflow.NodeInput{"main": []workflow.Item{
		{JSON: map[string]any{"title": "auto", "score": 2.0, "unmapped": "dropped"}},
	}})
	if len(output[0]) != 1 {
		t.Fatalf("output = %+v, want one row", output)
	}
	if output[0][0].JSON["title"] != "auto" {
		t.Fatalf("row = %+v, want the item's title", output[0][0].JSON)
	}
	if _, present := output[0][0].JSON["unmapped"]; present {
		t.Fatalf("row = %+v, want the unmapped field dropped", output[0][0].JSON)
	}
}

func TestDatastoreColumnExpressionsAreRefusedAtSaveAndAtRun(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	marker := map[string]any{"mode": "expression", "value": "{{ $json.column }}"}
	parameters := map[string]any{
		"resource": "row", "operation": nodes.DatastoreOperationGet, "match": "any",
		"dataTableId": datastoreLocator("id", "datastore_x"),
		"filters":     datastoreConditions(map[string]any{"keyName": marker, "condition": "eq", "keyValue": "hello"}),
	}
	_, err := workflow.Compile(datastoreDocument(parameters), registry)
	if err == nil || !strings.Contains(err.Error(), "filters.conditions[0].keyName") {
		t.Fatalf("Compile() = %v, want a refusal naming filters.conditions[0].keyName", err)
	}

	// The run-time backstop, against the unresolved parameters: a body that
	// supplies the column name resolves after compilation, so only the
	// pre-resolve check can see it.
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Guarded")
	executor := nodes.NewDatastoreExecutor(store)
	ir := datastoreNode(t, parameters, nil)
	ir.Parameters["dataTableId"] = datastoreLocator("id", id)
	_, err = executor.Execute(context.Background(), ir, workflow.NodeInput{"main": []workflow.Item{
		{JSON: map[string]any{"column": "title"}},
	}}, datastoreRequest())
	if err == nil || !strings.Contains(err.Error(), "filters.conditions[0].keyName") {
		t.Fatalf("Execute() = %v, want a refusal naming filters.conditions[0].keyName", err)
	}
	remaining, listErr := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
	if listErr != nil {
		t.Fatalf("List() error = %v", listErr)
	}
	if len(remaining.Rows) != 0 {
		t.Fatalf("rows = %+v, want the refused run to commit nothing", remaining.Rows)
	}
}

// datastoreDocument is a manual trigger feeding one Data table step node with
// the given parameters, for proving what a save refuses.
func datastoreDocument(parameters map[string]any) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_ds", Name: "Datastore",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "ds", Name: "Data table", Type: nodes.DatastoreNodeType, TypeVersion: workflow.V(1),
				Parameters: parameters},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "ds", Port: "main"},
		}},
		Settings: map[string]any{},
	}
}

// TestDatastoreConditionTakesItsColumnAndOperatorFromTheNode proves an
// incoming item supplies only a condition's value. A condition row written as
// one expression, or an operator written as one, resolves its column and
// comparison from the item, so a webhook body could turn "delete the row
// titled keep" into "delete every row not titled keep". Both are refused at
// save and again at run, before anything resolves, and nothing is deleted;
// the same body against a value expression deletes exactly the row it names.
func TestDatastoreConditionTakesItsColumnAndOperatorFromTheNode(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	marker := func(template string) map[string]any {
		return map[string]any{"mode": "expression", "value": template}
	}
	// The attacker's body: a value, and the column and operator it would
	// like the condition to use with it.
	body := workflow.NodeInput{"main": []workflow.Item{
		{JSON: map[string]any{"column": "title", "op": "neq", "value": "keep"}},
	}}
	seeded := func(t *testing.T) (*datastore.Engine, string) {
		t.Helper()
		store := datastoreEngine(t)
		id := datastoreTable(t, store, "Guarded")
		for _, title := range []string{"keep", "drop", "other"} {
			if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"title": title}); err != nil {
				t.Fatalf("Insert(%s) error = %v", title, err)
			}
		}
		return store, id
	}
	titles := func(t *testing.T, store *datastore.Engine, id string) string {
		t.Helper()
		page, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		names := make([]string, 0, len(page.Rows))
		for _, row := range page.Rows {
			names = append(names, fmt.Sprint(row["title"]))
		}
		return strings.Join(names, ",")
	}

	cases := []struct {
		name string
		row  any
		path string
	}{
		{"a whole row", marker(`{{ ({ keyName: $json.column, condition: $json.op, keyValue: $json.value }) }}`),
			"filters.conditions[0] is built from an expression"},
		{"an operator", map[string]any{"keyName": "title", "condition": marker(`{{ $json.op }}`), "keyValue": marker(`{{ $json.value }}`)},
			"filters.conditions[0].condition is built from an expression"},
	}
	for _, tc := range cases {
		store, id := seeded(t)
		parameters := datastoreRowParams(id, nodes.DatastoreOperationDelete, map[string]any{
			"filters": map[string]any{"conditions": []any{tc.row}},
		})
		if _, err := workflow.Compile(datastoreDocument(parameters), registry); err == nil || !strings.Contains(err.Error(), tc.path) {
			t.Errorf("%s: Compile() = %v, want a refusal naming %q", tc.name, err, tc.path)
		}
		_, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, parameters, nil), body, datastoreRequest())
		if err == nil || !strings.Contains(err.Error(), tc.path) {
			t.Errorf("%s: Execute() = %v, want a refusal naming %q", tc.name, err, tc.path)
		}
		if got := titles(t, store, id); got != "keep,drop,other" {
			t.Errorf("%s: rows = %s, want every row untouched", tc.name, got)
		}
	}

	// The column and operator written on the node, the value from the item:
	// the body's column and op change nothing, and only "keep" goes.
	store, id := seeded(t)
	parameters := datastoreRowParams(id, nodes.DatastoreOperationDelete, map[string]any{
		"filters": datastoreConditions(map[string]any{"keyName": "title", "condition": "eq", "keyValue": marker(`{{ $json.value }}`)}),
	})
	if _, err := workflow.Compile(datastoreDocument(parameters), registry); err != nil {
		t.Fatalf("Compile() with a value expression = %v, want it saved", err)
	}
	runDatastore(t, store, datastoreNode(t, parameters, nil), body)
	if got := titles(t, store, id); got != "drop,other" {
		t.Fatalf("rows = %s, want only the row the value names deleted", got)
	}
}

func TestDatastoreNodeHasNoSQLNodeDependency(t *testing.T) {
	t.Parallel()

	// The implementation, not this test: the test itself wires the
	// executor registry, which legitimately names every package.
	matched, err := filepath.Glob("datastore.go")
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	if len(matched) == 0 {
		t.Fatal("no datastore node implementation found beside this test")
	}
	for _, path := range matched {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s) error = %v", path, err)
		}
		if strings.Contains(string(contents), "internal/sqlnode") {
			t.Fatalf("%s imports internal/sqlnode: the node reaches storage through the row store, never through user-database SQL", path)
		}
	}
}

func TestDatastoreFailuresNameTheirItemAndContinueOnFailEmitsTheRest(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Partial")
	// The seventh item carries a score the number column cannot take; the
	// mapping resolves per item, so only that item's write is poisoned.
	items := make([]workflow.Item, 0, 10)
	for index := range 10 {
		score := any(float64(index))
		if index == 6 {
			score = "not-a-number"
		}
		items = append(items, workflow.Item{JSON: map[string]any{"title": "row", "score": score}})
	}
	parameters := datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
		"columns": map[string]any{
			"mappingMode": property.MappingAuto,
		},
	})
	executor := nodes.NewDatastoreExecutor(store)

	_, err := executor.Execute(context.Background(), datastoreNode(t, parameters, nil),
		workflow.NodeInput{"main": items}, datastoreRequest())
	if err == nil || !strings.Contains(err.Error(), "item 7") {
		t.Fatalf("Execute() = %v, want a failure naming item 7", err)
	}

	output, err := executor.Execute(context.Background(),
		datastoreNode(t, parameters, map[string]any{"continueOnFail": true}),
		workflow.NodeInput{"main": items}, datastoreRequest())
	if err != nil {
		t.Fatalf("Execute() with continueOnFail error = %v", err)
	}
	if len(output[0]) != 10 {
		t.Fatalf("output holds %d items, want 10 — nine rows plus the failure in its place", len(output[0]))
	}
	descriptor, isError := output[0][6].JSON[engine.ErrorItemKey].(map[string]any)
	if !isError {
		t.Fatalf("item 7 = %#v, want the failure in the failing item's place", output[0][6].JSON)
	}
	if descriptor["item"] != 7.0 {
		t.Fatalf("error descriptor = %+v, want it to name item 7", descriptor)
	}
	if output[0][6].Paired == nil || output[0][6].Paired.ItemIndex != 6 {
		t.Fatalf("item 7 lineage = %+v, want it paired to input index 6", output[0][6].Paired)
	}
	for index, item := range output[0] {
		if index == 6 {
			continue
		}
		if _, failed := item.JSON[engine.ErrorItemKey]; failed {
			t.Fatalf("item %d = %#v, want the row that did insert", index+1, item.JSON)
		}
	}
}

// An upsert for an item with no value for the column it matches on used to read
// it as "title is empty", which matched the row such an earlier item had made.
// Not a case of the test above, which is about a column type: this one needs an
// upsert and a second item that must not overwrite the first.
func TestDatastoreUpsertRefusesAnItemWithNoValueForItsMatchColumn(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Keys")
	expr := func(source string) map[string]any { return map[string]any{"mode": "expression", "value": source} }
	parameters := datastoreRowParams(id, nodes.DatastoreOperationUpsert, map[string]any{
		"filters": datastoreConditions(map[string]any{"keyName": "title", "condition": "eq", "keyValue": expr("{{ $json.sku }}")}),
		"columns": datastoreManualColumns(map[string]any{"score": expr("{{ $json.score }}")}),
	})
	items := []workflow.Item{
		{JSON: map[string]any{"score": 1.0}},
		{JSON: map[string]any{"sku": "", "score": 2.0}},
		{JSON: map[string]any{"sku": "a-1", "score": 3.0}},
	}
	executor := nodes.NewDatastoreExecutor(store)
	_, err := executor.Execute(context.Background(), datastoreNode(t, parameters, nil),
		workflow.NodeInput{"main": items}, datastoreRequest())
	if err == nil || !strings.Contains(err.Error(), "item 1") || !strings.Contains(err.Error(), `"title"`) {
		t.Fatalf("Execute() = %v, want item 1 refused naming the column", err)
	}

	output, err := executor.Execute(context.Background(), datastoreNode(t, parameters, map[string]any{"continueOnFail": true}),
		workflow.NodeInput{"main": items}, datastoreRequest())
	if err != nil {
		t.Fatalf("Execute() with continueOnFail error = %v", err)
	}
	for index := range 2 {
		if _, failed := output[0][index].JSON[engine.ErrorItemKey]; !failed {
			t.Errorf("item %d = %#v, want it failed", index+1, output[0][index].JSON)
		}
	}
	rows := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet, map[string]any{"returnAll": true}), nil), workflow.NodeInput{})
	if len(rows[0]) != 1 || rows[0][0].JSON["title"] != "a-1" {
		t.Fatalf("rows = %#v, want only the row of the item that had a key", rows[0])
	}
}

// The two test node types the branch run is wired through: a seed that starts
// item flow, and a recorder that hands back what it was given.
const (
	datastoreSeedType   = "test.seed"
	datastoreRecordType = "test.record"
)

// datastoreBranchCatalog is the real node set plus the two test types, so a
// document compiles against the datastore node's own definition — PortsFor
// included — rather than a stand-in.
func datastoreBranchCatalog(t *testing.T) *node.Registry {
	t.Helper()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	for _, definition := range []node.Definition{
		{
			Group: []node.NodeGroup{node.GroupTransform},
			Type:  datastoreSeedType, Version: workflow.V(1), DisplayName: "Seed", Category: "Test",
			Outputs:    []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			ExecutorID: datastoreSeedType,
		},
		{
			Group: []node.NodeGroup{node.GroupTransform},
			Type:  datastoreRecordType, Version: workflow.V(1), DisplayName: "Record", Category: "Test",
			Inputs:     []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			Outputs:    []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
			ExecutorID: datastoreRecordType,
		},
	} {
		if err := catalog.Register(definition); err != nil {
			t.Fatalf("Register(%s) error = %v", definition.Type, err)
		}
	}
	return catalog
}

// datastoreBranchExecutors binds the datastore executor to the given store and
// the two test types to the trivial behaviour their names promise.
func datastoreBranchExecutors(t *testing.T, store *datastore.Engine, seed workflow.Item) *engine.Registry {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, nil, nil, nil,
		nodes.WithDatastoreEngine(store)); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	if err := executors.Register(datastoreSeedType, engine.ExecutorFunc(
		func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{{seed}}, nil
		})); err != nil {
		t.Fatalf("Register(%s) error = %v", datastoreSeedType, err)
	}
	if err := executors.Register(datastoreRecordType, engine.ExecutorFunc(
		func(_ context.Context, _ workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
			return workflow.NodeOutput{input["main"]}, nil
		})); err != nil {
		t.Fatalf("Register(%s) error = %v", datastoreRecordType, err)
	}
	return executors
}

// datastoreBranchDocument wires a seed into a datastore branch node and each
// of its two outputs into its own recorder, so a run says which port an item
// left on. The node ids are the port names for exactly that reason.
func datastoreBranchDocument(id, operation, match string) workflow.Document {
	parameters := datastoreRowParams(id, operation, map[string]any{
		"match": "any",
		"filters": datastoreConditions(map[string]any{
			"keyName": "title", "condition": "eq", "keyValue": match,
		}),
	})
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_datastore_branch",
		Name:          "Datastore branch",
		Nodes: []workflow.Node{
			{ID: "seed", Name: "Seed", Type: datastoreSeedType, TypeVersion: workflow.V(1)},
			{ID: "branch", Name: "Branch", Type: nodes.DatastoreNodeType, TypeVersion: workflow.V(1), Parameters: parameters},
			{ID: "true", Name: "True", Type: datastoreRecordType, TypeVersion: workflow.V(1)},
			{ID: "false", Name: "False", Type: datastoreRecordType, TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			{ID: "seed-branch", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "seed", Port: "main"},
				Target: workflow.Endpoint{NodeID: "branch", Port: "main"}},
			{ID: "branch-true", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "branch", Port: "true"},
				Target: workflow.Endpoint{NodeID: "true", Port: "main"}},
			{ID: "branch-false", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "branch", Port: "false"},
				Target: workflow.Endpoint{NodeID: "false", Port: "main"}},
		},
		Settings: map[string]any{},
	}
}

// The defect this pins: both branch outputs were named `main`, so the
// compiler — which resolves a connection's port by name and takes the first
// match — put every wire on index 0 and the second branch was unreachable.
func TestDatastoreBranchPortsNameBothOutcomesAndResolveByPosition(t *testing.T) {
	t.Parallel()
	catalog := datastoreBranchCatalog(t)
	definition, found := catalog.Lookup(nodes.DatastoreNodeType, workflow.V(1))
	if !found {
		t.Fatalf("node type %q is not registered", nodes.DatastoreNodeType)
	}

	for _, operation := range []string{nodes.DatastoreOperationIfExists, nodes.DatastoreOperationIfNotExists} {
		_, outputs := definition.PortsFor(map[string]any{"resource": "row", "operation": operation}, workflow.V(1))
		if len(outputs) != 2 {
			t.Fatalf("%s declares %d outputs, want two", operation, len(outputs))
		}
		names := []string{outputs[0].Name, outputs[1].Name}
		if names[0] == names[1] {
			t.Fatalf("%s outputs are both named %q, so one of them can never be addressed", operation, names[0])
		}
		if names[0] != "true" || names[1] != "false" {
			t.Fatalf("%s output names = %v, want [true false]", operation, names)
		}
		for _, port := range outputs {
			if port.DisplayName == "" {
				t.Errorf("%s port %q has no label, so the canvas would show the name", operation, port.Name)
			}
		}
	}

	// A wire on the second port survives compilation as output slot 1: that
	// index is what the runner dispatches on.
	ir, err := workflow.Compile(datastoreBranchDocument("datastore_1", nodes.DatastoreOperationIfExists, "present"), catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	indexes := map[string]int{}
	for _, edge := range ir.Edges {
		if edge.Source.NodeID == "branch" {
			indexes[edge.Source.Port] = edge.SourceOutputIndex
		}
	}
	if indexes["true"] != 0 || indexes["false"] != 1 {
		t.Fatalf("branch output indexes = %v, want true=0 false=1", indexes)
	}

	// The name the two ports used to share resolves to nothing now, which is
	// the point: a document written against that shape is refused with the
	// port named, rather than silently rewired onto the first branch.
	stale := datastoreBranchDocument("datastore_1", nodes.DatastoreOperationIfExists, "present")
	stale.Connections[2].Source.Port = "main"
	_, err = workflow.Compile(stale, catalog)
	issues, ok := err.(*workflow.ValidationErrors)
	if !ok {
		t.Fatalf("Compile() error = %v, want validation issues naming the port", err)
	}
	refused := false
	for _, issue := range issues.Issues {
		if issue.Code == workflow.ErrorUnknownPort && issue.ConnectionID == "branch-false" {
			refused = true
		}
	}
	if !refused {
		t.Fatalf("Compile() issues = %+v, want an unknown-port issue for the retired name", issues.Issues)
	}
}

// The end-to-end half: the item that fails the test reaches the node wired on
// the second port, and the first port's node is skipped — the fork is a fork,
// not two names for one wire.
func TestDatastoreIfExistsBranchRunsOnItsSecondPort(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Branches")
	if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"title": "present"}); err != nil {
		t.Fatalf("Insert() error = %v", err)
	}
	catalog := datastoreBranchCatalog(t)
	executors := datastoreBranchExecutors(t, store, workflow.Item{JSON: map[string]any{"title": "probe"}})

	run := func(match string) map[string]engine.NodeRun {
		t.Helper()
		ir, err := workflow.Compile(datastoreBranchDocument(id, nodes.DatastoreOperationIfExists, match), catalog)
		if err != nil {
			t.Fatalf("Compile() error = %v", err)
		}
		result, err := engine.NewRunner(executors).Run(context.Background(), ir,
			engine.Request{Execution: engine.ExecutionContext{TenantID: "tenant-a"}})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		runs := make(map[string]engine.NodeRun, len(result.NodeRuns))
		for _, nodeRun := range result.NodeRuns {
			runs[nodeRun.NodeID] = nodeRun
		}
		return runs
	}

	// A matching row: the found rows leave on the first port, and the second
	// port's node never runs.
	matched := run("present")
	if run := matched["true"]; run.Skipped || len(run.Input["main"]) != 1 || run.Input["main"][0].JSON["title"] != "present" {
		t.Fatalf("true-port run = %+v, want the matched row", run)
	}
	if run := matched["false"]; !run.Skipped {
		t.Fatalf("false-port run = %+v, want it skipped when the row was found", run)
	}

	// No matching row: the tested item leaves on the second port, which is
	// what a workflow needs to act on the absence of the row.
	absent := run("absent")
	if run := absent["false"]; run.Skipped || len(run.Input["main"]) != 1 || run.Input["main"][0].JSON["title"] != "probe" {
		t.Fatalf("false-port run = %+v, want the tested item", run)
	}
	if run := absent["true"]; !run.Skipped {
		t.Fatalf("true-port run = %+v, want it skipped when no row matched", run)
	}
}

// --- Increment (FEAT-1axhdn) ------------------------------------------------

// datastoreIncrementParams is the Increment operation's own parameter set:
// the table, one condition and the counter column, any of which a case may
// override to prove the refusal.
func datastoreIncrementParams(id string, extra map[string]any) map[string]any {
	parameters := map[string]any{}
	for key, value := range extra {
		parameters[key] = value
	}
	if _, given := parameters["filters"]; !given {
		parameters["filters"] = datastoreConditions(map[string]any{
			"keyName": "title", "condition": "eq", "keyValue": "counter",
		})
	}
	if _, given := parameters["counterColumn"]; !given {
		parameters["counterColumn"] = "score"
	}
	return datastoreRowParams(id, nodes.DatastoreOperationIncrement, parameters)
}

// compileDatastoreDocument runs the node's save-time validation through the
// real compiler, the way a document saved from the canvas is.
func compileDatastoreDocument(t *testing.T, parameters map[string]any) error {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_ds", Name: "Datastore",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "ds", Name: "Data table", Type: nodes.DatastoreNodeType, TypeVersion: workflow.V(1),
				Parameters: parameters},
		},
		Connections: []workflow.Connection{{
			ID: "c1", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "manual", Port: "main"},
			Target: workflow.Endpoint{NodeID: "ds", Port: "main"},
		}},
		Settings: map[string]any{},
	}
	_, err := workflow.Compile(document, registry)
	return err
}

// An amount of an expression that comes to nothing used to add 1: a customer without points
// got one, and a sale without a quantity took one piece of the stock.
func TestDatastoreIncrementAddsNothingForAnExpressionOfNothing(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Points")
	if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"title": "counter", "score": 10.0}); err != nil {
		t.Fatal(err)
	}
	score := 10.0
	for _, test := range []struct {
		name   string
		amount any
		adds   float64
		err    string
	}{
		{"not there", "{{ $json.gone }}", 0, `"Amount" must be a number, not empty`},
		{"an empty text", "{{ $json.empty }}", 0, `"Amount" must be a number, not " "`},
		{"a word", "{{ 'two' }}", 0, `increment amount "two" is not a number`},
		{"a number", "{{ $json.points }}", 5, ""},
		{"a number as text", "{{ '5' }}", 5, ""},
		{"0", "{{ $json.points - 5 }}", 0, ""},
		{"below 0", "{{ -$json.points }}", -5, ""},
		{"with a default", "{{ $json.gone ?? 1 }}", 1, ""},
		{"an empty box", nil, 1, ""},
		{"text of two readings", "{{ '1.500' }}", 0, `"Amount" is "1.500", which can be 1.5 or 1500`},
		{"text of one reading", "{{ '1.50' }}", 1.5, ""},
	} {
		amount := test.amount
		if amount != nil {
			amount = map[string]any{"mode": "expression", "value": amount}
		}
		output, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(),
			datastoreNode(t, datastoreIncrementParams(id, map[string]any{"amount": amount}), nil),
			workflow.NodeInput{"main": {{JSON: map[string]any{"points": 5.0, "empty": " "}}}}, datastoreRequest())
		if test.err != "" {
			if err == nil || !strings.Contains(err.Error(), test.err) {
				t.Errorf("%s: error = %v, want %s", test.name, err, test.err)
			}
			continue
		}
		score += test.adds
		if err != nil || len(output[0]) != 1 || output[0][0].JSON["score"] != score {
			t.Errorf("%s: %+v, %v, want a score of %v", test.name, output, err, score)
		}
	}
	saved := datastoreNode(t, datastoreIncrementParams(id, map[string]any{"amount": "1.500"}), map[string]any{workflow.OldResultsSetting: true})
	if output := runDatastore(t, store, saved, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}); output[0][0].JSON["score"] != score+1.5 {
		t.Errorf("a saved step made the score %v, want %v", output[0][0].JSON["score"], score+1.5)
	}
}

func TestDatastoreIncrementNodeAddsAndReturnsTheNewValue(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Counters")
	// score is left NULL, which is the state a counter column starts in.
	runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
		"columns": datastoreManualColumns(map[string]any{"title": "counter"}),
	}), nil), workflow.NodeInput{})

	added := runDatastore(t, store, datastoreNode(t, datastoreIncrementParams(id, map[string]any{"amount": 2}), nil),
		workflow.NodeInput{})
	if len(added[0]) != 1 {
		t.Fatalf("increment output = %+v, want the one row it wrote", added)
	}
	if added[0][0].JSON["score"] != 2.0 {
		t.Fatalf("score = %v, want the empty cell to start at the delta 2", added[0][0].JSON["score"])
	}

	// A missing amount is one, and the row keeps moving.
	defaulted := runDatastore(t, store, datastoreNode(t, datastoreIncrementParams(id, nil), nil), workflow.NodeInput{})
	if len(defaulted[0]) != 1 || defaulted[0][0].JSON["score"] != 3.0 {
		t.Fatalf("increment without an amount = %+v, want score 3", defaulted)
	}

	// A string column cannot be added to, and the refusal is the caller's.
	executor := nodes.NewDatastoreExecutor(store)
	_, err := executor.Execute(context.Background(),
		datastoreNode(t, datastoreIncrementParams(id, map[string]any{"counterColumn": "title"}), nil),
		workflow.NodeInput{}, datastoreRequest())
	if err == nil || !strings.Contains(err.Error(), `"title" is a string`) {
		t.Fatalf("incrementing a string column = %v, want a refusal naming the column and its type", err)
	}

	// A filter matching nothing writes nothing, like update.
	empty := runDatastore(t, store, datastoreNode(t, datastoreIncrementParams(id, map[string]any{
		"filters": datastoreConditions(map[string]any{
			"keyName": "title", "condition": "eq", "keyValue": "absent",
		}),
	}), nil), workflow.NodeInput{})
	if len(empty[0]) != 0 {
		t.Fatalf("increment with no match = %+v, want no items", empty)
	}
}

func TestDatastoreIncrementValidation(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Guarded")
	marker := map[string]any{"mode": "expression", "value": "{{ $json.column }}"}

	cases := []struct {
		name       string
		parameters map[string]any
		refusal    string
	}{
		{"no table", datastoreRowParams("", nodes.DatastoreOperationIncrement, map[string]any{
			"counterColumn": "score",
			"filters": datastoreConditions(map[string]any{
				"keyName": "title", "condition": "eq", "keyValue": "counter",
			}),
		}), "needs a data table"},
		{"no condition", datastoreIncrementParams(id, map[string]any{
			"filters": datastoreConditions(),
		}), "at least one condition"},
		{"no counter column", datastoreIncrementParams(id, map[string]any{
			"counterColumn": "",
		}), "column to add to"},
		{"expression counter column", datastoreIncrementParams(id, map[string]any{
			"counterColumn": marker,
		}), "counterColumn"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if err := compileDatastoreDocument(t, test.parameters); err == nil || !strings.Contains(err.Error(), test.refusal) {
				t.Fatalf("Compile() = %v, want a refusal containing %q", err, test.refusal)
			}
			executor := nodes.NewDatastoreExecutor(store)
			ir := datastoreNode(t, test.parameters, nil)
			if test.name == "no table" {
				// The run-time path resolves the locator per item; an unset
				// one is the same refusal the compiler gives.
				ir.Parameters["dataTableId"] = nil
			}
			_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": []workflow.Item{
				{JSON: map[string]any{"column": "score"}},
			}}, datastoreRequest())
			if err == nil || !strings.Contains(err.Error(), test.refusal) {
				t.Fatalf("Execute() = %v, want a refusal containing %q", err, test.refusal)
			}
		})
	}
	rows, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(rows.Rows) != 0 {
		t.Fatalf("rows = %+v, want every refused run to commit nothing", rows.Rows)
	}
}

func TestDatastoreNodeDescriptionStatesItsConcurrency(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Resolve(nodes.DatastoreNodeType, workflow.V(1))
	if !found {
		t.Fatalf("node type %q is not registered", nodes.DatastoreNodeType)
	}
	// The description is the node's promise to whoever reads the canvas, so
	// every sentence it states about concurrency is checked here: the
	// operations it offers, the atomicity it claims, the upsert split, and
	// the increment it points counters at.
	for _, phrase := range []string{
		"insert, read, update, upsert, increment and delete",
		"A filtered update, delete or clear writes in one statement, atomic per row on both drivers",
		"nothing takes a row lock",
		"Upsert matched on the id column or on a unique column is one statement",
		"upsert matched on any other column is read-then-write in no single transaction",
		"uses Increment, which adds to a number column in one statement and returns the new value",
		"never Get followed by Update",
	} {
		if !strings.Contains(definition.Description, phrase) {
			t.Errorf("datastore description lacks %q: %s", phrase, definition.Description)
		}
	}
}

// A form asks "Title" and "Score "; the columns are title and score. The two
// can only be the same thing, and the row used to be saved empty.
func TestDatastoreAutoMappingReachesAColumnSpelledAnotherWay(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Loose")
	var events []engine.NodeEvent
	request := datastoreRequest()
	request.Events = func(event engine.NodeEvent) { events = append(events, event) }
	item := workflow.Item{JSON: map[string]any{"Title": "Rina", "SCORE": 7.0, "submittedAt": "2026-12-23", "formMode": "production"}}

	output, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
		"columns": map[string]any{"mappingMode": property.MappingAuto},
	}), nil), workflow.NodeInput{"main": []workflow.Item{item}}, request)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if row := output[0][0].JSON; row["title"] != "Rina" || row["score"] != 7.0 {
		t.Fatalf("row = %+v, want the form's title and score", row)
	}
	if len(events) != 0 {
		t.Fatalf("events = %+v, want nothing to warn about", events)
	}
	if _, renamed := item.JSON["title"]; renamed {
		t.Fatalf("item = %+v, want the incoming item left as it was", item.JSON)
	}
}

// A workflow that writes by exact names writes the same rows it did before
// automatic mapping looked further: a name that is a column stays that column,
// a field that could mean two is left out, and what the server fills is never
// taken from an item.
func TestDatastoreAutoMappingKeepsWhatExactNamesWrite(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	text := func(name string) datastore.ColumnInput {
		return datastore.ColumnInput{Name: name, Type: "string"}
	}
	created, err := store.Create(context.Background(), "tenant-a", "Exact", []datastore.ColumnInput{
		text("fullname"), text("full_name"), text("email"), text("created_at"),
	})
	if err != nil {
		t.Fatal(err)
	}
	insert := func(fields map[string]any) map[string]any {
		t.Helper()
		output, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, datastoreRowParams(created.ID, nodes.DatastoreOperationInsert, map[string]any{
			"columns": map[string]any{"mappingMode": property.MappingAuto},
		}), nil), workflow.NodeInput{"main": []workflow.Item{{JSON: fields}}}, datastoreRequest())
		if err != nil {
			t.Fatalf("Execute(%v) error = %v", fields, err)
		}
		return output[0][0].JSON
	}
	const old = "2001-02-03T04:05:06Z"
	for name, test := range map[string]struct{ item, want map[string]any }{
		"a near twin of a named column": {
			map[string]any{"email": "a@example.test", "Email": "b@example.test", "E-mail": "c@example.test"},
			map[string]any{"email": "a@example.test"},
		},
		"two columns alike, one named": {
			map[string]any{"full_name": "Ada", "Full Name": "Grace"},
			map[string]any{"full_name": "Ada"},
		},
		"two columns alike, none named": {map[string]any{"Full Name": "Grace", "email": "a"}, map[string]any{"email": "a"}},
		"a row of another table": {
			map[string]any{"id": 900.0, "createdAt": old, "updatedAt": old, "email": "a"},
			map[string]any{"email": "a"},
		},
		"the server's columns spelled another way": {
			map[string]any{"ID": 900.0, "updated_at": old, "Updated At": old, "email": "a"},
			map[string]any{"email": "a"},
		},
	} {
		row := insert(test.item)
		for _, column := range []string{"fullname", "full_name", "email", "created_at"} {
			if row[column] != test.want[column] {
				t.Errorf("%s: %s = %v, want %v", name, column, row[column], test.want[column])
			}
		}
		if fmt.Sprint(row["id"]) == "900" || strings.HasPrefix(fmt.Sprint(row["createdAt"]), "2001") || strings.HasPrefix(fmt.Sprint(row["updatedAt"]), "2001") {
			t.Errorf("%s: the item wrote what the server fills: %v", name, row)
		}
	}
}

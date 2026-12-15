package nodes_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// datastoreGroups builds a Condition Groups panel from its groups.
func datastoreGroups(groups ...map[string]any) map[string]any {
	list := make([]any, 0, len(groups))
	for _, group := range groups {
		list = append(list, group)
	}
	return map[string]any{"groups": list}
}

// datastoreGroup is one group: its Must Match, its condition rows and, when
// given, a Condition Groups panel of its own.
func datastoreGroup(match string, nested map[string]any, rows ...map[string]any) map[string]any {
	group := map[string]any{"match": match, "filters": datastoreConditions(rows...)}
	if nested != nil {
		group["filterGroups"] = nested
	}
	return group
}

func datastoreCond(column, condition string, value any) map[string]any {
	return map[string]any{"keyName": column, "condition": condition, "keyValue": value}
}

// TestDatastoreNodeConditionGroupsSelectTheRightRows runs the node's groups
// against the real engine: the panel compiles into the same filter the API
// takes, so "score over 2 and (title a or title c)" reads exactly those rows,
// and a group two levels down joins the way its own Must Match says.
func TestDatastoreNodeConditionGroupsSelectTheRightRows(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Grouped")
	for _, row := range []map[string]any{
		{"title": "a", "score": 1.0}, {"title": "b", "score": 5.0}, {"title": "c", "score": 20.0}, {"title": "a", "score": 30.0},
	} {
		runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
			"columns": datastoreManualColumns(row),
		}), nil), workflow.NodeInput{})
	}
	read := func(extra map[string]any) string {
		t.Helper()
		extra["returnAll"] = true
		out := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet, extra), nil), workflow.NodeInput{})
		var got []string
		for _, item := range out[0] {
			got = append(got, fmt.Sprintf("%v%v", item.JSON["title"], item.JSON["score"]))
		}
		return strings.Join(got, ",")
	}

	if got := read(map[string]any{
		"match":        "all",
		"filters":      datastoreConditions(datastoreCond("score", "gt", 2.0)),
		"filterGroups": datastoreGroups(datastoreGroup("any", nil, datastoreCond("title", "eq", "a"), datastoreCond("title", "eq", "c"))),
	}); got != "c20,a30" {
		t.Errorf("score > 2 and (a or c) = %s, want c20,a30", got)
	}

	// title b, or (score over 10 and (title a or title z)): three levels.
	if got := read(map[string]any{
		"match":   "any",
		"filters": datastoreConditions(datastoreCond("title", "eq", "b")),
		"filterGroups": datastoreGroups(datastoreGroup("all",
			datastoreGroups(datastoreGroup("any", nil, datastoreCond("title", "eq", "a"), datastoreCond("title", "eq", "z"))),
			datastoreCond("score", "gt", 10.0))),
	}); got != "b5,a30" {
		t.Errorf("b or (score > 10 and (a or z)) = %s, want b5,a30", got)
	}

	// Groups alone are a filter: no top-level conditions at all.
	if got := read(map[string]any{
		"filterGroups": datastoreGroups(datastoreGroup("all", nil, datastoreCond("title", "eq", "a"), datastoreCond("score", "lt", 5.0))),
	}); got != "a1" {
		t.Errorf("groups alone = %s, want a1", got)
	}

	// A grouped value is an expression like any other value.
	out := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationDelete, map[string]any{
		"filterGroups": datastoreGroups(datastoreGroup("any", nil,
			datastoreCond("title", "eq", map[string]any{"mode": "expression", "value": "{{ $json.drop }}"}))),
	}), nil), workflow.NodeInput{"main": []workflow.Item{{JSON: map[string]any{"drop": "b"}}}})
	if len(out[0]) != 1 || out[0][0].JSON["title"] != "b" {
		t.Errorf("grouped delete removed %+v, want the b row alone", out[0])
	}
	if got := read(map[string]any{}); got != "a1,c20,a30" {
		t.Errorf("after the delete = %s, want a1,c20,a30", got)
	}
}

// TestDatastoreNodeConditionGroupsAreTheAuthors holds groups to the
// conditions panel's rule: the incoming item supplies values, never
// structure. A group, its Must Match or its conditions panel built from an
// expression is refused at save and at run, before anything resolves, and the
// table is untouched; an empty group and a group past the depth cap are
// refused at save too.
func TestDatastoreNodeConditionGroupsAreTheAuthors(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	marker := func(template string) map[string]any {
		return map[string]any{"mode": "expression", "value": template}
	}
	deep := datastoreGroups(datastoreGroup("any", nil, datastoreCond("title", "eq", "x")))
	for level := 0; level < datastore.MaxFilterDepth; level++ {
		deep = datastoreGroups(datastoreGroup("any", deep, datastoreCond("title", "eq", "x")))
	}
	cases := []struct {
		name   string
		groups any
		want   string
	}{
		{"the whole panel", marker(`{{ $json.groups }}`), "filterGroups is built from an expression"},
		{"a whole group", map[string]any{"groups": []any{marker(`{{ ({ match: 'any', filters: $json.filters }) }}`)}},
			"filterGroups.groups[0] is built from an expression"},
		{"a group's must match", map[string]any{"groups": []any{map[string]any{
			"match": marker(`{{ $json.match }}`), "filters": datastoreConditions(datastoreCond("title", "eq", "keep")),
		}}}, "filterGroups.groups[0].match is built from an expression"},
		{"a group's conditions panel", map[string]any{"groups": []any{map[string]any{
			"match": "any", "filters": marker(`{{ $json.filters }}`),
		}}}, "filterGroups.groups[0].filters is built from an expression"},
		{"a grouped column", datastoreGroups(datastoreGroup("any", nil,
			map[string]any{"keyName": marker(`{{ $json.column }}`), "condition": "eq", "keyValue": "keep"})),
			"filterGroups.groups[0].filters.conditions[0].keyName is built from an expression"},
		{"a grouped operator two levels down", datastoreGroups(datastoreGroup("all", datastoreGroups(datastoreGroup("any", nil,
			map[string]any{"keyName": "title", "condition": marker(`{{ $json.op }}`), "keyValue": "keep"})))),
			"filterGroups.groups[0].filterGroups.groups[0].filters.conditions[0].condition is built from an expression"},
		{"an empty group", datastoreGroups(datastoreGroup("any", nil)), "filterGroups.groups[0] has no conditions"},
		{"a group past the depth cap", deep, fmt.Sprintf("nests deeper than %d levels", datastore.MaxFilterDepth)},
	}
	body := workflow.NodeInput{"main": []workflow.Item{{JSON: map[string]any{
		"column": "title", "op": "neq", "match": "any", "groups": map[string]any{}, "filters": map[string]any{},
	}}}}
	for _, tc := range cases {
		store := datastoreEngine(t)
		id := datastoreTable(t, store, "Guarded")
		for _, title := range []string{"keep", "drop"} {
			if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"title": title}); err != nil {
				t.Fatalf("Insert(%s) error = %v", title, err)
			}
		}
		parameters := datastoreRowParams(id, nodes.DatastoreOperationDelete, map[string]any{
			"filters":      datastoreConditions(datastoreCond("title", "eq", "keep")),
			"filterGroups": tc.groups,
		})
		if _, err := workflow.Compile(datastoreDocument(parameters), registry); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Compile() = %v, want a refusal naming %q", tc.name, err, tc.want)
		}
		_, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, parameters, nil), body, datastoreRequest())
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Execute() = %v, want a refusal naming %q", tc.name, err, tc.want)
		}
		page, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		if len(page.Rows) != 2 {
			t.Errorf("%s: %d rows left, want both untouched", tc.name, len(page.Rows))
		}
	}

	// A write naming its rows only through a group is not filterless.
	parameters := datastoreRowParams("datastore_x", nodes.DatastoreOperationDelete, map[string]any{
		"filterGroups": datastoreGroups(datastoreGroup("any", nil, datastoreCond("title", "eq", "keep"))),
	})
	if _, err := workflow.Compile(datastoreDocument(parameters), registry); err != nil {
		t.Errorf("Compile(delete through a group alone) = %v, want it saved", err)
	}
}

// TestDatastoreNodeDeclaresGroupsToTheEngineDepth pins the property tree to
// the engine's cap: the editor offers exactly as many levels as a filter may
// have, and no more.
func TestDatastoreNodeDeclaresGroupsToTheEngineDepth(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Get(nodes.DatastoreNodeType, workflow.V(1))
	if !found {
		t.Fatalf("node type %q is not registered", nodes.DatastoreNodeType)
	}
	var groups *node.PropertyDefinition
	for i := range definition.Parameters {
		if definition.Parameters[i].Key == "filterGroups" {
			groups = &definition.Parameters[i]
		}
	}
	if groups == nil {
		t.Fatal("the Data table node declares no filterGroups parameter")
	}
	levels := 1
	for groups != nil {
		levels++
		var next *node.PropertyDefinition
		for i := range groups.Groups[0].Fields {
			if groups.Groups[0].Fields[i].Key == "filterGroups" {
				next = &groups.Groups[0].Fields[i]
			}
		}
		groups = next
	}
	if levels != datastore.MaxFilterDepth {
		t.Errorf("declared levels = %d, want the engine's %d", levels, datastore.MaxFilterDepth)
	}
}

// TestDatastoreParametersFilterIsTheEngineFilter is the shared model: the
// node's panels compile to the very datastore.Filter the API and the SDK
// send, groups and all.
func TestDatastoreParametersFilterIsTheEngineFilter(t *testing.T) {
	t.Parallel()
	filter, err := nodes.DatastoreParametersFilter(map[string]any{
		"match":        "all",
		"filters":      datastoreConditions(datastoreCond("status", "eq", "open")),
		"filterGroups": datastoreGroups(datastoreGroup("any", nil, datastoreCond("tier", "eq", "pro"), datastoreCond("seats", "gt", 10))),
	})
	if err != nil {
		t.Fatalf("DatastoreParametersFilter() error = %v", err)
	}
	want := datastore.Filter{
		Type:       "and",
		Conditions: []datastore.FilterCondition{{Column: "status", Condition: datastore.CondEq, Value: "open"}},
		Groups: []datastore.Filter{{Type: "or", Conditions: []datastore.FilterCondition{
			{Column: "tier", Condition: datastore.CondEq, Value: "pro"},
			{Column: "seats", Condition: datastore.CondGt, Value: 10},
		}}},
	}
	if fmt.Sprintf("%+v", *filter) != fmt.Sprintf("%+v", want) {
		t.Errorf("filter = %+v, want %+v", *filter, want)
	}
	if empty, err := nodes.DatastoreParametersFilter(map[string]any{}); err != nil || empty != nil {
		t.Errorf("no conditions = %+v, %v; want nil, nil", empty, err)
	}
}

// TestDatastoreToolGroupsTakeValuesNeverStructure extends the tool's write
// rule to groups at every depth: a grouped condition's value is the model's
// to fill, and the join, column and operator around it are not.
func TestDatastoreToolGroupsTakeValuesNeverStructure(t *testing.T) {
	t.Parallel()
	fromAI := datastoreToolFromAI
	refused := map[string]map[string]any{
		"a group's must match": datastoreToolParams("delete", map[string]any{"filterGroups": map[string]any{"groups": []any{map[string]any{
			"match": "$fromAI('match')", "filters": datastoreConditions(datastoreCond("name", "eq", "Budi")),
		}}}}),
		"a grouped column": datastoreToolParams("delete", map[string]any{"filterGroups": datastoreGroups(datastoreGroup("any", nil,
			datastoreCond("$fromAI('column')", "eq", "Budi")))}),
		"a nested grouped operator": datastoreToolParams("delete", map[string]any{"filterGroups": datastoreGroups(datastoreGroup("all",
			datastoreGroups(datastoreGroup("any", nil, datastoreCond("name", "$fromAI('op')", "Budi"))), datastoreCond("plan", "eq", "pro")))}),
		"a whole group": datastoreToolParams("delete", map[string]any{"filterGroups": map[string]any{"groups": []any{
			fromAI(`$fromAI('group', 'g', 'json')`),
		}}}),
	}
	store := datastoreToolCustomers()
	for name, parameters := range refused {
		ir := datastoreToolIR(t, "tool", parameters)
		if err := ir.Definition.Validate(workflow.Node{Parameters: parameters}); err == nil {
			t.Errorf("Validate(%s calls $fromAI) = nil, want it refused", name)
		}
	}
	for name, parameters := range map[string]map[string]any{
		"a grouped value in a marker": datastoreToolParams("delete", map[string]any{"filterGroups": datastoreGroups(datastoreGroup("all",
			datastoreGroups(datastoreGroup("any", nil, datastoreCond("name", "eq", fromAI(`$fromAI('name', 'who')`)))), datastoreCond("plan", "eq", "pro")))}),
		"a grouped value in a plain string": datastoreToolParams("delete", map[string]any{"filterGroups": datastoreGroups(datastoreGroup("any", nil,
			datastoreCond("name", "eq", "$fromAI('name', 'who')")))}),
	} {
		ir := datastoreToolIR(t, "tool", parameters)
		if err := ir.Definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(%s) = %v, want success", name, err)
		}
		datastoreToolDescriptor(t, store, ir, "tenant-a")
	}

	marker := func(template string) map[string]any { return map[string]any{"mode": "expression", "value": template} }
	got := nodes.DatastoreToolStructureExpressions(datastoreToolParams("delete", map[string]any{
		"filterGroups": datastoreGroups(datastoreGroup("all",
			datastoreGroups(datastoreGroup("any", nil, map[string]any{"keyName": marker(`{{ $json.c }}`), "condition": "eq", "keyValue": marker(`{{ $json.v }}`)})),
			datastoreCond("plan", "eq", marker(`{{ $json.plan }}`)))),
	}))
	want := []string{"filterGroups.groups[0].filterGroups.groups[0].filters.conditions[0].keyName"}
	if !slices.Equal(got, want) {
		t.Errorf("DatastoreToolStructureExpressions() = %q, want %q", got, want)
	}
}

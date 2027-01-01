package nodes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestADataTableWriteRefusesAPatternWhoseExpressionCameToNothing(t *testing.T) {
	t.Parallel()
	missing := map[string]any{"mode": "expression", "value": "%{{ $json.name }}%"}
	for _, condition := range []string{"like", "ilike"} {
		for _, operation := range []string{nodes.DatastoreOperationDelete, nodes.DatastoreOperationUpdate, nodes.DatastoreOperationUpsert,
			nodes.DatastoreOperationIncrement, nodes.DatastoreOperationGet, nodes.DatastoreOperationIfExists} {
			for name, test := range map[string]struct {
				value   any
				inGroup bool
				input   map[string]any
				refused bool
			}{
				"nothing":             {missing, false, map[string]any{}, true},
				"nothing, in a group": {missing, true, map[string]any{}, true},
				"a name":              {missing, false, map[string]any{"name": "ann"}, false},
				"typed":               {"%", false, map[string]any{}, false},
			} {
				store := datastoreEngine(t)
				id := datastoreTable(t, store, "Customers")
				for _, title := range []string{"ann", "budi"} {
					if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"title": title, "score": 1.0}); err != nil {
						t.Fatal(err)
					}
				}
				rows := datastoreConditions(map[string]any{"keyName": "title", "condition": condition, "keyValue": test.value})
				parameters := map[string]any{"filters": rows, "columns": datastoreManualColumns(map[string]any{"score": 9.0}),
					"counterColumn": "score", "amount": 1.0}
				if test.inGroup {
					parameters["filters"] = nil
					parameters["filterGroups"] = map[string]any{"groups": []any{map[string]any{"match": "all", "filters": rows}}}
				}
				_, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, datastoreRowParams(id, operation, parameters), nil),
					workflow.NodeInput{"main": {{JSON: test.input}}}, datastoreRequest())
				refused := test.refused && operation != nodes.DatastoreOperationGet && operation != nodes.DatastoreOperationIfExists
				if refused != (err != nil && strings.Contains(err.Error(), "left only wildcards")) || !refused && err != nil {
					t.Errorf("%s, %s, %s: error = %v, want refused = %v", operation, condition, name, err, refused)
				}
				page, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
				if err != nil {
					t.Fatal(err)
				}
				if refused && (len(page.Rows) != 2 || page.Rows[0]["score"] != 1.0 || page.Rows[1]["score"] != 1.0) {
					t.Errorf("%s, %s, %s: rows changed: %v", operation, condition, name, page.Rows)
				}
			}
		}
	}
}

// Equal to nothing is every row without a value, and not equal to it is every other row. Not
// a case of the test above, whose conditions are all patterns.
func TestAWriteRefusesAComparisonWhoseExpressionCameToNothing(t *testing.T) {
	t.Parallel()
	missing := map[string]any{"mode": "expression", "value": "{{ $json.name }}"}
	for name, test := range map[string]struct {
		condition string
		value     any
		input     map[string]any
		refused   bool
		changed   int
	}{
		"equal to a missing field":     {"eq", missing, map[string]any{}, true, 0},
		"equal to an empty field":      {"eq", missing, map[string]any{"name": ""}, true, 0},
		"not equal to a missing field": {"neq", missing, map[string]any{}, true, 0},
		"greater than an empty field":  {"gte", missing, map[string]any{"name": " "}, true, 0},
		"equal to a name":              {"eq", missing, map[string]any{"name": "ann"}, false, 1},
		"not equal to a name":          {"neq", missing, map[string]any{"name": "ann"}, false, 1},
		"equal to an empty text typed": {"eq", "", map[string]any{}, false, 1},
	} {
		for _, operation := range []string{nodes.DatastoreOperationUpdate, nodes.DatastoreOperationIncrement} {
			store := datastoreEngine(t)
			id := datastoreTable(t, store, "Customers")
			for _, title := range []string{"ann", ""} {
				if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"title": title, "score": 1.0}); err != nil {
					t.Fatal(err)
				}
			}
			parameters := map[string]any{"filters": datastoreConditions(map[string]any{"keyName": "title", "condition": test.condition, "keyValue": test.value}),
				"columns": datastoreManualColumns(map[string]any{"score": 9.0}), "counterColumn": "score", "amount": 1.0}
			_, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, datastoreRowParams(id, operation, parameters), nil),
				workflow.NodeInput{"main": {{JSON: test.input}}}, datastoreRequest())
			if test.refused != (err != nil && strings.Contains(err.Error(), "no row is touched")) || !test.refused && err != nil {
				t.Errorf("%s, %s: error = %v, want refused = %v", operation, name, err, test.refused)
			}
			page, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatal(err)
			}
			changed := 0
			for _, row := range page.Rows {
				if row["score"] != 1.0 {
					changed++
				}
			}
			if changed != test.changed {
				t.Errorf("%s, %s: %d rows changed, want %d", operation, name, changed, test.changed)
			}
		}

		fake := newFakePostgREST(t)
		fake.table("public", "leads", map[string]any{"id": float64(1), "status": "ann"}, map[string]any{"id": float64(2), "status": ""})
		parameters := supabaseToolParams("delete", map[string]any{"filterType": nodes.SupabaseFilterManual,
			"filters": pgConditions(map[string]any{"keyName": "status", "condition": test.condition, "keyValue": test.value})})
		_, err := runSupabase(t, fake, parameters, func(run *pgRun) { run.input = workflow.NodeInput{"main": {{JSON: test.input}}} })
		if test.refused != (err != nil && strings.Contains(err.Error(), "no row is touched")) || !test.refused && err != nil {
			t.Errorf("supabase delete, %s: error = %v, want refused = %v", name, err, test.refused)
		}
	}
}

func TestASupabaseWriteRefusesAPatternWhoseExpressionCameToNothing(t *testing.T) {
	t.Parallel()
	marker := func(template string) any { return map[string]any{"mode": "expression", "value": template} }
	manual := func(value any) map[string]any {
		return map[string]any{"filterType": nodes.SupabaseFilterManual,
			"filters": pgConditions(map[string]any{"keyName": "status", "condition": "ilike", "keyValue": value})}
	}
	text := func(filter, value any) map[string]any {
		return map[string]any{"filterType": nodes.SupabaseFilterString, "filterString": filter, "filterStringParameters": pgParameters(value)}
	}
	for name, test := range map[string]struct {
		extra   map[string]any
		refused bool
	}{
		"nothing, *":                    {manual(marker("*{{ $json.status }}*")), true},
		"nothing, %":                    {manual(marker("%{{ $json.status }}%")), true},
		"filter string":                 {text(marker("status=ilike.*{{ $json.status }}*"), ""), true},
		"filter string's parameter":     {text("status=ilike.$1", marker("*{{ $json.status }}*")), true},
		"filter string's tree":          {text(`or=(status.ilike."*$1*")`, marker("{{ $json.status }}")), true},
		"parameter after the *":         {text("status=ilike.*$1", marker("{{ $json.status }}")), true},
		"typed, and one that is not":    {text("status=ilike.*&status=ilike.*$1", marker("{{ $json.status }}")), true},
		"a text after the *":            {text("status=ilike.*$1", marker("{{ $json.found }}")), false},
		"typed in an expression's text": {text(marker("status=ilike.*&id=eq.{{ $json.id }}"), ""), false},
		"a text":                        {manual(marker("*{{ $json.found }}*")), false},
		"a text in the filter string":   {text("status=ilike.$1", marker("*{{ $json.found }}*")), false},
		"typed":                         {manual("*"), false},
		"typed, beside an expression":   {text("status=ilike.*&id=eq.$1", marker("{{ $json.id }}")), false},
		"typed in the filter's string":  {text("status=ilike.$1", "*"), false},
	} {
		for _, operation := range []string{"delete", "update", "getAll"} {
			fake := newFakePostgREST(t)
			fake.table("public", "leads", map[string]any{"id": float64(1), "status": "new"}, map[string]any{"id": float64(2), "status": "won"})
			parameters := supabaseToolParams(operation, test.extra)
			if operation == "update" {
				parameters["fieldsUi"] = pgFields("status", "done")
			}
			_, err := runSupabase(t, fake, parameters, func(run *pgRun) {
				run.input = workflow.NodeInput{"main": {{JSON: map[string]any{"id": 1.0, "found": "ne"}}}}
			})
			refused := test.refused && operation != "getAll"
			if refused != (err != nil && strings.Contains(err.Error(), "left only wildcards")) || !refused && err != nil {
				t.Errorf("%s, %s: error = %v, want refused = %v", operation, name, err, refused)
			}
			if refused != (len(fake.received()) == 0) {
				t.Errorf("%s, %s: %d requests sent", operation, name, len(fake.received()))
			}
		}
	}
}

// A tool's plain text can hold $fromAI too, which is filled in before the step sees it.
func TestADataTableToolWriteRefusesAPatternOfWildcardsFromTheModel(t *testing.T) {
	t.Parallel()
	for _, value := range []any{datastoreToolFromAI("$fromAI('name')"), "$fromAI('name')", "%$fromAI('name')%", "%"} {
		for name, left := range map[string]int{"%": 2, "ann": 1} {
			for _, operation := range []string{nodes.DatastoreOperationDelete, nodes.DatastoreOperationUpdate} {
				store := datastoreEngine(t)
				id := datastoreTable(t, store, "Customers")
				for _, title := range []string{"ann", "budi"} {
					if _, err := store.Insert(context.Background(), "tenant-a", id, map[string]any{"title": title, "score": 1.0}); err != nil {
						t.Fatal(err)
					}
				}
				if value == "%" {
					left = 0
				}
				parameters := datastoreToolParams(operation, map[string]any{"dataTableId": datastoreLocator("id", id),
					"filters": datastoreConditions(map[string]any{"keyName": "title", "condition": "ilike", "keyValue": value}),
					"columns": datastoreManualColumns(map[string]any{"score": 9.0})})
				descriptor := datastoreToolDescriptor(t, store, datastoreToolIR(t, "Customers", parameters), "tenant-a")
				if _, _, err := tryDatastoreToolAgent(t, store, descriptor, `{"name":"`+name+`"}`); err != nil {
					t.Fatal(err)
				}
				page, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
				if err != nil {
					t.Fatal(err)
				}
				kept := 0
				for _, row := range page.Rows {
					if row["score"] == 1.0 {
						kept++
					}
				}
				if kept != left {
					t.Errorf("%s, %v with %q: %d rows left as they were, want %d", operation, value, name, kept, left)
				}
			}
		}
	}
}

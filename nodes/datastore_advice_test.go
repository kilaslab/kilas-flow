package nodes_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func adviceOn(store nodes.DatastoreStore, steps ...workflow.Node) []webhook.Notice {
	return nodes.DatastoreAdvice(store)(context.Background(), "tenant-a", workflow.Document{Nodes: steps})
}

func dataTableStep(parameters map[string]any) workflow.Node {
	return workflow.Node{ID: "ds-1", Name: "Data table", Type: nodes.DatastoreNodeType, TypeVersion: workflow.V(1), Parameters: parameters}
}

// everyTypeTable is a table with a column of each type, and one row in it.
func everyTypeTable(t *testing.T, store *datastore.Engine) string {
	t.Helper()
	files, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	store.SetFileStorage(files, 1<<10, nil)
	other := datastoreTable(t, store, "other")
	if _, err := store.Insert(context.Background(), "tenant-a", other, map[string]any{"title": "x"}); err != nil {
		t.Fatalf("Insert() error = %v", err)
	}
	table, err := store.Create(context.Background(), "tenant-a", "all types", []datastore.ColumnInput{
		{Name: "c_string", Type: "string"}, {Name: "c_number", Type: "number"}, {Name: "c_boolean", Type: "boolean"},
		{Name: "c_date", Type: "date"}, {Name: "c_integer", Type: "integer"}, {Name: "c_decimal", Type: "decimal"},
		{Name: "c_dateOnly", Type: "dateOnly"}, {Name: "c_options", Type: "options", Options: []string{"new", "done"}},
		{Name: "c_json", Type: "json"}, {Name: "c_reference", Type: "reference", References: other}, {Name: "c_file", Type: "file"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	return table.ID
}

func adviceColumns() []string {
	return []string{"c_string", "c_number", "c_boolean", "c_date", "c_integer", "c_decimal", "c_dateOnly", "c_options", "c_json", "c_reference", "c_file", "createdAt", "gone"}
}

func adviceValues() []any {
	return []any{nil, "", "asal", "12", "1", float64(1), 1.5, true, "2026-12-24", "2026-12-24T10:00:00Z", "new", `{"a":1}`, map[string]any{"a": 1.0}, []any{"a"},
		map[string]any{"mode": "expression", "value": ""}, map[string]any{"mode": "expression", "value": "besok"}}
}

// The advice is worth reading only if it is right both ways: it names every
// value the step then fails on, and no value the step saves. So the step
// itself is the judge here, for every column type.
func TestTheAdviceAboutAWrittenValueIsWhatTheStepThenDoes(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	table := everyTypeTable(t, store)
	step := datastoreNode(t, nil, nil)

	refused := 0
	for _, column := range adviceColumns() {
		for _, value := range adviceValues() {
			parameters := datastoreRowParams(table, "insert", map[string]any{"columns": datastoreManualColumns(map[string]any{column: value})})
			notices := adviceOn(store, dataTableStep(parameters))
			step.Parameters = parameters
			_, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), step, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, datastoreRequest())
			if pointsNowhere := new(datastore.ReferenceError); errors.As(err, &pointsNowhere) {
				continue // Whether the row is there is for the run to find out.
			}
			if (err != nil) != (len(notices) > 0) {
				t.Errorf("%s = %#v: the step says %v, the advice %v", column, value, err, notices)
			}
			if err != nil {
				refused++
			}
		}
	}
	if refused < 40 {
		t.Errorf("only %d values were refused: the table of values no longer tries the rules", refused)
	}
}

func TestTheAdviceAboutAConditionIsWhatTheStepThenDoes(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	table := everyTypeTable(t, store)
	step := datastoreNode(t, nil, nil)

	for _, column := range append(adviceColumns(), "id") {
		for _, condition := range []string{"eq", "neq", "like", "ilike", "gt", "lte", "isEmpty", "isNotEmpty", "nonsense"} {
			for _, value := range adviceValues() {
				parameters := datastoreRowParams(table, "get", map[string]any{"filters": datastoreConditions(map[string]any{"keyName": column, "condition": condition, "keyValue": value})})
				notices := adviceOn(store, dataTableStep(parameters))
				step.Parameters = parameters
				_, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), step, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, datastoreRequest())
				if (err != nil) != (len(notices) > 0) {
					t.Errorf("%s %s %#v: the step says %v, the advice %v", column, condition, value, err, notices)
				}
			}
		}
	}
}

func TestDatastoreAdvice(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	table := everyTypeTable(t, store)
	marker := func(template string) map[string]any { return map[string]any{"mode": "expression", "value": template} }
	insert := func(values map[string]any) map[string]any {
		return datastoreRowParams(table, "insert", map[string]any{"columns": datastoreManualColumns(values)})
	}
	named := func(name string) map[string]any {
		return map[string]any{"resource": "row", "operation": "get", "dataTableId": datastoreLocator("name", name)}
	}
	disabled := dataTableStep(insert(map[string]any{"c_date": "asal"}))
	disabled.Disabled = true
	tool := dataTableStep(insert(map[string]any{"c_date": "asal", "c_string": marker("{{ $fromAI('name') }}")}))
	tool.Type = nodes.DatastoreToolNodeType
	reading := dataTableStep(datastoreRowParams(table, "get", map[string]any{
		"orderBy": map[string]any{"values": []any{map[string]any{"keyName": "gone"}}},
		"filters": datastoreConditions(map[string]any{"keyName": "gone", "condition": "eq", "keyValue": "x"}),
	}))
	reading.Type = nodes.DatastoreToolNodeType

	for name, test := range map[string]struct {
		steps []workflow.Node
		want  []string
	}{
		"a value of another type": {
			[]workflow.Node{dataTableStep(insert(map[string]any{"c_date": "asal"}))},
			[]string{`the column "c_date" takes a date and time, and the text "asal" is not that: change it, or this step fails each time it runs`},
		},
		"an empty value": {
			[]workflow.Node{dataTableStep(insert(map[string]any{"c_options": ""}))},
			[]string{`the column "c_options" takes one of its options and is empty: fill it in, or this step fails each time it runs`},
		},
		"an expression typed as text": {
			[]workflow.Node{dataTableStep(insert(map[string]any{"c_string": "Halo {{ $json.nama }}", "c_number": "{{ $json.total }}"}))},
			[]string{
				`the column "c_number" is filled with "{{ $json.total }}" as plain text, so that text is saved and not the value: switch the column to Expression`,
				`the column "c_string" is filled with "Halo {{ $json.nama }}" as plain text, so that text is saved and not the value: switch the column to Expression`,
			},
		},
		"a template kept as text": {[]workflow.Node{dataTableStep(insert(map[string]any{"c_string": "Halo {{nama}}"}))}, nil},
		"an expression, known only at run time": {
			[]workflow.Node{dataTableStep(insert(map[string]any{"c_date": marker("{{ $json.x }}"), "c_json": map[string]any{"a": marker("{{ $json.y }}")}}))}, nil,
		},
		"an expression for a column that is gone": {
			[]workflow.Node{dataTableStep(insert(map[string]any{"gone": marker("{{ $json.x }}")}))},
			[]string{`the data table has no column "gone": open this step and choose its columns again, or it fails each time it runs`},
		},
		"automatic mapping": {
			[]workflow.Node{dataTableStep(datastoreRowParams(table, "insert", map[string]any{"columns": map[string]any{"mappingMode": property.MappingAuto, "value": map[string]any{"c_date": "asal"}}}))}, nil,
		},
		"a step that is switched off": {[]workflow.Node{disabled}, nil},
		"an agent's tool": {
			[]workflow.Node{tool},
			[]string{`the column "c_date" takes a date and time, and the text "asal" is not that: change it, or this step fails each time it runs`},
		},
		"an agent's tool that reads, where the agent brings its own conditions": {[]workflow.Node{reading}, nil},
		"a value of another JSON type": {
			[]workflow.Node{dataTableStep(insert(map[string]any{"c_string": []any{1.0}, "c_boolean": 5.0, "c_number": "1.500"}))},
			[]string{
				`the column "c_boolean" takes true or false, and the value "5" is not that: change it, or this step fails each time it runs`,
				`the column "c_number" takes a number, and the text "1.500" is not that: change it, or this step fails each time it runs`,
				`the column "c_string" takes text, and the value "[1]" is not that: change it, or this step fails each time it runs`,
			},
		},
		"values that the step converts":           {[]workflow.Node{dataTableStep(insert(map[string]any{"c_string": 12.0, "c_boolean": "true", "c_integer": "2", "c_date": ""}))}, nil},
		"another product's template kept as text": {[]workflow.Node{dataTableStep(insert(map[string]any{"c_string": "Hi {{ $name }}"}))}, nil},
		"a condition that reads no value": {
			[]workflow.Node{dataTableStep(datastoreRowParams(table, "get", map[string]any{"filters": datastoreConditions(map[string]any{"keyName": "c_string", "condition": "isEmpty", "keyValue": "{{ $json.x }}"})}))}, nil,
		},
		"a sort by a column with no order": {
			[]workflow.Node{dataTableStep(datastoreRowParams(table, "get", map[string]any{"orderBy": map[string]any{"values": []any{map[string]any{"keyName": "c_json"}}}}))},
			[]string{`the rows cannot be sorted by the column "c_json", because it takes a JSON value: choose another column, or this step fails each time it runs`},
		},
		"a table that is gone": {
			[]workflow.Node{dataTableStep(datastoreRowParams("ds_gone", "get", nil)), dataTableStep(named("nobody made this"))},
			[]string{
				"the data table this step uses no longer exists: choose another one, or this step fails each time it runs",
				"the data table this step uses no longer exists: choose another one, or this step fails each time it runs",
			},
		},
		"a table the workflow makes itself": {
			[]workflow.Node{dataTableStep(map[string]any{"resource": "table", "operation": "create", "name": "later"}), dataTableStep(named("later"))}, nil,
		},
		"counting up a column of text": {
			[]workflow.Node{dataTableStep(datastoreRowParams(table, "increment", map[string]any{"counterColumn": "c_string", "filters": datastoreConditions(map[string]any{"keyName": "id", "condition": "eq", "keyValue": 1.0})}))},
			[]string{`the column "c_string" cannot be counted up, because it takes text: choose a number column, or this step fails each time it runs`},
		},
		"a condition and a sort on what is not there": {
			[]workflow.Node{dataTableStep(datastoreRowParams(table, "get", map[string]any{
				"orderBy": map[string]any{"values": []any{map[string]any{"keyName": "gone", "direction": "asc"}}},
				"filters": datastoreConditions(map[string]any{"keyName": "c_date", "condition": "eq", "keyValue": "asal"}, map[string]any{"keyName": "c_string", "condition": "eq", "keyValue": "{{ $json.a }}"}),
			}))},
			[]string{
				`the condition on the column "c_string" compares with "{{ $json.a }}" as plain text, not with the value: switch the condition to Expression`,
				`the data table has no column "gone": open this step and choose its columns again, or it fails each time it runs`,
				`the condition on the column "c_date" does not fit it, because it takes a date and time: change the condition, or this step fails each time it runs`,
			},
		},
		"many wrong columns at once": {
			[]workflow.Node{dataTableStep(insert(map[string]any{"g1": "", "g2": "", "g3": "", "g4": "", "g5": "", "g6": "", "g7": ""}))},
			[]string{
				`the data table has no column "g1": open this step and choose its columns again, or it fails each time it runs`,
				`the data table has no column "g2": open this step and choose its columns again, or it fails each time it runs`,
				`the data table has no column "g3": open this step and choose its columns again, or it fails each time it runs`,
				`the data table has no column "g4": open this step and choose its columns again, or it fails each time it runs`,
				`the data table has no column "g5": open this step and choose its columns again, or it fails each time it runs`,
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, notice := range adviceOn(store, test.steps...) {
				if notice.NodeID != "ds-1" || !strings.HasPrefix(notice.NodeType, "kilasflow.datastore") {
					t.Errorf("notice is about %s (%s), want the step", notice.NodeID, notice.NodeType)
				}
				got = append(got, notice.Message)
			}
			if fmt.Sprint(got) != fmt.Sprint(test.want) {
				t.Errorf("advice = %s\nwant %s", strings.Join(got, "\n"), strings.Join(test.want, "\n"))
			}
		})
	}
}

// A column that must be filled in is as wrong when it is left out.
func TestTheAdviceAboutARequiredColumn(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	table, err := store.Create(context.Background(), "tenant-a", "leads", []datastore.ColumnInput{
		{Name: "phone", Type: "string", Required: true}, {Name: "status", Type: "string", Required: true, Default: "new"}, {Name: "note", Type: "string"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	byPhone := map[string]any{"filters": datastoreConditions(map[string]any{"keyName": "phone", "condition": "eq", "keyValue": "62812"})}
	byNote := map[string]any{"filters": datastoreConditions(map[string]any{"keyName": "note", "condition": "eq", "keyValue": "x"})}
	for name, test := range map[string]struct {
		operation string
		more      map[string]any
		values    map[string]any
		want      bool
	}{
		"an insert without it":                             {"insert", nil, map[string]any{"note": "x"}, true},
		"an insert with it":                                {"insert", nil, map[string]any{"PHONE": "62812"}, false},
		"an insert that empties it":                        {"insert", nil, map[string]any{"phone": nil}, true},
		"an update without it":                             {"update", byNote, map[string]any{"note": "y"}, false},
		"an upsert without it, which may only ever update": {"upsert", byNote, map[string]any{"note": "x"}, false},
		"an upsert that finds the row by it":               {"upsert", byPhone, map[string]any{"note": "x"}, false},
	} {
		parameters := datastoreRowParams(table.ID, test.operation, test.more)
		parameters["columns"] = datastoreManualColumns(test.values)
		notices := adviceOn(store, dataTableStep(parameters))
		if (len(notices) > 0) != test.want {
			t.Errorf("%s: advice = %v, want some: %v", name, notices, test.want)
		}
		_, err := nodes.NewDatastoreExecutor(store).Execute(context.Background(), datastoreNode(t, parameters, nil), workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, datastoreRequest())
		if test.operation != "upsert" && (err != nil) != test.want {
			t.Errorf("%s: the step says %v, want a refusal: %v", name, err, test.want)
		}
		if _, err := store.Clear(context.Background(), "tenant-a", table.ID); err != nil {
			t.Fatalf("Clear() error = %v", err)
		}
	}
}

// An agent's tool fills in $fromAI in plain text as well as in an expression,
// so neither is a mistake; the tool itself is the judge.
func TestTheAdviceAboutAnAgentsToolIsWhatTheToolThenDoes(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	table := everyTypeTable(t, store)
	for name, test := range map[string]struct {
		columns   map[string]any
		arguments string
		want      bool
	}{
		"text for the agent to fill":      {map[string]any{"c_string": "{{ $fromAI('name') }}"}, `{"name":"Dewi"}`, false},
		"a bare call in a number column":  {map[string]any{"c_number": "$fromAI('qty', '', 'number')"}, `{"qty":2}`, false},
		"an expression for the agent":     {map[string]any{"c_string": datastoreToolFromAI(`$fromAI('name')`)}, `{"name":"Dewi"}`, false},
		"a fixed value that does not fit": {map[string]any{"c_string": "{{ $fromAI('name') }}", "c_date": "asal"}, `{"name":"Dewi"}`, true},
		"a text that is no number":        {map[string]any{"c_string": "{{ $fromAI('name') }}", "c_integer": "1.5"}, `{"name":"Dewi"}`, true},
		"an empty number":                 {map[string]any{"c_string": "{{ $fromAI('name') }}", "c_integer": ""}, `{"name":"Dewi"}`, false},
	} {
		parameters := datastoreRowParams(table, "insert", map[string]any{"toolDescription": "Adds a row.", "columns": datastoreManualColumns(test.columns)})
		step := dataTableStep(parameters)
		step.Type = nodes.DatastoreToolNodeType
		if notices := adviceOn(store, step); (len(notices) > 0) != test.want {
			t.Errorf("%s: advice = %v, want some: %v", name, notices, test.want)
		}
		events, _ := runDatastoreToolAgent(t, store, datastoreToolDescriptor(t, store, datastoreToolIR(t, "add_row", parameters), "tenant-a"), test.arguments)
		if failure, failed := datastoreToolEvent(events, ai.EventToolFailed); failed != test.want {
			t.Errorf("%s: the tool failed: %v (%s), want %v", name, failed, failure, test.want)
		}
	}
}

type brokenDatastore struct{ nodes.DatastoreStore }

func (brokenDatastore) GetDatastore(context.Context, string, string) (*datastore.Datastore, error) {
	return nil, errors.New("the database is away")
}

// A store that cannot answer says nothing about the step.
func TestNoAdviceWithoutAnAnswerFromTheStore(t *testing.T) {
	t.Parallel()
	step := dataTableStep(datastoreRowParams("ds", "get", nil))
	if got := adviceOn(brokenDatastore{}, step); len(got) != 0 {
		t.Errorf("advice = %v from a store that failed", got)
	}
	if got := adviceOn(nil, step); len(got) != 0 {
		t.Errorf("advice = %v from no store", got)
	}
	// Another tenant's table reads as one that is not there.
	store := datastoreEngine(t)
	table := datastoreTable(t, store, "mine")
	other := nodes.DatastoreAdvice(store)(context.Background(), "tenant-b", workflow.Document{Nodes: []workflow.Node{dataTableStep(datastoreRowParams(table, "get", nil))}})
	if len(other) != 1 || !strings.Contains(other[0].Message, "no longer exists") {
		t.Errorf("another tenant's table = %v, want one notice that it is not there", other)
	}
}

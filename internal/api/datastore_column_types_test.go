package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// The column types and constraints of FEAT-z90r5a over HTTP: a definition
// reads back with its constraints, values come back in their typed form, and
// every refusal names the column (and, in an import, the line).
func TestTypedColumnsOverHTTP(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	customers := createDatastore(t, handler, "Customers")
	created := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{
		"name": "Orders",
		"columns": []any{
			map[string]any{"name": "title", "type": "string", "required": true},
			map[string]any{"name": "qty", "type": "integer", "default": 1},
			map[string]any{"name": "price", "type": "decimal"},
			map[string]any{"name": "due", "type": "dateOnly"},
			map[string]any{"name": "stage", "type": "options", "options": []string{"todo", "done"}, "default": "todo"},
			map[string]any{"name": "meta", "type": "json"},
			map[string]any{"name": "customer", "type": "reference", "references": customers.ID},
		},
	}, http.StatusCreated)
	id := created["id"].(string)
	columns := created["columns"].([]any)
	stage := columns[4].(map[string]any)
	if stage["default"] != "todo" || len(stage["options"].([]any)) != 2 {
		t.Fatalf("options column = %+v", stage)
	}
	if columns[0].(map[string]any)["required"] != true || columns[6].(map[string]any)["references"] != customers.ID {
		t.Fatalf("columns = %+v", columns)
	}

	customer := requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+customers.ID+"/rows",
		map[string]any{"values": map[string]any{}}, http.StatusCreated)
	row := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+id+"/rows", map[string]any{"values": map[string]any{
		"title": "a", "price": "19.90", "due": "2026-12-15", "meta": map[string]any{"tags": []any{"x"}}, "customer": customer["id"],
	}}, http.StatusCreated)
	for name, want := range map[string]any{"qty": 1.0, "price": "19.9", "due": "2026-12-15", "stage": "todo", "customer": customer["id"]} {
		if row[name] != want {
			t.Errorf("%s = %#v, want %#v", name, row[name], want)
		}
	}
	if meta, ok := row["meta"].(map[string]any); !ok || len(meta["tags"].([]any)) != 1 {
		t.Errorf("meta = %#v, want the document", row["meta"])
	}

	for _, refusal := range []struct {
		values   map[string]any
		location string
	}{
		{map[string]any{"qty": 2}, "body.title"},
		{map[string]any{"title": "a", "customer": 999}, "body.customer"},
	} {
		recorder := doJSON(t, handler, http.MethodPost, "/api/v1/datastores/"+id+"/rows", map[string]any{"values": refusal.values})
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%v = %d, want 422 (body: %s)", refusal.values, recorder.Code, recorder.Body)
		}
		problem := decodeProblem(t, recorder)
		if len(problem.Errors) != 1 || problem.Errors[0].Location != refusal.location {
			t.Errorf("%v: problem = %+v, want one error at %s", refusal.values, problem, refusal.location)
		}
	}
	recorder := doJSON(t, handler, http.MethodPost, "/api/v1/datastores/"+id+"/rows", map[string]any{"values": map[string]any{"title": "a", "stage": "later"}})
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "stage") {
		t.Errorf("option outside the list = %d %s, want 422 naming stage", recorder.Code, recorder.Body)
	}

	// The referenced table holds a referenced row and cannot be dropped.
	recorder = doJSON(t, handler, http.MethodDelete, "/api/v1/datastores/"+customers.ID, nil)
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "customer") {
		t.Errorf("drop referenced table = %d %s, want 409 naming the column", recorder.Code, recorder.Body)
	}
	// A definition the engine refuses names its field.
	recorder = doJSON(t, handler, http.MethodPost, "/api/v1/datastores/"+id+"/columns",
		map[string]any{"name": "owner", "type": "string", "required": true})
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "already holds 1 rows") {
		t.Errorf("required column on a filled table = %d %s", recorder.Code, recorder.Body)
	}
	added := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+id+"/columns",
		map[string]any{"name": "owner", "type": "string", "required": true, "default": "ops"}, http.StatusOK)
	if added["default"] != "ops" || added["required"] != true {
		t.Errorf("added column = %+v", added)
	}
}

// A CSV import reads each new type from its cell and refuses a bad cell with
// its line and column; an export of json re-imports to the same document.
func TestTypedColumnsCSVRoundTrip(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := requestJSON[datastoreResource](t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{
		"name": "Typed",
		"columns": []any{
			map[string]any{"name": "title", "type": "string", "required": true},
			map[string]any{"name": "qty", "type": "integer"},
			map[string]any{"name": "price", "type": "decimal"},
			map[string]any{"name": "due", "type": "dateOnly"},
			map[string]any{"name": "stage", "type": "options", "options": []string{"todo", "done"}},
			map[string]any{"name": "meta", "type": "json"},
		},
	}, http.StatusCreated)
	file := "title,qty,price,due,stage,meta\n" +
		"a,3,1.50,2026-12-15,todo,\"{\"\"k\"\":[1,2]}\"\n" +
		"b,-4,-1500.5,2026-01-01,done,\"\"\"text\"\"\"\n"
	report := importCSV(t, handler, created.ID, file, http.StatusOK)
	if report.Inserted != 2 || len(report.Failed) != 0 {
		t.Fatalf("import = %+v, want 2 rows", report)
	}
	text, _ := exportCSV(t, handler, created.ID, "")
	want := "title,qty,price,due,stage,meta\n" +
		"a,3,1.5,2026-12-15,todo,\"{\"\"k\"\":[1,2]}\"\n" +
		"b,-4,-1500.5,2026-01-01,done,\"\"\"text\"\"\"\n"
	if text != want {
		t.Errorf("export =\n%s\nwant\n%s", text, want)
	}
	// The export imports again to the same rows.
	again := importCSV(t, handler, created.ID, text, http.StatusOK)
	if again.Inserted != 2 || len(again.Failed) != 0 {
		t.Errorf("re-import = %+v", again)
	}

	bad := "title,qty,price,due,stage,meta\n" +
		",1.5,abc,2026-02-30,later,{oops\n"
	report = importCSV(t, handler, created.ID, bad, http.StatusOK)
	if len(report.Failed) != 1 || report.Failed[0].Line != 2 || report.Failed[0].Column != "qty" {
		t.Errorf("bad row = %+v, want line 2 column qty first", report.Failed)
	}
	for column, cell := range map[string]string{"price": "abc", "due": "2026-02-30", "stage": "later", "meta": "{oops"} {
		file := "title,qty,price,due,stage,meta\n"
		values := map[string]string{"title": "x", "qty": "1", "price": "1", "due": "2026-12-15", "stage": "todo", "meta": "1"}
		values[column] = cell
		file += values["title"] + "," + values["qty"] + "," + values["price"] + "," + values["due"] + "," + values["stage"] + "," + values["meta"] + "\n"
		report := importCSV(t, handler, created.ID, file, http.StatusOK)
		if len(report.Failed) != 1 || report.Failed[0].Column != column || report.Failed[0].Line != 2 {
			t.Errorf("%s=%q: failed = %+v, want line 2 naming %s", column, cell, report.Failed, column)
		}
	}
	// A file without a required column is refused as a whole.
	importCSV(t, handler, created.ID, "qty\n1\n", http.StatusUnprocessableEntity)
}

package api_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// A table takes its own export back: a cell that held nothing holds nothing
// again, in a unique column and in one with a default as well.
func TestImportTakesEmptyCellsFromItsOwnExport(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	columns := []map[string]any{
		{"name": "name", "type": "string"},
		{"name": "email", "type": "string", "unique": true},
		{"name": "seats", "type": "integer", "default": 5},
		{"name": "code", "type": "integer", "required": true, "default": 7},
	}
	create := func(name string) string {
		return requestJSON[datastoreResource](t, handler, http.MethodPost, "/api/v1/datastores",
			map[string]any{"name": name, "columns": columns}, http.StatusCreated).ID
	}
	from, to := create("from"), create("to")
	insertRow(t, handler, from, map[string]any{"name": "a", "email": "a@example.com"})
	insertRow(t, handler, from, map[string]any{"name": "b", "seats": nil})
	insertRow(t, handler, from, map[string]any{"name": "c", "seats": nil, "code": 1})

	file, _ := exportCSV(t, handler, from, "")
	if report := importCSV(t, handler, to, file, http.StatusOK); report.Inserted != 3 {
		t.Fatalf("import = %+v, want the 3 rows of the export", report)
	}
	want, got := listRows(t, handler, from), listRows(t, handler, to)
	for index := range want {
		for _, column := range []string{"name", "email", "seats", "code"} {
			if !reflect.DeepEqual(got[index][column], want[index][column]) {
				t.Errorf("row %d %s = %#v, want %#v", index+1, column, got[index][column], want[index][column])
			}
		}
	}

	// A required column has no empty cell to keep, so it takes its default.
	importCSV(t, handler, to, "name,code\nd,\n", http.StatusOK)
	if rows := listRows(t, handler, to); rows[3]["code"] != float64(7) {
		t.Errorf("an empty required cell = %v, want the default 7", rows[3]["code"])
	}
}

// Excel separates cells with semicolons where the comma is the decimal
// separator, and copies out of a sheet have tabs.
func TestImportReadsSemicolonAndTabFiles(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	for name, file := range map[string]string{
		"semicolon": "\xef\xbb\xbfname;note\r\nAda;x, y\r\n\"B;C\";\r\n",
		"tab":       "name\tnote\nAda\tx, y\nB;C\t\n",
	} {
		created := createDatastoreWithColumns(t, handler, name, [2]string{"name", "string"}, [2]string{"note", "string"})
		if report := importCSV(t, handler, created.ID, file, http.StatusOK); report.Inserted != 2 {
			t.Fatalf("%s: import = %+v, want 2 rows", name, report)
		}
		rows := listRows(t, handler, created.ID)
		if rows[0]["name"] != "Ada" || rows[0]["note"] != "x, y" || rows[1]["name"] != "B;C" {
			t.Errorf("%s: rows = %v", name, rows)
		}
		if report := importCSV(t, handler, created.ID, strings.Replace(file, "Ada", "Ada\xe9", 1), http.StatusUnprocessableEntity); report.Inserted != 0 {
			t.Errorf("%s: a file in another encoding imported %d rows", name, report.Inserted)
		}
	}
}

// A file in a code page such as Windows-1252 is refused whole, with what to do.
func TestImportRefusesAFileThatIsNotUTF8(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastoreWithColumns(t, handler, "Places", [2]string{"name", "string"})
	recorder := importBody(t, handler, created.ID, "", "text/csv", "name\ncaf\xe9\n")
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "UTF-8") {
		t.Errorf("csv = %d %s, want 422 that names UTF-8", recorder.Code, recorder.Body)
	}
	recorder = importBody(t, handler, created.ID, "", "application/x-ndjson", "{\"name\":\"caf\xe9\"}\n")
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "UTF-8") {
		t.Errorf("ndjson = %d %s, want 422 that names UTF-8", recorder.Code, recorder.Body)
	}
	if count := rowCount(t, handler, created.ID); count != 0 {
		t.Errorf("%d rows stored, want none", count)
	}
}

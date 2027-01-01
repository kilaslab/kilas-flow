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

// An option can be made with a space at its end, and an export writes it so.
func TestImportTakesAnOptionWithSpacesAroundIt(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := requestJSON[datastoreResource](t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{
		"name": "Stages", "columns": []map[string]any{{"name": "stage", "type": "options", "options": []string{"new", "new ", " ", "done"}}},
	}, http.StatusCreated)
	stages := []any{"new", "new ", " ", "done"}
	for _, stage := range stages {
		insertRow(t, handler, created.ID, map[string]any{"stage": stage})
	}
	file, _ := exportCSV(t, handler, created.ID, "")
	// A cell with spaces that no option has is the option without them.
	if report := importCSV(t, handler, created.ID, file+" done \n", http.StatusOK); report.Inserted != 5 || len(report.Failed) != 0 {
		t.Fatalf("import of its own export = %+v, want 5 rows", report)
	}
	rows := listRows(t, handler, created.ID)
	for index, want := range append(stages, "done") {
		if got := rows[len(stages)+index]["stage"]; got != want {
			t.Errorf("row %d = %q, want %q", index, got, want)
		}
	}
}

// Extract From File calls the second of two columns "phone" phone_1, and so does an import.
func TestImportReadsTheSecondColumnOfAName(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	two := createDatastoreWithColumns(t, handler, "Two", [2]string{"phone", "string"}, [2]string{"phone_1", "string"}, [2]string{"phone_2", "string"})
	if report := importCSV(t, handler, two.ID, "phone,Phone,phone_1\n0812,0813,0814\n", http.StatusOK); report.Inserted != 1 {
		t.Fatalf("import = %+v, want one row", report)
	}
	if row := listRows(t, handler, two.ID)[0]; row["phone"] != "0812" || row["phone_2"] != "0813" || row["phone_1"] != "0814" {
		t.Errorf("row = %v", row)
	}
	one := createDatastoreWithColumns(t, handler, "One", [2]string{"phone", "string"})
	recorder := importBody(t, handler, one.ID, "", "text/csv", "phone,phone\n0812,0813\n")
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "phone_1") {
		t.Errorf("without a column for the second = %d %s, want a refusal that names phone_1", recorder.Code, recorder.Body)
	}
}

func TestImportRefusesAHeaderOfVeryManyCellsAtOnce(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastoreWithColumns(t, handler, "One", [2]string{"a", "string"}, [2]string{"a_1", "string"})
	importCSV(t, handler, created.ID, strings.Repeat("a,", 2_000_000)+"a\n", http.StatusUnprocessableEntity)
}

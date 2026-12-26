package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kilaslab/kilas-flow/internal/datastore"
)

// A file holding more records than the table may hold can never import, so
// every reader stops at that count instead of decoding the rest into memory.
// Refused records count too: they are held as report entries.
func TestImportReadersStopPastTheRecordCeiling(t *testing.T) {
	readImport := func(format, body string, maxRecords int) error {
		file := importFile{format: format, body: []byte(body), columns: []datastore.ColumnDef{{Name: "note", Type: datastore.ColumnString}}, maxValueBytes: 1 << 20, maxRecords: maxRecords}
		_, err := file.check(datastore.ColumnDef{})
		return err
	}
	readers := map[string]func(body string, maxRecords int) error{
		"csv": func(body string, maxRecords int) error {
			return readImport(importFormatCSV, "note\n"+body, maxRecords)
		},
		"json": func(body string, maxRecords int) error {
			lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
			array := make([]string, 0, len(lines))
			for _, line := range lines {
				array = append(array, `{"note":"`+line+`"}`)
			}
			return readImport(importFormatJSON, "["+strings.Join(array, ",")+"]", maxRecords)
		},
		"ndjson": func(body string, maxRecords int) error {
			var out strings.Builder
			for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
				out.WriteString(`{"note":"` + line + `"}` + "\n\n")
			}
			return readImport(importFormatNDJSON, out.String(), maxRecords)
		},
	}
	for name, read := range readers {
		t.Run(name, func(t *testing.T) {
			if err := read("a\nb\nc\n", 3); err != nil {
				t.Errorf("three records at a ceiling of 3: %v", err)
			}
			if err := read("a\nb\nc\nd\n", 3); err == nil || !strings.Contains(err.Error(), "more than 3 records") {
				t.Errorf("four records at a ceiling of 3: err = %v, want the record ceiling", err)
			}
		})
	}
	// A refused record is held as an issue, so it counts toward the ceiling.
	err := readImport(importFormatNDJSON, "{\"other\":1}\n{\"other\":2}\n{\"other\":3}\n", 2)
	if err == nil || !strings.Contains(err.Error(), "more than 2 records") {
		t.Errorf("three refused records at a ceiling of 2: err = %v", err)
	}
}

// The process holds a bounded number of import jobs, whatever tenant they
// belong to: past it, a new job is refused before any record is made.
func TestStartImportRefusesPastTheProcessCeiling(t *testing.T) {
	for range importHeldJobs {
		importHeld <- struct{}{}
	}
	defer func() {
		for range importHeldJobs {
			<-importHeld
		}
	}()
	// A nil store proves the refusal comes first: nothing is recorded.
	_, err := (&Datastores{}).startImport(context.Background(), "tenant-a", "datastore_1", "", importFile{format: importFormatJSON}, importCheck{})
	var status huma.StatusError
	if !errors.As(err, &status) || status.GetStatus() != http.StatusTooManyRequests {
		t.Fatalf("startImport with the process full = %v, want 429", err)
	}
}

// A write refused underneath the engine (a driver or connection failure)
// names physical tables in its text and is not the caller's to fix: the
// import reports it generically and marks it internal, while the engine's own
// refusals about the rows keep their message.
func TestImportRefusalHidesDriverFailures(t *testing.T) {
	rows := importFile{format: importFormatCSV, body: []byte("note\na\nb\n"), columns: []datastore.ColumnDef{{Name: "note", Type: datastore.ColumnString}}, maxValueBytes: 100, maxRecords: 10}
	driver := &pgconn.PgError{Code: "53100", Message: `could not extend file for relation "ds_0123abcd"`}
	message, internal := importRefusalMessage(context.Background(), &datastore.BatchRowError{Index: 1, Err: driver}, rows)
	if !internal || strings.Contains(message, "ds_0123abcd") {
		t.Errorf("driver failure = %q (internal %v), want a generic internal message", message, internal)
	}
	// A connection that breaks reports neither a driver's type nor a code.
	if message, internal := importRefusalMessage(context.Background(), &datastore.BatchRowError{Index: 1, Err: io.ErrUnexpectedEOF}, rows); !internal {
		t.Errorf("a lost connection = %q, want an internal failure", message)
	}
	required := &datastore.BatchRowError{Index: 1, Err: &datastore.RequiredValueError{Column: "title"}}
	message, internal = importRefusalMessage(context.Background(), required, rows)
	if internal || !strings.Contains(message, "line 3") || !strings.Contains(message, `"title"`) {
		t.Errorf("required refusal = %q (internal %v), want line 3 naming title", message, internal)
	}
}

// What is kept of a file is its text and what is wrong with it, not its rows,
// which take many times as much.
func TestACheckedFileIsNotHeldAsRows(t *testing.T) {
	var csv, ndjson strings.Builder
	csv.WriteString("a,b,c,d,e,f\n")
	for range 50_000 {
		csv.WriteString("1,2,3,4,5,6\n")
		ndjson.WriteString(`{"a":1,"b":2,"c":3,"d":4,"e":5,"f":6}` + "\n")
	}
	var columns []datastore.ColumnDef
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		columns = append(columns, datastore.ColumnDef{Name: name, Type: datastore.ColumnNumber})
	}
	heap := func() int64 {
		var stats runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&stats)
		return int64(stats.HeapAlloc)
	}
	for format, body := range map[string]string{importFormatCSV: csv.String(), importFormatNDJSON: ndjson.String(),
		importFormatJSON: "[" + strings.ReplaceAll(strings.TrimSpace(ndjson.String()), "\n", ",\n") + "]"} {
		file := importFile{format: format, body: []byte(body), columns: columns, maxValueBytes: 1 << 20, maxRecords: 100_000}
		before := heap()
		checked, err := file.check(datastore.ColumnDef{})
		if err != nil || checked.records != 50_000 || len(checked.failed) != 0 {
			t.Fatalf("%s: %+v, %v", format, checked, err)
		}
		if held := heap() - before; held > 1<<20 {
			t.Errorf("%s: %d MB are held after the check", format, held>>20)
		}
		rows, most := 0, int64(0)
		for values := range file.rows() {
			if rows++; rows%25_000 == 0 {
				most = max(most, heap()-before)
			}
			if values["f"] != 6.0 {
				t.Fatalf("%s: row %d is %v", format, rows, values)
			}
		}
		if rows != 50_000 || most > 2<<20 {
			t.Errorf("%s: %d rows were read again, and %d MB held meanwhile", format, rows, most>>20)
		}
		if line := file.line(49_999); line != map[string]int{importFormatCSV: 50_001, importFormatNDJSON: 50_000, importFormatJSON: 50_000}[format] || file.line(50_000) != 0 || file.line(-1) != 0 {
			t.Errorf("%s: the last row is said to be on line %d", format, line)
		}
		runtime.KeepAlive(file)
	}
}

// The files of all imports share an amount of memory. One larger than that is
// taken while no other is held.
func TestFilesShareTheMemoryForImports(t *testing.T) {
	first, ok := takeImportMemory(60, 100)
	if !ok {
		t.Fatal("the first file found no room")
	}
	if _, ok := takeImportMemory(60, 100); ok {
		t.Error("two files of 60 were taken with room for 100")
	}
	second, ok := takeImportMemory(40, 100)
	if !ok {
		t.Error("a file that fits beside the other was refused")
	}
	first()
	first() // is counted once
	second()
	large, ok := takeImportMemory(1000, 100)
	if !ok {
		t.Fatal("a large file was refused though no other is held")
	}
	large()
	if importMemory.held != 0 {
		t.Errorf("%d bytes are still held", importMemory.held)
	}
}

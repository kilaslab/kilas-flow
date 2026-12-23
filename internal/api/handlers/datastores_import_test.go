package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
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
	cols := []datastore.ColumnDef{{Name: "note", Type: datastore.ColumnString}}
	readers := map[string]func(body string, maxRecords int) error{
		"csv": func(body string, maxRecords int) error {
			_, _, _, err := decodeCSVImport([]byte("note\n"+body), cols, 1<<20, maxRecords)
			return err
		},
		"json": func(body string, maxRecords int) error {
			lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
			array := make([]string, 0, len(lines))
			for _, line := range lines {
				array = append(array, `{"note":"`+line+`"}`)
			}
			_, _, _, err := decodeJSONImport([]byte("["+strings.Join(array, ",")+"]"), cols, 1<<20, maxRecords, false)
			return err
		},
		"ndjson": func(body string, maxRecords int) error {
			var out strings.Builder
			for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
				out.WriteString(`{"note":"` + line + `"}` + "\n\n")
			}
			_, _, _, err := decodeJSONImport([]byte(out.String()), cols, 1<<20, maxRecords, true)
			return err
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
	_, _, _, err := decodeJSONImport([]byte("{\"other\":1}\n{\"other\":2}\n{\"other\":3}\n"), cols, 1<<20, 2, true)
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
	_, err := (&Datastores{}).startImport(context.Background(), "tenant-a", "datastore_1", importFormatJSON, "", nil, 0, nil)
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
	rows := []csvDecodedRow{{line: 2}, {line: 3}}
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

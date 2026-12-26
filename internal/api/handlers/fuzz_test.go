package handlers

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datastore"
)

// fuzzCSVMaxValueBytes is deliberately small so the string length check is
// reached by inputs the fuzzer can actually produce.
const fuzzCSVMaxValueBytes = 64

// fuzzCSVMaxRecords bounds a fuzzed file the way the import's record limit
// does, well above anything the fuzzer writes.
const fuzzCSVMaxRecords = 10000

// fuzzCSVColumns is a table with a column of each scalar type the import
// parses. The other types bind through datastore.CoerceValue, which has its
// own tests.
func fuzzCSVColumns() []datastore.ColumnDef {
	return []datastore.ColumnDef{
		{Name: "name", Type: datastore.ColumnString},
		{Name: "score", Type: datastore.ColumnNumber},
		{Name: "active", Type: datastore.ColumnBoolean},
		{Name: "seen", Type: datastore.ColumnDate},
		{Name: "count", Type: datastore.ColumnInteger},
	}
}

// FuzzCSVImport feeds arbitrary uploads to decodeCSVImport, the parser behind
// POST /datastores/{id}/rows/import, and checks what it answers rather than
// only that it answers:
//
//   - it never panics;
//   - every record after the header is accounted for exactly once, as a
//     decoded row, a skipped blank line or a failed row — counted against an
//     independent read of the same bytes;
//   - a decoded row names only the table's columns, with each value of its
//     column's type and a string no longer than the limit, and encodes as
//     JSON, because that is how every row API answers with it;
//   - every issue names a column the header carries;
//   - a decoded row survives the export: rendered by csvExportRecord and
//     written by csvWriteRecord as ExportRows writes it, it imports back to
//     the same values (a date to the millisecond the export keeps).
func FuzzCSVImport(f *testing.F) {
	for _, seed := range []string{
		"name,score,active,seen\n,,,\n",
		"name,count\nAda,42\nGrace,-7\nLinus,9007199254740993\nx,1.5\n",
		"name,score,active,seen\nAda,3,true,2024-03-05\nGrace,-1.5,no,2024-03-05T10:20:30.123Z\n",
		"name,score\na@example.com,3\n   \nb@example.com,not-a-number\nc@example.com,5\n",
		"\xef\xbb\xbfname\na@example.com\nb@example.com\n",
		"name,score,active\n'-5,'-1.5,true\n'=1+1,'+2,false\n",
		"name,score,active\n\"quoted, with comma\",1e3,1\n\"multi\nline\",0,0\n",
		"name\n\"''=x\"\n' @y\n",
		"SCORE,Name\n4,x\n5\n6,y,z\n",
		"name,name\n",
		"id,name\n1,x\n",
		"seen\n2024-03-05 10:20:30\n2024-03-05 10:20:30.5+02:00\nyesterday\n",
		"name\n\"unterminated\n",
		"",
		",\n",
		"name;score;seen\nAda, Countess;3;\n;;\n",
		"\xef\xbb\xbfname\tcount\nAda\t3\n",
		"name,score\ncaf\xe9,1\n",
	} {
		f.Add([]byte(seed))
	}

	columns := fuzzCSVColumns()
	f.Fuzz(func(t *testing.T, body []byte) {
		rows, skipped, failed, err := decodeCSVImport(body, columns, fuzzCSVMaxValueBytes, fuzzCSVMaxRecords)
		if err != nil {
			return
		}

		header, records := fuzzReadCSV(t, body)
		if got := len(rows) + skipped + len(failed); got != records {
			t.Fatalf("%d rows + %d skipped + %d failed = %d, but the file has %d records", len(rows), skipped, len(failed), got, records)
		}
		inHeader := map[string]bool{}
		for _, cell := range header {
			inHeader[strings.ToLower(cell)] = true
		}
		for _, issue := range failed {
			if !inHeader[strings.ToLower(issue.Column)] {
				t.Fatalf("issue %+v names a column the header %q does not carry", issue, header)
			}
		}

		byName := map[string]datastore.ColumnDef{}
		for _, column := range columns {
			byName[column.Name] = column
		}
		for _, row := range rows {
			for name, value := range row.values {
				column, ok := byName[name]
				if !ok {
					t.Fatalf("row %d carries %q, which is not a column", row.line, name)
				}
				fuzzCheckCSVValue(t, column, value)
			}
			if _, err := json.Marshal(row.values); err != nil {
				t.Fatalf("row %d = %#v does not encode as JSON: %v", row.line, row.values, err)
			}
		}

		if len(rows) == 0 {
			return
		}
		// The export writes the table's columns, by their canonical names.
		exportHeader := make([]string, 0, len(header))
		for _, cell := range header {
			for _, column := range columns {
				if strings.EqualFold(column.Name, cell) {
					exportHeader = append(exportHeader, column.Name)
				}
			}
		}
		var buffer bytes.Buffer
		writer := csv.NewWriter(&buffer)
		if err := writer.Write(exportHeader); err != nil {
			t.Fatalf("write header: %v", err)
		}
		for _, row := range rows {
			if err := csvWriteRecord(writer, &buffer, csvExportRecord(exportHeader, nil, datastore.Row(row.values))); err != nil {
				t.Fatalf("write row: %v", err)
			}
		}
		writer.Flush()
		again, _, refused, err := decodeCSVImport(buffer.Bytes(), columns, fuzzCSVMaxValueBytes, fuzzCSVMaxRecords)
		if err != nil || len(refused) != 0 {
			t.Fatalf("export of %q does not import: err %v, failed %+v\nexport:\n%s", body, err, refused, buffer.Bytes())
		}
		if len(again) != len(rows) {
			t.Fatalf("export of %d rows imports as %d\nimport:\n%q\nexport:\n%q", len(rows), len(again), body, buffer.Bytes())
		}
		for index, row := range rows {
			for name, value := range row.values {
				if !fuzzSameCSVValue(value, again[index].values[name]) {
					t.Fatalf("row %d column %q = %#v, re-imported as %#v\nimport:\n%q\nexport:\n%q",
						index, name, value, again[index].values[name], body, buffer.Bytes())
				}
			}
			if len(again[index].values) != len(row.values) {
				t.Fatalf("row %d = %#v, re-imported as %#v", index, row.values, again[index].values)
			}
		}
	})
}

// fuzzReadCSV reads the body as decodeCSVImport does and returns its header
// and how many records follow it.
func fuzzReadCSV(t *testing.T, body []byte) ([]string, int) {
	t.Helper()
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))))
	reader.FieldsPerRecord = -1
	if line, _, _ := strings.Cut(strings.TrimLeft(strings.TrimPrefix(string(body), "\ufeff"), "\r\n"), "\n"); !strings.Contains(line, ",") {
		if strings.Contains(line, ";") {
			reader.Comma = ';'
		} else if strings.Contains(line, "\t") {
			reader.Comma = '\t'
		}
	}
	header, err := reader.Read()
	if err != nil {
		t.Fatalf("the import accepted a header encoding/csv cannot read: %v", err)
	}
	records := 0
	for {
		if _, err := reader.Read(); err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("the import accepted a file encoding/csv cannot read: %v", err)
			}
			return header, records
		}
		records++
	}
}

func fuzzCheckCSVValue(t *testing.T, column datastore.ColumnDef, value any) {
	t.Helper()
	if value == nil && column.Type != datastore.ColumnString {
		return // an empty cell
	}
	switch column.Type {
	case datastore.ColumnString:
		text, ok := value.(string)
		if !ok || len(text) > fuzzCSVMaxValueBytes {
			t.Fatalf("string column %q holds %#v", column.Name, value)
		}
	case datastore.ColumnNumber:
		if _, ok := value.(float64); !ok {
			t.Fatalf("number column %q holds %#v", column.Name, value)
		}
	case datastore.ColumnBoolean:
		if _, ok := value.(bool); !ok {
			t.Fatalf("boolean column %q holds %#v", column.Name, value)
		}
	case datastore.ColumnDate:
		if _, ok := value.(time.Time); !ok {
			t.Fatalf("date column %q holds %#v", column.Name, value)
		}
	case datastore.ColumnInteger:
		if _, ok := value.(int64); !ok {
			t.Fatalf("integer column %q holds %#v", column.Name, value)
		}
	}
}

func fuzzSameCSVValue(before, after any) bool {
	switch typed := before.(type) {
	case float64:
		other, ok := after.(float64)
		return ok && (other == typed || math.IsNaN(other) && math.IsNaN(typed))
	case time.Time:
		other, ok := after.(time.Time)
		return ok && other.Equal(typed.Truncate(time.Millisecond))
	default:
		return before == after
	}
}

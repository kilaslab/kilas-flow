package nodes_test

import (
	"archive/zip"
	"bytes"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// sheetXLSX is a workbook whose first sheet's sheetData holds the given rows
// and whose shared string table holds the given strings.
func sheetXLSX(t *testing.T, shared []string, sheetData string) []byte {
	t.Helper()
	var shareds strings.Builder
	for _, text := range shared {
		shareds.WriteString("<si><t>" + text + "</t></si>")
	}
	parts := []struct{ name, body string }{
		{"[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`},
		{"xl/sharedStrings.xml", `<?xml version="1.0"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` + shareds.String() + `</sst>`},
		{"xl/worksheets/sheet1.xml", `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + sheetData + `</sheetData></worksheet>`},
	}
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for _, part := range parts {
		writer, err := archive.Create(part.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(part.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// allocatedBy is how many bytes run allocates on the heap. The tests that
// use it do not run in parallel, so other tests' allocations stay out.
func allocatedBy(run func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A few kilobytes of XLSX (a header at A1 and XFD1, the last column, so
// 16384 header columns once the gap between them is filled in, over ten
// thousand empty rows) would make 160 million fields if read; it is refused
// before any record is built.
func TestExtractFromFileRefusesAnXLSXHeaderSpreadOverManyEmptyRows(t *testing.T) {
	var rows strings.Builder
	rows.WriteString(`<row r="1"><c r="A1" t="s"><v>1</v></c><c r="XFD1" t="s"><v>0</v></c></row>`)
	for range 10_000 {
		rows.WriteString(`<row/>`)
	}
	file := spreadsheetFile{name: "wide.xlsx", mediaType: xlsxMediaType, contents: sheetXLSX(t, []string{"far", "near"}, rows.String())}
	var err error
	allocated := allocatedBy(func() {
		_, err = runExtract(t, map[string]any{"operation": "xlsx"}, file)
	})
	if err == nil || !strings.Contains(err.Error(), "more than 5000000 cells") {
		t.Fatalf("error = %v, want the workbook refused for the cells it spreads over", err)
	}
	if allocated > 64<<20 {
		t.Errorf("refusing the workbook allocated %d MiB, want well under the gigabytes its records would take", allocated>>20)
	}
}

// The same for ODS: a header whose one value sits far to the right, over many
// rows of one cell each.
func TestExtractFromFileRefusesAnODSHeaderSpreadOverManyShortRows(t *testing.T) {
	var table strings.Builder
	table.WriteString(`<table:table table:name="Wide"><table:table-row><table:table-cell table:number-columns-repeated="16383"/>` +
		`<table:table-cell office:value-type="string"><text:p>far</text:p></table:table-cell></table:table-row>`)
	for range 10_000 {
		table.WriteString(`<table:table-row><table:table-cell office:value-type="float" office:value="1"/></table:table-row>`)
	}
	table.WriteString(`</table:table>`)
	file := spreadsheetFile{name: "wide.ods", contents: odsBytes(t, odsMediaType, table.String())}
	var err error
	allocated := allocatedBy(func() {
		_, err = runExtract(t, map[string]any{"operation": "ods"}, file)
	})
	if err == nil || !strings.Contains(err.Error(), "more than 5000000 cells") {
		t.Fatalf("error = %v, want the table refused for the cells it expands to", err)
	}
	if allocated > 64<<20 {
		t.Errorf("refusing the table allocated %d MiB, want well under the gigabytes its records would take", allocated>>20)
	}
}

// A cell is placed by its reference even when it comes after a cell further
// right in its row (out of order) or repeats one (the later one wins); a cell
// with no reference, or with one past XFD, follows the cell before it.
func TestExtractFromFilePlacesXLSXCellsByTheirReference(t *testing.T) {
	t.Parallel()
	sheet := `<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c><c r="D1" t="s"><v>3</v></c></row>` +
		// C2 before A2, and B2 written twice.
		`<row r="2"><c r="C2"><v>3</v></c><c r="A2"><v>1</v></c><c r="B2"><v>0</v></c><c r="B2"><v>2</v></c></row>` +
		// No references: one after another from A.
		`<row><c><v>10</v></c><c><v>20</v></c><c t="s"><v>4</v></c></row>` +
		// A reference past XFD (ZZZ3 is column 18278) follows the one before.
		`<row r="4"><c r="B4"><v>7</v></c><c r="ZZZ4"><v>8</v></c></row>`
	file := spreadsheetFile{name: "order.xlsx", mediaType: xlsxMediaType, contents: sheetXLSX(t, []string{"a", "b", "c", "d", "x"}, sheet)}
	got := extractedRows(t, map[string]any{"operation": "xlsx"}, file)
	want := []map[string]any{
		{"a": "1", "b": "2", "c": "3", "d": ""},
		{"a": "10", "b": "20", "c": "x", "d": ""},
		{"a": "", "b": "7", "c": "8", "d": ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %#v\nwant %#v", got, want)
	}
}

// Golden default output for a workbook whose header leaves a column out (A1
// and C1 with nothing at B1) and whose rows leave cells out: the left-out
// header columns are named as SheetJS names them, skipping __EMPTY here
// because a real header already has it, and a header cell the file holds
// with no text keeps naming its column "" as it did before cells were placed
// by reference.
func TestExtractFromFileNamesLeftOutXLSXHeaderColumns(t *testing.T) {
	t.Parallel()
	sheet := `<row r="1"><c r="A1" t="s"><v>0</v></c><c r="C1" t="s"><v>1</v></c><c r="D1" t="s"><v>2</v></c><c r="F1" t="s"><v>3</v></c></row>` +
		`<row r="2"><c r="A2"><v>1</v></c><c r="B2" t="s"><v>4</v></c><c r="C2" t="s"><v>5</v></c><c r="E2"><v>9</v></c></row>` +
		`<row r="3"><c r="C3" t="s"><v>6</v></c></row>`
	// D1 holds an empty string: a header the file has, with no text.
	file := spreadsheetFile{name: "gaps.xlsx", mediaType: xlsxMediaType, contents: sheetXLSX(t, []string{"id", "name", "", "__EMPTY", "orphan", "Ada", "Grace"}, sheet)}
	got := extractedRows(t, map[string]any{"operation": "xlsx"}, file)
	want := []map[string]any{
		{"id": "1", "__EMPTY_1": "orphan", "name": "Ada", "": "", "__EMPTY_2": "9", "__EMPTY": ""},
		{"id": "", "__EMPTY_1": "", "name": "Grace", "": "", "__EMPTY_2": "", "__EMPTY": ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %#v\nwant %#v", got, want)
	}

	// Without a header that already has the name, the first left-out
	// column is __EMPTY and the next __EMPTY_1.
	plain := `<row r="1"><c r="A1" t="s"><v>0</v></c><c r="C1" t="s"><v>1</v></c><c r="E1" t="s"><v>2</v></c></row>` +
		`<row r="2"><c r="B2"><v>1</v></c><c r="D2"><v>2</v></c></row>`
	file = spreadsheetFile{name: "plain.xlsx", mediaType: xlsxMediaType, contents: sheetXLSX(t, []string{"id", "name", "note"}, plain)}
	got = extractedRows(t, map[string]any{"operation": "xlsx"}, file)
	want = []map[string]any{{"id": "", "__EMPTY": "1", "name": "", "__EMPTY_1": "2", "note": ""}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %#v\nwant %#v", got, want)
	}
}

// An ODS header with an empty cell before a later one keeps naming that
// column "", as the ODS reader always has.
func TestExtractFromFileKeepsAnODSEmptyHeaderCellNamedEmpty(t *testing.T) {
	t.Parallel()
	table := `<table:table table:name="T"><table:table-row>
	  <table:table-cell office:value-type="string"><text:p>id</text:p></table:table-cell><table:table-cell/>
	  <table:table-cell office:value-type="string"><text:p>name</text:p></table:table-cell></table:table-row>
	  <table:table-row><table:table-cell office:value-type="float" office:value="1"/><table:table-cell office:value-type="string"><text:p>b</text:p></table:table-cell>
	  <table:table-cell office:value-type="string"><text:p>Ada</text:p></table:table-cell></table:table-row></table:table>`
	got := extractedRows(t, map[string]any{"operation": "ods"}, spreadsheetFile{name: "t.ods", contents: odsBytes(t, odsMediaType, table)})
	want := []map[string]any{{"id": "1", "": "b", "name": "Ada"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %#v\nwant %#v", got, want)
	}
}

// A styled empty header cell, written with no value as Excel writes one,
// names its column as a left-out one does; and a table that starts right of
// column A reads from its first used column, so the columns before it make
// no field, as SheetJS reads both.
func TestExtractFromFileReadsXLSXStubCellsAndLeadingColumnsAsSheetJSDoes(t *testing.T) {
	t.Parallel()
	sheet := `<row r="1"><c r="A1" s="2"/><c r="B1" t="s"><v>0</v></c><c r="C1" s="2"/><c r="D1" t="s"><v>1</v></c></row>` +
		`<row r="2"><c r="A2" s="2"/><c r="B2"><v>1</v></c><c r="C2"><v>5</v></c><c r="D2" t="s"><v>2</v></c></row>` +
		`<row r="3"><c r="B3"><v>2</v></c><c r="C3" s="2"/></row>`
	file := spreadsheetFile{name: "styled.xlsx", mediaType: xlsxMediaType, contents: sheetXLSX(t, []string{"id", "name", "Ada"}, sheet)}
	got := extractedRows(t, map[string]any{"operation": "xlsx"}, file)
	want := []map[string]any{
		{"id": "1", "__EMPTY": "5", "name": "Ada"},
		{"id": "2", "__EMPTY": "", "name": ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %#v\nwant %#v", got, want)
	}
}

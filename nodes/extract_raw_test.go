package nodes_test

import (
	"archive/zip"
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// formattedXLSX is a workbook as Excel writes one: a style sheet whose cell
// formats show a thousands-separated amount, a percentage and a date, and a
// sheet whose second row leaves an empty cell (C2) out of the file.
func formattedXLSX(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	parts := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"xl/styles.xml": `<?xml version="1.0"?><styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<numFmts count="1"><numFmt numFmtId="164" formatCode="yyyy/mm/dd"/></numFmts>` +
			`<cellXfs count="4"><xf numFmtId="0"/><xf numFmtId="4" applyNumberFormat="1"/><xf numFmtId="9" applyNumberFormat="1"/><xf numFmtId="164" applyNumberFormat="1"/></cellXfs></styleSheet>`,
		"xl/sharedStrings.xml": `<?xml version="1.0"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<si><t>Amount</t></si><si><t>Rate</t></si><si><t>Gap</t></si><si><t>Start</t></si><si><t>Enabled</t></si><si><t>Name</t></si><si><t>Broken</t></si><si><t>Ada</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
			`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c><c r="D1" t="s"><v>3</v></c>` +
			`<c r="E1" t="s"><v>4</v></c><c r="F1" t="s"><v>5</v></c><c r="G1" t="s"><v>6</v></c><c r="H1"><v>2024</v></c></row>` +
			`<row r="2"><c r="A2" s="1"><v>1234.5</v></c><c r="B2" s="2"><v>0.25</v></c><c r="D2" s="3"><v>46205</v></c>` +
			`<c r="E2" t="b"><v>1</v></c><c r="F2" t="s"><v>7</v></c><c r="G2" t="e"><v>#DIV/0!</v></c><c r="H2"><v>123456789012345</v></c></row>` +
			`<row r="3"><c r="A3" s="1"><v>42</v></c><c r="B3" s="2"><v>1.5E-2</v></c><c r="D3" t="d"><v>2026-07-03T18:00:00Z</v></c>` +
			`<c r="E3" t="b"><v>0</v></c><c r="F3" t="inlineStr"><is><t>Grace</t></is></c><c r="G3" t="e"><v>#NULL!</v></c><c r="H3" t="str"><v>007</v></c></row>` +
			`</sheetData></worksheet>`,
	}
	for _, name := range []string{"[Content_Types].xml", "xl/styles.xml", "xl/sharedStrings.xml", "xl/worksheets/sheet1.xml"} {
		writer, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(parts[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func extractedRows(t *testing.T, parameters map[string]any, file spreadsheetFile) []map[string]any {
	t.Helper()
	output, err := runExtract(t, parameters, file)
	if err != nil {
		t.Fatalf("Execute(%v) error = %v", parameters, err)
	}
	rows := make([]map[string]any, 0, len(output[0]))
	for _, item := range output[0] {
		rows = append(rows, item.JSON)
	}
	return rows
}

func TestExtractFromFileRawDataReadsXLSXCellsTyped(t *testing.T) {
	t.Parallel()
	file := spreadsheetFile{name: "book.xlsx", mediaType: xlsxMediaType, contents: formattedXLSX(t)}

	// By default every cell is the text of the value it stores, a date in ISO
	// form, and the empty C2 the file left out stays in its column rather than shifting
	// the cells after it left.
	text := extractedRows(t, map[string]any{"operation": "xlsx"}, file)
	wantText := []map[string]any{
		{"Amount": "1234.5", "Rate": "0.25", "Gap": "", "Start": "2026-07-02", "Enabled": "1", "Name": "Ada", "Broken": "#DIV/0!", "2024": "123456789012345"},
		{"Amount": "42", "Rate": "1.5E-2", "Gap": "", "Start": "2026-07-03T18:00:00Z", "Enabled": "0", "Name": "Grace", "Broken": "#NULL!", "2024": "007"},
	}
	if !reflect.DeepEqual(text, wantText) {
		t.Errorf("default rows = %#v\nwant %#v", text, wantText)
	}

	// RAW Data gives the stored values typed, as n8n's SheetJS reader does:
	// the amount and the percentage as numbers rather than "1,234.50" and
	// "25%", the date as its serial number, the boolean as a boolean, an
	// error cell as nothing (#NULL! as null), and a formula's text as text.
	raw := extractedRows(t, map[string]any{"operation": "xlsx", "rawData": true}, file)
	wantRaw := []map[string]any{
		{"Amount": 1234.5, "Rate": 0.25, "Gap": "", "Start": float64(46205), "Enabled": true, "Name": "Ada", "Broken": "", "2024": float64(123456789012345)},
		{"Amount": float64(42), "Rate": 0.015, "Gap": "", "Start": 46206.75, "Enabled": false, "Name": "Grace", "Broken": nil, "2024": "007"},
	}
	if !reflect.DeepEqual(raw, wantRaw) {
		t.Errorf("raw rows = %#v\nwant %#v", raw, wantRaw)
	}

	// Detect per file reads an XLSX file the same way.
	auto := extractedRows(t, map[string]any{"operation": "auto", "rawData": true}, file)
	if !reflect.DeepEqual(auto, wantRaw) {
		t.Errorf("auto raw rows = %#v\nwant %#v", auto, wantRaw)
	}
}

func TestExtractFromFileRawDataLeavesCSVTextAsItIs(t *testing.T) {
	t.Parallel()
	file := spreadsheetFile{name: "people.csv", mediaType: "text/csv", contents: []byte("amount,when\n1234.5,2026-07-02\n")}
	want := []map[string]any{{"amount": "1234.5", "when": "2026-07-02"}}
	for _, parameters := range []map[string]any{{"operation": "csv", "rawData": true}, {"operation": "auto", "rawData": true}} {
		if rows := extractedRows(t, parameters, file); !reflect.DeepEqual(rows, want) {
			t.Errorf("%v: rows = %#v, want %#v", parameters, rows, want)
		}
	}
}

func TestExtractFromFileRawDataReadsODSCellsTyped(t *testing.T) {
	t.Parallel()
	table := `<table:table table:name="Sheet1"><table:table-row>` +
		`<table:table-cell office:value-type="string"><text:p>Amount</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="string"><text:p>Rate</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="string"><text:p>Start</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="string"><text:p>At</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="string"><text:p>Enabled</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="string"><text:p>Name</text:p></table:table-cell>` +
		`</table:table-row><table:table-row>` +
		`<table:table-cell office:value-type="currency" office:currency="EUR" office:value="1234.5"><text:p>1.234,50 €</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="percentage" office:value="0.25"><text:p>25%</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="date" office:date-value="2026-07-02T15:30:00"><text:p>07/02/26 15:30</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="time" office:time-value="PT12H00M00S"><text:p>12:00</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="boolean" office:boolean-value="false"><text:p>FALSE</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="string"><text:p>Ada</text:p></table:table-cell>` +
		`</table:table-row></table:table>`
	file := spreadsheetFile{name: "book.ods", mediaType: odsMediaType, contents: odsBytes(t, odsMediaType, table)}

	text := extractedRows(t, map[string]any{"operation": "ods"}, file)
	wantText := []map[string]any{{"Amount": "1234.5", "Rate": "0.25", "Start": "2026-07-02T15:30:00", "At": "PT12H00M00S", "Enabled": "false", "Name": "Ada"}}
	if !reflect.DeepEqual(text, wantText) {
		t.Errorf("default rows = %#v\nwant %#v", text, wantText)
	}
	raw := extractedRows(t, map[string]any{"operation": "ods", "rawData": true}, file)
	// 2 July 2026 is serial 46205, and 15:30 is 0.6458333 of a day.
	wantRaw := []map[string]any{{"Amount": 1234.5, "Rate": 0.25, "Start": 46205 + 15.5/24, "At": 0.5, "Enabled": false, "Name": "Ada"}}
	if !reflect.DeepEqual(raw, wantRaw) {
		t.Errorf("raw rows = %#v\nwant %#v", raw, wantRaw)
	}
}

func TestExtractFromFileRawDataIsForSpreadsheetsOnly(t *testing.T) {
	t.Parallel()
	_, err := runExtract(t, map[string]any{"operation": "text", "rawData": true},
		spreadsheetFile{name: "note.txt", mediaType: "text/plain", contents: []byte("hello")})
	if err == nil || !strings.Contains(err.Error(), "rawData needs the csv, xlsx, ods or auto operation") {
		t.Fatalf("Execute() error = %v, want the rawData refusal", err)
	}
}

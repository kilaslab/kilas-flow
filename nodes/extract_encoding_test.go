package nodes_test

import (
	"archive/zip"
	"bytes"
	"reflect"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

// A byte order mark is no part of a file's text. Excel writes one into "CSV
// UTF-8", which used to become part of the first column's name, so that
// $json.id was empty in every row.
func TestExtractFromFileReadsTextFilesAsProgramsWriteThem(t *testing.T) {
	t.Parallel()
	const table = "id,place\n1,Café Zoë\n"
	windows, err := charmap.Windows1252.NewEncoder().Bytes([]byte(table))
	if err != nil {
		t.Fatal(err)
	}
	utf16, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(table))
	if err != nil {
		t.Fatal(err)
	}
	rows := []map[string]any{{"id": "1", "place": "Café Zoë"}}
	for name, contents := range map[string][]byte{
		"UTF-8":                       []byte(table),
		"UTF-8 with a mark":           []byte("\xef\xbb\xbf" + table),
		"a mark before a quoted name": []byte("\xef\xbb\xbf\"id\",\"place\"\n1,Café Zoë\n"),
		"UTF-16":                      utf16,
		"Windows-1252":                windows,
	} {
		file := spreadsheetFile{name: "places.csv", mediaType: "text/csv", contents: contents}
		if got := extractedRows(t, map[string]any{"operation": "csv"}, file); !reflect.DeepEqual(got, rows) {
			t.Errorf("%s: rows = %#v, want %#v", name, got, rows)
		}
	}

	// A UTF-8 file that was cut inside a letter keeps the others.
	cut := spreadsheetFile{name: "places.csv", mediaType: "text/csv", contents: []byte(table + "2,Zo\xc3")}
	if got := extractedRows(t, map[string]any{"operation": "csv"}, cut); len(got) != 2 || got[0]["place"] != "Café Zoë" {
		t.Errorf("a file cut inside a letter: rows = %#v, want the first one whole", got)
	}

	json := spreadsheetFile{name: "a.json", mediaType: "application/json", contents: []byte("\xef\xbb\xbf{\"a\":1}")}
	if got := extractedRows(t, map[string]any{"operation": "json", "destinationKey": "data"}, json); !reflect.DeepEqual(got[0]["data"], map[string]any{"a": float64(1)}) {
		t.Errorf("json = %#v, want its object", got)
	}
	text := spreadsheetFile{name: "a.txt", mediaType: "text/plain", contents: []byte("\xef\xbb\xbfhello")}
	if got := extractedRows(t, map[string]any{"operation": "text", "destinationKey": "data"}, text); got[0]["data"] != "hello" {
		t.Errorf("text = %#v, want it without the mark", got)
	}
}

// A cell reads as Excel shows it: without the reading Japanese text carries,
// with every run of formatted text, with its spaces, and empty for a formula
// that was never calculated.
func TestExtractFromFileReadsWorkbookTextWhole(t *testing.T) {
	t.Parallel()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for _, part := range [][2]string{
		{"xl/sharedStrings.xml", `<sst><si><t>name</t></si><si><t>漢字</t><rPh sb="0" eb="2"><t>カンジ</t></rPh></si></sst>`},
		{"xl/worksheets/sheet1.xml", `<worksheet><sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="inlineStr"><is><t>note</t></is></c><c r="C1" t="str"><v>sum</v></c><c r="D1" t="str"><v>n</v></c></row>
<row r="2"><c r="A2" t="s"><v>1</v></c><c r="B2" t="inlineStr"><is>
<r><t xml:space="preserve"> two </t></r><r><t>runs</t></r></is></c><c r="C2"><f>SUM(D2)</f></c><c r="D2"><v> 3 </v></c></row></sheetData></worksheet>`},
	} {
		writer, err := archive.Create(part[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(part[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	file := spreadsheetFile{name: "book.xlsx", mediaType: xlsxMediaType, contents: buffer.Bytes()}
	got := extractedRows(t, map[string]any{"operation": "xlsx"}, file)
	want := []map[string]any{{"name": "漢字", "note": " two runs", "sum": "", "n": "3"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %#v, want %#v", got, want)
	}
}

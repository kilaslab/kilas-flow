package nodes_test

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const xlsxMediaType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// spreadsheetFile is one file put in the store for a run of the node.
type spreadsheetFile struct {
	name, mediaType string
	contents        []byte
	json            map[string]any
}

func runExtract(t *testing.T, parameters map[string]any, files ...spreadsheetFile) (workflow.NodeOutput, error) {
	t.Helper()
	store := binaryStore(t)
	items := make([]workflow.Item, 0, len(files))
	for _, file := range files {
		ref, err := store.Put(file.name, file.mediaType, bytes.NewReader(file.contents))
		if err != nil {
			t.Fatalf("Put(%q) error = %v", file.name, err)
		}
		items = append(items, workflow.Item{JSON: file.json, Binary: map[string]workflow.BinaryRef{"data": ref}})
	}
	return engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest).Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
	}, workflow.NodeInput{"main": items}, engine.Request{Binaries: store})
}

func xlsxBytes(t *testing.T) []byte {
	t.Helper()
	var workbook bytes.Buffer
	if err := writeXLSXFixture(&workbook); err != nil {
		t.Fatalf("build xlsx fixture = %v", err)
	}
	return workbook.Bytes()
}

func TestExtractFromFileAutoChoosesTheReaderFromMediaTypeAndName(t *testing.T) {
	t.Parallel()

	workbook := xlsxBytes(t)
	comma := []byte("name,role\nAda,engineer\n")
	tabbed := []byte("name\trole\nAda\tengineer\n")
	for label, file := range map[string]spreadsheetFile{
		"CSV by media type, no extension":           {name: "upload", mediaType: "text/csv", contents: comma},
		"CSV by media type with parameters":         {name: "upload", mediaType: "text/csv; charset=utf-8", contents: comma},
		"CSV by extension, generic media type":      {name: "people.csv", mediaType: "application/octet-stream", contents: comma},
		"CSV by extension, no media type":           {name: "people.csv", contents: comma},
		"text file read as CSV":                     {name: "people.txt", mediaType: "text/plain", contents: comma},
		"plain text with no name read as CSV":       {mediaType: "text/plain", contents: comma},
		"CSV that Windows labels as Excel":          {name: "export.CSV", mediaType: "application/vnd.ms-excel", contents: comma},
		"TSV by extension reads tabs":               {name: "people.tsv", mediaType: "text/plain", contents: tabbed},
		"TSV by media type reads tabs":              {name: "upload", mediaType: "text/tab-separated-values", contents: tabbed},
		"TSV name wins the separator over text/csv": {name: "people.tsv", mediaType: "text/csv", contents: tabbed},
		"XLSX by media type, no extension":          {name: "download", mediaType: xlsxMediaType, contents: workbook},
		"XLSX by extension, generic media type":     {name: "BOOK.XLSX", mediaType: "application/octet-stream", contents: workbook},
		"XLSX by extension, zip media type":         {name: "book.xlsx", mediaType: "application/zip", contents: workbook},
		"XLSX named, mislabelled as text":           {name: "book.xlsx", mediaType: "text/plain", contents: workbook},
		"XLSX that a server labels as Excel":        {name: "book.xlsx", mediaType: "application/vnd.ms-excel", contents: workbook},
	} {
		output, err := runExtract(t, map[string]any{"operation": "auto"}, file)
		if err != nil {
			t.Errorf("%s: Execute() error = %v", label, err)
			continue
		}
		if len(output[0]) != 1 || output[0][0].JSON["name"] != "Ada" || output[0][0].JSON["role"] != "engineer" {
			t.Errorf("%s: output = %#v, want one row {name: Ada, role: engineer}", label, output[0])
		}
	}
}

func TestExtractFromFileAutoDecidesPerItem(t *testing.T) {
	t.Parallel()

	output, err := runExtract(t, map[string]any{"operation": "auto"},
		spreadsheetFile{name: "a.csv", mediaType: "text/csv", contents: []byte("name,role\nLin,pilot\nMo,chef\n")},
		spreadsheetFile{name: "b.xlsx", mediaType: xlsxMediaType, contents: xlsxBytes(t)},
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	got := make([]string, 0, len(output[0]))
	for _, item := range output[0] {
		got = append(got, item.JSON["name"].(string))
	}
	if strings.Join(got, ",") != "Lin,Mo,Ada" {
		t.Fatalf("rows = %v, want the CSV's two rows then the workbook's one", got)
	}
}

func TestExtractFromFileAutoFailsTheItemItCannotPlace(t *testing.T) {
	t.Parallel()

	good := spreadsheetFile{name: "ok.csv", mediaType: "text/csv", contents: []byte("a\n1\n")}
	for label, test := range map[string]struct {
		file   spreadsheetFile
		needle string
	}{
		"generic media type, no extension": {spreadsheetFile{name: "blob.bin", mediaType: "application/octet-stream"}, `cannot tell whether the file "blob.bin" (media type "application/octet-stream") is CSV or XLSX`},
		"nothing at all":                   {spreadsheetFile{}, "with no name and no media type"},
		"Excel media type, no extension":   {spreadsheetFile{name: "download", mediaType: "application/vnd.ms-excel"}, "may be CSV or an Excel 97-2003 workbook"},
		"old binary .xls":                  {spreadsheetFile{name: "report.xls", mediaType: "application/vnd.ms-excel"}, "is an Excel 97-2003 workbook (.xls), which Extract From File does not read"},
		".xls with a generic media type":   {spreadsheetFile{name: "report.xls", mediaType: "application/octet-stream"}, "Excel 97-2003 workbook (.xls)"},
		"ODS":                              {spreadsheetFile{name: "sheet.ods", mediaType: "application/vnd.oasis.opendocument.spreadsheet"}, "is an ODS spreadsheet"},
		"JSON":                             {spreadsheetFile{name: "doc.json", mediaType: "application/json"}, `is JSON, which detect per file does not read: it reads CSV and XLSX; choose the operation "Extract from JSON file"`},
		"PDF":                              {spreadsheetFile{name: "invoice.pdf", mediaType: "application/pdf"}, `is a PDF, which detect per file does not read: it reads CSV and XLSX; choose the operation "Extract from PDF"`},
		"HTML":                             {spreadsheetFile{name: "page.html", mediaType: "text/html"}, `choose the operation "Extract from text file"`},
		"CSV name, workbook media type":    {spreadsheetFile{name: "rows.csv", mediaType: xlsxMediaType}, "is ambiguous: its media type says XLSX and its name says CSV"},
		"workbook name, CSV media type":    {spreadsheetFile{name: "rows.xlsx", mediaType: "text/csv"}, "its media type says CSV and its name says XLSX"},
		"PDF media type, CSV name":         {spreadsheetFile{name: "rows.csv", mediaType: "application/pdf"}, "its media type says a PDF and its name says CSV"},
	} {
		_, err := runExtract(t, map[string]any{"operation": "auto"}, good, test.file)
		if err == nil || !strings.Contains(err.Error(), "item 2: ") || !strings.Contains(err.Error(), test.needle) {
			t.Errorf("%s: error = %v, want item 2 refused with %q", label, err, test.needle)
		}
	}
}

func TestExtractFromFileDelimiter(t *testing.T) {
	t.Parallel()

	semicolons := []byte("name;role\nAda;engineer, retired\n")
	for label, test := range map[string]struct {
		parameters map[string]any
		file       spreadsheetFile
	}{
		"semicolon on the CSV operation":  {map[string]any{"operation": "csv", "delimiter": ";"}, spreadsheetFile{name: "x.csv", contents: semicolons}},
		"semicolon on the auto operation": {map[string]any{"operation": "auto", "delimiter": ";"}, spreadsheetFile{name: "x.csv", contents: semicolons}},
		"set delimiter beats a .tsv name": {map[string]any{"operation": "auto", "delimiter": ";"}, spreadsheetFile{name: "x.tsv", contents: semicolons}},
		"escaped tab":                     {map[string]any{"operation": "csv", "delimiter": `\t`}, spreadsheetFile{name: "x.csv", contents: []byte("name\trole\nAda\tengineer, retired\n")}},
		"a tab character":                 {map[string]any{"operation": "csv", "delimiter": "\t"}, spreadsheetFile{name: "x.csv", contents: []byte("name\trole\nAda\tengineer, retired\n")}},
		"empty reads commas":              {map[string]any{"operation": "csv", "delimiter": ""}, spreadsheetFile{name: "x.csv", contents: []byte("name,role\nAda,\"engineer, retired\"\n")}},
	} {
		output, err := runExtract(t, test.parameters, test.file)
		if err != nil {
			t.Errorf("%s: Execute() error = %v", label, err)
			continue
		}
		if len(output[0]) != 1 || output[0][0].JSON["name"] != "Ada" || output[0][0].JSON["role"] != "engineer, retired" {
			t.Errorf("%s: output = %#v", label, output[0])
		}
	}

	// An expression picks each item's delimiter from the item.
	perItem := map[string]any{"operation": "csv", "delimiter": map[string]any{"mode": "expression", "value": "{{ $json.sep }}"}}
	output, err := runExtract(t, perItem,
		spreadsheetFile{name: "a.csv", contents: []byte("k;v\n1;2\n"), json: map[string]any{"sep": ";"}},
		spreadsheetFile{name: "b.csv", contents: []byte("k|v\n3|4\n"), json: map[string]any{"sep": "|"}},
	)
	if err != nil {
		t.Fatalf("per-item delimiter: Execute() error = %v", err)
	}
	if len(output[0]) != 2 || output[0][0].JSON["v"] != "2" || output[0][1].JSON["v"] != "4" {
		t.Fatalf("per-item delimiter: output = %#v", output[0])
	}
	bad := map[string]any{"operation": "csv", "delimiter": map[string]any{"mode": "expression", "value": "{{ $json.sep }}"}}
	if _, err := runExtract(t, bad, spreadsheetFile{name: "a.csv", contents: []byte("k\n1\n"), json: map[string]any{"sep": ";;"}}); err == nil ||
		!strings.Contains(err.Error(), "item 1: the delimiter must be one character") {
		t.Fatalf("an expression resolving to two characters = %v, want the item refused", err)
	}

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.ExtractFromFileNodeType, workflow.V(1))
	for label, test := range map[string]struct {
		parameters map[string]any
		needle     string
	}{
		"auto with no delimiter":      {map[string]any{"operation": "auto"}, ""},
		"csv with a semicolon":        {map[string]any{"operation": "csv", "delimiter": ";"}, ""},
		"csv with an escaped tab":     {map[string]any{"operation": "csv", "delimiter": `\t`}, ""},
		"auto with a pipe":            {map[string]any{"operation": "auto", "delimiter": "|"}, ""},
		"empty on another operation":  {map[string]any{"operation": "pdf", "delimiter": ""}, ""},
		"an expression":               {map[string]any{"operation": "csv", "delimiter": map[string]any{"mode": "expression", "value": "{{ $json.sep }}"}}, ""},
		"two characters":              {map[string]any{"operation": "csv", "delimiter": ";;"}, "the delimiter must be one character"},
		"a quote":                     {map[string]any{"operation": "csv", "delimiter": `"`}, "not a quote or a line break"},
		"a line break":                {map[string]any{"operation": "auto", "delimiter": "\n"}, "not a quote or a line break"},
		"not text":                    {map[string]any{"operation": "csv", "delimiter": 9.0}, "delimiter must be text"},
		"on the xlsx operation":       {map[string]any{"operation": "xlsx", "delimiter": ";"}, "delimiter needs the csv or auto operation"},
		"on the default pdf":          {map[string]any{"delimiter": ";"}, "delimiter needs the csv or auto operation"},
		"an operation it does not do": {map[string]any{"operation": "xls"}, "operation must be pdf, docx, text, json, csv, xlsx, ods, auto or binaryToProperty"},
	} {
		err := definition.Validate(workflow.Node{Parameters: test.parameters})
		if (test.needle == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.needle)) {
			t.Errorf("%s: Validate() = %v, want %q", label, err, test.needle)
		}
	}
}

// A name taken from a URL keeps its query or fragment; the extension is read
// past them, and a name that only holds a "?" still reads by its own.
func TestExtractFromFileAutoReadsTheExtensionPastAQueryOrFragment(t *testing.T) {
	t.Parallel()

	comma := []byte("name,role\nAda,engineer\n")
	for label, file := range map[string]spreadsheetFile{
		"a query":                   {name: "https://files.example.test/people.csv?v=2", contents: comma},
		"a fragment":                {name: "people.csv#top", contents: comma},
		"a query and a fragment":    {name: "people.csv?v=2#top", contents: comma},
		"a workbook with a query":   {name: "book.xlsx?download=1", contents: xlsxBytes(t)},
		"a query naming another":    {name: "people.csv?as=report.xlsx", contents: comma},
		"a question mark in a name": {name: "who?.csv", contents: comma},
	} {
		output, err := runExtract(t, map[string]any{"operation": "auto"}, file)
		if err != nil {
			t.Errorf("%s: Execute() error = %v", label, err)
			continue
		}
		if len(output[0]) == 0 || output[0][0].JSON["name"] == nil {
			t.Errorf("%s: output = %#v, want the file's rows", label, output[0])
		}
	}
}

// Only a CSV read resolves the delimiter: an expression that resolves to
// something no CSV reader takes cannot fail an operation that has no columns.
func TestExtractFromFileResolvesTheDelimiterOnlyForCSV(t *testing.T) {
	t.Parallel()

	parameters := map[string]any{"operation": "text", "delimiter": map[string]any{"mode": "expression", "value": "{{ $json.sep }}"}}
	output, err := runExtract(t, parameters, spreadsheetFile{name: "note.txt", mediaType: "text/plain", contents: []byte("hello"), json: map[string]any{"sep": ";;"}})
	if err != nil {
		t.Fatalf("Execute() error = %v, want the text read without a delimiter", err)
	}
	if len(output[0]) != 1 || output[0][0].JSON["text"] != "hello" {
		t.Fatalf("output = %#v", output[0])
	}
}

// A small file named .xlsx whose sheet unpacks past the cap is refused
// before it is inflated into memory.
func TestExtractFromFileRefusesAWorkbookPartThatUnpacksPastTheCap(t *testing.T) {
	t.Parallel()

	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	part, err := writer.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	chunk := make([]byte, 1<<20)
	for written := 0; written <= nodes.XLSXMaxPartBytesForTest; written += len(chunk) {
		if _, err := part.Write(chunk); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if archive.Len() > 1<<20 {
		t.Fatalf("the crafted workbook is %d bytes, want a small file", archive.Len())
	}
	for _, operation := range []string{"xlsx", "auto"} {
		_, err := runExtract(t, map[string]any{"operation": operation}, spreadsheetFile{name: "bomb.xlsx", contents: archive.Bytes()})
		if err == nil || !strings.Contains(err.Error(), `the part "xl/worksheets/sheet1.xml" of the file unpacks to more than 128 MiB`) {
			t.Errorf("%s: error = %v, want the part refused past the cap", operation, err)
		}
	}
}

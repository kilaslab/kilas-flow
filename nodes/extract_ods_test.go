package nodes_test

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const odsMediaType = "application/vnd.oasis.opendocument.spreadsheet"

// odsBytes is an .ods file whose content.xml holds the given table:table
// elements, laid out as LibreOffice writes them.
func odsBytes(t *testing.T, mimetype string, tables ...string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	if mimetype != "" {
		// The mimetype comes first and is stored, as the format asks.
		writer, err := archive.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = writer.Write([]byte(mimetype))
	}
	writer, err := archive.Create("content.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = writer.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
  xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"
  xmlns:calcext="urn:org:documentfoundation:names:experimental:calc:xmlns:calcext:1.0"
  xmlns:dc="http://purl.org/dc/elements/1.1/" office:version="1.3">
 <office:body><office:spreadsheet>` + strings.Join(tables, "") + `</office:spreadsheet></office:body></office:document-content>`))
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// The first sheet as LibreOffice saves it: typed cells, a header row, an empty
// row in the middle, a repeated row, padding to the sheet's last column and
// row, a comment on a cell and a cell of two paragraphs.
const odsPeople = `<table:table table:name="People">
  <table:table-column table:number-columns-repeated="4"/>
  <table:table-row>
    <table:table-cell office:value-type="string" calcext:value-type="string"><text:p>name</text:p></table:table-cell>
    <table:table-cell office:value-type="string"><text:p>score</text:p></table:table-cell>
    <table:table-cell office:value-type="string"><text:p>joined</text:p></table:table-cell>
    <table:table-cell office:value-type="string"><text:p>active</text:p></table:table-cell>
    <table:table-cell office:value-type="string"><text:p>note</text:p></table:table-cell>
    <table:table-cell table:number-columns-repeated="16379"/>
  </table:table-row>
  <table:table-row>
    <table:table-cell office:value-type="string"><text:p>Ada <text:span>Lovelace</text:span></text:p>
      <office:annotation><dc:creator>Bob</dc:creator><text:p>check the spelling</text:p></office:annotation></table:table-cell>
    <table:table-cell office:value-type="currency" office:currency="EUR" office:value="1234.5"><text:p>1.234,50 €</text:p></table:table-cell>
    <table:table-cell office:value-type="date" office:date-value="2024-03-01"><text:p>01.03.24</text:p></table:table-cell>
    <table:table-cell office:value-type="boolean" office:boolean-value="true"><text:p>TRUE</text:p></table:table-cell>
    <table:table-cell office:value-type="string"><text:p>first line</text:p><text:p>second<text:s text:c="2"/>line</text:p></table:table-cell>
    <table:table-cell table:number-columns-repeated="16379"/>
  </table:table-row>
  <table:table-row table:number-rows-repeated="3"><table:table-cell table:number-columns-repeated="16384"/></table:table-row>
  <table:table-row table:number-rows-repeated="2">
    <table:table-cell office:value-type="string"><text:p>Grace</text:p></table:table-cell>
    <table:table-cell table:number-columns-repeated="2"/>
    <table:table-cell office:value-type="percentage" office:value="0.25"><text:p>25%</text:p></table:table-cell>
  </table:table-row>
  <table:table-row table:number-rows-repeated="1048570"><table:table-cell table:number-columns-repeated="16384"/></table:table-row>
</table:table>`

const odsSecond = `<table:table table:name="Other"><table:table-row>
  <table:table-cell office:value-type="string"><text:p>ignored</text:p></table:table-cell></table:table-row></table:table>`

// An ODS file reads like an XLSX one: one item per row of the first sheet,
// the first row naming the fields, each cell's stored value (the number, the
// ISO date, the boolean) rather than its formatting, a text cell's paragraphs
// joined by a line break and a comment left out. Empty rows and the padding
// to the sheet's edges make no items and no fields.
func TestExtractFromFileReadsAnODSSpreadsheet(t *testing.T) {
	t.Parallel()

	output, err := runExtract(t, map[string]any{"operation": "ods"},
		spreadsheetFile{name: "people.ods", mediaType: odsMediaType, contents: odsBytes(t, odsMediaType, odsPeople, odsSecond)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := []map[string]any{
		{"name": "Ada Lovelace", "score": "1234.5", "joined": "2024-03-01", "active": "true", "note": "first line\nsecond  line"},
		{"name": "Grace", "score": "", "joined": "", "active": "0.25", "note": ""},
		{"name": "Grace", "score": "", "joined": "", "active": "0.25", "note": ""},
	}
	if len(output[0]) != len(want) {
		t.Fatalf("items = %v, want %d", output[0], len(want))
	}
	for index, fields := range want {
		got := output[0][index].JSON
		if len(got) != len(fields) {
			t.Errorf("item %d = %v, want %v", index, got, fields)
			continue
		}
		for key, value := range fields {
			if got[key] != value {
				t.Errorf("item %d %s = %q, want %q", index, key, got[key], value)
			}
		}
		if output[0][index].Binary["data"].ID == "" {
			t.Errorf("item %d lost its file", index)
		}
	}
}

// A file with no mimetype entry is still read from its content; one that says
// it is another OpenDocument kind, or is no zip, or has no table, fails with
// what it is.
func TestExtractFromFileRefusesWhatIsNotAnODSSpreadsheet(t *testing.T) {
	t.Parallel()

	output, err := runExtract(t, map[string]any{"operation": "ods"},
		spreadsheetFile{name: "bare.ods", contents: odsBytes(t, "", odsSecond)})
	if err != nil || len(output[0]) != 0 {
		t.Fatalf("a header-only sheet = %v, %v, want no items and no error", output, err)
	}

	for label, test := range map[string]struct {
		contents []byte
		needle   string
	}{
		"a text document": {odsBytes(t, "application/vnd.oasis.opendocument.text", odsPeople), "not a spreadsheet"},
		"not a zip":       {[]byte("name,score\nAda,1\n"), "not a valid ODS spreadsheet"},
		"no table":        {odsBytes(t, odsMediaType), "has no table"},
		"broken XML":      {odsBytes(t, odsMediaType, `<table:table><table:table-row>`), "not readable"},
	} {
		_, err := runExtract(t, map[string]any{"operation": "ods"}, spreadsheetFile{name: "x.ods", contents: test.contents})
		if err == nil || !strings.Contains(err.Error(), test.needle) {
			t.Errorf("%s: error = %v, want one containing %q", label, err, test.needle)
		}
	}
}

// A few bytes of repeat counts on cells that hold a value would expand past
// what the node reads; that file is refused rather than unpacked.
func TestExtractFromFileRefusesAnODSThatExpandsPastTheCap(t *testing.T) {
	t.Parallel()

	bomb := `<table:table table:name="Bomb">
	  <table:table-row><table:table-cell office:value-type="string"><text:p>a</text:p></table:table-cell></table:table-row>
	  <table:table-row table:number-rows-repeated="1000000">
	    <table:table-cell office:value-type="float" office:value="1" table:number-columns-repeated="1000"/></table:table-row>
	</table:table>`
	_, err := runExtract(t, map[string]any{"operation": "ods"}, spreadsheetFile{name: "bomb.ods", contents: odsBytes(t, odsMediaType, bomb)})
	if err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("error = %v, want the file refused for its size", err)
	}
}

// Detect per file still reads CSV and XLSX only, and points an ODS file at
// the operation that reads it.
func TestExtractFromFileAutoPointsAnODSFileAtTheODSOperation(t *testing.T) {
	t.Parallel()
	_, err := runExtract(t, map[string]any{"operation": "auto"},
		spreadsheetFile{name: "people.ods", mediaType: odsMediaType, contents: odsBytes(t, odsMediaType, odsPeople)})
	if err == nil || !strings.Contains(err.Error(), `choose the operation "Extract from ODS"`) {
		t.Fatalf("error = %v, want the ODS operation named", err)
	}
}

func TestExtractFromFileOffersTheODSOperation(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	described, _ := registry.Get(nodes.ExtractFromFileNodeType, workflow.V(1))
	definition, _ := registry.Lookup(nodes.ExtractFromFileNodeType, workflow.V(1))
	found := false
	for _, parameter := range described.Parameters {
		if parameter.Key != "operation" {
			continue
		}
		for _, option := range parameter.Options {
			found = found || option.Value == "ods"
		}
	}
	if !found {
		t.Fatal("the operation list has no ods")
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": "ods"}}); err != nil {
		t.Errorf("Validate(ods) = %v", err)
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": "ods", "delimiter": ";"}}); err == nil {
		t.Error("Validate(ods with a delimiter) = nil, want the delimiter refused")
	}
}

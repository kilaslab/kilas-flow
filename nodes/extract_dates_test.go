package nodes_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A workbook keeps a date as a number, so a step read 46205 where the sheet
// shows a day. Dates as text reads the cell's format; without the setting a
// saved step gives what it gave.
func TestExtractFromFileWritesAWorkbooksDatesAsText(t *testing.T) {
	t.Parallel()
	file := spreadsheetFile{name: "book.xlsx", mediaType: xlsxMediaType, contents: formattedXLSX(t)}
	for _, operation := range []string{"xlsx", "auto"} {
		rows := extractedRows(t, map[string]any{"operation": operation, "dates": "iso"}, file)
		if rows[0]["Start"] != "2026-07-02" || rows[1]["Start"] != "2026-07-03T18:00:00Z" || rows[0]["Amount"] != "1234.5" || rows[0]["Rate"] != "0.25" || rows[0]["2024"] != "123456789012345" {
			t.Errorf("%s rows = %#v, want the dates as text and the other cells as they were", operation, rows)
		}
	}
	raw := extractedRows(t, map[string]any{"operation": "xlsx", "dates": "iso", "rawData": true}, file)
	if raw[0]["Start"] != "2026-07-02" || raw[0]["Amount"] != 1234.5 || raw[1]["Start"] != "2026-07-03T18:00:00Z" {
		t.Errorf("raw rows = %#v, want the dates as text beside typed numbers", raw)
	}
	if serial := extractedRows(t, map[string]any{"operation": "xlsx", "dates": "serial"}, file); serial[0]["Start"] != "46205" {
		t.Errorf("serial rows = %#v, want the number", serial)
	}
}

func TestExtractFromFileWritesAnODSFilesDatesAsText(t *testing.T) {
	t.Parallel()
	cell := func(kind, attribute, value string) string {
		return `<table:table-cell office:value-type="` + kind + `" office:` + attribute + `="` + value + `"/>`
	}
	table := `<table:table table:name="S"><table:table-row>` +
		`<table:table-cell office:value-type="string"><text:p>Day</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>At</text:p></table:table-cell>` +
		`<table:table-cell office:value-type="string"><text:p>Long</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>N</text:p></table:table-cell></table:table-row><table:table-row>` +
		cell("date", "date-value", "2026-07-02") + cell("time", "time-value", "PT09H30M00S") + cell("time", "time-value", "PT36H00M00S") + cell("float", "value", "5") + `</table:table-row></table:table>`
	file := spreadsheetFile{name: "book.ods", mediaType: odsMediaType, contents: odsBytes(t, odsMediaType, table)}
	got := extractedRows(t, map[string]any{"operation": "ods", "dates": "iso", "rawData": true}, file)
	if want := []map[string]any{{"Day": "2026-07-02", "At": "09:30:00", "Long": "PT36H00M00S", "N": 5.0}}; !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %#v, want %#v", got, want)
	}
}

func TestExtractFromFileRefusesAnotherWayToWriteDates(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	definition, found := registry.Resolve(nodes.ExtractFromFileNodeType, workflow.TypeVersion{})
	if !found {
		t.Fatal("no Extract From File")
	}
	for value, allowed := range map[any]bool{"iso": true, "serial": true, "": true, "excel": false} {
		err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": "xlsx", "dates": value}})
		if (err == nil) != allowed {
			t.Errorf("dates %v: %v, want allowed %v", value, err, allowed)
		}
	}
}

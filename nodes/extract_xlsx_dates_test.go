package nodes

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestAFormatTellsADateFromANumber(t *testing.T) {
	t.Parallel()
	for code, want := range map[string]xlsxDateKind{
		"yyyy-mm-dd": xlsxDay, "dd/mm/yy": xlsxDay, "D MMMM YYYY": xlsxDay, "[$-421]dd mmmm yyyy;@": xlsxDay, `dd\-mm\-yyyy`: xlsxDay, "mmm-yy": xlsxDay, "mmmm": xlsxDay,
		`dddd", "d" "mmmm`: xlsxDay, "[Red]dd/mm/yyyy": xlsxDay,
		"dd/mm/yyyy hh:mm": xlsxDayAndTime, "yyyy-mm-dd hh:mm:ss.000": xlsxDayAndTime, "m/d/yy h:mm AM/PM": xlsxDayAndTime,
		"hh:mm": xlsxTime, "mm:ss.0": xlsxTime, "h:mm:ss AM/PM": xlsxTime,
		"General": xlsxNoDate, "0": xlsxNoDate, "#,##0.00": xlsxNoDate, "0%": xlsxNoDate, "0.00E+00": xlsxNoDate, "@": xlsxNoDate, "": xlsxNoDate,
		`"Rp"#,##0;[Red]-"Rp"#,##0`: xlsxNoDate, `#,##0 "days"`: xlsxNoDate, `0 "hm"`: xlsxNoDate, "_-* #,##0.00_-": xlsxNoDate, `[$€-407] #,##0`: xlsxNoDate, "# ?/?": xlsxNoDate,
		"[h]:mm": xlsxNoDate, "[mm]:ss": xlsxNoDate, "[HH]:mm:ss": xlsxNoDate, `0.0 "unclosed`: xlsxNoDate,
	} {
		if got := xlsxFormatKind(code); got != want {
			t.Errorf("%q = %v, want %v", code, got, want)
		}
	}
}

// A date in a workbook came as the number of its day, 46054, and a step after it stored or
// sent that.
func TestExtractFromFileGivesTheDatesOfAWorkbook(t *testing.T) {
	t.Parallel()
	// The styles 1 to 8, by the format that each has.
	formats := []struct{ id, code string }{{"14", ""}, {"22", ""}, {"20", ""}, {"46", ""}, {"9", ""}, {"4", ""}, {"164", "dd/mm/yyyy"}, {"165", "dd/mm/yyyy hh:mm"}}
	workbook := func(properties string, cells ...[2]string) []byte {
		var file bytes.Buffer
		archive := zip.NewWriter(&file)
		styles, sheet, own := "<xf numFmtId=\"0\"/>", "", ""
		for _, format := range formats {
			styles += `<xf numFmtId="` + format.id + `"/>`
			if format.code != "" {
				own += `<numFmt numFmtId="` + format.id + `" formatCode="` + format.code + `"/>`
			}
		}
		for index, cell := range cells {
			sheet += fmt.Sprintf(`<row r="%d"><c r="A%[1]d" s="%s"><v>%s</v></c></row>`, index+2, cell[0], cell[1])
		}
		for name, text := range map[string]string{
			"xl/workbook.xml": `<workbook><workbookPr ` + properties + `/></workbook>`,
			// The other list of formats is not the cells' own.
			"xl/styles.xml":            `<styleSheet><numFmts>` + own + `</numFmts><cellStyleXfs><xf numFmtId="14"/><xf numFmtId="14"/></cellStyleXfs><cellXfs>` + styles + `</cellXfs></styleSheet>`,
			"xl/worksheets/sheet1.xml": `<worksheet><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>v</t></is></c></row>` + sheet + `</sheetData></worksheet>`,
		} {
			part, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = part.Write([]byte(text))
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		return file.Bytes()
	}
	read := func(parameters, settings map[string]any, file []byte) []any {
		t.Helper()
		files, err := binary.NewFileStore(t.TempDir(), 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		store := binary.For(files, "acme", "exec-1")
		ref, err := store.Put("book.xlsx", "", bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		output, err := executeExtractFromFile(context.Background(), workflow.IRNode{Name: "Read", Parameters: parameters, Settings: settings},
			workflow.NodeInput{"main": {{Binary: map[string]workflow.BinaryRef{"data": ref}}}}, engine.Request{Binaries: store})
		if err != nil {
			t.Fatal(err)
		}
		values := make([]any, 0, len(output[0]))
		for _, item := range output[0] {
			values = append(values, item.JSON["v"])
		}
		return values
	}

	cells := []struct{ style, stored, want string }{
		{"1", "46054", "2026-02-01"}, {"7", "46054", "2026-02-01"}, {"7", "46054.5", "2026-02-01T12:00:00"}, {"7", "2958465", "9999-12-31"}, {"7", "1", "1900-01-01"}, {"7", "61", "1900-03-01"},
		{"2", "46054.572916666664", "2026-02-01T13:45:00"}, {"8", "46054", "2026-02-01T00:00:00"}, {"8", "46054.00001157407", "2026-02-01T00:00:01"}, {"8", "46054.999999999", "2026-02-02T00:00:00"},
		{"3", "0.5", "12:00:00"}, {"3", "46054.5", "2026-02-01T12:00:00"},
		// No dates: a length of time, a percentage, a price, a plain number, and numbers out of range.
		{"4", "1.5", "1.5"}, {"5", "0.25", "0.25"}, {"6", "46054.5", "46054.5"}, {"0", "46054", "46054"}, {"99", "46054", "46054"}, {"7", "-1", "-1"}, {"7", "0", "0"}, {"7", "2958466", "2958466"}, {"x", "3", "3"},
	}
	stored := make([][2]string, 0, len(cells))
	for _, cell := range cells {
		stored = append(stored, [2]string{cell.style, cell.stored})
	}
	file := workbook("", stored...)
	for _, operation := range []string{"xlsx", "auto"} {
		for index, got := range read(map[string]any{"operation": operation}, nil, file) {
			if got != cells[index].want {
				t.Errorf("%s: %s with style %s = %v, want %s", operation, cells[index].stored, cells[index].style, got, cells[index].want)
			}
		}
	}
	// As before in a step that was saved before, and the number itself as raw data.
	for index, got := range read(map[string]any{"operation": "xlsx"}, map[string]any{workflow.OldResultsSetting: true}, file) {
		if got != cells[index].stored {
			t.Errorf("a saved step: %v, want %s", got, cells[index].stored)
		}
	}
	if got := read(map[string]any{"operation": "xlsx", "rawData": true}, nil, file); got[0] != 46054.0 {
		t.Errorf("raw = %v, want 46054", got[0])
	}
	// A workbook from Excel for the Mac counts from 1904.
	if got := read(map[string]any{"operation": "xlsx"}, nil, workbook(`date1904="1"`, [2]string{"7", "44592"}, [2]string{"7", "0"})); got[0] != "2026-02-01" || got[1] != "1904-01-01" {
		t.Errorf("from 1904: %v", got)
	}
	// Styles that can't be read leave the numbers.
	broken := bytes.Replace(file, []byte("xl/styles.xml"), []byte("xl/stylez.xml"), -1)
	if got := read(map[string]any{"operation": "xlsx"}, nil, broken); got[0] != "46054" || strings.Contains(fmt.Sprint(got), "-02-") {
		t.Errorf("without styles: %v", got)
	}
}

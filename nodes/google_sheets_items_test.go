package nodes_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func jsonOfItems(items []workflow.Item) []map[string]any {
	rows := make([]map[string]any, len(items))
	for index, item := range items {
		rows[index] = item.JSON
	}
	return rows
}

// Each item is written to the sheet that it names, and answered in its place.
func TestSheetsWritesEachItemToTheSheetItNames(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Jakarta", 5, sheetsRow("name", "total"), sheetsRow("Ann", 1.0))
	setup.fake.addTab(7, "Bandung", 5, sheetsRow("total", "name"), sheetsRow(2.0, "Bo"))
	items := sheetItems(
		map[string]any{"city": "Jakarta", "name": "Cy", "total": 3.0},
		map[string]any{"city": "Bandung", "name": "Bo", "total": 4.0},
		map[string]any{"city": "", "name": "Ann", "total": 5.0},
	)
	params := sheetsParams("appendOrUpdate", map[string]any{
		"sheetName": sheetsLocator("name", sheetsExpr("{{ $json.city }}")),
		"columns":   columnsParam("defineBelow", map[string]any{"name": sheetsExpr("{{ $json.name }}"), "total": sheetsExpr("{{ $json.total }}")}, "name"),
	})
	got := setup.run(t, params, items)
	want := []map[string]any{{"name": "Cy", "total": 3.0}, {"name": "Bo", "total": 4.0}, {"name": "Ann", "total": 5.0}}
	if !reflect.DeepEqual(jsonOfItems(got), want) || got[1].Paired.ItemIndex != 1 {
		t.Errorf("answered %v, want %v in the order of the items", jsonOfItems(got), want)
	}
	if grid := setup.fake.snapshot("Jakarta"); !equalGrid(grid, [][]any{sheetsRow("name", "total"), sheetsRow("Ann", 5.0), sheetsRow("Cy", 3.0)}) {
		t.Errorf("Jakarta = %v", grid)
	}
	if grid := setup.fake.snapshot("Bandung"); !equalGrid(grid, [][]any{sheetsRow("total", "name"), sheetsRow(4.0, "Bo")}) {
		t.Errorf("Bandung = %v", grid)
	}
}

func TestSheetsWritesNothingWhenOneOfTheSheetsIsNotThere(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Jakarta", 5, sheetsRow("name"))
	_, err := setup.runErr(sheetsParams("append", map[string]any{
		"sheetName": sheetsLocator("name", sheetsExpr("{{ $json.city }}")), "columns": columnsParam("autoMapInputData", nil),
	}), sheetItems(map[string]any{"city": "Jakarta", "name": "a"}, map[string]any{"city": "Medan", "name": "b"}))
	if err == nil || !strings.Contains(err.Error(), `no tab named "Medan"`) {
		t.Errorf("error = %v, want the missing tab named", err)
	}
	if grid := setup.fake.snapshot("Jakarta"); len(grid) != 1 {
		t.Errorf("Jakarta = %v, want nothing written", grid)
	}
}

// An error names the item by its place in the input, not among those of its sheet. The
// first is item 1, as in the other steps.
func TestSheetsNamesTheItemThatCannotBeWritten(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "A", 5, sheetsRow("name", "total"))
	setup.fake.addTab(7, "B", 5, sheetsRow("name", "total"))
	_, err := setup.runErr(sheetsParams("appendOrUpdate", map[string]any{
		"sheetName": sheetsLocator("name", sheetsExpr("{{ $json.tab }}")),
		"columns":   columnsParam("defineBelow", map[string]any{"name": sheetsExpr("{{ $json.name }}"), "total": 1.0}, "name"),
	}), sheetItems(map[string]any{"tab": "A", "name": "a"}, map[string]any{"tab": "A", "name": "b"}, map[string]any{"tab": "B", "name": ""}))
	if err == nil || !strings.Contains(err.Error(), "item 3: ") {
		t.Errorf("error = %v, want item 3 named", err)
	}
}

// An expression can give an object where a name belongs. Two of them are told
// apart like any other names, and none is the name of a sheet.
func TestSheetsNamesAnObjectThatIsNoSheet(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Jakarta", 5, sheetsRow("name"))
	_, err := setup.runErr(sheetsParams("append", map[string]any{
		"sheetName": sheetsLocator("name", sheetsExpr("{{ $json.city }}")), "columns": columnsParam("autoMapInputData", nil),
	}), sheetItems(map[string]any{"city": map[string]any{"id": 1.0}}, map[string]any{"city": map[string]any{"id": 2.0}}))
	if err == nil || !strings.Contains(err.Error(), `no tab named "{`) {
		t.Errorf("error = %v, want the object named", err)
	}
}

func TestSheetsReadsTheSheetEachItemNames(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "A", 5, sheetsRow("v"), sheetsRow("a1"), sheetsRow("a2"))
	setup.fake.addTab(7, "B", 5, sheetsRow("v"), sheetsRow("b1"))
	got := setup.run(t, sheetsParams("read", map[string]any{"sheetName": sheetsLocator("name", sheetsExpr("{{ $json.tab }}"))}),
		sheetItems(map[string]any{"tab": "A"}, map[string]any{"tab": "B"}, map[string]any{"tab": "A"}))
	var values []any
	var origins []int
	for _, item := range got {
		values, origins = append(values, item.JSON["v"]), append(origins, item.Paired.ItemIndex)
	}
	if !reflect.DeepEqual(values, []any{"a1", "a2", "b1", "a1", "a2"}) || !reflect.DeepEqual(origins, []int{0, 0, 1, 2, 2}) {
		t.Errorf("read %v from items %v", values, origins)
	}
}

// Rows that were read and are deleted by their row_number are those rows, in
// whatever order they come and however often. Another number is taken as it
// is, for it may count the rows deleted before it.
func TestSheetsDeletesTheRowsItemsWereReadFrom(t *testing.T) {
	rows := func(numbers ...float64) []workflow.Item {
		items := make([]map[string]any, len(numbers))
		for index, number := range numbers {
			items[index] = map[string]any{"row_number": number}
		}
		return sheetItems(items...)
	}
	for name, test := range map[string]struct {
		start string
		count float64
		items []workflow.Item
		want  []any
	}{
		"from the first to the last":  {"{{ $json.row_number }}", 1, rows(2, 3, 5), []any{"r4", "r6", "r7"}},
		"in no order, one twice":      {`{{ $json["row_number"] }}`, 1, rows(5, 2, 5), []any{"r3", "r4", "r6", "r7"}},
		"two rows each, overlapping":  {"{{ $json.row_number }}", 2, rows(2, 3, 6), []any{"r5"}},
		"a number that counts itself": {"{{ $json.row_number - $itemIndex }}", 1, rows(2, 3, 5), []any{"r4", "r6", "r7"}},
		"from the last to the first":  {"{{ $json.row_number + 0 }}", 1, rows(5, 3, 2), []any{"r4", "r6", "r7"}},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newSheetsSetup(t)
			setup.fake.addTab(0, "Sheet1", 5, sheetsRow("h"), sheetsRow("r2"), sheetsRow("r3"), sheetsRow("r4"), sheetsRow("r5"), sheetsRow("r6"), sheetsRow("r7"))
			params := sheetsParams("delete", map[string]any{"startIndex": sheetsExpr(test.start), "numberToDelete": test.count})
			output, err := setup.runErr(params, test.items)
			if err != nil || len(output) != 1 {
				t.Fatalf("output %v, error %v", output, err)
			}
			var left []any
			for _, row := range setup.fake.snapshot("Sheet1")[1:] {
				left = append(left, row[0])
			}
			if !reflect.DeepEqual(left, test.want) {
				t.Errorf("left %v, want %v", left, test.want)
			}
		})
	}
}

// A sheet shows 12000 as 12,000, and keeps a typed 0812 as 812. Matched by the
// text alone, every run added such a row once more.
func TestSheetsMatchesARowByTheNumberItsCellHolds(t *testing.T) {
	for name, test := range map[string]struct {
		cell       any
		value      any
		cellFormat string
		found      bool
	}{
		"shown with separators":   {fakeFormatted{Raw: 12000.0, Shown: "12,000"}, 12000.0, "USER_ENTERED", true},
		"with a currency":         {fakeFormatted{Raw: 12000.0, Shown: "Rp 12.000,00"}, "12000", "RAW", true},
		"a phone number, zero":    {81234567.0, "081234567", "USER_ENTERED", true},
		"a phone number, plus":    {6281234567.0, "+6281234567", "USER_ENTERED", true},
		"text is kept as text":    {81234567.0, "081234567", "RAW", false},
		"another number":          {fakeFormatted{Raw: 120005.0, Shown: "120,005"}, 12000.0, "USER_ENTERED", false},
		"a text of the same form": {"12,000", 12000.0, "USER_ENTERED", false},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newSheetsSetup(t)
			setup.fake.addTab(0, "Sheet1", 5, sheetsRow("id", "state"), sheetsRow("x", "old"), sheetsRow(test.cell, "old"))
			setup.run(t, sheetsParams("appendOrUpdate", map[string]any{
				"columns": columnsParam("defineBelow", map[string]any{"id": sheetsExpr("{{ $json.id }}"), "state": "new"}, "id"),
				"options": map[string]any{"cellFormat": test.cellFormat},
			}), sheetItems(map[string]any{"id": test.value}))
			grid := setup.fake.snapshot("Sheet1")
			if found := len(grid) == 3 && grid[2][1] == "new"; found != test.found || !found && len(grid) != 4 {
				t.Errorf("the sheet is %v, want the row found: %v", grid, test.found)
			}
		})
	}
}

// Without a cell that can be the number, the sheet is read once as before.
func TestSheetsReadsNumbersOnlyWhereOneMayMatch(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	setup.run(t, sheetsParams("appendOrUpdate", map[string]any{"columns": columnsParam("defineBelow", map[string]any{"name": "z", "age": 45.0}, "age")}), nil)
	if got := setup.fake.callsMatching(`GET .*/values/`); len(got) != 1 {
		t.Errorf("sheet reads = %d, want 1\n%s", len(got), setup.fake.callLog())
	}
}

// A checkbox reads TRUE in the sheet, and that is what a person looks for.
func TestSheetsFilterFindsACheckboxAsTheSheetShowsIt(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5, sheetsRow("task", "done"), sheetsRow("a", true), sheetsRow("b", false), sheetsRow("c", "TRUE"))
	for value, want := range map[string][]string{"TRUE": {"a", "c"}, "true": {"a"}, "FALSE": {"b"}} {
		got := setup.run(t, sheetsParams("read", map[string]any{"filtersUI": map[string]any{"values": []any{map[string]any{"lookupColumn": "done", "lookupValue": value}}}}), nil)
		var tasks []string
		for _, item := range got {
			tasks = append(tasks, item.JSON["task"].(string))
		}
		if !reflect.DeepEqual(tasks, want) {
			t.Errorf("done = %s finds %v, want %v", value, tasks, want)
		}
	}
}

func TestSheetsWritesAListAsPeopleReadIt(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5, sheetsRow("shops"))
	setup.run(t, sheetsParams("append", map[string]any{"columns": columnsParam("autoMapInputData", nil)}), sheetItems(map[string]any{"shops": []any{"Jones & Co", "a<b"}}))
	if grid := setup.fake.snapshot("Sheet1"); grid[1][0] != `["Jones & Co","a<b"]` {
		t.Errorf("the cell holds %v", grid[1][0])
	}
}

// $now is written to the millisecond, as it reads everywhere else.
func TestSheetsWritesADateAsItsText(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5, sheetsRow("at"))
	at := time.Date(2026, 2, 1, 8, 30, 0, 123456789, time.FixedZone("", 7*3600))
	setup.run(t, sheetsParams("append", map[string]any{"columns": columnsParam("autoMapInputData", nil)}), sheetItems(map[string]any{"at": at}))
	if grid := setup.fake.snapshot("Sheet1"); grid[1][0] != "2026-02-01T08:30:00.123+07:00" {
		t.Errorf("the cell holds %v", grid[1][0])
	}
}

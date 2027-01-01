package nodes_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// columnsParam is the stored shape of the columns parameter.
func columnsParam(mode string, values map[string]any, matching ...string) map[string]any {
	stored := map[string]any{"mappingMode": mode, "value": values}
	if values == nil {
		stored["value"] = nil
	}
	list := make([]any, 0, len(matching))
	for _, column := range matching {
		list = append(list, column)
	}
	stored["matchingColumns"] = list
	return stored
}

func expectGrid(t *testing.T, setup *sheetsSetup, want ...[]any) {
	t.Helper()
	got := setup.fake.snapshot("Sheet1")
	if len(want) == 0 {
		want = [][]any{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the sheet holds\n got %v\nwant %v\ncalls:\n%s", got, want, setup.fake.callLog())
	}
}

// --- Append ----------------------------------------------------------------------

func TestSheetsAppendWritesMappedValuesInHeaderOrder(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	params := sheetsParams("append", map[string]any{"columns": columnsParam("defineBelow", map[string]any{
		"age": 40.0, "name": sheetsExpr("{{ $json.who }}"), "status": nil, "ghost": nil,
	})})
	delete(params["columns"].(map[string]any)["value"].(map[string]any), "ghost")

	output := setup.run(t, params, sheetItems(map[string]any{"who": "Eve"}, map[string]any{"who": "Fay"}))

	expectGrid(t, setup,
		sheetsRow("name", "status", "age"),
		sheetsRow("Ann", "open", 31.0),
		sheetsRow("Bo", "closed", 28.0),
		sheetsRow("Cy", "open"),
		sheetsRow("Dana"),
		// A mapped value with none is written as empty text, in the column the
		// header says, whatever order the mapping listed them in.
		sheetsRow("Eve", "", 40.0),
		sheetsRow("Fay", "", 40.0),
	)
	// Hand-mapped columns emit what each item sent, null as empty text, with
	// the lineage of the item that sent it.
	expectJSON(t, output,
		map[string]any{"name": "Eve", "status": "", "age": 40.0},
		map[string]any{"name": "Fay", "status": "", "age": 40.0},
	)
	if output[1].Paired == nil || output[1].Paired.ItemIndex != 1 {
		t.Errorf("lineage = %#v, want the second row paired with the second item", output[1].Paired)
	}
	// Both rows go out in one write, after counting the rows once.
	if puts := setup.fake.callsMatching(`^PUT `); len(puts) != 1 {
		t.Fatalf("writes = %d, want 1\n%s", len(puts), setup.fake.callLog())
	}
	put := setup.fake.callsMatching(`^PUT `)[0]
	if !strings.HasSuffix(put.Path, "'Sheet1'!6:7") || put.Query.Get("valueInputOption") != "USER_ENTERED" {
		t.Errorf("write = %s %v, want rows 6 to 7 as USER_ENTERED", put.Path, put.Query)
	}
}

// TestSheetsAppendKeepsTheRowsOfRunsThatOverlap: two forms sent in one second
// are two runs that add a row each, and neither may write over the other.
func TestSheetsAppendKeepsTheRowsOfRunsThatOverlap(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 100, sheetsRow("name"))
	const runs = 8
	var group sync.WaitGroup
	for index := range runs {
		group.Add(1)
		go func() {
			defer group.Done()
			setup.run(t, sheetsParams("append", map[string]any{
				"columns": columnsParam("defineBelow", map[string]any{"name": "run " + strconv.Itoa(index)}),
			}), nil)
		}()
	}
	group.Wait()
	if rows := setup.fake.snapshot("Sheet1"); len(rows) != 1+runs {
		t.Errorf("the sheet holds %d rows, want the heading and %d: %v", len(rows), runs, rows)
	}
}

func TestSheetsAppendGrowsTheGridWhenTheSheetIsFull(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 0, sheetsRow("name"), sheetsRow("Ann"))
	setup.run(t, sheetsParams("append", map[string]any{"columns": columnsParam("defineBelow", map[string]any{"name": "Bo"})}),
		sheetItems(map[string]any{}, map[string]any{}, map[string]any{}))
	expectGrid(t, setup, sheetsRow("name"), sheetsRow("Ann"), sheetsRow("Bo"), sheetsRow("Bo"), sheetsRow("Bo"))
	grow := setup.fake.callsMatching(`^POST .*:batchUpdate$`)
	if len(grow) != 1 {
		t.Fatalf("grid growth requests = %d, want 1\n%s", len(grow), setup.fake.callLog())
	}
	if tab := setup.fake.tab("Sheet1"); tab.rowCount != 5 {
		t.Errorf("rows in the grid = %d, want exactly the 3 that were needed added", tab.rowCount)
	}
}

func TestSheetsAppendAutoMapHandlesExtraFields(t *testing.T) {
	auto := columnsParam("autoMapInputData", map[string]any{})
	input := func() []workflow.Item {
		return sheetItems(map[string]any{"name": "Eve", "age": 22.0, "note": "hi", "row_number": 9.0})
	}

	t.Run("insertInNewColumn adds the field as a column, sorted, and leaves row_number out", func(t *testing.T) {
		setup := newSheetsSetup(t)
		setup.peopleTab()
		output := setup.run(t, sheetsParams("append", map[string]any{"columns": auto}), input())
		expectGrid(t, setup,
			sheetsRow("name", "status", "age", "note"),
			sheetsRow("Ann", "open", 31.0),
			sheetsRow("Bo", "closed", 28.0),
			sheetsRow("Cy", "open"),
			sheetsRow("Dana"),
			sheetsRow("Eve", "", 22.0, "hi"),
		)
		// Auto-mapped columns emit the input items unchanged.
		expectJSON(t, output, map[string]any{"name": "Eve", "age": 22.0, "note": "hi", "row_number": 9.0})
		header := setup.fake.callsMatching(`^PUT .*!1:1$`)
		if len(header) != 1 || header[0].Query.Get("valueInputOption") != "RAW" {
			t.Errorf("header writes = %v, want one RAW write of row 1", header)
		}
	})
	t.Run("ignoreIt drops the field", func(t *testing.T) {
		setup := newSheetsSetup(t)
		setup.peopleTab()
		setup.run(t, sheetsParams("append", map[string]any{"columns": auto, "options": map[string]any{"handlingExtraData": "ignoreIt"}}), input())
		expectGrid(t, setup,
			sheetsRow("name", "status", "age"),
			sheetsRow("Ann", "open", 31.0),
			sheetsRow("Bo", "closed", 28.0),
			sheetsRow("Cy", "open"),
			sheetsRow("Dana"),
			sheetsRow("Eve", "", 22.0),
		)
	})
	t.Run("error refuses the field and writes nothing", func(t *testing.T) {
		setup := newSheetsSetup(t)
		setup.peopleTab()
		_, err := setup.runErr(sheetsParams("append", map[string]any{"columns": auto, "options": map[string]any{"handlingExtraData": "error"}}), input())
		if err == nil || !strings.Contains(err.Error(), "note") {
			t.Fatalf("error = %v, want it to name the field", err)
		}
		if writes := setup.fake.callsMatching(`^(PUT|POST) `); len(writes) != 0 {
			t.Errorf("writes = %v, want none", writes)
		}
	})
	t.Run("an empty sheet takes its header from the first rows, even when the mapping is by hand", func(t *testing.T) {
		setup := newSheetsSetup(t)
		setup.fake.addTab(0, "Sheet1", 5)
		setup.run(t, sheetsParams("append", map[string]any{"columns": columnsParam("defineBelow", map[string]any{"x": "1"})}),
			sheetItems(map[string]any{"b": "2", "a": "1"}))
		expectGrid(t, setup, sheetsRow("a", "b"), sheetsRow("1", "2"))
	})
}

func TestSheetsAppendStoresStructuredValuesAsJSONText(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5, sheetsRow("name", "tags"))
	setup.run(t, sheetsParams("append", map[string]any{"columns": columnsParam("defineBelow", map[string]any{
		"name": "Eve", "tags": []any{"a", "b"},
	})}), nil)
	expectGrid(t, setup, sheetsRow("name", "tags"), sheetsRow("Eve", `["a","b"]`))
}

func TestSheetsAppendRefusesAMappedColumnTheSheetLacks(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	_, err := setup.runErr(sheetsParams("append", map[string]any{"columns": columnsParam("defineBelow", map[string]any{"nme": "typo"})}), nil)
	if err == nil || !strings.Contains(err.Error(), `"nme"`) {
		t.Fatalf("error = %v, want it to name the column the sheet lacks", err)
	}
	if writes := setup.fake.callsMatching(`^(PUT|POST) `); len(writes) != 0 {
		t.Errorf("writes = %v, want none", writes)
	}
}

func TestSheetsAppendOptions(t *testing.T) {
	t.Run("cell format RAW and a header on another row", func(t *testing.T) {
		setup := newSheetsSetup(t)
		setup.fake.addTab(0, "Sheet1", 5, sheetsRow("notes about this sheet"), sheetsRow("name"), sheetsRow("Ann"))
		setup.run(t, sheetsParams("append", map[string]any{
			"columns": columnsParam("defineBelow", map[string]any{"name": "Bo"}),
			"options": map[string]any{"cellFormat": "RAW", "locationDefine": map[string]any{"values": map[string]any{"headerRow": float64(2)}}},
		}), nil)
		expectGrid(t, setup, sheetsRow("notes about this sheet"), sheetsRow("name"), sheetsRow("Ann"), sheetsRow("Bo"))
		if put := setup.fake.callsMatching(`^PUT `)[0]; put.Query.Get("valueInputOption") != "RAW" {
			t.Errorf("valueInputOption = %q, want RAW", put.Query.Get("valueInputOption"))
		}
	})
	t.Run("minimise API calls uses Google's append", func(t *testing.T) {
		setup := newSheetsSetup(t)
		setup.peopleTab()
		setup.run(t, sheetsParams("append", map[string]any{
			"columns": columnsParam("defineBelow", map[string]any{"name": "Eve"}),
			"options": map[string]any{"useAppend": true},
		}), nil)
		posts := setup.fake.callsMatching(`^POST .*:append$`)
		if len(posts) != 1 || posts[0].Query.Get("insertDataOption") != "INSERT_ROWS" || posts[0].Query.Get("valueInputOption") != "USER_ENTERED" {
			t.Fatalf("append calls = %v, want one INSERT_ROWS append", posts)
		}
		if got := setup.fake.snapshot("Sheet1"); !reflect.DeepEqual(got[len(got)-1], sheetsRow("Eve")) {
			t.Errorf("last row = %v, want Eve", got[len(got)-1])
		}
	})
}

// --- Update ----------------------------------------------------------------------

func TestSheetsUpdateByRowNumberWritesOnlyTheMappedCells(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	params := sheetsParams("update", map[string]any{"columns": columnsParam("defineBelow", map[string]any{
		"row_number": sheetsExpr("{{ $json.row_number }}"), "status": sheetsExpr("{{ $json.next }}"),
	}, "row_number")})

	output := setup.run(t, params, sheetItems(
		map[string]any{"row_number": 3.0, "next": "reopened"},
		map[string]any{"row_number": 4.0, "next": "done"},
	))
	expectGrid(t, setup,
		sheetsRow("name", "status", "age"),
		sheetsRow("Ann", "open", 31.0),
		sheetsRow("Bo", "reopened", 28.0),
		sheetsRow("Cy", "done"),
		sheetsRow("Dana"),
	)
	// Mapped values come back per item.
	expectJSON(t, output,
		map[string]any{"row_number": 3.0, "status": "reopened"},
		map[string]any{"row_number": 4.0, "status": "done"},
	)
	// One read of the sheet and one write for the whole batch.
	if got := setup.fake.callsMatching(`GET .*/values/`); len(got) != 1 {
		t.Errorf("sheet reads = %d, want 1\n%s", len(got), setup.fake.callLog())
	}
	if got := setup.fake.callsMatching(`POST .*/values:batchUpdate`); len(got) != 1 {
		t.Errorf("batch writes = %d, want 1\n%s", len(got), setup.fake.callLog())
	}
}

func TestSheetsUpdateByColumnFindsTheFirstEqualRowAndSkipsTheRest(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 10,
		sheetsRow("id", "status"),
		sheetsRow(1.0, "new"),
		sheetsRow(2.0, "new"),
		sheetsRow(2.0, "dup"),
	)
	params := sheetsParams("update", map[string]any{"columns": columnsParam("defineBelow", map[string]any{
		"id": sheetsExpr("{{ $json.id }}"), "status": "seen",
	}, "id")})
	// The sheet holds the number 2, and the item the text "2": equal as text.
	output := setup.run(t, params, sheetItems(map[string]any{"id": "2"}, map[string]any{"id": "9"}))
	expectGrid(t, setup,
		sheetsRow("id", "status"),
		sheetsRow(1.0, "new"),
		sheetsRow(2.0, "seen"),
		sheetsRow(2.0, "dup"),
	)
	if len(output) != 2 {
		t.Errorf("output = %#v, want the mapped values of both items, found or not", jsonOf(output))
	}
	// Only the status cell was sent: the cell that was matched on is not
	// rewritten, and the item that matched nothing wrote nothing.
	batch := setup.fake.callsMatching(`POST .*/values:batchUpdate`)
	if len(batch) != 1 {
		t.Fatalf("batch writes = %d, want 1", len(batch))
	}
	sent := batch[0].Body["data"].([]any)
	if len(sent) != 1 || sent[0].(map[string]any)["range"] != "'Sheet1'!B3" {
		t.Errorf("cells sent = %v, want only 'Sheet1'!B3", sent)
	}
}

func TestSheetsUpdateAutoMapKeepsTheInputItems(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	// What a read produced, edited: the node matches on row_number and writes
	// the fields that are columns.
	input := sheetItems(map[string]any{"row_number": 3.0, "name": "Bo", "status": "reopened", "age": 29.0, "other": "x"})
	output := setup.run(t, sheetsParams("update", map[string]any{
		"columns": columnsParam("autoMapInputData", map[string]any{}, "row_number"),
		"options": map[string]any{"handlingExtraData": "ignoreIt"},
	}), input)
	expectGrid(t, setup,
		sheetsRow("name", "status", "age"),
		sheetsRow("Ann", "open", 31.0),
		sheetsRow("Bo", "reopened", 29.0),
		sheetsRow("Cy", "open"),
		sheetsRow("Dana"),
	)
	expectJSON(t, output, input[0].JSON)
}

func TestSheetsUpdateRefusesWhatItCannotAddress(t *testing.T) {
	cases := map[string]struct {
		columns map[string]any
		items   []workflow.Item
		want    string
	}{
		"no matching column": {
			columnsParam("defineBelow", map[string]any{"status": "x"}), sheetItems(map[string]any{}), "matching column",
		},
		"an empty match value": {
			columnsParam("defineBelow", map[string]any{"name": "", "status": "x"}, "name"), sheetItems(map[string]any{}), `"name"`,
		},
		"a null row number": {
			columnsParam("defineBelow", map[string]any{"row_number": nil, "status": "x"}, "row_number"), sheetItems(map[string]any{}), "row_number",
		},
		"a row number that is not a number": {
			columnsParam("defineBelow", map[string]any{"row_number": "abc", "status": "x"}, "row_number"), sheetItems(map[string]any{}), "row_number",
		},
		"a match column the sheet lacks": {
			columnsParam("defineBelow", map[string]any{"mail": "a@b", "status": "x"}, "mail"), sheetItems(map[string]any{}), `"mail"`,
		},
		"nothing mapped": {
			columnsParam("defineBelow", map[string]any{}, "name"), sheetItems(map[string]any{}), "maps no columns",
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			setup := newSheetsSetup(t)
			setup.peopleTab()
			_, err := setup.runErr(sheetsParams("update", map[string]any{"columns": test.columns}), test.items)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want one mentioning %q", err, test.want)
			}
			if writes := setup.fake.callsMatching(`^(PUT|POST) `); len(writes) != 0 {
				t.Errorf("writes = %v, want none", writes)
			}
		})
	}
}

// --- Append or update --------------------------------------------------------------

func TestSheetsAppendOrUpdateUpdatesMatchesAndAppendsTheRest(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	params := sheetsParams("appendOrUpdate", map[string]any{"columns": columnsParam("defineBelow", map[string]any{
		"name": sheetsExpr("{{ $json.name }}"), "status": sheetsExpr("{{ $json.status }}"), "age": sheetsExpr("{{ $json.age }}"),
	}, "name")})

	setup.run(t, params, sheetItems(
		map[string]any{"name": "Bo", "status": "reopened", "age": 29.0},
		map[string]any{"name": "Eve", "status": "new", "age": 22.0},
		map[string]any{"name": "Fay", "status": "new", "age": 23.0},
	))
	expectGrid(t, setup,
		sheetsRow("name", "status", "age"),
		sheetsRow("Ann", "open", 31.0),
		// The match column is not rewritten; the other mapped cells are.
		sheetsRow("Bo", "reopened", 29.0),
		sheetsRow("Cy", "open"),
		sheetsRow("Dana"),
		sheetsRow("Eve", "new", 22.0),
		sheetsRow("Fay", "new", 23.0),
	)
	// One read, one batch of cell updates, one write for both new rows.
	if got := setup.fake.callsMatching(`GET .*/values/`); len(got) != 1 {
		t.Errorf("sheet reads = %d, want 1\n%s", len(got), setup.fake.callLog())
	}
	if got := setup.fake.callsMatching(`POST .*/values:batchUpdate`); len(got) != 1 {
		t.Errorf("batch updates = %d, want 1\n%s", len(got), setup.fake.callLog())
	}
	if got := setup.fake.callsMatching(`^PUT `); len(got) != 1 {
		t.Errorf("row writes = %d, want 1 for both new rows\n%s", len(got), setup.fake.callLog())
	}
}

// Two items with one new key became two rows, and every run after that changed the first of
// them and left the second as it was.
func TestSheetsAppendOrUpdateAddsOneRowForAKeyThatComesTwice(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	params := sheetsParams("appendOrUpdate", map[string]any{"columns": columnsParam("autoMapInputData", map[string]any{}, "name")})
	setup.run(t, params, sheetItems(
		map[string]any{"name": "Gus", "status": "x", "age": 1.0}, map[string]any{"name": "Hal"}, map[string]any{"name": "Gus", "status": "y"},
		// The sheet keeps both of these as the number 812.
		map[string]any{"name": "0812", "status": "x"}, map[string]any{"name": "812", "age": 2.0}))
	got := setup.fake.snapshot("Sheet1")
	if want := [][]any{sheetsRow("Gus", "y", 1.0), sheetsRow("Hal"), sheetsRow("812", "x", 2.0)}; !equalGrid(got[5:], want) {
		t.Errorf("the new rows are %v, want %v", got[5:], want)
	}
}

func TestSheetsAppendOrUpdateAutoMapAppendsAnItemWithoutTheKey(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	var said []string
	setup.request.Events = func(event engine.NodeEvent) {
		var detail engine.ConsoleDetail
		if event.Name == engine.ConsoleEventName && json.Unmarshal(event.Detail, &detail) == nil {
			for _, line := range detail.Lines {
				said = append(said, line.Text)
			}
		}
	}
	params := func(operation string) map[string]any {
		return sheetsParams(operation, map[string]any{
			"columns": columnsParam("autoMapInputData", map[string]any{}, "name"),
			"options": map[string]any{"handlingExtraData": "ignoreIt"},
		})
	}
	setup.run(t, params("appendOrUpdate"), sheetItems(map[string]any{"status": "keyless"}, map[string]any{"name": "Ann", "status": "again"}))
	// An Update adds nothing, and says so.
	setup.run(t, params("update"), sheetItems(map[string]any{"name": "Ann", "status": "again"}, map[string]any{"name": "Zed", "status": "x"}, map[string]any{"status": "x"}))
	if want := []string{`Added as new rows, because they have no value for the matching column "name". Items: 1`,
		`No row has the value of "name", so nothing was changed for these items: 2, 3`}; !slices.Equal(said, want) {
		t.Errorf("the run says %q, want %q", said, want)
	}
	expectGrid(t, setup,
		sheetsRow("name", "status", "age"),
		sheetsRow("Ann", "again", 31.0),
		sheetsRow("Bo", "closed", 28.0),
		sheetsRow("Cy", "open"),
		sheetsRow("Dana"),
		sheetsRow("", "keyless"),
	)
}

// --- Delete ----------------------------------------------------------------------

func TestSheetsDeleteSpans(t *testing.T) {
	grid := func(setup *sheetsSetup) {
		setup.fake.addTab(5, "Sheet1", 5,
			sheetsRow("a", "b", "c", "d"),
			sheetsRow(1.0, 2.0, 3.0, 4.0),
			sheetsRow(5.0, 6.0, 7.0, 8.0),
			sheetsRow(9.0, 10.0, 11.0, 12.0),
		)
	}
	t.Run("rows are counted from one, and the span starts at the start row", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		output := setup.run(t, sheetsParams("delete", map[string]any{"toDelete": "rows", "startIndex": float64(3), "numberToDelete": float64(2)}), nil)
		expectGrid(t, setup, sheetsRow("a", "b", "c", "d"), sheetsRow(1.0, 2.0, 3.0, 4.0))
		expectJSON(t, output, map[string]any{"success": true})
		call := setup.fake.callsMatching(`^POST .*:batchUpdate$`)[0]
		span := call.Body["requests"].([]any)[0].(map[string]any)["deleteDimension"].(map[string]any)["range"].(map[string]any)
		if span["sheetId"] != 5.0 || span["dimension"] != "ROWS" || span["startIndex"] != 2.0 || span["endIndex"] != 4.0 {
			t.Errorf("span = %v, want sheet 5 rows [2,4)", span)
		}
	})
	t.Run("rows default to row 2 and one row", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		setup.run(t, sheetsParams("delete", nil), nil)
		expectGrid(t, setup, sheetsRow("a", "b", "c", "d"), sheetsRow(5.0, 6.0, 7.0, 8.0), sheetsRow(9.0, 10.0, 11.0, 12.0))
	})
	t.Run("columns take a letter", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		setup.run(t, sheetsParams("delete", map[string]any{"toDelete": "columns", "startIndex": "B", "numberToDelete": float64(2)}), nil)
		expectGrid(t, setup, sheetsRow("a", "d"), sheetsRow(1.0, 4.0), sheetsRow(5.0, 8.0), sheetsRow(9.0, 12.0))
	})
	t.Run("several items delete in order in one request", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		setup.run(t, sheetsParams("delete", map[string]any{"startIndex": float64(2)}), sheetItems(map[string]any{}, map[string]any{}))
		expectGrid(t, setup, sheetsRow("a", "b", "c", "d"), sheetsRow(9.0, 10.0, 11.0, 12.0))
		if got := setup.fake.callsMatching(`^POST .*:batchUpdate$`); len(got) != 1 {
			t.Errorf("requests = %d, want 1", len(got))
		}
	})
	t.Run("a bad span is refused before anything is sent", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		for name, parameters := range map[string]map[string]any{
			"row 0":       {"startIndex": float64(0)},
			"count 0":     {"numberToDelete": float64(0)},
			"bad column":  {"toDelete": "columns", "startIndex": "7"},
			"unknown dim": {"toDelete": "tabs"},
		} {
			if _, err := setup.runErr(sheetsParams("delete", parameters), nil); err == nil {
				t.Errorf("%s: no error", name)
			}
		}
		if got := setup.fake.callsMatching(`^POST .*:batchUpdate$`); len(got) != 0 {
			t.Errorf("requests = %v, want none", got)
		}
	})
}

// --- Clear -----------------------------------------------------------------------

func TestSheetsClear(t *testing.T) {
	grid := func(setup *sheetsSetup) {
		setup.fake.addTab(0, "Sheet1", 5,
			sheetsRow("a", "b", "c"),
			sheetsRow(1.0, 2.0, 3.0),
			sheetsRow(4.0, 5.0, 6.0),
			sheetsRow(7.0, 8.0, 9.0),
		)
	}
	t.Run("the whole sheet", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		input := sheetItems(map[string]any{"keep": "me"})
		output := setup.run(t, sheetsParams("clear", nil), input)
		expectGrid(t, setup)
		// The input items pass through.
		expectJSON(t, output, map[string]any{"keep": "me"})
		if output[0].Paired == nil || output[0].Paired.SourceNodeID != "source" {
			t.Errorf("lineage = %#v", output[0].Paired)
		}
	})
	t.Run("the whole sheet but its first row", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		setup.run(t, sheetsParams("clear", map[string]any{"clear": "wholeSheet", "keepFirstRow": true}), nil)
		expectGrid(t, setup, sheetsRow("a", "b", "c"))
	})
	t.Run("specific rows", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		setup.run(t, sheetsParams("clear", map[string]any{"clear": "specificRows", "startIndex": float64(2), "rowsToDelete": float64(2)}), nil)
		expectGrid(t, setup, sheetsRow("a", "b", "c"), sheetsRow(), sheetsRow(), sheetsRow(7.0, 8.0, 9.0))
	})
	t.Run("specific columns", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		setup.run(t, sheetsParams("clear", map[string]any{"clear": "specificColumns", "startIndex": "B", "columnsToDelete": float64(2)}), nil)
		expectGrid(t, setup, sheetsRow("a"), sheetsRow(1.0), sheetsRow(4.0), sheetsRow(7.0))
	})
	t.Run("a specific range, whatever sheet name it carries", func(t *testing.T) {
		setup := newSheetsSetup(t)
		grid(setup)
		setup.run(t, sheetsParams("clear", map[string]any{"clear": "specificRange", "range": "Other!A2:B3"}), nil)
		expectGrid(t, setup, sheetsRow("a", "b", "c"), sheetsRow("", "", 3.0), sheetsRow("", "", 6.0), sheetsRow(7.0, 8.0, 9.0))
	})
}

// A write after a read in the same call must not see the read's stale copy.
func TestSheetsWritesInvalidateWhatWasRead(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.peopleTab()
	// append reads the sheet to count its rows; if the cache survived the write,
	// the next batch element would count the old length. Two items, one write.
	setup.run(t, sheetsParams("append", map[string]any{"columns": columnsParam("defineBelow", map[string]any{"name": "N"})}),
		sheetItems(map[string]any{}, map[string]any{}))
	if got := setup.fake.snapshot("Sheet1"); len(got) != 7 {
		t.Fatalf("rows = %d, want 7: %v", len(got), got)
	}
}

func TestGoogleSheetsTouchesNoCellsForASpanThatComesToNothing(t *testing.T) {
	// Made anew each time: the fake deletes in place.
	rows := func() [][]any {
		return [][]any{sheetsRow("a", "b"), sheetsRow(1.0, 2.0), sheetsRow(3.0, 4.0), sheetsRow(5.0, 6.0)}
	}
	found := map[string]any{"row_number": 3.0, "text": "3", "column": "B", "range": "A3:B3"}
	for name, test := range map[string]struct {
		operation  string
		parameters map[string]any
		says       string
	}{
		"start row":            {"delete", map[string]any{"startIndex": sheetsExpr("{{ $json.row_number }}")}, `"Start" came to nothing`},
		"start row, a word":    {"delete", map[string]any{"startIndex": sheetsExpr("{{ $json.word }}")}, `"Start" must be a whole number, not "none"`},
		"start row, a part":    {"delete", map[string]any{"startIndex": 2.5}, `"Start" must be a whole number, not "2.5"`},
		"start row, two ways":  {"delete", map[string]any{"startIndex": "1.500"}, `"Start" must be a whole number, not "1.500"`},
		"start row 0":          {"delete", map[string]any{"startIndex": sheetsExpr("{{ $json.zero }}")}, "the start row must be at least 1"},
		"start row below 0":    {"delete", map[string]any{"startIndex": sheetsExpr("{{ $json.zero < 1 ? -1 : 1 }}")}, "the start row must be at least 1"},
		"how many, 0":          {"delete", map[string]any{"startIndex": 3.0, "numberToDelete": sheetsExpr("{{ $json.zero }}")}, "must be at least 1"},
		"how many, below 0":    {"delete", map[string]any{"startIndex": 3.0, "numberToDelete": "-2"}, "must be at least 1"},
		"clear, how many, 0":   {"clear", map[string]any{"clear": "specificRows", "rowsToDelete": sheetsExpr("{{ $json.zero }}")}, "must be at least 1"},
		"how many":             {"delete", map[string]any{"startIndex": 3.0, "numberToDelete": sheetsExpr("{{ $json.many }}")}, `"Number to delete" came to nothing`},
		"start column":         {"delete", map[string]any{"toDelete": "columns", "startIndex": sheetsExpr("{{ $json.column }}")}, `"Start" came to nothing`},
		"rows or columns":      {"delete", map[string]any{"toDelete": sheetsExpr("{{ $json.kind }}")}, `"Delete" came to nothing`},
		"clear, start row":     {"clear", map[string]any{"clear": "specificRows", "startIndex": sheetsExpr("{{ $json.row_number }}")}, `"Start" came to nothing`},
		"clear, how many rows": {"clear", map[string]any{"clear": "specificRows", "rowsToDelete": "many"}, `must be a whole number, not "many"`},
		"clear, start column":  {"clear", map[string]any{"clear": "specificColumns", "startIndex": sheetsExpr("{{ $json.column }}")}, `"Start" came to nothing`},
		"clear, range":         {"clear", map[string]any{"clear": "specificRange", "range": sheetsExpr("{{ $json.range }}")}, `"Range" came to nothing`},
		"clear, range's rows":  {"clear", map[string]any{"clear": "specificRange", "range": sheetsExpr("A{{ $json.row_number }}:B{{ $json.row_number }}")}, `a part of "Range" came to nothing`},
		"clear, range's end":   {"clear", map[string]any{"clear": "specificRange", "range": "A3:B{{ $json.row_number }}"}, `a part of "Range" came to nothing`},
		"start row, a digit":   {"delete", map[string]any{"startIndex": sheetsExpr("1{{ $json.row_number }}")}, `a part of "Start" came to nothing`},
		"clear, the header":    {"clear", map[string]any{"keepFirstRow": sheetsExpr("{{ $json.keep }}")}, `"Keep first row" came to nothing`},
		"clear, the header, ?": {"clear", map[string]any{"keepFirstRow": sheetsExpr("{{ $json.keep || $json.word }}")}, `"Keep first row" must be true or false, not "none"`},
		"another sheet":        {"delete", map[string]any{"startIndex": 3.0, "sheetName": sheetsLocator("name", sheetsExpr("{{ $json.word ? 'Sheet' + ($json.zero ? 1 : 2) : '' }}"))}, "item 2 names another sheet than item 1"},
		"no sheet":             {"clear", map[string]any{"sheetName": sheetsLocator("name", sheetsExpr("{{ $json.row_number ? 'Sheet1' : '' }}"))}, "item 2: sheetName is empty"},
		"clear, what":          {"clear", map[string]any{"clear": sheetsExpr("{{ $json.kind }}")}, `"Clear" came to nothing`},
	} {
		setup := newSheetsSetup(t)
		setup.fake.addTab(5, "Sheet1", 5, rows()...)
		// The first item is in order and the second is not: neither is touched.
		first := map[string]any{"keep": true, "word": 3.0, "many": 1.0, "zero": 1.0, "kind": "rows"}
		for key, value := range found {
			first[key] = value
		}
		if test.operation == "clear" {
			first["kind"] = "specificRows"
		}
		_, err := setup.runErr(sheetsParams(test.operation, test.parameters), sheetItems(first, map[string]any{"word": "none", "zero": 0.0}))
		if err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v, want %s", name, err, test.says)
		}
		// Going on after an error makes no difference to the sheet.
		setup.request.TolerateItemFailures = true
		_, err = setup.runErr(sheetsParams(test.operation, test.parameters), sheetItems(first, map[string]any{"word": "none", "zero": 0.0}))
		var batch *engine.BatchFailure
		if !errors.As(err, &batch) {
			t.Errorf("%s, on error continue: %v, want one failure for the step", name, err)
		}
		expectGrid(t, setup, rows()...)
		if calls := setup.fake.callsMatching(`^POST `); len(calls) != 0 {
			t.Errorf("%s: %d writes were sent", name, len(calls))
		}
	}

	setup := newSheetsSetup(t)
	setup.fake.addTab(5, "Sheet1", 5, rows()...)
	setup.run(t, sheetsParams("delete", map[string]any{"startIndex": sheetsExpr("{{ $json.text }}")}), sheetItems(found))
	expectGrid(t, setup, sheetsRow("a", "b"), sheetsRow(1.0, 2.0), sheetsRow(5.0, 6.0))
}

func TestGoogleSheetsClearsWhatTheExpressionsSay(t *testing.T) {
	for _, parameters := range map[string]map[string]any{
		"a range in parts":            {"clear": "specificRange", "range": sheetsExpr("A{{ $json.row }}:B{{ $json.row }}")},
		"an open end, one expression": {"clear": "specificRange", "range": sheetsExpr("{{ 'A2:B' + ($json.last || '') }}")},
		"the header, as a text":       {"keepFirstRow": sheetsExpr("{{ $json.keep }}")},
	} {
		setup := newSheetsSetup(t)
		setup.fake.addTab(5, "Sheet1", 5, sheetsRow("a", "b"), sheetsRow(1.0, 2.0))
		setup.run(t, sheetsParams("clear", parameters), sheetItems(map[string]any{"row": 2.0, "keep": "true"}, map[string]any{"row": 2.0, "keep": "true"}))
		expectGrid(t, setup, sheetsRow("a", "b"))
	}
}

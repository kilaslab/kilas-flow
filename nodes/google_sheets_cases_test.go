package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// shopTab is a shop's orders: one without an address, one whose total is nothing and
// one that is not paid.
func (setup *sheetsSetup) shopTab() *fakeTab {
	return setup.fake.addTab(0, "Sheet1", 20,
		sheetsRow("order", "email", "total", "paid"),
		sheetsRow("TK-1", "sari@toko.test", 150000.0, true),
		sheetsRow("TK-2", "", 0.0, false),
		sheetsRow("TK-3", "budi@toko.test", 75000.0),
	)
}

func sheetsFilters(pairs ...any) map[string]any {
	list := []any{}
	for index := 0; index < len(pairs); index += 2 {
		list = append(list, map[string]any{"lookupColumn": pairs[index], "lookupValue": pairs[index+1]})
	}
	return map[string]any{"values": list}
}

func sheetsOrders(rows []map[string]any) []any {
	orders := []any{}
	for _, row := range rows {
		orders = append(orders, row["order"])
	}
	return orders
}

// A filter on a field that the item does not have found every row whose cell is empty:
// an order without an address, for a customer who gave none.
func TestSheetsFilterOnAValueThatIsNotThereFindsNoRow(t *testing.T) {
	missing := sheetsExpr("{{ $json.email }}")
	for name, test := range map[string]struct {
		filters map[string]any
		combine string
		item    map[string]any
		want    []any
	}{
		"a field the item lacks":      {sheetsFilters("email", missing), "AND", map[string]any{}, []any{}},
		"a field that is null":        {sheetsFilters("email", missing), "OR", map[string]any{"email": nil}, []any{}},
		"beside one that finds a row": {sheetsFilters("email", missing, "order", "TK-3"), "OR", map[string]any{}, []any{"TK-3"}},
		"and one that has to fit too": {sheetsFilters("email", missing, "order", "TK-2"), "AND", map[string]any{}, []any{}},
		"empty text is an empty cell": {sheetsFilters("email", missing), "AND", map[string]any{"email": ""}, []any{"TK-2"}},
		"so is a value left empty":    {map[string]any{"values": []any{map[string]any{"lookupColumn": "email"}}}, "AND", map[string]any{}, []any{"TK-2"}},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newSheetsSetup(t)
			setup.shopTab()
			output := setup.run(t, sheetsParams("read", map[string]any{"filtersUI": test.filters, "combineFilters": test.combine}), sheetItems(test.item))
			wantJSON(t, "orders", sheetsOrders(jsonOf(output)), test.want)
		})
	}
}

// fakeTabs is a spreadsheet of which only the tabs matter: like Google it refuses a
// second one with the same title, whatever its capitals.
type fakeTabs struct {
	titles []string
	calls  []string
}

func (fake *fakeTabs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fake.calls = append(fake.calls, r.Method+" "+r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		sheets := []any{}
		for index, title := range fake.titles {
			sheets = append(sheets, map[string]any{"properties": map[string]any{"sheetId": index, "title": title}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sheets": sheets})
		return
	}
	var body struct {
		Requests []struct {
			AddSheet struct {
				Properties map[string]any `json:"properties"`
			} `json:"addSheet"`
		} `json:"requests"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	properties := body.Requests[0].AddSheet.Properties
	title := fmt.Sprint(properties["title"])
	for _, known := range fake.titles {
		if strings.EqualFold(known, title) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"Invalid requests[0].addSheet: A sheet with the name \"%s\" already exists. Please enter another name."}}`, title)
			return
		}
	}
	if properties["index"] == 99.0 {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"Invalid requests[0].addSheet: index is too high"}}`))
		return
	}
	properties["sheetId"] = len(fake.titles)
	fake.titles = append(fake.titles, title)
	_ = json.NewEncoder(w).Encode(map[string]any{"spreadsheetId": "doc-1", "replies": []any{map[string]any{"addSheet": map[string]any{"properties": properties}}}})
}

// A workflow that adds the tab of the month on every run stopped from the second run on,
// where n8n's goes on without the item.
func TestSheetsAddsNoTabThatIsThereAlready(t *testing.T) {
	run := func(fake *fakeTabs, tolerate bool, parameters map[string]any, items ...map[string]any) ([]workflow.Item, []string, error) {
		server := httptest.NewServer(fake)
		t.Cleanup(server.Close)
		t.Cleanup(nodes.SetGoogleSheetsAPIRootForTest(server.URL + "/v4"))
		parsed, _ := url.Parse(server.URL)
		var said []string
		request := engine.Request{
			TolerateItemFailures: tolerate,
			Credentials:          googleCreds{typ: nodes.GoogleSheetsCredentialType, host: httptestHost(server.URL)},
			Events: func(event engine.NodeEvent) {
				var detail engine.ConsoleDetail
				if event.Name == engine.ConsoleEventName && json.Unmarshal(event.Detail, &detail) == nil {
					for _, line := range detail.Lines {
						said = append(said, line.Text)
					}
				}
			},
		}
		parameters["operation"], parameters["documentId"] = "create", sheetsLocator("id", "doc-1")
		output, err := nodes.NewGoogleSheetsExecutor(sheetsPolicy(t, parsed.Host)).
			Execute(context.Background(), structureIR(parameters), workflow.NodeInput{"main": sheetItems(items...)}, request)
		if err != nil {
			return nil, said, err
		}
		return output[0], said, nil
	}
	month := func() map[string]any { return map[string]any{"title": sheetsExpr("{{ $json.month }}")} }

	t.Run("the other items get theirs", func(t *testing.T) {
		fake := &fakeTabs{titles: []string{"Sheet1", "Januari"}}
		output, said, err := run(fake, false, month(), map[string]any{"month": "Januari"}, map[string]any{"month": "Februari"}, map[string]any{"month": "Februari"})
		if err != nil {
			t.Fatal(err)
		}
		wantJSON(t, "tabs", fake.titles, []any{"Sheet1", "Januari", "Februari"})
		wantJSON(t, "output", jsonOf(output), []any{map[string]any{"title": "Februari", "sheetId": 2}})
		if output[0].Paired.ItemIndex != 1 {
			t.Errorf("the new tab is paired with item %d, want the one that named it", output[0].Paired.ItemIndex)
		}
		if len(said) != 1 || !strings.Contains(said[0], "Januari") || !strings.Contains(said[0], "Februari") {
			t.Errorf("the run says %q, want the tabs that are there", said)
		}
	})
	t.Run("a new tab takes one call", func(t *testing.T) {
		fake := &fakeTabs{titles: []string{"Sheet1"}}
		if _, _, err := run(fake, false, month(), map[string]any{"month": "Maret"}); err != nil || len(fake.calls) != 1 {
			t.Errorf("calls = %v, error = %v, want the one that adds it", fake.calls, err)
		}
	})
	t.Run("a step that goes on after an error gets the error", func(t *testing.T) {
		var batch *engine.BatchFailure
		_, _, err := run(&fakeTabs{titles: []string{"Januari"}}, true, month(), map[string]any{"month": "Januari"})
		if !errors.As(err, &batch) || !strings.Contains(err.Error(), "already exists") {
			t.Errorf("error = %v, want Google's as the step's failure", err)
		}
	})
	for name, parameters := range map[string]map[string]any{
		"another refusal is an error":            {"title": "April", "options": map[string]any{"index": 99.0}},
		"so is a title that differs by capitals": {"title": "JANUARI"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := run(&fakeTabs{titles: []string{"Januari"}}, false, parameters, map[string]any{})
			if err == nil || !strings.Contains(err.Error(), "addSheet") {
				t.Errorf("error = %v, want what Google said", err)
			}
		})
	}
}

// Append or Update with automatic columns makes the header row where the settings put it,
// as Append does: a sheet that holds only a title so far refused the first rows.
func TestSheetsAppendOrUpdateMakesTheHeaderRowBelowATitle(t *testing.T) {
	params := func(columns map[string]any, header any) map[string]any {
		return sheetsParams("appendOrUpdate", map[string]any{"columns": columns,
			"options": map[string]any{"locationDefine": map[string]any{"values": map[string]any{"headerRow": header, "firstDataRow": "4"}}}})
	}
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5, sheetsRow("Stok toko"))
	auto := columnsParam("autoMapInputData", map[string]any{}, "item")
	setup.run(t, params(auto, "3"), sheetItems(map[string]any{"item": "kopi", "sisa": 4.0}, map[string]any{"item": "teh", "sisa": 9.0}))
	setup.run(t, params(auto, "3"), sheetItems(map[string]any{"item": "teh", "sisa": 8.0}))
	expectGrid(t, setup, sheetsRow("Stok toko"), sheetsRow(), sheetsRow("item", "sisa"), sheetsRow("kopi", 4.0), sheetsRow("teh", 8.0))

	// Columns mapped by hand name a column each, and there is none.
	setup = newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5, sheetsRow("Stok toko"))
	byHand := columnsParam("defineBelow", map[string]any{"item": "kopi"}, "item")
	if _, err := setup.runErr(params(byHand, 3.0), nil); err == nil || !strings.Contains(err.Error(), "row 3") {
		t.Errorf("error = %v, want the empty header row named", err)
	}
}

// A browser signed in to several accounts gives links that say which one. Such a link was
// "not a spreadsheet link", and the form marked it.
func TestSheetsTakesTheLinksThatBrowsersGive(t *testing.T) {
	definition, _ := sheetsRegistry(t).Get(nodes.GoogleSheetsNodeType, workflow.V(1))
	var pattern *regexp.Regexp
	for _, parameter := range definition.Parameters {
		for _, mode := range parameter.Modes {
			if parameter.Key == "documentId" && mode.Name == "url" {
				pattern = regexp.MustCompile(mode.Pattern)
			}
		}
	}
	for _, link := range []string{
		"https://docs.google.com/spreadsheets/u/0/d/doc-1/edit#gid=7",
		"https://docs.google.com/spreadsheets/u/12/d/doc-1/edit?gid=7#gid=7",
		"https://docs.google.com/spreadsheets/d/doc-1/edit?usp=sharing&gid=7",
	} {
		setup := newSheetsSetup(t)
		setup.peopleTab()
		setup.fake.addTab(7, "Arsip", 5, sheetsRow("order"), sheetsRow("TK-9"))
		output, err := setup.runErr(map[string]any{"operation": "read", "documentId": sheetsLocator("url", link), "sheetName": sheetsLocator("url", link)}, nil)
		if err != nil || len(output) != 1 || output[0].JSON["order"] != "TK-9" {
			t.Errorf("%s gave %v, %v", link, jsonOf(output), err)
		}
		if !pattern.MatchString(link) {
			t.Errorf("the form refuses %s", link)
		}
	}
}

// --- What was right already -----------------------------------------------------

func TestSheetsReadKeepsZeroAndFalseAndNamesWhatHasNoHeading(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5,
		sheetsRow("item", "sisa", "aktif"),
		sheetsRow("kopi", 0.0, false, "rak 3"),
		sheetsRow("teh"),
	)
	wantJSON(t, "rows", jsonOf(setup.run(t, sheetsParams("read", nil), nil)), []any{
		map[string]any{"row_number": 2, "item": "kopi", "sisa": 0, "aktif": false, "col_4": "rak 3"},
		map[string]any{"row_number": 3, "item": "teh", "sisa": "", "aktif": "", "col_4": ""},
	})
}

func TestSheetsFiltersOfWhichOneMayFitGiveARowOnce(t *testing.T) {
	for name, test := range map[string]struct {
		first bool
		want  []any
	}{
		"every match":    {false, []any{"TK-2", "TK-1"}},
		"the first only": {true, []any{"TK-2"}},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newSheetsSetup(t)
			setup.shopTab()
			output := setup.run(t, sheetsParams("read", map[string]any{
				"filtersUI":      sheetsFilters("total", 0.0, "paid", "FALSE", "order", "TK-1"),
				"combineFilters": "OR", "options": map[string]any{"returnFirstMatch": test.first},
			}), nil)
			wantJSON(t, "orders", sheetsOrders(jsonOf(output)), test.want)
		})
	}
}

func TestSheetsReadNamesAHeaderRowThatCannotBe(t *testing.T) {
	for name, test := range map[string]struct {
		header, data any
		want         string
	}{
		"below the last row": {9.0, 10.0, "header row 9"},
		"below the data":     {3.0, 2.0, "first data row 2 comes before the header row 3"},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newSheetsSetup(t)
			setup.shopTab()
			_, err := setup.runErr(sheetsParams("read", map[string]any{"options": map[string]any{"dataLocationOnSheet": map[string]any{"values": map[string]any{
				"rangeDefinition": "specifyRange", "headerRow": test.header, "firstDataRow": test.data,
			}}}}), nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
}

// A title is part of an address: each of these characters would end it or start another
// part of it.
func TestSheetsReachesATabWhoseTitleHoldsAnything(t *testing.T) {
	for _, title := range []string{"Q3/Pesanan", "50% off?", "A#1 & B+C", "Budi's 'toko'!", "注文 – été", "A1:B2", "../Arsip"} {
		t.Run(title, func(t *testing.T) {
			setup := newSheetsSetup(t)
			setup.fake.addTab(4, title, 5, sheetsRow("order", "status"), sheetsRow("TK-1", "baru"))
			sheet := func(extra map[string]any) map[string]any {
				extra["sheetName"] = sheetsLocator("name", title)
				return extra
			}
			columns := columnsParam("defineBelow", map[string]any{"order": sheetsExpr("{{ $json.order }}"), "status": "kirim"}, "order")
			setup.run(t, sheetsParams("appendOrUpdate", sheet(map[string]any{"columns": columns})), sheetItems(map[string]any{"order": "TK-1"}, map[string]any{"order": "TK-2"}))
			output := setup.run(t, sheetsParams("read", sheet(map[string]any{})), nil)
			wantJSON(t, "rows", jsonOf(output), []any{
				map[string]any{"row_number": 2, "order": "TK-1", "status": "kirim"}, map[string]any{"row_number": 3, "order": "TK-2", "status": "kirim"},
			})
			setup.run(t, sheetsParams("clear", sheet(map[string]any{})), nil)
			if rows := setup.fake.snapshot(title); len(rows) != 0 {
				t.Errorf("the sheet holds %v after a clear", rows)
			}
		})
	}
}

func TestSheetsWritesManyRowsAtOnceAndNoneForNone(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 3, sheetsRow("order"))
	params := sheetsParams("append", map[string]any{"columns": columnsParam("defineBelow", map[string]any{"order": sheetsExpr("TK-{{ $json.n }}")})})
	if output := setup.run(t, params, []workflow.Item{}); len(output) != 0 || len(setup.fake.calls) != 0 {
		t.Fatalf("no items gave %v with the calls\n%s", output, setup.fake.callLog())
	}
	items := []map[string]any{}
	for index := range 250 {
		items = append(items, map[string]any{"n": float64(index)})
	}
	output := setup.run(t, params, sheetItems(items...))
	rows := setup.fake.snapshot("Sheet1")
	if len(output) != 250 || len(rows) != 251 || rows[250][0] != "TK-249" {
		t.Errorf("%d items out and %d rows, the last %v", len(output), len(rows), rows[len(rows)-1])
	}
	// The tabs, the values, the rows that the sheet lacks, and the rows.
	if len(setup.fake.calls) != 4 {
		t.Errorf("calls:\n%s\nwant four", setup.fake.callLog())
	}
}

// What the first item holds names the columns of an empty sheet, whatever was mapped, and
// the row number that a read put into it is no column.
func TestSheetsAnEmptySheetTakesItsColumnsFromTheItem(t *testing.T) {
	for _, operation := range []string{"append", "appendOrUpdate"} {
		for _, mode := range []string{"defineBelow", "autoMapInputData"} {
			t.Run(operation+" "+mode, func(t *testing.T) {
				setup := newSheetsSetup(t)
				setup.fake.addTab(0, "Sheet1", 0)
				input := sheetItems(map[string]any{"row_number": 3.0, "item": "kopi", "sisa": 4.0})
				output := setup.run(t, sheetsParams(operation, map[string]any{"columns": columnsParam(mode, map[string]any{"item": "x"}, "item")}), input)
				expectGrid(t, setup, sheetsRow("item", "sisa"), sheetsRow("kopi", 4.0))
				expectJSON(t, output, input[0].JSON)
			})
		}
	}
}

func TestSheetsAppendOrUpdateOptions(t *testing.T) {
	auto := columnsParam("autoMapInputData", map[string]any{}, "item")
	stock := func() *sheetsSetup {
		setup := newSheetsSetup(t)
		setup.fake.addTab(0, "Sheet1", 1, sheetsRow("item", "sisa"), sheetsRow("kopi", 4.0))
		return setup
	}
	items := func() []workflow.Item {
		return sheetItems(map[string]any{"item": "kopi", "sisa": 3.0, "rak": "B"}, map[string]any{"item": "teh", "sisa": 9.0, "rak": "C"})
	}
	t.Run("a field without a column makes one", func(t *testing.T) {
		setup := stock()
		setup.run(t, sheetsParams("appendOrUpdate", map[string]any{"columns": auto}), items())
		expectGrid(t, setup, sheetsRow("item", "sisa", "rak"), sheetsRow("kopi", 3.0, "B"), sheetsRow("teh", 9.0, "C"))
	})
	t.Run("or is left out", func(t *testing.T) {
		setup := stock()
		setup.run(t, sheetsParams("appendOrUpdate", map[string]any{"columns": auto, "options": map[string]any{"handlingExtraData": "ignoreIt"}}), items())
		expectGrid(t, setup, sheetsRow("item", "sisa"), sheetsRow("kopi", 3.0), sheetsRow("teh", 9.0))
	})
	t.Run("or is an error before anything is written", func(t *testing.T) {
		setup := stock()
		_, err := setup.runErr(sheetsParams("appendOrUpdate", map[string]any{"columns": auto, "options": map[string]any{"handlingExtraData": "error"}}), items())
		if err == nil || !strings.Contains(err.Error(), "rak") || len(setup.fake.callsMatching(`^(PUT|POST) `)) != 0 {
			t.Errorf("error = %v, want the field named and no write\n%s", err, setup.fake.callLog())
		}
	})
	t.Run("Google's own append, without making room first", func(t *testing.T) {
		setup := stock()
		setup.run(t, sheetsParams("appendOrUpdate", map[string]any{"columns": auto, "options": map[string]any{"handlingExtraData": "ignoreIt", "useAppend": true}}), items())
		expectGrid(t, setup, sheetsRow("item", "sisa"), sheetsRow("kopi", 3.0), sheetsRow("teh", 9.0))
		if len(setup.fake.callsMatching(`:append$`)) != 1 || len(setup.fake.callsMatching(`doc-1:batchUpdate$`)) != 0 {
			t.Errorf("calls:\n%s\nwant one append and no rows added for it", setup.fake.callLog())
		}
	})
	t.Run("rows above the first data row match nothing", func(t *testing.T) {
		setup := newSheetsSetup(t)
		setup.fake.addTab(0, "Sheet1", 5, sheetsRow("Stok"), sheetsRow(), sheetsRow("item", "sisa"), sheetsRow("kopi", "contoh"), sheetsRow("kopi", 4.0))
		setup.run(t, sheetsParams("appendOrUpdate", map[string]any{
			"columns": columnsParam("defineBelow", map[string]any{"item": "kopi", "sisa": 2.0}, "item"),
			"options": map[string]any{"locationDefine": map[string]any{"values": map[string]any{"headerRow": "3", "firstDataRow": "5"}}},
		}), nil)
		expectGrid(t, setup, sheetsRow("Stok"), sheetsRow(), sheetsRow("item", "sisa"), sheetsRow("kopi", "contoh"), sheetsRow("kopi", 2.0))
	})
}

func TestSheetsUpdateWritesTheCellsThatAreMapped(t *testing.T) {
	// 28 columns, so that the last are AA and AB.
	header, row := []any{"id"}, []any{"7"}
	for index := 1; index < 26; index++ {
		header, row = append(header, fmt.Sprintf("kolom %d", index)), append(row, "-")
	}
	header, row = append(header, `Harga "Rp" [net].1`, "catatan"), append(row, "9", "lama")
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5, header, row)
	setup.fake.tab("Sheet1").colCount = 28
	output := setup.run(t, sheetsParams("update", map[string]any{"columns": columnsParam("defineBelow", map[string]any{
		"id": sheetsExpr("{{ $json.id }}"), `Harga "Rp" [net].1`: map[string]any{"jumlah": 5.0}, "kolom 1": sheetsExpr("{{ $json.none }}"), "kolom 2": "",
	}, "id")}), sheetItems(map[string]any{"id": "7"}))
	// What has no value empties its cell; what isn't mapped stays.
	wantJSON(t, "cells sent", setup.fake.callsMatching(`values:batchUpdate$`)[0].Body["data"], []any{
		map[string]any{"range": "'Sheet1'!B2", "values": []any{[]any{""}}},
		map[string]any{"range": "'Sheet1'!C2", "values": []any{[]any{""}}},
		map[string]any{"range": "'Sheet1'!AA2", "values": []any{[]any{`{"jumlah":5}`}}},
	})
	if kept := setup.fake.snapshot("Sheet1")[1][27]; kept != "lama" {
		t.Errorf("the cell that isn't mapped holds %v", kept)
	}
	wantJSON(t, "output", jsonOf(output), []any{map[string]any{"id": "7", "kolom 1": "", "kolom 2": "", `Harga "Rp" [net].1`: map[string]any{"jumlah": 5}}})
}

func TestSheetsCountsColumnsPastZ(t *testing.T) {
	for letter, want := range map[string][2]float64{"Z": {25, 27}, "AZ": {51, 53}, "zz": {701, 703}, "AAA": {702, 704}} {
		fake := newStructureGoogle(t)
		fake.answer("GET /v4/spreadsheets/doc-1", http.StatusOK, twoTabs)
		fake.answer("POST /v4/spreadsheets/doc-1:batchUpdate", http.StatusOK, `{"replies":[{}]}`)
		fake.answer("POST /v4/spreadsheets/doc-1/values/'Sheet1'!"+map[string]string{"Z": "Z:AA", "AZ": "AZ:BA", "zz": "ZZ:AAA", "AAA": "AAA:AAB"}[letter]+":clear", http.StatusOK, `{}`)
		if _, err := runStructure(t, fake, sheetsParams("delete", map[string]any{"toDelete": "columns", "startIndex": letter, "numberToDelete": 2.0})); err != nil {
			t.Fatal(err)
		}
		wantJSON(t, letter, fake.sent()[1].Body, map[string]any{"requests": []any{map[string]any{"deleteDimension": map[string]any{"range": map[string]any{
			"sheetId": 0, "dimension": "COLUMNS", "startIndex": want[0], "endIndex": want[1],
		}}}}})
		if _, err := runStructure(t, fake, sheetsParams("clear", map[string]any{"clear": "specificColumns", "startIndex": letter, "columnsToDelete": 2.0})); err != nil {
			t.Errorf("clear from %s: %v", letter, err)
		}
	}
}

func TestSheetsDeletesASpreadsheetForEachItem(t *testing.T) {
	fake := newStructureGoogle(t)
	for _, id := range []string{"lama-1", "lama-2", "lama-3"} {
		fake.answer("DELETE /drive/v3/files/"+id, http.StatusNoContent, "")
	}
	output, err := runStructure(t, fake, map[string]any{"resource": "spreadsheet", "operation": "deleteSpreadsheet", "documentId": sheetsLocator("id", sheetsExpr("{{ $json.id }}"))},
		map[string]any{"id": "lama-1"}, map[string]any{"id": "lama-2"}, map[string]any{"id": "lama-3"})
	if err != nil || len(output) != 3 || output[2].Paired.ItemIndex != 2 {
		t.Fatalf("output = %+v, error = %v, want an answer for each", output, err)
	}
	for index, call := range fake.sent() {
		if want := fmt.Sprintf("/drive/v3/files/lama-%d", index+1); call.Path != want {
			t.Errorf("call %d = %s, want %s", index, call.Path, want)
		}
	}
}

// --- The trigger ----------------------------------------------------------------

func TestSheetsTriggerStartsBelowTheHeaderRow(t *testing.T) {
	for name, test := range map[string]struct {
		firstDataRow any
		want         []any
	}{
		"where the settings say":                    {7.0, []any{"c", "d"}},
		"or right below it, when they say above it": {4.0, []any{"b", "c", "d"}},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newTriggerSetup(t)
			tab := setup.fake.addTab(0, "Sheet1", 100, sheetsRow("Pesanan"), sheetsRow(), sheetsRow(), sheetsRow(), sheetsRow("order"))
			node := triggerNode("rowAdded", map[string]any{"dataLocationOnSheet": map[string]any{"values": map[string]any{
				"rangeDefinition": "specifyRange", "headerRow": 5.0, "firstDataRow": test.firstDataRow,
			}}})
			setup.poll(t, node)
			tab.rows = append(tab.rows, sheetsRow("b"), sheetsRow("c"), sheetsRow("d"))
			wantJSON(t, "new orders", sheetsOrders(setup.poll(t, node)), test.want)
		})
	}
}

func TestSheetsTriggerReadsAnEmptyRowThatIsFilledInAsAdded(t *testing.T) {
	for event, want := range map[string][]any{
		"rowUpdate": {},
		"anyUpdate": {map[string]any{"row_number": 3, "change_type": "added", "order": "TK-2"}},
	} {
		t.Run(event, func(t *testing.T) {
			setup := newTriggerSetup(t)
			tab := setup.fake.addTab(0, "Sheet1", 100, sheetsRow("order"), sheetsRow("TK-1"), sheetsRow(""), sheetsRow("TK-3"))
			setup.poll(t, triggerNode(event, nil))
			tab.rows[2] = sheetsRow("TK-2")
			wantJSON(t, "rows", setup.poll(t, triggerNode(event, nil)), want)
		})
	}
}

func TestSheetsTriggerReportsARowThatGetsACellInANewColumn(t *testing.T) {
	setup := newTriggerSetup(t)
	tab := setup.fake.addTab(0, "Sheet1", 100, sheetsRow("order"), sheetsRow("TK-1"), sheetsRow("TK-2"))
	setup.poll(t, triggerNode("anyUpdate", nil))
	tab.rows[0], tab.rows[2] = sheetsRow("order", "kurir"), sheetsRow("TK-2", "JNE")
	wantJSON(t, "rows", setup.poll(t, triggerNode("anyUpdate", nil)), []any{
		map[string]any{"row_number": 3, "change_type": "updated", "order": "TK-2", "kurir": "JNE"},
	})
}

// By name, what an item lacks or has as null is left as it is in the sheet, and a column
// without a heading takes nothing.
func TestSheetsAutomaticColumnsLeaveWhatTheItemDoesNotSay(t *testing.T) {
	setup := newSheetsSetup(t)
	setup.fake.addTab(0, "Sheet1", 5, sheetsRow("", "item", "sisa", "rak"), sheetsRow("*", "kopi", 4.0, "B"))
	setup.run(t, sheetsParams("update", map[string]any{"columns": columnsParam("autoMapInputData", map[string]any{}, "item")}),
		sheetItems(map[string]any{"item": "kopi", "sisa": 0.0, "rak": nil}))
	expectGrid(t, setup, sheetsRow("", "item", "sisa", "rak"), sheetsRow("*", "kopi", 0.0, "B"))
}

func TestSheetsReadsAShortColorAndRefusesATextAsATabsNumber(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("POST /v4/spreadsheets/doc-1:batchUpdate", http.StatusOK, `{"replies":[{"addSheet":{"properties":{"sheetId":7}}}]}`)
	if _, err := runStructure(t, fake, map[string]any{"operation": "create", "documentId": sheetsLocator("id", "doc-1"), "options": map[string]any{"tabColor": "f0c"}}); err != nil {
		t.Fatal(err)
	}
	wantJSON(t, "the tab", fake.sent()[0].Body, map[string]any{"requests": []any{map[string]any{"addSheet": map[string]any{
		"properties": map[string]any{"tabColor": map[string]any{"red": 1, "green": 0, "blue": 0.8}},
	}}}})
	for _, value := range []string{"abc", "gid=abc"} {
		_, err := runStructure(t, fake, map[string]any{"operation": "read", "documentId": sheetsLocator("id", "doc-1"), "sheetName": sheetsLocator("id", value)})
		if err == nil || !strings.Contains(err.Error(), "is not a tab id") || len(fake.sent()) != 1 {
			t.Errorf("%s: error = %v, want it refused before a call", value, err)
		}
	}
}

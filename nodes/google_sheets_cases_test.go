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

package nodes_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pgOrders is a small orders table: names that need quoting and encoding, a
// null and a boolean.
func pgOrders(fake *fakePostgREST) {
	fake.table("public", "orders",
		map[string]any{"id": 1.0, "name": "Ada", "total": 12.0, "note": nil, "paid": true},
		map[string]any{"id": 2.0, "name": "Smith, J. (Jr)", "total": 40.0, "note": "rush", "paid": false},
		map[string]any{"id": 3.0, "name": "Zoë 東京", "total": 7.5, "note": "", "paid": true},
		map[string]any{"id": 4.0, "name": `say "hi" \o/`, "total": 99.0, "note": " padded ", "paid": false},
		map[string]any{"id": 5.0, "name": "", "total": 0.0, "note": "empty name", "paid": false},
	)
}

func pgIDs(rows []map[string]any) []float64 {
	ids := make([]float64, 0, len(rows))
	for _, row := range rows {
		id, _ := row["id"].(float64)
		ids = append(ids, id)
	}
	return ids
}

// --- Each operation's request ---------------------------------------------------

// Every operation sends the method, path, query and headers PostgREST
// expects, and nothing more: no bearer token for a secret key, Prefer only on
// a write, no profile header outside a custom schema.
func TestSupabaseOperationsSendWhatPostgRESTExpects(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		method     string
		query      string
		body       any
		ids        []float64
	}{
		{
			name: "create",
			parameters: map[string]any{"operation": "create", "tableId": "orders",
				"fieldsUi": pgFields("name", "Grace", "total", 5.0)},
			method: http.MethodPost, body: map[string]any{"name": "Grace", "total": 5.0}, ids: []float64{100},
		},
		{
			name: "get",
			parameters: map[string]any{"operation": "get", "tableId": "orders",
				"filters": pgConditions(map[string]any{"keyName": "id", "keyValue": "2"})},
			method: http.MethodGet, query: "and=%28id.eq.2%29", ids: []float64{2},
		},
		{
			name:       "get many",
			parameters: map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "limit": 2.0},
			method:     http.MethodGet, query: "limit=2", ids: []float64{1, 2},
		},
		{
			name: "update",
			parameters: map[string]any{"operation": "update", "tableId": "orders",
				"filters":  pgConditions(map[string]any{"keyName": "total", "condition": "gte", "keyValue": "40"}),
				"fieldsUi": pgFields("note", "checked")},
			method: http.MethodPatch, query: "or=%28total.gte.40%29", body: map[string]any{"note": "checked"}, ids: []float64{2, 4},
		},
		{
			name: "delete",
			parameters: map[string]any{"operation": "delete", "tableId": "orders",
				"filters": pgConditions(map[string]any{"keyName": "paid", "condition": "is", "keyValue": "true"})},
			method: http.MethodDelete, query: "or=%28paid.is.true%29", ids: []float64{1, 3},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakePostgREST(t)
			pgOrders(fake)
			items, err := runSupabase(t, fake, test.parameters)
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			calls := fake.received()
			if len(calls) != 1 {
				t.Fatalf("%d calls, want 1: %+v", len(calls), calls)
			}
			call := calls[0]
			if call.Method != test.method || call.Path != "/rest/v1/orders" || call.RawQuery != test.query {
				t.Errorf("request = %s %s?%s, want %s /rest/v1/orders?%s", call.Method, call.Path, call.RawQuery, test.method, test.query)
			}
			if !reflect.DeepEqual(call.Body, test.body) {
				t.Errorf("body = %#v, want %#v", call.Body, test.body)
			}
			header := call.Header
			if header.Get("apikey") != pgKey || header.Get("Authorization") != "" || header.Get("Accept") != "application/json" {
				t.Errorf("apikey %q, Authorization %q, Accept %q: want the secret key in apikey alone and JSON", header.Get("apikey"), header.Get("Authorization"), header.Get("Accept"))
			}
			wantPrefer, wantType := "", ""
			if test.method != http.MethodGet {
				wantPrefer = "return=representation"
			}
			if test.body != nil {
				wantType = "application/json"
			}
			if header.Get("Prefer") != wantPrefer || header.Get("Content-Type") != wantType {
				t.Errorf("Prefer %q, Content-Type %q, want %q and %q", header.Get("Prefer"), header.Get("Content-Type"), wantPrefer, wantType)
			}
			if header.Get("Accept-Profile") != "" || header.Get("Content-Profile") != "" {
				t.Errorf("a profile header was sent without a custom schema: %v", header)
			}
			if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, test.ids) {
				t.Errorf("output ids = %v, want %v", got, test.ids)
			}
		})
	}
}

// Writes change the table: an update writes the columns to every matched row
// and outputs them as they are now, a delete removes the matched rows and
// outputs what it removed.
func TestSupabaseWritesChangeTheRowsTheFilterMatches(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	pgOrders(fake)
	items, err := runSupabase(t, fake, map[string]any{"operation": "update", "tableId": "orders", "matchType": "allFilters",
		"filters": pgConditions(
			map[string]any{"keyName": "paid", "condition": "is", "keyValue": "false"},
			map[string]any{"keyName": "total", "condition": "lt", "keyValue": "50"},
		),
		"fieldsUi": pgFields("note", "chased", "paid", true)})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got := pgJSON(items); len(got) != 2 || got[0]["note"] != "chased" || got[0]["paid"] != true || got[0]["name"] != "Smith, J. (Jr)" {
		t.Errorf("update output = %v, want rows 2 and 5 as updated", got)
	}
	if call := fake.received()[0]; call.RawQuery != "and=%28paid.is.false%2Ctotal.lt.50%29" {
		t.Errorf("query = %s", call.RawQuery)
	}
	for _, row := range fake.rows("public", "orders") {
		updated := row["id"] == 2.0 || row["id"] == 5.0
		if updated != (row["note"] == "chased") {
			t.Errorf("row %v: updated = %v", row["id"], !updated)
		}
	}

	items, err = runSupabase(t, fake, map[string]any{"operation": "delete", "tableId": "orders",
		"filters": pgConditions(map[string]any{"keyName": "note", "condition": "eq", "keyValue": "chased"})})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, []float64{2, 5}) {
		t.Errorf("deleted = %v, want [2 5]", got)
	}
	if left := pgIDs(fake.rows("public", "orders")); !reflect.DeepEqual(left, []float64{1, 3, 4}) {
		t.Errorf("rows left = %v, want [1 3 4]", left)
	}
}

// A legacy service_role key is a JWT, which goes in apikey and as the bearer
// token.
func TestSupabaseSendsALegacyKeyAsTheBearerTokenToo(t *testing.T) {
	t.Parallel()
	const legacy = "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoic2VydmljZV9yb2xlIn0.c2lnbmF0dXJlX3Jvd3M"
	fake := newFakePostgREST(t)
	pgOrders(fake)
	fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
		pgAnswer(w, http.StatusOK, nil)
		return true
	}
	_, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none"},
		func(run *pgRun) { run.request = engine.Request{Credentials: pgCredentials(fake.URL, legacy)} })
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	header := fake.received()[0].Header
	if header.Get("apikey") != legacy || header.Get("Authorization") != "Bearer "+legacy {
		t.Errorf("apikey %q, Authorization %q, want the JWT in both", header.Get("apikey"), header.Get("Authorization"))
	}
}

// --- Rows to send --------------------------------------------------------------

// Auto-map sends each item's fields, less the ignored ones (a list with
// spaces and empty entries), one request per item, each output paired to
// its input.
func TestSupabaseAutoMapsEachItemToColumns(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.table("public", "people")
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"name": "Ada", "age": 36.0, "tags": []any{"math"}, "skip": "x", "other": 1.0}, Paired: &workflow.PairedItem{SourceNodeID: "src", RunIndex: 0}},
		{JSON: map[string]any{"name": "Grace", "meta": map[string]any{"navy": true}}, Paired: &workflow.PairedItem{SourceNodeID: "src", RunIndex: 1}},
	}}
	items, err := runSupabase(t, fake, map[string]any{"operation": "create", "tableId": "people", "dataToSend": "autoMapInputData",
		"inputsToIgnore": " skip ,, other ,"}, func(run *pgRun) { run.input = input })
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if len(calls) != 2 {
		t.Fatalf("%d calls, want one per item", len(calls))
	}
	for index, want := range []any{
		map[string]any{"name": "Ada", "age": 36.0, "tags": []any{"math"}},
		map[string]any{"name": "Grace", "meta": map[string]any{"navy": true}},
	} {
		if !reflect.DeepEqual(calls[index].Body, want) {
			t.Errorf("call %d body = %#v, want %#v", index, calls[index].Body, want)
		}
	}
	if len(items) != 2 || items[0].JSON["name"] != "Ada" || items[1].Paired == nil || items[1].Paired.RunIndex != 1 {
		t.Errorf("output = %#v, want two created rows paired to their inputs", items)
	}
	if len(fake.rows("public", "people")) != 2 {
		t.Error("the rows were not inserted")
	}
}

// Define below sends the columns written out, each value with its type, the
// last of a column written twice winning; a column with no name is refused.
func TestSupabaseDefinesColumnsBelow(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.table("public", "people")
	_, err := runSupabase(t, fake, map[string]any{"operation": "create", "tableId": "people",
		"fieldsUi": pgFields(" name ", "={{ $json.name }}", "tags", []any{"a"}, "age", 1.0, "age", 2.0)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if body := fake.received()[0].Body; !reflect.DeepEqual(body, map[string]any{"name": "Ada", "tags": []any{"a"}, "age": 2.0}) {
		t.Errorf("body = %#v", body)
	}

	_, err = runSupabase(t, fake, map[string]any{"operation": "create", "tableId": "people", "fieldsUi": pgFields(" ", "x")})
	if err == nil || !strings.Contains(err.Error(), "field 1 of Fields to send names no column") {
		t.Errorf("error = %v, want the nameless column refused", err)
	}
}

// An update with nothing to write is refused before any request: auto-map of
// an item whose every field is ignored, or no fields written out.
func TestSupabaseRefusesAnUpdateWithNothingToWrite(t *testing.T) {
	t.Parallel()
	filter := pgConditions(map[string]any{"keyName": "id", "condition": "eq", "keyValue": "1"})
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"auto-map all ignored": {map[string]any{"dataToSend": "autoMapInputData", "inputsToIgnore": "name"}, "nothing to update"},
		"no fields":            {map[string]any{}, "Fields to send is empty"},
		"unknown mode":         {map[string]any{"dataToSend": "raw"}, `dataToSend "raw" is not supported`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := newFakePostgREST(t)
			pgOrders(fake)
			test.parameters["operation"], test.parameters["tableId"], test.parameters["filters"] = "update", "orders", filter
			_, err := runSupabase(t, fake, test.parameters)
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), `could not update rows in table "orders"`) {
				t.Errorf("error = %v, want %q naming the operation and table", err, test.want)
			}
			if calls := fake.received(); len(calls) != 0 {
				t.Errorf("Supabase was called: %+v", calls)
			}
		})
	}
}

// --- Filters -------------------------------------------------------------------

// A built filter's values arrive as written whatever they hold: reserved
// characters, quotes and backslashes, non-ASCII text, an empty value, space
// at the ends. Each finds exactly its own row in a stand-in that reads the
// filter by PostgREST's grammar, and the wire form is pinned.
func TestSupabaseEncodesFilterValuesSoTheyArriveAsWritten(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		column, condition, value string
		query                    string
		ids                      []float64
	}{
		{"name", "eq", "Smith, J. (Jr)", `or=%28name.eq.%22Smith%2C%20J.%20%28Jr%29%22%29`, []float64{2}},
		{"name", "eq", `say "hi" \o/`, `or=%28name.eq.%22say%20%5C%22hi%5C%22%20%5C%5Co%2F%22%29`, []float64{4}},
		{"name", "eq", "Zoë 東京", `or=%28name.eq.Zo%C3%AB%20%E6%9D%B1%E4%BA%AC%29`, []float64{3}},
		{"name", "eq", "", `or=%28name.eq.%22%22%29`, []float64{5}},
		{"note", "eq", " padded ", `or=%28note.eq.%22%20padded%20%22%29`, []float64{4}},
		{"note", "is", "", `or=%28note.is.null%29`, []float64{1}},
		{"note", "is", "NOT_NULL", `or=%28note.is.not_null%29`, []float64{2, 3, 4, 5}},
		{"name", "ilike", "%SMITH%", `or=%28name.ilike.%25SMITH%25%29`, []float64{2}},
		{"name", "like", "Zo*", `or=%28name.like.Zo%2A%29`, []float64{3}},
		{"name", "neq", "Ada", `or=%28name.neq.Ada%29`, []float64{2, 3, 4, 5}},
		{"total", "gt", "12", `or=%28total.gt.12%29`, []float64{2, 4}},
		{"total", "lte", "7.5", `or=%28total.lte.%227.5%22%29`, []float64{3, 5}},
	} {
		t.Run(test.condition+" "+test.value, func(t *testing.T) {
			t.Parallel()
			fake := newFakePostgREST(t)
			pgOrders(fake)
			items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "returnAll": true,
				"filters": pgConditions(map[string]any{"keyName": test.column, "condition": test.condition, "keyValue": test.value})})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if call := fake.received()[0]; call.RawQuery != test.query+"&limit=1000" {
				t.Errorf("query = %s, want %s&limit=1000", call.RawQuery, test.query)
			}
			if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, test.ids) {
				t.Errorf("rows = %v, want %v", got, test.ids)
			}
		})
	}
}

// A column whose name PostgREST would read as structure is quoted too.
func TestSupabaseQuotesAColumnNameThatNeedsIt(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.table("public", "people",
		map[string]any{"id": 1.0, "first name": "Ada", "a.b": "x"},
		map[string]any{"id": 2.0, "first name": "Grace", "a.b": "y"})
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "people", "matchType": "allFilters",
		"filters": pgConditions(
			map[string]any{"keyName": "first name", "condition": "eq", "keyValue": "Grace"},
			map[string]any{"keyName": "a.b", "condition": "eq", "keyValue": "y"},
		)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if call := fake.received()[0]; call.RawQuery != "and=%28first%20name.eq.Grace%2C%22a.b%22.eq.y%29&limit=50" {
		t.Errorf("query = %s", call.RawQuery)
	}
	if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, []float64{2}) {
		t.Errorf("rows = %v, want [2]", got)
	}
}

// Any matches a row meeting one condition, all a row meeting every one.
func TestSupabaseMatchesAnyOrAllConditions(t *testing.T) {
	t.Parallel()
	conditions := pgConditions(
		map[string]any{"keyName": "paid", "condition": "is", "keyValue": "true"},
		map[string]any{"keyName": "total", "condition": "gte", "keyValue": "10"},
	)
	for matchType, want := range map[string][]float64{"anyFilter": {1, 2, 3, 4}, "allFilters": {1}, "": {1, 2, 3, 4}} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		parameters := map[string]any{"operation": "getAll", "tableId": "orders", "returnAll": true, "filters": conditions}
		if matchType != "" {
			parameters["matchType"] = matchType
		}
		items, err := runSupabase(t, fake, parameters)
		if err != nil {
			t.Fatalf("%s: %v", matchType, err)
		}
		if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: rows = %v, want %v", matchType, got, want)
		}
	}
}

// Full text sends the chosen search function as the operator.
func TestSupabaseSearchesFullTextWithTheChosenFunction(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	pgOrders(fake)
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders",
		"filters": pgConditions(map[string]any{"keyName": "note", "condition": "fullText", "searchFunction": "wfts", "keyValue": "empty name"})})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if call := fake.received()[0]; call.RawQuery != "or=%28note.wfts.empty%20name%29&limit=50" {
		t.Errorf("query = %s", call.RawQuery)
	}
	if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, []float64{5}) {
		t.Errorf("rows = %v, want [5]", got)
	}
}

// What a built filter cannot send is refused before any request.
func TestSupabaseRefusesABuiltFilterItCannotSend(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		operation string
		row       map[string]any
		want      string
	}{
		{"getAll", map[string]any{"keyName": "name", "condition": "between", "keyValue": "x"}, `condition 1 is "between"`},
		{"getAll", map[string]any{"keyName": "name", "keyValue": "x"}, "condition 1 has no condition"},
		{"getAll", map[string]any{"keyName": "name", "condition": "fullText", "keyValue": "x"}, "is Full-Text but has no search function"},
		{"getAll", map[string]any{"keyName": "name", "condition": "fullText", "searchFunction": "soundex", "keyValue": "x"}, `"soundex"`},
		{"getAll", map[string]any{"keyName": "note", "condition": "is", "keyValue": "nothing"}, "which takes null, not_null"},
		{"getAll", map[string]any{"keyName": " ", "condition": "eq", "keyValue": "x"}, "condition 1 names no column"},
		{"get", map[string]any{"keyName": "id", "condition": "gt", "keyValue": "1"}, "Get matches each column with equals (eq) only"},
		{"get", map[string]any{"keyName": "", "keyValue": "1"}, "condition 1 names no column"},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		_, err := runSupabase(t, fake, map[string]any{"operation": test.operation, "tableId": "orders", "filters": pgConditions(test.row)})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s %v: error = %v, want %q", test.operation, test.row, err, test.want)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("%v: Supabase was called", test.row)
		}
	}
}

// Get without conditions, and an update or delete whose filter chooses no
// row by any column, are refused: the write would change every row.
func TestSupabaseRefusesAWriteThatWouldTouchEveryRow(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"operation": "get"}, "Get needs at least one condition"},
		{map[string]any{"operation": "delete"}, "delete would change every row"},
		{map[string]any{"operation": "delete", "filters": pgConditions()}, "delete would change every row"},
		{map[string]any{"operation": "update", "fieldsUi": pgFields("a", "b")}, "update would change every row"},
		{map[string]any{"operation": "delete", "filterType": "string", "filterString": ""}, "delete would change every row"},
		{map[string]any{"operation": "delete", "filterType": "string", "filterString": "select=id&order=id"}, "delete would change every row"},
		{map[string]any{"operation": "update", "filterType": "string", "filterString": "&&", "fieldsUi": pgFields("a", "b")}, "update would change every row"},
		{map[string]any{"operation": "delete", "filterType": "none"}, `filterType "none" is not one delete takes`},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		test.parameters["tableId"] = "orders"
		_, err := runSupabase(t, fake, test.parameters)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: error = %v, want %q", test.parameters, err, test.want)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("%v: Supabase was called", test.parameters)
		}
		if len(fake.rows("public", "orders")) != 5 {
			t.Errorf("%v: rows changed", test.parameters)
		}
	}
}

// A filter written as query parameters is sent as written, each part's key
// and value encoded; a leading ? and empty parts are dropped.
func TestSupabaseSendsAStringFilter(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	pgOrders(fake)
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "string",
		"filterString": "?paid=is.false&&total=gte.40&select=id,name"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if call := fake.received()[0]; call.RawQuery != "paid=is.false&total=gte.40&select=id%2Cname&limit=50" {
		t.Errorf("query = %s", call.RawQuery)
	}
	if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, []float64{2, 4}) {
		t.Errorf("rows = %v, want [2 4]", got)
	}

	// An update by a string filter writes the matched rows only.
	if _, err := runSupabase(t, fake, map[string]any{"operation": "update", "tableId": "orders", "filterType": "string",
		"filterString": "or=(id.eq.1,id.eq.3)", "fieldsUi": pgFields("note", "s")}); err != nil {
		t.Fatalf("update: %v", err)
	}
	for _, row := range fake.rows("public", "orders") {
		if (row["note"] == "s") != (row["id"] == 1.0 || row["id"] == 3.0) {
			t.Errorf("row %v note = %v", row["id"], row["note"])
		}
	}
}

// $1, $2 and so on are put in as values: inside a logic tree a value with
// reserved characters is quoted, at the top level an & or = is encoded, so
// no value can add a condition or a filter.
func TestSupabaseSubstitutesStringFilterParametersAsValues(t *testing.T) {
	t.Parallel()
	parameters := func(values ...any) map[string]any {
		list := []any{}
		for _, value := range values {
			list = append(list, map[string]any{"value": value})
		}
		return map[string]any{"values": list}
	}
	for _, test := range []struct {
		filter string
		values map[string]any
		query  string
		ids    []float64
	}{
		{"or=(name.eq.$1,name.eq.$2)", parameters("Smith, J. (Jr)", "Ada"),
			"or=%28name.eq.%22Smith%2C%20J.%20%28Jr%29%22%2Cname.eq.Ada%29", []float64{1, 2}},
		{"name=eq.$1", parameters("Ada&total=gte.0"), "name=eq.Ada%26total%3Dgte.0", []float64{}},
		{"name=eq.$1", parameters("Zoë 東京"), "name=eq.Zo%C3%AB%20%E6%9D%B1%E4%BA%AC", []float64{3}},
		{`or=(name.eq."$1",id.eq.$2)`, parameters(`say "hi" \o/`, 1.0), `or=%28name.eq.%22say%20%5C%22hi%5C%22%20%5C%5Co%2F%22%2Cid.eq.1%29`, []float64{1, 4}},
		{"total=gt.$1", parameters(40.0), "total=gt.40", []float64{4}},
		// With no parameters, a $ is text.
		{"name=eq.$1", nil, "name=eq.%241", []float64{}},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "string",
			"filterString": test.filter, "filterStringParameters": test.values})
		if err != nil {
			t.Fatalf("%s: %v", test.filter, err)
		}
		if call := fake.received()[0]; call.RawQuery != test.query+"&limit=50" {
			t.Errorf("%s: query = %s, want %s&limit=50", test.filter, call.RawQuery, test.query)
		}
		if got := pgIDs(pgJSON(items)); !reflect.DeepEqual(got, test.ids) {
			t.Errorf("%s: rows = %v, want %v", test.filter, got, test.ids)
		}
	}
}

// What a string filter cannot send is refused before any request.
func TestSupabaseRefusesAStringFilterItCannotSend(t *testing.T) {
	t.Parallel()
	one := map[string]any{"values": []any{map[string]any{"value": "a"}}}
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"filterString": "name=eq.$2", "filterStringParameters": one}, "uses $2, but 1 parameter(s) are given"},
		{map[string]any{"filterString": "name=eq.$0", "filterStringParameters": one}, "uses $0"},
		{map[string]any{"filterString": "name"}, `part "name" is not a column=operator.value filter`},
		{map[string]any{"filterString": "=eq.1"}, `part "=eq.1"`},
		{map[string]any{"filterString": "name=eq.a&limit=5"}, "sets limit, which Get many sets itself"},
		{map[string]any{"filterString": "offset=5"}, "sets offset"},
		{map[string]any{"filterString": "order=id", "orderBy": "name"}, "sets order and so does Order by"},
	} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		test.parameters["operation"], test.parameters["tableId"], test.parameters["filterType"] = "getAll", "orders", "string"
		_, err := runSupabase(t, fake, test.parameters)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: error = %v, want %q", test.parameters, err, test.want)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("%v: Supabase was called", test.parameters)
		}
	}
}

// --- Get Many's pages ----------------------------------------------------------

// Return All reads a thousand rows a request, by offset, in the order asked
// for, until a page comes back empty.
func TestSupabaseReturnAllReadsEveryPage(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.virtual["events"] = 2500
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none",
		"returnAll": true, "orderBy": "id.desc"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var queries []string
	for _, call := range fake.received() {
		queries = append(queries, call.RawQuery)
	}
	want := []string{
		"limit=1000&order=id.desc",
		"limit=1000&offset=1000&order=id.desc",
		"limit=1000&offset=2000&order=id.desc",
		"limit=1000&offset=2500&order=id.desc",
	}
	if !reflect.DeepEqual(queries, want) {
		t.Errorf("queries = %v, want %v", queries, want)
	}
	if len(items) != 2500 || items[0].JSON["id"] != 2500.0 || items[2499].JSON["id"] != 1.0 {
		t.Errorf("%d rows, first %v, last %v; want 2500 in descending order", len(items), items[0].JSON, items[len(items)-1].JSON)
	}
}

// A project whose max-rows setting answers short pages is read past them, so
// a short page is not taken for the end of the table.
func TestSupabaseReadsPastAProjectsMaxRows(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.virtual["events"] = 1000
	fake.maxRows = 400
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "returnAll": true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 1000 || items[999].JSON["id"] != 1000.0 {
		t.Errorf("%d rows, want all 1000", len(items))
	}
	if calls := fake.received(); len(calls) != 4 || calls[3].RawQuery != "limit=1000&offset=1000" {
		t.Errorf("calls = %+v, want 4 ending with offset 1000", calls)
	}

	// A limit is read past short pages as well, and stops at the limit.
	fake = newFakePostgREST(t)
	fake.virtual["events"] = 1000
	fake.maxRows = 400
	items, err = runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "limit": 900.0})
	if err != nil {
		t.Fatalf("limit: %v", err)
	}
	var queries []string
	for _, call := range fake.received() {
		queries = append(queries, call.RawQuery)
	}
	if len(items) != 900 || !reflect.DeepEqual(queries, []string{"limit=900", "limit=500&offset=400", "limit=100&offset=800"}) {
		t.Errorf("%d rows over %v, want 900 over three requests", len(items), queries)
	}
}

// A limit asks for no more than it needs: one request when the first page
// holds it, a second for the rest when it spans pages, and the 50 n8n reads
// by default.
func TestSupabaseStopsAtTheLimit(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		rows       int
		queries    []string
	}{
		{map[string]any{"limit": 5.0}, 5, []string{"limit=5"}},
		{map[string]any{"limit": "1500"}, 1500, []string{"limit=1000", "limit=500&offset=1000"}},
		{map[string]any{}, 50, []string{"limit=50"}},
		{map[string]any{"returnAll": false, "limit": 3000.0}, 2500, []string{"limit=1000", "limit=1000&offset=1000", "limit=1000&offset=2000", "limit=500&offset=2500"}},
	} {
		fake := newFakePostgREST(t)
		fake.virtual["events"] = 2500
		test.parameters["operation"], test.parameters["tableId"], test.parameters["filterType"] = "getAll", "events", "none"
		items, err := runSupabase(t, fake, test.parameters)
		if err != nil {
			t.Fatalf("%v: %v", test.parameters, err)
		}
		var queries []string
		for _, call := range fake.received() {
			queries = append(queries, call.RawQuery)
		}
		if len(items) != test.rows || !reflect.DeepEqual(queries, test.queries) {
			t.Errorf("%v: %d rows over %v, want %d over %v", test.parameters, len(items), queries, test.rows, test.queries)
		}
	}
}

// A server answering more rows than were asked for does not push a read
// past its limit.
func TestSupabaseKeepsToTheLimitWhateverTheServerAnswers(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
		rows := []map[string]any{}
		for id := 1; id <= 20; id++ {
			rows = append(rows, map[string]any{"id": float64(id)})
		}
		pgAnswer(w, http.StatusOK, rows)
		return true
	}
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "limit": 3.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 3 || len(fake.received()) != 1 {
		t.Errorf("%d rows over %d calls, want 3 over 1", len(items), len(fake.received()))
	}
}

// Return All stops with an error past the bound rather than returning part
// of the table as all of it; a table of exactly the bound is read whole.
func TestSupabaseReturnAllStopsPastTheBound(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.virtual["events"] = 100_000
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "returnAll": true})
	if err != nil || len(items) != 100_000 {
		t.Fatalf("exactly the bound: %d rows, error %v", len(items), err)
	}

	fake = newFakePostgREST(t)
	fake.virtual["events"] = 100_001
	_, err = runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "returnAll": true})
	if err == nil || !strings.Contains(err.Error(), "more than 100000 rows") {
		t.Fatalf("error = %v, want the bound reported", err)
	}
	if calls := fake.received(); len(calls) != 101 || calls[100].RawQuery != "limit=1&offset=100000" {
		t.Errorf("%d calls, last %+v: want the 101st asking for the one row past the bound", len(calls), calls[len(calls)-1].RawQuery)
	}
}

// A server that answers one row at a time cannot hold a read for ever: it
// stops at the page bound.
func TestSupabaseStopsAtThePageBound(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.virtual["events"] = 5000
	fake.maxRows = 1
	_, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "returnAll": true})
	if err == nil || !strings.Contains(err.Error(), "stopped after 1000 requests with 1000 rows read: the project returns at most 1 rows per request") {
		t.Fatalf("error = %v, want the page bound reported", err)
	}
	// The bound's requests, and one for a single row to tell a finished read
	// from an unfinished one.
	if calls := fake.received(); len(calls) != 1001 || calls[1000].RawQuery != "limit=1&offset=1000" {
		t.Errorf("%d calls, want 1001", len(calls))
	}
}

// A limit that is not a whole number from 1 to the bound is refused.
func TestSupabaseRefusesALimitOutOfRange(t *testing.T) {
	t.Parallel()
	for _, limit := range []any{0.0, -3.0, 2.5, "many", 100_001.0} {
		fake := newFakePostgREST(t)
		fake.virtual["events"] = 10
		_, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "events", "filterType": "none", "limit": limit})
		if err == nil || !strings.Contains(err.Error(), "limit") {
			t.Errorf("limit %v: error = %v", limit, err)
		}
		if len(fake.received()) != 0 {
			t.Errorf("limit %v: Supabase was called", limit)
		}
	}
}

// --- Tables and schemas --------------------------------------------------------

// The table name is read for each item; a name with capitals, a space or
// non-ASCII letters is one escaped path segment.
func TestSupabaseReadsTheTableNameForEachItem(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.table("public", "Order Items")
	fake.table("public", "Bestellungen-ü")
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"table": "Order Items", "name": "a"}},
		{JSON: map[string]any{"table": " Bestellungen-ü ", "name": "b"}},
	}}
	_, err := runSupabase(t, fake, map[string]any{"operation": "create", "tableId": "={{ $json.table }}", "dataToSend": "autoMapInputData",
		"inputsToIgnore": "table"}, func(run *pgRun) { run.input = input })
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if len(calls) != 2 || calls[0].Path != "/rest/v1/Order%20Items" || calls[1].Path != "/rest/v1/Bestellungen-%C3%BC" {
		t.Fatalf("calls = %+v", calls)
	}
	if len(fake.rows("public", "Order Items")) != 1 || len(fake.rows("public", "Bestellungen-ü")) != 1 {
		t.Error("each item's row was not written to its own table")
	}
}

// A table name that would leave its path segment is refused before any
// request, whether written or given by an expression.
func TestSupabaseRefusesATableNameThatLeavesItsSegment(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"a/b", "..", ".", "orders?select=*", "orders#x", `a\b`, "a%2Fb", "", "   ", "a\nb", strings.Repeat("t", 64)} {
		fake := newFakePostgREST(t)
		_, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "={{ $json.table }}", "filterType": "none"},
			func(run *pgRun) { run.input = workflow.NodeInput{"main": {{JSON: map[string]any{"table": name}}}} })
		if err == nil || !strings.Contains(err.Error(), "tableId") {
			t.Errorf("%q: error = %v", name, err)
		}
		if len(fake.received()) != 0 {
			t.Errorf("%q: Supabase was called", name)
		}
	}
}

// A custom schema goes in Accept-Profile on a read and Content-Profile on a
// write; one the API does not expose, or none, is explained.
func TestSupabaseWorksInACustomSchema(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	fake.table("sales", "orders", map[string]any{"id": 1.0, "name": "Ada"})
	items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none",
		"useCustomSchema": true, "schema": " sales "})
	if err != nil || len(items) != 1 {
		t.Fatalf("read: %d rows, error %v", len(items), err)
	}
	if _, err := runSupabase(t, fake, map[string]any{"operation": "create", "tableId": "orders", "useCustomSchema": true, "schema": "sales",
		"fieldsUi": pgFields("name", "Grace")}); err != nil {
		t.Fatalf("write: %v", err)
	}
	calls := fake.received()
	read, write := calls[0], calls[len(calls)-1]
	if read.Method != http.MethodGet || read.Header.Get("Accept-Profile") != "sales" || read.Header.Get("Content-Profile") != "" {
		t.Errorf("read %s headers = %v", read.Method, read.Header)
	}
	if write.Method != http.MethodPost || write.Header.Get("Content-Profile") != "sales" || write.Header.Get("Accept-Profile") != "" {
		t.Errorf("write %s headers = %v", write.Method, write.Header)
	}
	if len(fake.rows("sales", "orders")) != 2 {
		t.Error("the row was not written to the sales schema")
	}

	// The schema setting is ignored while Use Custom Schema is off.
	if _, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "schema": "sales"}); err == nil ||
		!strings.Contains(err.Error(), `table "orders" was not found (check the name, capitals included; a table outside the public schema needs Use custom schema)`) {
		t.Errorf("schema without the switch: error = %v", err)
	}

	_, err = runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "useCustomSchema": true, "schema": "secret"})
	if err == nil || !strings.Contains(err.Error(), `schema "secret" is not one the project's API exposes`) || !strings.Contains(err.Error(), "Only the following schemas are exposed") {
		t.Errorf("unexposed schema: error = %v", err)
	}

	before := len(fake.received())
	_, err = runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "useCustomSchema": true, "schema": " "})
	if err == nil || !strings.Contains(err.Error(), "no schema is named") || len(fake.received()) != before {
		t.Errorf("empty schema: error = %v", err)
	}
}

// --- Refusals ------------------------------------------------------------------

// PostgREST's refusals come back as one readable error naming the node, the
// operation and the table, with PostgREST's code, message, details and hint;
// the key never appears in it, even when the answer echoes it.
func TestSupabaseExplainsPostgRESTsRefusals(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		answer     func(w http.ResponseWriter)
		parameters map[string]any
		want       []string
	}{
		{
			name: "unknown table", parameters: map[string]any{"tableId": "nope"},
			want: []string{`node "Supabase": table "nope" was not found (check the name, capitals included; a table outside the public schema needs Use custom schema). ` +
				`Supabase said: Could not find the table 'public.nope' in the schema cache`},
		},
		{
			name: "unknown column", parameters: map[string]any{"filters": pgConditions(map[string]any{"keyName": "colour", "condition": "eq", "keyValue": "x"})},
			want: []string{`node "Supabase": could not get rows from table "orders": Supabase answered 400 (42703): column colour does not exist`},
		},
		{
			name: "details and hint",
			answer: func(w http.ResponseWriter) {
				pgError(w, http.StatusConflict, "23505", `duplicate key value violates unique constraint "orders_pkey"`, "Key (id)=(1) already exists.", "Use another id.")
			},
			want: []string{`could not get rows from table "orders": Supabase answered 409 (23505): duplicate key value violates unique constraint "orders_pkey"; Key (id)=(1) already exists.; Use another id.`},
		},
		{
			name: "key refused",
			answer: func(w http.ResponseWriter) {
				pgError(w, http.StatusUnauthorized, "", "Invalid API key "+pgKey, nil, nil)
			},
			want: []string{"Supabase answered 401: the key was refused; check the key in the Supabase credential"},
		},
		{
			name: "row level security",
			answer: func(w http.ResponseWriter) {
				pgError(w, http.StatusForbidden, "42501", `new row violates row-level security policy for table "orders"`, nil, nil)
			},
			want: []string{"Supabase answered 403: permission denied", "A service role or secret key bypasses row level security", "row-level security policy"},
		},
		{
			name: "a missing relation's own code",
			answer: func(w http.ResponseWriter) {
				pgError(w, http.StatusNotFound, "42P01", `relation "public.orders" does not exist`, nil, nil)
			},
			want: []string{`table "orders" was not found`, `relation "public.orders" does not exist`},
		},
		{
			name: "not JSON",
			answer: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, "upstream down")
			},
			want: []string{"Supabase answered 502: upstream down"},
		},
		{
			name: "long detail",
			answer: func(w http.ResponseWriter) {
				pgError(w, http.StatusBadRequest, "PGRST100", strings.Repeat("x", 1000), nil, nil)
			},
			want: []string{"(PGRST100): " + strings.Repeat("x", 400) + "…"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakePostgREST(t)
			pgOrders(fake)
			if test.answer != nil {
				fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
					test.answer(w)
					return true
				}
			}
			parameters := map[string]any{"operation": "getAll", "tableId": "orders"}
			for key, value := range test.parameters {
				parameters[key] = value
			}
			_, err := runSupabase(t, fake, parameters)
			if err == nil {
				t.Fatal("no error")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v\nwant it to hold %q", err, want)
				}
			}
			if strings.Contains(err.Error(), pgKey) {
				t.Errorf("error shows the key: %v", err)
			}
		})
	}
}

// A redirect is not followed: the key goes to the credential's host alone,
// and a write is not turned into a read.
func TestSupabaseFollowsNoRedirect(t *testing.T) {
	t.Parallel()
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		pgAnswer(w, http.StatusOK, nil)
	}))
	t.Cleanup(other.Close)
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		fake := newFakePostgREST(t)
		pgOrders(fake)
		fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
			http.Redirect(w, r, other.URL+r.URL.Path, status)
			return true
		}
		policy := fake.policy(t, strings.TrimPrefix(other.URL, "http://"))
		_, err := runSupabase(t, fake, map[string]any{"operation": "create", "tableId": "orders", "fieldsUi": pgFields("name", "x")},
			func(run *pgRun) { run.policy = &policy })
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("Supabase answered %d, a redirect to %s, which was not followed", status, other.URL)) {
			t.Errorf("%d: error = %v", status, err)
		}
	}
	if elsewhere.Load() != 0 {
		t.Error("a redirect was followed")
	}
}

// The node needs a Supabase credential with a key and a project URL, and
// sends nothing to a host its credential's scope or the egress policy does
// not allow.
func TestSupabaseNeedsACredentialForAnAllowedHost(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	pgOrders(fake)
	scoped := pgCredentials(fake.URL, pgKey)
	credential := scoped["supa"]
	credential.AllowedDomains = []string{"project.supabase.co"}
	scoped["supa"] = credential
	for _, test := range []struct {
		name    string
		request engine.Request
		policy  bool
		want    string
	}{
		{"wrong type", engine.Request{Credentials: chatCredentials{"supa": {Name: "Slack", Type: "slackApi", Fields: map[string]string{"accessToken": "x"}}}}, false, "slackApi"},
		{"no key", engine.Request{Credentials: pgCredentials(fake.URL, " ")}, false, "the Supabase credential has no key"},
		{"host with a path", engine.Request{Credentials: pgCredentials(fake.URL+"/rest/v1", pgKey)}, false, "the Supabase credential's host: the host must be the project URL alone"},
		{"host not a URL", engine.Request{Credentials: pgCredentials("project", pgKey)}, false, "the Supabase credential's host"},
		{"scoped elsewhere", engine.Request{Credentials: scoped}, false, "not allowed for host"},
		{"refused by the policy", engine.Request{Credentials: pgCredentials(fake.URL, pgKey)}, true, `could not get rows from table "orders"`},
	} {
		run := func(run *pgRun) { run.request = test.request }
		options := []func(*pgRun){run}
		if test.policy {
			policy := fake.policy(t)
			policy.AllowedPrivateEndpoints = nil
			options = append(options, func(run *pgRun) { run.policy = &policy })
		}
		_, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none"}, options...)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", test.name, err, test.want)
		}
	}
	if calls := fake.received(); len(calls) != 0 {
		t.Errorf("Supabase was called: %+v", calls)
	}

	ir := pgIR(map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none"})
	ir.Credentials = nil
	_, err := nodes.NewSupabaseExecutor(fake.policy(t)).Execute(context.Background(), ir, oneItem(), engine.Request{Credentials: pgCredentials(fake.URL, pgKey)})
	if err == nil || !strings.Contains(err.Error(), "no supabaseApi credential is attached to it") {
		t.Errorf("no credential attached: error = %v", err)
	}
}

// --- The answer ----------------------------------------------------------------

// A row's numbers come out as ordinary numbers, except an integer a float64
// cannot hold exactly (a bigint id, a numeric past int64), which keeps every
// digit as text. A single object is one row; an empty answer is no rows.
func TestSupabaseKeepsEveryDigitOfALargeInteger(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		body string
		want []map[string]any
	}{
		{`[{"id":9007199254740993,"n":42,"f":1.5,"neg":-9007199254740992,"big":123456789012345678901234567890,"nested":{"x":[1,9007199254740993]}}]`,
			[]map[string]any{{"id": "9007199254740993", "n": 42.0, "f": 1.5, "neg": -9007199254740992.0, "big": "123456789012345678901234567890",
				"nested": map[string]any{"x": []any{1.0, "9007199254740993"}}}}},
		{`{"id":1}`, []map[string]any{{"id": 1.0}}},
		{``, []map[string]any{}},
		{`[]`, []map[string]any{}},
	} {
		fake := newFakePostgREST(t)
		fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, test.body)
			return true
		}
		items, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "limit": 1.0})
		if err != nil {
			t.Fatalf("%s: %v", test.body, err)
		}
		if got := pgJSON(items); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: rows = %#v, want %#v", test.body, got, test.want)
		}
	}
	for _, body := range []string{`"text"`, `[1,2]`, `[{"id":1}] trailing`, `{`} {
		fake := newFakePostgREST(t)
		fake.override = func(w http.ResponseWriter, r *http.Request, call pgCall) bool {
			_, _ = io.WriteString(w, body)
			return true
		}
		_, err := runSupabase(t, fake, map[string]any{"operation": "getAll", "tableId": "orders", "filterType": "none", "limit": 1.0})
		if err == nil || !strings.Contains(err.Error(), "Supabase answered with") {
			t.Errorf("%s: error = %v, want the answer refused", body, err)
		}
	}
}

// An operation the node does not run, or another authentication, fails the
// run by name.
func TestSupabaseRefusesAnOperationItDoesNotRun(t *testing.T) {
	t.Parallel()
	fake := newFakePostgREST(t)
	pgOrders(fake)
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"operation": "upsert"}, "does not implement row: upsert"},
		{map[string]any{"resource": "bucket"}, "does not implement bucket: create"},
		{map[string]any{"authentication": "serviceAccount"}, `authentication "serviceAccount" is not supported`},
	} {
		test.parameters["tableId"] = "orders"
		_, err := runSupabase(t, fake, test.parameters)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: error = %v, want %q", test.parameters, err, test.want)
		}
	}
	if len(fake.received()) != 0 {
		t.Error("Supabase was called")
	}
}

// --- Saving the node -----------------------------------------------------------

// Validate refuses at save time what a run would refuse, for what is written
// as fixed text; an expression settles nothing until it runs.
func TestSupabaseValidatesTheNode(t *testing.T) {
	t.Parallel()
	definition, found := aiRegistry(t).Get(nodes.SupabaseNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Supabase node is not registered")
	}
	eq := pgConditions(map[string]any{"keyName": "id", "condition": "eq", "keyValue": "1"})
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"tableId": "orders"}, ""},
		{map[string]any{}, "tableId is required"},
		{map[string]any{"tableId": "a/b"}, "tableId: the table name \"a/b\" holds a character"},
		{map[string]any{"tableId": "={{ $json.t }}"}, ""},
		{map[string]any{"tableId": "orders", "authentication": "serviceAccount"}, `authentication "serviceAccount" is not supported`},
		{map[string]any{"tableId": "orders", "authentication": "oAuth2"}, "projectRef is required"},
		{map[string]any{"tableId": "orders", "authentication": "oAuth2", "projectRef": "evil.example"}, "not a Supabase project reference"},
		{map[string]any{"tableId": "orders", "authentication": "oAuth2", "projectRef": "abcdefghijklmnopqrst"}, ""},
		{map[string]any{"tableId": "orders", "resource": "bucket"}, `resource "bucket" is not supported`},
		{map[string]any{"tableId": "orders", "operation": "upsert"}, `operation "upsert" is not one of the row resource's`},
		{map[string]any{"tableId": "orders", "operation": "={{ $json.op }}"}, ""},
		{map[string]any{"tableId": "orders", "useCustomSchema": true, "schema": ""}, "schema is empty"},
		{map[string]any{"tableId": "orders", "useCustomSchema": true, "schema": " "}, "schema is empty"},
		{map[string]any{"tableId": "orders", "useCustomSchema": true, "schema": "sales"}, ""},
		{map[string]any{"tableId": "orders", "useCustomSchema": false, "schema": ""}, ""},
		{map[string]any{"tableId": "orders", "operation": "get"}, "add at least one condition"},
		{map[string]any{"tableId": "orders", "operation": "get", "filters": "={{ $json.f }}"}, ""},
		{map[string]any{"tableId": "orders", "operation": "get", "filters": pgConditions()}, "add at least one condition"},
		{map[string]any{"tableId": "orders", "operation": "get", "filters": pgConditions(map[string]any{"keyName": "id", "condition": "gt", "keyValue": "1"})}, "equals (eq) only"},
		{map[string]any{"tableId": "orders", "operation": "get", "filters": eq}, ""},
		{map[string]any{"tableId": "orders", "operation": "delete", "filters": pgConditions()}, "add at least one condition"},
		{map[string]any{"tableId": "orders", "operation": "delete", "filters": eq}, ""},
		{map[string]any{"tableId": "orders", "operation": "delete", "filterType": "none"}, `filterType "none" is not one delete takes`},
		{map[string]any{"tableId": "orders", "operation": "getAll", "filterType": "none"}, ""},
		{map[string]any{"tableId": "orders", "operation": "getAll", "filters": pgConditions()}, ""},
		{map[string]any{"tableId": "orders", "operation": "delete", "filterType": "string", "filterString": " "}, "filterString is empty"},
		{map[string]any{"tableId": "orders", "operation": "update", "filterType": "string", "filterString": "id=eq.1"}, ""},
		{map[string]any{"tableId": "orders", "operation": "getAll", "filterType": "string"}, ""},
		{map[string]any{"tableId": "orders", "operation": "getAll", "matchType": "someFilters"}, `matchType "someFilters" is not supported`},
		{map[string]any{"tableId": "orders", "operation": "getAll", "filters": pgConditions(map[string]any{"keyName": "a", "condition": "between"})}, `"between"`},
		{map[string]any{"tableId": "orders", "operation": "getAll", "filters": pgConditions(map[string]any{"keyName": "a", "condition": "fullText", "searchFunction": "x"})}, `"x"`},
		{map[string]any{"tableId": "orders", "operation": "getAll", "filters": pgConditions(map[string]any{"keyName": "a", "condition": "is", "keyValue": "maybe"})}, "which takes null"},
		{map[string]any{"tableId": "orders", "operation": "getAll", "filters": pgConditions(map[string]any{"keyName": "a", "condition": "is", "keyValue": "={{ $json.v }}"})}, ""},
		{map[string]any{"tableId": "orders", "operation": "getAll", "filters": pgConditions(map[string]any{"keyName": "", "condition": "eq"})}, "names no column"},
		{map[string]any{"tableId": "orders", "operation": "getAll", "limit": 0.0}, "limit must be a whole number between 1 and 100000"},
		{map[string]any{"tableId": "orders", "operation": "getAll", "limit": 0.0, "returnAll": true}, ""},
		{map[string]any{"tableId": "orders", "operation": "create", "dataToSend": "raw"}, `dataToSend "raw" is not supported`},
		{map[string]any{"tableId": "orders", "operation": "create", "fieldsUi": pgFields("", "x")}, "field 1 names no column"},
		{map[string]any{"tableId": "orders", "operation": "update", "filters": eq, "dataToSend": "autoMapInputData"}, ""},
	} {
		err := definition.Validate(workflow.Node{Type: nodes.SupabaseNodeType, Parameters: test.parameters})
		switch {
		case test.want == "" && err != nil:
			t.Errorf("%v: Validate() = %v", test.parameters, err)
		case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
			t.Errorf("%v: Validate() = %v, want %q", test.parameters, err, test.want)
		}
	}
}

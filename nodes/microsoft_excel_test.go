package nodes_test

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Excel node against the same stand-in Graph as the Outlook node.

func excelCredential(fake *fakeGraph, fields map[string]string, domains ...string) engine.CredentialResolver {
	if fields == nil {
		fields = map[string]string{"access_token": outlookToken}
	}
	if domains == nil {
		domains = []string{httptestHost(fake.server.URL)}
	}
	return chatCredentials{"cred": engine.Credential{
		Name: "Excel", Type: nodes.MicrosoftExcelCredentialType, Fields: fields, AllowedDomains: domains,
	}}
}

func runExcel(t *testing.T, fake *fakeGraph, parameters map[string]any, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	t.Helper()
	if request.Credentials == nil {
		request.Credentials = excelCredential(fake, nil)
	}
	if input == nil {
		input = oneItem()
	}
	executor := nodes.NewMicrosoftExcelExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL+"/v1.0")
	return executor.Execute(context.Background(),
		chatIR(nodes.MicrosoftExcelNodeType, nodes.MicrosoftExcelCredentialType, parameters), input, request)
}

func excelItems(objects ...map[string]any) workflow.NodeInput {
	items := make([]workflow.Item, len(objects))
	for index, object := range objects {
		items[index] = workflow.Item{JSON: object, Paired: &workflow.PairedItem{ItemIndex: index}}
	}
	return workflow.NodeInput{"main": items}
}

func excelJSON(output workflow.NodeOutput) []map[string]any {
	objects := []map[string]any{}
	for _, item := range output[0] {
		objects = append(objects, item.JSON)
	}
	return objects
}

const excelSheet = "/v1.0/me/drive/items/WB1/workbook/worksheets/Sheet1"

// An auto-mapped append reads the header, lays each item out under it, and
// writes the whole batch below the used range in one PATCH.
func TestExcelWorksheetAppendAutoMapsTheBatchBelowTheUsedRange(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodGet {
			return http.StatusOK, map[string]any{"address": "Sheet1!B2:D5", "values": []any{
				[]any{"name", "age", "tags"}, []any{"x", 1, ""}, []any{"y", 2, ""}, []any{"z", 3, ""},
			}}
		}
		return http.StatusOK, map[string]any{"address": "Sheet1!B6:D7", "values": call.Body["values"]}
	})
	output, err := runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "append", "dataMode": "autoMap",
		"workbook": outlookRL("id", "WB1"), "worksheet": outlookRL("id", "Sheet1"),
	}, excelItems(
		map[string]any{"name": "Ada", "age": float64(36), "tags": []any{"a", "b"}, "ignored": true},
		map[string]any{"name": "Bo"},
	), engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET "+excelSheet+"/usedRange", "PATCH "+excelSheet+"/range(address='B6:D7')")
	want := []any{[]any{"Ada", float64(36), `["a","b"]`}, []any{"Bo", nil, nil}}
	if !reflect.DeepEqual(calls[1].Body["values"], want) {
		t.Fatalf("values = %#v, want %#v", calls[1].Body["values"], want)
	}
	got := excelJSON(output)
	if len(got) != 2 || got[0]["name"] != "Ada" || got[1]["name"] != "Bo" || got[1]["age"] != nil {
		t.Fatalf("output = %#v, want a row item for each written row", got)
	}
	if output[0][1].Paired.ItemIndex != 1 {
		t.Fatalf("second row paired with %+v, want the second item", output[0][1].Paired)
	}
}

// Each item's row goes to the sheet that the item names, and is answered in
// its place. An item that names none goes with the first.
func TestExcelWorksheetAppendWritesToTheSheetEachItemNames(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodGet {
			return http.StatusOK, map[string]any{"address": "S!A1:A1", "values": []any{[]any{"name"}}}
		}
		return http.StatusOK, map[string]any{"values": call.Body["values"]}
	})
	output, err := runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "append", "dataMode": "autoMap", "workbook": "WB1", "worksheet": "={{ $json.sheet }}",
	}, excelItems(map[string]any{"sheet": "Sheet1", "name": "a"}, map[string]any{"sheet": "Sheet2", "name": "b"}, map[string]any{"name": "c"}), engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	other := strings.Replace(excelSheet, "Sheet1", "Sheet2", 1)
	checkOutlookCalls(t, calls, "GET "+excelSheet+"/usedRange", "PATCH "+excelSheet+"/range(address='A2:A3')", "GET "+other+"/usedRange", "PATCH "+other+"/range(address='A2:A2')")
	if got := excelJSON(output); !reflect.DeepEqual(got, []map[string]any{{"name": "a"}, {"name": "b"}, {"name": "c"}}) || output[0][1].Paired.ItemIndex != 1 {
		t.Errorf("answered %v, want the rows in the order of the items", got)
	}
}

// A field without a column was dropped without a word: a renamed column left its cells
// empty, and with all of them renamed the step added empty rows.
func TestExcelWorksheetAppendSaysWhatItDoesNotWrite(t *testing.T) {
	t.Parallel()
	fields := func(column string) any {
		return map[string]any{"values": []any{map[string]any{"column": column, "fieldValue": "={{ $json.name }}"}, map[string]any{"column": "city", "fieldValue": "x"}}}
	}
	for name, test := range map[string]struct {
		parameters map[string]any
		wrote      any
		says       string
	}{
		"one field":         {map[string]any{"dataMode": "autoMap"}, []any{[]any{"a", nil}, []any{"b", nil}}, "Not saved, because there is no column with this name: nickname"},
		"a mapped column":   {map[string]any{"fieldsUi": fields("full name")}, []any{[]any{nil, "x"}, []any{nil, "x"}}, "Not saved, because there is no column with this name: full name"},
		"rows of each item": {map[string]any{"dataMode": "raw", "data": `=[["{{ $json.name }}", "x"]]`}, []any{[]any{"a", "x"}}, "writes the rows of the first item only, and the 1 items after it"},
		"rows of them all":  {map[string]any{"dataMode": "raw", "data": `[["c", "d"]]`}, []any{[]any{"c", "d"}}, ""},
		"every field":       {map[string]any{"dataMode": "autoMap"}, nil, "item 2: none of the fields can be saved"},
	} {
		fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
			if call.Method == http.MethodGet {
				return http.StatusOK, map[string]any{"address": "Sheet1!A1:B1", "values": []any{[]any{"name", "city"}}}
			}
			return http.StatusOK, map[string]any{"values": call.Body["values"]}
		})
		said := ""
		request := engine.Request{Events: func(event engine.NodeEvent) { said += string(event.Detail) }}
		parameters := map[string]any{"resource": "worksheet", "operation": "append", "workbook": "WB1", "worksheet": "Sheet1"}
		maps.Copy(parameters, test.parameters)
		second := map[string]any{"name": "b"}
		if test.wrote == nil {
			second = map[string]any{"nick": "b"}
		}
		_, err := runExcel(t, fake, parameters, excelItems(map[string]any{"name": "a", "nickname": "A"}, second), request)
		if err != nil {
			said += err.Error()
		}
		if !strings.Contains(said, test.says) || test.says == "" && said != "" || (err != nil) != (test.wrote == nil) {
			t.Errorf("%s: the run says %q, want %q", name, said, test.says)
		}
		var wrote any
		for _, call := range fake.received() {
			if call.Method == http.MethodPatch {
				wrote = call.Body["values"]
			}
		}
		if !reflect.DeepEqual(wrote, test.wrote) {
			t.Errorf("%s: wrote %v, want %v", name, wrote, test.wrote)
		}
	}
}

// Each item's own column values fill its row, and a column named twice keeps
// the last value.
func TestExcelWorksheetAppendDefinesColumnsPerItem(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodGet {
			return http.StatusOK, map[string]any{"address": "Sheet1!A1:B1", "values": []any{[]any{"id", "status"}}}
		}
		return http.StatusOK, map[string]any{"values": call.Body["values"]}
	})
	fields := func(status string) map[string]any {
		return map[string]any{"values": []any{
			map[string]any{"column": "status", "fieldValue": "draft"},
			map[string]any{"column": "status", "fieldValue": status},
		}}
	}
	_, err := runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "append",
		"workbook": "WB1", "worksheet": "Sheet1",
		"fieldsUi": "={{ $json.fields }}",
	}, excelItems(map[string]any{"fields": fields("open")}, map[string]any{"fields": fields("closed")}), engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET "+excelSheet+"/usedRange", "PATCH "+excelSheet+"/range(address='A2:B3')")
	if want := []any{[]any{nil, "open"}, []any{nil, "closed"}}; !reflect.DeepEqual(calls[1].Body["values"], want) {
		t.Fatalf("values = %#v, want %#v", calls[1].Body["values"], want)
	}
}

// An empty sheet has no header to map to; Raw mode writes from A1 and only
// takes text, in rows of one length.
func TestExcelWorksheetAppendOnAnEmptySheet(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodGet {
			return http.StatusOK, map[string]any{"address": "Sheet1!A1", "values": []any{[]any{""}}}
		}
		return http.StatusOK, map[string]any{"address": "Sheet1!A1:B2", "values": call.Body["values"]}
	})
	base := map[string]any{"resource": "worksheet", "operation": "append", "workbook": "WB1", "worksheet": "Sheet1"}
	with := func(extra map[string]any) map[string]any {
		merged := map[string]any{}
		for key, value := range base {
			merged[key] = value
		}
		for key, value := range extra {
			merged[key] = value
		}
		return merged
	}
	if _, err := runExcel(t, fake, with(map[string]any{"dataMode": "autoMap"}), nil, engine.Request{}); err == nil || !strings.Contains(err.Error(), "Raw mode") {
		t.Fatalf("Execute() error = %v, want the empty sheet pointed to Raw mode", err)
	}
	for _, bad := range []string{`[["a", 1]]`, `[["a", "b"], ["c"]]`, `{"a": "b"}`, `[]`, `[[]]`, `not json`} {
		if _, err := runExcel(t, fake, with(map[string]any{"dataMode": "raw", "data": bad}), nil, engine.Request{}); err == nil {
			t.Errorf("Raw data %s was accepted", bad)
		}
	}
	output, err := runExcel(t, fake, with(map[string]any{"dataMode": "raw", "data": `[["name","age"],["Ada","36"]]`}), nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	last := calls[len(calls)-1]
	if last.Method != http.MethodPatch || last.Path != excelSheet+"/range(address='A1:B2')" {
		t.Fatalf("last call = %s %s, want the rows written from A1", last.Method, last.Path)
	}
	if len(output[0]) != 2 {
		t.Fatalf("output = %#v, want one item for each written row", excelJSON(output))
	}
	// Only the empty-sheet checks and the raw write reached Graph: each bad
	// Data read the used range and stopped before writing.
	for _, call := range calls[:len(calls)-1] {
		if call.Method != http.MethodGet {
			t.Fatalf("a refused append sent %s %s", call.Method, call.Path)
		}
	}
}

// A sheet with one heading and no rows has the used range of an empty sheet,
// A1, and the heading is neither missed nor written over.
func TestExcelWorksheetAppendBelowASingleHeading(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"autoMap", "raw"} {
		fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
			if call.Method == http.MethodGet {
				return http.StatusOK, map[string]any{"address": "Sheet1!A1", "values": []any{[]any{"email"}}}
			}
			return http.StatusOK, map[string]any{"address": "Sheet1!A2", "values": call.Body["values"]}
		})
		_, err := runExcel(t, fake, map[string]any{
			"resource": "worksheet", "operation": "append", "dataMode": mode, "data": `[["a@b.c"]]`, "workbook": "WB1", "worksheet": "Sheet1",
		}, excelItems(map[string]any{"email": "a@b.c"}), engine.Request{})
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", mode, err)
		}
		checkOutlookCalls(t, fake.received(), "GET "+excelSheet+"/usedRange", "PATCH "+excelSheet+"/range(address='A2:A2')")
	}
}

// The append range follows the used range's first column even when the sheet
// name holds a !, and stops at the sheet's last column.
func TestExcelWorksheetAppendRangeEdges(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ used, header, want string }{
		{"'Q1!Sales'!C10:E12", "abc", "PATCH " + excelSheet + "/range(address='C13:E13')"},
		{"Sheet1!XFB1:XFD4", "abc", "PATCH " + excelSheet + "/range(address='XFB5:XFD5')"},
		{"Sheet1!Y1:AA2", "abc", "PATCH " + excelSheet + "/range(address='Y3:AA3')"},
	} {
		fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
			if call.Method == http.MethodGet {
				return http.StatusOK, map[string]any{"address": test.used, "values": []any{[]any{"a", "b", "c"}}}
			}
			return http.StatusOK, map[string]any{"values": call.Body["values"]}
		})
		_, err := runExcel(t, fake, map[string]any{
			"resource": "worksheet", "operation": "append", "dataMode": "autoMap", "workbook": "WB1", "worksheet": "Sheet1",
		}, excelItems(map[string]any{"a": "1"}), engine.Request{})
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", test.used, err)
		}
		calls := fake.received()
		if got := calls[1].Method + " " + calls[1].Path; got != test.want {
			t.Errorf("%s: %s, want %s", test.used, got, test.want)
		}
	}
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		return http.StatusOK, map[string]any{"address": "Sheet1!XFC1:XFD2", "values": []any{[]any{"a", "b", "c"}}}
	})
	_, err := runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "append", "dataMode": "autoMap", "workbook": "WB1", "worksheet": "Sheet1",
	}, excelItems(map[string]any{"a": "1"}), engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "XFD") {
		t.Fatalf("Execute() error = %v, want the last column named", err)
	}
}

// A table append names the columns, then adds every row at the index given.
func TestExcelTableAppendAddsTheRowsAtTheIndex(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if strings.HasSuffix(call.Path, "/columns") {
			return http.StatusOK, map[string]any{"value": []any{map[string]any{"name": "sku"}, map[string]any{"name": "qty"}}}
		}
		return http.StatusCreated, map[string]any{"index": 2, "values": call.Body["values"]}
	})
	output, err := runExcel(t, fake, map[string]any{
		"resource": "table", "operation": "append", "dataMode": "autoMap",
		"workbook": outlookRL("id", "01AB%21CD"), "worksheet": "Sheet 1", "table": "Orders",
		"options": map[string]any{"index": 2},
	}, excelItems(map[string]any{"sku": "A-1", "qty": float64(3)}, map[string]any{"qty": float64(1), "sku": "B-2"}), engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	table := "/v1.0/me/drive/items/01AB!CD/workbook/worksheets/Sheet%201/tables/Orders"
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET "+table+"/columns", "POST "+table+"/rows/add")
	if calls[0].Query.Get("$select") != "name" || calls[0].Query.Get("$top") != "100" {
		t.Fatalf("columns query = %v, want the names a page at a time", calls[0].Query)
	}
	want := map[string]any{"index": float64(2), "values": []any{[]any{"A-1", float64(3)}, []any{"B-2", float64(1)}}}
	if !reflect.DeepEqual(calls[1].Body, want) {
		t.Fatalf("body = %#v, want %#v", calls[1].Body, want)
	}
	if got := excelJSON(output); len(got) != 2 || got[1]["sku"] != "B-2" {
		t.Fatalf("output = %#v, want the added rows by column", got)
	}
}

// Read Rows keys each row by the header row, from the used range or a range
// named, and refuses a range it would not write into the path.
func TestExcelReadRows(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		return http.StatusOK, map[string]any{"address": "Sheet1!A1:B4", "values": []any{
			[]any{"note", ""}, []any{"name", "age"}, []any{"Ada", float64(36)}, []any{"Bo", float64(7)},
		}}
	})
	output, err := runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "readRows", "workbook": "WB1", "worksheet": "Sheet1",
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := excelJSON(output); len(got) != 3 || got[0]["note"] != "name" {
		t.Fatalf("used range output = %#v, want the first row as the header", got)
	}
	output, err = runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "readRows", "workbook": "WB1", "worksheet": "Sheet1",
		"useRange": true, "range": "a1:b4", "keyRow": 1, "dataStartRow": 2,
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := []map[string]any{{"name": "Ada", "age": float64(36)}, {"name": "Bo", "age": float64(7)}}
	if got := excelJSON(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("range output = %#v, want %#v", got, want)
	}
	output, err = runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "readRows", "workbook": "WB1", "worksheet": "Sheet1",
		"options": map[string]any{"rawData": true, "dataProperty": "sheet", "fields": "address"},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0][0].JSON["sheet"] == nil {
		t.Fatalf("raw output = %#v, want Graph's answer under sheet", output[0][0].JSON)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls,
		"GET "+excelSheet+"/usedRange",
		"GET "+excelSheet+"/range(address='A1:B4')",
		"GET "+excelSheet+"/usedRange")
	if calls[2].Query.Get("$select") != "address" || calls[0].Query.Get("$select") != "" {
		t.Fatalf("queries = %v and %v, want $select only with RAW data", calls[0].Query, calls[2].Query)
	}
	for _, bad := range []string{"A:C", "A1')/../x", "A1:B2$", "Sheet1!A1:B2", "A0:B2x"} {
		_, err := runExcel(t, fake, map[string]any{
			"resource": "worksheet", "operation": "readRows", "workbook": "WB1", "worksheet": "Sheet1", "useRange": true, "range": bad,
		}, nil, engine.Request{})
		if err == nil {
			t.Errorf("range %q was accepted", bad)
		}
	}
	if len(fake.received()) != 3 {
		t.Fatal("a refused range reached Graph")
	}
}

// Get Rows pages with $top and $skip to the limit, names the columns, and
// keeps only the columns asked for.
func TestExcelTableGetRowsPagesToTheLimit(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if strings.HasSuffix(call.Path, "/columns") {
			return http.StatusOK, map[string]any{"value": []any{map[string]any{"name": "sku"}, map[string]any{"name": "qty"}}}
		}
		size := 0
		switch call.Query.Get("$top") {
		case "100":
			size = 100
		case "50":
			size = 50
		}
		rows := []any{}
		for index := 0; index < size; index++ {
			rows = append(rows, map[string]any{"index": index, "values": []any{[]any{"S", float64(index)}}})
		}
		return http.StatusOK, map[string]any{"value": rows}
	})
	output, err := runExcel(t, fake, map[string]any{
		"resource": "table", "operation": "getRows", "workbook": "WB1", "worksheet": "Sheet1", "table": "T1",
		"limit": 150, "filters": map[string]any{"column": []any{"qty"}},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	table := excelSheet + "/tables/T1"
	checkOutlookCalls(t, calls, "GET "+table+"/rows", "GET "+table+"/rows", "GET "+table+"/columns")
	if calls[1].Query.Get("$skip") != "100" || calls[1].Query.Get("$top") != "50" || calls[0].Query.Get("$skip") != "" {
		t.Fatalf("pages = %v then %v, want 100 then the 50 left", calls[0].Query, calls[1].Query)
	}
	got := excelJSON(output)
	if len(got) != 150 || !reflect.DeepEqual(got[149], map[string]any{"qty": float64(49)}) {
		t.Fatalf("output has %d rows ending %#v, want 150 with qty alone", len(got), got[len(got)-1])
	}
}

// Return All stops at a short page; RAW data lists Graph's rows as they came.
func TestExcelTableGetRowsReturnAllAndRaw(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		return http.StatusOK, map[string]any{"value": []any{map[string]any{"index": 0, "values": []any{[]any{"a"}}}}}
	})
	output, err := runExcel(t, fake, map[string]any{
		"resource": "table", "operation": "getRows", "workbook": "WB1", "worksheet": "Sheet1", "table": "T1",
		"returnAll": true, "rawData": true, "dataProperty": "rows",
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET "+excelSheet+"/tables/T1/rows")
	rows, _ := output[0][0].JSON["rows"].([]any)
	if len(output[0]) != 1 || len(rows) != 1 {
		t.Fatalf("output = %#v, want one item with Graph's rows", excelJSON(output))
	}
}

// Lookup compares each cell as text, returns the first match unless asked for
// all, and names a column the table lacks.
func TestExcelTableLookup(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if strings.HasSuffix(call.Path, "/columns") {
			return http.StatusOK, map[string]any{"value": []any{map[string]any{"name": "sku"}, map[string]any{"name": "qty"}}}
		}
		return http.StatusOK, map[string]any{"value": []any{
			map[string]any{"values": []any{[]any{"A", float64(3)}}},
			map[string]any{"values": []any{[]any{"B", nil}}},
			map[string]any{"values": []any{[]any{"C", float64(3)}}},
		}}
	})
	base := map[string]any{"resource": "table", "operation": "lookup", "workbook": "WB1", "worksheet": "Sheet1", "table": "T1", "lookupColumn": "qty"}
	run := func(value string, all bool) []map[string]any {
		t.Helper()
		parameters := map[string]any{"lookupValue": value, "options": map[string]any{"returnAllMatches": all}}
		for key, entry := range base {
			parameters[key] = entry
		}
		output, err := runExcel(t, fake, parameters, nil, engine.Request{})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		return excelJSON(output)
	}
	if got := run("3", false); len(got) != 1 || got[0]["sku"] != "A" {
		t.Fatalf("first match = %#v, want row A", got)
	}
	if got := run("3", true); len(got) != 2 || got[1]["sku"] != "C" {
		t.Fatalf("all matches = %#v, want rows A and C", got)
	}
	if got := run("", true); len(got) != 0 {
		t.Fatalf("empty value matched %#v, want no empty cell taken for it", got)
	}
	parameters := map[string]any{"lookupValue": "x"}
	for key, entry := range base {
		parameters[key] = entry
	}
	parameters["lookupColumn"] = "price"
	if _, err := runExcel(t, fake, parameters, nil, engine.Request{}); err == nil || !strings.Contains(err.Error(), `no column named "price"`) {
		t.Fatalf("Execute() error = %v, want the missing column named", err)
	}
}

// The listings and the new sheet go to their paths; IDs are escaped and a
// dot-only ID is refused before any request.
func TestExcelWorkbooksSheetsAndIDs(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodPost {
			return http.StatusCreated, map[string]any{"id": "{S2}", "name": call.Body["name"]}
		}
		return http.StatusOK, map[string]any{"value": []any{map[string]any{"id": "x"}}}
	})
	if _, err := runExcel(t, fake, map[string]any{"resource": "workbook", "operation": "getAll", "filters": map[string]any{"fields": "id,name"}}, nil, engine.Request{}); err != nil {
		t.Fatalf("workbooks: %v", err)
	}
	if _, err := runExcel(t, fake, map[string]any{"resource": "worksheet", "operation": "getAll", "workbook": "a/b", "limit": 5}, nil, engine.Request{}); err != nil {
		t.Fatalf("sheets: %v", err)
	}
	output, err := runExcel(t, fake, map[string]any{"resource": "workbook", "operation": "addWorksheet", "workbook": "WB1", "additionalFields": map[string]any{"name": "Q2"}}, nil, engine.Request{})
	if err != nil || output[0][0].JSON["name"] != "Q2" {
		t.Fatalf("addWorksheet = %v, %v", output, err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls,
		"GET /v1.0/me/drive/root/search(q='.xlsx')",
		"GET /v1.0/me/drive/items/a%2Fb/workbook/worksheets",
		"POST /v1.0/me/drive/items/WB1/workbook/worksheets/add")
	if calls[0].Query.Get("$select") != "id,name" || calls[1].Query.Get("$top") != "5" {
		t.Fatalf("queries = %v, %v", calls[0].Query, calls[1].Query)
	}
	for _, id := range []string{"", "..", "%2E%2E", "  "} {
		if _, err := runExcel(t, fake, map[string]any{"resource": "worksheet", "operation": "getAll", "workbook": id}, nil, engine.Request{}); err == nil {
			t.Errorf("workbook %q was accepted", id)
		}
	}
	if len(fake.received()) != 3 {
		t.Fatal("a refused ID reached Graph")
	}
}

// Every operation but append runs once for each item, with that item's IDs.
func TestExcelResolvesEachItemOnItsOwn(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		return http.StatusOK, map[string]any{"value": []any{map[string]any{"name": "Sheet1"}}}
	})
	output, err := runExcel(t, fake, map[string]any{"resource": "worksheet", "operation": "getAll", "workbook": "={{ $json.book }}"},
		excelItems(map[string]any{"book": "B1"}, map[string]any{"book": "B2"}), engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	checkOutlookCalls(t, fake.received(),
		"GET /v1.0/me/drive/items/B1/workbook/worksheets",
		"GET /v1.0/me/drive/items/B2/workbook/worksheets")
	if len(output[0]) != 2 || output[0][1].Paired.ItemIndex != 1 {
		t.Fatalf("output = %+v, want one sheet for each item, paired", output[0])
	}
}

// The token stays on the credential's hosts, an unconnected credential says
// so, a 403 names the scope workbooks need, and an operation the node does
// not run is refused.
func TestExcelCredentialAndErrors(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		return http.StatusForbidden, map[string]any{"error": map[string]any{"code": "accessDenied", "message": "no " + outlookToken}}
	})
	parameters := map[string]any{"resource": "worksheet", "operation": "getAll", "workbook": "WB1"}
	_, err := runExcel(t, fake, parameters, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "Files.ReadWrite") || strings.Contains(err.Error(), outlookToken) {
		t.Fatalf("Execute() error = %v, want the workbook scope named and the token scrubbed", err)
	}
	_, err = runExcel(t, fake, parameters, nil, engine.Request{Credentials: excelCredential(fake, nil, "graph.microsoft.com")})
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Fatalf("Execute() error = %v, want the host refused", err)
	}
	_, err = runExcel(t, fake, parameters, nil, engine.Request{Credentials: excelCredential(fake, map[string]string{"clientId": "c"})})
	if err == nil || !strings.Contains(err.Error(), "press Connect") {
		t.Fatalf("Execute() error = %v, want the unconnected credential named", err)
	}
	_, err = runExcel(t, fake, map[string]any{"resource": "worksheet", "operation": "delete", "workbook": "WB1"}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "does not implement worksheet: delete") {
		t.Fatalf("Execute() error = %v, want the operation refused", err)
	}
	if calls := fake.received(); len(calls) != 1 {
		t.Fatalf("made %d requests, want only the first to reach Graph", len(calls))
	}
}

// Get Columns names each column, a page at a time to the limit, or hands
// Graph's columns over as they came.
func TestExcelTableGetColumns(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		return http.StatusOK, map[string]any{"value": []any{
			map[string]any{"id": "1", "name": "sku", "index": 0},
			map[string]any{"id": "2", "name": "qty", "index": 1},
		}}
	})
	base := map[string]any{"resource": "table", "operation": "getColumns", "workbook": "WB1", "worksheet": "Sheet1", "table": "T1"}
	output, err := runExcel(t, fake, base, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got, want := excelJSON(output), []map[string]any{{"name": "sku"}, {"name": "qty"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("output = %#v, want %#v", got, want)
	}
	raw := map[string]any{"limit": 2, "rawData": true, "filters": map[string]any{"fields": "id,name"}}
	for key, value := range base {
		raw[key] = value
	}
	output, err = runExcel(t, fake, raw, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	columns, _ := output[0][0].JSON["data"].([]any)
	if len(output[0]) != 1 || len(columns) != 2 {
		t.Fatalf("raw output = %#v, want Graph's columns under data", excelJSON(output))
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET "+excelSheet+"/tables/T1/columns", "GET "+excelSheet+"/tables/T1/columns")
	if calls[0].Query.Get("$select") != "" || calls[1].Query.Get("$select") != "id,name" || calls[1].Query.Get("$top") != "2" {
		t.Fatalf("queries = %v, %v, want $select only with RAW data and the limit as $top", calls[0].Query, calls[1].Query)
	}
}

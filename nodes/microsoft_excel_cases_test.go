package nodes_test

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
)

// What a shop does with its workbooks, each request as Microsoft Graph documents it.

// excelTable answers as a table of columns and rows that pages with $top and $skip.
func excelTable(columns []string, rows [][]any) func(call outlookCall, _ string) (int, any) {
	return func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodPost {
			return http.StatusCreated, map[string]any{"index": len(rows), "values": call.Body["values"]}
		}
		listed := []any{}
		if strings.HasSuffix(call.Path, "/columns") {
			for index, name := range columns {
				listed = append(listed, map[string]any{"id": strconv.Itoa(index + 1), "name": name, "index": index})
			}
		} else {
			for index, row := range rows {
				listed = append(listed, map[string]any{"index": index, "values": []any{row}})
			}
		}
		skip, _ := strconv.Atoi(call.Query.Get("$skip"))
		top, _ := strconv.Atoi(call.Query.Get("$top"))
		from := min(skip, len(listed))
		return http.StatusOK, map[string]any{"value": listed[from:min(from+top, len(listed))]}
	}
}

// Text that Excel reads as a number comes back as one, and the step answers with what the
// sheet now holds, not with what it sent.
func TestExcelAppendAnswersWhatTheSheetHolds(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodGet {
			return http.StatusOK, map[string]any{"address": "'Stok Juni'!A1:C4", "values": []any{
				[]any{"kode", "jumlah", "ket"}, []any{"B1", 3, ""}, []any{"B2", 4, ""}, []any{"B3", 5, ""},
			}}
		}
		return http.StatusOK, map[string]any{"address": "'Stok Juni'!A5:C5", "values": []any{[]any{"B4", 12, ""}}}
	})
	output, err := runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "append", "workbook": "WB1", "worksheet": outlookRL("id", "{A1B2-C3}"),
		"fieldsUi": map[string]any{"values": []any{
			map[string]any{"column": "kode", "fieldValue": "B4"}, map[string]any{"column": "jumlah", "fieldValue": "12"},
		}},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	sheet := "/v1.0/me/drive/items/WB1/workbook/worksheets/%7BA1B2-C3%7D"
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET "+sheet+"/usedRange", "PATCH "+sheet+"/range(address='A5:C5')")
	if want := map[string]any{"values": []any{[]any{"B4", "12", nil}}}; !reflect.DeepEqual(calls[1].Body, want) {
		t.Errorf("body = %v, want %v", calls[1].Body, want)
	}
	if got, want := excelJSON(output), []map[string]any{{"kode": "B4", "jumlah": float64(12), "ket": ""}}; !reflect.DeepEqual(got, want) {
		t.Errorf("output = %v, want %v", got, want)
	}
}

// Raw rows go below the used range from its first column, as wide as they are, through the
// columns of two and three letters.
func TestExcelRawRowsTakeTheirOwnWidth(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		used       string
		cells      int
		rows       int
		want, says string
	}{
		{"S!A1:B2", 2, 2, "A3:B4", ""},
		{"S!A1:B2", 3, 2, "A3:C4", ""},
		{"S!A1:B2", 1, 1, "A3:A3", ""},
		{"S!Z1:Z9", 2, 1, "Z10:AA10", ""},
		{"S!A1:B1", 52, 1, "A2:AZ2", ""},
		{"S!AZ1:BA1", 3, 1, "AZ2:BB2", ""},
		{"S!ZZ1:ZZ1", 6, 1, "ZZ2:AAE2", ""},
		{"S!XFC1:XFD1", 3, 1, "", "XFD"},
		{"S!A1:B1048575", 2, 1, "A1048576:B1048576", ""},
		{"S!A1:B1048575", 2, 2, "", "last row"},
	} {
		fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
			if call.Method == http.MethodGet {
				return http.StatusOK, map[string]any{"address": test.used, "values": []any{[]any{"a", "b"}}}
			}
			return http.StatusOK, map[string]any{"values": call.Body["values"]}
		})
		row := "[" + strings.TrimSuffix(strings.Repeat(`"x",`, test.cells), ",") + "]"
		_, err := runExcel(t, fake, map[string]any{
			"resource": "worksheet", "operation": "append", "dataMode": "raw", "workbook": "WB1", "worksheet": "Sheet1",
			"data": "[" + strings.TrimSuffix(strings.Repeat(row+",", test.rows), ",") + "]",
		}, nil, engine.Request{})
		if test.says != "" {
			if err == nil || !strings.Contains(err.Error(), test.says) || len(fake.received()) != 1 {
				t.Errorf("%s: error = %v, want %q and nothing written", test.used, err, test.says)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: Execute() error = %v", test.used, err)
			continue
		}
		if got, want := fake.received()[1].Path, excelSheet+"/range(address='"+test.want+"')"; got != want {
			t.Errorf("%s: wrote %s, want %s", test.used, got, want)
		}
	}
}

// Rows are read under the header row wherever it stands, and a sheet without rows, or
// without anything, gives no items.
func TestExcelReadRowsFindsTheHeader(t *testing.T) {
	t.Parallel()
	head, first, second := []any{"kode", "jumlah"}, []any{"B1", float64(3)}, []any{"B2", float64(4)}
	one, two := map[string]any{"kode": "B1", "jumlah": float64(3)}, map[string]any{"kode": "B2", "jumlah": float64(4)}
	for name, test := range map[string]struct {
		cells      []any
		parameters map[string]any
		path       string
		want       []map[string]any
	}{
		"a later first row":    {[]any{head, first, second}, map[string]any{"useRange": true, "range": "A1:B3", "dataStartRow": 2}, "/range(address='A1:B3')", []map[string]any{two}},
		"a header at the foot": {[]any{first, second, head}, map[string]any{"useRange": true, "range": "A1:B3", "keyRow": 2, "dataStartRow": 0}, "/range(address='A1:B3')", []map[string]any{one, two}},
		"no range named":       {[]any{first, head, second}, map[string]any{"useRange": true, "range": "", "keyRow": "1", "dataStartRow": "2"}, "/usedRange", []map[string]any{two}},
		"the switch off":       {[]any{head, first}, map[string]any{"useRange": false, "range": "A1:A1", "keyRow": 9, "dataStartRow": 9}, "/usedRange", []map[string]any{one}},
		"a header alone":       {[]any{head}, nil, "/usedRange", []map[string]any{}},
		"an empty sheet":       {[]any{[]any{""}}, nil, "/usedRange", []map[string]any{}},
	} {
		fake := newFakeGraph(t, func(outlookCall, string) (int, any) {
			return http.StatusOK, map[string]any{"address": "S!A1", "values": test.cells}
		})
		parameters := map[string]any{"resource": "worksheet", "operation": "readRows", "workbook": "WB1", "worksheet": "Sheet1"}
		maps.Copy(parameters, test.parameters)
		output, err := runExcel(t, fake, parameters, nil, engine.Request{})
		if err != nil {
			t.Errorf("%s: Execute() error = %v", name, err)
			continue
		}
		checkOutlookCalls(t, fake.received(), "GET "+excelSheet+test.path)
		if got := excelJSON(output); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: output = %v, want %v", name, got, test.want)
		}
	}
}

// Graph answers a range of whole rows with null in place of its cells.
func TestExcelReadRowsOfWholeRowsSaysWhatToWrite(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(outlookCall, string) (int, any) {
		return http.StatusOK, map[string]any{"address": "Sheet1!2:9", "cellCount": 131072, "values": nil}
	})
	_, err := runExcel(t, fake, map[string]any{
		"resource": "worksheet", "operation": "readRows", "workbook": "WB1", "worksheet": "Sheet1", "useRange": true, "range": "2:9",
	}, nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "the first and the last cell, such as A2:D9") {
		t.Fatalf("Execute() error = %v, want the cells to name", err)
	}
}

// Rows for a table go in one request, without an index when none is set, which Graph
// takes as the end of the table.
func TestExcelTableAppendGoesToTheEnd(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, excelTable([]string{"kode", "jumlah"}, nil))
	_, err := runExcel(t, fake, map[string]any{
		"resource": "table", "workbook": "WB1", "worksheet": "Sheet1", "table": "Stok", "options": map[string]any{"index": 0},
		"fieldsUi": map[string]any{"values": []any{map[string]any{"column": "kode", "fieldValue": "={{ $json.sku }}"}}},
	}, excelItems(map[string]any{"sku": "B1"}, map[string]any{"sku": "B2"}), engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET "+excelSheet+"/tables/Stok/columns", "POST "+excelSheet+"/tables/Stok/rows/add")
	if want := map[string]any{"values": []any{[]any{"B1", nil}, []any{"B2", nil}}}; !reflect.DeepEqual(calls[1].Body, want) {
		t.Errorf("body = %v, want %v", calls[1].Body, want)
	}
}

// A table of more than one page is read to its end for a lookup and for Return all, and no
// further than the limit otherwise.
func TestExcelReadsATablePastItsFirstPage(t *testing.T) {
	t.Parallel()
	names, rows := []string{"kode", "2026"}, [][]any{}
	for index := range 130 {
		names = append(names, fmt.Sprintf("k%d", index))
		rows = append(rows, append([]any{fmt.Sprintf("B%d", index%129), float64(index)}, make([]any, 130)...))
	}
	table := map[string]any{"resource": "table", "workbook": "WB1", "worksheet": "Sheet1", "table": "Stok"}
	for name, test := range map[string]struct {
		parameters map[string]any
		paths      string
		items      int
		last       any
	}{
		"a limit":              {map[string]any{"operation": "getRows", "limit": 2, "filters": map[string]any{"column": "2026"}}, "rows columns columns", 2, map[string]any{"2026": float64(1)}},
		"a column by number":   {map[string]any{"operation": "getRows", "limit": 1, "filters": map[string]any{"column": map[string]any{"mode": "expression", "value": "{{ 2026 }}"}}}, "rows columns columns", 1, map[string]any{"2026": float64(0)}},
		"every row":            {map[string]any{"operation": "getRows", "returnAll": true, "filters": map[string]any{"column": []any{"kode"}}}, "rows rows columns columns", 130, map[string]any{"kode": "B0"}},
		"every column":         {map[string]any{"operation": "getColumns", "returnAll": true}, "columns columns", 132, map[string]any{"name": "k129"}},
		"a match further down": {map[string]any{"operation": "lookup", "lookupColumn": "2026", "lookupValue": float64(128)}, "rows rows columns columns", 1, nil},
		"every match":          {map[string]any{"operation": "lookup", "lookupColumn": "kode", "lookupValue": "B0", "options": map[string]any{"returnAllMatches": true}}, "rows rows columns columns", 2, nil},
	} {
		fake := newFakeGraph(t, excelTable(names, rows))
		parameters := maps.Clone(table)
		maps.Copy(parameters, test.parameters)
		output, err := runExcel(t, fake, parameters, nil, engine.Request{})
		if err != nil {
			t.Errorf("%s: Execute() error = %v", name, err)
			continue
		}
		asked := []string{}
		for _, call := range fake.received() {
			asked = append(asked, strings.TrimPrefix(call.Path, excelSheet+"/tables/Stok/"))
		}
		if got := strings.Join(asked, " "); got != test.paths {
			t.Errorf("%s: asked for %s, want %s", name, got, test.paths)
		}
		got := excelJSON(output)
		if len(got) != test.items || test.last != nil && !reflect.DeepEqual(got[len(got)-1], test.last) {
			t.Errorf("%s: %d items ending with %.60s, want %d ending with %v", name, len(got), fmt.Sprint(got[max(len(got)-1, 0):]), test.items, test.last)
		}
	}
}

// The listings ask for the fields and the number wanted, and a sheet without a name leaves
// the name to Excel.
func TestExcelListingsAndANewSheetWithoutAName(t *testing.T) {
	t.Parallel()
	fake := newFakeGraph(t, func(call outlookCall, _ string) (int, any) {
		if call.Method == http.MethodPost {
			return http.StatusCreated, map[string]any{"id": "{S9}", "name": "Sheet9", "position": 8, "visibility": "Visible"}
		}
		return http.StatusOK, map[string]any{"value": []any{map[string]any{"name": "Laporan – März.xlsx"}, map[string]any{"name": "Stok.xlsx"}}}
	})
	for _, test := range []struct {
		parameters map[string]any
		last       string
	}{
		{map[string]any{"limit": 2, "filters": map[string]any{"fields": "name"}}, "Stok.xlsx"},
		{map[string]any{"resource": "worksheet", "workbook": "A1B2%21s0c", "limit": 2, "filters": map[string]any{"fields": "name"}}, "Stok.xlsx"},
		{map[string]any{"operation": "addWorksheet", "workbook": "WB1", "additionalFields": map[string]any{}}, "Sheet9"},
	} {
		output, err := runExcel(t, fake, test.parameters, nil, engine.Request{})
		if err != nil {
			t.Fatalf("%v: Execute() error = %v", test.parameters, err)
		}
		if got := excelJSON(output); got[len(got)-1]["name"] != test.last {
			t.Errorf("%v: output = %v, want it to end with %s", test.parameters, got, test.last)
		}
	}
	calls := fake.received()
	checkOutlookCalls(t, calls, "GET /v1.0/me/drive/root/search(q='.xlsx')",
		"GET /v1.0/me/drive/items/A1B2!s0c/workbook/worksheets", "POST /v1.0/me/drive/items/WB1/workbook/worksheets/add")
	for _, call := range calls[:2] {
		if call.Query.Get("$select") != "name" || call.Query.Get("$top") != "2" {
			t.Errorf("%s: query = %v, want the name of two", call.Path, call.Query)
		}
	}
	if len(calls[2].Body) != 0 {
		t.Errorf("body = %v, want none of its fields", calls[2].Body)
	}
}

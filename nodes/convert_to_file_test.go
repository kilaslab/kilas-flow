package nodes_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func runConvertErr(t *testing.T, store engine.BinaryStore, parameters map[string]any, items ...workflow.Item) ([]workflow.Item, error) {
	t.Helper()
	output, err := flowExecutor(t, nodes.ConvertToFileExecutorID).Execute(context.Background(),
		flowNode(t, nodes.ConvertToFileNodeType, parameters), workflow.NodeInput{"main": items}, engine.Request{Binaries: store})
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func runConvert(t *testing.T, store engine.BinaryStore, parameters map[string]any, items ...workflow.Item) []workflow.Item {
	t.Helper()
	output, err := runConvertErr(t, store, parameters, items...)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	return output
}

func people() []workflow.Item {
	return []workflow.Item{
		{JSON: map[string]any{"name": "Ada", "age": float64(36), "tags": []any{"math"}}},
		{JSON: map[string]any{"name": "Grace, \"Amazing\"", "active": true}},
	}
}

func TestConvertToCSVWritesOneFileFromEveryItem(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{"operation": "csv"}, people()...)
	if len(out) != 1 || len(out[0].JSON) != 0 || len(out[0].Binary) != 1 {
		t.Fatalf("out = %#v, want one item holding only the file", out)
	}
	file := out[0].Binary["data"]
	if file.FileName != "file.csv" || file.MediaType != "text/csv" {
		t.Fatalf("file = %#v", file)
	}
	// The array is written as JSON, so its quotes are doubled inside a quoted cell.
	want := "active,age,name,tags\n" +
		",36,Ada,\"[\"\"math\"\"]\"\n" +
		"true,,\"Grace, \"\"Amazing\"\"\",\n"
	if got := string(readFile(t, store, file)); got != want {
		t.Fatalf("csv =\n%q\nwant\n%q", got, want)
	}
}

func TestConvertToCSVOptions(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{
		"operation": "csv", "binaryPropertyName": "report",
		"options": map[string]any{"delimiter": ";", "headerRow": false, "fileName": "people.csv", "addBOM": true},
	}, workflow.Item{JSON: map[string]any{"a": "1", "b": "2"}})
	file := out[0].Binary["report"]
	if file.FileName != "people.csv" {
		t.Fatalf("file = %#v", file)
	}
	if got := readFile(t, store, file); !bytes.Equal(got, append([]byte{0xEF, 0xBB, 0xBF}, "1;2\n"...)) {
		t.Fatalf("csv = %q, want a BOM, no header row and a semicolon", got)
	}
	for _, delimiter := range []string{";;", `"`, "\n"} {
		if _, err := runConvertErr(t, store, map[string]any{"operation": "csv", "options": map[string]any{"delimiter": delimiter}}, people()...); err == nil {
			t.Errorf("delimiter %q: want an error, got none", delimiter)
		}
	}
}

func TestConvertToCSVRoundTripsThroughExtractFromFile(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{"operation": "csv"},
		workflow.Item{JSON: map[string]any{"name": "Ada", "city": "Jakarta"}},
		workflow.Item{JSON: map[string]any{"name": "Grace", "city": "New York"}})
	extracted, err := engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest).Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "csv"},
	}, workflow.NodeInput{"main": out}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("extract error = %v", err)
	}
	want := []map[string]any{{"name": "Ada", "city": "Jakarta"}, {"name": "Grace", "city": "New York"}}
	if len(extracted[0]) != 2 || !reflect.DeepEqual(extracted[0][0].JSON, want[0]) || !reflect.DeepEqual(extracted[0][1].JSON, want[1]) {
		t.Fatalf("extracted = %#v, want %#v", extracted[0], want)
	}
}

func TestConvertToXLSXWritesAWorkbookExtractFromFileReadsBack(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{"operation": "xlsx", "options": map[string]any{"sheetName": "People & Co"}},
		workflow.Item{JSON: map[string]any{"name": "Ada <1>", "age": float64(36), "ok": true}},
		workflow.Item{JSON: map[string]any{"name": "Grace", "age": float64(45.5)}})
	file := out[0].Binary["data"]
	if file.FileName != "file.xlsx" || !strings.Contains(file.MediaType, "spreadsheetml.sheet") {
		t.Fatalf("file = %#v", file)
	}

	// It is a zip with the parts a spreadsheet program expects.
	packed := readFile(t, store, file)
	archive, err := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	if err != nil {
		t.Fatalf("the output is not a zip: %v", err)
	}
	names := map[string]bool{}
	for _, entry := range archive.File {
		names[entry.Name] = true
	}
	for _, want := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"} {
		if !names[want] {
			t.Errorf("the workbook has no %s", want)
		}
	}

	extracted, err := engine.ExecutorFunc(nodes.ExecuteExtractFromFileForTest).Execute(context.Background(), workflow.IRNode{
		ID: "x", Name: "Extract", Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "xlsx"},
	}, workflow.NodeInput{"main": out}, engine.Request{Binaries: store})
	if err != nil {
		t.Fatalf("extract error = %v", err)
	}
	rows := extracted[0]
	if len(rows) != 2 {
		t.Fatalf("rows = %#v, want two", rows)
	}
	if rows[0].JSON["name"] != "Ada <1>" || rows[0].JSON["age"] != "36" || rows[0].JSON["ok"] != "1" ||
		rows[1].JSON["name"] != "Grace" || rows[1].JSON["age"] != "45.5" || rows[1].JSON["ok"] != "" {
		t.Fatalf("rows = %#v, want the cells read back with the empty cell kept in its column", rows)
	}
}

func TestConvertToXLSXNamesTheSheetAndRefusesABadName(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{"operation": "xlsx", "options": map[string]any{"sheetName": "Q1 2026"}}, people()...)
	packed := readFile(t, store, out[0].Binary["data"])
	archive, _ := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	for _, entry := range archive.File {
		if entry.Name != "xl/workbook.xml" {
			continue
		}
		opened, _ := entry.Open()
		body := new(bytes.Buffer)
		_, _ = body.ReadFrom(opened)
		_ = opened.Close()
		if !strings.Contains(body.String(), `name="Q1 2026"`) {
			t.Errorf("workbook = %s, want the sheet named", body)
		}
	}
	for _, name := range []string{"a/b", "has:colon", strings.Repeat("x", 32), "'quoted'"} {
		if _, err := runConvertErr(t, store, map[string]any{"operation": "xlsx", "options": map[string]any{"sheetName": name}}, people()...); err == nil {
			t.Errorf("sheet name %q: want an error, got none", name)
		}
	}
}

func TestConvertToXLSXNamesColumnsPastZ(t *testing.T) {
	t.Parallel()

	row := map[string]any{}
	for index := 0; index < 28; index++ {
		row["c"+string(rune('a'+index/26))+string(rune('a'+index%26))] = "v"
	}
	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{"operation": "xlsx"}, workflow.Item{JSON: row})
	packed := readFile(t, store, out[0].Binary["data"])
	archive, _ := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	for _, entry := range archive.File {
		if entry.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		opened, _ := entry.Open()
		body := new(bytes.Buffer)
		_, _ = body.ReadFrom(opened)
		_ = opened.Close()
		for _, want := range []string{`r="Z1"`, `r="AA1"`, `r="AB2"`} {
			if !strings.Contains(body.String(), want) {
				t.Errorf("sheet lacks cell %s", want)
			}
		}
	}
}

func TestConvertToJSONAllItemsAndEachItem(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	all := runConvert(t, store, map[string]any{"operation": "toJson", "options": map[string]any{"fileName": "all.json"}},
		workflow.Item{JSON: map[string]any{"a": float64(1), "html": "<b>"}}, workflow.Item{JSON: map[string]any{"a": float64(2)}})
	if len(all) != 1 || all[0].Binary["data"].FileName != "all.json" || all[0].Binary["data"].MediaType != "application/json" {
		t.Fatalf("all = %#v", all)
	}
	var decoded []map[string]any
	body := readFile(t, store, all[0].Binary["data"])
	if err := json.Unmarshal(body, &decoded); err != nil || len(decoded) != 2 || decoded[0]["html"] != "<b>" || decoded[1]["a"] != float64(2) {
		t.Fatalf("json = %s (%v), want both items, HTML characters unescaped", body, err)
	}

	each := runConvert(t, store, map[string]any{"operation": "toJson", "mode": "each", "options": map[string]any{"format": true}},
		workflow.Item{JSON: map[string]any{"id": float64(1)}}, workflow.Item{JSON: map[string]any{"id": float64(2)}})
	if len(each) != 2 || each[0].JSON["id"] != float64(1) {
		t.Fatalf("each = %#v, want one file-carrying item per input, JSON kept", each)
	}
	if got := string(readFile(t, store, each[1].Binary["data"])); got != "{\n  \"id\": 2\n}" {
		t.Fatalf("second file = %q, want one indented object", got)
	}
}

func TestConvertToTextWritesTheNamedFieldPerItem(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{"operation": "toText", "sourceProperty": "body.text", "binaryPropertyName": "doc", "options": map[string]any{"addBOM": true}},
		workflow.Item{JSON: map[string]any{"body": map[string]any{"text": "héllo"}, "keep": 1}},
		workflow.Item{JSON: map[string]any{"body": map[string]any{"text": "two"}}})
	if len(out) != 2 || out[0].JSON["keep"] != 1.0 && out[0].JSON["keep"] != 1 {
		t.Fatalf("out = %#v", out)
	}
	file := out[0].Binary["doc"]
	if file.FileName != "file.txt" || file.MediaType != "text/plain" {
		t.Fatalf("file = %#v", file)
	}
	if got := readFile(t, store, file); !bytes.Equal(got, append([]byte{0xEF, 0xBB, 0xBF}, "héllo"...)) {
		t.Fatalf("text = %q", got)
	}
}

func TestConvertToTextWritesADate(t *testing.T) {
	t.Parallel()
	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{"operation": "toText", "sourceProperty": "at"}, workflow.Item{JSON: map[string]any{"at": time.UnixMilli(0).UTC()}})
	if got := string(readFile(t, store, out[0].Binary["data"])); got != "1970-01-01T00:00:00.000Z" {
		t.Errorf("text = %q, want the date", got)
	}
}

// What a model or an API answered as an object goes into the file as its JSON.
func TestConvertToTextWritesWhatIsNotText(t *testing.T) {
	t.Parallel()
	store := binaryStore(t)
	for want, value := range map[string]any{`{"a":[1]}`: map[string]any{"a": []any{1.0}}, "12500": 12500.0, "true": true} {
		out := runConvert(t, store, map[string]any{"operation": "toText", "sourceProperty": "v"}, workflow.Item{JSON: map[string]any{"v": value}})
		if got := string(readFile(t, store, out[0].Binary["data"])); got != want {
			t.Errorf("text = %q, want %q", got, want)
		}
	}
}

// OpenAI answers a picture in data[0].b64_json, and that is what people write.
func TestConvertToFileReachesIntoAList(t *testing.T) {
	t.Parallel()
	store := binaryStore(t)
	answer := workflow.Item{JSON: map[string]any{"data": []any{map[string]any{"b64_json": "aGFsbw=="}}, "a[0]": "b2s="}}
	for path, want := range map[string]string{"data[0].b64_json": "halo", "data.0.b64_json": "halo", "a[0]": "ok"} {
		out := runConvert(t, store, map[string]any{"operation": "toBinary", "sourceProperty": path}, answer)
		if got := string(readFile(t, store, out[0].Binary["data"])); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	for _, path := range []string{"data[1].b64_json", "data[x].b64_json", "data[0]"} {
		if _, err := runConvertErr(t, store, map[string]any{"operation": "toBinary", "sourceProperty": path}, answer); err == nil {
			t.Errorf("%s: want an error, got none", path)
		}
	}
}

func TestConvertBase64StringToFile(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
	encoded := "iVBORw0KGgoAAAAA" // the same bytes in base64
	for name, source := range map[string]string{
		"plain":       encoded,
		"data URL":    "data:image/png;base64," + encoded,
		"line breaks": encoded[:8] + "\n" + encoded[8:],
	} {
		out := runConvert(t, store, map[string]any{"operation": "toBinary", "sourceProperty": "b64", "options": map[string]any{"fileName": "pic.png"}},
			workflow.Item{JSON: map[string]any{"b64": source}})
		file := out[0].Binary["data"]
		if !bytes.Equal(readFile(t, store, file), png) || file.FileName != "pic.png" || file.MediaType != "image/png" {
			t.Errorf("%s: file = %#v, want the PNG detected from its bytes", name, file)
		}
	}
	out := runConvert(t, store, map[string]any{"operation": "toBinary", "sourceProperty": "b64", "options": map[string]any{"mimeType": "application/x-custom"}},
		workflow.Item{JSON: map[string]any{"b64": encoded}})
	if out[0].Binary["data"].MediaType != "application/x-custom" {
		t.Errorf("media type = %q, want the chosen one", out[0].Binary["data"].MediaType)
	}
}

func TestConvertToFileRefusesWhatItCannotWrite(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	item := workflow.Item{JSON: map[string]any{"text": "x", "n": float64(1)}}
	cases := map[string]map[string]any{
		"no source property": {"operation": "toText"},
		"missing field":      {"operation": "toText", "sourceProperty": "nope"},
		"not text":           {"operation": "toBinary", "sourceProperty": "n"},
		"not base64":         {"operation": "toBinary", "sourceProperty": "text"},
		"unknown operation":  {"operation": "iCal"},
	}
	for name, parameters := range cases {
		if _, err := runConvertErr(t, store, parameters, item); err == nil {
			t.Errorf("%s: want an error, got none", name)
		}
	}
	if _, err := runConvertErr(t, nil, map[string]any{"operation": "csv"}, item); err == nil {
		t.Errorf("no binary storage: want an error, got none")
	}
}

func TestConvertToFileValidationNamesTheBadChoice(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.ConvertToFileNodeType, workflow.V(1))
	cases := map[string]map[string]any{
		"ods":      {"operation": "ods"},
		"compress": {"operation": "csv", "options": map[string]any{"compress": true}},
		"latin1":   {"operation": "csv", "options": map[string]any{"encoding": "latin1"}},
	}
	for name, parameters := range cases {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: Validate() = %v, want an error naming it", name, err)
		}
	}
	for _, encoding := range []string{"utf8", "utf-8", "UTF-8"} {
		if err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": "csv", "options": map[string]any{"encoding": encoding}}}); err != nil {
			t.Errorf("Validate() of encoding %q = %v", encoding, err)
		}
	}
}

// Columns gives the order that items do not keep; the other fields come after it, or not at all.
func TestConvertToFileWritesTheColumnsInTheOrderGiven(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	items := []workflow.Item{
		{JSON: map[string]any{"total": float64(5), "date": "1 Jan", "customer": map[string]any{"name": "Ada"}, "No. HP": "08", "born, place": "x"}},
		{JSON: map[string]any{"total": float64(7), "date": "2 Jan", "extra": "e"}},
	}
	list := func(names ...any) []any { return names }
	for name, test := range map[string]struct {
		columns any
		only    any
		want    string
	}{
		"first these":        {"total, date", nil, "total,date,No. HP,\"born, place\",customer,extra\n5,1 Jan,08,x,\"{\"\"name\"\":\"\"Ada\"\"}\",\n7,2 Jan,,,,e\n"},
		"only these":         {"total, date", true, "total,date\n5,1 Jan\n7,2 Jan\n"},
		"odd names":          {"customer.name, No. HP, born, place, [\"No. HP\"]", true, "customer.name,No. HP,\"born, place\"\nAda,08,x\n,,\n"},
		"no item has one":    {"date, note, date", true, "date,note\n1 Jan,\n2 Jan,\n"},
		"a list":             {list("extra", "born, place"), true, "extra,\"born, place\"\n,x\ne,\n"},
		"a list made by one": {loaderExpression("{{ ['total'].concat('date') }}"), true, "total,date\n5,1 Jan\n7,2 Jan\n"},
		"text made by one":   {loaderExpression("{{ 'date,' + 'total' }}"), true, "date,total\n1 Jan,5\n2 Jan,7\n"},
		"empty":              {"", nil, "No. HP,\"born, place\",customer,date,extra,total\n08,x,\"{\"\"name\"\":\"\"Ada\"\"}\",1 Jan,,5\n,,,2 Jan,e,7\n"},
	} {
		options := map[string]any{"columns": test.columns}
		if test.only != nil {
			options["onlyColumns"] = test.only
		}
		if got := string(readFile(t, store, runConvert(t, store, map[string]any{"operation": "csv", "options": options}, items...)[0].Binary["data"])); got != test.want {
			t.Errorf("%s: csv =\n%s\nwant\n%s", name, got, test.want)
		}
	}

	file := runConvert(t, store, map[string]any{"operation": "xlsx", "options": map[string]any{"columns": "total, customer.name", "onlyColumns": true}}, items...)[0].Binary["data"]
	archive, err := zip.NewReader(bytes.NewReader(readFile(t, store, file)), int64(len(readFile(t, store, file))))
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := archive.Open("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	written, err := io.ReadAll(sheet)
	_ = sheet.Close()
	total, customer := strings.Index(string(written), ">total<"), strings.Index(string(written), ">customer.name<")
	if err != nil || total < 0 || customer < total || strings.Contains(string(written), ">date<") || !strings.Contains(string(written), ">Ada<") {
		t.Errorf("sheet = %s, %v, want total and then customer.name", written, err)
	}

	for name, options := range map[string]map[string]any{
		"takes the names of fields": {"columns": []any{float64(1)}},
		"names none":                {"columns": " ", "onlyColumns": true},
	} {
		if _, err := runConvertErr(t, store, map[string]any{"operation": "csv", "options": options}, items...); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%v: error = %v, want %q", options, err, name)
		}
	}
}

// A field whose own name has a dot is no path where Columns does not name it.
func TestConvertToFileKeepsAColumnWithADotApart(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	out := runConvert(t, store, map[string]any{"operation": "csv"},
		workflow.Item{JSON: map[string]any{"a.b": "1"}}, workflow.Item{JSON: map[string]any{"a": map[string]any{"b": "2"}}})
	if got, want := string(readFile(t, store, out[0].Binary["data"])), "a,a.b\n,1\n\"{\"\"b\"\":\"\"2\"\"}\",\n"; got != want {
		t.Errorf("csv = %q, want %q", got, want)
	}
}

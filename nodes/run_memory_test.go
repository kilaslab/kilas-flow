package nodes_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A node that makes much more than it was given asks for the memory while it
// makes it. Each of these takes a text or a list that fits well and makes at
// least 40 MB of it.
func TestWhatANodeMakesOfALittleIsCountedWhileItIsMade(t *testing.T) {
	const many = 150_000
	list := make([]any, many)
	numbers := make([]workflow.Item, 400)
	for index := range list {
		list[index] = 1.0
	}
	for index := range numbers {
		numbers[index] = workflow.Item{JSON: map[string]any{"n": 1.0}}
	}
	// The lists of files of 25,000 pairs, of which every one is new, are more than
	// half of what the pairs take.
	withFile := func(field string, count int) []workflow.Item {
		items := make([]workflow.Item, count)
		for index := range items {
			items[index] = workflow.Item{JSON: map[string]any{"n": 1.0}, Binary: map[string]workflow.BinaryRef{field: {ID: "1"}}}
		}
		return items
	}
	photos, invoices := withFile("photo", 200), withFile("invoice", 125)
	// Together with a map of their own for each they are more than there is room
	// for, though a node that only hands them on has room enough.
	rows := make([]workflow.Item, 60_000)
	for index := range rows {
		rows[index] = numbers[0]
	}
	before, after := make([]workflow.Item, 20_000), make([]workflow.Item, 20_000)
	for index := range before {
		before[index] = workflow.Item{JSON: map[string]any{"id": float64(index), "price": 1.0}}
		after[index] = workflow.Item{JSON: map[string]any{"id": float64(index), "price": 2.0}}
	}
	objects := "[" + strings.Repeat(`{"a":1},`, many) + `{"a":1}]`
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(objects))
	}))
	t.Cleanup(server.Close)
	store := binaryStore(t)
	file := func(name string, contents []byte) []workflow.Item {
		ref, err := store.Put(name, "", bytes.NewReader(contents))
		if err != nil {
			t.Fatal(err)
		}
		return []workflow.Item{{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": ref}}}
	}
	one := func(fields map[string]any) []workflow.Item { return []workflow.Item{{JSON: fields}} }

	for name, made := range map[string]struct {
		node       string
		parameters map[string]any
		input      workflow.NodeInput
	}{
		"a list split out":            {nodes.SplitOutNodeType, map[string]any{"fieldToSplitOut": "list"}, workflow.NodeInput{"main": one(map[string]any{"list": list})}},
		"every item with every other": {"kilasflow.merge", map[string]any{"mode": "combineAll"}, workflow.NodeInput{"input1": numbers, "input2": numbers}},
		"rows that differ": {nodes.CompareDatasetsNodeType, map[string]any{"mergeByFields": map[string]any{"values": []any{
			map[string]any{"field1": "id", "field2": "id"}}}}, workflow.NodeInput{nodes.CompareInputA: before, nodes.CompareInputB: after}},
		"every file with every other":    {"kilasflow.merge", map[string]any{"mode": "combineAll"}, workflow.NodeInput{"input1": photos, "input2": invoices}},
		"files with those that match":    {"kilasflow.merge", map[string]any{"mode": "combineByFields", "fieldsToMatch": "n"}, workflow.NodeInput{"input1": photos, "input2": invoices}},
		"a JSON answer":                  {"kilasflow.httpRequest", map[string]any{"method": "GET", "url": server.URL}, workflow.NodeInput{"main": one(map[string]any{})}},
		"a JSON text set as fields":      {"kilasflow.set", map[string]any{"mode": "raw", "jsonOutput": `{"list":` + objects + `}`}, workflow.NodeInput{"main": one(map[string]any{})}},
		"rows of two files side by side": {"kilasflow.merge", map[string]any{"mode": "combineByPosition"}, workflow.NodeInput{"input1": rows, "input2": rows}},
		"a JSON text set as a list": {"kilasflow.set", map[string]any{"assignments": map[string]any{"assignments": []any{
			map[string]any{"id": "1", "name": "list", "type": "array", "value": objects}}}}, workflow.NodeInput{"main": one(map[string]any{})}},
		"a field set on many items": {"kilasflow.set", map[string]any{"assignments": map[string]any{"assignments": []any{
			map[string]any{"id": "1", "name": "a", "type": "number", "value": 1.0}}}}, workflow.NodeInput{"main": rows}},
		"a date put on many items": {nodes.DateTimeNodeType, map[string]any{"operation": "getCurrentDate"}, workflow.NodeInput{"main": rows}},
		"a JSON file":              {nodes.ExtractFromFileNodeType, map[string]any{"operation": "json"}, workflow.NodeInput{"main": file("a.json", []byte("["+strings.Repeat(`{"a":1},`, 120_000)+"{}]"))}},
		"a CSV file":               {nodes.ExtractFromFileNodeType, map[string]any{"operation": "csv"}, workflow.NodeInput{"main": file("a.csv", []byte("a,b\n"+strings.Repeat("1,2\n", many)))}},
		"an XLSX file": {nodes.ExtractFromFileNodeType, map[string]any{"operation": "xlsx"}, workflow.NodeInput{"main": file("a.xlsx",
			sheetXLSX(t, nil, strings.Repeat("<row><c><v>1</v></c></row>", many)))}},
		"an ODS file": {nodes.ExtractFromFileNodeType, map[string]any{"operation": "ods"}, workflow.NodeInput{"main": file("a.ods",
			odsBytes(t, odsMediaType, `<table:table><table:table-row table:number-rows-repeated="1000000"><table:table-cell office:value-type="string"><text:p>name</text:p></table:table-cell></table:table-row></table:table>`))}},
		"an XML text": {nodes.XMLNodeType, map[string]any{"mode": "xmlToJson"}, workflow.NodeInput{"main": one(map[string]any{
			"data": "<r>" + strings.Repeat(`<a b="1"/>`, many) + "</r>"})}},
		"an HTML text": {nodes.HTMLNodeType, map[string]any{"operation": "extractHtmlContent", "sourceData": "json", "dataPropertyName": "data",
			"extractionValues": extractionRows(map[string]any{"key": "a", "cssSelector": "h1"})}, workflow.NodeInput{"main": one(map[string]any{
			"data": strings.Repeat("<br>", 500_000)})}},
	} {
		t.Run(name, func(t *testing.T) {
			account := runmemory.New(32<<20, false).Account()
			defer account.Close()
			ctx, step := runmemory.Begin(t.Context(), account)
			defer step.End()
			registry := node.NewRegistry()
			if err := nodes.RegisterAll(registry); err != nil {
				t.Fatal(err)
			}
			definition, found := registry.Lookup(made.node, workflow.V(1))
			if !found {
				t.Fatalf("no node %q", made.node)
			}
			executors := engine.NewRegistry()
			if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			executor, _ := executors.Lookup(definition.ExecutorID)
			output, err := executor.Execute(ctx, workflow.IRNode{
				ID: "n", Name: "Node", Type: made.node, TypeVersion: workflow.V(1), Parameters: made.parameters, Definition: definition,
			}, made.input, engine.Request{Binaries: store})
			var tooMuch *runmemory.TooMuch
			if !errors.As(err, &tooMuch) {
				t.Errorf("with 32 MB for it, it made %d outputs and ended with %.200v", len(output), err)
			}
		})
	}
}

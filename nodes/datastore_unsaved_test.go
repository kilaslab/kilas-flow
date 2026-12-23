package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// insertAuto runs an automatically mapped row write over the items and
// answers what it saved, what the node's run was told, and the error.
func insertAuto(t *testing.T, operation string, settings map[string]any, items ...map[string]any) (rows []datastore.Row, warnings []engine.ConsoleLine, output workflow.NodeOutput, failure error) {
	t.Helper()
	store := datastoreEngine(t)
	id := datastoreTable(t, store, "Registrations")
	parameters := map[string]any{
		"resource": "row", "operation": operation, "dataTableId": datastoreLocator("id", id),
		"columns": map[string]any{"mappingMode": property.MappingAuto},
	}
	if operation != nodes.DatastoreOperationInsert {
		parameters["filters"] = datastoreConditions(map[string]any{"keyName": "title", "condition": "eq", "keyValue": "existing"})
	}
	input := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		input = append(input, workflow.Item{JSON: item})
	}
	request := datastoreRequest()
	request.Events = func(event engine.NodeEvent) {
		if event.Name != engine.ConsoleEventName {
			return
		}
		var detail engine.ConsoleDetail
		if err := json.Unmarshal(event.Detail, &detail); err != nil {
			t.Fatalf("decode the warning: %v", err)
		}
		warnings = append(warnings, detail.Lines...)
	}
	output, failure = nodes.NewDatastoreExecutor(store).Execute(context.Background(),
		datastoreNode(t, parameters, settings), workflow.NodeInput{"main": input}, request)
	page, err := store.List(context.Background(), "tenant-a", id, datastore.RowQuery{ReturnAll: true})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	return page.Rows, warnings, output, failure
}

// A field automatic mapping has no column for used to vanish without a trace.
// The run still succeeds, and now says which fields it left out, once.
func TestAutomaticMappingSaysWhichFieldsItDidNotSave(t *testing.T) {
	t.Parallel()
	rows, warnings, _, err := insertAuto(t, nodes.DatastoreOperationInsert, nil,
		map[string]any{"title": "Ada", "phone": "0812"},
		map[string]any{"title": "Grace", "phone": "0813", "Points": 3.0},
		map[string]any{"title": "Lin"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	if len(warnings) != 1 || warnings[0].Level != "warn" || !strings.HasSuffix(warnings[0].Text, ": Points, phone") {
		t.Fatalf("warnings = %+v, want one naming Points and phone", warnings)
	}
}

func TestAutomaticMappingThatSavesEveryFieldWarnsOfNothing(t *testing.T) {
	t.Parallel()
	// id, createdAt and updatedAt are the table's own: a row read from one
	// table and written to another carries them, and leaving them out is right.
	_, warnings, _, err := insertAuto(t, nodes.DatastoreOperationInsert, nil,
		map[string]any{"title": "Ada", "score": 1.0, "id": 7.0, "createdAt": "2026-01-01T00:00:00Z"})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Execute() = %v with warnings %+v, want neither", err, warnings)
	}
}

// A write in which no field finds a column would be a row of empty cells and a
// run that says it succeeded.
func TestAutomaticMappingThatMatchesNoColumnFails(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{nodes.DatastoreOperationInsert, nodes.DatastoreOperationUpdate, nodes.DatastoreOperationUpsert} {
		rows, _, _, err := insertAuto(t, operation, nil, map[string]any{"nama": "Ada", "telepon": "0812"})
		if err == nil || !strings.Contains(err.Error(), "nama, telepon") || !strings.Contains(err.Error(), "item 1") {
			t.Errorf("%s: error = %v, want one naming the item and both fields", operation, err)
		}
		if len(rows) != 0 {
			t.Errorf("%s: saved %v, want nothing", operation, rows)
		}
	}
	// Continue on fail turns it into an item, and saves the ones that fit.
	rows, warnings, output, err := insertAuto(t, nodes.DatastoreOperationInsert, map[string]any{"continueOnFail": true},
		map[string]any{"nama": "Ada"}, map[string]any{"title": "Grace"})
	if err != nil || len(rows) != 1 || len(warnings) != 0 {
		t.Fatalf("continue on fail: rows %v, warnings %v, error %v", rows, warnings, err)
	}
	if len(output[0]) != 2 || output[0][0].JSON[engine.ErrorItemKey] == nil {
		t.Errorf("continue on fail output = %v, want the failed item first", output)
	}
}

// An item with no field of its own asks for an empty row, as it always did.
func TestAnEmptyItemStillInsertsAnEmptyRow(t *testing.T) {
	t.Parallel()
	rows, warnings, _, err := insertAuto(t, nodes.DatastoreOperationInsert, nil, map[string]any{})
	if err != nil || len(rows) != 1 || len(warnings) != 0 {
		t.Fatalf("rows %v, warnings %v, error %v: want one empty row", rows, warnings, err)
	}
}

func TestTheUnsavedFieldsWarningIsBounded(t *testing.T) {
	t.Parallel()
	item := map[string]any{"title": "Ada", strings.Repeat("ü", 500): 1.0}
	for index := range 500 {
		item[fmt.Sprintf("field%03d", index)] = index
	}
	_, warnings, _, err := insertAuto(t, nodes.DatastoreOperationInsert, nil, item)
	if err != nil || len(warnings) != 1 {
		t.Fatalf("warnings = %v, error %v", warnings, err)
	}
	if text := warnings[0].Text; len(text) > 300 || !strings.Contains(text, "and 491 more") {
		t.Errorf("warning = %q, want ten names and a count", text)
	}
}

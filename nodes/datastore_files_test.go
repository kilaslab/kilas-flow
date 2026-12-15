package nodes_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// File columns reach the Data table node as read-only metadata: reads carry
// it, writes never set it, and every delete the node can make removes the
// files of what it deleted.
func TestDatastoreNodeReadsFileCellsAndPurgesTheirFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := datastoreEngine(t)
	files, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	store.SetFileStorage(files, 1<<10, nil)
	definition, err := store.Create(ctx, "tenant-a", "Documents", []datastore.ColumnInput{
		{Name: "title", Type: "string"}, {Name: "doc", Type: "file"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := definition.ID
	onDisk := func() int {
		t.Helper()
		ids, err := files.DatastoreFileIDs("tenant-a", id)
		if err != nil {
			t.Fatal(err)
		}
		return len(ids)
	}
	withFile := func(title string) {
		t.Helper()
		row, err := store.Insert(ctx, "tenant-a", id, map[string]any{"title": title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.PutFile(ctx, "tenant-a", id, row["id"].(int64), "doc",
			datastore.FileUpload{Name: title + ".pdf", Body: bytes.NewReader([]byte("%PDF-1.7\n%%EOF\n"))}); err != nil {
			t.Fatal(err)
		}
	}
	withFile("a")
	withFile("b")

	got := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet, map[string]any{
		"match": "any", "filters": datastoreConditions(map[string]any{"keyName": "title", "condition": "eq", "keyValue": "a"}),
		"returnAll": true,
	}), nil), workflow.NodeInput{})
	doc, _ := got[0][0].JSON["doc"].(map[string]any)
	if doc == nil || doc["name"] != "a.pdf" || doc["mimeType"] != "application/pdf" {
		t.Fatalf("get doc = %#v, want the metadata", got[0][0].JSON["doc"])
	}
	empty := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationGet, map[string]any{
		"match": "any", "filters": datastoreConditions(map[string]any{"keyName": "doc", "condition": "isNotEmpty"}),
		"returnAll": true,
	}), nil), workflow.NodeInput{})
	if len(empty[0]) != 2 {
		t.Errorf("isNotEmpty on doc = %d rows, want 2", len(empty[0]))
	}

	// Auto-mapping skips the read-only file column, so an item carrying a
	// forged cell inserts a row with no file.
	auto := runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
		"columns": map[string]any{"mappingMode": property.MappingAuto},
	}), nil), workflow.NodeInput{"main": []workflow.Item{{JSON: map[string]any{"title": "c", "doc": doc}}}})
	if auto[0][0].JSON["doc"] != nil {
		t.Errorf("auto-mapped insert set doc = %#v, want it left empty", auto[0][0].JSON["doc"])
	}
	// Naming it by hand is refused with the way to write one.
	executor := nodes.NewDatastoreExecutor(store)
	_, err = executor.Execute(ctx, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationInsert, map[string]any{
		"columns": datastoreManualColumns(map[string]any{"title": "d", "doc": doc}),
	}), nil), workflow.NodeInput{}, datastoreRequest())
	if err == nil || !strings.Contains(err.Error(), "upload the file") {
		t.Errorf("a manual mapping of doc = %v, want the file-column refusal", err)
	}

	// A row delete removes that row's file.
	runDatastore(t, store, datastoreNode(t, datastoreRowParams(id, nodes.DatastoreOperationDelete, map[string]any{
		"match": "any", "filters": datastoreConditions(map[string]any{"keyName": "title", "condition": "eq", "keyValue": "a"}),
	}), nil), workflow.NodeInput{})
	if n := onDisk(); n != 1 {
		t.Errorf("files after the node deleted a row = %d, want 1", n)
	}
	// Clearing the table removes the rest; deleting it removes its directory.
	table := func(operation string) map[string]any {
		return map[string]any{"resource": "table", "operation": operation, "dataTableId": datastoreLocator("id", id)}
	}
	runDatastore(t, store, datastoreNode(t, table(nodes.DatastoreOperationClearTable), nil), workflow.NodeInput{})
	if n := onDisk(); n != 0 {
		t.Errorf("files after the node cleared the table = %d, want 0", n)
	}
	withFile("e")
	runDatastore(t, store, datastoreNode(t, table(nodes.DatastoreOperationDeleteTable), nil), workflow.NodeInput{})
	if n := onDisk(); n != 0 {
		t.Errorf("files after the node deleted the table = %d, want 0", n)
	}
}

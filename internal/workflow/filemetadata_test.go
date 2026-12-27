package workflow

import (
	"reflect"
	"testing"
)

// The rows read from a file each have that file. Its description is made once, not once
// a row, which took more memory than the rows.
func TestRowsOfOneFileShareItsDescription(t *testing.T) {
	const rows = 1000
	first := map[string]BinaryRef{"data": {ID: "1", FileName: "a.csv", MediaType: "text/csv", Size: 10}}
	second := map[string]BinaryRef{"data": {ID: "2", FileName: "a.csv", MediaType: "text/csv", Size: 11}}
	items := make([]Item, 0, 3*rows+3)
	for _, file := range []map[string]BinaryRef{first, second, first} {
		for range rows {
			// A step gets its items with maps of their own.
			items = append(items, Item{Binary: map[string]BinaryRef{"data": file["data"]}})
		}
		items = append(items, Item{})
	}
	var files []map[string]any
	if made := testing.AllocsPerRun(5, func() { files = FilesOf(items) }); made > 100 {
		t.Errorf("%.0f allocations for three files", made)
	}
	if len(files) != len(items) {
		t.Fatalf("%d descriptions for %d items", len(files), len(items))
	}
	for index, item := range items {
		if want := item.FileMetadata(); !reflect.DeepEqual(files[index], want) {
			t.Fatalf("item %d has %v, want %v", index, files[index], want)
		}
	}
	if FilesOf([]Item{{}, {}}) != nil {
		t.Error("items without files have descriptions")
	}
}

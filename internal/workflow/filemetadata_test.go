package workflow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// Thousands of items with a file each take nothing for what an expression could read of
// them, and a checkpoint has it in full.
func TestTheFilesOfItemsAreDescribedWhenTheyAreRead(t *testing.T) {
	const many = 10_000
	items := make([]Item, many, many+1)
	for index := range items {
		items[index].Binary = map[string]BinaryRef{"data": {ID: "1", FileName: fmt.Sprintf("%d.csv", index), MediaType: "text/csv", Size: int64(index)}}
	}
	items = append(items, Item{})
	var files []ItemFiles
	if made := testing.AllocsPerRun(5, func() { files = FilesOf(items) }); made > 2 {
		t.Errorf("%.0f allocations for files that nobody reads", made)
	}
	text, err := json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	var again []ItemFiles
	if err := json.Unmarshal(text, &again); err != nil || len(again) != len(items) || len(files) != len(items) {
		t.Fatalf("%d and %d files for %d items, %v", len(files), len(again), len(items), err)
	}
	for index, item := range items {
		want := item.FileMetadata()
		if got := files[index].Metadata(); !reflect.DeepEqual(got, want) || files[index].IsZero() != (want == nil) {
			t.Fatalf("item %d has %v, want %v", index, got, want)
		}
		if got := again[index].Metadata(); !reflect.DeepEqual(got, want) || again[index].IsZero() != (want == nil) {
			t.Fatalf("item %d has %v from a checkpoint, want %v", index, got, want)
		}
	}
	if FilesOf([]Item{{}, {}}) != nil {
		t.Error("items without files have descriptions")
	}
}

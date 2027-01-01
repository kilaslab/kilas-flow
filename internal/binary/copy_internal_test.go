package binary

import (
	"os"
	"path/filepath"
	"testing"
)

// A file system without links gets a copy, whole or not at all.
func TestAPayloadIsCopiedWhereItCannotBeLinked(t *testing.T) {
	directory := t.TempDir()
	store, err := NewFileStore(directory, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	source, target := filepath.Join(directory, "source"), filepath.Join(directory, "to", "target")
	if err := os.WriteFile(source, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.copyFile("tenant-1", source, target); err == nil {
		t.Error("a copy into a directory that is not there succeeded")
	}
	if err := os.Mkdir(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.copyFile("tenant-1", filepath.Join(directory, "gone"), target); err == nil {
		t.Error("a copy of nothing succeeded")
	}
	if err := store.copyFile("tenant-1", source, target); err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(target); err != nil || string(text) != "hello" {
		t.Errorf("the copy = %q, %v", text, err)
	}
	if entries, err := os.ReadDir(filepath.Dir(target)); err != nil || len(entries) != 1 {
		t.Errorf("beside the copy there is %v, %v", entries, err)
	}
}

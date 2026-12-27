package binary

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"
	"testing/iotest"
)

// A store that waits for the disk stores the same bytes, whatever parts a file has,
// and refuses and cleans up as one that does not.
func TestAStoreThatWaitsForTheDiskStoresTheSame(t *testing.T) {
	root := t.TempDir()
	store, err := NewFileStore(root, 3*settleEvery+settleEvery/2)
	if err != nil {
		t.Fatal(err)
	}
	files := For(store.Settle(), "tenant-1", "exec-1")
	for _, size := range []int{0, 1, settleEvery - 1, settleEvery, settleEvery + 1, 2 * settleEvery, 3*settleEvery + 7} {
		contents := make([]byte, size)
		for index := range contents {
			contents[index] = byte(index * 31 >> 3)
		}
		reference, err := files.Put("file", "application/zip", iotest.HalfReader(bytes.NewReader(contents)))
		if err != nil || reference.Size != int64(size) {
			t.Fatalf("%d bytes: %+v, %v", size, reference, err)
		}
		stored, _, err := files.Get(reference.ID)
		if err != nil {
			t.Fatal(err)
		}
		read, err := io.ReadAll(stored)
		if _ = stored.Close(); err != nil || !bytes.Equal(read, contents) {
			t.Errorf("%d bytes were stored as %d others, %v", size, len(read), err)
		}
	}

	before, _ := os.ReadDir(store.directory(Scope{TenantID: "tenant-1", ExecutionID: "exec-1"}))
	if _, err := files.Put("file", "", bytes.NewReader(make([]byte, 4*settleEvery))); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a file past the bound: %v", err)
	}
	broken := errors.New("it broke off")
	if _, err := files.Put("file", "", io.MultiReader(bytes.NewReader(make([]byte, 2*settleEvery)), iotest.ErrReader(broken))); !errors.Is(err, broken) {
		t.Errorf("a file that broke off: %v", err)
	}
	if after, _ := os.ReadDir(store.directory(Scope{TenantID: "tenant-1", ExecutionID: "exec-1"})); len(after) != len(before) {
		t.Errorf("%d files, want the %d from before", len(after), len(before))
	}
}

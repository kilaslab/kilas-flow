package binary

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A server that is killed while it writes a file leaves it among the unfinished ones,
// from where it goes a day later. The file that another server is writing stays.
func TestAHalfWrittenFileOfAProcessThatDiedGoes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dead, err := NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{TenantID: "tenant-1", ExecutionID: "exec-1"}
	writes := func(name string) *io.PipeWriter {
		t.Helper()
		body, writer := io.Pipe()
		go func() {
			if name == "table" {
				_, _, _ = dead.PutDatastoreFile("tenant-1", "table-1", body, 1<<20)
			} else {
				_, _ = dead.Put(scope, name, "", body)
			}
		}()
		if _, err := writer.Write([]byte("half")); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = writer.CloseWithError(errors.New("over")) })
		return writer
	}
	writes("run")
	writes("table")
	unfinished := func() []string {
		t.Helper()
		entries, err := filepath.Glob(filepath.Join(root, partialDir, "*"))
		if err != nil {
			t.Fatal(err)
		}
		return entries
	}
	old := unfinished()
	if len(old) != 2 {
		t.Fatalf("unfinished files = %q, want both", old)
	}
	for _, directory := range []string{dead.directory(scope), filepath.Join(root, "tenant-1", DatastoreFilesDir, "table-1")} {
		if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
			t.Errorf("%s holds %v, %v; want nothing that is not whole", directory, entries, err)
		}
	}
	for _, path := range old {
		// What the pipe took is on its way to the file, and writing it makes the file
		// new again.
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			if info, err := os.Stat(path); err == nil && info.Size() == int64(len("half")) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s never got what was written", path)
			}
		}
		yesterday := time.Now().Add(-PartialGrace - time.Minute)
		if err := os.Chtimes(path, yesterday, yesterday); err != nil {
			t.Fatal(err)
		}
	}

	// Another server on the same directory, which is in the middle of one.
	other, err := NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	started, body, stored := make(chan struct{}), &pausing{resume: make(chan struct{})}, make(chan error, 1)
	body.paused = started
	go func() {
		reference, err := other.Put(scope, "fresh", "", body)
		if err == nil {
			var file io.ReadCloser
			if file, _, err = other.Get(scope, reference.ID); err == nil {
				var text []byte
				if text, err = io.ReadAll(file); string(text) != "first second" {
					err = errors.Join(err, errors.New("read "+string(text)))
				}
				_ = file.Close()
			}
		}
		stored <- err
	}()
	<-started
	if dropped, err := other.DropPartial(time.Now().Add(-PartialGrace)); err != nil || dropped != 2 {
		t.Errorf("dropped %d, %v; want the two old ones", dropped, err)
	}
	if left := unfinished(); len(left) != 1 {
		t.Errorf("left %q, want the one that is being written", left)
	}
	close(body.resume)
	if err := <-stored; err != nil {
		t.Errorf("the other server's file: %v", err)
	}
	if left := unfinished(); len(left) != 0 {
		t.Errorf("left %q once it was whole", left)
	}
}

// pausing gives a first half, and the second when it is told to.
type pausing struct {
	part   int
	paused chan struct{}
	resume chan struct{}
}

func (body *pausing) Read(buffer []byte) (int, error) {
	body.part++
	switch body.part {
	case 1:
		return copy(buffer, "first "), nil
	case 2:
		close(body.paused)
		<-body.resume
		return copy(buffer, "second"), nil
	}
	return 0, io.EOF
}

// A deleted tenant leaves nothing, not even half a file, and another one loses nothing.
func TestDeletingATenantTakesItsUnfinishedFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Put(Scope{TenantID: "acme", ExecutionID: "exec-1"}, "a", "", bytes.NewReader([]byte("whole"))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"acme~bin_1", "acme-2~bin_2"} {
		if err := os.WriteFile(filepath.Join(root, partialDir, name), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.DeleteTenant("acme"); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(filepath.Join(root, partialDir)); err != nil || len(left) != 1 || left[0].Name() != "acme-2~bin_2" {
		t.Errorf("left %v, %v; want the other tenant's alone", left, err)
	}
}

// A tenant's directory may be a link to another disk, where no file can be renamed to.
func TestAFileReachesADirectoryOnAnotherDisk(t *testing.T) {
	t.Parallel()
	elsewhere, err := os.MkdirTemp("/dev/shm", "kilasflow-")
	if err != nil {
		t.Skip("no second file system here")
	}
	t.Cleanup(func() { _ = os.RemoveAll(elsewhere) })
	root := t.TempDir()
	store, err := NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(root, "acme")); err != nil {
		t.Fatal(err)
	}
	files := For(store, "acme", "exec-1")
	reference, err := files.Put("a", "", bytes.NewReader([]byte("whole")))
	if err != nil {
		t.Fatal(err)
	}
	file, _, err := files.Get(reference.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if text, err := io.ReadAll(file); err != nil || string(text) != "whole" {
		t.Errorf("read %q, %v", text, err)
	}
	if left, err := os.ReadDir(filepath.Join(root, partialDir)); err != nil || len(left) != 0 {
		t.Errorf("left %v, %v", left, err)
	}
}

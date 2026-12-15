package binary_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
)

func TestADatastoreFileReadsBackOnlyFromItsOwnTenantAndTable(t *testing.T) {
	t.Parallel()
	created, _ := store(t, 1024)
	id, size, err := created.PutDatastoreFile("tenant-a", "datastore_a", strings.NewReader("invoice"), 0)
	if err != nil {
		t.Fatalf("PutDatastoreFile() error = %v", err)
	}
	if size != int64(len("invoice")) || !strings.HasPrefix(id, "file_") {
		t.Fatalf("PutDatastoreFile() = %q, %d; want a file id and the size written", id, size)
	}
	body, read, err := created.OpenDatastoreFile("tenant-a", "datastore_a", id)
	if err != nil {
		t.Fatalf("OpenDatastoreFile() error = %v", err)
	}
	contents, _ := io.ReadAll(body)
	body.Close()
	if string(contents) != "invoice" || read != size {
		t.Fatalf("read back %q (%d bytes), want the bytes written", contents, read)
	}

	// The id is all a cell carries, so the tenant and the table are part of
	// the path: the same id names nothing anywhere else.
	for name, scope := range map[string][2]string{
		"another tenant":     {"tenant-b", "datastore_a"},
		"another data table": {"tenant-a", "datastore_b"},
	} {
		if _, _, err := created.OpenDatastoreFile(scope[0], scope[1], id); !errors.Is(err, binary.ErrNotFound) {
			t.Errorf("OpenDatastoreFile() from %s error = %v, want ErrNotFound", name, err)
		}
	}
	// An id that is not a segment never becomes a path.
	for _, hostile := range []string{"../datastore_b/" + id, "..", "", "/etc/passwd", ".hidden"} {
		if _, _, err := created.OpenDatastoreFile("tenant-a", "datastore_a", hostile); !errors.Is(err, binary.ErrNotFound) {
			t.Errorf("OpenDatastoreFile(%q) error = %v, want ErrNotFound", hostile, err)
		}
	}
	for _, scope := range [][2]string{{"../tenant-a", "datastore_a"}, {"tenant-a", "../../x"}, {"", "datastore_a"}, {"tenant-a", ""}} {
		if _, _, err := created.PutDatastoreFile(scope[0], scope[1], strings.NewReader("x"), 0); err == nil {
			t.Errorf("PutDatastoreFile(%q, %q) succeeded, want a refusal", scope[0], scope[1])
		}
	}
}

func TestADatastoreFileOverItsLimitIsRefusedAndLeavesNothing(t *testing.T) {
	t.Parallel()
	created, root := store(t, 16)
	directory := filepath.Join(root, "tenant-a", binary.DatastoreFilesDir, "datastore_a")

	// The caller's limit is the bound when it is the smaller one...
	if _, _, err := created.PutDatastoreFile("tenant-a", "datastore_a", bytes.NewReader(make([]byte, 5)), 4); !errors.Is(err, binary.ErrTooLarge) {
		t.Fatalf("PutDatastoreFile() past the caller's limit error = %v, want ErrTooLarge", err)
	}
	// ...and the store's own bound caps a larger one.
	if _, _, err := created.PutDatastoreFile("tenant-a", "datastore_a", bytes.NewReader(make([]byte, 17)), 1<<20); !errors.Is(err, binary.ErrTooLarge) {
		t.Fatalf("PutDatastoreFile() past the store's bound error = %v, want ErrTooLarge", err)
	}
	ids, err := created.DatastoreFileIDs("tenant-a", "datastore_a")
	if err != nil || len(ids) != 0 {
		t.Fatalf("files after refusals = %v (%v), want none", ids, err)
	}
	if _, _, err := created.PutDatastoreFile("tenant-a", "datastore_a", bytes.NewReader(make([]byte, 4)), 4); err != nil {
		t.Fatalf("PutDatastoreFile() at exactly the limit error = %v", err)
	}

	// A body that fails mid-read fails the write with its own error and
	// leaves no partial file.
	failing := io.MultiReader(strings.NewReader("half"), errReader{errors.New("client went away")})
	if _, _, err := created.PutDatastoreFile("tenant-a", "datastore_a", failing, 0); err == nil || !strings.Contains(err.Error(), "client went away") {
		t.Fatalf("PutDatastoreFile() of a failing body error = %v, want the body's own error", err)
	}
	entries, _ := os.ReadDir(directory)
	if len(entries) != 1 {
		t.Fatalf("directory holds %d files, want only the one accepted", len(entries))
	}
}

func TestDeletingDatastoreFilesTakesOnlyThatTable(t *testing.T) {
	t.Parallel()
	created, _ := store(t, 1024)
	put := func(tenant, table string) string {
		t.Helper()
		id, _, err := created.PutDatastoreFile(tenant, table, strings.NewReader(tenant+table), 0)
		if err != nil {
			t.Fatalf("PutDatastoreFile() error = %v", err)
		}
		return id
	}
	one := put("tenant-a", "datastore_a")
	two := put("tenant-a", "datastore_a")
	sibling := put("tenant-a", "datastore_b")
	neighbour := put("tenant-b", "datastore_a")

	if err := created.DeleteDatastoreFile("tenant-a", "datastore_a", one); err != nil {
		t.Fatalf("DeleteDatastoreFile() error = %v", err)
	}
	// Idempotent, and an id that is not a segment removes nothing.
	if err := created.DeleteDatastoreFile("tenant-a", "datastore_a", one); err != nil {
		t.Fatalf("DeleteDatastoreFile() twice error = %v", err)
	}
	if err := created.DeleteDatastoreFile("tenant-a", "datastore_a", "../datastore_b/"+sibling); err != nil {
		t.Fatalf("DeleteDatastoreFile(traversal) error = %v", err)
	}
	ids, _ := created.DatastoreFileIDs("tenant-a", "datastore_a")
	if len(ids) != 1 || ids[0] != two {
		t.Fatalf("files left = %v, want only %s", ids, two)
	}

	if err := created.DeleteDatastoreFiles("tenant-a", "datastore_a"); err != nil {
		t.Fatalf("DeleteDatastoreFiles() error = %v", err)
	}
	if ids, _ := created.DatastoreFileIDs("tenant-a", "datastore_a"); len(ids) != 0 {
		t.Fatalf("files left after dropping the table = %v, want none", ids)
	}
	for _, kept := range []struct{ tenant, table, id string }{
		{"tenant-a", "datastore_b", sibling},
		{"tenant-b", "datastore_a", neighbour},
	} {
		body, _, err := created.OpenDatastoreFile(kept.tenant, kept.table, kept.id)
		if err != nil {
			t.Fatalf("OpenDatastoreFile(%s/%s) error = %v, want it untouched", kept.tenant, kept.table, err)
		}
		body.Close()
	}
}

// Data table files must survive the execution pruner: no execution id can
// name their directory, because the directory's name is not a segment Scope
// accepts. A tenant deletion takes them, and does not count their directory
// as an execution.
func TestDatastoreFilesSurviveExecutionPruningAndGoWithTheirTenant(t *testing.T) {
	t.Parallel()
	created, root := store(t, 1024)
	id, _, err := created.PutDatastoreFile("tenant-a", "datastore_a", strings.NewReader("kept"), 0)
	if err != nil {
		t.Fatalf("PutDatastoreFile() error = %v", err)
	}
	if _, err := created.Put(binary.Scope{TenantID: "tenant-a", ExecutionID: "exec-1"}, "a", "text/plain", strings.NewReader("run")); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if err := created.DeleteExecution(binary.Scope{TenantID: "tenant-a", ExecutionID: binary.DatastoreFilesDir}); err == nil {
		t.Fatal("DeleteExecution() accepted the data table files directory as an execution")
	}
	if err := created.DeleteExecution(binary.Scope{TenantID: "tenant-a", ExecutionID: "exec-1"}); err != nil {
		t.Fatalf("DeleteExecution() error = %v", err)
	}
	body, _, err := created.OpenDatastoreFile("tenant-a", "datastore_a", id)
	if err != nil {
		t.Fatalf("OpenDatastoreFile() after pruning error = %v, want the file to survive", err)
	}
	body.Close()

	if _, err := created.Put(binary.Scope{TenantID: "tenant-a", ExecutionID: "exec-2"}, "a", "text/plain", strings.NewReader("run")); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	removed, err := created.DeleteTenant("tenant-a")
	if err != nil {
		t.Fatalf("DeleteTenant() error = %v", err)
	}
	want := binary.TenantResult{Executions: 1, Files: 2, Bytes: int64(len("kept") + len("run"))}
	if removed != want {
		t.Errorf("DeleteTenant() = %+v, want %+v", removed, want)
	}
	if _, err := os.Stat(filepath.Join(root, "tenant-a")); !os.IsNotExist(err) {
		t.Errorf("tenant directory survives: %v", err)
	}
}

type errReader struct{ err error }

func (reader errReader) Read([]byte) (int, error) { return 0, reader.err }

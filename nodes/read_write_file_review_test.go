package nodes_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// --- Matching cost -------------------------------------------------------------

func TestReadWriteFileMatchesAPathologicalSelectorQuickly(t *testing.T) {
	t.Parallel()

	// A tree 30 folders deep with a file at every level, and selectors of
	// many ** that match none of them: a matcher that retries every way of
	// splitting a path between the ** spends minutes on each file.
	fixture := newFilesFixture(t, 1<<20)
	deep := ""
	for level := 0; level < 30; level++ {
		deep += "d/"
		fixture.tenantFile(t, "tenant-a", deep+"f.txt", []byte("x"))
	}
	for _, selector := range []string{
		"/" + strings.Repeat("**/", 14) + "none.txt",
		"/" + strings.Repeat("**/*/", 15) + "none.txt",
	} {
		started := time.Now()
		out := fixture.mustRun(t, "tenant-a", readAllowingNone(selector))
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("%s took %s, want well under a second", selector, elapsed)
		}
		if len(out) != 0 {
			t.Fatalf("%s matched %#v", selector, out)
		}
	}

	// The same shape that does match finds every file deep enough for it.
	out := fixture.mustRun(t, "tenant-a", readParameters("/"+strings.Repeat("**/*/", 10)+"f.txt"))
	if len(out) != 21 {
		t.Fatalf("matched %d files, want the 21 at least ten folders down", len(out))
	}

	// A run of ** is one **.
	if out := fixture.mustRun(t, "tenant-a", readParameters("/**/**/**/d/f.txt")); len(out) != 30 {
		t.Fatalf("/**/**/**/d/f.txt matched %d files, want all 30", len(out))
	}
	// A selector longer than the bound is refused.
	_, err := fixture.run(t, "tenant-a", readParameters("/"+strings.Repeat("*/", 33)+"f.txt"))
	wantErrorContaining(t, err, "more than 32 folder levels")
}

func TestReadWriteFileRefusesToWalkATreeDeeperThanTheBound(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-a", strings.Repeat("d/", 40)+"f.txt", []byte("x"))
	_, err := fixture.run(t, "tenant-a", readParameters("/**/f.txt"))
	wantErrorContaining(t, err, "more than 32 levels deep")
}

// cancelAfter is a context whose Err reports cancellation from its nth call
// on, so a test can cancel a run in the middle of its walk.
type cancelAfter struct {
	context.Context
	calls atomic.Int64
	after int64
}

func (ctx *cancelAfter) Err() error {
	if ctx.calls.Add(1) > ctx.after {
		return context.Canceled
	}
	return nil
}

func TestReadWriteFileStopsTheWalkWhenTheContextIsCancelled(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	for _, name := range []string{"a/1.txt", "a/2.txt", "b/3.txt", "b/4.txt", "c/5.txt"} {
		fixture.tenantFile(t, "tenant-a", name, []byte("x"))
	}
	// Two calls before the walk (the run and the item), then a few entries.
	ctx := &cancelAfter{Context: context.Background(), after: 4}
	executor := nodes.NewReadWriteFileExecutor(fixture.root, fixture.maxBytes)
	_, err := executor.Execute(ctx, flowNode(t, nodes.ReadWriteFileNodeType, readParameters("/**/*.txt")),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{
			Binaries:  fixture.binaries("tenant-a"),
			Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a"},
		})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Execute() error = %v, want context.Canceled", err)
	}
	if calls := ctx.calls.Load(); calls > 6 {
		t.Fatalf("the walk asked the context %d times after it was cancelled, want it to stop at once", calls)
	}
}

// --- n8n's bracket and no-match behaviour ---------------------------------------

func TestReadWriteFileTreatsBracketsAsLiteralByDefault(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-a", "data/report[1].csv", []byte("bracketed"))
	fixture.tenantFile(t, "tenant-a", "data/report1.csv", []byte("plain"))
	fixture.tenantFile(t, "tenant-a", "data/report2.csv", []byte("two"))
	fixture.tenantFile(t, "tenant-a", "data/(draft).txt", []byte("draft"))
	store := fixture.binaries("tenant-a")

	names := func(out []workflow.Item) string {
		found := make([]string, 0, len(out))
		for _, item := range out {
			found = append(found, item.JSON["fileName"].(string))
		}
		return strings.Join(found, " ")
	}
	// As n8n reads them by default, [ ] and ( ) are the characters themselves,
	// in a plain path and in a pattern.
	out := fixture.mustRun(t, "tenant-a", readParameters("/data/report[1].csv"))
	if names(out) != "report[1].csv" || string(readFile(t, store, out[0].Binary["data"])) != "bracketed" {
		t.Fatalf("/data/report[1].csv read %q", names(out))
	}
	if got := names(fixture.mustRun(t, "tenant-a", readParameters("/data/report[1]*"))); got != "report[1].csv" {
		t.Fatalf("/data/report[1]* matched %q", got)
	}
	if got := names(fixture.mustRun(t, "tenant-a", readParameters("/data/(draft).*"))); got != "(draft).txt" {
		t.Fatalf("/data/(draft).* matched %q", got)
	}
	// With the option off, [ ] is a character class, [! ] a negated one.
	classes := func(selector string) map[string]any {
		return map[string]any{"operation": "read", "fileSelector": selector, "options": map[string]any{"literalBrackets": false}}
	}
	if got := names(fixture.mustRun(t, "tenant-a", classes("/data/report[12].csv"))); got != "report1.csv report2.csv" {
		t.Fatalf("[12] matched %q", got)
	}
	if got := names(fixture.mustRun(t, "tenant-a", classes("/data/report[!1].csv"))); got != "report2.csv" {
		t.Fatalf("[!1] matched %q", got)
	}
	// A miss with brackets in the selector says which way the option points.
	_, err := fixture.run(t, "tenant-a", readParameters("/data/report[3].csv"))
	wantErrorContaining(t, err, "no file(s) found", "turn off Treat Brackets and Parentheses as Literal")
}

func TestReadWriteFileReportsTheFileType(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-a", "in/a.csv", []byte("a,b\n"))
	fixture.tenantFile(t, "tenant-a", "in/b.png", []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	fixture.tenantFile(t, "tenant-a", "in/c.json", []byte("{}"))
	fixture.tenantFile(t, "tenant-a", "in/d.zip", []byte("PK\x03\x04"))
	out := fixture.mustRun(t, "tenant-a", readParameters("/in/*"))
	want := map[string]any{"a.csv": "text", "b.png": "image", "c.json": "json", "d.zip": nil}
	for _, item := range out {
		name := item.JSON["fileName"].(string)
		if got := item.JSON["fileType"]; got != want[name] {
			t.Fatalf("%s fileType = %#v, want %#v", name, got, want[name])
		}
		if _, number := item.JSON["fileSize"].(float64); !number {
			t.Fatalf("%s fileSize = %#v, want a number of bytes", name, item.JSON["fileSize"])
		}
	}
}

// --- The tenant's folder ------------------------------------------------------

func TestReadWriteFileRefusesATenantFolderThatIsALinkToAnother(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-b", "data/private.csv", []byte("b's numbers"))
	// Tenant A's folder is replaced by a link to tenant B's. Both sit inside
	// files.root, so a root opened there would follow the relative link.
	if err := os.Symlink("tenant-b", filepath.Join(fixture.root, "tenant-a")); err != nil {
		t.Fatal(err)
	}
	_, err := fixture.run(t, "tenant-a", readParameters("/data/private.csv"))
	wantErrorContaining(t, err, "tenant's folder is not a folder")

	// A link inside A's own folder into B's is refused by A's root.
	other := newFilesFixture(t, 1<<20)
	other.tenantFile(t, "tenant-b", "data/private.csv", []byte("b's numbers"))
	other.tenantFile(t, "tenant-a", "data/mine.csv", []byte("a's numbers"))
	if err := os.Symlink(filepath.Join("..", "..", "tenant-b", "data", "private.csv"), filepath.Join(other.root, "tenant-a", "data", "theirs.csv")); err != nil {
		t.Fatal(err)
	}
	_, err = other.run(t, "tenant-a", readParameters("/data/theirs.csv"))
	wantErrorContaining(t, err, "escapes")
}

func TestReadWriteFileDoesNotShowTheServersPathToTenants(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	// files.root is a file, so it cannot be created as a folder.
	if err := os.MkdirAll(filepath.Dir(fixture.root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture.root, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := fixture.run(t, "tenant-a", readParameters("/x.txt"))
	wantErrorContaining(t, err, "server's file folder could not be created", "server log")
	if strings.Contains(err.Error(), fixture.root) || strings.Contains(err.Error(), filepath.Dir(fixture.root)) {
		t.Fatalf("error %q shows files.root to the tenant", err)
	}
}

func TestReadWriteFileDeleteTenantFolderRemovesOnlyThatTenant(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-a", "data/mine.csv", []byte("a"))
	fixture.tenantFile(t, "tenant-b", "data/theirs.csv", []byte("b"))
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(fixture.root, "tenant-a", "out")); err != nil {
		t.Fatal(err)
	}
	executor := nodes.NewReadWriteFileExecutor(fixture.root, fixture.maxBytes)
	if err := executor.DeleteTenantFolder("tenant-a"); err != nil {
		t.Fatalf("DeleteTenantFolder() error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(fixture.root, "tenant-a")); !os.IsNotExist(err) {
		t.Fatalf("tenant A's folder survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "tenant-b", "data", "theirs.csv")); err != nil {
		t.Fatalf("tenant B's file went with A's: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.txt")); err != nil {
		t.Fatalf("a link in A's folder was followed: %v", err)
	}
	// A tenant recreated with the same id starts empty.
	_, err := fixture.run(t, "tenant-a", readParameters("/data/mine.csv"))
	wantErrorContaining(t, err, "no file(s) found")
	// Repeating it, a tenant with no folder and no files.root are all fine.
	for _, executor := range []nodes.ReadWriteFileExecutor{executor, nodes.NewReadWriteFileExecutor("", 1)} {
		for _, tenant := range []string{"tenant-a", "missing", "", "../tenant-b"} {
			if err := executor.DeleteTenantFolder(tenant); err != nil {
				t.Fatalf("DeleteTenantFolder(%q) error = %v", tenant, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "tenant-b", "data", "theirs.csv")); err != nil {
		t.Fatalf("tenant B's file went: %v", err)
	}
}

// --- Appends ------------------------------------------------------------------

func TestReadWriteFileConcurrentAppendsStayWithinTheBound(t *testing.T) {
	t.Parallel()

	const bound, chunk, writers = 100, 10, 64
	fixture := newFilesFixture(t, bound)
	store := fixture.binaries("tenant-a")
	reference := putFile(t, store, "chunk", "text/plain", []byte(strings.Repeat("x", chunk)))
	parameters := map[string]any{"operation": "write", "fileName": "/log/app.log", "options": map[string]any{"append": true}}

	var wait sync.WaitGroup
	var succeeded atomic.Int64
	start := make(chan struct{})
	for range writers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			if _, err := fixture.run(t, "tenant-a", parameters, workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}); err == nil {
				succeeded.Add(1)
			}
		}()
	}
	close(start)
	wait.Wait()
	info, err := os.Stat(filepath.Join(fixture.root, "tenant-a", "log", "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > bound || succeeded.Load() != bound/chunk || info.Size() != succeeded.Load()*chunk {
		t.Fatalf("file is %d bytes after %d successful appends, want exactly %d bytes from %d", info.Size(), succeeded.Load(), bound, bound/chunk)
	}
}

package nodes_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// filesFixture is a files.root with a binary store, for one tenant at a time.
type filesFixture struct {
	root     string
	store    *binary.FileStore
	maxBytes int64
}

func newFilesFixture(t *testing.T, maxBytes int64) filesFixture {
	t.Helper()
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	return filesFixture{root: filepath.Join(t.TempDir(), "files"), store: store, maxBytes: maxBytes}
}

func (fixture filesFixture) binaries(tenant string) engine.BinaryStore {
	return binary.For(fixture.store, tenant, "exec-1")
}

// tenantFile writes a file below a tenant's folder, as an operator or an
// earlier run would have left it.
func (fixture filesFixture) tenantFile(t *testing.T, tenant, name string, contents []byte) string {
	t.Helper()
	full := filepath.Join(fixture.root, tenant, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	return full
}

func (fixture filesFixture) run(t *testing.T, tenant string, parameters map[string]any, items ...workflow.Item) ([]workflow.Item, error) {
	t.Helper()
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	executor := nodes.NewReadWriteFileExecutor(fixture.root, fixture.maxBytes)
	output, err := executor.Execute(context.Background(), flowNode(t, nodes.ReadWriteFileNodeType, parameters),
		workflow.NodeInput{"main": items}, engine.Request{
			Binaries:  fixture.binaries(tenant),
			Execution: engine.ExecutionContext{ID: "exec-1", TenantID: tenant},
		})
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func (fixture filesFixture) mustRun(t *testing.T, tenant string, parameters map[string]any, items ...workflow.Item) []workflow.Item {
	t.Helper()
	out, err := fixture.run(t, tenant, parameters, items...)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	return out
}

func readParameters(selector string) map[string]any {
	return map[string]any{"operation": "read", "fileSelector": selector}
}

// readAllowingNone is a read that returns no items, rather than failing, when
// nothing matches: n8n's version 1 behaviour.
func readAllowingNone(selector string) map[string]any {
	return map[string]any{"operation": "read", "fileSelector": selector, "options": map[string]any{"allowNoMatch": true}}
}

func wantErrorContaining(t *testing.T, err error, needles ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("Execute() succeeded, want an error containing %q", needles)
	}
	for _, needle := range needles {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("error %q does not contain %q", err, needle)
		}
	}
}

// --- Disabled by default -------------------------------------------------------

func TestReadWriteFileRefusesWhenTheServerHasNoFilesRoot(t *testing.T) {
	t.Parallel()

	// The registered executor, built the way a server without files.root
	// builds it: no option at all.
	executor := flowExecutor(t, nodes.ReadWriteFileExecutorID)
	for _, operation := range []string{"read", "write"} {
		_, err := executor.Execute(context.Background(),
			flowNode(t, nodes.ReadWriteFileNodeType, map[string]any{"operation": operation, "fileSelector": "/data/*.csv", "fileName": "/data/x.csv"}),
			workflow.NodeInput{"main": {{JSON: map[string]any{}}}},
			engine.Request{Binaries: binaryStore(t), Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a"}})
		wantErrorContaining(t, err, "this server does not allow file access", "files.root", "KILASFLOW_FILES_ROOT")
	}

	// An empty root given explicitly is the same refusal.
	fixture := newFilesFixture(t, 1<<20)
	fixture.root = "  "
	_, err := fixture.run(t, "tenant-a", readParameters("/x"))
	wantErrorContaining(t, err, "this server does not allow file access")
}

func TestReadWriteFileRunsWhenTheServerGivesItARoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "tenant-a"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tenant-a", "hello.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlGuard(), nil, nil, nil, nodes.WithFilesRoot(root, 1<<20)); err != nil {
		t.Fatal(err)
	}
	executor, _ := executors.Lookup(nodes.ReadWriteFileExecutorID)
	output, err := executor.Execute(context.Background(), flowNode(t, nodes.ReadWriteFileNodeType, readParameters("/hello.txt")),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}},
		engine.Request{Binaries: binaryStore(t), Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "tenant-a"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 1 || output[0][0].JSON["fileName"] != "hello.txt" {
		t.Fatalf("output = %#v, want hello.txt", output[0])
	}
}

func TestReadWriteFileNeedsATenant(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	for _, tenant := range []string{"", "..", "a/b"} {
		executor := nodes.NewReadWriteFileExecutor(fixture.root, fixture.maxBytes)
		_, err := executor.Execute(context.Background(), flowNode(t, nodes.ReadWriteFileNodeType, readParameters("/x")),
			workflow.NodeInput{"main": {{JSON: map[string]any{}}}},
			engine.Request{Binaries: binaryStore(t), Execution: engine.ExecutionContext{ID: "exec-1", TenantID: tenant}})
		wantErrorContaining(t, err, "needs a tenant")
	}
	if entries, _ := os.ReadDir(fixture.root); len(entries) != 0 {
		t.Fatalf("files.root holds %d entries after refused runs, want none", len(entries))
	}
}

// --- Traversal and escapes -----------------------------------------------------

func TestReadWriteFileRefusesPathsThatClimbOutOfTheTenantFolder(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-a", "inside.txt", []byte("mine"))
	// A file beside files.root, which ../ from the tenant's folder would reach.
	if err := os.MkdirAll(fixture.root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(fixture.root), "secret.txt"), []byte("host"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, selector := range []string{"../secret.txt", "/../../secret.txt", "data/../../secret.txt", `..\..\secret.txt`, "../*", "/../**/*.txt", ".."} {
		_, err := fixture.run(t, "tenant-a", readParameters(selector))
		wantErrorContaining(t, err, "leads outside the tenant's folder")
	}

	store := fixture.binaries("tenant-a")
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": putFile(t, store, "x", "text/plain", []byte("payload"))}}
	for _, name := range []string{"../escaped.txt", "/../../escaped.txt", "a/../../../escaped.txt"} {
		_, err := fixture.run(t, "tenant-a", map[string]any{"operation": "write", "fileName": name}, item)
		wantErrorContaining(t, err, "leads outside the tenant's folder")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(fixture.root), "escaped.txt")); !os.IsNotExist(err) {
		t.Fatalf("a refused write left a file outside the folder: %v", err)
	}

	// A climb that comes back down stays inside and is fine.
	out := fixture.mustRun(t, "tenant-a", readParameters("/data/../inside.txt"))
	if len(out) != 1 || out[0].JSON["fileName"] != "inside.txt" {
		t.Fatalf("output = %#v, want inside.txt", out)
	}
}

func TestReadWriteFileReadsAnAbsolutePathInsideTheTenantFolderNotTheHost(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	// A real host file, named by its absolute path.
	hostFile := filepath.Join(t.TempDir(), "host-only.txt")
	if err := os.WriteFile(hostFile, []byte("host secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := fixture.mustRun(t, "tenant-a", readAllowingNone(hostFile))
	if len(out) != 0 {
		t.Fatalf("reading %s from a tenant returned %#v, want nothing: the path is inside the tenant's folder", hostFile, out)
	}

	// The same absolute path, created inside the folder, is what is read.
	fixture.tenantFile(t, "tenant-a", strings.TrimPrefix(filepath.ToSlash(hostFile), "/"), []byte("tenant copy"))
	out = fixture.mustRun(t, "tenant-a", readParameters(hostFile))
	if len(out) != 1 || string(readFile(t, fixture.binaries("tenant-a"), out[0].Binary["data"])) != "tenant copy" {
		t.Fatalf("output = %#v, want the tenant's copy", out)
	}

	// A drive letter is refused rather than read as a folder named "C:".
	_, err := fixture.run(t, "tenant-a", readParameters(`C:\Users\me\file.csv`))
	wantErrorContaining(t, err, "names a drive")
}

func TestReadWriteFileRefusesSymbolicLinksThatLeadOut(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("not yours"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.tenantFile(t, "tenant-a", "data/ok.txt", []byte("ok"))
	folder := filepath.Join(fixture.root, "tenant-a")
	if err := os.Symlink(outsideFile, filepath.Join(folder, "data", "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(folder, "outdir")); err != nil {
		t.Fatal(err)
	}

	// Named directly, through a linked folder, and matched by a glob.
	for _, selector := range []string{"/data/link.txt", "/outdir/outside.txt", "/data/*.txt", "/outdir/*.txt"} {
		_, err := fixture.run(t, "tenant-a", readParameters(selector))
		wantErrorContaining(t, err, "escapes")
	}
	// ** does not follow a link to a folder, so the outside file is never
	// listed, and the link to a file is refused when reached.
	_, err := fixture.run(t, "tenant-a", readAllowingNone("/**/outside.txt"))
	if err != nil {
		t.Fatalf("** walking past a linked folder: %v", err)
	}

	// Writing through either link is refused and the outside file is intact.
	store := fixture.binaries("tenant-a")
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": putFile(t, store, "x", "text/plain", []byte("overwrite"))}}
	for _, name := range []string{"/data/link.txt", "/outdir/outside.txt", "/outdir/new.txt"} {
		for _, appendTo := range []bool{false, true} {
			_, err := fixture.run(t, "tenant-a", map[string]any{"operation": "write", "fileName": name, "options": map[string]any{"append": appendTo}}, item)
			wantErrorContaining(t, err, "escapes")
		}
	}
	if contents, _ := os.ReadFile(outsideFile); string(contents) != "not yours" {
		t.Fatalf("outside file = %q after refused writes", contents)
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("a write through a linked folder created a file outside: %v", err)
	}
}

func TestReadWriteFileKeepsTenantsApart(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-b", "data/private.csv", []byte("b's numbers"))
	fixture.tenantFile(t, "tenant-a", "data/mine.csv", []byte("a's numbers"))

	// The same path names tenant A's own folder.
	out := fixture.mustRun(t, "tenant-a", readParameters("/data/*.csv"))
	if len(out) != 1 || out[0].JSON["fileName"] != "mine.csv" {
		t.Fatalf("tenant A read %#v, want only its own mine.csv", out)
	}
	if out := fixture.mustRun(t, "tenant-a", readAllowingNone("/data/private.csv")); len(out) != 0 {
		t.Fatalf("tenant A read tenant B's file: %#v", out)
	}
	// Naming B's folder by climbing is refused, and so is a link to it.
	_, err := fixture.run(t, "tenant-a", readParameters("/../tenant-b/data/private.csv"))
	wantErrorContaining(t, err, "leads outside")
	if err := os.Symlink(filepath.Join(fixture.root, "tenant-b"), filepath.Join(fixture.root, "tenant-a", "b")); err != nil {
		t.Fatal(err)
	}
	_, err = fixture.run(t, "tenant-a", readParameters("/b/data/private.csv"))
	wantErrorContaining(t, err, "escapes")

	// A write by A lands in A's folder only.
	store := fixture.binaries("tenant-a")
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": putFile(t, store, "x", "text/plain", []byte("from a"))}}
	fixture.mustRun(t, "tenant-a", map[string]any{"operation": "write", "fileName": "/data/private.csv"}, item)
	if contents, _ := os.ReadFile(filepath.Join(fixture.root, "tenant-b", "data", "private.csv")); string(contents) != "b's numbers" {
		t.Fatalf("tenant B's file = %q after tenant A wrote the same path", contents)
	}
	if contents, _ := os.ReadFile(filepath.Join(fixture.root, "tenant-a", "data", "private.csv")); string(contents) != "from a" {
		t.Fatalf("tenant A's file = %q", contents)
	}
}

// --- Read ----------------------------------------------------------------------

func TestReadWriteFileReadsEveryFileAGlobMatchesAsItsOwnItem(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-a", "data/b.csv", []byte("b,2\n"))
	fixture.tenantFile(t, "tenant-a", "data/a.csv", []byte("a,1\n"))
	fixture.tenantFile(t, "tenant-a", "data/notes.txt", []byte("skip"))
	fixture.tenantFile(t, "tenant-a", "data/sub/c.csv", []byte("deeper"))
	fixture.tenantFile(t, "tenant-a", "data/sub/deep/d.csv", []byte("deepest"))

	input := workflow.Item{JSON: map[string]any{"run": 1}, Paired: &workflow.PairedItem{SourceNodeID: "trigger", ItemIndex: 3}}
	out := fixture.mustRun(t, "tenant-a", readParameters("/data/*.csv"), input)
	if len(out) != 2 {
		t.Fatalf("matched %d files, want a.csv and b.csv: %#v", len(out), out)
	}
	store := fixture.binaries("tenant-a")
	for index, want := range []struct{ name, contents string }{{"a.csv", "a,1\n"}, {"b.csv", "b,2\n"}} {
		got := out[index]
		if got.JSON["fileName"] != want.name || got.JSON["directory"] != "/data" || got.JSON["fileExtension"] != "csv" ||
			got.JSON["mimeType"] != "text/csv; charset=utf-8" || got.JSON["fileSize"] != float64(len(want.contents)) {
			t.Fatalf("item %d JSON = %#v", index, got.JSON)
		}
		if _, carried := got.JSON["run"]; carried {
			t.Fatalf("item %d carried the input's JSON: %#v", index, got.JSON)
		}
		if string(readFile(t, store, got.Binary["data"])) != want.contents || got.Binary["data"].FileName != want.name {
			t.Fatalf("item %d binary = %#v", index, got.Binary)
		}
		if got.Paired == nil || got.Paired.SourceNodeID != "trigger" || got.Paired.ItemIndex != 3 {
			t.Fatalf("item %d paired = %#v, want the input item's lineage", index, got.Paired)
		}
	}

	// ** reaches every depth, the folder itself included.
	out = fixture.mustRun(t, "tenant-a", readParameters("/data/**/*.csv"))
	names := make([]string, 0, len(out))
	for _, item := range out {
		names = append(names, fmt.Sprint(item.JSON["directory"], "/", item.JSON["fileName"]))
	}
	if strings.Join(names, " ") != "/data/a.csv /data/b.csv /data/sub/c.csv /data/sub/deep/d.csv" {
		t.Fatalf("** matched %v", names)
	}
	// ? matches one character within a name.
	if out := fixture.mustRun(t, "tenant-a", readParameters("/data/a?csv")); len(out) != 1 || out[0].JSON["fileName"] != "a.csv" {
		t.Fatalf("a?csv matched %#v", out)
	}
	// A selector matching nothing fails the item, as n8n's 1.1 does, unless
	// Allow No Match (n8n's 1) asks for no items instead.
	for _, selector := range []string{"/nowhere/*.csv", "/data/missing.csv"} {
		_, err := fixture.run(t, "tenant-a", readParameters(selector))
		wantErrorContaining(t, err, "no file(s) found", selector, "Allow no match")
		if out := fixture.mustRun(t, "tenant-a", readAllowingNone(selector)); len(out) != 0 {
			t.Fatalf("%s matched %#v", selector, out)
		}
	}
}

func TestReadWriteFileReadOptionsAndPerItemSelectors(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-a", "in/one.bin", []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	fixture.tenantFile(t, "tenant-a", "in/two.txt", []byte("two"))

	out := fixture.mustRun(t, "tenant-a", map[string]any{
		"operation": "read", "fileSelector": expr("{{ '/in/' + $json.name }}"),
		"options": map[string]any{"dataPropertyName": "file", "fileName": expr("{{ 'renamed-' + $json.name }}"), "fileExtension": "dat"},
	}, workflow.Item{JSON: map[string]any{"name": "one.bin"}}, workflow.Item{JSON: map[string]any{"name": "two.txt"}})
	if len(out) != 2 {
		t.Fatalf("output = %#v", out)
	}
	if out[0].JSON["fileName"] != "renamed-one.bin" || out[0].JSON["fileExtension"] != "dat" || out[0].JSON["mimeType"] != "image/png" {
		t.Fatalf("first item = %#v, want the renamed file with its type sniffed from the bytes", out[0].JSON)
	}
	if _, found := out[1].Binary["file"]; !found || out[1].JSON["fileName"] != "renamed-two.txt" {
		t.Fatalf("second item = %#v, want the file in the binary field file", out[1])
	}
	out = fixture.mustRun(t, "tenant-a", map[string]any{"operation": "read", "fileSelector": "/in/two.txt", "options": map[string]any{"mimeType": "application/x-custom"}})
	if out[0].JSON["mimeType"] != "application/x-custom" || out[0].Binary["data"].MediaType != "application/x-custom" {
		t.Fatalf("mimeType option ignored: %#v", out[0])
	}
}

func TestReadWriteFileReadIsBounded(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 16)
	fixture.tenantFile(t, "tenant-a", "exact.txt", bytes.Repeat([]byte("x"), 16))
	fixture.tenantFile(t, "tenant-a", "big/over.txt", bytes.Repeat([]byte("x"), 17))

	if out := fixture.mustRun(t, "tenant-a", readParameters("/exact.txt")); len(out) != 1 || out[0].JSON["fileSize"] != float64(16) {
		t.Fatalf("a file exactly at the bound: %#v", out)
	}
	_, err := fixture.run(t, "tenant-a", readParameters("/big/*.txt"))
	wantErrorContaining(t, err, "/big/over.txt is 17 bytes", "binary.max_bytes")

	// More matches than a read may return is refused, not cut short.
	many := newFilesFixture(t, 1<<20)
	for index := 0; index <= 1000; index++ {
		many.tenantFile(t, "tenant-a", fmt.Sprintf("many/f%04d.txt", index), []byte("x"))
	}
	_, err = many.run(t, "tenant-a", readParameters("/many/*.txt"))
	wantErrorContaining(t, err, "matches more than 1000 files")
	if out := many.mustRun(t, "tenant-a", readParameters("/many/f0*.txt")); len(out) != 1000 {
		t.Fatalf("read %d of the 1000 files a narrower selector matches", len(out))
	}
}

func TestReadWriteFileRefusesSelectorsItCannotMatchFaithfully(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	fixture.tenantFile(t, "tenant-a", "data/a.csv", []byte("a"))
	_, err := fixture.run(t, "tenant-a", readParameters("/data/*.{csv,txt}"))
	wantErrorContaining(t, err, "{a,b} alternatives")
	classes := func(selector string) map[string]any {
		return map[string]any{"operation": "read", "fileSelector": selector, "options": map[string]any{"literalBrackets": false}}
	}
	_, err = fixture.run(t, "tenant-a", classes("/data/[a.csv"))
	wantErrorContaining(t, err, "not a valid pattern")
	_, err = fixture.run(t, "tenant-a", classes("/data/(a|b).csv"))
	wantErrorContaining(t, err, "(a|b) group")
	_, err = fixture.run(t, "tenant-a", readParameters("/data"))
	wantErrorContaining(t, err, "not a regular file")
	_, err = fixture.run(t, "tenant-a", readParameters(""))
	wantErrorContaining(t, err, "path is empty")
}

// --- Write ---------------------------------------------------------------------

func TestReadWriteFileWritesThenReadsBackTheExactBytes(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	store := fixture.binaries("tenant-a")
	payload := []byte{0x00, 0xff, 0x10, '\n', 'r', 0xc3, 0x28, 0x00}
	reference := putFile(t, store, "report.bin", "application/octet-stream", payload)
	input := workflow.Item{
		JSON:   map[string]any{"keep": "me"},
		Binary: map[string]workflow.BinaryRef{"file": reference},
		Paired: &workflow.PairedItem{SourceNodeID: "src", ItemIndex: 2},
	}
	out := fixture.mustRun(t, "tenant-a", map[string]any{
		"operation": "write", "fileName": expr("{{ '/data/n8n/out/' + $json.keep + '.bin' }}"), "dataPropertyName": "file",
	}, input)
	if len(out) != 1 || out[0].JSON["keep"] != "me" || out[0].JSON["fileName"] != "/data/n8n/out/me.bin" {
		t.Fatalf("write output = %#v", out)
	}
	if out[0].Binary["file"] != reference || out[0].Paired == nil || out[0].Paired.ItemIndex != 2 {
		t.Fatalf("write output lost the item's binary or lineage: %#v", out[0])
	}
	if _, touched := input.JSON["fileName"]; touched {
		t.Fatal("the write changed its input item's JSON")
	}
	onDisk, err := os.ReadFile(filepath.Join(fixture.root, "tenant-a", "data", "n8n", "out", "me.bin"))
	if err != nil || !bytes.Equal(onDisk, payload) {
		t.Fatalf("on disk = %v (%v), want %v", onDisk, err, payload)
	}
	info, _ := os.Stat(filepath.Join(fixture.root, "tenant-a", "data", "n8n", "out", "me.bin"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, want 0600", info.Mode().Perm())
	}

	read := fixture.mustRun(t, "tenant-a", readParameters("/data/n8n/out/me.bin"))
	if len(read) != 1 || !bytes.Equal(readFile(t, store, read[0].Binary["data"]), payload) {
		t.Fatalf("read back = %#v", read)
	}

	// Writing again replaces the file rather than adding to it.
	shorter := putFile(t, store, "x", "text/plain", []byte("v2"))
	fixture.mustRun(t, "tenant-a", map[string]any{"operation": "write", "fileName": "/data/n8n/out/me.bin"},
		workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": shorter}})
	if onDisk, _ := os.ReadFile(filepath.Join(fixture.root, "tenant-a", "data", "n8n", "out", "me.bin")); string(onDisk) != "v2" {
		t.Fatalf("overwrite left %q", onDisk)
	}
}

func TestReadWriteFileAppendsToAnExistingFile(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 12)
	store := fixture.binaries("tenant-a")
	line := func(text string) workflow.Item {
		return workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": putFile(t, store, "line", "text/plain", []byte(text))}}
	}
	parameters := map[string]any{"operation": "write", "fileName": "/log/app.log", "options": map[string]any{"append": true}}
	fixture.mustRun(t, "tenant-a", parameters, line("one\n"), line("two\n"))
	fixture.mustRun(t, "tenant-a", parameters, line("six\n"))
	path := filepath.Join(fixture.root, "tenant-a", "log", "app.log")
	if onDisk, _ := os.ReadFile(path); string(onDisk) != "one\ntwo\nsix\n" {
		t.Fatalf("appended file = %q", onDisk)
	}
	// An append that would take the file past binary.max_bytes is refused
	// and leaves it as it was.
	_, err := fixture.run(t, "tenant-a", parameters, line("x"))
	wantErrorContaining(t, err, "larger than 12 bytes")
	if onDisk, _ := os.ReadFile(path); string(onDisk) != "one\ntwo\nsix\n" {
		t.Fatalf("refused append changed the file to %q", onDisk)
	}
}

func TestReadWriteFileWriteErrors(t *testing.T) {
	t.Parallel()

	fixture := newFilesFixture(t, 1<<20)
	store := fixture.binaries("tenant-a")
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": putFile(t, store, "x", "text/plain", []byte("x"))}}

	_, err := fixture.run(t, "tenant-a", map[string]any{"operation": "write", "fileName": "/out.txt", "dataPropertyName": "missing"}, item)
	wantErrorContaining(t, err, `no binary field "missing"`)
	_, err = fixture.run(t, "tenant-a", map[string]any{"operation": "write", "fileName": "/"}, item)
	wantErrorContaining(t, err, "names the tenant's folder itself")
	_, err = fixture.run(t, "tenant-a", map[string]any{"operation": "write", "fileName": ""}, item)
	wantErrorContaining(t, err, "path is empty")
	fixture.tenantFile(t, "tenant-a", "dir/inner.txt", []byte("x"))
	_, err = fixture.run(t, "tenant-a", map[string]any{"operation": "write", "fileName": "/dir"}, item)
	wantErrorContaining(t, err, "could not be opened for writing")
	// The second item fails, naming it.
	_, err = fixture.run(t, "tenant-a", map[string]any{"operation": "write", "fileName": "/ok.txt"}, item, workflow.Item{JSON: map[string]any{}})
	wantErrorContaining(t, err, "item 2", `no binary field "data"`)
}

func TestReadWriteFileValidatesOperationAndOptions(t *testing.T) {
	t.Parallel()

	compile := func(parameters map[string]any) error {
		return flowNode(t, nodes.ReadWriteFileNodeType, parameters).Definition.Validate(workflow.Node{Parameters: parameters})
	}
	if err := compile(map[string]any{"operation": "delete"}); err == nil || !strings.Contains(err.Error(), "read or write") {
		t.Fatalf("operation delete: %v", err)
	}
	if err := compile(map[string]any{"operation": "write", "options": map[string]any{"mimeType": "x"}}); err == nil || !strings.Contains(err.Error(), `"mimeType"`) {
		t.Fatalf("a read option on a write: %v", err)
	}
	if err := compile(map[string]any{"operation": "read", "options": map[string]any{"append": true}}); err == nil {
		t.Fatal("a write option on a read was accepted")
	}
	if err := compile(map[string]any{"operation": "read", "fileSelector": "/x", "options": map[string]any{"dataPropertyName": "f"}}); err != nil {
		t.Fatalf("a valid read: %v", err)
	}
}

// A tenant's command may close a folder to the user the server runs as too.
func TestDeletingATenantsFolderOpensWhatIsClosed(t *testing.T) {
	root := t.TempDir()
	shut := filepath.Join(root, "acme", "a", "b")
	if err := os.MkdirAll(shut, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shut, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{shut, filepath.Dir(shut), filepath.Join(root, "acme")} {
		if err := os.Chmod(folder, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := nodes.NewReadWriteFileExecutor(root, 1<<20).DeleteTenantFolder("acme"); err != nil {
		t.Error(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "acme")); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
}

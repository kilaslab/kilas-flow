package datastore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// pdfBytes opens like a PDF, which is all the sniffer reads.
var pdfBytes = []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")

// pngBytes is the PNG signature and the start of an IHDR chunk.
var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")

var htmlBytes = []byte("<!DOCTYPE html><html><body><script>alert(document.cookie)</script></body></html>")

// fileFixture is an engine with file storage on a fresh directory, and one
// table holding a file column "doc" beside a string "title".
type fileFixture struct {
	db     *database.DB
	eng    *Engine
	store  *binary.FileStore
	root   string
	ds     *Datastore
	tenant string
	errs   []error
}

func newFileFixture(t *testing.T, drv testDriver, limit int64, accept ...string) *fileFixture {
	t.Helper()
	db, eng := drv.open(t, "")
	root := t.TempDir()
	store, err := binary.NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	fx := &fileFixture{db: db, eng: eng, store: store, root: root, tenant: "tenant-files"}
	eng.SetFileStorage(store, limit, func(err error) { fx.errs = append(fx.errs, err) })
	fx.ds = fx.create(t, "documents", accept...)
	return fx
}

func (fx *fileFixture) create(t *testing.T, name string, accept ...string) *Datastore {
	t.Helper()
	ds, err := fx.eng.Create(context.Background(), fx.tenant, name, []ColumnInput{
		{Name: "title", Type: "string"},
		{Name: "doc", Type: "file", Accept: accept},
	})
	if err != nil {
		t.Fatalf("Create %s: %v", name, err)
	}
	trackPhysical(t, fx.db, ds.Table)
	return ds
}

func (fx *fileFixture) row(t *testing.T, ds *Datastore, title string) int64 {
	t.Helper()
	row, err := fx.eng.Insert(context.Background(), fx.tenant, ds.ID, map[string]any{"title": title})
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	return row["id"].(int64)
}

func (fx *fileFixture) put(t *testing.T, ds *Datastore, rowID int64, name, claimed string, body []byte) FileMeta {
	t.Helper()
	row, err := fx.eng.PutFile(context.Background(), fx.tenant, ds.ID, rowID, "doc",
		FileUpload{Name: name, ContentType: claimed, Body: bytes.NewReader(body)})
	if err != nil {
		t.Fatalf("PutFile %s: %v", name, err)
	}
	meta, ok := FileMetaOf(row["doc"])
	if !ok {
		t.Fatalf("PutFile answered a row whose doc is %#v, want file metadata", row["doc"])
	}
	return meta
}

func (fx *fileFixture) onDisk(t *testing.T, ds *Datastore) []string {
	t.Helper()
	ids, err := fx.store.DatastoreFileIDs(fx.tenant, ds.ID)
	if err != nil {
		t.Fatalf("DatastoreFileIDs: %v", err)
	}
	slices.Sort(ids)
	return ids
}

func sorted(ids ...string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

func TestFileColumnDefinitions(t *testing.T) {
	ctx := context.Background()
	_, eng := testDrivers()[0].open(t, "")
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	eng.SetFileStorage(store, 0, nil)
	if got := eng.MaxFileBytes(); got != DefaultMaxFileBytes {
		t.Errorf("MaxFileBytes with no bound = %d, want the default %d", got, DefaultMaxFileBytes)
	}
	refused := []struct {
		name  string
		col   ColumnInput
		field string
		says  string
	}{
		{"unique", ColumnInput{Name: "doc", Type: "file", Unique: true}, "columns[0].unique", "cannot be unique"},
		{"required", ColumnInput{Name: "doc", Type: "file", Required: true}, "columns[0].required", "cannot be required"},
		{"default", ColumnInput{Name: "doc", Type: "file", Default: "x"}, "columns[0].default", "cannot have a default"},
		{"options", ColumnInput{Name: "doc", Type: "file", Options: []string{"a"}}, "columns[0].options", "only an options column"},
		{"references", ColumnInput{Name: "doc", Type: "file", References: "ds_x"}, "columns[0].references", "only a reference column"},
		{"accept on a string", ColumnInput{Name: "doc", Type: "string", Accept: []string{"image/png"}}, "columns[0].accept", ""},
		{"accept not a type", ColumnInput{Name: "doc", Type: "file", Accept: []string{"pdf"}}, "columns[0].accept", "is not a media type"},
		{"accept twice through an alias", ColumnInput{Name: "doc", Type: "file", Accept: []string{"image/jpeg", "IMAGE/JPG"}}, "columns[0].accept", "twice"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			_, err := eng.Create(ctx, "tenant-1", "t-"+strings.ReplaceAll(tc.name, " ", "-"), []ColumnInput{tc.col})
			var field *fielderr.Error
			if !errors.As(err, &field) || field.Field != tc.field {
				t.Fatalf("Create = %v, want a refusal on %s", err, tc.field)
			}
			if !strings.Contains(field.Message, tc.says) {
				t.Errorf("message %q does not say %q", field.Message, tc.says)
			}
		})
	}

	ds, err := eng.Create(ctx, "tenant-1", "uploads", []ColumnInput{
		{Name: "doc", Type: "file", Accept: []string{" Application/PDF ", "image/*", "image/jpg"}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := eng.GetDatastore(ctx, "tenant-1", ds.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"application/pdf", "image/*", "image/jpeg"}; !slices.Equal(got.Columns[0].Accept, want) {
		t.Errorf("stored accept = %v, want %v (trimmed, lower-cased, alias folded, order kept)", got.Columns[0].Accept, want)
	}
	if err := eng.SetColumnUnique(ctx, "tenant-1", ds.ID, "doc", true); err == nil || !strings.Contains(err.Error(), "file column cannot be unique") {
		t.Errorf("SetColumnUnique on a file column = %v, want a refusal", err)
	}

	// Without storage: a new file column is refused and names the setting;
	// a table that already has one keeps taking other columns.
	eng.SetFileStorage(nil, 0, nil)
	_, err = eng.Create(ctx, "tenant-1", "no-storage", []ColumnInput{{Name: "title", Type: "string"}, {Name: "doc", Type: "file"}})
	var field *fielderr.Error
	if !errors.As(err, &field) || field.Field != "columns[1].type" || !strings.Contains(field.Message, "binary.root") {
		t.Fatalf("Create without storage = %v, want a refusal on columns[1].type naming binary.root", err)
	}
	err = eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "scan", Type: "file"})
	if !errors.As(err, &field) || field.Field != "type" || !strings.Contains(field.Message, "KILASFLOW_BINARY_ROOT") {
		t.Fatalf("AddColumn without storage = %v, want a refusal on type", err)
	}
	if err := eng.AddColumn(ctx, "tenant-1", ds.ID, ColumnInput{Name: "note", Type: "string"}); err != nil {
		t.Fatalf("AddColumn of a string beside an existing file column without storage: %v", err)
	}
	if _, err := eng.PutFile(ctx, "tenant-1", ds.ID, 1, "doc", FileUpload{Body: bytes.NewReader(pdfBytes)}); !errors.Is(err, ErrFileStorageUnavailable) {
		t.Errorf("PutFile without storage = %v, want ErrFileStorageUnavailable", err)
	}
	if _, _, err := eng.OpenFile(ctx, "tenant-1", ds.ID, 1, "doc"); !errors.Is(err, ErrFileStorageUnavailable) {
		t.Errorf("OpenFile without storage = %v, want ErrFileStorageUnavailable", err)
	}
	if eng.MaxFileBytes() != 0 {
		t.Errorf("MaxFileBytes without storage = %d, want 0", eng.MaxFileBytes())
	}
}

func TestFileCellRoundTrip(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			fx := newFileFixture(t, drv, 1<<10)
			id := fx.row(t, fx.ds, "contract")

			sum := sha256.Sum256(pdfBytes)
			meta := fx.put(t, fx.ds, id, `C:\Users\me\contract "final".pdf`, "text/plain", pdfBytes)
			want := FileMeta{ID: meta.ID, Name: `contract "final".pdf`, Size: int64(len(pdfBytes)),
				MimeType: "application/pdf", SHA256: hex.EncodeToString(sum[:])}
			if meta != want {
				t.Errorf("metadata = %+v, want %+v (the bytes decide the type, the path is dropped)", meta, want)
			}

			row, err := fx.eng.Get(ctx, fx.tenant, fx.ds.ID, id)
			if err != nil {
				t.Fatal(err)
			}
			cell, ok := row["doc"].(map[string]any)
			if !ok {
				t.Fatalf("Get doc = %#v, want the metadata map", row["doc"])
			}
			if len(cell) != 5 || cell["id"] != meta.ID || cell["sha256"] != want.SHA256 || cell["mimeType"] != "application/pdf" {
				t.Errorf("Get doc = %#v, want exactly id, name, size, mimeType and sha256", cell)
			}
			page, err := fx.eng.List(ctx, fx.tenant, fx.ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := FileMetaOf(page.Rows[0]["doc"]); got != meta {
				t.Errorf("List doc = %+v, want %+v", got, meta)
			}

			body, opened, err := fx.eng.OpenFile(ctx, fx.tenant, fx.ds.ID, id, "DOC")
			if err != nil {
				t.Fatalf("OpenFile: %v", err)
			}
			read, _ := io.ReadAll(body)
			body.Close()
			if !bytes.Equal(read, pdfBytes) || opened != meta {
				t.Errorf("OpenFile = %q, %+v; want the uploaded bytes and their metadata", read, opened)
			}

			// Replacing removes the old file once the new cell committed.
			second := fx.put(t, fx.ds, id, "scan.png", "", pngBytes)
			if second.ID == meta.ID || second.MimeType != "image/png" {
				t.Errorf("replacement = %+v, want a new id and image/png", second)
			}
			if got := fx.onDisk(t, fx.ds); !slices.Equal(got, []string{second.ID}) {
				t.Errorf("files on disk after a replace = %v, want only %s", got, second.ID)
			}

			// Clearing empties the cell and removes the file; clearing again
			// is not an error.
			for range 2 {
				row, err := fx.eng.ClearFile(ctx, fx.tenant, fx.ds.ID, id, "doc")
				if err != nil {
					t.Fatalf("ClearFile: %v", err)
				}
				if row["doc"] != nil {
					t.Errorf("doc after a clear = %#v, want nil", row["doc"])
				}
			}
			if got := fx.onDisk(t, fx.ds); len(got) != 0 {
				t.Errorf("files on disk after a clear = %v, want none", got)
			}
			if _, _, err := fx.eng.OpenFile(ctx, fx.tenant, fx.ds.ID, id, "doc"); !errors.Is(err, ErrFileNotFound) {
				t.Errorf("OpenFile of a cleared cell = %v, want ErrFileNotFound", err)
			}
			if len(fx.errs) != 0 {
				t.Errorf("cleanup errors: %v", fx.errs)
			}
		})
	}
}

func TestFileUploadsAreRefusedBeforeAnythingIsKept(t *testing.T) {
	ctx := context.Background()
	fx := newFileFixture(t, testDrivers()[0], 64, "application/pdf", "image/*")
	id := fx.row(t, fx.ds, "x")
	put := func(column string, rowID int64, claimed string, body []byte) error {
		_, err := fx.eng.PutFile(ctx, fx.tenant, fx.ds.ID, rowID, column, FileUpload{Name: "f", ContentType: claimed, Body: bytes.NewReader(body)})
		return err
	}

	var tooLarge *FileTooLargeError
	if err := put("doc", id, "application/pdf", append(slices.Clone(pdfBytes), make([]byte, 64)...)); !errors.As(err, &tooLarge) || tooLarge.Limit != 64 {
		t.Errorf("an upload past the bound = %v, want a FileTooLargeError naming 64", err)
	}
	// Past the bound only after the first 512 bytes, where the head check
	// cannot see it: the store's own bound refuses it.
	fx.eng.SetFileStorage(fx.store, 600, nil)
	if err := put("doc", id, "", append(slices.Clone(pdfBytes), make([]byte, 600)...)); !errors.As(err, &tooLarge) || tooLarge.Limit != 600 {
		t.Errorf("an upload past the bound after the sniffed head = %v, want a FileTooLargeError", err)
	}
	exact := append(slices.Clone(pdfBytes), make([]byte, 600-len(pdfBytes))...)
	if err := put("doc", id, "", exact); err != nil {
		t.Errorf("an upload of exactly the bound = %v, want it kept", err)
	}
	kept := fx.onDisk(t, fx.ds)
	if len(kept) != 1 {
		t.Fatalf("files on disk = %v, want only the one upload that passed", kept)
	}

	// A lying Content-Type: HTML claimed as a PNG is HTML, which image/*
	// does not admit; a PNG claimed as a PDF is a PNG, which it does.
	var typeErr *FileTypeError
	if err := put("doc", id, "image/png", htmlBytes); !errors.As(err, &typeErr) || typeErr.Type != "text/html" {
		t.Errorf("HTML claimed as image/png = %v, want a FileTypeError for text/html", err)
	}
	if err := put("doc", id, "text/plain", []byte("just words")); !errors.As(err, &typeErr) || typeErr.Type != "text/plain" {
		t.Errorf("text = %v, want a FileTypeError for text/plain", err)
	}
	if err := put("doc", id, "application/pdf", pngBytes); err != nil {
		t.Errorf("a PNG claimed as a PDF = %v, want it kept as image/png", err)
	}
	if row, _ := fx.eng.Get(ctx, fx.tenant, fx.ds.ID, id); row != nil {
		if meta, _ := FileMetaOf(row["doc"]); meta.MimeType != "image/png" {
			t.Errorf("type kept = %q, want image/png", meta.MimeType)
		}
	}

	var notFile *NotAFileColumnError
	if err := put("title", id, "", pdfBytes); !errors.As(err, &notFile) {
		t.Errorf("an upload to a string column = %v, want a NotAFileColumnError", err)
	}
	if err := put("nope", id, "", pdfBytes); err == nil || !strings.Contains(err.Error(), "unknown column") {
		t.Errorf("an upload to an unknown column = %v, want unknown column", err)
	}
	if err := put("doc", id+100, "", pdfBytes); !errors.Is(err, ErrRowNotFound) {
		t.Errorf("an upload to a missing row = %v, want ErrRowNotFound", err)
	}
	if got := fx.onDisk(t, fx.ds); len(got) != 1 {
		t.Errorf("files on disk after refusals = %v, want exactly one", got)
	}
}

// A failure inside the cell's transaction removes the file it just wrote
// and keeps the one the cell held.
func TestFileUploadRollbackLeavesNoOrphan(t *testing.T) {
	ctx := context.Background()
	fx := newFileFixture(t, testDrivers()[0], 1<<10)
	id := fx.row(t, fx.ds, "x")
	first := fx.put(t, fx.ds, id, "a.pdf", "", pdfBytes)

	boom := errors.New("injected file failure")
	fx.eng.inject = func(stage string) error {
		if stage == StageFile {
			return boom
		}
		return nil
	}
	if _, err := fx.eng.PutFile(ctx, fx.tenant, fx.ds.ID, id, "doc", FileUpload{Name: "b.png", Body: bytes.NewReader(pngBytes)}); !errors.Is(err, boom) {
		t.Fatalf("PutFile = %v, want the injected failure", err)
	}
	if _, err := fx.eng.ClearFile(ctx, fx.tenant, fx.ds.ID, id, "doc"); !errors.Is(err, boom) {
		t.Fatalf("ClearFile = %v, want the injected failure", err)
	}
	fx.eng.inject = nil
	if got := fx.onDisk(t, fx.ds); !slices.Equal(got, []string{first.ID}) {
		t.Errorf("files on disk after the rollbacks = %v, want only the first %s", got, first.ID)
	}
	row, err := fx.eng.Get(ctx, fx.tenant, fx.ds.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	if meta, _ := FileMetaOf(row["doc"]); meta != first {
		t.Errorf("cell after the rollbacks = %+v, want the first file %+v", meta, first)
	}

	// The row goes while the bytes are written: the transaction finds no
	// row, and the new file goes with it.
	fx.eng.inject = func(stage string) error { return nil }
	gone := fx.row(t, fx.ds, "gone")
	body := &deleteMidUpload{reader: bytes.NewReader(pdfBytes), run: func() {
		if _, err := fx.eng.Delete(ctx, fx.tenant, fx.ds.ID, &Filter{Type: "and", Conditions: []FilterCondition{{Column: "id", Condition: CondEq, Value: float64(gone)}}}, false); err != nil {
			t.Errorf("Delete mid-upload: %v", err)
		}
	}}
	if _, err := fx.eng.PutFile(ctx, fx.tenant, fx.ds.ID, gone, "doc", FileUpload{Body: body}); !errors.Is(err, ErrRowNotFound) {
		t.Fatalf("PutFile to a row deleted mid-upload = %v, want ErrRowNotFound", err)
	}
	if got := fx.onDisk(t, fx.ds); !slices.Equal(got, []string{first.ID}) {
		t.Errorf("files on disk after a row went mid-upload = %v, want only %s", got, first.ID)
	}
}

// deleteMidUpload runs a callback once the sniffed head has been read, which
// is after the row check and before the cell is written.
type deleteMidUpload struct {
	reader io.Reader
	run    func()
	reads  int
}

func (body *deleteMidUpload) Read(p []byte) (int, error) {
	body.reads++
	if body.reads == 2 && body.run != nil {
		body.run()
		body.run = nil
	}
	return body.reader.Read(p)
}

func TestRowWritesCannotSetAFileCell(t *testing.T) {
	ctx := context.Background()
	fx := newFileFixture(t, testDrivers()[0], 1<<10)
	id := fx.row(t, fx.ds, "x")
	meta := fx.put(t, fx.ds, id, "a.pdf", "", pdfBytes)
	forged := map[string]any{"id": "file_00000000-0000-0000-0000-000000000000", "name": "x", "size": 1, "mimeType": "text/plain", "sha256": ""}
	byID := &Filter{Type: "and", Conditions: []FilterCondition{{Column: "id", Condition: CondEq, Value: float64(id)}}}
	byTitle := &Filter{Type: "and", Conditions: []FilterCondition{{Column: "title", Condition: CondEq, Value: "x"}}}
	writes := map[string]func(value any) error{
		"insert": func(v any) error {
			_, err := fx.eng.Insert(ctx, fx.tenant, fx.ds.ID, map[string]any{"title": "y", "Doc": v})
			return err
		},
		"insert all": func(v any) error {
			_, err := fx.eng.InsertAll(ctx, fx.tenant, fx.ds.ID, []map[string]any{{"doc": v}})
			return err
		},
		"update": func(v any) error {
			_, err := fx.eng.Update(ctx, fx.tenant, fx.ds.ID, byTitle, map[string]any{"doc": v}, false)
			return err
		},
		"upsert by id": func(v any) error {
			_, err := fx.eng.Upsert(ctx, fx.tenant, fx.ds.ID, byID, map[string]any{"doc": v}, false)
			return err
		},
		"upsert by filter": func(v any) error {
			_, err := fx.eng.Upsert(ctx, fx.tenant, fx.ds.ID, byTitle, map[string]any{"doc": v}, false)
			return err
		},
	}
	for name, write := range writes {
		for _, value := range []any{nil, "file_x", forged} {
			var refusal *FileValueError
			if err := write(value); !errors.As(err, &refusal) || !strings.Contains(err.Error(), "upload the file") {
				t.Errorf("%s with doc = %#v: %v, want a FileValueError pointing at the upload", name, value, err)
			}
		}
	}
	row, _ := fx.eng.Get(ctx, fx.tenant, fx.ds.ID, id)
	if got, _ := FileMetaOf(row["doc"]); got != meta {
		t.Errorf("cell after refused writes = %+v, want %+v", got, meta)
	}
	// An update of the other columns leaves the file alone.
	if _, err := fx.eng.Update(ctx, fx.tenant, fx.ds.ID, byTitle, map[string]any{"title": "renamed"}, false); err != nil {
		t.Fatal(err)
	}
	if got := fx.onDisk(t, fx.ds); !slices.Equal(got, []string{meta.ID}) {
		t.Errorf("files on disk after an update of another column = %v", got)
	}
}

func TestFileColumnsFilterOnlyOnEmptiness(t *testing.T) {
	ctx := context.Background()
	fx := newFileFixture(t, testDrivers()[0], 1<<10)
	with := fx.row(t, fx.ds, "with")
	fx.row(t, fx.ds, "without")
	fx.put(t, fx.ds, with, "a.pdf", "", pdfBytes)
	for cond, title := range map[Condition]string{CondIsEmpty: "without", CondIsNotEmpty: "with"} {
		page, err := fx.eng.List(ctx, fx.tenant, fx.ds.ID, RowQuery{ReturnAll: true,
			Filter: &Filter{Type: "and", Conditions: []FilterCondition{{Column: "doc", Condition: cond}}}})
		if err != nil {
			t.Fatalf("%s: %v", cond, err)
		}
		if len(page.Rows) != 1 || page.Rows[0]["title"] != title {
			t.Errorf("%s = %v, want the %q row", cond, page.Rows, title)
		}
	}
	for _, c := range []FilterCondition{
		{Column: "doc", Condition: CondEq, Value: nil},
		{Column: "doc", Condition: CondNeq, Value: nil},
		{Column: "doc", Condition: CondEq, Value: "a.pdf"},
		{Column: "doc", Condition: CondLike, Value: "%pdf%"},
		{Column: "doc", Condition: CondGt, Value: "a"},
	} {
		_, err := fx.eng.List(ctx, fx.tenant, fx.ds.ID, RowQuery{Filter: &Filter{Type: "and", Conditions: []FilterCondition{c}}})
		if err == nil || !strings.Contains(err.Error(), "isEmpty or isNotEmpty") {
			t.Errorf("filter %s %v = %v, want a refusal naming isEmpty and isNotEmpty", c.Condition, c.Value, err)
		}
	}
	if _, err := fx.eng.List(ctx, fx.tenant, fx.ds.ID, RowQuery{Sort: []SortKey{{Column: "doc"}}}); err == nil || !strings.Contains(err.Error(), "cannot be sorted") {
		t.Errorf("sort on a file column = %v, want a refusal", err)
	}
}

// Every way a cell loses its file removes the file, and only that file.
func TestFilesArePurgedOnEveryDeletePath(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			fx := newFileFixture(t, drv, 1<<10)
			other := fx.create(t, "neighbour")
			kept := fx.put(t, other, fx.row(t, other, "keep"), "keep.pdf", "", pdfBytes)
			titled := func(title string) *Filter {
				return &Filter{Type: "and", Conditions: []FilterCondition{{Column: "title", Condition: CondEq, Value: title}}}
			}
			upload := func(title string) FileMeta {
				return fx.put(t, fx.ds, fx.row(t, fx.ds, title), title+".pdf", "", pdfBytes)
			}

			a, b, c := upload("a"), upload("b"), upload("c")
			fx.row(t, fx.ds, "empty")
			// A dry run deletes nothing.
			if _, err := fx.eng.Delete(ctx, fx.tenant, fx.ds.ID, titled("a"), true); err != nil {
				t.Fatal(err)
			}
			if got := fx.onDisk(t, fx.ds); !slices.Equal(got, sorted(a.ID, b.ID, c.ID)) {
				t.Fatalf("files after a dry run = %v", got)
			}
			res, err := fx.eng.Delete(ctx, fx.tenant, fx.ds.ID, titled("a"), false)
			if err != nil || res.Deleted != 1 {
				t.Fatalf("Delete = %+v, %v", res, err)
			}
			if got := fx.onDisk(t, fx.ds); !slices.Equal(got, sorted(b.ID, c.ID)) {
				t.Errorf("files after a row delete = %v, want b and c", got)
			}

			// A bulk delete: every matching row's file, the empty row too.
			bulk := &Filter{Type: "or", Conditions: []FilterCondition{
				{Column: "title", Condition: CondEq, Value: "b"}, {Column: "title", Condition: CondEq, Value: "empty"}}}
			if res, err := fx.eng.Delete(ctx, fx.tenant, fx.ds.ID, bulk, false); err != nil || res.Deleted != 2 {
				t.Fatalf("bulk Delete = %+v, %v", res, err)
			}
			if got := fx.onDisk(t, fx.ds); !slices.Equal(got, []string{c.ID}) {
				t.Errorf("files after a bulk delete = %v, want only c", got)
			}

			// A preconditioned delete: a stale stamp keeps the file.
			row, _ := fx.eng.Get(ctx, fx.tenant, fx.ds.ID, mustID(t, fx, "c"))
			stamp := row["updatedAt"].(time.Time)
			if _, err := fx.eng.DeleteWithPrecondition(ctx, fx.tenant, fx.ds.ID, titled("c"), stamp.Add(-time.Hour)); err == nil {
				t.Fatal("a stale preconditioned delete went through")
			}
			if got := fx.onDisk(t, fx.ds); !slices.Equal(got, []string{c.ID}) {
				t.Errorf("files after a stale preconditioned delete = %v, want c kept", got)
			}
			if res, err := fx.eng.DeleteWithPrecondition(ctx, fx.tenant, fx.ds.ID, titled("c"), stamp); err != nil || res.Deleted != 1 {
				t.Fatalf("DeleteWithPrecondition = %+v, %v", res, err)
			}
			if got := fx.onDisk(t, fx.ds); len(got) != 0 {
				t.Errorf("files after a preconditioned delete = %v, want none", got)
			}

			// Clearing the table.
			d, e := upload("d"), upload("e")
			_ = d
			_ = e
			if n, err := fx.eng.Clear(ctx, fx.tenant, fx.ds.ID); err != nil || n != 2 {
				t.Fatalf("Clear = %d, %v", n, err)
			}
			if got := fx.onDisk(t, fx.ds); len(got) != 0 {
				t.Errorf("files after a clear = %v, want none", got)
			}

			// Dropping the column, then a second file column's table.
			upload("f")
			if err := fx.eng.AddColumn(ctx, fx.tenant, fx.ds.ID, ColumnInput{Name: "scan", Type: "file"}); err != nil {
				t.Fatal(err)
			}
			scanRow := fx.row(t, fx.ds, "g")
			scan, err := fx.eng.PutFile(ctx, fx.tenant, fx.ds.ID, scanRow, "scan", FileUpload{Body: bytes.NewReader(pngBytes)})
			if err != nil {
				t.Fatal(err)
			}
			scanMeta, _ := FileMetaOf(scan["scan"])
			if err := fx.eng.DropColumn(ctx, fx.tenant, fx.ds.ID, "doc"); err != nil {
				t.Fatalf("DropColumn: %v", err)
			}
			if got := fx.onDisk(t, fx.ds); !slices.Equal(got, []string{scanMeta.ID}) {
				t.Errorf("files after dropping doc = %v, want only the scan", got)
			}
			if err := fx.eng.Drop(ctx, fx.tenant, fx.ds.ID); err != nil {
				t.Fatalf("Drop: %v", err)
			}
			if _, err := os.Stat(filepath.Join(fx.root, fx.tenant, binary.DatastoreFilesDir, fx.ds.ID)); !os.IsNotExist(err) {
				t.Errorf("the dropped table's file directory survives: %v", err)
			}

			// The neighbour was never touched, and goes with its tenant.
			if got := fx.onDisk(t, other); !slices.Equal(got, []string{kept.ID}) {
				t.Errorf("neighbour's files = %v, want %s", got, kept.ID)
			}
			if _, err := fx.eng.PurgeTenant(ctx, fx.tenant); err != nil {
				t.Fatalf("PurgeTenant: %v", err)
			}
			if got := fx.onDisk(t, other); len(got) != 0 {
				t.Errorf("files after the tenant purge = %v, want none", got)
			}
			if len(fx.errs) != 0 {
				t.Errorf("cleanup errors: %v", fx.errs)
			}
		})
	}
}

func mustID(t *testing.T, fx *fileFixture, title string) int64 {
	t.Helper()
	page, err := fx.eng.List(context.Background(), fx.tenant, fx.ds.ID, RowQuery{ReturnAll: true,
		Filter: &Filter{Type: "and", Conditions: []FilterCondition{{Column: "title", Condition: CondEq, Value: title}}}})
	if err != nil || len(page.Rows) != 1 {
		t.Fatalf("find %q: %v, %v", title, page.Rows, err)
	}
	return page.Rows[0]["id"].(int64)
}

// A refused drop keeps its files: the files go after the commit, not before.
func TestARefusedDropKeepsItsFiles(t *testing.T) {
	ctx := context.Background()
	fx := newFileFixture(t, testDrivers()[0], 1<<10)
	meta := fx.put(t, fx.ds, fx.row(t, fx.ds, "a"), "a.pdf", "", pdfBytes)
	if _, err := fx.eng.Create(ctx, fx.tenant, "pointer", []ColumnInput{{Name: "doc", Type: "reference", References: fx.ds.ID}}); err != nil {
		t.Fatal(err)
	}
	var referenced *ReferencedTableError
	if err := fx.eng.Drop(ctx, fx.tenant, fx.ds.ID); !errors.As(err, &referenced) {
		t.Fatalf("Drop of a referenced table = %v, want a ReferencedTableError", err)
	}
	if got := fx.onDisk(t, fx.ds); !slices.Equal(got, []string{meta.ID}) {
		t.Errorf("files after a refused drop = %v, want %s kept", got, meta.ID)
	}
}

// A cell only ever reaches a file of its own table in its own tenant, whatever
// id it names: a host that writes another table's file id into a cell with
// SQL, or text that is not metadata, opens nothing.
func TestAFileCellReachesOnlyItsOwnTablesFiles(t *testing.T) {
	ctx := context.Background()
	fx := newFileFixture(t, testDrivers()[0], 1<<10)
	other := fx.create(t, "other")
	theirs := fx.put(t, other, fx.row(t, other, "secret"), "secret.pdf", "", pdfBytes)
	id := fx.row(t, fx.ds, "mine")

	forged, err := encodeFileMeta(theirs)
	if err != nil {
		t.Fatal(err)
	}
	set := func(text string) {
		t.Helper()
		if err := fx.db.Exec(`UPDATE `+quoteIdent("sqlite", fx.ds.Table)+` SET "doc" = ? WHERE "id" = ?`, text, id).Error; err != nil {
			t.Fatal(err)
		}
	}
	set(forged)
	if _, _, err := fx.eng.OpenFile(ctx, fx.tenant, fx.ds.ID, id, "doc"); !errors.Is(err, ErrFileNotFound) {
		t.Errorf("a cell naming another table's file = %v, want ErrFileNotFound", err)
	}
	for _, text := range []string{`{"id":"../` + other.ID + `/` + theirs.ID + `"}`, `not json`, `{"id":"file_x"}`} {
		set(text)
		if _, _, err := fx.eng.OpenFile(ctx, fx.tenant, fx.ds.ID, id, "doc"); !errors.Is(err, ErrFileNotFound) {
			t.Errorf("a cell holding %q = %v, want ErrFileNotFound", text, err)
		}
		row, _ := fx.eng.Get(ctx, fx.tenant, fx.ds.ID, id)
		if row["doc"] != text {
			t.Errorf("a cell holding %q reads %#v, want its text", text, row["doc"])
		}
	}
	// Deleting the forged row removes nothing of the other table's.
	set(forged)
	if _, err := fx.eng.Clear(ctx, fx.tenant, fx.ds.ID); err != nil {
		t.Fatal(err)
	}
	if got := fx.onDisk(t, other); !slices.Equal(got, []string{theirs.ID}) {
		t.Errorf("the other table's files after the forged row went = %v, want %s", got, theirs.ID)
	}
	// Another tenant cannot name the table at all.
	if _, _, err := fx.eng.OpenFile(ctx, "tenant-b", other.ID, 1, "doc"); err == nil || !strings.Contains(err.Error(), "unknown datastore") {
		t.Errorf("another tenant's OpenFile = %v, want unknown datastore", err)
	}
	if _, err := fx.eng.PutFile(ctx, "tenant-b", other.ID, 1, "doc", FileUpload{Body: bytes.NewReader(pdfBytes)}); err == nil || !strings.Contains(err.Error(), "unknown datastore") {
		t.Errorf("another tenant's PutFile = %v, want unknown datastore", err)
	}
	if _, err := os.Stat(filepath.Join(fx.root, "tenant-b")); !os.IsNotExist(err) {
		t.Errorf("another tenant's refused upload left a directory: %v", err)
	}
}

func TestSanitizeFileName(t *testing.T) {
	long := strings.Repeat("é", 200) // 400 bytes
	for raw, want := range map[string]string{
		"report.pdf":                "report.pdf",
		"../../etc/passwd":          "passwd",
		`C:\Users\me\a b.docx`:      "a b.docx",
		"  spaced.txt  ":            "spaced.txt",
		"line\r\nbreak.txt":         "linebreak.txt",
		"zero\u200bwidth\u202e.exe": "zerowidth.exe",
		"":                          "file",
		"..":                        "file",
		"/":                         "file",
		"bad\xffutf8.txt":           "badutf8.txt",
		"résumé 履歴書.pdf":            "résumé 履歴書.pdf",
	} {
		if got := SanitizeFileName(raw); got != want {
			t.Errorf("SanitizeFileName(%q) = %q, want %q", raw, got, want)
		}
	}
	got := SanitizeFileName(long)
	if len(got) > 255 || !strings.HasPrefix(long, got) || len(got) != 254 {
		t.Errorf("a 400-byte name kept %d bytes, want 254 (whole runes under 255)", len(got))
	}
}

func TestResolveFileType(t *testing.T) {
	zip := []byte("PK\x03\x04\x14\x00\x06\x00\x08\x00\x00\x00!\x00")
	xml := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	unknown := []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1, 0, 0, 0}
	for _, tc := range []struct {
		name, claimed string
		head          []byte
		want          string
	}{
		{"pdf claimed as text", "text/plain", pdfBytes, "application/pdf"},
		{"html claimed as png", "image/png", htmlBytes, "text/html"},
		{"png with no claim", "", pngBytes, "image/png"},
		{"png claimed as jpg alias", "image/jpg", pngBytes, "image/png"},
		{"csv text", "text/csv; charset=utf-8", []byte("a,b\n1,2\n"), "text/csv"},
		{"json text", "application/json", []byte(`{"a":1}`), "application/json"},
		{"text claimed as png", "image/png", []byte("hello"), "text/plain"},
		{"text claimed as pdf", "application/pdf", []byte("hello"), "text/plain"},
		{"docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", zip, "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"zip claimed as pdf", "application/pdf", zip, "application/zip"},
		{"svg with a declaration", "image/svg+xml", xml, "image/svg+xml"},
		{"xml claimed as png", "image/png", xml, "text/xml"},
		{"xls by claim", "application/vnd.ms-excel", unknown, "application/vnd.ms-excel"},
		{"unknown claimed as png", "image/png", unknown, "application/octet-stream"},
		{"unknown claimed as text", "text/plain", unknown, "application/octet-stream"},
		{"garbage claim", "not a type", pngBytes, "image/png"},
		{"empty body", "application/pdf", nil, "text/plain"},
	} {
		if got := ResolveFileType(tc.claimed, tc.head); got != tc.want {
			t.Errorf("%s: ResolveFileType(%q) = %q, want %q", tc.name, tc.claimed, got, tc.want)
		}
	}
}

func TestAcceptsAndServesFileTypes(t *testing.T) {
	accept := []string{"application/pdf", "image/*"}
	for mediaType, want := range map[string]bool{
		"application/pdf": true, "image/png": true, "image/jpeg": true, "image/jpg": true,
		"image/svg+xml": false, "text/html": false, "application/zip": false, "": false,
	} {
		if got := AcceptsFileType(accept, mediaType); got != want {
			t.Errorf("AcceptsFileType(%v, %q) = %v, want %v", accept, mediaType, got, want)
		}
	}
	if !AcceptsFileType(nil, "text/html") {
		t.Error("an empty accept list refused a type")
	}
	if AcceptsFileType([]string{"*/*"}, "text/html") || !AcceptsFileType([]string{"*/*"}, "application/zip") {
		t.Error("*/* must admit every inactive type and no active one")
	}
	if !AcceptsFileType([]string{"image/svg+xml"}, "image/svg+xml") {
		t.Error("a column that names an active type must admit it")
	}
	for mediaType, want := range map[string]string{
		"application/pdf": "application/pdf", "image/png": "image/png", "text/csv": "text/csv",
		"text/html": "application/octet-stream", "image/svg+xml": "application/octet-stream",
		"application/xhtml+xml": "application/octet-stream", "text/xml": "application/octet-stream",
		"text/javascript": "application/octet-stream", "application/rss+xml": "application/octet-stream",
		"": "application/octet-stream", "nonsense": "application/octet-stream",
	} {
		if got := ServedFileType(mediaType); got != want {
			t.Errorf("ServedFileType(%q) = %q, want %q", mediaType, got, want)
		}
	}
	many := make([]string, MaxFileAcceptTypes+1)
	for i := range many {
		many[i] = "application/x-" + strings.Repeat("a", i+1)
	}
	if _, err := normalizeAccept("doc", many); err == nil {
		t.Error("an accept list past the maximum was taken")
	}
}

package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/embed"
)

var (
	filePDF  = []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	filePNG  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	fileHTML = []byte("<!DOCTYPE html><html><body><script>alert(document.cookie)</script></body></html>")
)

// fileAPI is one server whose engine keeps files in a fresh store.
type fileAPI struct {
	handler http.Handler
	db      *database.DB
	engine  *datastore.Engine
	store   *binary.FileStore
}

func newFileAPI(t *testing.T, tenant string, issuer *embed.Issuer, limit int64) *fileAPI {
	t.Helper()
	db, engine := sharedDatastoreDB(t)
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	engine.SetFileStorage(store, limit, nil)
	return &fileAPI{
		handler: newTestServer(t, api.Deps{DB: db, Datastores: engine, Tenants: fixedTenant{id: tenant}, EmbedIssuer: issuer}),
		db:      db, engine: engine, store: store,
	}
}

// fileTable creates "Documents" with a string column and a file column.
func fileTable(t *testing.T, handler http.Handler, accept ...string) string {
	t.Helper()
	doc := map[string]any{"name": "doc", "type": "file"}
	if len(accept) > 0 {
		doc["accept"] = accept
	}
	created := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{
		"name": "Documents", "columns": []any{map[string]any{"name": "title", "type": "string"}, doc},
	}, http.StatusCreated)
	return created["id"].(string)
}

func fileRow(t *testing.T, handler http.Handler, datastoreID, title string) int64 {
	t.Helper()
	row := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+datastoreID+"/rows",
		map[string]any{"values": map[string]any{"title": title}}, http.StatusCreated)
	return int64(row["id"].(float64))
}

func filePath(datastoreID string, rowID int64, column string) string {
	return "/api/v1/datastores/" + datastoreID + "/rows/" + jsonInt(rowID) + "/files/" + column
}

func jsonInt(v int64) string {
	encoded, _ := json.Marshal(v)
	return string(encoded)
}

// rawRequest sends a body as it is, with the headers given.
func rawRequest(handler http.Handler, method, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func upload(handler http.Handler, path, name, contentType string, body []byte, headers ...map[string]string) *httptest.ResponseRecorder {
	all := map[string]string{"Content-Type": contentType}
	for _, extra := range headers {
		for k, v := range extra {
			all[k] = v
		}
	}
	return rawRequest(handler, http.MethodPut, path+"?name="+url.QueryEscape(name), body, all)
}

// timedRecorder notes how long the body of its request may take.
type timedRecorder struct {
	*httptest.ResponseRecorder
	longest time.Duration
}

func (recorder *timedRecorder) SetReadDeadline(at time.Time) error {
	recorder.longest = max(recorder.longest, time.Until(at))
	return nil
}

// A file may be as large as an import's, and gets as long to arrive over a slow line.
func TestAFileOfATableHasTimeToArrive(t *testing.T) {
	server := newFileAPI(t, "default", nil, 1<<20)
	table := fileTable(t, server.handler)
	recorder := &timedRecorder{ResponseRecorder: httptest.NewRecorder()}
	server.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, filePath(table, fileRow(t, server.handler, table, "a"), "doc"), bytes.NewReader(filePDF)))
	if recorder.Code != http.StatusOK || recorder.longest < time.Minute {
		t.Errorf("%d %s, and the file had %s to arrive", recorder.Code, recorder.Body, recorder.longest)
	}
}

func decodeRow(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var row map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &row); err != nil {
		t.Fatalf("decode row: %v (body: %s)", err, recorder.Body)
	}
	return row
}

func filesOnDisk(t *testing.T, store *binary.FileStore, tenant, datastoreID string) []string {
	t.Helper()
	ids, err := store.DatastoreFileIDs(tenant, datastoreID)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestFileCellsOverHTTP(t *testing.T) {
	server := newFileAPI(t, "tenant-a", nil, 1<<10)
	id := fileTable(t, server.handler, "application/pdf", "image/*")
	definition := requestJSON[map[string]any](t, server.handler, http.MethodGet, "/api/v1/datastores/"+id, nil, http.StatusOK)
	columns := definition["columns"].([]any)
	if accept := columns[1].(map[string]any)["accept"]; len(accept.([]any)) != 2 {
		t.Errorf("file column definition = %v, want its accept list", columns[1])
	}
	rowID := fileRow(t, server.handler, id, "contract")
	path := filePath(id, rowID, "doc")

	// The bytes decide the type: a PDF sent as text/plain is a PDF.
	recorder := upload(server.handler, path, `C:\scans\résumé "final"; v2.pdf`, "text/plain", filePDF)
	if recorder.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	sum := sha256.Sum256(filePDF)
	doc, _ := decodeRow(t, recorder)["doc"].(map[string]any)
	if doc == nil || doc["name"] != `résumé "final"; v2.pdf` || doc["mimeType"] != "application/pdf" ||
		doc["size"] != float64(len(filePDF)) || doc["sha256"] != hex.EncodeToString(sum[:]) || !strings.HasPrefix(doc["id"].(string), "file_") || len(doc) != 5 {
		t.Fatalf("uploaded cell = %v, want id, name, size, mimeType and sha256 of the PDF", doc)
	}

	// Rows carry the metadata, never the bytes.
	listed := requestJSON[map[string]any](t, server.handler, http.MethodGet, "/api/v1/datastores/"+id+"/rows", nil, http.StatusOK)
	encoded, _ := json.Marshal(listed)
	if !strings.Contains(string(encoded), doc["id"].(string)) || strings.Contains(string(encoded), "%PDF") {
		t.Errorf("row listing = %s, want the metadata and none of the bytes", encoded)
	}

	download := rawRequest(server.handler, http.MethodGet, path, nil, nil)
	if download.Code != http.StatusOK || !bytes.Equal(download.Body.Bytes(), filePDF) {
		t.Fatalf("download = %d %q, want 200 and the bytes", download.Code, download.Body.Bytes())
	}
	for header, want := range map[string]string{
		"Content-Type":            "application/pdf",
		"Content-Disposition":     `attachment; filename="r_sum_ _final__ v2.pdf"; filename*=UTF-8''r%C3%A9sum%C3%A9%20%22final%22%3B%20v2.pdf`,
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "sandbox; default-src 'none'",
		"Content-Length":          jsonInt(int64(len(filePDF))),
		"X-File-Sha256":           hex.EncodeToString(sum[:]),
		"Cache-Control":           "private, no-store",
	} {
		if got := download.Header().Get(header); got != want {
			t.Errorf("download %s = %q, want %q", header, got, want)
		}
	}

	// The CSV export writes the metadata, never the bytes.
	export := rawRequest(server.handler, http.MethodGet, "/api/v1/datastores/"+id+"/rows/export", nil, nil)
	if export.Code != http.StatusOK || !strings.Contains(export.Body.String(), `""mimeType"":""application/pdf""`) || strings.Contains(export.Body.String(), "%PDF") {
		t.Errorf("export = %d %s, want the metadata as JSON", export.Code, export.Body)
	}

	// Filters take emptiness only; sorting is refused.
	notEmpty := requestJSON[map[string]any](t, server.handler, http.MethodGet,
		"/api/v1/datastores/"+id+"/rows?filter="+url.QueryEscape(`{"type":"and","filters":[{"columnName":"doc","condition":"isNotEmpty"}]}`), nil, http.StatusOK)
	if items := notEmpty["items"].([]any); len(items) != 1 {
		t.Errorf("isNotEmpty = %v, want the one row", items)
	}
	if got := rawRequest(server.handler, http.MethodGet, "/api/v1/datastores/"+id+"/rows?columnName=doc&condition=eq&value=x", nil, nil); got.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(got.Body.String(), "isEmpty or isNotEmpty") {
		t.Errorf("eq on a file column = %d %s, want 422 naming isEmpty and isNotEmpty", got.Code, got.Body)
	}
	if got := rawRequest(server.handler, http.MethodGet, "/api/v1/datastores/"+id+"/rows?sort=doc", nil, nil); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("sort on a file column = %d %s, want 422", got.Code, got.Body)
	}
	empty := requestJSON[map[string]any](t, server.handler, http.MethodGet,
		"/api/v1/datastores/"+id+"/rows?filter="+url.QueryEscape(`{"type":"and","filters":[{"columnName":"doc","condition":"isEmpty"}]}`), nil, http.StatusOK)
	if items := empty["items"].([]any); len(items) != 0 {
		t.Errorf("isEmpty = %v, want none", items)
	}

	// Replacing deletes the old file; clearing deletes the new one.
	first := doc["id"].(string)
	recorder = upload(server.handler, path, "scan.png", "", filePNG)
	if recorder.Code != http.StatusOK {
		t.Fatalf("replace status = %d (body: %s)", recorder.Code, recorder.Body)
	}
	second := decodeRow(t, recorder)["doc"].(map[string]any)["id"].(string)
	if files := filesOnDisk(t, server.store, "tenant-a", id); len(files) != 1 || files[0] != second || second == first {
		t.Errorf("files after a replace = %v, want only %s", files, second)
	}
	cleared := rawRequest(server.handler, http.MethodDelete, path, nil, nil)
	if cleared.Code != http.StatusOK || decodeRow(t, cleared)["doc"] != nil {
		t.Fatalf("clear = %d %s, want 200 and an empty cell", cleared.Code, cleared.Body)
	}
	if files := filesOnDisk(t, server.store, "tenant-a", id); len(files) != 0 {
		t.Errorf("files after a clear = %v, want none", files)
	}
	if got := rawRequest(server.handler, http.MethodGet, path, nil, nil); got.Code != http.StatusNotFound {
		t.Errorf("download of an empty cell = %d, want 404", got.Code)
	}
}

func TestFileUploadRefusalsOverHTTP(t *testing.T) {
	server := newFileAPI(t, "tenant-a", nil, 256)
	id := fileTable(t, server.handler, "application/pdf", "image/*")
	rowID := fileRow(t, server.handler, id, "x")
	path := filePath(id, rowID, "doc")

	for _, tc := range []struct {
		name, claimed string
		body          []byte
		status        int
		says          string
	}{
		{"HTML that says it is a PNG", "image/png", fileHTML, http.StatusUnsupportedMediaType, "this file is text/html"},
		{"text that says it is a PDF", "application/pdf", []byte("plain words"), http.StatusUnsupportedMediaType, "this file is text/plain"},
		{"a file past the bound", "application/pdf", append(append([]byte{}, filePDF...), make([]byte, 300)...), http.StatusRequestEntityTooLarge, ""},
	} {
		got := upload(server.handler, path, "f", tc.claimed, tc.body)
		if got.Code != tc.status || !strings.Contains(got.Body.String(), tc.says) {
			t.Errorf("%s: %d %s, want %d saying %q", tc.name, got.Code, got.Body, tc.status, tc.says)
		}
	}
	if got := upload(server.handler, filePath(id, rowID, "title"), "f", "", filePDF); got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "path.column") {
		t.Errorf("an upload to a string column = %d %s, want 422 on path.column", got.Code, got.Body)
	}
	if got := upload(server.handler, filePath(id, rowID, "nope"), "f", "", filePDF); got.Code != http.StatusUnprocessableEntity {
		t.Errorf("an upload to an unknown column = %d %s, want 422", got.Code, got.Body)
	}
	if got := upload(server.handler, filePath(id, rowID+50, "doc"), "f", "", filePDF); got.Code != http.StatusNotFound {
		t.Errorf("an upload to a missing row = %d %s, want 404", got.Code, got.Body)
	}
	if files := filesOnDisk(t, server.store, "tenant-a", id); len(files) != 0 {
		t.Errorf("refused uploads left files: %v", files)
	}

	// A row write cannot set a file cell, not even to null.
	for _, value := range []any{nil, "file_x", map[string]any{"id": "file_x"}} {
		got := doJSON(t, server.handler, http.MethodPost, "/api/v1/datastores/"+id+"/rows", map[string]any{"values": map[string]any{"title": "y", "doc": value}})
		if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "body.doc") || !strings.Contains(got.Body.String(), "upload the file") {
			t.Errorf("insert with doc = %v: %d %s, want 422 on body.doc pointing at the upload", value, got.Code, got.Body)
		}
	}
	// Column rules.
	got := doJSON(t, server.handler, http.MethodPost, "/api/v1/datastores/"+id+"/columns", map[string]any{"name": "scan", "type": "file", "unique": true})
	if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "cannot be unique") {
		t.Errorf("a unique file column = %d %s, want 422", got.Code, got.Body)
	}
	got = doJSON(t, server.handler, http.MethodPost, "/api/v1/datastores/"+id+"/columns", map[string]any{"name": "scan", "type": "file", "accept": []string{"pdf"}})
	if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "body.accept") {
		t.Errorf("a malformed accept list = %d %s, want 422 on body.accept", got.Code, got.Body)
	}
}

func TestFileColumnsNeedBinaryStorage(t *testing.T) {
	handler, engine := newDatastoreAPI(t, "tenant-a")
	got := doJSON(t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{
		"name": "Documents", "columns": []any{map[string]any{"name": "title", "type": "string"}, map[string]any{"name": "doc", "type": "file"}},
	})
	if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), "body.columns[1].type") || !strings.Contains(got.Body.String(), "KILASFLOW_BINARY_ROOT") {
		t.Fatalf("a file column without storage = %d %s, want 422 on columns[1].type naming the setting", got.Code, got.Body)
	}
	// A table whose file column predates the storage going away: the file
	// operations answer 503, the rest of the table works.
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	engine.SetFileStorage(store, 0, nil)
	ds, err := engine.Create(context.Background(), "tenant-a", "Old", []datastore.ColumnInput{{Name: "doc", Type: "file"}})
	if err != nil {
		t.Fatal(err)
	}
	engine.SetFileStorage(nil, 0, nil)
	row := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+ds.ID+"/rows", map[string]any{"values": map[string]any{}}, http.StatusCreated)
	path := filePath(ds.ID, int64(row["id"].(float64)), "doc")
	if got := upload(handler, path, "f", "", filePDF); got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "binary.root") {
		t.Errorf("an upload without storage = %d %s, want 503 naming binary.root", got.Code, got.Body)
	}
	if got := rawRequest(handler, http.MethodGet, path, nil, nil); got.Code != http.StatusServiceUnavailable {
		t.Errorf("a download without storage = %d, want 503", got.Code)
	}
}

func TestDownloadsNeverServeActiveContent(t *testing.T) {
	server := newFileAPI(t, "tenant-a", nil, 1<<10)
	id := fileTable(t, server.handler)
	rowID := fileRow(t, server.handler, id, "x")
	path := filePath(id, rowID, "doc")
	svg := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	for _, tc := range []struct {
		claimed, wantStored string
		body                []byte
	}{
		{"image/png", "text/html", fileHTML},
		{"image/svg+xml", "image/svg+xml", svg},
		{"text/plain", "text/html", fileHTML},
	} {
		recorder := upload(server.handler, path, "x.png", tc.claimed, tc.body)
		if recorder.Code != http.StatusOK {
			t.Fatalf("upload status = %d (body: %s)", recorder.Code, recorder.Body)
		}
		if stored := decodeRow(t, recorder)["doc"].(map[string]any)["mimeType"]; stored != tc.wantStored {
			t.Errorf("%s claimed as %s stored as %v, want %s", tc.wantStored, tc.claimed, stored, tc.wantStored)
		}
		download := rawRequest(server.handler, http.MethodGet, path, nil, nil)
		if ct := download.Header().Get("Content-Type"); ct != "application/octet-stream" {
			t.Errorf("%s served as %q, want application/octet-stream", tc.wantStored, ct)
		}
		if cd := download.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
			t.Errorf("%s disposition = %q, want an attachment", tc.wantStored, cd)
		}
		if download.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s served without nosniff", tc.wantStored)
		}
	}
}

func TestEmbedSessionsReachOnlyTheirOwnTablesFiles(t *testing.T) {
	issuer := embedIssuer(t)
	server := newFileAPI(t, "tenant-a", issuer, 1<<10)
	mine := fileTable(t, server.handler)
	theirs := requestJSON[map[string]any](t, server.handler, http.MethodPost, "/api/v1/datastores", map[string]any{
		"name": "Theirs", "columns": []any{map[string]any{"name": "doc", "type": "file"}},
	}, http.StatusCreated)["id"].(string)
	myRow := fileRow(t, server.handler, mine, "mine")
	theirRow := int64(requestJSON[map[string]any](t, server.handler, http.MethodPost, "/api/v1/datastores/"+theirs+"/rows", map[string]any{"values": map[string]any{}}, http.StatusCreated)["id"].(float64))
	if got := upload(server.handler, filePath(theirs, theirRow, "doc"), "secret.pdf", "", filePDF); got.Code != http.StatusOK {
		t.Fatal(got.Body)
	}
	if got := upload(server.handler, filePath(mine, myRow, "doc"), "mine.pdf", "", filePDF); got.Code != http.StatusOK {
		t.Fatal(got.Body)
	}
	session := func(token string) map[string]string {
		return map[string]string{"Origin": hostOrigin, "X-KilasFlow-Embed": token}
	}
	read := session(datastoreToken(t, issuer, mine, embed.ScopeDatastoreRead))
	write := session(datastoreToken(t, issuer, mine, embed.ScopeDatastoreWrite))

	if got := rawRequest(server.handler, http.MethodGet, filePath(mine, myRow, "doc"), nil, read); got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), filePDF) {
		t.Errorf("read session downloading its own table's file = %d, want 200", got.Code)
	}
	if got := upload(server.handler, filePath(mine, myRow, "doc"), "x.pdf", "", filePDF, read); got.Code != http.StatusForbidden {
		t.Errorf("read session uploading = %d %s, want 403", got.Code, got.Body)
	}
	if got := rawRequest(server.handler, http.MethodDelete, filePath(mine, myRow, "doc"), nil, read); got.Code != http.StatusForbidden {
		t.Errorf("read session clearing = %d, want 403", got.Code)
	}
	if got := upload(server.handler, filePath(mine, myRow, "doc"), "x.png", "", filePNG, write); got.Code != http.StatusOK {
		t.Errorf("write session uploading = %d %s, want 200", got.Code, got.Body)
	}
	// Another table of the same tenant reads as unknown, for every verb.
	for _, headers := range []map[string]string{read, write} {
		if got := rawRequest(server.handler, http.MethodGet, filePath(theirs, theirRow, "doc"), nil, headers); got.Code != http.StatusNotFound || bytes.Contains(got.Body.Bytes(), filePDF) {
			t.Errorf("a session downloading another table's file = %d, want 404", got.Code)
		}
	}
	if got := upload(server.handler, filePath(theirs, theirRow, "doc"), "x.pdf", "", filePDF, write); got.Code != http.StatusNotFound {
		t.Errorf("a write session uploading to another table = %d, want 404", got.Code)
	}
	if got := rawRequest(server.handler, http.MethodDelete, filePath(theirs, theirRow, "doc"), nil, write); got.Code != http.StatusNotFound {
		t.Errorf("a write session clearing another table's cell = %d, want 404", got.Code)
	}
	if files := filesOnDisk(t, server.store, "tenant-a", theirs); len(files) != 1 {
		t.Errorf("the other table's files = %v, want its one file untouched", files)
	}
	// Its own row, forged to name the other table's file: nothing opens.
	theirCell := requestJSON[map[string]any](t, server.handler, http.MethodGet, "/api/v1/datastores/"+theirs+"/rows/"+jsonInt(theirRow), nil, http.StatusOK)["doc"]
	forged, _ := json.Marshal(theirCell)
	definition, err := server.engine.GetDatastore(context.Background(), "tenant-a", mine)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.db.Exec(`UPDATE "`+definition.Table+`" SET "doc" = ? WHERE "id" = ?`, string(forged), myRow).Error; err != nil {
		t.Fatal(err)
	}
	if got := rawRequest(server.handler, http.MethodGet, filePath(mine, myRow, "doc"), nil, read); got.Code != http.StatusNotFound || bytes.Contains(got.Body.Bytes(), filePDF) {
		t.Errorf("a forged cell naming another table's file = %d, want 404", got.Code)
	}
}

// Another tenant cannot reach a file, even holding every id it needs: under
// real API keys, through the real tenant resolution.
func TestAnotherTenantCannotReachAFile(t *testing.T) {
	var store *binary.FileStore
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		engine, err := datastore.NewEngine(deps.DB.(*database.DB), "")
		if err != nil {
			t.Fatal(err)
		}
		store, err = binary.NewFileStore(t.TempDir(), 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		engine.SetFileStorage(store, 1<<10, nil)
		deps.Datastores = engine
	}, "tenant-a", "tenant-b")
	a, b := keys["tenant-a"], keys["tenant-b"]
	id := server.callJSON(t, http.MethodPost, "/api/v1/datastores", a, map[string]any{
		"name": "Private", "columns": []any{map[string]any{"name": "doc", "type": "file"}},
	}, http.StatusCreated)["id"].(string)
	rowID := int64(server.callJSON(t, http.MethodPost, "/api/v1/datastores/"+id+"/rows", a, map[string]any{"values": map[string]any{}}, http.StatusCreated)["id"].(float64))
	path := filePath(id, rowID, "doc")
	authorised := func(key string) map[string]string { return map[string]string{"Authorization": "Bearer " + key} }
	if got := upload(server.handler, path, "private.pdf", "", filePDF, authorised(a)); got.Code != http.StatusOK {
		t.Fatalf("tenant-a upload = %d %s", got.Code, got.Body)
	}
	if got := rawRequest(server.handler, http.MethodGet, path, nil, authorised(a)); got.Code != http.StatusOK {
		t.Fatalf("tenant-a download = %d %s", got.Code, got.Body)
	}
	if got := rawRequest(server.handler, http.MethodGet, path, nil, authorised(b)); got.Code != http.StatusNotFound || bytes.Contains(got.Body.Bytes(), filePDF) {
		t.Errorf("tenant-b downloading tenant-a's file = %d %s, want 404", got.Code, got.Body)
	}
	if got := upload(server.handler, path, "x.pdf", "", filePNG, authorised(b)); got.Code != http.StatusNotFound {
		t.Errorf("tenant-b uploading to tenant-a's cell = %d, want 404", got.Code)
	}
	if got := rawRequest(server.handler, http.MethodDelete, path, nil, authorised(b)); got.Code != http.StatusNotFound {
		t.Errorf("tenant-b clearing tenant-a's cell = %d, want 404", got.Code)
	}
	if files := filesOnDisk(t, store, "tenant-a", id); len(files) != 1 {
		t.Errorf("tenant-a's files after tenant-b's attempts = %v, want the one", files)
	}
	if files := filesOnDisk(t, store, "tenant-b", id); len(files) != 0 {
		t.Errorf("tenant-b gained files under tenant-a's table id: %v", files)
	}
	// A scoped key: datastore:read downloads and may not write; with
	// datastore:write it may.
	reader := mintScopedKey(t, server, a, "files-reader", map[string]any{"scopes": []string{"datastore:read"}})
	if got := rawRequest(server.handler, http.MethodGet, path, nil, authorised(reader)); got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), filePDF) {
		t.Errorf("a datastore:read key downloading = %d %s, want 200", got.Code, got.Body)
	}
	if got := upload(server.handler, path, "x.png", "", filePNG, authorised(reader)); got.Code != http.StatusForbidden {
		t.Errorf("a datastore:read key uploading = %d %s, want 403", got.Code, got.Body)
	}
	if got := rawRequest(server.handler, http.MethodDelete, path, nil, authorised(reader)); got.Code != http.StatusForbidden {
		t.Errorf("a datastore:read key clearing = %d, want 403", got.Code)
	}
	writer := mintScopedKey(t, server, a, "files-writer", map[string]any{"scopes": []string{"datastore:write"}})
	if got := upload(server.handler, path, "x.png", "", filePNG, authorised(writer)); got.Code != http.StatusOK {
		t.Errorf("a datastore:write key uploading = %d %s, want 200", got.Code, got.Body)
	}
	workflowOnly := mintScopedKey(t, server, a, "workflows", map[string]any{"scopes": []string{"workflow:read"}})
	if got := rawRequest(server.handler, http.MethodGet, path, nil, authorised(workflowOnly)); got.Code != http.StatusForbidden {
		t.Errorf("a workflow:read key downloading = %d, want 403", got.Code)
	}
	if got := rawRequest(server.handler, http.MethodGet, path, nil, nil); got.Code != http.StatusUnauthorized {
		t.Errorf("an anonymous download = %d, want 401", got.Code)
	}
}

func TestDeletingRowsAndTablesOverHTTPDeletesTheirFiles(t *testing.T) {
	server := newFileAPI(t, "tenant-a", nil, 1<<10)
	id := fileTable(t, server.handler)
	for _, title := range []string{"a", "b", "c"} {
		rowID := fileRow(t, server.handler, id, title)
		if got := upload(server.handler, filePath(id, rowID, "doc"), title+".pdf", "", filePDF); got.Code != http.StatusOK {
			t.Fatal(got.Body)
		}
	}
	deleted := doJSON(t, server.handler, http.MethodDelete, "/api/v1/datastores/"+id+"/rows", map[string]any{
		"filter": map[string]any{"type": "and", "filters": []any{map[string]any{"columnName": "title", "condition": "eq", "value": "a"}}},
	})
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete rows = %d %s", deleted.Code, deleted.Body)
	}
	if files := filesOnDisk(t, server.store, "tenant-a", id); len(files) != 2 {
		t.Errorf("files after one row went = %v, want two", files)
	}
	if got := rawRequest(server.handler, http.MethodPost, "/api/v1/datastores/"+id+"/clear", nil, nil); got.Code != http.StatusOK {
		t.Fatalf("clear = %d %s", got.Code, got.Body)
	}
	if files := filesOnDisk(t, server.store, "tenant-a", id); len(files) != 0 {
		t.Errorf("files after a clear = %v, want none", files)
	}
	rowID := fileRow(t, server.handler, id, "d")
	if got := upload(server.handler, filePath(id, rowID, "doc"), "d.pdf", "", filePDF); got.Code != http.StatusOK {
		t.Fatal(got.Body)
	}
	if got := rawRequest(server.handler, http.MethodDelete, "/api/v1/datastores/"+id, nil, nil); got.Code != http.StatusNoContent {
		t.Fatalf("drop = %d %s", got.Code, got.Body)
	}
	if files := filesOnDisk(t, server.store, "tenant-a", id); len(files) != 0 {
		t.Errorf("files after the table went = %v, want none", files)
	}
}

func TestImportsRefuseFileCells(t *testing.T) {
	server := newFileAPI(t, "tenant-a", nil, 1<<10)
	id := fileTable(t, server.handler)
	importBody := func(contentType, body string) map[string]any {
		t.Helper()
		got := rawRequest(server.handler, http.MethodPost, "/api/v1/datastores/"+id+"/rows/import", []byte(body), map[string]string{"Content-Type": contentType})
		var report map[string]any
		if err := json.Unmarshal(got.Body.Bytes(), &report); err != nil {
			t.Fatalf("import = %d %s", got.Code, got.Body)
		}
		return report
	}
	for _, tc := range []struct{ contentType, body string }{
		{"text/csv", "title,doc\nok,\nbad,\"{\"\"id\"\":\"\"file_x\"\"}\"\n"},
		{"application/json", `[{"title":"ok","doc":null},{"title":"bad","doc":{"id":"file_x"}}]`},
	} {
		report := importBody(tc.contentType, tc.body)
		failed, _ := report["failed"].([]any)
		if len(failed) != 1 || report["inserted"] != float64(0) {
			t.Errorf("%s import = %v, want the file cell refused and nothing written", tc.contentType, report)
			continue
		}
		issue := failed[0].(map[string]any)
		if issue["column"] != "doc" || !strings.Contains(issue["reason"].(string), "upload each file") {
			t.Errorf("%s issue = %v, want it on doc, saying to upload each file", tc.contentType, issue)
		}
	}
	// Empty file cells import, and the rows hold no file.
	report := importBody("text/csv", "title,doc\nok,\n")
	if report["inserted"] != float64(1) {
		t.Errorf("an import with an empty file cell = %v, want one row", report)
	}
}

func TestAttachmentDisposition(t *testing.T) {
	for name, want := range map[string]string{
		"report.pdf":           `attachment; filename="report.pdf"; filename*=UTF-8''report.pdf`,
		`a "quoted" name.txt`:  `attachment; filename="a _quoted_ name.txt"; filename*=UTF-8''a%20%22quoted%22%20name.txt`,
		`back\slash;semi%.txt`: `attachment; filename="back_slash_semi_.txt"; filename*=UTF-8''back%5Cslash%3Bsemi%25.txt`,
		"履歴書.pdf":              `attachment; filename="___.pdf"; filename*=UTF-8''%E5%B1%A5%E6%AD%B4%E6%9B%B8.pdf`,
		"履歴書":                  `attachment; filename="file"; filename*=UTF-8''%E5%B1%A5%E6%AD%B4%E6%9B%B8`,
		"line\r\nbreak":        `attachment; filename="line__break"; filename*=UTF-8''line%0D%0Abreak`,
	} {
		if got := handlers.AttachmentDisposition(name); got != want {
			t.Errorf("AttachmentDisposition(%q)\n got %s\nwant %s", name, got, want)
		}
	}
}

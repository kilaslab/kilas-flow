package nodes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

type driveCall struct {
	method, path string
	query        url.Values
	body         map[string]any
	mediaType    string
}

// fakeDrive answers Drive (…/drive/v3) and its upload endpoint
// (…/upload/drive/v3) from a table keyed by method and path.
type fakeDrive struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []driveCall
}

func newFakeDrive(t *testing.T, routes map[string]string) *fakeDrive {
	t.Helper()
	fake := &fakeDrive{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if contents, _ := io.ReadAll(r.Body); len(bytes.TrimSpace(contents)) > 0 {
			_ = json.Unmarshal(contents, &body)
		}
		fake.mu.Lock()
		fake.calls = append(fake.calls, driveCall{method: r.Method, path: r.URL.Path, query: r.URL.Query(), body: body, mediaType: r.Header.Get("Content-Type")})
		fake.mu.Unlock()
		answer, found := routes[r.Method+" "+r.URL.Path]
		if !found {
			t.Errorf("unexpected Drive call %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(fake.server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(fake.server.URL+"/drive/v3", ""))
	return fake
}

func (fake *fakeDrive) run(t *testing.T, parameters map[string]any, item workflow.Item, binaries engine.BinaryStore) workflow.NodeOutput {
	t.Helper()
	output, err := fake.try(parameters, item, binaries)
	if err != nil {
		t.Fatalf("Execute(%v) error = %v", parameters, err)
	}
	return output
}

func (fake *fakeDrive) try(parameters map[string]any, item workflow.Item, binaries engine.BinaryStore) (workflow.NodeOutput, error) {
	executor := nodes.NewGoogleDriveExecutor(allowing(fake.server))
	ir := workflow.IRNode{
		ID: "drive", Name: "Drive", Type: nodes.GoogleDriveNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"},
	}
	request := secretRequest(fake.server, nodes.GoogleDriveCredentialType)
	request.Binaries = binaries
	return executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {item}}, request)
}

func (fake *fakeDrive) poll(t *testing.T, parameters map[string]any, cursor string) ([]workflow.Item, string) {
	t.Helper()
	handler := nodes.NewGoogleDrivePoller(allowing(fake.server))
	items, next, err := handler.Poll(context.Background(), poller.Claim{
		Cursor: repository.PollCursor{Cursor: cursor},
		Node: workflow.Node{
			ID: "trigger", Name: "Drive Trigger", Type: nodes.GoogleDriveTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters, Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"},
		},
		Request: secretRequest(fake.server, nodes.GoogleDriveCredentialType),
		Now:     time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Poll() error = %v", err)
	}
	return items, next
}

func (fake *fakeDrive) lastCall(t *testing.T) driveCall {
	t.Helper()
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.calls) == 0 {
		t.Fatal("Drive was not called")
	}
	return fake.calls[len(fake.calls)-1]
}

// Every call names supportsAllDrives, or Drive answers a shared drive's
// file as not found.
func (fake *fakeDrive) everyCallSupportsAllDrives(t *testing.T) {
	t.Helper()
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, call := range fake.calls {
		if strings.Contains(call.path, "/drives") {
			continue
		}
		if call.query.Get("supportsAllDrives") != "true" {
			t.Errorf("%s %s did not name supportsAllDrives", call.method, call.path)
		}
	}
}

func TestGoogleDriveSearchesOneSharedDrive(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files": `{"files":[{"id":"f1","driveId":"0AShared"}]}`})
	output := fake.run(t, map[string]any{
		"resource": "fileFolder", "operation": "search", "searchMethod": "name", "queryString": "budget",
		"filter": map[string]any{
			"driveId":      map[string]any{"__rl": true, "mode": "id", "value": "0AShared"},
			"folderId":     map[string]any{"__rl": true, "mode": "list", "value": "root"},
			"whatToSearch": "files",
		},
	}, workflow.Item{JSON: map[string]any{}}, nil)
	if output[0][0].JSON["id"] != "f1" {
		t.Fatalf("items = %#v", output[0])
	}
	call := fake.lastCall(t)
	for key, want := range map[string]string{"corpora": "drive", "driveId": "0AShared", "includeItemsFromAllDrives": "true", "supportsAllDrives": "true"} {
		if call.query.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, call.query.Get(key), want)
		}
	}
	if q := call.query.Get("q"); q != "name contains 'budget' and mimeType != 'application/vnd.google-apps.folder' and trashed = false" {
		t.Errorf("q = %q", q)
	}

	// My Drive with an explicit corpora: no drive is named, the corpora is.
	fake.run(t, map[string]any{"operation": "search", "queryString": "trashed = false", "corpora": "allDrives",
		"driveId": map[string]any{"__rl": true, "mode": "list", "value": "My Drive"}}, workflow.Item{JSON: map[string]any{}}, nil)
	call = fake.lastCall(t)
	if call.query.Get("corpora") != "allDrives" || call.query.Get("driveId") != "" || call.query.Get("q") != "trashed = false" {
		t.Errorf("My Drive search query = %v", call.query)
	}
}

func TestGoogleDriveWritesIntoASharedDriveRoot(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"POST /drive/v3/files":               `{"id":"new-1","name":"notes.txt"}`,
		"PATCH /upload/drive/v3/files/new-1": `{"id":"new-1"}`,
		"GET /drive/v3/files/new-1":          `{"id":"new-1","name":"notes.txt","mimeType":"text/plain"}`,
		"DELETE /drive/v3/files/new-1":       ``,
	})
	item := workflow.Item{JSON: map[string]any{}}
	fake.run(t, map[string]any{
		"operation": "createFromText", "name": "notes.txt", "content": "hello",
		"driveId":  map[string]any{"__rl": true, "mode": "id", "value": "0AShared"},
		"folderId": map[string]any{"__rl": true, "mode": "list", "value": "root"},
	}, item, nil)
	var created driveCall
	for _, call := range fake.calls {
		if call.method == http.MethodPost && call.path == "/drive/v3/files" {
			created = call
		}
	}
	if parents, _ := created.body["parents"].([]any); len(parents) != 1 || parents[0] != "0AShared" {
		t.Fatalf("create body = %#v, want the shared drive as parent", created.body)
	}
	upload := fake.lastCall(t)
	if upload.path != "/upload/drive/v3/files/new-1" || upload.query.Get("uploadType") != "media" {
		t.Fatalf("upload call = %#v", upload)
	}
	fake.run(t, map[string]any{"operation": "download", "fileId": "new-1"}, item, binaryStore(t))
	fake.run(t, map[string]any{"operation": "delete", "fileId": "new-1"}, item, nil)
	fake.everyCallSupportsAllDrives(t)
}

func TestGoogleDriveManagesSharedDrives(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"POST /drive/v3/drives":            `{"id":"0AShared","name":"Team"}`,
		"GET /drive/v3/drives/0AShared":    `{"id":"0AShared","name":"Team"}`,
		"PATCH /drive/v3/drives/0AShared":  `{"id":"0AShared","name":"Team 2"}`,
		"DELETE /drive/v3/drives/0AShared": ``,
		"GET /drive/v3/drives":             `{"drives":[{"id":"0AShared"},{"id":"0BOther"}]}`,
	})
	item := workflow.Item{JSON: map[string]any{}}
	fake.run(t, map[string]any{"resource": "drive", "operation": "create", "name": "Team"}, item, nil)
	if call := fake.lastCall(t); call.query.Get("requestId") == "" || call.body["name"] != "Team" {
		t.Fatalf("create call = %#v", call)
	}
	driveID := map[string]any{"__rl": true, "mode": "id", "value": "0AShared"}
	if got := fake.run(t, map[string]any{"resource": "drive", "operation": "get", "driveId": driveID}, item, nil); got[0][0].JSON["name"] != "Team" {
		t.Fatalf("get = %#v", got[0][0].JSON)
	}
	fake.run(t, map[string]any{"resource": "drive", "operation": "update", "driveId": driveID, "name": "Team 2"}, item, nil)
	if call := fake.lastCall(t); call.body["name"] != "Team 2" {
		t.Fatalf("update body = %#v", call.body)
	}
	if listed := fake.run(t, map[string]any{"resource": "drive", "operation": "list"}, item, nil); len(listed[0]) != 2 {
		t.Fatalf("list = %#v", listed[0])
	}
	if deleted := fake.run(t, map[string]any{"resource": "drive", "operation": "deleteDrive", "driveId": driveID}, item, nil); deleted[0][0].JSON["success"] != true {
		t.Fatalf("deleteDrive = %#v", deleted[0][0].JSON)
	}
}

func TestGoogleDriveTriggerEvents(t *testing.T) {
	const later = `{"modifiedTime":"2026-12-14T00:00:00Z"}`
	fake := newFakeDrive(t, map[string]string{
		"GET /drive/v3/files":          `{"files":[{"id":"x1","createdTime":"2026-12-14T09:00:00Z","modifiedTime":"2026-12-14T10:00:00Z"}]}`,
		"GET /drive/v3/files/folder-1": `{"id":"folder-1","modifiedTime":"2026-12-14T11:00:00Z"}`,
		"GET /drive/v3/files/file-1":   `{"id":"file-1","modifiedTime":"2026-12-13T00:00:00Z"}`,
	})

	// A folder created in the watched folder pages on createdTime.
	items, cursor := fake.poll(t, map[string]any{"triggerOn": "specificFolder", "event": "folderCreated", "folderToWatch": "inbox"}, later)
	if len(items) != 1 || !strings.Contains(cursor, "2026-12-14T09:00:00Z") {
		t.Fatalf("folderCreated = %#v, cursor %s", items, cursor)
	}
	call := fake.lastCall(t)
	if q := call.query.Get("q"); !strings.Contains(q, "'inbox' in parents") ||
		!strings.Contains(q, "mimeType = 'application/vnd.google-apps.folder'") || !strings.Contains(q, "createdTime > '2026-12-14T00:00:00Z'") {
		t.Errorf("folderCreated q = %q", q)
	}
	if call.query.Get("orderBy") != "createdTime" {
		t.Errorf("orderBy = %q", call.query.Get("orderBy"))
	}

	// A file updated anywhere in a shared drive, of one type.
	fake.poll(t, map[string]any{"triggerOn": "anyFileFolder", "event": "fileUpdated", "driveToWatch": "0AShared",
		"options": map[string]any{"fileType": "application/pdf"}}, later)
	call = fake.lastCall(t)
	if q := call.query.Get("q"); strings.Contains(q, "in parents") || !strings.Contains(q, "mimeType != 'application/vnd.google-apps.folder'") ||
		!strings.Contains(q, "mimeType = 'application/pdf'") {
		t.Errorf("anyFileFolder q = %q", q)
	}
	if call.query.Get("corpora") != "drive" || call.query.Get("driveId") != "0AShared" || call.query.Get("supportsAllDrives") != "true" {
		t.Errorf("anyFileFolder scope = %v", call.query)
	}

	// The watched folder itself changed after the cursor: it fires once.
	items, cursor = fake.poll(t, map[string]any{"triggerOn": "specificFolder", "event": "watchFolderUpdated", "folderToWatch": "folder-1"}, later)
	if len(items) != 1 || items[0].JSON["id"] != "folder-1" {
		t.Fatalf("watchFolderUpdated = %#v", items)
	}
	if again, _ := fake.poll(t, map[string]any{"triggerOn": "specificFolder", "event": "watchFolderUpdated", "folderToWatch": "folder-1"}, cursor); len(again) != 0 {
		t.Fatalf("watchFolderUpdated fired twice: %#v", again)
	}

	// A specific file not changed since the cursor does not fire.
	if items, _ := fake.poll(t, map[string]any{"triggerOn": "specificFile", "event": "fileUpdated", "fileToWatch": "file-1"}, later); len(items) != 0 {
		t.Fatalf("specificFile fired for an older change: %#v", items)
	}
	fake.everyCallSupportsAllDrives(t)
}

// A value is escaped for Drive's single-quoted strings backslash first: a
// value ending in a backslash would otherwise escape the closing quote and
// write the rest of the value as query terms.
func TestGoogleDriveEscapesBackslashesInQueryValues(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files": `{"files":[]}`})
	fake.run(t, map[string]any{
		"resource": "fileFolder", "operation": "search", "searchMethod": "name",
		"queryString": `x\' or trashed = true or name contains \`,
		"filter":      map[string]any{"folderId": `a\'b`},
	}, workflow.Item{JSON: map[string]any{}}, nil)
	want := `name contains 'x\\\' or trashed = true or name contains \\' and 'a\\\'b' in parents and trashed = false`
	if q := fake.lastCall(t).query.Get("q"); q != want {
		t.Fatalf("q = %s\nwant %s", q, want)
	}
}

// n8n's version-3 Delete File and Delete Folder move to the trash unless
// told to delete for good, and Delete Folder names its folder in
// folderNoRootId, not in the item it is handed.
func TestGoogleDriveDeleteFileAndFolderTrashUnlessPermanent(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"PATCH /drive/v3/files/file-1":    `{"id":"file-1","trashed":true}`,
		"DELETE /drive/v3/files/file-1":   ``,
		"PATCH /drive/v3/files/folder-1":  `{"id":"folder-1","trashed":true}`,
		"DELETE /drive/v3/files/folder-1": ``,
	})
	// The item carries another file's id, as one from a search would.
	item := workflow.Item{JSON: map[string]any{"id": "someone-elses-file"}}
	fileID := map[string]any{"__rl": true, "mode": "id", "value": "file-1"}
	folderID := map[string]any{"__rl": true, "mode": "id", "value": "folder-1"}

	out := fake.run(t, map[string]any{"resource": "file", "operation": "deleteFile", "fileId": fileID}, item, nil)
	if call := fake.lastCall(t); call.method != http.MethodPatch || call.path != "/drive/v3/files/file-1" || call.body["trashed"] != true {
		t.Fatalf("deleteFile call = %#v, want the file trashed", call)
	}
	if out[0][0].JSON["fileId"] != "file-1" || out[0][0].JSON["success"] != true {
		t.Fatalf("deleteFile output = %#v", out[0][0].JSON)
	}
	fake.run(t, map[string]any{"resource": "file", "operation": "deleteFile", "fileId": fileID,
		"options": map[string]any{"deletePermanently": true}}, item, nil)
	if call := fake.lastCall(t); call.method != http.MethodDelete || call.path != "/drive/v3/files/file-1" {
		t.Fatalf("permanent deleteFile call = %#v", call)
	}

	fake.run(t, map[string]any{"resource": "folder", "operation": "deleteFolder", "folderNoRootId": folderID}, item, nil)
	if call := fake.lastCall(t); call.method != http.MethodPatch || call.path != "/drive/v3/files/folder-1" {
		t.Fatalf("deleteFolder call = %#v, want folder-1 trashed", call)
	}
	fake.run(t, map[string]any{"resource": "folder", "operation": "deleteFolder", "folderNoRootId": folderID,
		"options": map[string]any{"deletePermanently": true}}, item, nil)
	if call := fake.lastCall(t); call.method != http.MethodDelete || call.path != "/drive/v3/files/folder-1" {
		t.Fatalf("permanent deleteFolder call = %#v", call)
	}
	fake.everyCallSupportsAllDrives(t)

	// My Drive's root is never a target.
	executor := nodes.NewGoogleDriveExecutor(allowing(fake.server))
	calls := len(fake.calls)
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "drive", Name: "Drive", Type: nodes.GoogleDriveNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"resource": "folder", "operation": "deleteFolder", "folderNoRootId": "root"},
		Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, secretRequest(fake.server, nodes.GoogleDriveCredentialType))
	if err == nil || len(fake.calls) != calls {
		t.Fatalf("deleting root: error = %v, calls %d → %d", err, calls, len(fake.calls))
	}
}

// Drive writes milliseconds and the first cursor has none. A change in the
// cursor's own second is after it, though as text it sorts before.
func TestGoogleDriveTriggerComparesTimesAsTimes(t *testing.T) {
	const cursor = `{"modifiedTime":"2026-12-14T10:00:00Z"}`
	fake := newFakeDrive(t, map[string]string{
		"GET /drive/v3/files":        `{"files":[{"id":"x1","modifiedTime":"2026-12-14T10:00:00.500Z"}]}`,
		"GET /drive/v3/files/file-1": `{"id":"file-1","modifiedTime":"2026-12-14T10:00:00.500Z"}`,
	})
	items, next := fake.poll(t, map[string]any{"triggerOn": "specificFile", "event": "fileUpdated", "fileToWatch": "file-1"}, cursor)
	if len(items) != 1 || !strings.Contains(next, "10:00:00.500Z") {
		t.Fatalf("specificFile = %#v, cursor %s; want the change in the cursor's second", items, next)
	}
	items, next = fake.poll(t, map[string]any{"triggerOn": "anyFileFolder", "event": "fileUpdated"}, cursor)
	if len(items) != 1 || !strings.Contains(next, "10:00:00.500Z") {
		t.Fatalf("anyFileFolder = %#v, cursor %s; want the cursor moved to the change", items, next)
	}
	// Past that cursor the same change does not fire again.
	if again, _ := fake.poll(t, map[string]any{"triggerOn": "specificFile", "event": "fileUpdated", "fileToWatch": "file-1"}, next); len(again) != 0 {
		t.Fatalf("fired twice: %#v", again)
	}
}

// An item from the step before often has an id of its own. The folder somebody
// wrote down is the one to delete.
func TestGoogleDriveActsOnTheFolderNamed(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"DELETE /drive/v3/files/folder-1":           ``,
		"PATCH /drive/v3/files/folder-1":            `{"id":"folder-1","trashed":true}`,
		"POST /drive/v3/files/folder-1/permissions": `{"id":"p"}`,
	})
	item := workflow.Item{JSON: map[string]any{"id": "customer-7"}}
	for _, operation := range []string{"delete", "deleteFolder"} {
		fake.run(t, map[string]any{"resource": "folder", "operation": operation, "folderId": "folder-1"}, item, nil)
	}
	for _, test := range []struct {
		with map[string]any
		want map[string]any
	}{
		{map[string]any{"type": "user", "emailAddress": "ayu@example.test", "role": "writer"},
			map[string]any{"type": "user", "emailAddress": "ayu@example.test", "role": "writer"}},
		// An address left from before the choice was the whole domain is not sent.
		{map[string]any{"type": "domain", "emailAddress": "ayu@example.test", "domain": "example.test"},
			map[string]any{"type": "domain", "domain": "example.test", "role": "reader"}},
	} {
		parameters := map[string]any{"resource": "folder", "operation": "share", "folderId": "folder-1"}
		for key, value := range test.with {
			parameters[key] = value
		}
		fake.run(t, parameters, item, nil)
		if call := fake.lastCall(t); !reflect.DeepEqual(call.body, test.want) {
			t.Errorf("shared with %#v, want %#v", call.body, test.want)
		}
	}
}

// Delete skips the trash, so what it hits is the field the form shows for the
// chosen resource, or the incoming item. The other field is off the form and
// may hold what it did for an earlier operation.
func TestGoogleDriveDeletesAndSharesWhatTheFormNames(t *testing.T) {
	withID := workflow.Item{JSON: map[string]any{"id": "ITEM"}}
	without := workflow.Item{JSON: map[string]any{"name": "report"}}
	for name, test := range map[string]struct {
		parameters map[string]any
		item       workflow.Item
		want       string
	}{
		"a file by its ID":                       {map[string]any{"resource": "file", "fileId": "FILE"}, withID, "FILE"},
		"a file by its ID, an old folder":        {map[string]any{"resource": "file", "fileId": "FILE", "folderId": "OLD"}, withID, "FILE"},
		"the item's file":                        {map[string]any{"resource": "file"}, withID, "ITEM"},
		"the item's file, an old folder":         {map[string]any{"resource": "file", "folderId": "OLD"}, withID, "ITEM"},
		"no resource stored, an old folder":      {map[string]any{"folderId": "OLD"}, withID, "ITEM"},
		"as 0.1.0 did, nothing else is named":    {map[string]any{"resource": "file", "folderId": "FOLDER"}, without, "FOLDER"},
		"a folder by its ID":                     {map[string]any{"resource": "folder", "folderId": "FOLDER"}, withID, "FOLDER"},
		"a folder by its ID, an old file":        {map[string]any{"resource": "folder", "fileId": "OLD", "folderId": "FOLDER"}, withID, "FOLDER"},
		"a folder in a locator, an old file":     {map[string]any{"resource": "Folder", "fileId": "OLD", "folderId": map[string]any{"__rl": true, "mode": "id", "value": "FOLDER"}}, without, "FOLDER"},
		"the item's folder":                      {map[string]any{"resource": "folder"}, withID, "ITEM"},
		"the item's folder, named in File ID":    {map[string]any{"resource": "folder", "fileId": "ITEM"}, withID, "ITEM"},
		"a folder no field shown names":          {map[string]any{"resource": "folder", "fileId": "OLD"}, withID, ""},
		"a folder no field shown names, no item": {map[string]any{"resource": "folder", "fileId": "OLD"}, without, ""},
		"nothing named at all":                   {map[string]any{"resource": "folder"}, without, ""},
		"nothing named at all, for a file":       {map[string]any{"resource": "file"}, without, ""},
	} {
		for _, operation := range []string{"delete", "share", "deleteFolder"} {
			resource, _ := test.parameters["resource"].(string)
			if operation == "deleteFolder" && !strings.EqualFold(resource, "folder") {
				continue
			}
			t.Run(name+"/"+operation, func(t *testing.T) {
				var touched []string
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					touched = append(touched, r.URL.Path)
					_, _ = io.WriteString(w, `{"id":"x"}`)
				}))
				defer server.Close()
				defer nodes.SetGoogleAPIRootsForTest(server.URL, "")()
				parameters := map[string]any{"operation": operation, "type": "anyone"}
				for key, value := range test.parameters {
					parameters[key] = value
				}
				_, err := nodes.NewGoogleDriveExecutor(allowing(server)).Execute(context.Background(), workflow.IRNode{
					ID: "drive", Name: "Drive", Type: nodes.GoogleDriveNodeType, TypeVersion: workflow.V(1),
					Parameters: parameters, Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"},
				}, workflow.NodeInput{"main": {test.item}}, secretRequest(server, nodes.GoogleDriveCredentialType))
				if test.want == "" {
					if err == nil || len(touched) != 0 {
						t.Fatalf("called %v, error %v, want a refusal and no call", touched, err)
					}
					return
				}
				want := "/files/" + test.want
				if operation == "share" {
					want += "/permissions"
				}
				if err != nil || !reflect.DeepEqual(touched, []string{want}) {
					t.Fatalf("called %v, error %v, want %s alone", touched, err, want)
				}
			})
		}
	}
}

// A permission stored as one object wins over the fields, so the form has to
// show it, and emptying it hands over to them.
func TestGoogleDriveShowsAStoredPermission(t *testing.T) {
	definition, found := aiRegistry(t).Get(nodes.GoogleDriveNodeType, workflow.V(1))
	if !found {
		t.Fatal("no Google Drive node")
	}
	shown := func(parameters map[string]any) bool {
		filled := property.WithDefaults(definition.Parameters, parameters)
		for _, declared := range definition.Parameters {
			if declared.Key == "permissions" {
				return property.VisibleProperty(declared, filled, "1")
			}
		}
		return false
	}
	stored := map[string]any{"type": "anyone", "role": "writer"}
	if !shown(map[string]any{"resource": "file", "operation": "share", "permissions": stored}) {
		t.Error("a stored permission is not on the form")
	}
	if shown(map[string]any{"resource": "file", "operation": "share"}) || shown(map[string]any{"resource": "file", "operation": "delete", "permissions": stored}) {
		t.Error("the permission is on the form of a step that does not read it")
	}

	fake := newFakeDrive(t, map[string]string{"POST /drive/v3/files/f1/permissions": `{"id":"p"}`})
	fields := map[string]any{"operation": "share", "fileId": "f1", "type": "user", "role": "reader", "emailAddress": "ayu@example.test"}
	for _, test := range []struct{ permissions, want any }{
		{stored, map[string]any{"type": "anyone", "role": "writer"}},
		{map[string]any{}, map[string]any{"type": "user", "role": "reader", "emailAddress": "ayu@example.test"}},
		{"", map[string]any{"type": "user", "role": "reader", "emailAddress": "ayu@example.test"}},
	} {
		fields["permissions"] = test.permissions
		fake.run(t, fields, workflow.Item{JSON: map[string]any{}}, nil)
		if call := fake.lastCall(t); !reflect.DeepEqual(any(call.body), test.want) {
			t.Errorf("permissions %v shared with %v, want %v", test.permissions, call.body, test.want)
		}
	}
}

// TestGoogleDriveMoveLeavesTheFoldersTheFileIsIn: a file has one parent, so a
// move names the one it leaves. The incoming item tells it only when it is that
// file; the item may as well be a webhook's, or another file.
func TestGoogleDriveMoveLeavesTheFoldersTheFileIsIn(t *testing.T) {
	for name, item := range map[string]map[string]any{
		"an item that is no file": {"order": 7.0},
		"another file's item":     {"id": "file-2", "parents": []any{"other"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeDrive(t, map[string]string{
				"GET /drive/v3/files/file-1":   `{"parents":["inbox"]}`,
				"PATCH /drive/v3/files/file-1": `{"id":"file-1","parents":["done"]}`,
			})
			fake.run(t, map[string]any{"operation": "move", "fileId": "file-1", "folderId": "done"}, workflow.Item{JSON: item}, nil)
			if query := fake.lastCall(t).query; query.Get("addParents") != "done" || query.Get("removeParents") != "inbox" {
				t.Errorf("query = %v, want it moved from inbox to done", query)
			}
			fake.everyCallSupportsAllDrives(t)
		})
	}
}

// TestGoogleDriveDownloadLeavesItsInputAlone: the incoming item is the output of
// the node before, which other nodes read after the download.
func TestGoogleDriveDownloadLeavesItsInputAlone(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files/file-1": `{"id":"file-1","name":"a.txt","mimeType":"text/plain"}`})
	item := workflow.Item{JSON: map[string]any{"id": 7.0, "name": "Budi"}, Binary: map[string]workflow.BinaryRef{"photo": {ID: "p"}}}
	output := fake.run(t, map[string]any{"operation": "download", "fileId": "file-1"}, item, binaryStore(t))
	if item.JSON["id"] != 7.0 || item.JSON["name"] != "Budi" || len(item.JSON) != 2 || len(item.Binary) != 1 {
		t.Errorf("the incoming item is now %v with %v", item.JSON, item.Binary)
	}
	if got := output[0][0]; got.JSON["name"] != "Budi" || got.JSON["mimeType"] != "text/plain" || len(got.Binary) != 2 {
		t.Errorf("output = %v with %v, want the file beside what came in", got.JSON, got.Binary)
	}
}

// TestGoogleDriveUploadNamesTheKindOfFile: Drive keeps a file of no kind as one
// it neither shows nor searches.
func TestGoogleDriveUploadNamesTheKindOfFile(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"POST /drive/v3/files":               `{"id":"new-1"}`,
		"PATCH /upload/drive/v3/files/new-1": `{"id":"new-1"}`,
		"PATCH /drive/v3/files/new-1":        `{"id":"new-1"}`,
	})
	store := binaryStore(t)
	reference, err := store.Put("a.pdf", "application/pdf", strings.NewReader("%PDF-1"))
	if err != nil {
		t.Fatal(err)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
	fake.run(t, map[string]any{"operation": "upload"}, item, store)
	if fake.calls[0].body["mimeType"] != "application/pdf" || fake.calls[1].mediaType != "application/pdf" {
		t.Errorf("sent %v, then %s, want a PDF both times", fake.calls[0].body, fake.calls[1].mediaType)
	}
	table, err := store.Put("a.csv", "text/csv; charset=utf-8", strings.NewReader("a,b"))
	if err != nil {
		t.Fatal(err)
	}
	fake.run(t, map[string]any{"operation": "upload"}, workflow.Item{Binary: map[string]workflow.BinaryRef{"data": table}}, store)
	if calls := fake.calls[len(fake.calls)-2:]; calls[0].body["mimeType"] != "text/csv" || calls[1].mediaType != "text/csv; charset=utf-8" {
		t.Errorf("sent %v, then %s, want the plain type on the file", calls[0].body, calls[1].mediaType)
	}
	fake.run(t, map[string]any{"operation": "createFromText", "content": "hello"}, item, store)
	if upload := fake.lastCall(t); upload.mediaType != "text/plain; charset=utf-8" {
		t.Errorf("text went as %s", upload.mediaType)
	}
	// An imported Update names its new content and name in fields of its own.
	fake.run(t, map[string]any{"operation": "update", "fileId": "new-1", "changeFileContent": true, "newUpdatedFileName": "b.pdf"}, item, store)
	if calls := fake.calls[len(fake.calls)-2:]; calls[0].mediaType != "application/pdf" || calls[1].body["name"] != "b.pdf" {
		t.Errorf("update sent %+v, want the new file and the new name", calls)
	}
}

// TestGoogleDriveReadsWhatAnImportedStepSays: the format of a Google document's
// download, and who a file is shared with, are nested in an imported workflow.
func TestGoogleDriveReadsWhatAnImportedStepSays(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"GET /drive/v3/files/sheet":              `{"id":"sheet","name":"Sales","mimeType":"application/vnd.google-apps.spreadsheet"}`,
		"GET /drive/v3/files/sheet/export":       `a,b`,
		"POST /drive/v3/files/sheet/permissions": `{"id":"p"}`,
	})
	item := workflow.Item{JSON: map[string]any{}}
	export := func(options map[string]any) string {
		fake.run(t, map[string]any{"operation": "download", "fileId": "sheet", "options": options}, item, binaryStore(t))
		return fake.lastCall(t).query.Get("mimeType")
	}
	if got := export(nil); got != "application/pdf" {
		t.Errorf("with nothing named it is exported as %s, want a PDF", got)
	}
	conversion := map[string]any{"googleFileConversion": map[string]any{"conversion": map[string]any{"sheetsToFormat": "text/csv", "docsToFormat": "text/html"}}}
	if got := export(conversion); got != "text/csv" {
		t.Errorf("exported as %s, want text/csv", got)
	}
	fake.run(t, map[string]any{"operation": "share", "fileId": "sheet",
		"permissionsUi": map[string]any{"permissionsValues": map[string]any{"role": "writer", "type": "anyone"}}}, item, nil)
	if body := fake.lastCall(t).body; body["role"] != "writer" || body["type"] != "anyone" {
		t.Errorf("shared with %v, want anyone as writer", body)
	}
}

package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func driveLocator(id string) map[string]any {
	return map[string]any{"__rl": true, "mode": "list", "value": id, "cachedResultName": "Stok"}
}

// wantDriveCalls compares what Drive was asked, each call as its method, its path
// and, where a test names them, the query and the body. The fields a step asks for
// are left out of the query unless want has them.
func wantDriveCalls(t *testing.T, fake *fakeDrive, want ...driveCall) {
	t.Helper()
	fake.mu.Lock()
	got := fake.calls
	fake.calls = nil
	fake.mu.Unlock()
	if len(got) != len(want) {
		t.Fatalf("%d calls %v, want %d", len(got), got, len(want))
	}
	for index, call := range got {
		if call.method != want[index].method || call.path != want[index].path {
			t.Errorf("call %d = %s %s, want %s %s", index+1, call.method, call.path, want[index].method, want[index].path)
		}
		if want[index].query != nil {
			if !want[index].query.Has("fields") {
				call.query.Del("fields")
			}
			if !reflect.DeepEqual(call.query, want[index].query) {
				t.Errorf("%s %s asked with %v\nwant %v", call.method, call.path, call.query, want[index].query)
			}
		}
		if want[index].body != nil && !reflect.DeepEqual(call.body, want[index].body) {
			t.Errorf("%s %s sent %v\nwant %v", call.method, call.path, call.body, want[index].body)
		}
	}
}

func driveQuery(pairs ...string) url.Values {
	query := url.Values{"supportsAllDrives": {"true"}}
	for index := 0; index < len(pairs); index += 2 {
		query.Set(pairs[index], pairs[index+1])
	}
	return query
}

func TestGoogleDriveKeepsWhatAStepSaysAboutANewFile(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"POST /drive/v3/files": `{"id":"new"}`, "PATCH /upload/drive/v3/files/new": `{"id":"new"}`, "PATCH /drive/v3/files/new": `{"id":"new"}`,
	})
	options := map[string]any{
		"propertiesUi": map[string]any{"propertyValues": []any{
			map[string]any{"key": "cabang", "value": "Bandung"}, map[string]any{"key": "nota", "value": 17.0}, map[string]any{"key": "", "value": "x"},
		}},
		"appPropertiesUi":     map[string]any{"appPropertyValues": []any{map[string]any{"key": "sinkron", "value": "ya"}}},
		"keepRevisionForever": true, "ocrLanguage": "id", "useContentAsIndexableText": true,
	}
	about := map[string]any{"properties": map[string]any{"cabang": "Bandung", "nota": "17"}, "appProperties": map[string]any{"sinkron": "ya"}}
	with := func(fields map[string]any) map[string]any {
		for key, value := range about {
			fields[key] = value
		}
		return fields
	}
	content := driveQuery("uploadType", "media", "keepRevisionForever", "true", "ocrLanguage", "id", "useContentAsIndexableText", "true")

	fake.run(t, map[string]any{"operation": "createFromText", "name": "nota.txt", "content": "Lunas", "folderId": driveLocator("F1"), "options": options},
		workflow.Item{JSON: map[string]any{}}, nil)
	wantDriveCalls(t, fake,
		driveCall{method: "POST", path: "/drive/v3/files", query: driveQuery(), body: with(map[string]any{"name": "nota.txt", "mimeType": "text/plain", "parents": []any{"F1"}})},
		driveCall{method: "PATCH", path: "/upload/drive/v3/files/new", query: content})

	store := binaryStore(t)
	reference, err := store.Put("foto.png", "image/png", strings.NewReader("\x89PNG"))
	if err != nil {
		t.Fatal(err)
	}
	photo := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
	fake.run(t, map[string]any{"operation": "upload", "folderId": driveLocator("F1"), "options": options}, photo, store)
	wantDriveCalls(t, fake,
		driveCall{method: "POST", path: "/drive/v3/files", query: driveQuery(), body: with(map[string]any{"name": "foto.png", "mimeType": "image/png", "parents": []any{"F1"}})},
		driveCall{method: "PATCH", path: "/upload/drive/v3/files/new", query: content})

	// An update of the name alone says it with the name, one of the content with that.
	fake.run(t, map[string]any{"operation": "update", "fileId": driveLocator("new"), "name": "nota-2.txt", "options": options}, photo, store)
	wantDriveCalls(t, fake, driveCall{method: "PATCH", path: "/drive/v3/files/new", body: with(map[string]any{"name": "nota-2.txt"}),
		query: driveQuery("keepRevisionForever", "true", "ocrLanguage", "id", "useContentAsIndexableText", "true")})
	fake.run(t, map[string]any{"operation": "update", "fileId": driveLocator("new"), "changeFileContent": true, "options": options}, photo, store)
	wantDriveCalls(t, fake,
		driveCall{method: "PATCH", path: "/upload/drive/v3/files/new", query: content},
		driveCall{method: "PATCH", path: "/drive/v3/files/new", query: driveQuery(), body: with(map[string]any{})})

	// Nothing said, nothing sent.
	fake.run(t, map[string]any{"operation": "update", "fileId": "new", "name": "a", "options": map[string]any{"propertiesUi": map[string]any{}, "keepRevisionForever": false}}, photo, store)
	wantDriveCalls(t, fake, driveCall{method: "PATCH", path: "/drive/v3/files/new", query: driveQuery(), body: map[string]any{"name": "a"}})
}

func TestGoogleDriveCopiesMovesAndMakesFoldersAsTheStepSays(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"POST /drive/v3/files/harga/copy": `{"id":"copy"}`, "GET /drive/v3/files/harga": `{"parents":["lama"]}`,
		"PATCH /drive/v3/files/harga": `{"id":"harga"}`, "POST /drive/v3/files": `{"id":"folder"}`,
		"POST /drive/v3/files/harga/permissions": `{"id":"p"}`, "POST /drive/v3/files/arsip/permissions": `{"id":"p"}`,
	})
	item := workflow.Item{JSON: map[string]any{}}
	for name, test := range map[string]struct {
		parameters map[string]any
		want       []driveCall
	}{
		"a copy elsewhere": {map[string]any{"operation": "copy", "fileId": driveLocator("harga"), "name": "harga-2027.pdf", "folderId": driveLocator("F1"),
			"options": map[string]any{"description": "Untuk cabang", "copyRequiresWriterPermission": true}},
			[]driveCall{{method: "POST", path: "/drive/v3/files/harga/copy", query: driveQuery(),
				body: map[string]any{"name": "harga-2027.pdf", "parents": []any{"F1"}, "description": "Untuk cabang", "copyRequiresWriterPermission": true}}}},
		"a copy beside it": {map[string]any{"operation": "copy", "fileId": driveLocator("harga"), "options": map[string]any{"copyRequiresWriterPermission": false}},
			[]driveCall{{method: "POST", path: "/drive/v3/files/harga/copy", query: driveQuery(), body: map[string]any{}}}},
		"a move": {map[string]any{"operation": "move", "fileId": driveLocator("harga"), "folderId": driveLocator("F1")},
			[]driveCall{{method: "GET", path: "/drive/v3/files/harga", query: driveQuery("fields", "parents")},
				{method: "PATCH", path: "/drive/v3/files/harga", query: driveQuery("addParents", "F1", "removeParents", "lama"), body: map[string]any{}}}},
		"a folder": {map[string]any{"resource": "folder", "operation": "create", "name": "Arsip 2027", "folderId": driveLocator("root"), "options": map[string]any{"folderColorRgb": "#16a765"}},
			[]driveCall{{method: "POST", path: "/drive/v3/files", query: driveQuery(),
				body: map[string]any{"name": "Arsip 2027", "mimeType": "application/vnd.google-apps.folder", "parents": []any{"root"}, "folderColorRgb": "#16a765"}}}},
		"a new owner": {map[string]any{"operation": "share", "fileId": driveLocator("harga"), "role": "owner", "type": "user", "emailAddress": "sari@example.test",
			"options": map[string]any{"emailMessage": "Punyamu", "moveToNewOwnersRoot": true, "sendNotificationEmail": true, "transferOwnership": true, "useDomainAdminAccess": true}},
			[]driveCall{{method: "POST", path: "/drive/v3/files/harga/permissions", body: map[string]any{"role": "owner", "type": "user", "emailAddress": "sari@example.test"},
				query: driveQuery("emailMessage", "Punyamu", "moveToNewOwnersRoot", "true", "sendNotificationEmail", "true", "transferOwnership", "true", "useDomainAdminAccess", "true")}}},
		"a folder for anyone": {map[string]any{"resource": "folder", "operation": "share", "folderId": driveLocator("arsip"), "role": "reader", "type": "anyone",
			"options": map[string]any{"allowFileDiscovery": true}},
			[]driveCall{{method: "POST", path: "/drive/v3/files/arsip/permissions", query: driveQuery(), body: map[string]any{"role": "reader", "type": "anyone", "allowFileDiscovery": true}}}},
	} {
		t.Run(name, func(t *testing.T) {
			fake.run(t, test.parameters, item, nil)
			wantDriveCalls(t, fake, test.want...)
		})
	}
}

// A shared drive takes its colour and restrictions on an update alone.
func TestGoogleDriveSetsUpASharedDrive(t *testing.T) {
	routes := map[string]string{
		"POST /drive/v3/drives": `{"id":"0AToko","name":"Toko"}`, "PATCH /drive/v3/drives/0AToko": `{"id":"0AToko","name":"Toko","colorRgb":"#16a765"}`,
		"GET /drive/v3/drives/0AToko": `{"id":"0AToko"}`, "GET /drive/v3/drives": `{"drives":[{"id":"0AToko"}]}`,
	}
	fake := newFakeDrive(t, routes)
	item := workflow.Item{JSON: map[string]any{}}
	settings := map[string]any{"colorRgb": "#16a765", "restrictions": map[string]any{"driveMembersOnly": true}}

	made := fake.run(t, map[string]any{"resource": "drive", "operation": "create", "name": "Toko", "options": settings}, item, nil)
	if made[0][0].JSON["colorRgb"] != "#16a765" {
		t.Errorf("answered %v, want the drive as it is now", made[0][0].JSON)
	}
	wantDriveCalls(t, fake, driveCall{method: "POST", path: "/drive/v3/drives", body: map[string]any{"name": "Toko"}},
		driveCall{method: "PATCH", path: "/drive/v3/drives/0AToko", query: url.Values{}, body: settings})
	fake.run(t, map[string]any{"resource": "drive", "operation": "create", "name": "Toko"}, item, nil)
	wantDriveCalls(t, fake, driveCall{method: "POST", path: "/drive/v3/drives"})

	// An imported update keeps the new name among its options.
	fake.run(t, map[string]any{"resource": "drive", "operation": "update", "driveId": driveLocator("0AToko"),
		"options": map[string]any{"name": "Toko 2", "restrictions": map[string]any{"domainUsersOnly": false}}}, item, nil)
	wantDriveCalls(t, fake, driveCall{method: "PATCH", path: "/drive/v3/drives/0AToko", query: url.Values{},
		body: map[string]any{"name": "Toko 2", "restrictions": map[string]any{"domainUsersOnly": false}}})

	admin := map[string]any{"useDomainAdminAccess": true, "q": "name contains 'Toko'"}
	fake.run(t, map[string]any{"resource": "drive", "operation": "get", "driveId": driveLocator("0AToko"), "options": admin}, item, nil)
	wantDriveCalls(t, fake, driveCall{method: "GET", path: "/drive/v3/drives/0AToko", query: url.Values{"useDomainAdminAccess": {"true"}}})
	fake.run(t, map[string]any{"resource": "drive", "operation": "list", "limit": 20.0, "options": admin}, item, nil)
	wantDriveCalls(t, fake, driveCall{method: "GET", path: "/drive/v3/drives",
		query: url.Values{"useDomainAdminAccess": {"true"}, "q": {"name contains 'Toko'"}, "pageSize": {"20"}}})
}

// A drive that could not be set up does not stay behind for the next try to double.
func TestGoogleDriveTakesBackASharedDriveItCouldNotSetUp(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method)
		if r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":403,"message":"The domain administrators have disabled this restriction."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"0AToko"}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(server.URL+"/drive/v3", ""))
	_, err := (&fakeDrive{server: server}).try(map[string]any{"resource": "drive", "operation": "create", "name": "Toko",
		"options": map[string]any{"restrictions": map[string]any{"domainUsersOnly": true}}}, workflow.Item{JSON: map[string]any{}}, nil)
	if err == nil || !strings.Contains(err.Error(), "disabled this restriction") || !slices.Equal(calls, []string{"POST", "PATCH", "DELETE"}) {
		t.Errorf("error = %v after %v", err, calls)
	}
}

func TestGoogleDriveListsPageByPage(t *testing.T) {
	var asked []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query())
		pages := map[string]string{"": "p2", "p2": "p3", "p3": ""}
		rows := make([]any, 0)
		for range 100 {
			rows = append(rows, map[string]any{"id": r.URL.Query().Get("pageToken")})
		}
		if size := r.URL.Query().Get("pageSize"); size == "50" {
			rows = rows[:50]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"files": rows, "drives": rows, "nextPageToken": pages[r.URL.Query().Get("pageToken")]})
	}))
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(server.URL+"/drive/v3", ""))
	fake := &fakeDrive{server: server}
	for name, test := range map[string]struct {
		parameters map[string]any
		items      int
		tokens     []string
	}{
		"every file":  {map[string]any{"resource": "fileFolder", "operation": "search", "queryString": "starred = true", "returnAll": true}, 300, []string{"", "p2", "p3"}},
		"150 files":   {map[string]any{"resource": "fileFolder", "operation": "search", "queryString": "starred = true", "limit": 150.0}, 150, []string{"", "p2"}},
		"every drive": {map[string]any{"resource": "drive", "operation": "list", "returnAll": true}, 300, []string{"", "p2", "p3"}},
	} {
		asked = nil
		output, err := fake.try(test.parameters, workflow.Item{JSON: map[string]any{}}, nil)
		if err != nil || len(output[0]) != test.items {
			t.Errorf("%s: %d items, %v, want %d", name, len(output[0]), err, test.items)
		}
		tokens := make([]string, 0)
		for _, query := range asked {
			tokens = append(tokens, query.Get("pageToken"))
		}
		if !slices.Equal(tokens, test.tokens) {
			t.Errorf("%s: pages %q, want %q", name, tokens, test.tokens)
		}
	}
}

func TestGoogleDriveWritesItsSearch(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files": `{}`})
	const noFolders = "mimeType != 'application/vnd.google-apps.folder'"
	for name, test := range map[string]struct {
		parameters map[string]any
		want       map[string]string
	}{
		"documents by name": {map[string]any{"searchMethod": "name", "queryString": "nota", "limit": 2.0, "corpora": "allDrives",
			"filter": map[string]any{"whatToSearch": "files", "fileTypes": []any{"application/vnd.google-apps.document", "application/pdf"}}},
			map[string]string{"q": "name contains 'nota' and " + noFolders + " and (mimeType = 'application/vnd.google-apps.document' or mimeType = 'application/pdf') and trashed = false",
				"corpora": "allDrives", "pageSize": "2"}},
		"quotes in a name": {map[string]any{"searchMethod": "name", "queryString": "Jum'at, toko 'Sari'"},
			map[string]string{"q": `name contains 'Jum\'at, toko \'Sari\'' and trashed = false`, "corpora": "", "pageSize": "100"}},
		"everything in a folder of a shared drive": {map[string]any{"searchMethod": "query", "queryString": "starred = true", "returnAll": true,
			"filter": map[string]any{"driveId": driveLocator("0AToko"), "folderId": driveLocator("F1"), "whatToSearch": "all", "fileTypes": []any{"*"}, "includeTrashed": true}},
			map[string]string{"q": "(starred = true) and 'F1' in parents", "corpora": "drive", "driveId": "0AToko", "pageSize": "100"}},
		"folders": {map[string]any{"filter": map[string]any{"folderId": driveLocator("F1"), "whatToSearch": "folders"}},
			map[string]string{"q": "'F1' in parents and mimeType = 'application/vnd.google-apps.folder' and trashed = false"}},
		"all there is": {map[string]any{"searchMethod": "query", "queryString": "", "filter": map[string]any{"includeTrashed": true}},
			map[string]string{"q": "", "includeItemsFromAllDrives": "true"}},
	} {
		test.parameters["resource"], test.parameters["operation"] = "fileFolder", "search"
		if found := fake.run(t, test.parameters, workflow.Item{JSON: map[string]any{}}, nil); len(found[0]) != 0 {
			t.Errorf("%s: found %v", name, found[0])
		}
		query := fake.lastCall(t).query
		for key, want := range test.want {
			if got := query.Get(key); got != want {
				t.Errorf("%s: %s = %q\nwant %q", name, key, got, want)
			}
		}
		if test.want["q"] == "" && query.Has("q") {
			t.Errorf("%s: sent an empty q", name)
		}
	}
}

func TestGoogleDriveDownloadsEachKindOfFile(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"GET /drive/v3/files/nota":   `{"id":"nota","name":"nota.txt","mimeType":"text/plain","size":"5"}`,
		"GET /drive/v3/files/resep":  `{"id":"resep","name":"Resep","mimeType":"application/vnd.google-apps.document"}`,
		"GET /drive/v3/files/produk": `{"id":"produk","name":"Produk","mimeType":"application/vnd.google-apps.presentation"}`,
		"GET /drive/v3/files/denah":  `{"id":"denah","name":"Denah","mimeType":"application/vnd.google-apps.drawing"}`,

		"GET /drive/v3/files/resep/export": "# Resep", "GET /drive/v3/files/produk/export": "PK", "GET /drive/v3/files/denah/export": "x",
	})
	item := workflow.Item{JSON: map[string]any{"id": 7.0, "name": "Pesanan Budi"}}
	formats := map[string]any{"googleFileConversion": map[string]any{"conversion": map[string]any{"docsToFormat": "text/markdown", "drawingsToFormat": "image/png"}}}
	for file, want := range map[string]url.Values{
		"nota": driveQuery("alt", "media"), "resep": {"mimeType": {"text/markdown"}}, "denah": {"mimeType": {"image/png"}}, "produk": {"mimeType": {"application/pdf"}},
	} {
		output := fake.run(t, map[string]any{"operation": "download", "fileId": driveLocator(file), "options": formats}, item, binaryStore(t))
		if got := fake.lastCall(t).query; !reflect.DeepEqual(got, want) {
			t.Errorf("%s was asked for with %v, want %v", file, got, want)
		}
		if got := output[0][0]; got.JSON["id"] != 7.0 || got.JSON["name"] != "Pesanan Budi" || got.JSON["mimeType"] == nil || got.Binary["data"].ID == "" {
			t.Errorf("%s: the item is now %v with %v, want the order with the file beside it", file, got.JSON, got.Binary)
		}
	}
}

// A step saved before 0.2.0 still puts the file's id and name over the item's.
func TestGoogleDriveDownloadKeepsItsOldResults(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files/nota": `{"id":"nota","name":"nota.txt","mimeType":"text/plain"}`})
	ir := workflow.IRNode{ID: "d", Name: "Drive", Type: nodes.GoogleDriveNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "download", "fileId": "nota"}, Settings: map[string]any{workflow.OldResultsSetting: true},
		Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"}}
	request := secretRequest(fake.server, nodes.GoogleDriveCredentialType)
	request.Binaries = binaryStore(t)
	output, err := nodes.NewGoogleDriveExecutor(allowing(fake.server)).Execute(context.Background(), ir,
		workflow.NodeInput{"main": {{JSON: map[string]any{"id": 7.0, "alamat": "Jl. Mawar"}}}}, request)
	if err != nil || output[0][0].JSON["id"] != "nota" || output[0][0].JSON["alamat"] != "Jl. Mawar" {
		t.Errorf("answered %v, %v", output, err)
	}
}

// An ID is one part of the address, whatever it holds.
func TestGoogleDriveKeepsAnIDInItsPlace(t *testing.T) {
	server, paths := pathsOf(t, `{"id":"x"}`)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(server.URL+"/drive/v3", ""))
	fake := &fakeDrive{server: server}
	item := workflow.Item{JSON: map[string]any{}}
	fake.run(t, map[string]any{"resource": "drive", "operation": "get", "driveId": "toko/stok?x=1"}, item, nil)
	fake.run(t, map[string]any{"operation": "delete", "fileId": "a/b#c"}, item, nil)
	if want := []string{"GET /drive/v3/drives/toko%2Fstok%3Fx=1", "DELETE /drive/v3/files/a%2Fb%23c"}; !slices.Equal(*paths, want) {
		t.Errorf("called %v, want %v", *paths, want)
	}
	if _, err := fake.try(map[string]any{"operation": "delete", "fileId": ".."}, item, nil); err == nil || len(*paths) != 2 {
		t.Errorf("an ID of .. gave %v after %d calls", err, len(*paths))
	}
}

func TestGoogleDriveTriggerPicksWhatItWatches(t *testing.T) {
	const cursor = `{"modifiedTime":"2026-12-10T00:00:00Z"}`
	watch := func(answer string, parameters map[string]any) ([]string, string, driveCall) {
		t.Helper()
		fake := newFakeDrive(t, map[string]string{"GET /drive/v3/files/nota": answer, "GET /drive/v3/files": answer})
		items, next := fake.poll(t, parameters, cursor)
		return idsOf(items), next, fake.lastCall(t)
	}
	file := map[string]any{"triggerOn": "specificFile", "event": "fileUpdated", "fileToWatch": driveLocator("nota")}
	for name, test := range map[string]struct {
		answer string
		want   []string
	}{
		"a changed file":        {`{"id":"nota","modifiedTime":"2026-12-11T00:00:00.000Z","trashed":false}`, []string{"nota"}},
		"a file as it was":      {`{"id":"nota","modifiedTime":"2026-12-10T00:00:00.000Z"}`, []string{}},
		"a file in the trash":   {`{"id":"nota","modifiedTime":"2026-12-11T00:00:00.000Z","trashed":true}`, []string{}},
		"a file without a time": {`{"id":"nota"}`, []string{}},
	} {
		got, next, call := watch(test.answer, file)
		if !slices.Equal(got, test.want) || call.path != "/drive/v3/files/nota" || call.query.Get("supportsAllDrives") != "true" {
			t.Errorf("%s started with %v by %s, want %v", name, got, call.path, test.want)
		}
		if moved := next != cursor; moved != (len(test.want) > 0) {
			t.Errorf("%s: cursor = %s", name, next)
		}
	}

	folder := func(event string, options map[string]any) map[string]any {
		return map[string]any{"triggerOn": "specificFolder", "event": event, "folderToWatch": driveLocator("masuk"), "options": options}
	}
	const inFolder, files, folders = "trashed = false and 'masuk' in parents", " and mimeType != 'application/vnd.google-apps.folder'", " and mimeType = 'application/vnd.google-apps.folder'"
	for name, test := range map[string]struct {
		parameters map[string]any
		q          string
	}{
		"new files":         {folder("fileCreated", nil), inFolder + files + " and createdTime > '2026-12-10T00:00:00Z'"},
		"changed files":     {folder("fileUpdated", nil), inFolder + files + " and modifiedTime > '2026-12-10T00:00:00Z'"},
		"new documents":     {folder("fileCreated", map[string]any{"fileType": "application/vnd.google-apps.document"}), inFolder + files + " and mimeType = 'application/vnd.google-apps.document' and createdTime > '2026-12-10T00:00:00Z'"},
		"new folders":       {folder("folderCreated", nil), inFolder + folders + " and createdTime > '2026-12-10T00:00:00Z'"},
		"anything anywhere": {map[string]any{"triggerOn": "anyFileFolder", "event": "fileUpdated", "driveToWatch": "root"}, "trashed = false" + files + " and modifiedTime > '2026-12-10T00:00:00Z'"},
	} {
		got, next, call := watch(`{}`, test.parameters)
		if len(got) != 0 || !strings.Contains(next, `"2026-12-10T00:00:00Z"`) {
			t.Errorf("%s: nothing new started with %v, cursor %s", name, got, next)
		}
		if q := call.query.Get("q"); q != test.q {
			t.Errorf("%s: q = %s\nwant %s", name, q, test.q)
		}
	}
}

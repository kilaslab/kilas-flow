package nodes_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The folder that an imported step shares is the one it names, not the file
// that the item before happens to carry.
func TestGoogleDriveSharesTheFolderAnImportedStepNames(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{"POST /drive/v3/files/reports/permissions": `{"id":"p"}`})
	item := workflow.Item{JSON: map[string]any{"id": "private"}}
	fake.run(t, map[string]any{"resource": "folder", "operation": "share",
		"folderNoRootId": map[string]any{"__rl": true, "mode": "id", "value": "reports"},
		"permissionsUi":  map[string]any{"permissionsValues": map[string]any{"role": "reader", "type": "anyone"}}}, item, nil)
}

func TestGoogleDriveShareSendsItsOptions(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{"POST /drive/v3/files/f/permissions": `{"id":"p"}`})
	item := workflow.Item{JSON: map[string]any{}}
	share := func(parameters map[string]any) driveCall {
		parameters["operation"], parameters["fileId"] = "share", "f"
		fake.run(t, parameters, item, nil)
		return fake.lastCall(t)
	}
	call := share(map[string]any{"type": "user", "emailAddress": "a@example.com", "options": map[string]any{"sendNotificationEmail": false, "emailMessage": "Hai"}})
	if call.query.Get("sendNotificationEmail") != "false" || call.query.Get("emailMessage") != "Hai" {
		t.Errorf("shared with %v, want no mail and the message", call.query)
	}
	call = share(map[string]any{"type": "anyone", "options": map[string]any{"allowFileDiscovery": true}})
	if call.body["allowFileDiscovery"] != true || call.query.Has("sendNotificationEmail") {
		t.Errorf("shared with %v %v, want discovery and nothing said of a mail", call.body, call.query)
	}
}

// What a step answers holds the link, and the fields options.fields asks for.
func TestGoogleDriveAnswersTheFieldsAskedFor(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"GET /drive/v3/files": `{"files":[{"id":"a"}]}`, "POST /drive/v3/files": `{"id":"new"}`,
		"PATCH /upload/drive/v3/files/new": `{"id":"new","webViewLink":"https://drive.google.com/new"}`, "PATCH /drive/v3/files/new": `{"id":"new"}`,
	})
	item := workflow.Item{JSON: map[string]any{}}
	fields := func(list ...any) map[string]any { return map[string]any{"fields": list} }
	fake.run(t, map[string]any{"operation": "search", "options": fields("id", "webContentLink", "bad field")}, item, nil)
	if got := fake.lastCall(t).query.Get("fields"); !strings.Contains(got, ",webContentLink)") || strings.Contains(got, "bad") {
		t.Errorf("the search asked for %s", got)
	}
	fake.run(t, map[string]any{"operation": "search", "options": fields("*")}, item, nil)
	if got := fake.lastCall(t).query.Get("fields"); got != "nextPageToken,files(*)" {
		t.Errorf("the search asked for %s, want every field", got)
	}
	made := fake.run(t, map[string]any{"operation": "createFromText", "name": "a", "content": "b"}, item, nil)
	if got := made[0][0].JSON["webViewLink"]; got != "https://drive.google.com/new" {
		t.Errorf("a new file answers %v, want its link", made[0][0].JSON)
	}
	fake.run(t, map[string]any{"operation": "update", "fileId": "new", "options": map[string]any{"trashed": true}}, item, nil)
	if call := fake.lastCall(t); call.body["trashed"] != true || !strings.Contains(call.query.Get("fields"), "webViewLink") {
		t.Errorf("the update sent %v with %v", call.body, call.query)
	}
}

func TestGoogleDriveMakesAGoogleDocumentOfAText(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{"POST /drive/v3/files": `{"id":"new"}`, "PATCH /upload/drive/v3/files/new": `{"id":"new"}`})
	fake.run(t, map[string]any{"operation": "createFromText", "name": "a", "content": "b", "options": map[string]any{"convertToGoogleDocument": true}},
		workflow.Item{JSON: map[string]any{}}, nil)
	if got := fake.calls[0].body["mimeType"]; got != "application/vnd.google-apps.document" {
		t.Errorf("made a file of type %v, want a Google document", got)
	}
}

// files.export takes the format and nothing of shared drives, and the file is
// stored under the name that the step gives it.
func TestGoogleDriveDownloadNamesTheFile(t *testing.T) {
	fake := newFakeDrive(t, map[string]string{
		"GET /drive/v3/files/doc": `{"id":"doc","name":"Report","mimeType":"application/vnd.google-apps.document"}`, "GET /drive/v3/files/doc/export": `text`,
	})
	output := fake.run(t, map[string]any{"operation": "download", "fileId": "doc", "options": map[string]any{"fileName": "{{ $json.n }}.pdf"}},
		workflow.Item{JSON: map[string]any{"n": "Januari"}}, binaryStore(t))
	if got := output[0][0].Binary["data"].FileName; got != "Januari.pdf" {
		t.Errorf("the file is called %q, want Januari.pdf", got)
	}
	if got := fake.lastCall(t).query; !reflect.DeepEqual(got, url.Values{"mimeType": {"application/pdf"}}) {
		t.Errorf("exported with %v, want the format alone", got)
	}
}

// A file made for contents that Drive then refuses does not stay behind empty.
func TestGoogleDriveTakesBackAFileWhoseContentsFailed(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"message":"The user's Drive storage quota has been exceeded."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"new"}`)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(server.URL+"/drive/v3", ""))
	ir := workflow.IRNode{ID: "d", Name: "Drive", Type: nodes.GoogleDriveNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"operation": "createFromText", "name": "a", "content": "b"},
		Credentials: map[string]string{nodes.GoogleDriveCredentialType: "cred"}}
	_, err := nodes.NewGoogleDriveExecutor(allowing(server)).Execute(context.Background(), ir,
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, secretRequest(server, nodes.GoogleDriveCredentialType))
	if err == nil || !strings.Contains(err.Error(), "quota") {
		t.Fatalf("error = %v, want the upload's own", err)
	}
	want := []string{"POST /drive/v3/files", "PATCH /upload/drive/v3/files/new", "DELETE /drive/v3/files/new"}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
}

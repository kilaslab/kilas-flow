package nodes_test

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/nodes"
)

func TestGoogleDocsTakesADocumentInEveryForm(t *testing.T) {
	const id = "1Resep-Rendang_2027"
	for _, test := range []struct{ named, refused string }{
		{id, ""},
		{"https://docs.google.com/document/d/" + id, ""},
		{"https://docs.google.com/document/d/" + id + "/edit?tab=t.0#heading=h.1", ""},
		{"https://docs.google.com/document/u/0/d/" + id + "/edit", ""},
		{"https://drive.google.com/file/d/" + id + "/view?usp=sharing", ""},
		{"https://drive.google.com/file/d/" + id, ""},
		{"https://drive.google.com/open?id=" + id, ""},
		{"https://drive.google.com/open?usp=drive_copy&id=" + id, ""},
		{"", "is required"},
		{"resep rendang", "neither"},
		{id + "/edit", "neither"},
		{"..", "neither"},
		{"https://docs.google.com/spreadsheets/d/" + id + "/edit", "neither"},
		{"https://drive.google.com/drive/folders/" + id, "neither"},
		{"https://drive.google.com/open", "neither"},
		{"https://example.com/file/d/" + id + "/view", "neither"},
	} {
		for operation, call := range map[string]string{"get": "GET /v1/documents/" + id, "update": "POST /v1/documents/" + id + ":batchUpdate"} {
			fake := newFakeDocs(t)
			fake.on(call, func(fakeGoogleCall) (int, any) {
				return http.StatusOK, map[string]any{"documentId": id, "title": "Resep"}
			})
			items, err := runDocs(t, fake, map[string]any{"operation": operation, "documentURL": test.named, "simple": false,
				"actionsUi": map[string]any{"actionFields": []any{map[string]any{"action": "insert", "object": "text", "text": "Santan"}}}})
			if test.refused != "" {
				if err == nil || !strings.Contains(err.Error(), test.refused) || len(fake.recorded()) != 0 {
					t.Errorf("%s %q: error = %v, want %q and no call", operation, test.named, err, test.refused)
				}
				continue
			}
			if err != nil || len(items) != 1 || items[0].JSON["documentId"] != id {
				t.Errorf("%s %q: %v, %v", operation, test.named, items, err)
			}
		}
	}
}

// An entry left as the form opens it writes at the end of the body.
func TestGoogleDocsWritesAtTheEndOfTheBody(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("POST /v1/documents/resep:batchUpdate", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "resep", "replies": []any{map[string]any{}}, "writeControl": map[string]any{"requiredRevisionId": "r2"}}
	})
	items, err := runDocs(t, fake, map[string]any{"operation": "update", "documentURL": "resep", "simple": false,
		"actionsUi": map[string]any{"actionFields": []any{map[string]any{"action": "insert", "object": "text", "text": "Santan", "locationChoice": "endOfSegmentLocation"}}}})
	if err != nil || items[0].JSON["writeControl"] == nil {
		t.Fatalf("items = %v, %v", items, err)
	}
	want := map[string]any{"requests": []any{map[string]any{"insertText": map[string]any{"text": "Santan", "endOfSegmentLocation": map[string]any{"segmentId": ""}}}}}
	if got := fake.recorded()[0].Body; !reflect.DeepEqual(got, want) {
		t.Errorf("sent %v, want %v", got, want)
	}
}

// A task list and a task are one part of the address each, whatever they hold,
// and a status alone is a change of that alone.
func TestGoogleTasksKeepsAnIDInItsPlace(t *testing.T) {
	server, paths := pathsOf(t, `{"id":"x"}`)
	t.Cleanup(nodes.SetGoogleTasksAPIRootForTest(server.URL + "/tasks/v1"))
	fake := &fakeGoogle{t: t, server: server}
	for _, operation := range []string{"get", "delete", "update"} {
		if _, err := runTasks(t, fake, "", map[string]any{"operation": operation, "task": "belanja:0", "taskId": "a/b?x=1", "updateFields": map[string]any{"status": "completed"}}); err != nil {
			t.Fatal(err)
		}
	}
	const task = "/tasks/v1/lists/belanja:0/tasks/a%2Fb%3Fx=1"
	if want := []string{"GET " + task, "DELETE " + task, "PATCH " + task}; !slices.Equal(*paths, want) {
		t.Errorf("called %v, want %v", *paths, want)
	}
	if _, err := runTasks(t, fake, "", map[string]any{"operation": "delete", "task": "belanja:0", "taskId": ".."}); err == nil || len(*paths) != 3 {
		t.Errorf("a task of .. gave %v after %d calls", err, len(*paths))
	}
}

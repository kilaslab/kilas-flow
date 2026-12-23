package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func newFakeDocs(t *testing.T) *fakeGoogle {
	fake := newFakeGoogle(t)
	t.Cleanup(nodes.SetGoogleWorkspaceAPIRootsForTest("", fake.server.URL+"/v1"))
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(fake.server.URL+"/drive/v3", ""))
	return fake
}

func runDocs(t *testing.T, fake *fakeGoogle, parameters map[string]any) ([]workflow.Item, error) {
	t.Helper()
	executor := nodes.NewGoogleDocsExecutor(fake.policy())
	ir := workflow.IRNode{
		ID: "docs", Name: "Docs", Type: nodes.GoogleDocsNodeType, TypeVersion: workflow.V(1),
		Parameters:  parameters,
		Credentials: map[string]string{nodes.GoogleDocsCredentialType: "cred"},
	}
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, fake.request(nodes.GoogleDocsCredentialType, ""))
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func TestGoogleDocsCreatesADocumentAtTheTopOfMyDrive(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("POST /v1/documents", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "doc1", "title": call.Body["title"]}
	})
	items, err := runDocs(t, fake, map[string]any{"operation": "create", "title": "Minutes", "folderId": "default", "driveId": "myDrive"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if items[0].JSON["documentId"] != "doc1" || items[0].JSON["title"] != "Minutes" {
		t.Fatalf("items = %#v", items)
	}
}

func TestGoogleDocsCreatesADocumentInAFolderThroughDrive(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("POST /drive/v3/files", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"id": "doc2", "name": call.Body["name"], "mimeType": call.Body["mimeType"]}
	})
	items, err := runDocs(t, fake, map[string]any{
		"operation": "create", "title": "Minutes",
		"folderId": map[string]any{"__rl": true, "mode": "id", "value": "folder9"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := fake.recorded()[0]
	if call.Body["mimeType"] != "application/vnd.google-apps.document" || call.Body["parents"].([]any)[0] != "folder9" {
		t.Errorf("body = %#v", call.Body)
	}
	if call.Query.Get("supportsAllDrives") != "true" {
		t.Errorf("query = %v", call.Query)
	}
	if items[0].JSON["documentId"] != "doc2" || items[0].JSON["title"] != "Minutes" {
		t.Fatalf("items = %#v, want the Drive file named as a document too", items)
	}
}

func TestGoogleDocsGetSimplifiesToTheDocumentsText(t *testing.T) {
	fake := newFakeDocs(t)
	document := map[string]any{
		"documentId": "doc1",
		"body": map[string]any{"content": []any{
			map[string]any{"sectionBreak": map[string]any{}},
			map[string]any{"paragraph": map[string]any{"elements": []any{
				map[string]any{"textRun": map[string]any{"content": "Hello "}},
				map[string]any{"textRun": map[string]any{"content": "world\n"}},
			}}},
			map[string]any{"table": map[string]any{"tableRows": []any{map[string]any{"tableCells": []any{
				map[string]any{"content": []any{map[string]any{"paragraph": map[string]any{"elements": []any{
					map[string]any{"textRun": map[string]any{"content": "cell\n"}},
				}}}}},
			}}}}},
		}},
	}
	fake.on("GET /v1/documents/doc1", func(fakeGoogleCall) (int, any) { return http.StatusOK, document })

	items, err := runDocs(t, fake, map[string]any{"operation": "get", "documentURL": "https://docs.google.com/document/d/doc1/edit?tab=t.0"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if items[0].JSON["content"] != "Hello world\ncell\n" || items[0].JSON["documentId"] != "doc1" {
		t.Fatalf("simplified = %#v", items[0].JSON)
	}
	items, err = runDocs(t, fake, map[string]any{"operation": "get", "documentURL": "doc1", "simple": false})
	if err != nil || items[0].JSON["body"] == nil {
		t.Fatalf("raw = %#v, %v", items, err)
	}
	if _, err := runDocs(t, fake, map[string]any{"operation": "get", "documentURL": "../../drive/v3/files"}); err == nil ||
		!strings.Contains(err.Error(), "neither a Google Docs ID") {
		t.Errorf("a path in the ID gave %v", err)
	}
}

func TestGoogleDocsUpdateSendsTheActionsInOrder(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("POST /v1/documents/doc1:batchUpdate", func(call fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "doc1", "replies": []any{map[string]any{}, map[string]any{}}}
	})
	items, err := runDocs(t, fake, map[string]any{
		"operation": "update", "documentURL": "doc1",
		"actionsUi": map[string]any{"actionFields": []any{
			map[string]any{"action": "replaceAll", "object": "text", "text": "{{name}}", "replaceText": "Ada", "matchCase": true},
			map[string]any{"action": "insert", "object": "text", "text": "Signed.", "locationChoice": "endOfSegmentLocation"},
			map[string]any{"action": "insert", "object": "pageBreak", "locationChoice": "location", "index": 5.0},
			map[string]any{"action": "delete", "object": "contentRange", "startIndex": 1.0, "endIndex": 4.0},
		}},
		"updateFields": map[string]any{"writeControlObject": map[string]any{"control": "requiredRevisionId", "value": "rev7"}},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items[0].JSON) != 1 || items[0].JSON["documentId"] != "doc1" {
		t.Fatalf("items = %#v, want the simplified answer", items)
	}
	body := fake.recorded()[0].Body
	requests := body["requests"].([]any)
	if len(requests) != 4 {
		t.Fatalf("requests = %#v", requests)
	}
	replace := requests[0].(map[string]any)["replaceAllText"].(map[string]any)
	if replace["replaceText"] != "Ada" || replace["containsText"].(map[string]any)["matchCase"] != true {
		t.Errorf("replace = %#v", replace)
	}
	insert := requests[1].(map[string]any)["insertText"].(map[string]any)
	if insert["text"] != "Signed." || insert["endOfSegmentLocation"] == nil {
		t.Errorf("insert = %#v", insert)
	}
	pageBreak := requests[2].(map[string]any)["insertPageBreak"].(map[string]any)
	if pageBreak["location"].(map[string]any)["index"] != 5.0 {
		t.Errorf("page break = %#v", pageBreak)
	}
	deletion := requests[3].(map[string]any)["deleteContentRange"].(map[string]any)["range"].(map[string]any)
	if deletion["startIndex"] != 1.0 || deletion["endIndex"] != 4.0 {
		t.Errorf("delete = %#v", deletion)
	}
	if body["writeControl"].(map[string]any)["requiredRevisionId"] != "rev7" {
		t.Errorf("write control = %#v", body["writeControl"])
	}
}

func TestGoogleDocsRefusesAnActionItDoesNotSendBeforeCallingGoogle(t *testing.T) {
	fake := newFakeDocs(t)
	_, err := runDocs(t, fake, map[string]any{
		"operation": "update", "documentURL": "doc1",
		"actionsUi": map[string]any{"actionFields": []any{map[string]any{"action": "insert", "object": "table"}}},
	})
	if err == nil || !strings.Contains(err.Error(), "insert table") {
		t.Fatalf("error = %v", err)
	}
	if len(fake.recorded()) != 0 {
		t.Fatalf("calls = %#v, want nothing sent", fake.recorded())
	}
	if !nodes.GoogleDocsSupportsAction("replaceAll", "text") || nodes.GoogleDocsSupportsAction("insert", "table") {
		t.Error("GoogleDocsSupportsAction disagrees with the node")
	}
}

func TestGoogleDocsReportsGooglesRefusalByName(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("GET /v1/documents/doc1", func(fakeGoogleCall) (int, any) {
		return http.StatusForbidden, map[string]any{"error": map[string]any{"code": 403, "message": "The caller does not have permission"}}
	})
	_, err := runDocs(t, fake, map[string]any{"operation": "get", "documentURL": "doc1"})
	var refusal *nodes.GoogleAPIError
	if !errors.As(err, &refusal) || refusal.Status != 403 || refusal.Service != "Google Docs" {
		t.Fatalf("error = %#v", err)
	}
	if !strings.Contains(err.Error(), "does not have permission") || !strings.Contains(err.Error(), "scope") {
		t.Errorf("error = %q", err)
	}
}

// A nested value an n8n export marks with `=` is an expression; one without
// the marker is literal text, so a template's "{{name}}" placeholder is found
// as written.
func TestGoogleDocsResolvesMarkedNestedValuesAndKeepsPlaceholdersLiteral(t *testing.T) {
	fake := newFakeDocs(t)
	fake.on("POST /v1/documents/doc1:batchUpdate", func(fakeGoogleCall) (int, any) {
		return http.StatusOK, map[string]any{"documentId": "doc1"}
	})
	executor := nodes.NewGoogleDocsExecutor(fake.policy())
	ir := workflow.IRNode{
		ID: "docs", Name: "Docs", Type: nodes.GoogleDocsNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{
			"operation": "update", "documentURL": "doc1",
			"actionsUi": map[string]any{"actionFields": []any{
				map[string]any{"action": "replaceAll", "object": "text", "text": "{{name}}", "replaceText": "={{ $json.who }}"},
			}},
		},
		Credentials: map[string]string{nodes.GoogleDocsCredentialType: "cred"},
	}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"who": "Ada"}}, {JSON: map[string]any{"who": "{{ $env.SECRET }}"}}}}
	if _, err := executor.Execute(context.Background(), ir, input, fake.request(nodes.GoogleDocsCredentialType, "")); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want one per item", len(calls))
	}
	for index, want := range []string{"Ada", "{{ $env.SECRET }}"} {
		replace := calls[index].Body["requests"].([]any)[0].(map[string]any)["replaceAllText"].(map[string]any)
		if replace["containsText"].(map[string]any)["text"] != "{{name}}" || replace["replaceText"] != want {
			t.Errorf("item %d: replace = %#v, want {{name}} replaced with %q (a resolved value is never evaluated again)", index, replace, want)
		}
	}
}

// The actions were a JSON box before they were rows, so a saved workflow can
// hold them as the rows' object, as its text, or as a list on its own.
func TestGoogleDocsRunsTheSameActionsHoweverTheyAreStored(t *testing.T) {
	actions := []any{
		map[string]any{"action": "insert", "object": "text", "text": "Hello", "locationChoice": "location", "index": float64(3)},
		// What a new row leaves unsaid is what its form shows.
		map[string]any{"text": "Bye"},
		map[string]any{"action": "replaceAll", "object": "text", "text": "a", "replaceText": "b"},
		map[string]any{"action": "delete", "object": "contentRange", "startIndex": "2", "endIndex": float64(6), "insertSegment": "body", "segmentId": "leftover"},
	}
	want := []any{
		map[string]any{"insertText": map[string]any{"text": "Hello", "location": map[string]any{"index": float64(3), "segmentId": ""}}},
		map[string]any{"insertText": map[string]any{"text": "Bye", "endOfSegmentLocation": map[string]any{"segmentId": ""}}},
		map[string]any{"replaceAllText": map[string]any{"containsText": map[string]any{"text": "a", "matchCase": false}, "replaceText": "b"}},
		map[string]any{"deleteContentRange": map[string]any{"range": map[string]any{"startIndex": float64(2), "endIndex": float64(6), "segmentId": ""}}},
	}
	text, err := json.Marshal(map[string]any{"actionFields": actions})
	if err != nil {
		t.Fatal(err)
	}
	for name, stored := range map[string]any{"rows": map[string]any{"actionFields": actions}, "text": string(text), "list": actions} {
		fake := newFakeDocs(t)
		fake.on("POST /v1/documents/doc1:batchUpdate", func(fakeGoogleCall) (int, any) {
			return http.StatusOK, map[string]any{"documentId": "doc1"}
		})
		if _, err := runDocs(t, fake, map[string]any{"operation": "update", "documentURL": "doc1", "actionsUi": stored}); err != nil {
			t.Fatalf("%s: Execute() error = %v", name, err)
		}
		if got := fake.recorded()[0].Body["requests"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: requests = %#v, want %#v", name, got, want)
		}
	}
}

func TestGoogleDocsWriteControl(t *testing.T) {
	for name, test := range map[string]struct{ stored, want any }{
		"fields":       {map[string]any{"control": "targetRevisionId", "value": "r1"}, map[string]any{"targetRevisionId": "r1"}},
		"text":         {`{"control":"requiredRevisionId","value":"r2"}`, map[string]any{"requiredRevisionId": "r2"}},
		"whole text":   {`{"writeControlObject":{"control":"targetRevisionId","value":"r4"}}`, map[string]any{"targetRevisionId": "r4"}},
		"default mode": {map[string]any{"value": "r3"}, map[string]any{"requiredRevisionId": "r3"}},
		"nothing yet":  {map[string]any{"value": ""}, nil},
	} {
		fake := newFakeDocs(t)
		fake.on("POST /v1/documents/doc1:batchUpdate", func(fakeGoogleCall) (int, any) {
			return http.StatusOK, map[string]any{"documentId": "doc1"}
		})
		var updateFields any = map[string]any{"writeControlObject": test.stored}
		if name == "whole text" {
			updateFields = test.stored
		}
		if _, err := runDocs(t, fake, map[string]any{
			"operation": "update", "documentURL": "doc1",
			"actionsUi":    map[string]any{"actionFields": []any{map[string]any{"action": "insert", "text": "x"}}},
			"updateFields": updateFields,
		}); err != nil {
			t.Fatalf("%s: Execute() error = %v", name, err)
		}
		if got := fake.recorded()[0].Body["writeControl"]; !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: writeControl = %#v, want %#v", name, got, test.want)
		}
	}
}

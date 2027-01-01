package n8n_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func driveExpression(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

// n8n leaves a setting at its default out of the file. An upload carries no
// operation at all, and read as this node's own default it was a search.
func TestGoogleDriveImportsWhatN8nLeavesOut(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version    float64
		parameters string
		want       map[string]any
		gone       []string
	}{
		"an upload": {3, `{"name":"={{ $json.n }}","inputDataFieldName":"=pdf","folderId":{"__rl":true,"mode":"list","value":"F"}}`,
			map[string]any{"operation": "upload", "binaryPropertyName": driveExpression("pdf")}, []string{"inputDataFieldName"}},
		"a new folder":     {3, `{"resource":"folder","name":"Docs"}`, map[string]any{"operation": "create"}, nil},
		"a search by name": {3, `{"resource":"fileFolder","queryString":"invoice"}`, map[string]any{"operation": "search", "searchMethod": "name", "limit": 50.0}, nil},
		"a search for all": {3, `{"resource":"fileFolder","searchMethod":"query","queryString":"trashed = true","returnAll":true}`,
			map[string]any{"searchMethod": "query", "returnAll": true}, []string{"limit"}},
		"a new shared drive": {3, `{"resource":"drive","name":"Team"}`, map[string]any{"operation": "create"}, nil},
		"a download":         {3, `{"operation":"download","options":{"binaryPropertyName":"={{ $json.field }}"}}`, map[string]any{"binaryPropertyName": driveExpression("{{ $json.field }}")}, nil},
		"an update":          {3, `{"operation":"update","newUpdatedFileName":"b.txt"}`, map[string]any{"name": "b.txt"}, []string{"newUpdatedFileName"}},
		"a copy beside its file": {3, `{"operation":"copy","folderId":{"__rl":true,"mode":"list","value":"old"}}`,
			map[string]any{"operation": "copy"}, []string{"folderId", "sameFolder"}},
		"a shared folder": {3, `{"resource":"folder","operation":"share","folderNoRootId":{"__rl":true,"mode":"id","value":"F"},
			"permissionsUi":{"permissionsValues":{"role":"writer","type":"user","emailAddress":"={{ $json.email }}"}}}`,
			map[string]any{"folderId": map[string]any{"__rl": true, "mode": "id", "value": "F"}, "role": "writer", "type": "user", "emailAddress": driveExpression("{{ $json.email }}")},
			[]string{"permissionsUi", "folderNoRootId"}},
		"version 1, a file": {1, `{"binaryData":true,"name":"a.txt","parents":["F"]}`, map[string]any{"operation": "upload", "folderId": "F"}, []string{"parents", "binaryData"}},
		"version 1, a text": {1, `{"name":"a.txt","fileContent":"={{ $json.text }}"}`, map[string]any{"operation": "createFromText", "content": driveExpression("{{ $json.text }}")}, []string{"fileContent"}},
	} {
		t.Run(name, func(t *testing.T) {
			imported, result := importNode(t, "n8n-nodes-base.googleDrive", test.version, test.parameters)
			for _, issue := range result.Unsupported {
				if issue.Severity == n8n.SeverityBlocking {
					t.Errorf("reported %+v", issue)
				}
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			for _, key := range test.gone {
				if got, set := imported.Parameters[key]; set {
					t.Errorf("%s = %#v, want it in the field that the form shows", key, got)
				}
			}
		})
	}
}

// A step made here goes out in the shape n8n's version 3 reads.
func TestGoogleDriveExportsInN8nsShape(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ native, want string }{
		"search": {`{"operation":"search","queryString":"name contains 'a'"}`, `{"limit":100,"queryString":"name contains 'a'","resource":"fileFolder","searchMethod":"query"}`},
		"upload": {`{"operation":"upload","binaryPropertyName":"pdf","folderId":"F"}`, `{"folderId":{"__rl":true,"mode":"id","value":"F"},"inputDataFieldName":"pdf"}`},
		"share a folder": {`{"resource":"folder","operation":"share","folderId":"F","type":"anyone","role":"writer","options":{"allowFileDiscovery":true}}`,
			`{"folderNoRootId":{"__rl":true,"mode":"id","value":"F"},"operation":"share","options":{},"permissionsUi":{"permissionsValues":{"allowFileDiscovery":true,"role":"writer","type":"anyone"}},"resource":"folder"}`},
		"delete for good": {`{"operation":"delete","fileId":"X"}`, `{"fileId":{"__rl":true,"mode":"id","value":"X"},"operation":"deleteFile","options":{"deletePermanently":true}}`},
		"copy elsewhere":  {`{"operation":"copy","fileId":"X","folderId":"F"}`, `{"fileId":{"__rl":true,"mode":"id","value":"X"},"folderId":{"__rl":true,"mode":"id","value":"F"},"operation":"copy","sameFolder":false}`},
	} {
		t.Run(name, func(t *testing.T) {
			var parameters map[string]any
			if err := json.Unmarshal([]byte(test.native), &parameters); err != nil {
				t.Fatal(err)
			}
			exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{{
				ID: "d", Name: "D", Type: n8n.GoogleDriveNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
			}}}, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := json.Marshal(exported.Document.Nodes[0].Parameters); string(got) != test.want {
				t.Errorf("exported %s\nwant     %s", got, test.want)
			}
		})
	}
}

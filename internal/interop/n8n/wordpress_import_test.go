package n8n_test

// The WordPress mapping. Each shape below was written here to match a shape
// n8n saves for its WordPress node at version 1; none is copied from a
// template, and the expressions are this file's own.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const wordPressN8NType = "n8n-nodes-base.wordpress"

func TestWordPressImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.WordPressNodeType != nodes.WordPressNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.WordPressNodeType, nodes.WordPressNodeType)
	}
}

func decodeParameters(t *testing.T, parameters string) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(parameters), &decoded); err != nil {
		t.Fatalf("bad fixture %s: %v", parameters, err)
	}
	return decoded
}

func wordPressValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.WordPressNodeType, workflow.V(1))
	if !found {
		t.Fatal("the WordPress node is not registered")
	}
	return definition.Validate(imported)
}

// Every shape n8n saves for a post imports as the native node with nothing
// blocking, carries its expressions as expressions however deep they sit,
// writes down the defaults the export left out, and goes back out as it came.
func TestWordPressShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters string
		// want is a few of the imported parameters, with the defaults filled.
		want map[string]any
	}{
		{
			name:       "create with content and a status",
			parameters: `{"title":"={{ $json.heading }}","additionalFields":{"content":"={{ $json.html }}","status":"draft"}}`,
			want: map[string]any{
				"resource": "post", "operation": "create",
				"title": map[string]any{"mode": "expression", "value": "{{ $json.heading }}"},
				"additionalFields": map[string]any{
					"content": map[string]any{"mode": "expression", "value": "{{ $json.html }}"}, "status": "draft",
				},
			},
		},
		{
			name:       "create with a format and a slug",
			parameters: `{"title":"={{ $json.t }}","additionalFields":{"content":"body","format":"standard","slug":"={{ $json.s }}","status":"publish"}}`,
			want: map[string]any{"operation": "create", "additionalFields": map[string]any{
				"content": "body", "format": "standard", "status": "publish",
				"slug": map[string]any{"mode": "expression", "value": "{{ $json.s }}"},
			}},
		},
		{
			name: "create with a template, sticky and comments closed",
			parameters: `{"title":"Launch","additionalFields":{"commentStatus":"closed","content":"x",` +
				`"postTemplate":{"values":{"elementor":true,"template":"elementor_canvas"}},"slug":"launch","status":"publish","sticky":true}}`,
			want: map[string]any{"additionalFields": map[string]any{
				"commentStatus": "closed", "content": "x", "slug": "launch", "status": "publish", "sticky": true,
				"postTemplate": map[string]any{"values": map[string]any{"elementor": true, "template": "elementor_canvas"}},
			}},
		},
		{
			name: "create with an author and categories",
			parameters: `{"title":"={{ $json.t }}","additionalFields":{"authorId":"={{ $json.author }}","categories":[3,9],"commentStatus":"open",` +
				`"content":"c","postTemplate":{"values":{"elementor":false}},"slug":"s","status":"draft","sticky":false}}`,
			want: map[string]any{"additionalFields": map[string]any{
				"authorId": map[string]any{"mode": "expression", "value": "{{ $json.author }}"}, "categories": []any{3.0, 9.0},
				"commentStatus": "open", "content": "c", "postTemplate": map[string]any{"values": map[string]any{"elementor": false}},
				"slug": "s", "status": "draft", "sticky": false,
			}},
		},
		{
			name:       "create with nothing beside the title",
			parameters: `{"title":"Plain","additionalFields":{}}`,
			want:       map[string]any{"resource": "post", "operation": "create", "title": "Plain", "additionalFields": map[string]any{}},
		},
		{
			name:       "get",
			parameters: `{"operation":"get","options":{},"postId":"={{ $json.id }}"}`,
			want: map[string]any{
				"resource": "post", "operation": "get", "options": map[string]any{},
				"postId": map[string]any{"mode": "expression", "value": "{{ $json.id }}"},
			},
		},
		{
			name:       "update the content",
			parameters: `{"operation":"update","postId":"={{ $json.id }}","updateFields":{"content":"={{ $json.body }}"}}`,
			want: map[string]any{"operation": "update", "updateFields": map[string]any{
				"content": map[string]any{"mode": "expression", "value": "{{ $json.body }}"},
			}},
		},
		{
			name:       "update the status",
			parameters: `{"operation":"update","postId":"12","updateFields":{"status":"publish"}}`,
			want:       map[string]any{"operation": "update", "postId": "12", "updateFields": map[string]any{"status": "publish"}},
		},
		{
			name:       "get many at n8n's default limit",
			parameters: `{"operation":"getAll","options":{"status":"draft","orderBy":"date"}}`,
			want:       map[string]any{"operation": "getAll", "returnAll": false, "limit": 5.0},
		},
		{
			name:       "get many, all of them",
			parameters: `{"operation":"getAll","returnAll":true,"options":{}}`,
			want:       map[string]any{"operation": "getAll", "returnAll": true},
		},
		{
			name:       "delete for good",
			parameters: `{"operation":"delete","postId":"4","options":{"force":true}}`,
			want:       map[string]any{"operation": "delete", "postId": "4", "options": map[string]any{"force": true}},
		},
		{
			name:       "a page",
			parameters: `{"resource":"page","title":"About","additionalFields":{"parent":2,"menuOrder":1,"pageTemplate":{"values":{"template":"full.php"}}}}`,
			want:       map[string]any{"resource": "page", "operation": "create"},
		},
		{
			name:       "a page listing from a later page",
			parameters: `{"resource":"page","operation":"getAll","limit":7,"options":{"page":3,"parent":1}}`,
			want:       map[string]any{"resource": "page", "operation": "getAll", "returnAll": false, "limit": 7.0},
		},
		{
			name:       "an operation chosen per item",
			parameters: `{"operation":"={{ $json.op }}","postId":"1"}`,
			want:       map[string]any{"operation": map[string]any{"mode": "expression", "value": "{{ $json.op }}"}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, wordPressN8NType, 1, test.parameters)
			if imported.Type != nodes.WordPressNodeType || imported.TypeVersion != workflow.V(1) {
				t.Fatalf("imported as %s@%v, want %s@1", imported.Type, imported.TypeVersion, nodes.WordPressNodeType)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if _, present := imported.Parameters["limit"]; present && imported.Parameters["returnAll"] == true {
				t.Error("a limit was written for a listing that returns all")
			}
			if err := wordPressValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != wordPressN8NType || exported.TypeVersion != 1 {
				t.Errorf("exported as %s@%v", exported.Type, exported.TypeVersion)
			}
			if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// A create with no title imports as the WordPress node, not a placeholder, and
// says it needs one: WordPress will not save a post without it and n8n would
// not run it either. Nothing is invented in its place.
func TestWordPressCreateWithoutATitleBlocksUntilOneIsSet(t *testing.T) {
	t.Parallel()
	for _, parameters := range []string{`{}`, `{"additionalFields":{}}`, `{"title":"","additionalFields":{"status":"draft"}}`, `{"title":"= "}`} {
		imported, result := importNode(t, wordPressN8NType, 1, parameters)
		if imported.Type != nodes.WordPressNodeType {
			t.Errorf("%s: imported as %s, want the WordPress node", parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) != 1 || blocking[0].Field != "title" || !strings.Contains(blocking[0].Reason, "no title") {
			t.Errorf("%s: blocking = %+v, want one about the title", parameters, blocking)
		}
		if title, present := imported.Parameters["title"]; present && title != "" && !reflect.DeepEqual(title, map[string]any{"mode": "expression", "value": " "}) {
			t.Errorf("%s: a title %#v was invented", parameters, title)
		}
		if imported.Parameters["operation"] != "create" || imported.Parameters["resource"] != "post" {
			t.Errorf("%s: defaults = %v / %v", parameters, imported.Parameters["resource"], imported.Parameters["operation"])
		}
	}
	// An update needs no title.
	if _, result := importNode(t, wordPressN8NType, 1, `{"operation":"update","postId":"3","updateFields":{}}`); len(blockingFor(result, "Legacy")) > 0 {
		t.Errorf("an update without a title was blocked: %+v", blockingFor(result, "Legacy"))
	}
}

// What the native node does not do arrives as the placeholder, with the reason
// naming it, and goes back out as n8n wrote it.
func TestWordPressRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ parameters, want string }{
		{`{"resource":"user","operation":"create","username":"ada","name":"Ada","email":"a@example.test","password":"x"}`, "user resource"},
		{`{"resource":"user","operation":"getAll"}`, "user resource"},
		{`{"authType":"oAuth2","title":"x"}`, "signs in with oAuth2"},
		{`{"authType":"={{ $json.how }}","title":"x"}`, "signs in with an expression"},
		{`{"allowUnauthorizedCerts":true,"title":"x"}`, "certificate check"},
		{`{"operation":"get","postId":"1","options":{"allowUnauthorizedCerts":true}}`, "certificate check"},
		{`{"resource":"comment"}`, "comment resource"},
		{`{"operation":"publish","postId":"1"}`, "runs post: publish"},
		{`{"title":"x","additionalFields":{"excerpt":"short"}}`, "sets excerpt"},
		{`{"resource":"page","title":"x","additionalFields":{"sticky":true,"format":"aside"}}`, "sets format, sticky"},
		{`{"operation":"update","postId":"1","updateFields":{"meta":{"k":"v"}}}`, "sets meta"},
		{`{"operation":"getAll","options":{"offset":10}}`, "sets offset"},
		{`{"operation":"delete","postId":"1","options":{"reassign":2}}`, "sets reassign"},
	} {
		imported, result := importNode(t, wordPressN8NType, 1, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %s, want the placeholder", test.parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) == 0 || !strings.Contains(blocking[0].Reason, test.want) {
			t.Errorf("%s: blocking = %+v, want a reason naming %q", test.parameters, blocking, test.want)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != wordPressN8NType ||
			!reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
			t.Errorf("%s: exported as %s %#v", test.parameters, exported.Type, exported.Parameters)
		}
	}
	// A resource only an item settles passes; the node refuses a user per item.
	if imported, _ := importNode(t, wordPressN8NType, 1, `{"resource":"={{ $json.kind }}","title":"x"}`); imported.Type != nodes.WordPressNodeType {
		t.Errorf("an expression resource imported as %s", imported.Type)
	}
}

// Certificate checks left on say nothing and leave nothing behind; a
// parameter the node does not read is named and dropped.
func TestWordPressDropsWhatItDoesNotRead(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, wordPressN8NType, 1, `{"allowUnauthorizedCerts":false,"title":"x","customHeader":"y","options":{"allowUnauthorizedCerts":false}}`)
	if imported.Type != nodes.WordPressNodeType {
		t.Fatalf("imported as %s", imported.Type)
	}
	if _, kept := imported.Parameters["allowUnauthorizedCerts"]; kept {
		t.Error("allowUnauthorizedCerts was carried")
	}
	if options, _ := imported.Parameters["options"].(map[string]any); len(options) != 0 {
		t.Errorf("options = %#v, want the certificate switch gone", options)
	}
	if _, kept := imported.Parameters["customHeader"]; kept {
		t.Error("an unknown parameter was carried")
	}
	var dropped []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityDropped {
			dropped = append(dropped, issue)
		}
	}
	if len(dropped) != 1 || dropped[0].Field != "customHeader" {
		t.Errorf("dropped = %+v, want customHeader alone", dropped)
	}
}

// A node built here goes out in n8n's shape: expressions with their `=` at any
// depth, and n8n's defaults left out as n8n leaves them out.
func TestWordPressExportWritesN8NsShape(t *testing.T) {
	t.Parallel()
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "Built here", Settings: map[string]any{},
		Nodes: []workflow.Node{{
			ID: "wp", Name: "Publish", Type: nodes.WordPressNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{
				"authType": "basicAuth", "resource": "post", "operation": "getAll", "returnAll": false, "limit": 5,
				"options": map[string]any{"search": map[string]any{"mode": "expression", "value": "{{ $json.q }}"}},
			},
		}},
		Connections: []workflow.Connection{},
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	if len(exported.Document.Nodes) != 1 {
		t.Fatalf("exported %d nodes", len(exported.Document.Nodes))
	}
	got := exported.Document.Nodes[0]
	want := map[string]any{"operation": "getAll", "options": map[string]any{"search": "={{ $json.q }}"}}
	if got.Type != wordPressN8NType || got.TypeVersion != 1 || !reflect.DeepEqual(got.Parameters, want) {
		t.Errorf("exported %s@%v %#v\nwant %#v", got.Type, got.TypeVersion, got.Parameters, want)
	}
	for _, issue := range exported.Lossy {
		if issue.NodeName == "Publish" {
			t.Errorf("export issue: %+v", issue)
		}
	}
}

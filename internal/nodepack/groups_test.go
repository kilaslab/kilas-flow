package nodepack_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	sdk "github.com/kilaslab/kilas-flow/pkg/sdk"
)

// tableManifest is a pack with one table parameter; groups is its rows.
func tableManifest(baseURL, kind, groups string) []byte {
	return []byte(`{
		"type": "pack.table", "version": 1, "displayName": "Table", "category": "Apps",
		"requestDefaults": {"baseURL": "` + baseURL + `"},
		"resources": [{"name": "form", "operations": [
			{"name": "send", "method": "POST", "url": "/form", "sends": [
				{"from": "questions", "type": "body", "property": "fields",
				 "value": "{{ $value.rows.map(q => ({key: q.key, choices: (q.choices || '').split(',').map(c => c.trim()).filter(c => c != '')})) }}"}
			]}
		]}],
		"parameters": [{"key": "questions", "label": "Questions", "kind": "` + kind + `",
			"typeOptions": {"multipleValues": true}, "groups": ` + groups + `}]
	}`)
}

const tableRows = `[{"key": "rows", "label": "Question", "fields": [
	{"key": "key", "label": "Name", "kind": "string", "required": true},
	{"key": "type", "label": "Type", "kind": "options", "default": "text",
	 "options": [{"value": "text", "label": "Text"}, {"value": "choice", "label": "Choice"}]},
	{"key": "choices", "label": "Choices", "kind": "string", "visibleWhen": [{"key": "type", "equals": "choice"}]}
]}]`

// A table a pack declares reaches the editor as rows, and what the author
// filled in reaches the service in the shape the pack's template gives it.
func TestAPackDeclaresATableOfRows(t *testing.T) {
	var sent map[string]any
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer service.Close()

	manifest := tableManifest(service.URL, "fixedCollection", tableRows)
	if issues := nodepack.ValidateBytes(manifest, "pack.json"); len(issues) != 0 {
		t.Fatalf("a well-formed table was refused: %v", issues)
	}
	pack, err := nodepack.Decode(manifest)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	installed := installDirDeps(localPolicy())
	if err := nodepack.Register(installed.definitions, installed.routes, installed.executors, installed.options, pack); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	definition, _ := installed.definitions.Get("pack.table", workflow.V(1))
	table := definition.Parameters[2]
	if len(table.Groups) != 1 || table.Groups[0].Key != "rows" || table.Groups[0].Label != "Question" || len(table.Groups[0].Fields) != 3 {
		t.Fatalf("groups = %+v, want the declared row", table.Groups)
	}
	if want := []property.VisibilityCondition{{Key: "type", Equals: "choice"}}; !reflect.DeepEqual(table.Groups[0].Fields[2].VisibleWhen, want) {
		t.Errorf("visibleWhen = %+v, want %+v", table.Groups[0].Fields[2].VisibleWhen, want)
	}

	executor, _ := installed.executors.Lookup(definition.ExecutorID)
	_, err = executor.Execute(context.Background(), workflow.IRNode{
		ID: "n", Name: "Table", Type: "pack.table", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resource": "form", "operation": "send", "questions": map[string]any{"rows": []any{
			map[string]any{"key": "name", "type": "text"},
			map[string]any{"key": "size", "type": "choice", "choices": "S, M ,,L"},
		}}},
	}, workflow.NodeInput{}, engine.Request{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := map[string]any{"fields": []any{
		map[string]any{"key": "name", "choices": []any{}},
		map[string]any{"key": "size", "choices": []any{"S", "M", "L"}},
	}}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("sent = %v, want %v", sent, want)
	}
}

// rowWithList is a row of two fields, the first with a list of its own.
func rowWithList(field, loader string) string {
	return `[{"key": "rows", "label": "R", "fields": [
		{` + field + `, "label": "A", "loadOptions": {"source": "http", "endpoint": "https://api.example/a", "valueField": "id"` + loader + `}},
		{"key": "b", "label": "B", "kind": "string"}
	]}]`
}

// A field of a row can list the service's own records, and share its key with
// a parameter that lists the same ones.
func TestAFieldOfARowLoadsItsList(t *testing.T) {
	t.Parallel()

	const products = `"kind": "options", "loadOptions": {"source": "http", "endpoint": "https://api.example/products", "valueField": "id", "dependsOn": ["shop"]}`
	manifest := func(rowList string) []byte {
		return []byte(`{
			"type": "pack.pay", "version": 1, "displayName": "Pay", "category": "Apps",
			"requestDefaults": {"baseURL": "https://api.example"},
			"resources": [{"name": "payment", "operations": [
				{"name": "one", "method": "POST", "url": "/one", "sends": [{"from": "product", "type": "body", "property": "product"}]},
				{"name": "several", "method": "POST", "url": "/several", "sends": [{"from": "items", "type": "body", "property": "items"}]}
			]}],
			"parameters": [
				{"key": "shop", "label": "Shop", "kind": "string"},
				{"key": "product", "label": "Product", ` + products + `, "resources": ["payment"], "operations": ["one"]},
				{"key": "items", "label": "Products", "kind": "fixedCollection", "typeOptions": {"multipleValues": true}, "resources": ["payment"], "operations": ["several"],
				 "groups": [{"key": "rows", "label": "Product", "fields": [{"key": "product", "label": "Product", ` + rowList + `}]}]}
			]
		}`)
	}
	if issues := nodepack.ValidateBytes(manifest(products), "pack.json"); len(issues) != 0 {
		t.Fatalf("a row with a list was refused: %v", issues)
	}
	pack, err := nodepack.Decode(manifest(products))
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	definition, _, err := nodepack.Load(pack)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	items := definition.Parameters[len(definition.Parameters)-1]
	if loader := items.Groups[0].Fields[0].LoadOptions; loader == nil || loader.Endpoint != "https://api.example/products" {
		t.Errorf("the row's loader = %+v, want the one the pack declared", loader)
	}

	// The same key with a list of something else: a row would be offered the
	// parameter's list, because the editor asks for a list by key.
	other := strings.Replace(products, "/products", "/services", 1)
	if joined := strings.Join(issueMessages(nodepack.ValidateBytes(manifest(other), "pack.json")), " "); !strings.Contains(joined, "give one of them another key") {
		t.Errorf("refusals = %q, want the key named", joined)
	}
}

func TestATableRefusesWhatACellCannotBe(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ kind, groups, says string }{
		"rows on a text parameter": {"string", tableRows, "groups belong to a fixedCollection"},
		"no fields":                {"fixedCollection", `[{"key": "rows", "label": "R", "fields": []}]`, "at least one field"},
		"a table in a cell": {"fixedCollection", `[{"key": "rows", "label": "R", "fields": [{"key": "a", "label": "A", "kind": "fixedCollection"}]}]`,
			"not \"fixedCollection\""},
		"a loader in a cell": {"fixedCollection", `[{"key": "rows", "label": "R", "fields": [{"key": "a", "label": "A", "kind": "options", "loadOptions": {"source": "http"}}]}]`,
			"field \"a\": loadOptions: "},
		"a loader on a text cell":              {"fixedCollection", rowWithList(`"key": "a", "kind": "string"`, ``), "only options, multiOptions"},
		"a cell's loader of the server's own":  {"fixedCollection", strings.Replace(rowWithList(`"key": "a", "kind": "options"`, ``), `"http"`, `"internal", "name": "datastores"`, 1), "internal loaders are the server's own"},
		"a cell's loader, another credential":  {"fixedCollection", rowWithList(`"key": "a", "kind": "options"`, `, "credentialType": "otherApi"`), "does not require"},
		"a cell's loader, a field of its row":  {"fixedCollection", rowWithList(`"key": "a", "kind": "options"`, `, "dependsOn": ["b"]`), "can't follow the row's other fields"},
		"a cell's loader, an address in a row": {"fixedCollection", strings.Replace(rowWithList(`"key": "a", "kind": "options"`, `, "baseUrlParameter": "b"`), "https://api.example/a", "/a", 1), "can't follow the row's other fields"},
		"a cell's list under another's key":    {"fixedCollection", rowWithList(`"key": "questions", "kind": "options"`, ``), "give one of them another key"},
		"a cell's list under the resource key": {"fixedCollection", rowWithList(`"key": "resource", "kind": "options"`, ``), "give one of them another key"},
		"a condition on another row": {"fixedCollection", `[{"key": "rows", "label": "R", "fields": [{"key": "a", "label": "A", "kind": "string", "visibleWhen": [{"key": "b", "equals": 1}]}]}]`,
			"not a field of its row"},
	} {
		issues := nodepack.ValidateBytes(tableManifest("https://api.example", test.kind, test.groups), "pack.json")
		if joined := strings.Join(issueMessages(issues), " "); !strings.Contains(joined, test.says) {
			t.Errorf("%s: refusals = %q, want one saying %q", name, joined, test.says)
		}
	}
}

// The rules on a row's list hold in every kind of pack that has rows.
func TestATriggersAndAModulesRowsAreHeldToTheSameLists(t *testing.T) {
	t.Parallel()
	parameters := `"parameters": [{"key": "questions", "label": "Questions", "kind": "fixedCollection", "groups": ` +
		rowWithList(`"key": "a", "kind": "options"`, `, "dependsOn": ["b"]`) + `}]`
	for name, pack := range map[string]string{
		"trigger": `{"type": "pack.alert", "version": 1, "displayName": "Alert", "category": "Triggers",
			"trigger": {"hostEvents": {"catalogue": [{"type": "a.b", "title": "A", "schema": {}, "sample": {}}]}}, ` + parameters + `}`,
		"module": `{"type": "pack.module", "version": 1, "displayName": "Module", "category": "Apps",
			"module": {"file": "node.wasm", "abi": "` + sdk.ABIVersion + `", "sha256": "` + strings.Repeat("0", 64) + `"}, ` + parameters + `}`,
	} {
		if joined := strings.Join(issueMessages(nodepack.ValidateBytes([]byte(pack), "pack.json")), " "); !strings.Contains(joined, "can't follow the row's other fields") {
			t.Errorf("%s: refusals = %q, want the row's list refused", name, joined)
		}
	}
}

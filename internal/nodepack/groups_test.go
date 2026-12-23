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

func TestATableRefusesWhatACellCannotBe(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ kind, groups, says string }{
		"rows on a text parameter": {"string", tableRows, "groups belong to a fixedCollection"},
		"no fields":                {"fixedCollection", `[{"key": "rows", "label": "R", "fields": []}]`, "at least one field"},
		"a table in a cell": {"fixedCollection", `[{"key": "rows", "label": "R", "fields": [{"key": "a", "label": "A", "kind": "fixedCollection"}]}]`,
			"not \"fixedCollection\""},
		"a loader in a cell": {"fixedCollection", `[{"key": "rows", "label": "R", "fields": [{"key": "a", "label": "A", "kind": "options", "loadOptions": {"source": "http"}}]}]`,
			"unknown field \"loadOptions\""},
		"a condition on another row": {"fixedCollection", `[{"key": "rows", "label": "R", "fields": [{"key": "a", "label": "A", "kind": "string", "visibleWhen": [{"key": "b", "equals": 1}]}]}]`,
			"not a field of its row"},
	} {
		issues := nodepack.ValidateBytes(tableManifest("https://api.example", test.kind, test.groups), "pack.json")
		if joined := strings.Join(issueMessages(issues), " "); !strings.Contains(joined, test.says) {
			t.Errorf("%s: refusals = %q, want one saying %q", name, joined, test.says)
		}
	}
}

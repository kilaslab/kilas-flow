package n8n_test

// n8n's Hacker News node imports onto the native one and goes back out as it
// came. The fixtures are written here in the two shapes the template corpus
// holds (an article read under n8n's defaults, and a search with a limit and
// additional fields) and in shapes a hand-edited file could hold besides.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const hnN8NType = "n8n-nodes-base.hackerNews"

// hnFixture is one Hacker News node named News behind a manual trigger.
func hnFixture(parameters string) string {
	return `{
	  "name": "News",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"News","type":"` + hnN8NType + `","typeVersion":1,"position":[220,0],"parameters":` + parameters + `}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"News","type":"main","index":0}]]}}
	}`
}

// hnIssues are the import's issues on the News node.
func hnIssues(result n8n.ImportResult) []n8n.ImportIssue {
	var issues []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "News" {
			issues = append(issues, issue)
		}
	}
	return issues
}

// hnExported exports a document and returns the News node as n8n gets it.
func hnExported(t *testing.T, document workflow.Document) n8n.Node {
	t.Helper()
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, issue := range exported.Lossy {
		if issue.NodeName == "News" {
			t.Errorf("export issue on the News node: %#v", issue)
		}
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "News" {
			return candidate
		}
	}
	t.Fatal("the export has no News node")
	return n8n.Node{}
}

// The mirrored type is the node's, and the node's defaults are n8n's: an
// import leaves out what n8n left out, so the two must agree.
func TestHackerNewsImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.HackerNewsNodeType != nodes.HackerNewsNodeType {
		t.Fatalf("n8n.HackerNewsNodeType = %q, nodes.HackerNewsNodeType = %q", n8n.HackerNewsNodeType, nodes.HackerNewsNodeType)
	}
	definition, found := registry(t).Get(nodes.HackerNewsNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Hacker News node is not registered")
	}
	defaults := map[string]any{}
	for _, parameter := range definition.Parameters {
		defaults[parameter.Key] = parameter.Default
	}
	for key, want := range map[string]any{"resource": "article", "limit": 100, "returnAll": false} {
		if defaults[key] != want {
			t.Errorf("default %s = %#v, want n8n's %#v", key, defaults[key], want)
		}
	}
	for resource, want := range map[string]string{"all": "getAll", "article": "get", "user": "get"} {
		if got := nodes.HackerNewsDefaultOperation(resource); got != want {
			t.Errorf("default operation of %s = %q, want n8n's %q", resource, got, want)
		}
	}
	if len(definition.Credentials) != 0 {
		t.Errorf("credentials = %#v, want none", definition.Credentials)
	}
}

// The corpus's two shapes and their neighbours. Each imports with no issue at
// all (the node needs no credential), carries its parameters with the
// resource and operation written down, and exports back to the same JSON.
func TestHackerNewsTemplateShapesImportAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters string
		resource   string
		operation  string
	}{
		{`{"articleId":"={{ $json.story_id }}","additionalFields":{}}`, "article", "get"},
		{`{"articleId":"8863","additionalFields":{"includeComments":true}}`, "article", "get"},
		{`{"resource":"all","limit":5,"additionalFields":{"keyword":"ai agents","tags":["story","front_page"]}}`, "all", "getAll"},
		{`{"resource":"all","returnAll":true,"additionalFields":{"keyword":"={{ $json.topic }}"}}`, "all", "getAll"},
		{`{"resource":"user","username":"pg"}`, "user", "get"},
	} {
		t.Run(test.parameters, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, hnFixture(test.parameters))
			imported := nodeByName(result.Document, "News")
			if imported.Type != n8n.HackerNewsNodeType {
				t.Fatalf("imported as %q, want %q", imported.Type, n8n.HackerNewsNodeType)
			}
			if issues := hnIssues(result); len(issues) != 0 {
				t.Errorf("issues = %#v, want none", issues)
			}
			if imported.Parameters["resource"] != test.resource || imported.Parameters["operation"] != test.operation {
				t.Errorf("resource, operation = %v, %v, want %s, %s written down", imported.Parameters["resource"], imported.Parameters["operation"], test.resource, test.operation)
			}
			source := decodeParameters(t, test.parameters)
			for key := range source {
				if _, carried := imported.Parameters[key]; !carried {
					t.Errorf("parameter %s was not carried: %#v", key, imported.Parameters)
				}
			}
			if strings.Contains(test.parameters, `"articleId":"={{`) {
				marker, _ := imported.Parameters["articleId"].(map[string]any)
				if marker["mode"] != "expression" || marker["value"] != "{{ $json.story_id }}" {
					t.Errorf("articleId = %#v, want an expression marker", imported.Parameters["articleId"])
				}
			}
			if strings.Contains(test.parameters, `"keyword":"={{`) {
				fields, _ := imported.Parameters["additionalFields"].(map[string]any)
				marker, _ := fields["keyword"].(map[string]any)
				if marker["mode"] != "expression" {
					t.Errorf("keyword = %#v, want an expression marker inside the collection", fields["keyword"])
				}
			}
			if _, err := workflow.Compile(withID(result.Document), registry(t)); err != nil {
				t.Errorf("Compile() error = %v, want the imported workflow to activate", err)
			}

			exported := hnExported(t, result.Document)
			if exported.Type != hnN8NType || exported.TypeVersion != 1 {
				t.Errorf("exported as %s v%v, want %s v1", exported.Type, exported.TypeVersion, hnN8NType)
			}
			if !reflect.DeepEqual(normalizeNumbers(exported.Parameters), normalizeNumbers(source)) {
				t.Errorf("exported parameters = %#v, want %#v", exported.Parameters, source)
			}
		})
	}
}

// What the node cannot run is named: a resource, an operation or a tag it
// does not have blocks activation, and a parameter the resource does not read
// is dropped by name rather than carried silently.
func TestHackerNewsImportNamesWhatItCannotRun(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters string
		severity   n8n.IssueSeverity
		field      string
		want       string
	}{
		{`{"resource":"job"}`, n8n.SeverityBlocking, "resource", "set it to all, article or user"},
		{`{"resource":"user","operation":"getAll","username":"pg"}`, n8n.SeverityBlocking, "operation", "set it to get"},
		{`{"resource":"all","additionalFields":{"tags":["story","job"]}}`, n8n.SeverityBlocking, "additionalFields.tags", "tags job"},
		{`{"resource":"all","articleId":"1"}`, n8n.SeverityDropped, "articleId", `does not read "articleId" for resource all`},
		{`{"resource":"all","additionalFields":{"includeComments":true}}`, n8n.SeverityDropped, "additionalFields.includeComments", "includeComments"},
		{`{"resource":"={{ $json.what }}","articleId":"1"}`, n8n.SeverityLossy, "resource", "works it out for each item"},
	} {
		t.Run(test.parameters, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, hnFixture(test.parameters))
			if imported := nodeByName(result.Document, "News"); imported.Type != n8n.HackerNewsNodeType {
				t.Fatalf("imported as %q, want the native node with an issue", imported.Type)
			}
			found := false
			for _, issue := range hnIssues(result) {
				if issue.Severity == test.severity && issue.Field == test.field && strings.Contains(issue.Reason, test.want) {
					found = true
				}
			}
			if !found {
				t.Errorf("issues = %#v, want a %s issue on %s saying %q", hnIssues(result), test.severity, test.field, test.want)
			}
		})
	}
}

// A node whose resource is an expression keeps every parameter any resource
// reads, and writes no operation down, so each item picks its own.
func TestHackerNewsImportKeepsAnExpressionResourceOpen(t *testing.T) {
	t.Parallel()
	parameters := `{"resource":"={{ $json.what }}","articleId":"1","username":"pg","additionalFields":{"includeComments":true,"keyword":"go"}}`
	result := importFixture(t, hnFixture(parameters))
	imported := nodeByName(result.Document, "News")
	if _, has := imported.Parameters["operation"]; has {
		t.Errorf("operation = %#v, want none written for an expression resource", imported.Parameters["operation"])
	}
	fields, _ := imported.Parameters["additionalFields"].(map[string]any)
	if imported.Parameters["articleId"] != "1" || imported.Parameters["username"] != "pg" || len(fields) != 2 {
		t.Errorf("parameters = %#v, want every one carried", imported.Parameters)
	}
	exported := hnExported(t, result.Document)
	if !reflect.DeepEqual(normalizeNumbers(exported.Parameters), normalizeNumbers(decodeParameters(t, parameters))) {
		t.Errorf("exported parameters = %#v, want them as imported", exported.Parameters)
	}
}

// withID gives an imported document the ID compilation asks for.
func withID(document workflow.Document) workflow.Document {
	document.ID = "wf_hn_import"
	return document
}

// normalizeNumbers reads every number as a float64, so a parameter that went
// through the document's own number type compares with the fixture's.
func normalizeNumbers(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, nested := range typed {
			out[key] = normalizeNumbers(nested)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, nested := range typed {
			out[index] = normalizeNumbers(nested)
		}
		return out
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	}
	return value
}

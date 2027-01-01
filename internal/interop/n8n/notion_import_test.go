package n8n_test

// The Notion mapping. Each shape below was written here to match a shape n8n
// saves for its Notion node at version 2; none is copied from a template, and
// the IDs, names and expressions are this file's own.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const notionN8NType = "n8n-nodes-base.notion"

func TestNotionImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.NotionNodeType != nodes.NotionNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.NotionNodeType, nodes.NotionNodeType)
	}
	for resource, operations := range map[string][]string{
		"block": {"append", "getAll"}, "database": {"get", "getAll", "search"},
		"databasePage": {"create", "get", "getAll", "update"}, "page": {"create", "get", "archive", "search"},
	} {
		for _, operation := range operations {
			if !nodes.NotionSupports(resource, operation) {
				t.Errorf("the importer passes %s.%s, which the node does not run", resource, operation)
			}
		}
	}
	// n8n's version 2 editor starts each resource on these.
	for resource, operation := range map[string]string{"block": "append", "database": "getAll", "databasePage": "create", "page": "create"} {
		if got := nodes.NotionDefaultOperation(resource); got != operation {
			t.Errorf("the node starts %s on %q, and n8n on %q", resource, got, operation)
		}
	}
	definition, found := registry(t).Get(nodes.NotionNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Notion node is not registered")
	}
	if len(definition.Credentials) != 1 || definition.Credentials[0].Type != "notionApi" {
		t.Errorf("credentials = %+v, want n8n's notionApi", definition.Credentials)
	}
}

func notionValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.NotionNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Notion node is not registered")
	}
	return definition.Validate(imported)
}

const (
	notionDatabaseRL = `{"__rl":true,"value":"0f1e2d3c4b5a69788796a5b4c3d2e1f0","mode":"list","cachedResultName":"Tasks","cachedResultUrl":"https://www.notion.so/0f1e2d3c4b5a69788796a5b4c3d2e1f0"}`
	notionPageRL     = `{"__rl":true,"value":"https://www.notion.so/acme/Plan-1a2b3c4d5e6f708192a3b4c5d6e7f809","mode":"url"}`
)

// Every operation's shape imports as the native node with nothing blocking,
// writes down the defaults an export left out, and goes back out as it came.
func TestNotionShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		version          float64
		want             map[string]any
		lossy            string
	}{
		{
			name:       "create a page by default",
			version:    2.2,
			parameters: `{"pageId":` + notionPageRL + `,"title":"={{ $json.subject }}","blockUi":{"blockValues":[{"textContent":"={{ $json.body }}"},{"type":"to_do","textContent":"Reply","checked":true}]},"options":{"icon":"📝"}}`,
			want:       map[string]any{"resource": "page", "operation": "create"},
		},
		{
			name:       "read a page",
			version:    2,
			parameters: `{"operation":"get","pageId":` + notionPageRL + `,"simple":false}`,
			want:       map[string]any{"resource": "page", "operation": "get", "simple": false},
		},
		{
			name:       "trash a page",
			version:    2.1,
			parameters: `{"operation":"archive","pageId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"}}`,
			want:       map[string]any{"resource": "page", "operation": "archive"},
		},
		{
			name:       "search pages and databases",
			version:    2.2,
			parameters: `{"operation":"search","text":"roadmap","returnAll":true,"options":{"filter":{"filters":{"property":"object","value":"database"}},"sort":{"sortValue":{"direction":"ascending","timestamp":"last_edited_time"}}}}`,
			want:       map[string]any{"resource": "page", "operation": "search", "text": "roadmap", "returnAll": true},
		},
		{
			name:       "list databases by default",
			version:    2.2,
			parameters: `{"resource":"database","limit":20}`,
			want:       map[string]any{"resource": "database", "operation": "getAll", "limit": 20.0},
		},
		{
			name:       "read a database",
			version:    2.2,
			parameters: `{"resource":"database","operation":"get","databaseId":` + notionDatabaseRL + `}`,
			want:       map[string]any{"resource": "database", "operation": "get"},
		},
		{
			name:       "search databases",
			version:    2.1,
			parameters: `{"resource":"database","operation":"search","text":"={{ $json.q }}","simple":false,"options":{"sort":{"sortValue":{"direction":"descending","timestamp":"last_edited_time"}}}}`,
			want:       map[string]any{"resource": "database", "operation": "search", "simple": false},
		},
		{
			name:    "create a database page with every writable type",
			version: 2.2,
			parameters: `{"resource":"databasePage","databaseId":` + notionDatabaseRL + `,"title":"={{ $json.name }}","propertiesUi":{"propertyValues":[` +
				`{"key":"Notes|rich_text","textContent":"={{ $json.notes }}"},` +
				`{"key":"Summary|rich_text","richText":true,"text":{"text":[{"text":"Bold","annotationUi":{"bold":true}},{"text":"link","isLink":true,"textLink":"https://example.test"}]}},` +
				`{"key":"Points|number","numberValue":3},{"key":"Priority|select","selectValue":"High"},{"key":"Tags|multi_select","multiSelectValue":["a","b"]},` +
				`{"key":"Stage|status","statusValue":"Open"},{"key":"Due|date","date":"={{ $now }}","includeTime":false},` +
				`{"key":"Window|date","range":true,"dateStart":"2026-01-01","dateEnd":"2026-01-02","timezone":"Asia/Jakarta"},` +
				`{"key":"Done|checkbox","checkboxValue":true},{"key":"Site|url","urlValue":"https://example.test"},{"key":"Mail|email","emailValue":"a@example.test"},` +
				`{"key":"Phone|phone_number","phoneValue":"+62 1"},{"key":"Owner|people","peopleValue":["u1"]},{"key":"Parent|relation","relationValue":["p1"]},` +
				`{"key":"Spec|files","fileUrls":{"fileUrl":[{"name":"spec","url":"https://example.test/spec.pdf"}]}}]},` +
				`"blockUi":{"blockValues":[{"type":"heading_2","textContent":"Context"}]},"options":{"iconType":"file","icon":"https://example.test/i.png"}}`,
			want: map[string]any{"resource": "databasePage", "operation": "create"},
		},
		{
			name:       "read a database page",
			version:    2.2,
			parameters: `{"resource":"databasePage","operation":"get","pageId":` + notionPageRL + `}`,
			want:       map[string]any{"resource": "databasePage", "operation": "get"},
		},
		{
			name:    "query a database with a manual filter and sorts",
			version: 2.2,
			parameters: `{"resource":"databasePage","operation":"getAll","databaseId":` + notionDatabaseRL + `,"returnAll":true,"filterType":"manual","matchType":"allFilters",` +
				`"filters":{"conditions":[{"key":"Stage|status","condition":"equals","statusValue":"Open"},{"key":"Due|date","condition":"next_week"},` +
				`{"key":"Points|number","condition":"greater_than","numberValue":2},{"key":"Done|checkbox","condition":"equals","checkboxValue":false},` +
				`{"key":"Created|created_time","condition":"after","date":"2026-01-01"}]},` +
				`"options":{"sort":{"sortValue":[{"key":"Due|date","direction":"ascending"},{"timestamp":true,"key":"created_time","direction":"descending"}]},"downloadFiles":false}}`,
			want: map[string]any{"resource": "databasePage", "operation": "getAll", "filterType": "manual", "matchType": "allFilters"},
		},
		{
			name:       "query a database with a JSON filter",
			version:    2.2,
			parameters: `{"resource":"databasePage","operation":"getAll","databaseId":` + notionDatabaseRL + `,"limit":10,"filterType":"json","filterJson":"{\"or\":[{\"property\":\"Stage\",\"status\":{\"equals\":\"Open\"}},{\"property\":\"Done\",\"checkbox\":{\"equals\":false}}]}"}`,
			want:       map[string]any{"filterType": "json", "limit": 10.0},
		},
		{
			name:       "query a database with a filter an item builds",
			version:    2.2,
			parameters: `{"resource":"databasePage","operation":"getAll","databaseId":` + notionDatabaseRL + `,"filterType":"json","filterJson":"={{ JSON.stringify($json.filter) }}"}`,
			want:       map[string]any{"filterType": "json"},
		},
		{
			name:       "update a database page",
			version:    2.2,
			parameters: `{"resource":"databasePage","operation":"update","pageId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"},"propertiesUi":{"propertyValues":[{"key":"Stage|status","statusValue":"Done"},{"key":"={{ $json.field }}","checkboxValue":true}]},"options":{"icon":"✅"}}`,
			want:       map[string]any{"resource": "databasePage", "operation": "update"},
		},
		{
			name:       "append blocks by default",
			version:    2.2,
			parameters: `{"resource":"block","blockId":` + notionPageRL + `,"blockUi":{"blockValues":[{"type":"bulleted_list_item","textContent":"one"},{"type":"quote","richText":true,"text":{"text":[{"textType":"text","text":"two","annotationUi":{"italic":true,"color":"blue"}}]}}]}}`,
			want:       map[string]any{"resource": "block", "operation": "append"},
		},
		{
			name:       "list a block's children",
			version:    2.2,
			parameters: `{"resource":"block","operation":"getAll","blockId":` + notionPageRL + `,"limit":25}`,
			want:       map[string]any{"resource": "block", "operation": "getAll", "limit": 25.0, "simplifyOutput": true},
		},
		{
			name:       "list blocks unsimplified",
			version:    2.1,
			parameters: `{"resource":"block","operation":"getAll","blockId":` + notionPageRL + `,"limit":25,"simplifyOutput":false}`,
			want:       map[string]any{"simplifyOutput": false},
		},
		{
			name:       "list blocks at version 2, which never simplifies",
			version:    2,
			parameters: `{"resource":"block","operation":"getAll","blockId":` + notionPageRL + `,"limit":25}`,
			want:       map[string]any{"simplifyOutput": nil},
		},
		{
			name:       "list nested blocks",
			version:    2.2,
			parameters: `{"resource":"block","operation":"getAll","blockId":` + notionPageRL + `,"returnAll":true,"fetchNestedBlocks":true}`,
			want:       map[string]any{"fetchNestedBlocks": true},
			lossy:      "at most 10 levels deep",
		},
		{
			name:       "an operation an item picks",
			version:    2.2,
			parameters: `{"resource":"databasePage","operation":"={{ $json.op }}","pageId":` + notionPageRL + `}`,
			want:       map[string]any{"resource": "databasePage"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, notionN8NType, test.version, test.parameters)
			if imported.Type != nodes.NotionNodeType || imported.TypeVersion.Float() != test.version {
				t.Fatalf("imported as %s@%v, want %s@%v: %+v", imported.Type, imported.TypeVersion, nodes.NotionNodeType, test.version, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			lossy := ""
			for _, issue := range result.Unsupported {
				if issue.Severity == n8n.SeverityLossy && issue.NodeName == "Legacy" {
					lossy += issue.Reason
				}
			}
			if (test.lossy == "") != (lossy == "") || !strings.Contains(lossy, test.lossy) {
				t.Errorf("lossy notes = %q, want one naming %q", lossy, test.lossy)
			}
			if err := notionValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != notionN8NType || exported.TypeVersion != test.version {
				t.Errorf("exported as %s@%v, want @%v", exported.Type, exported.TypeVersion, test.version)
			}
			if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// n8n fills a hidden type field on each property and condition row from its
// key. It says nothing the key does not, so it is left behind.
func TestNotionDropsTheTypeFieldNDerivesFromTheKey(t *testing.T) {
	t.Parallel()
	const derived = `={{$parameter[\"&key\"].split(\"|\")[1]}}`
	imported, result := importNode(t, notionN8NType, 2.2,
		`{"resource":"databasePage","operation":"update","pageId":"x","propertiesUi":{"propertyValues":[`+
			`{"key":"Stage|status","type":"`+derived+`","statusValue":"Done"},{"key":"Done|checkbox","type":"checkbox","checkboxValue":true}]}}`)
	if imported.Type != nodes.NotionNodeType {
		t.Fatalf("imported as %s: %+v", imported.Type, result.Unsupported)
	}
	rows := imported.Parameters["propertiesUi"].(map[string]any)["propertyValues"].([]any)
	for _, row := range rows {
		if _, present := row.(map[string]any)["type"]; present {
			t.Errorf("row %v kept its type field", row)
		}
	}
	imported, result = importNode(t, notionN8NType, 2.2,
		`{"resource":"databasePage","operation":"getAll","databaseId":"x","filterType":"manual","filters":{"conditions":[{"key":"Done|checkbox","type":"`+derived+`","condition":"equals","checkboxValue":true}]}}`)
	if imported.Type != nodes.NotionNodeType {
		t.Fatalf("imported as %s: %+v", imported.Type, result.Unsupported)
	}
	if row := imported.Parameters["filters"].(map[string]any)["conditions"].([]any)[0].(map[string]any); row["type"] != nil {
		t.Errorf("condition %v kept its type field", row)
	}
}

// What the native node does not do arrives as the placeholder, with the
// reason naming it, and goes back out as n8n wrote it.
func TestNotionRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		version          float64
		parameters, want string
	}{
		{1, `{"resource":"databasePage","operation":"getAll","databaseId":"x"}`, "version 1"},
		{2.2, `{"authentication":"oAuth2"}`, "signs in with oAuth2"},
		{2.2, `{"authentication":"={{ $json.how }}"}`, "signs in with an expression"},
		{2.2, `{"resource":"user","operation":"getAll"}`, "runs user: getAll"},
		{2.2, `{"resource":"block","operation":"delete","blockId":"x"}`, "runs block: delete"},
		{2.2, `{"resource":"database","operation":"create","pageId":"x"}`, "runs database: create"},
		{2.2, `{"resource":"databasePage","operation":"get","pageId":"x","includeRelations":true}`, "sets includeRelations"},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","options":{"filterProperties":["a"]}}`, "sets filterProperties"},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","options":{"downloadFiles":true}}`, "downloads the files"},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","options":{"downloadFiles":"={{ $json.f }}"}}`, "downloads the files"},
		{2.2, `{"resource":"databasePage","operation":"update","pageId":"x","propertiesUi":{"propertyValues":[{"key":"Score|formula"}]}}`, "formula property \"Score\""},
		{2.2, `{"resource":"databasePage","operation":"update","pageId":"x","propertiesUi":{"propertyValues":[{"key":"Done|checkbox","type":"select"}]}}`, "the type \"select\""},
		{2.2, `{"resource":"databasePage","operation":"update","pageId":"x","propertiesUi":{"propertyValues":[{"key":"Done|checkbox","ignoreIfEmpty":true}]}}`, "sets ignoreIfEmpty"},
		{2.2, `{"resource":"databasePage","operation":"update","pageId":"x","propertiesUi":{"propertyValues":[{"key":"Notes|rich_text","richText":true,"text":{"text":[{"textType":"mention","mentionType":"user","user":"u"}]}}]}}`, "sets mentionType, user"},
		{2.2, `{"resource":"databasePage","operation":"update","pageId":"x","propertiesUi":{"propertyValues":[{"key":"Notes|rich_text","richText":true,"text":{"text":[{"textType":"equation","text":"x"}]}}]}}`, "writes a equation text run"},
		{2.2, `{"resource":"block","blockId":"x","blockUi":{"blockValues":[{"type":"image","url":"https://example.test/a.png"}]}}`, "sets url on block 1"},
		{2.2, `{"resource":"block","blockId":"x","blockUi":{"blockValues":[{"type":"code","textContent":"x"}]}}`, "adds a code block"},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","filterType":"manual","filters":{"conditions":[{"key":"Score|formula","condition":"equals","returnType":"number"}]}}`, "sets returnType"},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","filterType":"manual","filters":{"conditions":[{"key":"Score|rollup","condition":"equals"}]}}`, "rollup property \"Score\""},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","filterType":"manual","filters":{"conditions":[{"key":"Done|checkbox","condition":"contains"}]}}`, "by \"contains\""},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","filterType":"manual","filters":{"conditions":[{"key":"Done","condition":"equals"}]}}`, "names no property and type"},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","filterType":"json","filterJson":"{\"property\":\"Done\"}"}`, "Notion would refuse"},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","filterType":"json","filterJson":"{not json"}`, "not valid JSON"},
		{2.2, `{"resource":"databasePage","operation":"getAll","databaseId":"x","filterType":"={{ $json.how }}"}`, "kind of filter with an expression"},
		{2.2, `{"resource":"page","operation":"search","options":{"sort":{"sortValue":{"direction":"ascending","timestamp":"last_edited_time","key":"Name|title"}}}}`, "sets key on a sort"},
	} {
		imported, result := importNode(t, notionN8NType, test.version, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %s, want the placeholder", test.parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) == 0 || !strings.Contains(blocking[0].Reason, test.want) {
			t.Errorf("%s: blocking = %+v, want a reason naming %q", test.parameters, blocking, test.want)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != notionN8NType || exported.TypeVersion != test.version ||
			!reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
			t.Errorf("%s: exported as %s@%v %#v", test.parameters, exported.Type, exported.TypeVersion, exported.Parameters)
		}
	}
}

// The node's own option to trash a page on update has no n8n counterpart, so
// an export leaves it out and says so.
func TestNotionExportSaysWhatN8NCannotHold(t *testing.T) {
	t.Parallel()
	document := workflow.Document{
		Name: "Trash on update",
		Nodes: []workflow.Node{{
			ID: "n", Name: "Notion", Type: nodes.NotionNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"resource": "databasePage", "operation": "update", "pageId": "x", "options": map[string]any{"archive": true, "icon": "🗑"}},
		}},
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	node := exported.Document.Nodes[0]
	if node.Type != notionN8NType || node.TypeVersion != 2.2 {
		t.Fatalf("exported as %s@%v, want %s@2.2", node.Type, node.TypeVersion, notionN8NType)
	}
	if want := map[string]any{"resource": "databasePage", "operation": "update", "pageId": "x", "options": map[string]any{"icon": "🗑"}}; !reflect.DeepEqual(node.Parameters, want) {
		t.Errorf("exported parameters = %#v, want %#v", node.Parameters, want)
	}
	found := false
	for _, issue := range exported.Lossy {
		if issue.Field == "options.archive" && issue.Severity == n8n.SeverityDropped && strings.Contains(issue.Reason, "Page Archive") {
			found = true
		}
	}
	if !found {
		t.Errorf("export issues = %+v, want the dropped option named", exported.Lossy)
	}
}

// A workflow shaped like the ones n8n's templates build around Notion: a
// schedule reads the open tasks of a database, an If picks the overdue ones,
// and each is updated and has a comment block appended. Every Notion node
// imports runnable, keeps its wiring, and asks for the notionApi credential.
func TestATemplateShapedNotionWorkflowImportsRunnable(t *testing.T) {
	t.Parallel()
	const source = `{
	  "name": "Chase overdue tasks",
	  "nodes": [
	    {"id":"1","name":"Every morning","type":"n8n-nodes-base.scheduleTrigger","typeVersion":1.2,"position":[0,0],
	     "parameters":{"rule":{"interval":[{"triggerAtHour":8}]}}},
	    {"id":"2","name":"Open tasks","type":"n8n-nodes-base.notion","typeVersion":2.2,"position":[220,0],
	     "parameters":{"resource":"databasePage","operation":"getAll","databaseId":` + notionDatabaseRL + `,"returnAll":true,
	       "filterType":"manual","matchType":"allFilters",
	       "filters":{"conditions":[{"key":"Done|checkbox","condition":"equals"},{"key":"Due|date","condition":"before","date":"={{ $today.toISO() }}"}]},
	       "options":{"sort":{"sortValue":[{"key":"Due|date","direction":"ascending"}]}}},
	     "credentials":{"notionApi":{"id":"9","name":"Notion account"}}},
	    {"id":"3","name":"Has owner","type":"n8n-nodes-base.if","typeVersion":2,"position":[440,0],
	     "parameters":{"conditions":{"options":{"caseSensitive":true,"leftValue":"","typeValidation":"strict"},
	       "conditions":[{"id":"c1","leftValue":"={{ $json.property_owner.length }}","rightValue":0,"operator":{"type":"number","operation":"gt"}}],"combinator":"and"},"options":{}}},
	    {"id":"4","name":"Flag overdue","type":"n8n-nodes-base.notion","typeVersion":2.2,"position":[660,-80],
	     "parameters":{"resource":"databasePage","operation":"update","pageId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"},
	       "propertiesUi":{"propertyValues":[{"key":"Stage|status","statusValue":"Overdue"},{"key":"Flagged on|date","date":"={{ $now.toISO() }}"}]},"options":{}},
	     "credentials":{"notionApi":{"id":"9","name":"Notion account"}}},
	    {"id":"5","name":"Leave a note","type":"n8n-nodes-base.notion","typeVersion":2.2,"position":[880,-80],
	     "parameters":{"resource":"block","blockId":{"__rl":true,"value":"={{ $json.url }}","mode":"url"},
	       "blockUi":{"blockValues":[{"type":"callout_free","textContent":"x"}]}},
	     "credentials":{"notionApi":{"id":"9","name":"Notion account"}}},
	    {"id":"6","name":"Read the page","type":"n8n-nodes-base.notion","typeVersion":2.1,"position":[660,80],
	     "parameters":{"resource":"block","operation":"getAll","blockId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"},"returnAll":true},
	     "credentials":{"notionApi":{"id":"9","name":"Notion account"}}}
	  ],
	  "connections": {
	    "Every morning": {"main": [[{"node":"Open tasks","type":"main","index":0}]]},
	    "Open tasks": {"main": [[{"node":"Has owner","type":"main","index":0}]]},
	    "Has owner": {"main": [[{"node":"Flag overdue","type":"main","index":0}],[{"node":"Read the page","type":"main","index":0}]]},
	    "Flag overdue": {"main": [[{"node":"Leave a note","type":"main","index":0}]]}
	  }
	}`
	result := importFixture(t, source)
	for _, name := range []string{"Open tasks", "Flag overdue", "Read the page"} {
		node := nodeByName(result.Document, name)
		if node.Type != nodes.NotionNodeType {
			t.Errorf("%s imported as %s: %+v", name, node.Type, blockingFor(result, name))
		}
		// The one thing left to do is n8n's credential, which belongs to
		// the instance it came from: the issue names the type to attach.
		for _, issue := range blockingFor(result, name) {
			if issue.Field != "credentials" || !strings.Contains(issue.Reason, "type notionApi") {
				t.Errorf("%s: blocking issue %+v", name, issue)
			}
		}
		if err := notionValidate(t, node); err != nil {
			t.Errorf("%s: the node refuses what was imported: %v", name, err)
		}
	}
	// A block type the node does not write is refused by name, and that node
	// alone.
	note := nodeByName(result.Document, "Leave a note")
	if blocking := blockingFor(result, "Leave a note"); note.Type != n8n.UnsupportedNodeType || len(blocking) == 0 ||
		!strings.Contains(blocking[0].Reason, "adds a callout_free block") {
		t.Errorf("Leave a note imported as %s with %+v, want the placeholder naming the block type", note.Type, blocking)
	}
	if got := nodeByName(result.Document, "Has owner").Type; got == n8n.UnsupportedNodeType {
		t.Errorf("the If between them did not import")
	}
	if edges := len(result.Document.Connections); edges != 5 {
		t.Errorf("connections = %d, want all five kept", edges)
	}
	filter := nodeByName(result.Document, "Open tasks").Parameters["filters"].(map[string]any)["conditions"].([]any)
	if len(filter) != 2 || !reflect.DeepEqual(filter[1].(map[string]any)["date"], outlookExpression("{{ $today.toISO() }}")) {
		t.Errorf("conditions = %#v, want both carried with the expression kept for the node to resolve", filter)
	}
}

// Simplify Output is on by default in n8n and off in the native node, so a
// node authored here lists its blocks as Notion answers them and the export
// says so; one that simplifies goes out at the n8n default. A node imported
// at version 2, which has no Simplify Output, is raised to 2.1 once it is set
// on, the first version that can hold it.
func TestNotionExportWritesSimplifyOutput(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		version  workflow.TypeVersion
		simplify any
		want     any
		at       float64
	}{
		{"authored here, off", workflow.V(1), nil, false, 2.2},
		{"authored here, on", workflow.V(1), true, nil, 2.2},
		{"imported at 2, off", workflow.V(2), nil, nil, 2},
		{"imported at 2, then set on", workflow.V(2), true, nil, 2.1},
		{"per item", workflow.V(1), "={{ $json.plain }}", "={{ $json.plain }}", 2.2},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			parameters := map[string]any{"resource": "block", "operation": "getAll", "blockId": "x"}
			if test.simplify != nil {
				parameters["simplifyOutput"] = test.simplify
			}
			exported, err := n8n.Export(workflow.Document{Name: "Blocks", Nodes: []workflow.Node{{
				ID: "n", Name: "Notion", Type: nodes.NotionNodeType, TypeVersion: test.version, Parameters: parameters,
			}}}, registry(t))
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			node := exported.Document.Nodes[0]
			if node.TypeVersion != test.at {
				t.Errorf("exported at %v, want %v", node.TypeVersion, test.at)
			}
			if got := node.Parameters["simplifyOutput"]; got != test.want {
				t.Errorf("simplifyOutput = %#v, want %#v", got, test.want)
			}
		})
	}

	// Another operation of the block resource never carries the setting.
	exported, err := n8n.Export(workflow.Document{Name: "Append", Nodes: []workflow.Node{{
		ID: "n", Name: "Notion", Type: nodes.NotionNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resource": "block", "operation": "append", "blockId": "x", "simplifyOutput": false},
	}}}, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	if _, present := exported.Document.Nodes[0].Parameters["simplifyOutput"]; present {
		t.Errorf("append exported with simplifyOutput: %v", exported.Document.Nodes[0].Parameters)
	}
}

// n8n simplifies a date to its start and end, and the expressions after the
// node read them there.
func TestNotionImportKeepsHowN8NGivesDates(t *testing.T) {
	t.Parallel()
	for parameters, want := range map[string]any{
		`{"resource":"databasePage","operation":"getAll","databaseId":` + notionDatabaseRL + `}`:                "detailed",
		`{"resource":"databasePage","operation":"getAll","simple":false,"databaseId":` + notionDatabaseRL + `}`: nil,
		`{"resource":"database","operation":"get","databaseId":` + notionDatabaseRL + `}`:                       nil,
	} {
		result := importFixture(t, `{"name":"N","nodes":[{"id":"a","name":"Notion","type":"`+notionN8NType+`","typeVersion":2.2,"position":[0,0],"parameters":`+parameters+`}],"connections":{}}`)
		if got := nodeByName(result.Document, "Notion").Parameters["propertyValues"]; got != want {
			t.Errorf("%s imports with property values %v, want %v", parameters, got, want)
		}
	}
}

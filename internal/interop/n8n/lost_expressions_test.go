package n8n_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// importOne imports one n8n node and returns it with the issues about it.
func importOne(t *testing.T, nodeType string, version float64, parameters string) (workflow.Node, n8n.ImportResult) {
	t.Helper()
	result := importFixture(t, legacyNodeFixture(nodeType, version, parameters))
	own := result
	own.Unsupported = nil
	for _, issue := range result.Unsupported {
		// The fixture wires the node after a trigger, which a sub-node is not.
		if issue.NodeName == "Legacy" && issue.Field != "topology" && issue.Field != "connections" && issue.Field != "credentials" && issue.Field != "webhookId" {
			own.Unsupported = append(own.Unsupported, issue)
		}
	}
	return nodeByName(result.Document, "Legacy"), own
}

// A parameter this server's node evaluates arrives as an expression, wherever
// n8n keeps it, and leaves nothing to report.
func TestAnExpressionArrivesWhereTheNodeEvaluatesIt(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
		want       map[string]any
	}{
		"respond status": {"n8n-nodes-base.respondToWebhook", 1.1, `{"respondWith":"text","responseBody":"x","options":{"responseCode":"={{ $json.code }}","responseKey":"={{ $json.key }}"}}`,
			map[string]any{"responseCode": expressionMarker("{{ $json.code }}"), "responseKey": expressionMarker("{{ $json.key }}")}},
		"date amount": {"n8n-nodes-base.dateTime", 2, `{"operation":"addToDate","magnitude":"={{ $json.at }}","duration":"={{ $json.n }}","timeUnit":"={{ $json.unit }}","outputFieldName":"={{ $json.out }}","options":{"timezone":"={{ $json.zone }}"}}`,
			map[string]any{"duration": expressionMarker("{{ $json.n }}"), "unit": expressionMarker("{{ $json.unit }}"), "outputField": expressionMarker("{{ $json.out }}"), "timezone": expressionMarker("{{ $json.zone }}")}},
		"date amount as text":   {"n8n-nodes-base.dateTime", 2, `{"operation":"subtractFromDate","magnitude":"2026-01-01","duration":"={{ 5 }}"}`, map[string]any{"duration": 5.0}},
		"date version 1 amount": {"n8n-nodes-base.dateTime", 1, `{"action":"calculate","value":"={{ $json.at }}","duration":"={{ $json.n }}"}`, map[string]any{"duration": expressionMarker("{{ $json.n }}")}},
		"date format":           {"n8n-nodes-base.dateTime", 2, `{"operation":"formatDate","date":"={{ $now }}","format":"custom","customFormat":"={{ $json.f }}"}`, map[string]any{"format": expressionMarker("{{ $json.f }}")}},
		"wait limit": {"n8n-nodes-base.wait", 1.1, `{"resume":"webhook","httpMethod":"POST","limitWaitTime":true,"resumeAmount":"={{ $json.n }}","resumeUnit":"days"}`,
			map[string]any{"limitWaitTime": true, "limitType": "afterTimeInterval", "limitAmount": expressionMarker("{{ $json.n }}"), "limitUnit": "days"}},
		"wait limit at n8n's defaults": {"n8n-nodes-base.wait", 1.1, `{"resume":"webhook","httpMethod":"POST","limitWaitTime":true}`,
			map[string]any{"limitWaitTime": true, "limitType": "afterTimeInterval", "limitAmount": 1.0, "limitUnit": "hours"}},
		"wait limit at a time": {"n8n-nodes-base.wait", 1.1, `{"resume":"webhook","httpMethod":"POST","limitWaitTime":true,"limitType":"atSpecifiedTime","maxDateAndTime":"={{ $json.until }}"}`,
			map[string]any{"limitType": "atSpecifiedTime", "limitAt": expressionMarker("{{ $json.until }}")}},
		"model locator": {"@n8n/n8n-nodes-langchain.lmChatOpenAi", 1.2, `{"model":{"__rl":true,"mode":"id","value":"={{ $json.model }}"},"options":{"temperature":"={{ $json.t }}"}}`,
			map[string]any{"model": map[string]any{"__rl": true, "mode": "id", "value": expressionMarker("{{ $json.model }}")}, "options": map[string]any{"temperature": expressionMarker("{{ $json.t }}")}}},
		"provider model": {"@n8n/n8n-nodes-langchain.lmChatGroq", 1, `{"model":"={{ $json.model }}","options":{}}`, map[string]any{"model": expressionMarker("{{ $json.model }}")}},
		// What is connected to an agent or a chain is read for each of its items.
		"tool description": {"@n8n/n8n-nodes-langchain.toolCode", 1.1, `{"name":"t","description":"={{ $json.d }}","jsCode":"return 'x'"}`, map[string]any{"toolDescription": expressionMarker("{{ $json.d }}")}},
		"always the same":  {"n8n-nodes-base.httpRequestTool", 4.2, `{"toolDescription":"=Looks up an order","url":"https://x.test"}`, map[string]any{"toolDescription": "Looks up an order"}},
		"code tool's example": {"@n8n/n8n-nodes-langchain.toolCode", 1.3, `{"description":"d","jsCode":"return 'x'","specifyInputSchema":true,"jsonSchemaExample":"={{ $json.e }}"}`,
			map[string]any{"jsonSchemaExample": expressionMarker("{{ $json.e }}")}},
		"code tool's schema": {"@n8n/n8n-nodes-langchain.toolCode", 1.3, `{"description":"d","jsCode":"return 'x'","specifyInputSchema":true,"schemaType":"manual","inputSchema":"={{ $json.e }}"}`,
			map[string]any{"inputSchema": expressionMarker("{{ $json.e }}")}},
		"code tool's fixed example": {"@n8n/n8n-nodes-langchain.toolCode", 1.3, `{"description":"d","jsCode":"return 'x'","specifyInputSchema":true,"jsonSchemaExample":"={\"a\":1}"}`,
			map[string]any{"jsonSchemaExample": `{"a":1}`}},
		"vector store tool": {"@n8n/n8n-nodes-langchain.toolVectorStore", 1.1, `{"description":"d","topK":"={{ $json.k }}"}`, map[string]any{"topK": expressionMarker("{{ $json.k }}")}},
		"retriever":         {"@n8n/n8n-nodes-langchain.retrieverVectorStore", 1, `{"topK":"={{ $json.k }}"}`, map[string]any{"topK": expressionMarker("{{ $json.k }}")}},
		// A step of the whole batch works these out on its first item.
		"limit":         {"n8n-nodes-base.limit", 1, `{"maxItems":"={{ $json.n }}"}`, map[string]any{"maxItems": expressionMarker("{{ $json.n }}")}},
		"loop":          {"n8n-nodes-base.splitInBatches", 3, `{"batchSize":"={{ $json.n }}","options":{}}`, map[string]any{"batchSize": expressionMarker("{{ $json.n }}")}},
		"aggregate all": {"n8n-nodes-base.aggregate", 1, `{"aggregate":"aggregateAllItemData","destinationFieldName":"={{ $json.f }}"}`, map[string]any{"destinationFieldName": expressionMarker("{{ $json.f }}")}},
		"item lists":    {"n8n-nodes-base.itemLists", 3, `{"operation":"limit","maxItems":"={{ $json.n }}"}`, map[string]any{"maxItems": expressionMarker("{{ $json.n }}")}},
		// Nested in a node pack's collection, where it used to stay text.
		"nested in a pack": {"n8n-nodes-base.redis", 1, `{"operation":"set","key":"k","value":"={{ $json.v }}","options":{"deep":[{"at":"={{ $json.d }}"}]}}`,
			map[string]any{"options": map[string]any{"deep": []any{map[string]any{"at": expressionMarker("{{ $json.d }}")}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, test.nodeType, test.version, test.parameters)
			for key, want := range test.want {
				if !reflect.DeepEqual(imported.Parameters[key], want) {
					t.Errorf("%s = %#v, want %#v", key, imported.Parameters[key], want)
				}
			}
			if len(own.Unsupported) > 0 {
				t.Errorf("issues = %+v, want none", own.Unsupported)
			}
		})
	}
}

// A parameter this server's node reads as it is written says so when n8n held
// an expression there, on the parameter the author knows, with the expression.
func TestAnExpressionNobodyWouldEvaluateIsReported(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
		field      string
		severity   n8n.IssueSeverity
	}{
		"aggregate":         {"n8n-nodes-base.aggregate", 1, `{"fieldsToAggregate":{"fieldToAggregate":[{"fieldToAggregate":"id"},{"fieldToAggregate":"={{ $json.f }}"}]}}`, "fieldsToAggregate.fieldToAggregate[1].fieldToAggregate", n8n.SeverityBlocking},
		"sort":              {"n8n-nodes-base.sort", 1, `{"sortFieldsUi":{"sortField":[{"fieldName":"={{ $json.f }}","order":"descending"},{"fieldName":"id"}]}}`, "sortFieldsUi.sortField[0].fieldName", n8n.SeverityBlocking},
		"split out":         {"n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"={{ $json.f }}"}`, "fieldToSplitOut", n8n.SeverityBlocking},
		"summarize":         {"n8n-nodes-base.summarize", 1, `{"fieldsToSummarize":{"values":[{"aggregation":"sum","field":"={{ $json.f }}"}]}}`, "fieldsToSummarize.values[0].field", n8n.SeverityBlocking},
		"summarize split":   {"n8n-nodes-base.summarize", 1, `{"fieldsToSummarize":{"values":[{"field":"id"}]},"fieldsToSplitBy":"a,={{ $json.f }}"}`, "", ""},
		"summarize split 2": {"n8n-nodes-base.summarize", 1, `{"fieldsToSummarize":{"values":[{"field":"id"}]},"fieldsToSplitBy":"={{ $json.f }}"}`, "fieldsToSplitBy", n8n.SeverityBlocking},
		"remove duplicates": {"n8n-nodes-base.removeDuplicates", 2, `{"compare":"selectedFields","fieldsToCompare":"={{ $json.f }}"}`, "fieldsToCompare", n8n.SeverityBlocking},
		"webhook body":      {"n8n-nodes-base.webhook", 1, `{"path":"p","options":{"responseData":"={{ $json.b }}"}}`, "options.responseData", n8n.SeverityLossy},
		"loader option":     {"@n8n/n8n-nodes-langchain.documentDefaultDataLoader", 1, `{"jsonMode":"expressionData","jsonData":"={{ $json.text }}","options":{"pointers":"={{ $json.at }}"}}`, "options.pointers", n8n.SeverityLossy},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, test.nodeType, test.version, test.parameters)
			if test.field == "" {
				// Not under n8n's `=`, so n8n reads it as text as well.
				if len(own.Unsupported) > 0 {
					t.Errorf("issues = %+v, want none", own.Unsupported)
				}
				return
			}
			issue, found := issueOn(own, test.field)
			if !found || issue.Severity != test.severity || !strings.Contains(issue.Reason, "={{ $json.") {
				t.Fatalf("issues = %+v, want a %s one on %s that shows the expression", own.Unsupported, test.severity, test.field)
			}
			for _, other := range own.Unsupported {
				if other.Field != test.field && strings.Contains(other.Reason, "={{") {
					t.Errorf("said twice: %+v", other)
				}
			}
			for key, value := range imported.Parameters {
				if text, isText := value.(string); isText && strings.Contains(text, "={{") {
					t.Errorf("%s arrived as the text %q", key, text)
				}
			}
		})
	}
}

// n8n's editor leaves its `=` on plain text and on a lone literal. Neither
// changes from item to item, so a node that evaluates nothing can have it.
func TestAConstantUnderAnExpressionMarkIsCarried(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType   string
		parameters string
		key        string
		want       any
	}{
		"limit":       {"n8n-nodes-base.limit", `{"maxItems":"={{ 10 }}"}`, "maxItems", 10.0},
		"loop":        {"n8n-nodes-base.splitInBatches", `{"batchSize":"=25","options":{}}`, "batchSize", 25.0},
		"split out":   {"n8n-nodes-base.splitOut", `{"fieldToSplitOut":"=results"}`, "fieldToSplitOut", "results"},
		"sort":        {"n8n-nodes-base.sort", `{"sortFieldsUi":{"sortField":[{"fieldName":"=age","order":"descending"},{"fieldName":"={{ 'id' }}"}]}}`, "sortFieldsUI", "age:desc,id"},
		"model":       {"@n8n/n8n-nodes-langchain.lmChatOpenAi", `{"model":{"__rl":true,"mode":"id","value":"=gpt-5-mini"},"options":{"temperature":"={{ 0.2 }}"}}`, "options", map[string]any{"temperature": 0.2}},
		"model value": {"@n8n/n8n-nodes-langchain.lmChatOpenAi", `{"model":{"__rl":true,"mode":"id","value":"=gpt-5-mini"},"options":{}}`, "model", map[string]any{"__rl": true, "mode": "id", "value": "gpt-5-mini"}},
		// The model used to be shown the marker's JSON as the description.
		"description": {"@n8n/n8n-nodes-langchain.toolCode", `{"name":"t","description":"=Adds two numbers","jsCode":"return 'x'"}`, "toolDescription", "Adds two numbers"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, test.nodeType, 1.2, test.parameters)
			if !reflect.DeepEqual(imported.Parameters[test.key], test.want) {
				t.Errorf("%s = %#v, want %#v", test.key, imported.Parameters[test.key], test.want)
			}
			// A Sort by fields says how it orders texts, whatever its fields hold.
			if name == "sort" && len(own.Unsupported) == 1 && strings.Contains(own.Unsupported[0].Reason, "n8n ignores case") {
				return
			}
			if len(own.Unsupported) > 0 {
				t.Errorf("issues = %+v, want none", own.Unsupported)
			}
		})
	}
}

// A field name built by an expression is kept in the list it belongs to, and
// goes back to n8n as the row it was.
func TestComputedFieldNamesReturnToN8NAsTheyWere(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ nodeType, parameters, key string }{
		"sort":        {"n8n-nodes-base.sort", `{"sortFieldsUi":{"sortField":[{"fieldName":"={{ $json.a ? 'x' : 'y,z' }}","order":"descending"},{"fieldName":"id","order":"ascending"}]}}`, "sortFieldsUi"},
		"aggregate":   {"n8n-nodes-base.aggregate", `{"fieldsToAggregate":{"fieldToAggregate":[{"fieldToAggregate":"id"},{"fieldToAggregate":"={{ $json.f }}"}]}}`, "fieldsToAggregate"},
		"split out":   {"n8n-nodes-base.splitOut", `{"fieldToSplitOut":"={{ $json.f }}"}`, "fieldToSplitOut"},
		"split by":    {"n8n-nodes-base.summarize", `{"fieldsToSummarize":{"values":[{"aggregation":"sum","field":"={{ $json.f }}"}]},"fieldsToSplitBy":"={{ $json.g }}"}`, "fieldsToSplitBy"},
		"limit":       {"n8n-nodes-base.limit", `{"maxItems":"={{ $json.n }}"}`, "maxItems"},
		"batch size":  {"n8n-nodes-base.splitInBatches", `{"batchSize":"={{ $json.n }}"}`, "batchSize"},
		"wait limit":  {"n8n-nodes-base.wait", `{"resume":"webhook","limitWaitTime":true,"resumeAmount":"={{ $json.n }}"}`, "resumeAmount"},
		"model":       {"@n8n/n8n-nodes-langchain.lmChatOpenAi", `{"model":{"__rl":true,"mode":"id","value":"={{ $json.m }}"}}`, "model"},
		"pack nested": {"n8n-nodes-base.redis", `{"operation":"set","key":"k","value":"v","options":{"deep":[{"at":"={{ $json.d }}"}]}}`, "options"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := legacyNodeFixture(test.nodeType, 1.2, test.parameters)
			source := decodedNode(t, fixture, "Legacy")
			result := importFixture(t, fixture)
			exported, err := n8n.Export(result.Document, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := exportedNode(t, exported.Document, "Legacy").Parameters[test.key], source[test.key]; !reflect.DeepEqual(got, want) {
				t.Errorf("%s = %#v, want %#v", test.key, got, want)
			}
		})
	}
}

// What a Webhook and a form answered with is carried, or said.
func TestATriggersAnswerIsCarriedOrNamed(t *testing.T) {
	t.Parallel()

	file, own := importOne(t, "n8n-nodes-base.webhook", 2, `{"path":"p","responseMode":"lastNode","responseData":"firstEntryBinary","responseBinaryPropertyName":"pdf"}`)
	if issue, found := issueOn(own, "responseData"); !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, `"pdf"`) {
		t.Errorf("issues = %+v for %#v, want the file answer blocked by name", own.Unsupported, file.Parameters)
	}
	if _, own = importOne(t, "n8n-nodes-base.webhook", 2, `{"path":"p","responseMode":"streaming"}`); len(own.Unsupported) != 1 || own.Unsupported[0].Field != "responseMode" {
		t.Errorf("issues = %+v, want the streaming answer named", own.Unsupported)
	}
	coded, own := importOne(t, "n8n-nodes-base.webhook", 2, `{"path":"p","options":{"responseCode":{"values":{"responseCode":"customCode","customCode":202}},"responsePropertyName":"out"}}`)
	if options, _ := coded.Parameters["options"].(map[string]any); options["responseCode"] != 202.0 {
		t.Errorf("options = %#v, want the status the webhook reads", options)
	}
	if _, found := issueOn(own, "options.responsePropertyName"); !found {
		t.Errorf("issues = %+v, want the option nothing reads named", own.Unsupported)
	}

	form, own := importOne(t, "n8n-nodes-base.formTrigger", 2.2, `{"formTitle":"Order","formFields":{"values":[{"fieldLabel":"Name"}]},
	  "options":{"appendAttribution":false,"buttonLabel":"Send","ipWhitelist":"10.0.0.0/8","path":"orders","customCss":"a{}",
	  "respondWithOptions":{"values":{"respondWith":"text","formSubmittedText":"Thanks!"}}}}`)
	want := map[string]any{"responseData": "Thanks!", "ipWhitelist": "10.0.0.0/8"}
	if form.Parameters["appendAttribution"] != false || form.Parameters["buttonLabel"] != "Send" || form.Parameters["path"] != "orders" || !reflect.DeepEqual(form.Parameters["options"], want) {
		t.Errorf("parameters = %#v, want the form's options carried", form.Parameters)
	}
	if len(own.Unsupported) != 1 || own.Unsupported[0].Field != "options.customCss" {
		t.Errorf("issues = %+v, want the CSS alone", own.Unsupported)
	}
	_, own = importOne(t, "n8n-nodes-base.formTrigger", 2.2, `{"formTitle":"Order","formFields":{"values":[{"fieldLabel":"Name"}]},
	  "options":{"respondWithOptions":{"values":{"respondWith":"redirect","redirectUrl":"https://x.example/done"}}}}`)
	if issue, found := issueOn(own, "options.respondWithOptions"); !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "x.example/done") {
		t.Errorf("issues = %+v, want the redirect blocked", own.Unsupported)
	}
}

// What Aggregate and Summarize do differently from n8n's is said.
func TestAShapeTheDataNodesDoNotMakeIsNamed(t *testing.T) {
	t.Parallel()
	_, own := importOne(t, "n8n-nodes-base.aggregate", 1, `{"fieldsToAggregate":{"fieldToAggregate":[{"fieldToAggregate":"id","renameField":true,"outputFieldName":"a,b"}]}}`)
	if issue, found := issueOn(own, "fieldsToAggregate"); !found || !strings.Contains(issue.Reason, `"a,b"`) {
		t.Errorf("issues = %+v, want the name with a comma named", own.Unsupported)
	}
	joined, own := importOne(t, "n8n-nodes-base.summarize", 1, `{"fieldsToSummarize":{"values":[{"aggregation":"concatenate","field":"a","separateBy":"\n"}]}}`)
	if joined.Parameters["separator"] != "\n" || len(own.Unsupported) > 0 {
		t.Errorf("separator = %#v with %+v, want the row's own", joined.Parameters["separator"], own.Unsupported)
	}
}

// The net stays quiet where nothing is lost: on the settings n8n hides and on
// the workflows this package keeps, every one of which was read by hand.
func TestTheNetRaisesNoFalseAlarm(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
	}{
		"http body left from JSON":   {"n8n-nodes-base.httpRequest", 4.2, `{"url":"https://x.example","jsonBody":"={{ $json.old }}","queryParameters":{"parameters":[{"name":"a","value":"={{ $json.old }}"}]}}`},
		"http rows left from fields": {"n8n-nodes-base.httpRequest", 4.2, `{"url":"https://x.example","sendQuery":true,"specifyQuery":"json","jsonQuery":"={{ $json.q }}","queryParameters":{"parameters":[{"name":"a","value":"={{ $json.old }}"}]}}`},
		"another sql operation":      {"n8n-nodes-base.postgres", 2.5, `{"operation":"select","table":"t","returnAll":true,"query":"=SELECT {{ $json.old }}","limit":"={{ $json.n }}","columns":{"mappingMode":"defineBelow","value":{"id":"={{ $json.old }}"},"schema":[]}}`},
		"another wait":               {"n8n-nodes-base.wait", 1.1, `{"resume":"timeInterval","amount":3,"dateTime":"={{ $json.old }}","limitWaitTime":true,"resumeAmount":"={{ $json.old }}"}`},
		"n8n's own bookkeeping":      {"n8n-nodes-base.limit", 1, `{"maxItems":3,"kept":"={{$parameter[\"&key\"].split(\"|\")[1]}}"}`},
		"the same in two fields":     {"n8n-nodes-base.httpRequest", 4.2, `{"method":"POST","url":"={{ $json.u }}","sendBody":true,"bodyParameters":{"parameters":[{"name":"u","value":"={{ $json.u }}"}]}}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, own := importOne(t, test.nodeType, test.version, test.parameters); len(own.Unsupported) > 0 {
				t.Errorf("issues = %+v, want none", own.Unsupported)
			}
		})
	}

	files, err := filepath.Glob("testdata/n8n_*.json")
	if err != nil {
		t.Fatal(err)
	}
	controls, err := filepath.Glob("corpus/fixtures/*.json")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, controls...)
	if len(files) < 12 {
		t.Fatalf("found %d fixtures, want the package's own", len(files))
	}
	for _, file := range files {
		payload, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, issue := range importFixture(t, string(payload)).Unsupported {
			if strings.Contains(issue.Reason, "the expression \"=") {
				t.Errorf("%s: %s %s: %s", filepath.Base(file), issue.NodeName, issue.Field, issue.Reason)
			}
		}
	}
}

// One of two fields that hold the same expression can be the one that was
// lost, and the other must not vouch for it.
func TestALostExpressionIsMissedBesideItsTwin(t *testing.T) {
	t.Parallel()
	_, own := importOne(t, "n8n-nodes-base.httpRequest", 4.2, `{"url":"={{ $json.u }}","somethingNew":"={{ $json.u }}"}`)
	if len(own.Unsupported) != 1 || own.Unsupported[0].Field != "somethingNew" {
		t.Errorf("issues = %+v, want the field nothing reads", own.Unsupported)
	}
}

// The net is right about the nodes that learnt to evaluate: a Limit does, and a
// text splitter and an embeddings node hand the expression on to the node that
// uses them, which does. A Split Out still reads the field's name as written.
func TestTheNetKnowsWhichNodesEvaluate(t *testing.T) {
	t.Parallel()
	marker := expressionMarker("{{ $json.n }}")
	items := workflow.NodeInput{"main": {{JSON: map[string]any{"n": 2.0}}, {JSON: map[string]any{"n": 2.0}}}}

	limited := executeImported(t, workflow.Node{ID: "l", Name: "L", Type: nodes.LimitNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"maxItems": marker}}, nodes.LimitExecutorID, items)
	if len(limited[0]) != 2 {
		t.Errorf("Limit kept %d items, so it does not evaluate its maximum any more", len(limited[0]))
	}
	if _, own := importOne(t, "n8n-nodes-base.limit", 1, `{"maxItems":"={{ $json.n }}"}`); len(own.Unsupported) > 0 {
		t.Errorf("issues = %+v, want none about an expression that works", own.Unsupported)
	}
	if _, own := importOne(t, "n8n-nodes-base.splitOut", 1, `{"fieldToSplitOut":"={{ $json.n }}"}`); len(own.Unsupported) == 0 {
		t.Error("no issue about an expression in place of a field's name")
	}
	for nodeType, parameters := range map[string]string{
		"@n8n/n8n-nodes-langchain.textSplitterCharacterTextSplitter": `{"chunkSize":"={{ $json.n }}"}`,
		"@n8n/n8n-nodes-langchain.embeddingsOpenAi":                  `{"model":"={{ $json.n }}","options":{}}`,
	} {
		if _, own := importOne(t, nodeType, 1, parameters); len(own.Unsupported) > 0 {
			t.Errorf("%s: issues = %+v, want none", nodeType, own.Unsupported)
		}
	}
	split := executeImported(t, workflow.Node{ID: "s", Name: "S", Type: nodes.TextSplitterNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"chunkSize": marker}}, nodes.TextSplitterExecutorID, items)
	for _, descriptor := range split[0][0].JSON {
		if written := descriptor.(map[string]any)["written"]; !reflect.DeepEqual(written, map[string]any{"chunkSize": marker}) {
			t.Errorf("the splitter handed on %v", descriptor)
		}
	}
	model := executeImported(t, workflow.Node{ID: "m", Name: "M", Type: nodes.EmbeddingsNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"model": marker, "mode": nodes.EmbeddingsModeCluster}}, nodes.EmbeddingsExecutorID, items)
	for _, descriptor := range model[0][0].JSON {
		written, _ := descriptor.(map[string]any)["written"].(map[string]any)
		if !reflect.DeepEqual(written["model"], marker) {
			t.Errorf("the embeddings handed on %v", descriptor)
		}
	}
}

// decodedNode is the parameters of one node of an n8n fixture, as written.
func decodedNode(t *testing.T, fixture, name string) map[string]any {
	t.Helper()
	var document n8n.Document
	if err := json.Unmarshal([]byte(fixture), &document); err != nil {
		t.Fatal(err)
	}
	return exportedNode(t, document, name).Parameters
}

// A tool that calls the workflow it is in kept its target and lost the inputs
// it calls it with.
func TestAToolCallingItsOwnWorkflowKeepsItsInputs(t *testing.T) {
	t.Parallel()
	tool, own := importOne(t, "@n8n/n8n-nodes-langchain.toolWorkflow", 2.1, `{"name":"again","description":"Runs it again","workflowId":{"__rl":true,"mode":"id","value":"={{ $workflow.id }}"},
	  "workflowInputs":{"mappingMode":"defineBelow","value":{"q":"={{ $fromAI('q', '', 'string') }}"},"schema":[{"id":"q","displayName":"q","type":"string"}]}}`)
	inputs, _ := tool.Parameters["workflowInputs"].(map[string]any)
	values, _ := inputs["value"].(map[string]any)
	if !reflect.DeepEqual(values["q"], expressionMarker("{{ $fromAI('q', '', 'string') }}")) || len(own.Unsupported) > 0 {
		t.Errorf("inputs = %#v with %+v, want the tool's own", inputs, own.Unsupported)
	}
}

// Counts an expression decides cross to the nodes that evaluate them, in the
// unit this server counts in.
func TestAnAgentsComputedCountsCross(t *testing.T) {
	t.Parallel()
	agent, own := importOne(t, "@n8n/n8n-nodes-langchain.agent", 1.7, `{"promptType":"define","text":"x","options":{"maxIterations":"={{ $json.n }}"}}`)
	if !reflect.DeepEqual(agent.Parameters["maxIterations"], expressionMarker("{{ $json.n }}")) || len(own.Unsupported) > 0 {
		t.Errorf("maxIterations = %#v with %+v", agent.Parameters["maxIterations"], own.Unsupported)
	}
	// n8n's window counts exchanges, this server's messages.
	memory, own := importOne(t, "@n8n/n8n-nodes-langchain.memoryBufferWindow", 1.3, `{"sessionIdType":"customKey","sessionKey":"k","contextWindowLength":"={{ $json.n }}"}`)
	if !reflect.DeepEqual(memory.Parameters["maxMessages"], expressionMarker("{{ ($json.n) * 2 }}")) || len(own.Unsupported) > 0 {
		t.Errorf("maxMessages = %#v with %+v", memory.Parameters["maxMessages"], own.Unsupported)
	}
}

// They go back to n8n as they came.
func TestAConnectedNodesExpressionsAreExported(t *testing.T) {
	t.Parallel()
	for nodeType, parameters := range map[string]string{
		"@n8n/n8n-nodes-langchain.toolCode":             `{"name":"t","description":"={{ $json.d }}","jsCode":"return 'x'","specifyInputSchema":true,"jsonSchemaExample":"={{ $json.e }}"}`,
		"@n8n/n8n-nodes-langchain.toolVectorStore":      `{"description":"={{ $json.d }}","topK":"={{ $json.k }}"}`,
		"@n8n/n8n-nodes-langchain.retrieverVectorStore": `{"topK":"={{ $json.k }}"}`,
	} {
		imported, _ := importOne(t, nodeType, 1, parameters)
		exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		back := exportedNode(t, exported.Document, "Legacy")
		var want map[string]any
		_ = json.Unmarshal([]byte(parameters), &want)
		for key, value := range want {
			if back.Parameters[key] != value {
				t.Errorf("%s: %s = %v, want %v", nodeType, key, back.Parameters[key], value)
			}
		}
	}
}

// n8n puts no limit on a node's id, and PostgreSQL cannot store the runs of a
// node whose id is long.
func TestANodeIDThatCannotBeStoredIsReplaced(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 65)
	result := importFixture(t, strings.NewReplacer(`%ONE%`, long, `%TWO%`, `a\u0000b`).Replace(`{"name":"Ids","nodes":[
		{"id":"%ONE%","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
		{"id":"%TWO%","name":"Then","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[200,0],"parameters":{}}],
		"connections":{"Start":{"main":[[{"node":"Then","type":"main","index":0}]]}},"settings":{}}`))
	start, then := nodeByName(result.Document, "Start"), nodeByName(result.Document, "Then")
	if start.ID != "n8n-1" || then.ID != "n8n-2" {
		t.Errorf("ids = %q and %q", start.ID, then.ID)
	}
	if len(result.Document.Connections) != 1 || result.Document.Connections[0].Target.NodeID != then.ID {
		t.Errorf("connections = %#v", result.Document.Connections)
	}
}

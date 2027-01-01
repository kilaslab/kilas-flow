package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	extractorType  = "@n8n/n8n-nodes-langchain.informationExtractor"
	classifierType = "@n8n/n8n-nodes-langchain.textClassifier"
	parserType     = "@n8n/n8n-nodes-langchain.outputParserStructured"
)

// extractorParameters is an extractor that names its attributes in another way
// than the list, with a list left over from before, which n8n does not read.
func extractorParameters(t *testing.T, mode, field, document string) string {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{
		"text": "x", "schemaType": mode, field: document,
		"attributes": map[string]any{"attributes": []any{map[string]any{"name": "left over", "description": "={{ $json.old }}"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// An example or a schema that says the same as a list of attributes becomes
// that list, in the order its author wrote.
func TestAnExtractorsFlatExampleOrSchemaBecomesItsAttributes(t *testing.T) {
	t.Parallel()
	row := func(name, kind string) map[string]any { return map[string]any{"name": name, "type": kind} }
	// An attribute is optional unless it says required, in n8n and here: a
	// schema's required list, and every field of an example from 1.2 on.
	must := func(name, kind string) map[string]any {
		required := row(name, kind)
		required["required"] = true
		return required
	}
	described := must("total", "number")
	described["description"] = "with tax"
	for name, test := range map[string]struct {
		version               float64
		mode, field, document string
		want                  []any
		lossy                 string
	}{
		"example":                    {1.2, "fromJson", "jsonSchemaExample", `{"name":"Ada","age":36,"active":true}`, []any{must("name", "string"), must("age", "number"), must("active", "boolean")}, ""},
		"example, all were optional": {1.1, "fromJson", "jsonSchemaExample", `{"name":"Ada"}`, []any{row("name", "string")}, ""},
		"example under the mark":     {1.2, "fromJson", "jsonSchemaExample", `={"name":"Ada"}`, []any{must("name", "string")}, ""},
		"schema": {1.2, "manual", "inputSchema", `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"total":{"type":"number","description":"with tax"},"id":{"type":"string"}},"required":["id","total"],"additionalProperties":false}`,
			[]any{described, must("id", "string")}, ""},
		"schema with an optional property": {1.2, "manual", "inputSchema", `{"type":"object","properties":{"id":{"type":"string"},"paid":{"type":"boolean"}},"required":["id"]}`,
			[]any{must("id", "string"), row("paid", "boolean")}, ""},
		"schema that describes the answer": {1.2, "manual", "inputSchema", `{"type":"object","description":"One invoice","properties":{"id":{"type":"string"}},"required":["id"]}`,
			[]any{must("id", "string")}, "system prompt"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, extractorType, test.version, extractorParameters(t, test.mode, test.field, test.document))
			attributes, _ := imported.Parameters["attributes"].(map[string]any)
			if !reflect.DeepEqual(attributes["values"], test.want) {
				t.Errorf("attributes = %#v, want %#v", attributes["values"], test.want)
			}
			if test.lossy == "" {
				if len(own.Unsupported) > 0 {
					t.Errorf("issues = %+v, want none", own.Unsupported)
				}
				return
			}
			if len(own.Unsupported) != 1 || own.Unsupported[0].Severity != n8n.SeverityLossy || own.Unsupported[0].Field != test.field ||
				!strings.Contains(own.Unsupported[0].Reason, test.lossy) {
				t.Errorf("issues = %+v, want one lossy one on %s about %q", own.Unsupported, test.field, test.lossy)
			}
		})
	}
}

// n8n leaves an attribute's Required out of the file while it is off, so a row
// that says nothing about it is an optional one, as it is here: the flag
// carries both ways, and nothing is reported.
func TestAnExtractorsOptionalAttributesAreCarried(t *testing.T) {
	t.Parallel()
	imported, own := importOne(t, extractorType, 1.2, `{"text":"x","attributes":{"attributes":[
	  {"name":"id","required":true},{"name":"paid","type":"boolean"},{"name":"note","required":false}]}}`)
	if len(own.Unsupported) != 0 {
		t.Errorf("issues = %+v, want none", own.Unsupported)
	}
	carried, _ := imported.Parameters["attributes"].(map[string]any)
	want := []any{map[string]any{"name": "id", "required": true}, map[string]any{"name": "paid", "type": "boolean"}, map[string]any{"name": "note"}}
	if !reflect.DeepEqual(carried["values"], want) {
		t.Errorf("attributes = %#v, want %#v", carried["values"], want)
	}
	exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	held, _ := exportedNode(t, exported.Document, imported.Name).Parameters["attributes"].(map[string]any)
	rows, _ := held["attributes"].([]any)
	if len(rows) != 3 {
		t.Fatalf("attributes = %#v, want three rows", held)
	}
	// The note is about that setting alone: an expression lost beside it, or a
	// date, still has a line of its own.
	_, own = importOne(t, extractorType, 1.2, `{"text":"x","attributes":{"attributes":[{"name":"day","type":"date"},{"name":"={{ $json.n }}"}]}}`)
	fields := map[string]n8n.IssueSeverity{}
	for _, issue := range own.Unsupported {
		fields[issue.Field] = issue.Severity
	}
	wantIssues := map[string]n8n.IssueSeverity{"attributes.attributes[0].type": n8n.SeverityLossy, "attributes.attributes[1].name": n8n.SeverityBlocking}
	if !reflect.DeepEqual(fields, wantIssues) {
		t.Errorf("issues = %+v, want one on each of %v", own.Unsupported, wantIssues)
	}
	for index, row := range rows {
		if required := row.(map[string]any)["required"]; (index == 0) != (required == true) {
			t.Errorf("row = %#v, want only id exported as required", row)
		}
	}
}

// Any other shape is refused by name, and the list left over from another
// setting does not stand in for it.
func TestAnExtractorsOtherShapesAreRefused(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ mode, field, document, shown string }{
		"example with a list":      {"fromJson", "jsonSchemaExample", `{"name":"Ada","tags":["a"]}`, `"tags"`},
		"example with an object":   {"fromJson", "jsonSchemaExample", `{"address":{"city":"x"}}`, `"address"`},
		"example with a null":      {"fromJson", "jsonSchemaExample", `{"name":null}`, `"name"`},
		"example that is a list":   {"fromJson", "jsonSchemaExample", `[1]`, "not a JSON object"},
		"example that is empty":    {"fromJson", "jsonSchemaExample", `{}`, "names none"},
		"example left out":         {"fromJson", "jsonSchemaExample", ``, "built-in"},
		"example by an expression": {"fromJson", "jsonSchemaExample", `={{ $json.example }}`, "$json.example"},
		"schema by an expression":  {"manual", "inputSchema", `={{ $json.schema }}`, "$json.schema"},
		"schema with a list":       {"manual", "inputSchema", `{"type":"object","properties":{"tags":{"type":"array"}}}`, `"array"`},
		"schema with an integer":   {"manual", "inputSchema", `{"type":"object","properties":{"n":{"type":"integer"}}}`, `"integer"`},
		"schema with choices":      {"manual", "inputSchema", `{"type":"object","properties":{"kind":{"type":"string","enum":["a","b"]}}}`, `"enum"`},
		"schema with two types":    {"manual", "inputSchema", `{"type":"object","properties":{"n":{"type":["string","null"]}}}`, "single type"},
		"schema of a list":         {"manual", "inputSchema", `{"type":"array","items":{"type":"string"}}`, "object"},
		"schema open to more":      {"manual", "inputSchema", `{"type":"object","properties":{"n":{"type":"string"}},"additionalProperties":true}`, "does not name"},
		"schema with alternatives": {"manual", "inputSchema", `{"type":"object","properties":{"n":{"type":"string"}},"oneOf":[{}]}`, `"oneOf"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, extractorType, 1.2, extractorParameters(t, test.mode, test.field, test.document))
			if len(own.Unsupported) != 1 || own.Unsupported[0].Severity != n8n.SeverityBlocking || own.Unsupported[0].Field != test.field ||
				!strings.Contains(own.Unsupported[0].Reason, test.shown) {
				t.Errorf("issues = %+v, want one blocking one on %s that shows %s", own.Unsupported, test.field, test.shown)
			}
			if attributes, present := imported.Parameters["attributes"]; present {
				t.Errorf("attributes = %#v, want none", attributes)
			}
		})
	}
}

// A classifier's categories are its outputs and an extractor's attributes the
// shape of its answer: both are read once, before any item. An expression
// there became a category called "expression".
func TestCategoriesAndAttributesAreFixedValues(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType, parameters, field string
		key                         string
		want                        map[string]any
	}{
		"category":    {classifierType, `{"inputText":"x","categories":{"categories":[{"category":"={{ 'sales' }}","description":"=asks a price"},{"category":"={{ $json.c }}"}]}}`, "categories.categories[1].category", "categories", map[string]any{"category": "sales", "description": "asks a price"}},
		"description": {classifierType, `{"inputText":"x","categories":{"categories":[{"category":"=sales"},{"category":"b","description":"={{ $json.d }}"}]}}`, "categories.categories[1].description", "categories", map[string]any{"category": "sales"}},
		"attribute":   {extractorType, `{"text":"x","attributes":{"attributes":[{"name":"=city","type":"string","required":true},{"name":"={{ $json.n }}","required":true}]}}`, "attributes.attributes[1].name", "attributes", map[string]any{"name": "city", "type": "string", "required": true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, test.nodeType, 1.1, test.parameters)
			held, _ := imported.Parameters[test.key].(map[string]any)
			rows, _ := held["values"].([]any)
			if len(rows) != 2 || !reflect.DeepEqual(rows[0], test.want) {
				t.Errorf("rows = %#v, want the constant one as %#v", rows, test.want)
			}
			if len(own.Unsupported) != 1 || own.Unsupported[0].Field != test.field || own.Unsupported[0].Severity != n8n.SeverityBlocking {
				t.Errorf("issues = %+v, want one blocking one on %s", own.Unsupported, test.field)
			}
		})
	}
}

// The parser takes an example and a schema as they are, but not one built by
// an expression: it read the expression itself as the example.
func TestAnOutputParsersShapeIsAFixedValue(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters, field string
		severity          n8n.IssueSeverity
	}{
		"example":           {`{"jsonSchemaExample":"={{ $json.e }}"}`, "jsonSchemaExample", n8n.SeverityBlocking},
		"schema":            {`{"schemaType":"manual","inputSchema":"={{ $json.s }}"}`, "inputSchema", n8n.SeverityBlocking},
		"n8n's own schema":  {`{"schemaType":"manual"}`, "inputSchema", n8n.SeverityBlocking},
		"n8n's own example": {`{}`, "jsonSchemaExample", n8n.SeverityLossy},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, own := importOne(t, parserType, 1.3, test.parameters)
			if len(own.Unsupported) != 1 || own.Unsupported[0].Field != test.field || own.Unsupported[0].Severity != test.severity {
				t.Errorf("issues = %+v, want one %s one on %s", own.Unsupported, test.severity, test.field)
			}
		})
	}

	imported, own := importOne(t, parserType, 1.3, `{"jsonSchemaExample":"={\"a\":1}"}`)
	if imported.Parameters["exampleJson"] != `{"a":1}` || len(own.Unsupported) > 0 {
		t.Errorf("exampleJson = %#v with %+v, want the example under the mark carried", imported.Parameters["exampleJson"], own.Unsupported)
	}
}

// Optimize Response shortens what the model reads, on both of n8n's HTTP
// tools, and the tool here hands over the whole response.
func TestAToolsOptimizeResponseIsNamed(t *testing.T) {
	t.Parallel()
	const legacy, current = "@n8n/n8n-nodes-langchain.toolHttpRequest", "n8n-nodes-base.httpRequestTool"
	for name, test := range map[string]struct{ nodeType, parameters, shown string }{
		"fields of the answer": {legacy, `{"optimizeResponse":true,"dataField":"data","fieldsToInclude":"selected","fields":"id,name"}`, `only the part under "data", only the fields "id,name"`},
		"fields left out":      {legacy, `{"optimizeResponse":true,"fieldsToInclude":"except","fields":"raw"}`, `every field but "raw"`},
		"part of a page":       {current, `{"optimizeResponse":true,"responseType":"html","cssSelector":"={{ $json.css }}"}`, `$json.css`},
		"cut text":             {current, `{"optimizeResponse":true,"responseType":"text","truncateResponse":true,"maxLength":500}`, "cut to a maximum length"},
		"nothing chosen":       {current, `{"optimizeResponse":true}`, "whole response"},
		"off":                  {legacy, `{"optimizeResponse":false,"dataField":"={{ $json.f }}"}`, ""},
		"never touched":        {legacy, `{}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parameters := `{"url":"https://example.com","toolDescription":"d",` + strings.TrimPrefix(test.parameters, "{")
			_, own := importOne(t, test.nodeType, 1.1, strings.Replace(parameters, ",}", "}", 1))
			if test.shown == "" {
				if len(own.Unsupported) > 0 {
					t.Errorf("issues = %+v, want none", own.Unsupported)
				}
				return
			}
			if len(own.Unsupported) != 1 || own.Unsupported[0].Field != "optimizeResponse" || own.Unsupported[0].Severity != n8n.SeverityLossy ||
				!strings.Contains(own.Unsupported[0].Reason, test.shown) {
				t.Errorf("issues = %+v, want one lossy one on optimizeResponse that shows %s", own.Unsupported, test.shown)
			}
		})
	}
}

// The node sends one request per item, which the report used to deny.
func TestTheBatchingNoteSaysWhatTheNodeSends(t *testing.T) {
	t.Parallel()
	_, own := importOne(t, "n8n-nodes-base.httpRequest", 4.2, `{"url":"https://example.com","options":{"batching":{"batch":{"batchSize":2}}}}`)
	if issue, found := issueOn(own, "options.batching"); !found || !strings.Contains(issue.Reason, "one request per item") {
		t.Errorf("issues = %+v, want the batching one to say one request per item", own.Unsupported)
	}
}

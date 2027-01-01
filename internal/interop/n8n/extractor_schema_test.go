package n8n_test

import (
	"encoding/json"
	"reflect"
	"slices"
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

// The extractor here takes an example and a schema of any shape, so both cross
// as they are and go back as they came. The list left over from another setting
// does not come along.
func TestAnExtractorsExampleOrSchemaCrossesAsItIs(t *testing.T) {
	t.Parallel()
	marker := func(template string) map[string]any { return map[string]any{"mode": "expression", "value": template} }
	for name, test := range map[string]struct {
		mode, field, document string
		// want is the setting here, and the document itself when nil.
		want any
	}{
		"flat example":             {"fromJson", "jsonSchemaExample", `{"name":"Ada","age":36,"active":true}`, nil},
		"example under the mark":   {"fromJson", "jsonSchemaExample", `={"name":"Ada"}`, `{"name":"Ada"}`},
		"example with a list":      {"fromJson", "jsonSchemaExample", `{"items":[{"name":"Tea","amount":2}]}`, nil},
		"example with empty list":  {"fromJson", "jsonSchemaExample", `{"name":"Ada","tags":[]}`, nil},
		"example that is a list":   {"fromJson", "jsonSchemaExample", `[{"address":{"city":"Solo"}}]`, nil},
		"example by an expression": {"fromJson", "jsonSchemaExample", `={{ $json.example }}`, marker("{{ $json.example }}")},
		"flat schema":              {"manual", "inputSchema", `{"type":"object","description":"One invoice","properties":{"total":{"type":"number","description":"with tax"}},"required":["total"]}`, nil},
		"nested schema":            {"manual", "inputSchema", `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"n":{"type":"integer"}}}}}}`, nil},
		"schema with two types":    {"manual", "inputSchema", `{"type":"object","properties":{"n":{"type":["string","null"]}}}`, nil},
		"schema with choices":      {"manual", "inputSchema", `{"type":"object","properties":{"kind":{"type":"string","enum":["a","b"]}},"additionalProperties":true}`, nil},
		"schema of a list":         {"manual", "inputSchema", `{"type":"array","items":{"type":"string"}}`, nil},
		"schema by an expression":  {"manual", "inputSchema", `={{ $json.schema }}`, marker("{{ $json.schema }}")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, extractorType, 1.2, extractorParameters(t, test.mode, test.field, test.document))
			if len(own.Unsupported) > 0 {
				t.Errorf("issues = %+v, want none", own.Unsupported)
			}
			want := test.want
			if want == nil {
				want = test.document
			}
			if wanted := map[string]any{"text": "x", "schemaType": test.mode, test.field: want}; !reflect.DeepEqual(imported.Parameters, wanted) {
				t.Errorf("parameters = %#v, want %#v", imported.Parameters, wanted)
			}
			exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
			if err != nil || len(exported.Lossy) > 0 {
				t.Fatalf("Export() = %+v, %v, want nothing lost", exported.Lossy, err)
			}
			back := exportedNode(t, exported.Document, imported.Name)
			written := test.document
			if text, isText := want.(string); isText {
				written = text
			}
			if wanted := map[string]any{"text": "x", "schemaType": test.mode, test.field: written}; !reflect.DeepEqual(back.Parameters, wanted) || back.TypeVersion != 1.2 {
				t.Errorf("exported v%v %#v, want v1.2 %#v", back.TypeVersion, back.Parameters, wanted)
			}
		})
	}
}

// Before version 1.2 the model could leave any field of an example out, which
// only a schema says here.
func TestAnOlderExtractorsExampleStaysOptional(t *testing.T) {
	t.Parallel()
	for _, version := range []float64{1, 1.1} {
		imported, own := importOne(t, extractorType, version, extractorParameters(t, "fromJson", "jsonSchemaExample", `{"name":"Ada","items":[{"amount":2}]}`))
		if len(own.Unsupported) > 0 {
			t.Errorf("v%v: issues = %+v, want none", version, own.Unsupported)
		}
		var schema any
		_ = json.Unmarshal([]byte(imported.Parameters["inputSchema"].(string)), &schema)
		want := map[string]any{"type": "object", "properties": map[string]any{
			"name":  map[string]any{"type": "string"},
			"items": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"amount": map[string]any{"type": "number"}}}},
		}}
		if imported.Parameters["schemaType"] != "manual" || !reflect.DeepEqual(schema, want) {
			t.Errorf("v%v: parameters = %#v, want the example's schema with nothing required", version, imported.Parameters)
		}
		_, own = importOne(t, extractorType, version, extractorParameters(t, "fromJson", "jsonSchemaExample", `={{ $json.example }}`))
		if len(own.Unsupported) != 1 || own.Unsupported[0].Severity != n8n.SeverityLossy || !strings.Contains(own.Unsupported[0].Reason, "requires all of them") {
			t.Errorf("v%v: issues = %+v, want one lossy one about the required fields", version, own.Unsupported)
		}
	}
}

// An example written here goes to the version that requires its fields too,
// and one that is not there is named: n8n would run its own.
func TestAnExtractorsExampleIsExportedWhereItMeansTheSame(t *testing.T) {
	t.Parallel()
	for name, parameters := range map[string]map[string]any{
		"text":   {"schemaType": "fromJson", "jsonSchemaExample": `{"a":1}`},
		"object": {"schemaType": "fromJson", "jsonSchemaExample": map[string]any{"a": 1.0}},
		"none":   {"schemaType": "fromJson"},
	} {
		written := workflow.Node{ID: "x", Name: "x", Type: n8n.InformationExtractorType, TypeVersion: workflow.MustTypeVersion("1.1"), Parameters: parameters}
		exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{written}}, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		back := exportedNode(t, exported.Document, "x")
		if back.TypeVersion != 1.2 {
			t.Errorf("%s: exported at v%v, want 1.2", name, back.TypeVersion)
		}
		named := slices.ContainsFunc(exported.Lossy, func(lost n8n.Lossy) bool { return lost.Field == "jsonSchemaExample" })
		if text, _ := back.Parameters["jsonSchemaExample"].(string); named == json.Valid([]byte(text)) {
			t.Errorf("%s: example = %q, named as missing: %v", name, text, named)
		}
	}
}

// n8n leaves an attribute's Required out of the file while it is off, so a row
// that says nothing about it is an optional one, here and on the way back.
func TestAnExtractorsOptionalAttributesStayOptional(t *testing.T) {
	t.Parallel()
	imported, own := importOne(t, extractorType, 1.2, `{"text":"x","attributes":{"attributes":[
	  {"name":"id","required":true},{"name":"paid","type":"boolean"},{"name":"note","required":false}]}}`)
	if len(own.Unsupported) != 0 {
		t.Errorf("issues = %+v, want none", own.Unsupported)
	}
	// A row written here before the choice existed is required.
	held := imported.Parameters["attributes"].(map[string]any)
	held["values"] = append(held["values"].([]any), map[string]any{"name": "old"})
	exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	written, _ := exportedNode(t, exported.Document, imported.Name).Parameters["attributes"].(map[string]any)
	rows, _ := written["attributes"].([]any)
	required := map[string]any{}
	for _, row := range rows {
		required[row.(map[string]any)["name"].(string)] = row.(map[string]any)["required"]
	}
	if want := map[string]any{"id": true, "paid": false, "note": false, "old": true}; !reflect.DeepEqual(required, want) {
		t.Errorf("required = %v, want %v", required, want)
	}
}

// What the node refuses is refused at the import, in the node's words.
func TestAnExtractorsUnusableShapesAreRefused(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ mode, field, document, shown string }{
		"example that is empty":  {"fromJson", "jsonSchemaExample", `{}`, "no field in it"},
		"example left out":       {"fromJson", "jsonSchemaExample", ``, "built-in"},
		"example that is broken": {"fromJson", "jsonSchemaExample", `{"a":}`, "not valid JSON"},
		"schema left out":        {"manual", "inputSchema", ``, "built-in"},
		"schema with a $ref":     {"manual", "inputSchema", `{"type":"object","properties":{"a":{"$ref":"#/$defs/a"}},"$defs":{"a":{"type":"string"}}}`, "uses $ref (#/$defs/a)"},
		"schema of a text":       {"manual", "inputSchema", `{"type":"string"}`, "an object or a list"},
		"schema with a typo":     {"manual", "inputSchema", `{"type":"object","properties":{"a":{"type":"text"}}}`, `"text" is not a known JSON type`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, extractorType, 1.2, extractorParameters(t, test.mode, test.field, test.document))
			if len(own.Unsupported) != 1 || own.Unsupported[0].Severity != n8n.SeverityBlocking || own.Unsupported[0].Field != test.field ||
				!strings.Contains(own.Unsupported[0].Reason, test.shown) {
				t.Errorf("issues = %+v, want one blocking one on %s that shows %s", own.Unsupported, test.field, test.shown)
			}
			if _, present := imported.Parameters["attributes"]; present || imported.Parameters["schemaType"] != test.mode {
				t.Errorf("parameters = %#v, want the setting to correct, and no list", imported.Parameters)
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

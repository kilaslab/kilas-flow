package ai_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// reviewSchema is the audit's reproduction: a closed object whose score has a
// range, whose sentiment is an enum, and whose every property is required.
const reviewSchema = `{
	"type": "object",
	"properties": {
		"sentiment": {"type": "string", "enum": ["positive", "negative", "neutral"]},
		"score": {"type": "integer", "minimum": 1, "maximum": 5},
		"topics": {"type": "array", "items": {"type": "string"}}
	},
	"required": ["sentiment", "score", "topics"],
	"additionalProperties": false
}`

func parseSchema(t *testing.T, text string) map[string]any {
	t.Helper()
	schema, _, err := ai.ParseOutputSchema(map[string]any{
		ai.OutputParserSchemaTypeKey: ai.OutputSchemaJSONSchema,
		ai.OutputParserSchemaKey:     text,
	})
	if err != nil {
		t.Fatalf("ParseOutputSchema(%s) error = %v", text, err)
	}
	return schema
}

func decode(t *testing.T, text string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	return value
}

func TestValidateValueEnforcesRangesAndClosedObjects(t *testing.T) {
	t.Parallel()

	schema := parseSchema(t, reviewSchema)
	if err := ai.ValidateValue(schema, decode(t, `{"sentiment":"positive","score":4,"topics":["battery"]}`), "output"); err != nil {
		t.Fatalf("ValidateValue(valid) = %v", err)
	}
	for name, test := range map[string]struct {
		value string
		want  []string
	}{
		"above maximum":      {`{"sentiment":"positive","score":8,"topics":[]}`, []string{"output.score", "maximum"}},
		"below minimum":      {`{"sentiment":"positive","score":0,"topics":[]}`, []string{"output.score", "minimum"}},
		"extra property":     {`{"sentiment":"positive","score":3,"topics":[],"mood":"happy"}`, []string{"output", `"mood"`}},
		"outside the enum":   {`{"sentiment":"ecstatic","score":3,"topics":[]}`, []string{"output.sentiment"}},
		"missing required":   {`{"sentiment":"positive","topics":[]}`, []string{`"score"`}},
		"wrong item type":    {`{"sentiment":"positive","score":3,"topics":[7]}`, []string{"output.topics[0]"}},
		"fractional integer": {`{"sentiment":"positive","score":3.5,"topics":[]}`, []string{"output.score", "integer"}},
	} {
		err := ai.ValidateValue(schema, decode(t, test.value), "output")
		if err == nil {
			t.Errorf("%s: ValidateValue(%s) accepted it", name, test.value)
			continue
		}
		for _, want := range test.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error = %q, want it to mention %s", name, err, want)
			}
		}
	}

	// Every violation is reported at once, so one repair turn can fix them
	// all instead of spending a retry per mistake.
	err := ai.ValidateValue(schema, decode(t, `{"sentiment":"ecstatic","score":8,"topics":[],"mood":"happy"}`), "output")
	if err == nil {
		t.Fatal("ValidateValue accepted three violations")
	}
	for _, want := range []string{"output.sentiment", "output.score", `"mood"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want every violation including %s", err, want)
		}
	}
}

func TestValidateValueEnforcesStringAndArrayBounds(t *testing.T) {
	t.Parallel()

	schema := parseSchema(t, `{
		"type": "object",
		"properties": {
			"code": {"type": "string", "minLength": 2, "maxLength": 3, "pattern": "^[A-Z]+$"},
			"tags": {"type": "array", "minItems": 1, "maxItems": 2},
			"ratio": {"type": "number", "exclusiveMinimum": 0, "exclusiveMaximum": 1},
			"step": {"type": "number", "multipleOf": 0.5},
			"kind": {"const": "review"}
		}
	}`)
	if err := ai.ValidateValue(schema, decode(t, `{"code":"ÉÀ","tags":["a"],"ratio":0.5,"step":1.5,"kind":"review"}`), "output"); err == nil {
		// É is not in [A-Z]; the length is two code points, inside the bound.
		t.Error("ValidateValue accepted a string outside its pattern")
	}
	if err := ai.ValidateValue(schema, decode(t, `{"code":"AB","tags":["a"],"ratio":0.5,"step":1.5,"kind":"review"}`), "output"); err != nil {
		t.Errorf("ValidateValue(valid) = %v", err)
	}
	for name, value := range map[string]string{
		"too short":          `{"code":"A"}`,
		"too long":           `{"code":"ABCD"}`,
		"too few items":      `{"tags":[]}`,
		"too many items":     `{"tags":[1,2,3]}`,
		"at exclusive floor": `{"ratio":0}`,
		"at exclusive roof":  `{"ratio":1}`,
		"not a multiple":     `{"step":0.7}`,
		"not the constant":   `{"kind":"essay"}`,
	} {
		if err := ai.ValidateValue(schema, decode(t, value), "output"); err == nil {
			t.Errorf("%s: ValidateValue(%s) accepted it", name, value)
		}
	}
}

func TestParseOutputSchemaAcceptsNullableAndUnionTypes(t *testing.T) {
	t.Parallel()

	schema := parseSchema(t, `{
		"type": "object",
		"properties": {
			"nickname": {"type": ["string", "null"]},
			"id": {"anyOf": [{"type": "integer", "minimum": 1}, {"type": "string", "pattern": "^[a-z]+$"}]},
			"contact": {"oneOf": [
				{"type": "object", "properties": {"email": {"type": "string"}}, "required": ["email"]},
				{"type": "object", "properties": {"phone": {"type": "string"}}, "required": ["phone"]}
			]},
			"legacy": {"type": "string", "nullable": true}
		}
	}`)
	for _, value := range []string{
		`{"nickname":null}`,
		`{"nickname":"Bo"}`,
		`{"id":3}`,
		`{"id":"abc"}`,
		`{"contact":{"email":"a@b.c"}}`,
		`{"legacy":null}`,
	} {
		if err := ai.ValidateValue(schema, decode(t, value), "output"); err != nil {
			t.Errorf("ValidateValue(%s) = %v", value, err)
		}
	}
	for name, test := range map[string]struct{ value, path string }{
		"nickname number":      {`{"nickname":5}`, "output.nickname"},
		"id matches neither":   {`{"id":0}`, "output.id"},
		"id bad string":        {`{"id":"ABC"}`, "output.id"},
		"contact matches two":  {`{"contact":{"email":"a@b.c","phone":"1"}}`, "output.contact"},
		"contact matches none": {`{"contact":{}}`, "output.contact"},
	} {
		err := ai.ValidateValue(schema, decode(t, test.value), "output")
		if err == nil {
			t.Errorf("%s: ValidateValue(%s) accepted it", name, test.value)
			continue
		}
		if !strings.Contains(err.Error(), test.path) {
			t.Errorf("%s: error = %q, want it to name %s", name, err, test.path)
		}
	}

	// A null in an example says nothing about the field's type, so it takes
	// any value, null included. It is still a field the answer must carry.
	inferred, _, err := ai.ParseOutputSchema(map[string]any{
		ai.OutputParserSchemaTypeKey: ai.OutputSchemaExample,
		ai.OutputParserExampleKey:    `{"name":"x","email":null,"tags":[null]}`,
	})
	if err != nil {
		t.Fatalf("ParseOutputSchema() error = %v", err)
	}
	for _, value := range []string{
		`{"name":"Bo","email":"bo@x.test","tags":["a"]}`,
		`{"name":"Bo","email":null,"tags":[]}`,
		`{"name":"Bo","email":7,"tags":[1]}`,
	} {
		if err := ai.ValidateValue(inferred, decode(t, value), "output"); err != nil {
			t.Errorf("ValidateValue(%s) against a null example = %v", value, err)
		}
	}
	if err := ai.ValidateValue(inferred, decode(t, `{"name":"Bo","tags":[]}`), "output"); err == nil {
		t.Error("an answer without the example's null field was accepted")
	}
}

func TestParseOutputSchemaRejectsMalformedKeywords(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct{ schema, path string }{
		"unknown type in a list":   {`{"type":["string","text"]}`, "jsonSchema.type"},
		"empty type list":          {`{"type":[]}`, "jsonSchema.type"},
		"anyOf not a list":         {`{"anyOf":{"type":"string"}}`, "jsonSchema.anyOf"},
		"oneOf member not object":  {`{"oneOf":["string"]}`, "jsonSchema.oneOf[0]"},
		"nested anyOf bad type":    {`{"anyOf":[{"type":"paragraph"}]}`, "jsonSchema.anyOf[0].type"},
		"additionalProperties str": {`{"additionalProperties":"no"}`, "jsonSchema.additionalProperties"},
		"minimum not a number":     {`{"minimum":"1"}`, "jsonSchema.minimum"},
		"maxLength negative":       {`{"maxLength":-1}`, "jsonSchema.maxLength"},
		"pattern does not compile": {`{"pattern":"(["}`, "jsonSchema.pattern"},
		"enum not a list":          {`{"enum":"a"}`, "jsonSchema.enum"},

		"a reference":         {`{"$ref":"#/$defs/a","$defs":{"a":{"type":"string"}}}`, "jsonSchema.$ref: is not supported"},
		"a nested reference":  {`{"type":"object","properties":{"a":{"$ref":"#/definitions/a"}}}`, "jsonSchema.properties.a.$ref: is not supported"},
		"minimum over max":    {`{"type":"number","minimum":10,"maximum":1}`, "jsonSchema.minimum"},
		"empty open range":    {`{"type":"number","exclusiveMinimum":1,"maximum":1}`, "jsonSchema.exclusiveMinimum"},
		"draft 4 empty range": {`{"type":"number","minimum":1,"exclusiveMinimum":true,"maximum":1}`, "jsonSchema.minimum"},
		"minLength over max":  {`{"type":"string","minLength":5,"maxLength":1}`, "jsonSchema.minLength"},
		"minItems over max":   {`{"type":"array","minItems":2,"maxItems":1}`, "jsonSchema.minItems"},
		"minProps over max":   {`{"type":"object","minProperties":2,"maxProperties":1}`, "jsonSchema.minProperties"},
		"enum of other type":  {`{"type":"integer","enum":["x"]}`, "jsonSchema.enum"},
		"const of other type": {`{"type":"string","const":1}`, "jsonSchema.const"},
		"empty enum":          {`{"enum":[]}`, "jsonSchema.enum"},
		"nested impossible": {
			`{"type":"object","properties":{"n":{"type":"integer","minimum":10,"maximum":1}}}`, "jsonSchema.properties.n.minimum",
		},
	} {
		_, _, err := ai.ParseOutputSchema(map[string]any{
			ai.OutputParserSchemaTypeKey: ai.OutputSchemaJSONSchema,
			ai.OutputParserSchemaKey:     test.schema,
		})
		if err == nil {
			t.Errorf("%s: %s was accepted", name, test.schema)
			continue
		}
		if !strings.Contains(err.Error(), test.path) {
			t.Errorf("%s: error = %q, want it to name %s", name, err, test.path)
		}
	}
}

// The edges of the ranges that still admit a value stay accepted.
// Beside TestParseOutputSchemaRejectsMalformedKeywords, which only refuses.
func TestParseOutputSchemaAcceptsRangesThatAdmitAValue(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		`{"type":"number","minimum":1,"maximum":1}`,
		`{"type":"string","minLength":1,"maxLength":1}`,
		`{"type":"integer","enum":[1,"none"]}`,
		`{"type":["string","null"],"enum":[null]}`,
		`{"type":"string","nullable":true,"enum":[null]}`,
		`{"type":"object","properties":{"$ref":{"type":"string"}}}`,
	} {
		parseSchema(t, text)
	}
}

func TestParserRetriesAnOutOfRangeScore(t *testing.T) {
	t.Parallel()

	// The audit's run 2: a score of 8 against maximum 5 must be retried, not
	// returned as success.
	model := &fakeModel{responses: []ai.ModelResponse{
		toolTurn(ai.FormatFinalJSONResponse, `{"sentiment":"positive","score":8,"topics":["battery"]}`),
		toolTurn(ai.FormatFinalJSONResponse, `{"sentiment":"positive","score":5,"topics":["battery"]}`),
	}}
	sink, _ := collect()
	result, err := ai.NewLoopRuntime().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "test-model", Input: "review?",
		OutputSchema: parseSchema(t, reviewSchema), OutputMaxRetries: 2,
	}, sink)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(model.requests) != 2 {
		t.Fatalf("model calls = %d, want the out-of-range answer retried once", len(model.requests))
	}
	var output map[string]any
	if err := json.Unmarshal([]byte(result.Output), &output); err != nil || output["score"] != float64(5) {
		t.Errorf("Output = %q, want the corrected score", result.Output)
	}
	retry := model.requests[1].Messages
	repair := retry[len(retry)-1]
	if !strings.Contains(repair.Content, "output.score") || !strings.Contains(repair.Content, "maximum") {
		t.Errorf("repair turn = %q, want it to name the score and its maximum", repair.Content)
	}
}

// TestParseOutputSchemaWrapsAnItemListItemsSchema is the Item List Output
// Parser: the author describes one item and the model is held to a list of
// them — the item's shape validated per member, by the same validator every
// other schema goes through.
func TestParseOutputSchemaWrapsAnItemListItemsSchema(t *testing.T) {
	t.Parallel()

	fromSchema, retries, err := ai.ParseOutputSchema(map[string]any{
		ai.OutputParserSchemaTypeKey: ai.OutputSchemaItemList,
		ai.OutputParserSchemaKey:     `{"type":"object","properties":{"sku":{"type":"string"}},"required":["sku"],"additionalProperties":false}`,
	})
	if err != nil {
		t.Fatalf("ParseOutputSchema(item list from a schema) error = %v", err)
	}
	if retries != ai.DefaultOutputMaxRetries {
		t.Errorf("retries = %d, want the default", retries)
	}
	if fromSchema["type"] != "array" {
		t.Fatalf("schema = %#v, want an array at the top", fromSchema)
	}
	for name, value := range map[string]string{
		"a list of matching items": `[{"sku":"A"},{"sku":"B"}]`,
		"an empty list":            `[]`,
	} {
		if err := ai.ValidateValue(fromSchema, decode(t, value), "output"); err != nil {
			t.Errorf("%s: ValidateValue(%s) = %v", name, value, err)
		}
	}
	for name, value := range map[string]string{
		"not a list":                `{"sku":"A"}`,
		"a member missing the key":  `[{}]`,
		"a member with a stray key": `[{"sku":"A","qty":2}]`,
	} {
		if err := ai.ValidateValue(fromSchema, decode(t, value), "output"); err == nil {
			t.Errorf("%s: ValidateValue(%s) accepted it", name, value)
		}
	}

	fromExample, _, err := ai.ParseOutputSchema(map[string]any{
		ai.OutputParserSchemaTypeKey: ai.OutputSchemaItemList,
		ai.OutputParserExampleKey:    `{"sku":"A","qty":2}`,
	})
	if err != nil {
		t.Fatalf("ParseOutputSchema(item list from an example) error = %v", err)
	}
	if err := ai.ValidateValue(fromExample, decode(t, `[{"sku":"B","qty":3}]`), "output"); err != nil {
		t.Errorf("ValidateValue(a list shaped like the example) = %v", err)
	}
	if err := ai.ValidateValue(fromExample, decode(t, `[{"sku":"B"}]`), "output"); err == nil {
		t.Error("ValidateValue accepted a list missing a property the example carries")
	}
}

// TestParseOutputSchemaNamesTheItemListRequirements: an item-list parser with
// neither field, and an unknown source naming the third option it could have
// used.
func TestParseOutputSchemaNamesTheItemListRequirements(t *testing.T) {
	t.Parallel()

	_, _, err := ai.ParseOutputSchema(map[string]any{ai.OutputParserSchemaTypeKey: ai.OutputSchemaItemList})
	if err == nil || !strings.Contains(err.Error(), "item list") {
		t.Fatalf("ParseOutputSchema() = %v, want the item-list requirement named", err)
	}
	_, _, err = ai.ParseOutputSchema(map[string]any{ai.OutputParserSchemaTypeKey: "telepathy"})
	if err == nil || !strings.Contains(err.Error(), ai.OutputSchemaItemList) {
		t.Fatalf("ParseOutputSchema() = %v, want the unknown source to name the options", err)
	}
}

// TestParseOutputSchemaRejectsAnUnreadableSchemaValue: a schema field that is
// present but cannot be encoded as JSON (here a NaN, which no JSON document
// can hold) is refused naming the field and the encoding failure, for every
// source that reads it, rather than being reported as missing.
func TestParseOutputSchemaRejectsAnUnreadableSchemaValue(t *testing.T) {
	t.Parallel()

	unreadable := map[string]any{"type": "number", "minimum": math.NaN()}
	for name, test := range map[string]struct {
		source, key string
	}{
		"json schema":             {ai.OutputSchemaJSONSchema, ai.OutputParserSchemaKey},
		"example json":            {ai.OutputSchemaExample, ai.OutputParserExampleKey},
		"item list, json schema":  {ai.OutputSchemaItemList, ai.OutputParserSchemaKey},
		"item list, example json": {ai.OutputSchemaItemList, ai.OutputParserExampleKey},
	} {
		_, _, err := ai.ParseOutputSchema(map[string]any{
			ai.OutputParserSchemaTypeKey: test.source,
			test.key:                     unreadable,
		})
		if err == nil {
			t.Errorf("%s: an unencodable %s was accepted", name, test.key)
			continue
		}
		if !strings.Contains(err.Error(), test.key+" cannot be read") {
			t.Errorf("%s: error = %q, want it to say %s cannot be read", name, err, test.key)
		}
		if strings.Contains(err.Error(), "required") {
			t.Errorf("%s: error = %q, reports a present value as missing", name, err)
		}
	}
}

// A tool written in Go declares its schema as a literal, with []string lists and
// int bounds. It has to mean what its published JSON means: an enum written that
// way used to refuse every value, and an int bound was not read.
func TestValidateValueReadsASchemaWrittenInGoAsItsJSON(t *testing.T) {
	written := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"column"},
		"properties": map[string]any{
			"column": map[string]any{"type": "string", "enum": []string{"name", "price"}},
			"limit":  map[string]any{"type": []string{"integer", "null"}, "minimum": 1, "maximum": 200},
			"filter": map[string]any{"anyOf": []map[string]any{{"type": "string"}, {"type": "boolean"}}},
		},
	}
	encoded, err := json.Marshal(written)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		arguments string
		want      string
	}{
		"allowed":                {`{"column":"name","limit":200,"filter":true}`, ""},
		"null in a type list":    {`{"column":"price","limit":null}`, ""},
		"not an option":          {`{"column":"cost"}`, `is not one of the allowed options ["name","price"]`},
		"a missing name":         {`{"limit":1}`, "column"},
		"under the bound":        {`{"column":"name","limit":0}`, "less than the minimum 1"},
		"over the bound":         {`{"column":"name","limit":201}`, "greater than the maximum 200"},
		"no alternative fits":    {`{"column":"name","filter":3}`, "anyOf"},
		"a name nobody declared": {`{"column":"name","sort":"asc"}`, "sort"},
	} {
		var arguments any
		if err := json.Unmarshal([]byte(test.arguments), &arguments); err != nil {
			t.Fatal(err)
		}
		fromGo, fromJSON := ai.ValidateValue(written, arguments, "arguments"), ai.ValidateValue(decoded, arguments, "arguments")
		if fmt.Sprint(fromGo) != fmt.Sprint(fromJSON) {
			t.Errorf("%s: written in Go says %v, its JSON says %v", name, fromGo, fromJSON)
		}
		if (fromGo == nil) != (test.want == "") || fromGo != nil && !strings.Contains(fromGo.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", name, fromGo, test.want)
		}
	}
	if _, untouched := written["required"].([]string); !untouched {
		t.Error("the caller's schema was rewritten")
	}
}

// One bad request must not be answered with a message many times its size.
func TestValidateValueCountsTheViolationsPastTheFirstFifty(t *testing.T) {
	options := make([]string, 200)
	for index := range options {
		options[index] = fmt.Sprintf("column_%d", index)
	}
	schema := map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": options}}
	values := make([]any, 5000)
	for index := range values {
		values[index] = "nope"
	}
	err := ai.ValidateValue(schema, values, "arguments")
	if err == nil {
		t.Fatal("error = nil, want the values refused")
	}
	message := err.Error()
	if len(message) > 64<<10 || !strings.HasSuffix(message, "and 4950 more") || !strings.Contains(message, `"column_49"] and 150 more`) {
		t.Errorf("a %d byte message ending %q", len(message), message[max(0, len(message)-80):])
	}
	if err := ai.ValidateValue(schema, values[:2], "arguments"); err == nil || strings.Count(err.Error(), "nope") != 2 {
		t.Errorf("two violations = %v, want both named", err)
	}
}

// TestAnswerInAFenceIsFound: a model asked for JSON often wraps it in a fence
// and says a word around it, and the JSON is still the answer.
func TestAnswerInAFenceIsFound(t *testing.T) {
	t.Parallel()
	schema := map[string]any{"type": "object", "required": []any{"id"}, "properties": map[string]any{"id": map[string]any{"type": "number"}}}
	for _, raw := range []string{
		"```json\n{\"id\":1}\n```",
		"```json {\"id\":1} ```",
		"```{\"id\":1}```",
		"Here you are:\n\n```json\n{\"id\":1}\n```\n\nAnything else?",
		"```json\n{\"id\":1}\n```\nThat is the order.",
		"Run this:\n```sh\nls\n```\nand the answer is\n```\n{\"id\":1}\n```",
	} {
		value, err := ai.ParseAndValidateOutput(schema, raw)
		if err != nil || !reflect.DeepEqual(value, map[string]any{"id": float64(1)}) {
			t.Errorf("%q gave %v, %v", raw, value, err)
		}
	}
	for _, raw := range []string{
		"No answer.",
		"```json\n{\"id\":\n```",
		"```json\n{\"id\":\"one\"}\n``` it is",
		"```json\n{\"id\":1} and more\n``` it is",
	} {
		if value, err := ai.ParseAndValidateOutput(schema, raw); err == nil {
			t.Errorf("%q gave %v, want an error", raw, value)
		}
	}
	// The model is told what to correct: the value, not the words around it.
	if _, err := ai.ParseAndValidateOutput(schema, "Here:\n```json\n{\"id\":\"one\"}\n```"); err == nil || !strings.Contains(err.Error(), "output.id: want number") {
		t.Errorf("error = %v, want the field that is wrong", err)
	}
}

// A popular template describes its fields as {"name": "string"}, which n8n
// runs, and the whole workflow was refused.
func TestParseOutputSchemaReadsAFieldWrittenAsAText(t *testing.T) {
	schema := parseSchema(t, `{"type":"object","properties":{"name":"string","city":"where the customer lives","more":{"type":"object","properties":{"n":"number"}}}}`)
	want := map[string]any{
		"name": map[string]any{"type": "string"}, "city": map[string]any{"description": "where the customer lives"},
		"more": map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "number"}}},
	}
	if got := schema["properties"]; !reflect.DeepEqual(got, want) {
		t.Errorf("properties = %v, want %v", got, want)
	}
}

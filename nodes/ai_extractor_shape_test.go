package nodes_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const orderSchema = `{"type":"object","properties":{
  "customer":{"type":"string","description":"who ordered"},
  "status":{"type":"string","enum":["paid","open"]},
  "note":{"type":["string","null"]},
  "items":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"amount":{"type":"integer"}},"required":["name","amount"]}}
},"required":["customer","items"]}`

// An example and a schema hold what a list of attributes cannot: lists,
// objects and a fixed set of words. The answer is held to all of it, and lands
// under output as it does for a list of attributes.
func TestInformationExtractorTakesAnExampleOrASchema(t *testing.T) {
	t.Parallel()
	example := func(text any) map[string]any {
		return map[string]any{"text": "x", "schemaType": nodes.ExtractorFromExample, "jsonSchemaExample": text}
	}
	schema := func(text any) map[string]any {
		return map[string]any{"text": "x", "schemaType": nodes.ExtractorFromSchema, "inputSchema": text}
	}
	for name, test := range map[string]struct {
		parameters map[string]any
		answer     string
		want       any
		// refused is part of the reason an answer of another shape gets.
		wrong, refused string
	}{
		"example with a list of objects": {
			example(`{"customer":"Ada","items":[{"name":"Tea","amount":2}]}`),
			`{"customer":"Budi","items":[{"name":"Rice","amount":1.5},{"name":"Salt","amount":2}]}`,
			map[string]any{"customer": "Budi", "items": []any{map[string]any{"name": "Rice", "amount": 1.5}, map[string]any{"name": "Salt", "amount": 2.0}}},
			`{"customer":"Budi","items":[{"name":"Rice"}]}`, `output.items[0]: missing required property "amount"`,
		},
		"example that is a list": {
			example(`[{"city":"Solo"}]`), `[{"city":"Bandung"}]`, []any{map[string]any{"city": "Bandung"}},
			`{"city":"Bandung"}`, "want array, got object",
		},
		"example with an empty list": {
			example(`{"name":"Ada","tags":[]}`), `{"name":"Budi","tags":["a",1]}`, map[string]any{"name": "Budi", "tags": []any{"a", 1.0}},
			`{"name":"Budi","tags":"a"}`, "output.tags: want array, got string",
		},
		"example kept as an object": {
			example(map[string]any{"address": map[string]any{"city": "Solo"}}), `{"address":{"city":"Solo"}}`, map[string]any{"address": map[string]any{"city": "Solo"}},
			`{"address":"Solo"}`, "output.address: want object, got string",
		},
		"schema": {
			schema(orderSchema), `{"customer":"Budi","note":null,"items":[]}`, map[string]any{"customer": "Budi", "note": nil, "items": []any{}},
			`{"customer":"Budi","status":"lost","items":[]}`, "output.status: value \"lost\" is not one of the allowed options",
		},
		"schema of a list": {
			schema(`{"type":"array","items":{"type":"string"}}`), `["a","b"]`, []any{"a", "b"},
			`[1]`, "output[0]: want string, got number",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := startChainRun(t, test.answer)
			output, err := runChainKind(t, nodes.InformationExtractorNodeType, test.parameters, run.provider.URL, workflow.Item{JSON: map[string]any{}})
			if err != nil || !reflect.DeepEqual(output[0][0].JSON, map[string]any{"output": test.want}) {
				t.Errorf("output = %#v, %v, want %#v under output", output, err, test.want)
			}
			run = startChainRun(t, test.wrong)
			_, err = runChainKind(t, nodes.InformationExtractorNodeType, test.parameters, run.provider.URL, workflow.Item{JSON: map[string]any{}})
			if err == nil || !strings.Contains(err.Error(), test.refused) {
				t.Errorf("error = %v, want one that says %q", err, test.refused)
			}
			if asked := len(*run.bodies); asked != 3 {
				t.Errorf("the model was asked %d times, want the answer and two repairs", asked)
			}
		})
	}

	run := startChainRun(t, `{"customer":"Budi","items":[]}`)
	if _, err := runChainKind(t, nodes.InformationExtractorNodeType, schema(orderSchema), run.provider.URL, workflow.Item{JSON: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	prompt := promptContents(t, (*run.bodies)[0])[1]["content"].(string)
	for _, told := range []string{"who ordered", `"enum":["paid","open"]`, "never make one up"} {
		if !strings.Contains(prompt, told) {
			t.Errorf("prompt = %q, want %q in it", prompt, told)
		}
	}
}

// An expression in the example is each item's own, and one left in a setting
// that is not in use is not read.
func TestInformationExtractorReadsAnExpressionInTheShapePerItem(t *testing.T) {
	t.Parallel()
	expression := func(value string) map[string]any { return map[string]any{"mode": "expression", "value": value} }
	parameters := map[string]any{
		"text": "x", "schemaType": nodes.ExtractorFromExample,
		"jsonSchemaExample": expression(`{"{{ $json.field }}": "text"}`),
		"inputSchema":       expression(`{{ $json.missing.deeper }}`),
	}
	if err := validateExtractor(t, parameters); err != nil {
		t.Errorf("Validate() error = %v, want the expression left for the run", err)
	}
	run := startChainRun(t, `{"city":"Solo","name":"Budi"}`)
	items := []workflow.Item{{JSON: map[string]any{"field": "city"}}, {JSON: map[string]any{"field": "name"}}}
	output, err := runChainKind(t, nodes.InformationExtractorNodeType, parameters, run.provider.URL, items...)
	if err != nil || len(output[0]) != 2 {
		t.Fatalf("output = %#v, %v, want two items", output, err)
	}
	for index, field := range []string{"city", "name"} {
		if prompt := promptContents(t, (*run.bodies)[index])[1]["content"].(string); !strings.Contains(prompt, `"required":["`+field+`"]`) {
			t.Errorf("prompt %d = %q, want the schema of %q", index, prompt, field)
		}
	}
	for value, want := range map[string]string{"{{ $json.field }}": "jsonSchemaExample is not valid JSON", "{{ $json.none }}": "jsonSchemaExample is empty"} {
		parameters["jsonSchemaExample"] = expression(value)
		if _, err := runChainKind(t, nodes.InformationExtractorNodeType, parameters, run.provider.URL, items[0]); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want one that says %q", value, err, want)
		}
	}
}

func validateExtractor(t *testing.T, parameters map[string]any) error {
	t.Helper()
	definition, _ := aiRegistry(t).Lookup(nodes.InformationExtractorNodeType, workflow.V(1))
	return definition.Validate(workflow.Node{Parameters: parameters})
}

// A shape that cannot be read is refused before a run, by the setting it is in.
func TestInformationExtractorValidationNamesTheShapesSetting(t *testing.T) {
	t.Parallel()
	for want, parameters := range map[string]map[string]any{
		"jsonSchemaExample is not valid JSON: invalid character '}' looking for beginning of object key string (line 3)": {
			"schemaType": "fromJson", "jsonSchemaExample": "{\n  \"a\": 1,\n}"},
		"jsonSchemaExample has no field in it":                                           {"schemaType": "fromJson", "jsonSchemaExample": "{}"},
		"jsonSchemaExample must describe an object or a list, and it describes a number": {"schemaType": "fromJson", "jsonSchemaExample": "1"},
		"jsonSchemaExample is empty":                                                     {"schemaType": "fromJson", "inputSchema": orderSchema},
		"inputSchema is not valid JSON":                                                  {"schemaType": "manual", "inputSchema": "{"},
		"inputSchema must be a JSON Schema object, and it is a JSON array":               {"schemaType": "manual", "inputSchema": "[]"},
		"inputSchema is empty":                                                           {"schemaType": "manual", "inputSchema": "null"},
		`inputSchema.properties.a.type "text" is not a known JSON type`:                  {"schemaType": "manual", "inputSchema": `{"type":"object","properties":{"a":{"type":"text"}}}`},
		"inputSchema.properties.a.items.$ref: is not supported in an output schema": {"schemaType": "manual",
			"inputSchema": `{"type":"object","properties":{"a":{"type":"array","items":{"$ref":"#/$defs/item"}}},"$defs":{"item":{"type":"string"}}}`},
		`schemaType must be "fromAttributes", "fromJson" or "manual"`: {"schemaType": "other"},
	} {
		if err := validateExtractor(t, parameters); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want one that says %q", err, want)
		}
	}
	if err := validateExtractor(t, map[string]any{"schemaType": "manual", "inputSchema": orderSchema, "attributes": map[string]any{"values": "left over"}}); err != nil {
		t.Errorf("error = %v, want the list that is not in use left alone", err)
	}
}

// Only the setting that the choice names is asked for.
func TestInformationExtractorRequiresTheShapeItIsSetTo(t *testing.T) {
	t.Parallel()
	definition, _ := aiRegistry(t).Lookup(nodes.InformationExtractorNodeType, workflow.V(1))
	for source, want := range map[any]string{nil: "attributes", "fromAttributes": "attributes", "fromJson": "jsonSchemaExample", "manual": "inputSchema"} {
		parameters := map[string]any{}
		if source != nil {
			parameters["schemaType"] = source
		}
		if required := definition.RequiredFor(parameters, workflow.V(1)); !slices.Equal(required, []string{want}) {
			t.Errorf("%v: required = %v, want %s", source, required, want)
		}
	}
}

// A date is text in one form, and another form is asked for again.
func TestInformationExtractorHoldsADateToItsForm(t *testing.T) {
	t.Parallel()
	parameters := map[string]any{"text": "x", "attributes": map[string]any{"values": []any{map[string]any{"name": "due", "type": "date", "required": false}}}}
	for answer, passes := range map[string]bool{`{"due":"2027-01-31"}`: true, `{"due":null}`: true, `{"due":"31 January"}`: false} {
		run := startChainRun(t, answer)
		if _, err := runChainKind(t, nodes.InformationExtractorNodeType, parameters, run.provider.URL, workflow.Item{JSON: map[string]any{}}); (err == nil) != passes {
			t.Errorf("%s: error = %v, want it to pass: %v", answer, err, passes)
		}
	}
}

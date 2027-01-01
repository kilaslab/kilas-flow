package apischema_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/apischema"
)

func mustCompile(t *testing.T, text string) *apischema.Schema {
	t.Helper()
	schema, ok, err := apischema.Cached(text)
	if err != nil || !ok {
		t.Fatalf("Cached(%s) = %v, %v", text, ok, err)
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

func locations(failures []apischema.FieldError) string {
	parts := make([]string, len(failures))
	for index, failure := range failures {
		parts[index] = failure.Location + ": " + failure.Message
	}
	return strings.Join(parts, " | ")
}

const userSchema = `{
  "type": "object",
  "required": ["name", "email"],
  "additionalProperties": false,
  "properties": {
    "name": {"type": "string", "minLength": 2, "maxLength": 40},
    "email": {"type": "string", "format": "email"},
    "age": {"type": "integer", "minimum": 0, "maximum": 150},
    "role": {"enum": ["admin", "member"]},
    "tags": {"type": "array", "items": {"type": "string", "pattern": "^[a-z]+$"}, "maxItems": 3, "uniqueItems": true},
    "address": {"type": "object", "required": ["zip"], "properties": {"zip": {"type": "string", "pattern": "^[0-9]{5}$"}}},
    "nickname": {"type": ["string", "null"]}
  }
}`

// Every failing field is reported where it is in the request, in a sentence
// that names the rule and never the value.
func TestEachFailingFieldIsNamedByWhereItIs(t *testing.T) {
	schema := mustCompile(t, userSchema)
	for _, check := range []struct {
		name, body, want string
	}{
		{"valid", `{"name":"Ada","email":"ada@example.com","age":36,"role":"admin","tags":["x","y"],"address":{"zip":"12345"},"nickname":null}`, ""},
		{"missing fields", `{}`, "body.name: is required | body.email: is required"},
		{"wrong types", `{"name":7,"email":"ada@example.com","age":"36"}`, "body.age: must be an integer, not a string | body.name: must be a string, not an integer"},
		{"a fraction for an integer", `{"name":"Ada","email":"ada@example.com","age":1.5}`, "body.age: must be an integer, not a number with a fraction"},
		{"bounds", `{"name":"A","email":"ada@example.com","age":151}`, "body.age: must be at most 150 | body.name: must be at least 2 characters"},
		{"format and enum", `{"name":"Ada","email":"not an address","role":"owner"}`, "body.email: must be a valid email | body.role: must be one of \"admin\", \"member\""},
		{"nested", `{"name":"Ada","email":"a@b.co","address":{"zip":"x1"},"tags":["ok","Bad","ok"]}`,
			"body.address.zip: does not match the pattern ^[0-9]{5}$ | body.tags: must not repeat an item: items 0 and 2 are the same | body.tags[1]: does not match the pattern ^[a-z]+$"},
		// A list over its count is not walked: its items could be many.
		{"too many items", `{"name":"Ada","email":"a@b.co","tags":["ok","Bad","ok","x"]}`, "body.tags: must hold at most 3 items"},
		{"unknown field", `{"name":"Ada","email":"a@b.co","admin":true}`, "body.admin: is not a field this endpoint accepts"},
		{"not an object", `[1]`, "body: must be an object, not an array"},
		{"no body", `null`, "body: must be an object, not null"},
	} {
		t.Run(check.name, func(t *testing.T) {
			got := locations(schema.Validate("body", decode(t, check.body)))
			if got != check.want {
				t.Errorf("Validate(%s)\n got  %s\n want %s", check.body, got, check.want)
			}
		})
	}
}

// A value the client sent is never quoted back: it may be a secret.
func TestAFailureDoesNotEchoTheValue(t *testing.T) {
	schema := mustCompile(t, `{"type":"object","properties":{"pin":{"type":"string","pattern":"^[0-9]{4}$"},"code":{"type":"integer"},"kind":{"const":"card"}}}`)
	got := locations(schema.Validate("body", decode(t, `{"pin":"hunter2-secret","code":"hunter2-secret","kind":"hunter2-secret"}`)))
	if strings.Contains(got, "hunter2") {
		t.Fatalf("failures quote the value: %s", got)
	}
	if !strings.Contains(got, `body.kind: must be "card"`) {
		t.Errorf("failures = %s, want the declared constant named", got)
	}
}

// The list of failures is bounded, however much is wrong.
func TestFailuresAreCapped(t *testing.T) {
	schema := mustCompile(t, `{"type":"array","items":{"type":"string"}}`)
	items := make([]any, 100)
	for index := range items {
		items[index] = float64(index)
	}
	if got := schema.Validate("body", items); len(got) != apischema.MaxErrors {
		t.Fatalf("len(failures) = %d, want %d", len(got), apischema.MaxErrors)
	}
}

// A schema is refused when it is compiled if it uses something this server
// would not enforce, so an endpoint never goes live half-checked.
func TestASchemaThisServerWouldNotEnforceIsRefused(t *testing.T) {
	for _, check := range []struct {
		name   string
		schema any
		says   string
	}{
		{"a misspelt type", `{"type":"strin"}`, `"strin" is not a JSON Schema type`},
		{"a reference", `{"$ref":"https://example.com/user.json"}`, "$ref: is not supported"},
		{"a combinator", `{"oneOf":[{"type":"string"}]}`, "oneOf: is not supported"},
		{"a nested unknown keyword", `{"type":"object","properties":{"a":{"type":"string","minLenght":1}}}`, "properties.a.minLenght: is not supported"},
		{"an unchecked format", `{"type":"string","format":"hostname"}`, "is not a format this server checks"},
		{"a bad pattern", `{"type":"string","pattern":"(?<=a)b"}`, "pattern: is not a regular expression"},
		{"a negative bound", `{"type":"string","minLength":-1}`, "minLength: is a whole number"},
		{"a zero multiple", `{"type":"number","multipleOf":0}`, "multipleOf: is greater than 0"},
		{"not JSON", `{"type":`, "not valid JSON"},
		{"not an object", `["string"]`, "a schema is a JSON object"},
		{"an expression", map[string]any{"mode": "expression", "value": "{{ $json.schema }}"}, "not an expression"},
		{"a required field that cannot be sent", `{"type":"object","additionalProperties":false,"properties":{"a":{}},"required":["b"]}`, `"b" is required but additionalProperties is false`},
		{"too deep", strings.Repeat(`{"type":"array","items":`, 20) + `{}` + strings.Repeat(`}`, 20), "nests deeper"},
		{"too long", `{"description":"` + strings.Repeat("x", apischema.MaxSchemaBytes) + `"}`, "longer than"},
		{"minimum over maximum", `{"type":"number","minimum":10,"maximum":1}`, "minimum: 10 and maximum 1 leave no number between them"},
		{"an empty open range", `{"type":"number","exclusiveMinimum":1,"maximum":1}`, "exclusiveMinimum: 1 and maximum 1 leave no number"},
		{"minLength over maxLength", `{"type":"string","minLength":5,"maxLength":1}`, "minLength: 5 is above maxLength 1"},
		{"minItems over maxItems", `{"type":"array","minItems":2,"maxItems":1}`, "minItems: 2 is above maxItems 1"},
		{"minProperties over maxProperties", `{"type":"object","minProperties":2,"maxProperties":1}`, "minProperties: 2 is above maxProperties 1"},
		{"an enum of another type", `{"type":"integer","enum":["x"]}`, "enum: holds no value the type accepts"},
		{"a const of another type", `{"type":"string","const":1}`, "const: is not a value the type accepts"},
		{"a nested impossible range", `{"type":"object","properties":{"n":{"type":"integer","minimum":10,"maximum":1}}}`, "properties.n.minimum"},
	} {
		t.Run(check.name, func(t *testing.T) {
			_, _, err := apischema.Cached(check.schema)
			if !errors.Is(err, apischema.ErrInvalidSchema) || !strings.Contains(err.Error(), check.says) {
				t.Fatalf("Cached() error = %v, want ErrInvalidSchema saying %q", err, check.says)
			}
		})
	}
}

// The edges of the ranges that still admit a value stay accepted. Beside
// TestASchemaThisServerWouldNotEnforceIsRefused, which only refuses.
func TestASchemaWhoseRangesAdmitAValueCompiles(t *testing.T) {
	for _, text := range []string{
		`{"type":"number","minimum":1,"maximum":1}`,
		`{"type":"string","minLength":1,"maxLength":1}`,
		`{"type":"integer","enum":[1,"none"]}`,
		`{"type":["string","null"],"enum":[null]}`,
		`{"enum":["x"]}`,
	} {
		mustCompile(t, text)
	}
}

// No schema at all is not an error: the endpoint simply checks nothing.
func TestAnAbsentSchemaChecksNothing(t *testing.T) {
	for _, raw := range []any{nil, "", "   ", map[string]any{}} {
		if _, ok, err := apischema.Cached(raw); ok || err != nil {
			t.Errorf("Cached(%#v) = ok %v, err %v; want no schema and no error", raw, ok, err)
		}
	}
	// A schema already decoded, as the editor may store it, compiles the same.
	schema, ok, err := apischema.Cached(map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "integer", "minimum": float64(1)}}})
	if err != nil || !ok {
		t.Fatalf("Cached(object) = %v, %v", ok, err)
	}
	if got := locations(schema.Validate("query", map[string]any{"n": float64(0)})); got != "query.n: must be at least 1" {
		t.Errorf("Validate = %s", got)
	}
}

// Text from a query string or a path converts to the declared types, and what
// does not convert stays text for Validate to refuse.
func TestQueryAndPathTextIsCoercedToTheDeclaredTypes(t *testing.T) {
	schema := mustCompile(t, `{"type":"object","properties":{
	  "limit":{"type":"integer","maximum":100},
	  "ratio":{"type":"number"},
	  "active":{"type":"boolean"},
	  "tag":{"type":"array","items":{"type":"integer"}},
	  "name":{"type":"string"}
	}}`)
	values := map[string]any{"limit": "42", "ratio": "0.5", "active": "TRUE", "tag": "7", "name": "007", "other": "x"}
	schema.Coerce(values)
	want := map[string]any{"limit": float64(42), "ratio": 0.5, "active": true, "tag": []any{float64(7)}, "name": "007", "other": "x"}
	if encoded, expected := mustJSON(t, values), mustJSON(t, want); encoded != expected {
		t.Fatalf("Coerce = %s, want %s", encoded, expected)
	}
	if failures := schema.Validate("query", values); len(failures) != 0 {
		t.Errorf("coerced values fail: %s", locations(failures))
	}

	bad := map[string]any{"limit": "lots", "active": "yes", "tag": []any{"1", "two"}}
	schema.Coerce(bad)
	got := locations(schema.Validate("query", bad))
	want2 := "query.active: must be a boolean, not a string | query.limit: must be an integer, not a string | query.tag[1]: must be an integer, not a string"
	if got != want2 {
		t.Errorf("Validate(bad)\n got  %s\n want %s", got, want2)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// Only plain decimal text converts. Anything a lenient parser would read
// differently from what the caller meant stays text and fails.
func TestOnlyPlainDecimalTextIsCoerced(t *testing.T) {
	schema := mustCompile(t, `{"type":"object","properties":{"id":{"type":"integer"},"ratio":{"type":"number"},"page":{"enum":[1,2,3]},"flag":{"enum":[true]}}}`)
	for text, want := range map[string]any{
		"42": float64(42), "-3": float64(-3), "0": float64(0), "9007199254740991": float64(9007199254740991),
		"9007199254740993": "9007199254740993", "0x10": "0x10", "1_000": "1_000", " 42 ": " 42 ", "+5": "+5",
		"1e3": "1e3", "1.0": "1.0", "007": "007", "": "",
	} {
		values := map[string]any{"id": text}
		schema.Coerce(values)
		if values["id"] != want {
			t.Errorf("integer %q coerced to %#v, want %#v", text, values["id"], want)
		}
	}
	for text, want := range map[string]any{"0.5": 0.5, "1e3": float64(1000), "-0": float64(0), "0x1p4": "0x1p4", "NaN": "NaN", "Inf": "Inf", "1e999": "1e999"} {
		values := map[string]any{"ratio": text}
		schema.Coerce(values)
		if got, ok := values["ratio"].(float64); ok && want == float64(0) && got == 0 {
			continue
		}
		if values["ratio"] != want {
			t.Errorf("number %q coerced to %#v, want %#v", text, values["ratio"], want)
		}
	}
	values := map[string]any{"page": "2", "flag": "true"}
	schema.Coerce(values)
	if values["page"] != float64(2) || values["flag"] != true {
		t.Errorf("an enum with no type did not convert its own values: %#v", values)
	}
	if failures := schema.Validate("query", values); len(failures) != 0 {
		t.Errorf("Validate = %s", locations(failures))
	}
	values = map[string]any{"page": "4"}
	schema.Coerce(values)
	if values["page"] != "4" {
		t.Errorf("an enum converted text that names none of its values: %#v", values["page"])
	}
}

// Integers are the ones a float64 holds exactly; past that a body's number
// may already have been rounded, so it does not pass as an integer.
func TestAnIntegerIsOneAFloatHoldsExactly(t *testing.T) {
	schema := mustCompile(t, `{"type":"integer"}`)
	for body, want := range map[string]string{
		`9007199254740991`:  "",
		`-9007199254740991`: "",
		`1.0`:               "",
		`9007199254740993`:  "body: must be an integer, not a number too large to hold exactly",
		`1e300`:             "body: must be an integer, not a number too large to hold exactly",
	} {
		if got := locations(schema.Validate("body", decode(t, body))); got != want {
			t.Errorf("Validate(%s) = %q, want %q", body, got, want)
		}
	}
}

// Numbers compare by value wherever values are compared.
func TestValuesCompareAsJSONSchemaSays(t *testing.T) {
	for _, check := range []struct{ schema, body, want string }{
		{`{"enum":[0]}`, `-0`, ""},
		{`{"const":1}`, `1.0`, ""},
		{`{"const":{"a":1,"b":[1,2]}}`, `{"b":[1.0,2],"a":1}`, ""},
		{`{"enum":["1"]}`, `1`, `body: must be one of "1"`},
		{`{"uniqueItems":true}`, `[1, 1.0]`, "body: must not repeat an item: items 0 and 1 are the same"},
		{`{"uniqueItems":true}`, `[{"a":1,"b":2},{"b":2,"a":1}]`, "body: must not repeat an item: items 0 and 1 are the same"},
		{`{"uniqueItems":true}`, `[1, "1", true, null, [1], {"1":1}]`, ""},
		{`{"multipleOf":0.1}`, `0.3`, ""},
		{`{"multipleOf":0.01}`, `19.99`, ""},
		{`{"multipleOf":1}`, `1.0000000001`, "body: must be a multiple of 1"},
		{`{"multipleOf":3}`, `1e17`, "body: must be a multiple of 3"},
		{`{"multipleOf":1e-300}`, `1e300`, "body: must be a multiple of 1e-300"},
	} {
		got := locations(mustCompile(t, check.schema).Validate("body", decode(t, check.body)))
		if got != check.want {
			t.Errorf("%s against %s = %q, want %q", check.body, check.schema, got, check.want)
		}
	}
	if _, _, err := apischema.Cached(`{"enum":[1e400]}`); !errors.Is(err, apischema.ErrInvalidSchema) {
		t.Errorf("a schema number out of range compiled: %v", err)
	}
}

// What a request costs to check grows with its size, not its square, and a
// pattern costs a bounded amount per character.
func TestCheckingARequestCostsItsSize(t *testing.T) {
	items := make([]any, 200_000)
	for index := range items {
		items[index] = float64(index)
	}
	big := strings.Repeat("a", 1<<20)
	for _, check := range []struct {
		name, schema string
		value        any
		want         string
	}{
		{"distinct items", `{"type":"array","uniqueItems":true}`, items, ""},
		{"an enum per item", `{"type":"array","items":{"enum":[` + strings.TrimSuffix(strings.Repeat("1,", 2000), ",") + `]}}`, items[:20_000], "body[0]: must be one of"},
		{"over maxItems", `{"type":"array","maxItems":3,"uniqueItems":true,"items":{"type":"string"}}`, items, "body: must hold at most 3 items"},
		{"over maxLength", `{"type":"string","maxLength":10,"pattern":"^[a-z]+x$"}`, big, "body: must be at most 10 characters"},
		{"too long for a pattern", `{"type":"string","pattern":"^[a-z]+x$"}`, big, "body: is too long to check (over 10000 bytes)"},
		{"too long for a format", `{"type":"string","format":"email"}`, big, "body: is too long to check"},
	} {
		t.Run(check.name, func(t *testing.T) {
			started := time.Now()
			got := locations(mustCompile(t, check.schema).Validate("body", check.value))
			if !strings.HasPrefix(got, check.want) || (check.want == "" && got != "") {
				t.Errorf("Validate = %.200s, want %q", got, check.want)
			}
			if elapsed := time.Since(started); elapsed > 2*time.Second {
				t.Errorf("checking took %v", elapsed)
			}
		})
	}
	for _, pattern := range []string{`[a-z]{1000}x`, `\\pL{1000}$`, `(a|b|c|d){400}`} {
		if _, _, err := apischema.Cached(`{"type":"string","pattern":"` + pattern + `"}`); err == nil || !strings.Contains(err.Error(), "too large to run") {
			t.Errorf("pattern %s compiled: %v", pattern, err)
		}
	}
}

// A field name the caller made up is cut short where it is reported.
func TestAnUnknownFieldNameIsCutShort(t *testing.T) {
	schema := mustCompile(t, `{"type":"object","additionalProperties":false}`)
	name := strings.Repeat("é", 100)
	got := schema.Validate("body", map[string]any{name: 1})
	if len(got) != 1 || len(got[0].Location) > len("body.")+64+len("…") || !strings.HasSuffix(got[0].Location, "…") {
		t.Fatalf("location = %q", got)
	}
	if !utf8.ValidString(got[0].Location) {
		t.Fatalf("location cut inside a character: %q", got[0].Location)
	}
}

// Compiles are shared safely between concurrent requests.
func TestCachedIsSafeToShare(t *testing.T) {
	var group sync.WaitGroup
	for worker := range 16 {
		group.Add(1)
		go func() {
			defer group.Done()
			for round := range 200 {
				text := `{"type":"object","properties":{"n":{"type":"integer","maximum":` + strconv.Itoa((worker*200+round)%700) + `}}}`
				schema, ok, err := apischema.Cached(text)
				if err != nil || !ok {
					t.Errorf("Cached: %v %v", ok, err)
					return
				}
				schema.Validate("query", map[string]any{"n": float64(1)})
			}
		}()
	}
	group.Wait()
}

// A file is a string of format binary, and an object to a schema that looks at
// what the workflow is told of it.
func TestAFileIsCheckedWithoutItsContents(t *testing.T) {
	t.Parallel()
	photo := apischema.File{Size: 2048, Fields: map[string]any{"fileName": "p.png", "mimeType": "image/png", "fileSize": float64(2048)}}
	for _, test := range []struct {
		name, schema string
		value        any
		want         string
	}{
		{"a file", `{"type":"string","format":"binary"}`, photo, ""},
		{"within its size", `{"type":"string","format":"binary","minLength":1,"maxLength":2048}`, photo, ""},
		{"too large", `{"type":"string","format":"binary","maxLength":2047}`, photo, "must be at most 2047 bytes"},
		{"too small", `{"type":"string","format":"binary","minLength":2049}`, photo, "must be at least 2049 bytes"},
		{"text for a file", `{"type":"string","format":"binary"}`, "p.png", "must be a file"},
		{"an object for a file", `{"type":"string","format":"binary"}`, map[string]any{"fileName": "p.png"}, "must be a file"},
		{"null for one that may be missing", `{"type":["string","null"],"format":"binary"}`, nil, ""},
		{"null for one that may not", `{"type":"string","format":"binary"}`, nil, "must be a file"},
		{"a file for text", `{"type":"string"}`, photo, "must be a string, not a file"},
		{"a file for anything", `{}`, photo, ""},
		{"a type it may be", `{"type":"object","properties":{"mimeType":{"enum":["image/png","image/jpeg"]}}}`, photo, ""},
		{"a type it may not", `{"type":"object","properties":{"mimeType":{"const":"application/pdf"}}}`, photo, `must be "application/pdf"`},
		{"a list of files", `{"type":"array","uniqueItems":true,"items":{"type":"string","format":"binary"}}`, []any{photo, apischema.File{Size: 1, Fields: map[string]any{"fileName": "q"}}}, ""},
	} {
		document, _, err := apischema.Decode(test.schema)
		if err != nil {
			t.Fatal(err)
		}
		schema, err := apischema.Compile(document)
		if err != nil {
			t.Fatalf("%s: Compile() error = %v", test.name, err)
		}
		got := ""
		if failures := schema.Validate("body", test.value); len(failures) > 0 {
			got = failures[0].Message
		}
		if got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
	// What would not be checked is refused where the schema is written.
	for _, schema := range []string{
		`{"type":"object","format":"binary"}`, `{"format":"binary"}`,
		`{"type":"string","format":"binary","pattern":"^%PDF"}`, `{"type":"string","format":"binary","enum":["a"]}`,
	} {
		document, _, _ := apischema.Decode(schema)
		if _, err := apischema.Compile(document); err == nil {
			t.Errorf("%s compiles", schema)
		}
	}
}

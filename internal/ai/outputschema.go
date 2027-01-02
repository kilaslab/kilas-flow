package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// FormatFinalJSONResponse is the synthetic tool a structured output parser
// offers the model. The name is part of the contract with the model, not an
// implementation detail: imported prompts were tuned against it, and a
// different name changes model behaviour on prompts customers already have.
const FormatFinalJSONResponse = "format_final_json_response"

// DefaultOutputMaxRetries bounds how many times a model response that fails
// schema validation is retried before the run fails diagnosably.
const DefaultOutputMaxRetries = 2

// FormatInstructions states a schema to the model in words.
//
// A chain with a parser has to ask for the shape up front. Validating a
// free-text answer and then describing the failure one error at a time spends
// the retry budget on a guess the model had no way to make, which on a small
// local model is a run that always fails.
func FormatInstructions(schema map[string]any) string {
	encoded, err := json.Marshal(schema)
	if err != nil {
		return "Reply with a single JSON object, and nothing else."
	}
	kind := "object"
	if schema["type"] == "array" {
		// Asked for an object, a model puts the list in one.
		kind = "array"
	}
	return "Reply with a single JSON " + kind + " that matches this JSON Schema exactly. " +
		"Use every required property, use no property the schema does not declare, " +
		"and write no prose and no code fences around the " + kind + ".\n" + string(encoded)
}

// wrappedOutputKey is the one argument of the format tool when the answer's own
// schema cannot be a tool's parameters.
const wrappedOutputKey = "output"

// toolPropertyName is what a provider takes as the name of a tool's argument:
// Anthropic refuses the whole request over any other.
var toolPropertyName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// formatToolParameters is an output schema as the format tool's parameters.
//
// Every provider takes an object there and nothing else: OpenAI refuses the
// request over a list, or over an object that is one of several. Such a schema
// goes one level down, as the tool's only argument.
func formatToolParameters(schema map[string]any) map[string]any {
	if isToolSchema(schema) {
		return schema
	}
	parameters := map[string]any{
		"type": "object", "properties": map[string]any{wrappedOutputKey: schema}, "required": []string{wrappedOutputKey},
	}
	for _, keyword := range []string{"$defs", "definitions"} {
		// A $ref counts from the top of the document.
		if shared, present := schema[keyword]; present {
			parameters[keyword] = shared
		}
	}
	return parameters
}

// isToolSchema reports whether a schema can be a tool's parameters as it is.
func isToolSchema(schema map[string]any) bool {
	if schema["type"] != "object" {
		return false
	}
	for _, keyword := range []string{"anyOf", "oneOf", "allOf", "enum", "not"} {
		if _, present := schema[keyword]; present {
			return false
		}
	}
	properties, _ := schema["properties"].(map[string]any)
	for name := range properties {
		if !toolPropertyName.MatchString(name) {
			return false
		}
	}
	return true
}

// wrappedOutput is the answer in the format tool's one argument, when that is how
// the tool asked for it. It comes before the check of the whole: a schema without
// required properties takes the wrapper for an answer too, and the next step
// would find the fields one level down.
func wrappedOutput(schema map[string]any, value any) (any, bool) {
	object, isObject := value.(map[string]any)
	inner, present := object[wrappedOutputKey]
	if !isObject || !present || len(object) != 1 || isToolSchema(schema) {
		return nil, false
	}
	return inner, ValidateValue(schema, inner, "output") == nil
}

// validOutput checks an answer against its schema and returns it. An answer
// that is right but sits alone under "output" is taken out of it: that is how
// the format tool may ask for it, and how n8n's parser words its schema, so a
// prompt written there asks for it too.
func validOutput(schema map[string]any, value any) (any, error) {
	err := ValidateValue(schema, value, "output")
	if err == nil {
		return value, nil
	}
	if object, isObject := value.(map[string]any); isObject && len(object) == 1 {
		if inner, present := object[wrappedOutputKey]; present {
			innerErr := ValidateValue(schema, inner, "output")
			if innerErr == nil {
				return inner, nil
			}
			if properties, _ := schema["properties"].(map[string]any); properties[wrappedOutputKey] == nil {
				err = innerErr
			}
		}
	}
	return nil, err
}

// Output parser parameter keys, shared by the node definition, its
// validator, and the agent and chain executors that consume the descriptor.
const (
	OutputParserSchemaTypeKey = "schemaType"
	OutputParserSchemaKey     = "jsonSchema"
	OutputParserExampleKey    = "exampleJson"
	OutputParserRetriesKey    = "maxRetries"
)

// Output parser schema sources.
const (
	OutputSchemaJSONSchema = "jsonSchema"
	OutputSchemaExample    = "exampleJson"
	// OutputSchemaItemList describes one item of a list: the schema the model
	// is shown is the item's, and the schema its answer is held to wraps it in
	// an array. That is n8n's Item List Output Parser — a parser whose answer
	// is a list of homogeneous items — as a third source on the one parser
	// node rather than a node of its own.
	OutputSchemaItemList = "itemList"
)

// ParseOutputSchema reads a parser descriptor's output shape. The shape is
// either a JSON Schema or an example JSON document it is inferred from, and
// an invalid schema fails validation naming the offending path. It also
// returns the bounded retry count, defaulting when unset.
func ParseOutputSchema(parameters map[string]any) (schema map[string]any, maxRetries int, err error) {
	return parseOutputSchema(parameters, true)
}

// ParseSavedOutputSchema reads the schema of a version that may have been
// active before references and impossible ranges were refused. The model reads
// the whole schema and answers it, so such a version goes on.
func ParseSavedOutputSchema(parameters map[string]any) (schema map[string]any, maxRetries int, err error) {
	return parseOutputSchema(parameters, false)
}

func parseOutputSchema(parameters map[string]any, fresh bool) (schema map[string]any, maxRetries int, err error) {
	source, _ := parameters[OutputParserSchemaTypeKey].(string)
	if source == "" {
		source = OutputSchemaJSONSchema
	}
	switch source {
	case OutputSchemaJSONSchema:
		var present bool
		schema, present, err = readJSONSchema(parameters, OutputParserSchemaKey, fresh)
		if err != nil {
			return nil, 0, err
		}
		if !present {
			return nil, 0, fmt.Errorf("jsonSchema is required when the schema type is JSON Schema")
		}
	case OutputSchemaExample:
		var present bool
		schema, present, err = ReadExampleSchema(parameters, OutputParserExampleKey)
		if err != nil {
			return nil, 0, err
		}
		if !present {
			return nil, 0, fmt.Errorf("exampleJson is required when the schema type is example JSON")
		}
	case OutputSchemaItemList:
		// Either field may describe the item; both are read so an import
		// carrying either spelling finds its item shape honoured.
		itemSchema, present, err := readJSONSchema(parameters, OutputParserSchemaKey, fresh)
		if err == nil && !present {
			itemSchema, present, err = ReadExampleSchema(parameters, OutputParserExampleKey)
		}
		if err != nil {
			return nil, 0, err
		}
		if !present {
			return nil, 0, fmt.Errorf("jsonSchema or exampleJson is required when the schema type is item list")
		}
		schema = map[string]any{"type": "array", "items": itemSchema}
	default:
		return nil, 0, fmt.Errorf("schemaType must be %q, %q, or %q",
			OutputSchemaJSONSchema, OutputSchemaExample, OutputSchemaItemList)
	}
	maxRetries = DefaultOutputMaxRetries
	// An explicit zero disables retries; an absent value takes the default.
	if raw, present := parameters[OutputParserRetriesKey]; present && raw != nil {
		number, ok := raw.(float64)
		if !ok || number != float64(int(number)) || number < 0 {
			return nil, 0, fmt.Errorf("maxRetries must be a whole number of zero or more")
		}
		maxRetries = int(number)
	}
	return schema, maxRetries, nil
}

// ReadJSONSchema reads the schema document a node keeps under key and checks the
// shape this package validates against, naming the offending path. A field that
// is absent or blank is reported as not present.
func ReadJSONSchema(parameters map[string]any, key string) (schema map[string]any, present bool, err error) {
	return readJSONSchema(parameters, key, true)
}

// readJSONSchema is ReadJSONSchema, where fresh is as in checkSchemaShape.
func readJSONSchema(parameters map[string]any, key string, fresh bool) (schema map[string]any, present bool, err error) {
	text, present, err := schemaField(parameters, key)
	if err != nil || !present {
		return nil, false, err
	}
	if err := json.Unmarshal([]byte(text), &schema); err != nil {
		return nil, false, invalidJSON(key, text, err)
	}
	if err := checkSchemaShape(schema, key, fresh); err != nil {
		return nil, false, err
	}
	return schema, true, nil
}

// ReadExampleSchema reads the example document a node keeps under key as the
// schema inferred from it.
func ReadExampleSchema(parameters map[string]any, key string) (schema map[string]any, present bool, err error) {
	text, present, err := schemaField(parameters, key)
	if err != nil || !present {
		return nil, false, err
	}
	var example any
	if err := json.Unmarshal([]byte(text), &example); err != nil {
		return nil, false, invalidJSON(key, text, err)
	}
	return inferJSONSchema(example), true, nil
}

// invalidJSON says which field does not parse, and on which of its lines.
func invalidJSON(key, text string, err error) error {
	var wrongType *json.UnmarshalTypeError
	if errors.As(err, &wrongType) {
		return fmt.Errorf("%s must be a JSON Schema object, and it is a JSON %s", key, wrongType.Value)
	}
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) || !strings.Contains(strings.TrimSpace(text), "\n") {
		return fmt.Errorf("%s is not valid JSON: %w", key, err)
	}
	read := text[:min(int(syntax.Offset), len(text))]
	return fmt.Errorf("%s is not valid JSON: %w (line %d)", key, err, strings.Count(read, "\n")+1)
}

// SchemaReference is the first $ref a schema holds, or nothing. This package
// does not follow one, so what it stands for would go unchecked.
func SchemaReference(schema any) string {
	switch typed := schema.(type) {
	case map[string]any:
		if reference, isText := typed["$ref"].(string); isText {
			return reference
		}
		for _, key := range sortedKeys(typed) {
			switch key {
			case "enum", "const", "default", "example", "examples":
				// Values, in which $ref is a word like any other.
				continue
			}
			if reference := SchemaReference(typed[key]); reference != "" {
				return reference
			}
		}
	case []any:
		for _, member := range typed {
			if reference := SchemaReference(member); reference != "" {
				return reference
			}
		}
	}
	return ""
}

// schemaText reads a schema or example value as text. An imported node may
// carry the decoded object rather than the source string; re-marshalling
// accepts both without a translation table.
// schemaField reads one of the parser's schema parameters as text. A field
// that is absent or blank is reported as not present, and the caller names it
// as required. A field that is present but cannot be encoded as JSON is an
// error naming the field, so the author is told what is wrong with the value
// they gave rather than that they gave none.
func schemaField(parameters map[string]any, key string) (text string, present bool, err error) {
	value := parameters[key]
	if value == nil {
		return "", false, nil
	}
	text, err = schemaText(value)
	if err != nil {
		return "", false, fmt.Errorf("%s cannot be read: %w", key, err)
	}
	return text, strings.TrimSpace(text) != "", nil
}

func schemaText(value any) (string, error) {
	if text, ok := value.(string); ok {
		return text, nil
	}
	if value == nil {
		return "", fmt.Errorf("a value is required")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode value: %w", err)
	}
	return string(encoded), nil
}

// checkSchemaShape enforces the shape of every keyword the validator below
// reads, naming the offending path. A keyword it would misread is refused at
// save, because a constraint that silently stops applying is how an
// out-of-range answer passes as success. A reference is refused for the same
// reason: what it points at would constrain nothing. So are bounds and values
// that no answer can meet, which would spend every retry and then fail the run.
// Keywords it does not read (format, descriptions) are ignored rather than
// refused: a schema authored for a fuller validator still constrains what this
// one checks.
//
// The references and what no answer can meet are refused in a fresh schema
// only: see ParseSavedOutputSchema.
func checkSchemaShape(schema map[string]any, path string, fresh bool) error {
	for _, keyword := range []string{"$ref", "$dynamicRef", "$recursiveRef"} {
		if _, present := schema[keyword]; present && fresh {
			return fmt.Errorf("%s.%s: is not supported in an output schema; write the referenced schema in its place", path, keyword)
		}
	}
	if schemaType, present := schema["type"]; present {
		if _, err := schemaTypes(schemaType); err != nil {
			return fmt.Errorf("%s.type %s", path, err)
		}
	}
	if err := checkSubschemaMap(schema, "properties", path, fresh); err != nil {
		return err
	}
	if err := checkSubschemaMap(schema, "patternProperties", path, fresh); err != nil {
		return err
	}
	if patterns, ok := schema["patternProperties"].(map[string]any); ok {
		for _, pattern := range sortedKeys(patterns) {
			if _, err := compilePattern(pattern); err != nil {
				return fmt.Errorf("%s.patternProperties key %q is not a valid regular expression: %w", path, pattern, err)
			}
		}
	}
	if additional, present := schema["additionalProperties"]; present {
		switch typed := additional.(type) {
		case bool:
		case map[string]any:
			if err := checkSchemaShape(typed, path+".additionalProperties", fresh); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s.additionalProperties must be a boolean or an object", path)
		}
	}
	if required, present := schema["required"]; present {
		names, ok := required.([]any)
		if !ok {
			return fmt.Errorf("%s.required must be an array of strings", path)
		}
		for index, name := range names {
			if _, ok := name.(string); !ok {
				return fmt.Errorf("%s.required[%d] must be a string", path, index)
			}
		}
	}
	for _, keyword := range []string{"items", "not"} {
		if member, present := schema[keyword]; present {
			memberSchema, ok := member.(map[string]any)
			if !ok {
				return fmt.Errorf("%s.%s must be an object", path, keyword)
			}
			if err := checkSchemaShape(memberSchema, path+"."+keyword, fresh); err != nil {
				return err
			}
		}
	}
	for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
		members, present := schema[keyword]
		if !present {
			continue
		}
		alternatives, ok := members.([]any)
		if !ok || len(alternatives) == 0 {
			return fmt.Errorf("%s.%s must be a non-empty array of schemas", path, keyword)
		}
		for index, member := range alternatives {
			memberPath := fmt.Sprintf("%s.%s[%d]", path, keyword, index)
			memberSchema, ok := member.(map[string]any)
			if !ok {
				return fmt.Errorf("%s must be an object", memberPath)
			}
			if err := checkSchemaShape(memberSchema, memberPath, fresh); err != nil {
				return err
			}
		}
	}
	if enum, present := schema["enum"]; present {
		if _, ok := enum.([]any); !ok {
			return fmt.Errorf("%s.enum must be an array", path)
		}
	}
	for _, keyword := range []string{"minimum", "maximum"} {
		if bound, present := schema[keyword]; present {
			if _, ok := bound.(float64); !ok {
				return fmt.Errorf("%s.%s must be a number", path, keyword)
			}
		}
	}
	// Draft 4 wrote the exclusive bounds as booleans beside minimum and
	// maximum; later drafts write them as numbers. Both are in the wild.
	for _, keyword := range []string{"exclusiveMinimum", "exclusiveMaximum"} {
		if bound, present := schema[keyword]; present {
			switch bound.(type) {
			case float64, bool:
			default:
				return fmt.Errorf("%s.%s must be a number", path, keyword)
			}
		}
	}
	if step, present := schema["multipleOf"]; present {
		if number, ok := step.(float64); !ok || number <= 0 {
			return fmt.Errorf("%s.multipleOf must be a number greater than zero", path)
		}
	}
	for _, keyword := range []string{"minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties"} {
		if bound, present := schema[keyword]; present {
			if number, ok := bound.(float64); !ok || number < 0 || number != float64(int64(number)) {
				return fmt.Errorf("%s.%s must be a whole number of zero or more", path, keyword)
			}
		}
	}
	if pattern, present := schema["pattern"]; present {
		text, ok := pattern.(string)
		if !ok {
			return fmt.Errorf("%s.pattern must be a string", path)
		}
		if _, err := compilePattern(text); err != nil {
			return fmt.Errorf("%s.pattern is not a valid regular expression: %w", path, err)
		}
	}
	for _, keyword := range []string{"uniqueItems", "nullable"} {
		if flag, present := schema[keyword]; present {
			if _, ok := flag.(bool); !ok {
				return fmt.Errorf("%s.%s must be a boolean", path, keyword)
			}
		}
	}
	if !fresh {
		return nil
	}
	return checkSatisfiable(schema, path)
}

// checkSatisfiable refuses keywords of one schema that no value can meet
// together. It reads a schema whose keywords already have the right shape.
func checkSatisfiable(schema map[string]any, path string) error {
	for _, pair := range [][2]string{{"minLength", "maxLength"}, {"minItems", "maxItems"}, {"minProperties", "maxProperties"}} {
		low, hasLow := schema[pair[0]].(float64)
		high, hasHigh := schema[pair[1]].(float64)
		if hasLow && hasHigh && low > high {
			return fmt.Errorf("%s.%s %v is above %s %v, so no value can match", path, pair[0], low, pair[1], high)
		}
	}
	for _, low := range []string{"minimum", "exclusiveMinimum"} {
		floor, hasFloor := schema[low].(float64)
		for _, high := range []string{"maximum", "exclusiveMaximum"} {
			roof, hasRoof := schema[high].(float64)
			if !hasFloor || !hasRoof {
				continue
			}
			// Draft 4 writes an exclusive bound as a boolean beside it.
			open := low == "exclusiveMinimum" || schema["exclusiveMinimum"] == true ||
				high == "exclusiveMaximum" || schema["exclusiveMaximum"] == true
			if floor > roof || open && floor == roof {
				return fmt.Errorf("%s.%s %v and %s %v leave no number between them", path, low, floor, high, roof)
			}
		}
	}
	var names []string
	if declared, present := schema["type"]; present {
		names, _ = schemaTypes(declared)
		if schema["nullable"] == true {
			names = append(names, "null")
		}
	}
	fits := func(value any) bool { return len(names) == 0 || matchesAnyType(names, value) }
	if options, present := schema["enum"].([]any); present && !slices.ContainsFunc(options, fits) {
		return fmt.Errorf("%s.enum holds no value the schema's type accepts", path)
	}
	if constant, present := schema["const"]; present && !fits(constant) {
		return fmt.Errorf("%s.const is not a value the schema's type accepts", path)
	}
	return nil
}

// checkSubschemaMap checks a keyword whose value maps names to schemas.
func checkSubschemaMap(schema map[string]any, keyword, path string, fresh bool) error {
	value, present := schema[keyword]
	if !present {
		return nil
	}
	members, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("%s.%s must be an object", path, keyword)
	}
	for _, name := range sortedKeys(members) {
		// People write {"name": "string"}, and {"name": "the customer's name"},
		// where a schema has {"type": "string"}. Neither is a schema, and what
		// either means is plain.
		if written, isText := members[name].(string); isText && strings.TrimSpace(written) != "" {
			members[name] = map[string]any{"description": written}
			if _, err := schemaTypes(written); err == nil {
				members[name] = map[string]any{"type": written}
			}
		}
		member, ok := members[name].(map[string]any)
		if !ok {
			return fmt.Errorf("%s.%s.%s must be an object", path, keyword, name)
		}
		if err := checkSchemaShape(member, path+"."+keyword+"."+name, fresh); err != nil {
			return err
		}
	}
	return nil
}

// schemaTypes reads a type keyword: one type name, or a list of them, which
// is how JSON Schema spells a nullable field (["string", "null"]).
func schemaTypes(value any) ([]string, error) {
	var names []string
	switch typed := value.(type) {
	case string:
		names = []string{typed}
	case []any:
		if len(typed) == 0 {
			return nil, fmt.Errorf("must name at least one type")
		}
		for _, member := range typed {
			name, ok := member.(string)
			if !ok {
				return nil, fmt.Errorf("must be a type name or an array of type names")
			}
			names = append(names, name)
		}
	case []string:
		names = typed
	default:
		return nil, fmt.Errorf("must be a type name or an array of type names")
	}
	for _, name := range names {
		switch name {
		case "object", "array", "string", "number", "integer", "boolean", "null":
		default:
			return nil, fmt.Errorf("%q is not a known JSON type", name)
		}
	}
	return names, nil
}

// patterns caches compiled pattern keywords: a schema is validated once per
// model answer, and recompiling the same expression for every answer is
// waste.
//
// It starts over once it holds mostPatterns, as an expression can make a new one each time.
var (
	patterns sync.Map
	kept     atomic.Int32
)

const mostPatterns = 200

// compilePattern compiles a pattern keyword. Go's RE2 syntax covers the
// patterns schemas actually carry (anchors, classes, repetition); one that
// needs lookaround is refused at save rather than silently unenforced.
func compilePattern(pattern string) (*regexp.Regexp, error) {
	if cached, found := patterns.Load(pattern); found {
		return cached.(*regexp.Regexp), nil
	}
	compiled, err := expression.CompilePattern(pattern)
	if err != nil {
		return nil, err
	}
	if kept.Add(1) > mostPatterns {
		patterns.Clear()
		kept.Store(1)
	}
	patterns.Store(pattern, compiled)
	return compiled, nil
}

// inferJSONSchema derives a schema from an example document: objects
// constrain their observed properties, arrays their first element, and
// scalars their own type. A null says nothing about the type, so it takes any
// value.
func inferJSONSchema(example any) map[string]any {
	switch typed := example.(type) {
	case map[string]any:
		names := make([]string, 0, len(typed))
		for name := range typed {
			names = append(names, name)
		}
		sort.Strings(names)
		properties := make(map[string]any, len(typed))
		required := make([]string, 0, len(typed))
		for _, name := range names {
			properties[name] = inferJSONSchema(typed[name])
			required = append(required, name)
		}
		return map[string]any{"type": "object", "properties": properties, "required": required}
	case []any:
		items := map[string]any{}
		if len(typed) > 0 {
			items = inferJSONSchema(typed[0])
		}
		return map[string]any{"type": "array", "items": items}
	case string:
		return map[string]any{"type": "string"}
	case bool:
		return map[string]any{"type": "boolean"}
	case float64:
		// A whole number in an example says that a number belongs there, not that
		// 10.5 would be wrong.
		return map[string]any{"type": "number"}
	default:
		return map[string]any{}
	}
}

// ParseAndValidateOutput parses a model response against a schema. Fenced
// code blocks unwrap first, because a model that forgot the tool wrapper
// usually still answered in JSON. The error carries both the validation
// failure and the raw text, so the failure is diagnosable.
func ParseAndValidateOutput(schema map[string]any, raw string) (any, error) {
	text := unwrapCodeFence(raw)
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		fenced, found := fencedJSON(raw)
		if !found {
			return nil, fmt.Errorf("output is not valid JSON: %w; raw output: %s", err, raw)
		}
		value = fenced
	}
	value, err := validOutput(schema, value)
	if err != nil {
		return nil, fmt.Errorf("%w; raw output: %s", err, raw)
	}
	return value, nil
}

// unwrapCodeFence removes one surrounding ``` fence, with or without a
// language tag, so ```json … ``` still parses.
func unwrapCodeFence(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) < 2 {
		return trimmed
	}
	lines = lines[1:]
	if last := strings.TrimSpace(lines[len(lines)-1]); last == "```" {
		lines = lines[:len(lines)-1]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// fencedJSON is the first JSON value that a fence inside raw holds and nothing
// else: a model often says a word before or after the block, or writes the
// block on one line.
func fencedJSON(raw string) (any, bool) {
	// More fences than this is a document about code, not an answer.
	for range 20 {
		_, rest, found := strings.Cut(raw, "```")
		if !found {
			return nil, false
		}
		raw = rest
		rest = strings.TrimLeftFunc(rest, func(character rune) bool {
			return unicode.IsLetter(character) || unicode.IsDigit(character)
		})
		decoder := json.NewDecoder(strings.NewReader(rest))
		var value any
		if decoder.Decode(&value) != nil {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(rest[decoder.InputOffset():]), "```") {
			return value, true
		}
	}
	return nil, false
}

// ValidateValue checks a decoded value against a schema, naming the
// offending path. It enforces the keywords a structured output schema
// carries: type (one name or a nullable list), enum, const, the numeric
// ranges, string length and pattern, array and object bounds, required,
// properties, additionalProperties, and allOf/anyOf/oneOf/not. It ignores
// the rest ($ref, which an authored schema is refused for, and format).
//
// Every violation is reported, not just the first, so one repair turn can
// fix them all instead of spending a retry per mistake. Past maxViolations the
// rest are counted: a list with thousands of bad members would otherwise be
// answered with a message many times its size.
//
// The schema may be one a tool wrote in Go as well as one decoded from JSON, so
// it means here exactly what its published JSON says.
func ValidateValue(schema map[string]any, value any, path string) error {
	violations := schemaViolations(decodedSchema(schema), value, path)
	if len(violations) == 0 {
		return nil
	}
	if rest := len(violations) - maxViolations; rest > 0 {
		violations = append(violations[:maxViolations:maxViolations], fmt.Sprintf("and %d more", rest))
	}
	return errors.New(strings.Join(violations, "; "))
}

// maxViolations is how many violations one error spells out.
const maxViolations = 50

// decodedSchema is a schema in the types encoding/json decodes into, which are
// the ones the checks read. A tool declares its own schema as a Go literal, and
// an enum written as []string refused every value; a bound written as an int
// would have been skipped. A schema that is already decoded, which is every one
// a workflow author wrote, is returned as it is.
func decodedSchema(schema map[string]any) map[string]any {
	if isDecoded(schema) {
		return schema
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		// A schema that does not encode cannot have been published either.
		return schema
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return schema
	}
	return decoded
}

// isDecoded reports a value made only of the types encoding/json decodes into.
func isDecoded(value any) bool {
	switch typed := value.(type) {
	case nil, bool, float64, string:
		return true
	case []any:
		for _, member := range typed {
			if !isDecoded(member) {
				return false
			}
		}
		return true
	case map[string]any:
		for _, member := range typed {
			if !isDecoded(member) {
				return false
			}
		}
		return true
	}
	return false
}

// schemaViolations lists every way value breaks schema, each prefixed with
// the path it occurs at.
func schemaViolations(schema map[string]any, value any, path string) []string {
	if len(schema) == 0 {
		return nil
	}
	// OpenAPI's nullable: true, which tool-schema authors carry over, admits
	// null whatever else the schema says.
	if nullable, _ := schema["nullable"].(bool); nullable && value == nil {
		return nil
	}
	var violations []string
	report := func(format string, args ...any) {
		violations = append(violations, path+": "+fmt.Sprintf(format, args...))
	}
	if schemaType, present := schema["type"]; present {
		names, _ := schemaTypes(schemaType)
		if len(names) > 0 && !matchesAnyType(names, value) {
			// Every other keyword constrains a value of the right type, so a
			// wrong type is the one thing worth saying about this value.
			report("want %s, got %s", strings.Join(names, " or "), jsonTypeName(value))
			return violations
		}
	}
	if allowed, present := schema["enum"]; present {
		options, _ := allowed.([]any)
		matched := false
		for _, option := range options {
			if jsonEqual(option, value) {
				matched = true
				break
			}
		}
		if !matched {
			report("value %s is not one of the allowed options %s", jsonText(value), optionsText(options))
		}
	}
	if constant, present := schema["const"]; present && !jsonEqual(constant, value) {
		report("value %s is not the required value %s", jsonText(value), jsonText(constant))
	}
	switch typed := value.(type) {
	case float64:
		violations = append(violations, numberViolations(schema, typed, path)...)
	case string:
		violations = append(violations, stringViolations(schema, typed, path)...)
	case []any:
		violations = append(violations, arrayViolations(schema, typed, path)...)
	case map[string]any:
		violations = append(violations, objectViolations(schema, typed, path)...)
	}
	return append(violations, combinatorViolations(schema, value, path)...)
}

func matchesAnyType(names []string, value any) bool {
	for _, name := range names {
		if matchesType(name, value) {
			return true
		}
	}
	return false
}

func matchesType(name string, value any) bool {
	switch name {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "integer":
		number, ok := value.(float64)
		return ok && number == math.Trunc(number)
	case "number":
		_, ok := value.(float64)
		return ok
	case "null":
		return value == nil
	}
	return true
}

func numberViolations(schema map[string]any, number float64, path string) []string {
	var violations []string
	report := func(format string, args ...any) {
		violations = append(violations, path+": "+fmt.Sprintf(format, args...))
	}
	minimum, hasMinimum := schema["minimum"].(float64)
	maximum, hasMaximum := schema["maximum"].(float64)
	// Draft 4's boolean exclusive bounds turn minimum and maximum exclusive.
	exclusiveFloor, _ := schema["exclusiveMinimum"].(bool)
	exclusiveRoof, _ := schema["exclusiveMaximum"].(bool)
	switch {
	case hasMinimum && exclusiveFloor && number <= minimum:
		report("%v must be greater than %v", number, minimum)
	case hasMinimum && number < minimum:
		report("%v is less than the minimum %v", number, minimum)
	}
	switch {
	case hasMaximum && exclusiveRoof && number >= maximum:
		report("%v must be less than %v", number, maximum)
	case hasMaximum && number > maximum:
		report("%v is greater than the maximum %v", number, maximum)
	}
	if floor, ok := schema["exclusiveMinimum"].(float64); ok && number <= floor {
		report("%v must be greater than %v (exclusiveMinimum)", number, floor)
	}
	if roof, ok := schema["exclusiveMaximum"].(float64); ok && number >= roof {
		report("%v must be less than %v (exclusiveMaximum)", number, roof)
	}
	if step, ok := schema["multipleOf"].(float64); ok && step > 0 {
		// A tolerance, because 1.5 / 0.1 is not a whole number in binary
		// floating point and a model writing 1.5 did nothing wrong.
		quotient := number / step
		if math.Abs(quotient-math.Round(quotient)) > 1e-9 {
			report("%v is not a multiple of %v", number, step)
		}
	}
	return violations
}

func stringViolations(schema map[string]any, text string, path string) []string {
	var violations []string
	report := func(format string, args ...any) {
		violations = append(violations, path+": "+fmt.Sprintf(format, args...))
	}
	// JSON Schema counts string length in code points, not bytes.
	length := utf8.RuneCountInString(text)
	if bound, ok := schema["minLength"].(float64); ok && float64(length) < bound {
		report("%d characters is shorter than the minimum length %v", length, bound)
	}
	if bound, ok := schema["maxLength"].(float64); ok && float64(length) > bound {
		report("%d characters is longer than the maximum length %v", length, bound)
	}
	if pattern, ok := schema["pattern"].(string); ok {
		// An expression that does not compile was refused at save; one that
		// reached here unchecked cannot constrain anything.
		if compiled, err := compilePattern(pattern); err == nil && !compiled.MatchString(text) {
			report("%s does not match the pattern %s", jsonText(text), pattern)
		}
	}
	return violations
}

func arrayViolations(schema map[string]any, items []any, path string) []string {
	var violations []string
	report := func(format string, args ...any) {
		violations = append(violations, path+": "+fmt.Sprintf(format, args...))
	}
	if bound, ok := schema["minItems"].(float64); ok && float64(len(items)) < bound {
		report("%d items is fewer than the minimum %v", len(items), bound)
	}
	if bound, ok := schema["maxItems"].(float64); ok && float64(len(items)) > bound {
		report("%d items is more than the maximum %v", len(items), bound)
	}
	if unique, _ := schema["uniqueItems"].(bool); unique {
	duplicates:
		for later := range items {
			for earlier := range later {
				if jsonEqual(items[earlier], items[later]) {
					report("items %d and %d are equal, want unique items", earlier, later)
					break duplicates
				}
			}
		}
	}
	memberSchema, _ := schema["items"].(map[string]any)
	for index, member := range items {
		violations = append(violations, schemaViolations(memberSchema, member, fmt.Sprintf("%s[%d]", path, index))...)
	}
	return violations
}

func objectViolations(schema map[string]any, object map[string]any, path string) []string {
	var violations []string
	report := func(format string, args ...any) {
		violations = append(violations, path+": "+fmt.Sprintf(format, args...))
	}
	var required []string
	switch typed := schema["required"].(type) {
	case []any:
		for _, name := range typed {
			key, _ := name.(string)
			required = append(required, key)
		}
	case []string:
		required = typed
	}
	for _, key := range required {
		if _, found := object[key]; !found {
			report("missing required property %q", key)
		}
	}
	if bound, ok := schema["minProperties"].(float64); ok && float64(len(object)) < bound {
		report("%d properties is fewer than the minimum %v", len(object), bound)
	}
	if bound, ok := schema["maxProperties"].(float64); ok && float64(len(object)) > bound {
		report("%d properties is more than the maximum %v", len(object), bound)
	}
	properties, _ := schema["properties"].(map[string]any)
	patternSchemas, _ := schema["patternProperties"].(map[string]any)
	for _, name := range sortedKeys(object) {
		member := object[name]
		memberPath := path + "." + name
		declared := false
		if memberSchema, found := properties[name]; found {
			declared = true
			typed, _ := memberSchema.(map[string]any)
			violations = append(violations, schemaViolations(typed, member, memberPath)...)
		}
		for _, pattern := range sortedKeys(patternSchemas) {
			compiled, err := compilePattern(pattern)
			if err != nil || !compiled.MatchString(name) {
				continue
			}
			declared = true
			typed, _ := patternSchemas[pattern].(map[string]any)
			violations = append(violations, schemaViolations(typed, member, memberPath)...)
		}
		if declared {
			continue
		}
		switch additional := schema["additionalProperties"].(type) {
		case bool:
			if !additional {
				report("property %q is not allowed, the schema declares no such property", name)
			}
		case map[string]any:
			violations = append(violations, schemaViolations(additional, member, memberPath)...)
		}
	}
	return violations
}

// combinatorViolations applies allOf, anyOf, oneOf and not. A failed anyOf
// or oneOf states why each alternative failed, because "matches none" alone
// gives a model nothing to correct.
func combinatorViolations(schema map[string]any, value any, path string) []string {
	var violations []string
	report := func(format string, args ...any) {
		violations = append(violations, path+": "+fmt.Sprintf(format, args...))
	}
	for _, member := range subschemas(schema["allOf"]) {
		violations = append(violations, schemaViolations(member, value, path)...)
	}
	if alternatives := subschemas(schema["anyOf"]); len(alternatives) > 0 {
		var reasons []string
		for index, member := range alternatives {
			failures := schemaViolations(member, value, path)
			if len(failures) == 0 {
				reasons = nil
				break
			}
			reasons = append(reasons, fmt.Sprintf("alternative %d: %s", index+1, strings.Join(failures, ", ")))
		}
		if len(reasons) > 0 {
			report("value matches none of the anyOf alternatives (%s)", strings.Join(reasons, "; "))
		}
	}
	if alternatives := subschemas(schema["oneOf"]); len(alternatives) > 0 {
		var reasons []string
		matched := 0
		for index, member := range alternatives {
			failures := schemaViolations(member, value, path)
			if len(failures) == 0 {
				matched++
				continue
			}
			reasons = append(reasons, fmt.Sprintf("alternative %d: %s", index+1, strings.Join(failures, ", ")))
		}
		switch {
		case matched == 0:
			report("value matches none of the oneOf alternatives (%s)", strings.Join(reasons, "; "))
		case matched > 1:
			report("value matches %d of the oneOf alternatives, want exactly one", matched)
		}
	}
	if negated, ok := schema["not"].(map[string]any); ok && len(schemaViolations(negated, value, path)) == 0 {
		report("value matches the schema under not, which it must not")
	}
	return violations
}

// subschemas reads an allOf/anyOf/oneOf list, skipping members that are not
// schemas; the shape check refused those at save.
func subschemas(value any) []map[string]any {
	members, _ := value.([]any)
	schemas := make([]map[string]any, 0, len(members))
	for _, member := range members {
		if schema, ok := member.(map[string]any); ok {
			schemas = append(schemas, schema)
		}
	}
	return schemas
}

// optionsText names an enum's options, the first of them when there are many.
func optionsText(options []any) string {
	const shown = 50
	if len(options) <= shown {
		return jsonText(options)
	}
	return fmt.Sprintf("%s and %d more", jsonText(options[:shown]), len(options)-shown)
}

// jsonText renders a decoded value as JSON for a violation message.
func jsonText(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}

func sortedKeys(members map[string]any) []string {
	names := make([]string, 0, len(members))
	for name := range members {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// jsonTypeName names a decoded JSON value's type for error messages.
func jsonTypeName(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "value"
	}
}

// jsonEqual compares two decoded JSON values structurally.
func jsonEqual(first, second any) bool {
	firstEncoded, err := json.Marshal(first)
	if err != nil {
		return false
	}
	secondEncoded, err := json.Marshal(second)
	if err != nil {
		return false
	}
	return string(firstEncoded) == string(secondEncoded)
}

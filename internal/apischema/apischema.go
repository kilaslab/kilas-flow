// Package apischema checks an API endpoint's request against the JSON Schemas
// its node declares: one for the body, one for the query string and one for
// the path parameters.
//
// It implements a strict subset of JSON Schema 2020-12, the part an API
// description is written in: types, properties and required, items, enum and
// const, string, number, array and object bounds, pattern and a few formats.
// Anything else ($ref, combinators, conditionals) is refused when the schema
// is compiled, so an endpoint is never activated with a schema it would only
// half enforce. A schema that compiles here is also a valid OpenAPI 3.1 schema
// object, which is what the generated API description publishes.
//
// A file of the request is a string of format binary, as OpenAPI writes it. Its
// contents are never here: a File stands for it.
//
// Failures are reported by where they are in the request ("body.items[2].sku",
// "query.limit"), all of them up to a cap, in plain sentences that do not echo
// the value back.
package apischema

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"regexp/syntax"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// ErrInvalidSchema wraps every reason a schema does not compile.
var ErrInvalidSchema = errors.New("invalid schema")

const (
	// MaxSchemaBytes bounds a schema's JSON text.
	MaxSchemaBytes = 64 << 10
	// maxDepth bounds how deeply schemas nest.
	maxDepth = 16
	// maxNodes bounds how many schemas one document holds.
	maxNodes = 1000
	// maxPatternLength bounds a pattern's source.
	maxPatternLength = 512
	// maxPatternProgram bounds a pattern's compiled size, which is what
	// matching costs per character: [a-z]{1000} is short to write but long
	// to run.
	maxPatternProgram = 500
	// MaxPatternInput is the longest string a pattern is run against. A
	// longer one fails rather than costing the server the time to match it.
	MaxPatternInput = 10_000
	// maxSafeInteger is the largest integer a float64 holds exactly. An
	// integer past it may already have been rounded on the way in, so it
	// does not match "integer".
	maxSafeInteger = 1<<53 - 1
	// maxEchoedName bounds how much of a field name the caller sent is
	// repeated in a location.
	maxEchoedName = 64
	// MaxErrors bounds how many failures one answer lists.
	MaxErrors = 20
)

// Schema is a compiled schema.
type Schema struct {
	types                []string
	properties           map[string]*Schema
	required             []string
	additional           *Schema
	additionalForbidden  bool
	items                *Schema
	enum                 []any
	enumKeys             map[string]bool
	constValue           any
	constKey             string
	hasConst             bool
	minLength, maxLength *int
	pattern              *regexp.Regexp
	format               string
	minimum, maximum     *float64
	exclusiveMin         *float64
	exclusiveMax         *float64
	multipleOf           *float64
	minItems, maxItems   *int
	uniqueItems          bool
	minProps, maxProps   *int
}

// FieldError is one failure, located in the request.
type FieldError struct {
	Location string `json:"location"`
	Message  string `json:"message"`
}

// annotations are keywords that describe without constraining. They are kept
// in the published description and ignored here.
var annotations = map[string]bool{
	"$schema": true, "$id": true, "$comment": true, "title": true, "description": true,
	"default": true, "examples": true, "example": true, "deprecated": true,
	"readOnly": true, "writeOnly": true,
}

var knownTypes = map[string]bool{
	"string": true, "number": true, "integer": true, "boolean": true,
	"object": true, "array": true, "null": true,
}

var knownFormats = map[string]bool{
	"email": true, "uuid": true, "date": true, "date-time": true, "uri": true, formatBinary: true,
}

// formatBinary is a file, in a form field or as the whole body.
const formatBinary = "binary"

// File stands for a file of the request where a value is checked. It matches a
// string of format binary, whose lengths are its size in bytes, and it matches
// an object with Fields, what the workflow is told of the file.
type File struct {
	Size   int64
	Fields map[string]any
}

// Decode reads a schema as an endpoint node stores it: absent, empty text, a
// JSON object, or JSON text holding one. ok is false when there is none.
func Decode(raw any) (document map[string]any, ok bool, err error) {
	switch value := raw.(type) {
	case nil:
		return nil, false, nil
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return nil, false, nil
		}
		if len(text) > MaxSchemaBytes {
			return nil, false, fmt.Errorf("%w: the schema is longer than %d bytes", ErrInvalidSchema, MaxSchemaBytes)
		}
		var decoded any
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		if err := decoder.Decode(&decoded); err != nil {
			return nil, false, fmt.Errorf("%w: the schema is not valid JSON: %v", ErrInvalidSchema, err)
		}
		normalized, err := normalizeNumbers(decoded)
		if err != nil {
			return nil, false, err
		}
		object, isObject := normalized.(map[string]any)
		if !isObject {
			return nil, false, fmt.Errorf("%w: a schema is a JSON object", ErrInvalidSchema)
		}
		return object, true, nil
	case map[string]any:
		if mode, _ := value["mode"].(string); mode == "expression" {
			return nil, false, fmt.Errorf("%w: a schema is fixed text, not an expression: it is checked before any run exists", ErrInvalidSchema)
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, false, fmt.Errorf("%w: %v", ErrInvalidSchema, err)
		}
		if len(encoded) > MaxSchemaBytes {
			return nil, false, fmt.Errorf("%w: the schema is longer than %d bytes", ErrInvalidSchema, MaxSchemaBytes)
		}
		if len(value) == 0 {
			return nil, false, nil
		}
		return value, true, nil
	default:
		return nil, false, fmt.Errorf("%w: a schema is a JSON object", ErrInvalidSchema)
	}
}

// normalizeNumbers turns json.Number into float64 so a decoded document and
// one that arrived already decoded compare the same.
func normalizeNumbers(value any) (any, error) {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil || math.IsInf(parsed, 0) {
			return nil, fmt.Errorf("%w: %s is not a number this server can hold", ErrInvalidSchema, typed.String())
		}
		return parsed, nil
	case map[string]any:
		for key, inner := range typed {
			normalized, err := normalizeNumbers(inner)
			if err != nil {
				return nil, err
			}
			typed[key] = normalized
		}
		return typed, nil
	case []any:
		for index, inner := range typed {
			normalized, err := normalizeNumbers(inner)
			if err != nil {
				return nil, err
			}
			typed[index] = normalized
		}
		return typed, nil
	}
	return value, nil
}

// Compile checks a schema document and prepares it.
func Compile(document map[string]any) (*Schema, error) {
	nodes := 0
	return compile(document, "", 0, &nodes)
}

// cache holds compiled schemas by their JSON text, so a request does not
// recompile its endpoint's schema. Bounded: past cacheLimit it starts over.
var cache = struct {
	sync.Mutex
	entries map[string]*Schema
}{entries: map[string]*Schema{}}

const cacheLimit = 512

// Cached decodes and compiles a stored schema, reusing an earlier compile of
// the same text. ok is false when the endpoint declares none.
func Cached(raw any) (schema *Schema, ok bool, err error) {
	// Stored schemas are text, so the text itself is the key and a request
	// that finds its schema cached decodes nothing.
	var key string
	if text, isText := raw.(string); isText {
		key = "t" + strings.TrimSpace(text)
		if key == "t" {
			return nil, false, nil
		}
		cache.Lock()
		held, found := cache.entries[key]
		cache.Unlock()
		if found {
			return held, true, nil
		}
	}
	document, ok, err := Decode(raw)
	if err != nil || !ok {
		return nil, ok, err
	}
	if key == "" {
		encoded, err := json.Marshal(document)
		if err != nil {
			return nil, false, fmt.Errorf("%w: %v", ErrInvalidSchema, err)
		}
		key = "m" + string(encoded)
		cache.Lock()
		held, found := cache.entries[key]
		cache.Unlock()
		if found {
			return held, true, nil
		}
	}
	compiled, err := Compile(document)
	if err != nil {
		return nil, false, err
	}
	cache.Lock()
	if len(cache.entries) >= cacheLimit {
		cache.entries = map[string]*Schema{}
	}
	cache.entries[key] = compiled
	cache.Unlock()
	return compiled, true, nil
}

func compile(document map[string]any, at string, depth int, nodes *int) (*Schema, error) {
	*nodes++
	if *nodes > maxNodes {
		return nil, fmt.Errorf("%w: the schema holds more than %d subschemas", ErrInvalidSchema, maxNodes)
	}
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: the schema nests deeper than %d levels", ErrInvalidSchema, maxDepth)
	}
	where := func(keyword string) string {
		if at == "" {
			return keyword
		}
		return at + "." + keyword
	}
	refuse := func(keyword, format string, args ...any) error {
		return fmt.Errorf("%w: %s: %s", ErrInvalidSchema, where(keyword), fmt.Sprintf(format, args...))
	}

	schema := &Schema{}
	keys := make([]string, 0, len(document))
	for key := range document {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := document[key]
		switch key {
		case "type":
			switch typed := value.(type) {
			case string:
				schema.types = []string{typed}
			case []any:
				for _, entry := range typed {
					name, ok := entry.(string)
					if !ok {
						return nil, refuse(key, "each type is a name")
					}
					schema.types = append(schema.types, name)
				}
			default:
				return nil, refuse(key, "is a type name or a list of them")
			}
			if len(schema.types) == 0 {
				return nil, refuse(key, "names no type")
			}
			for _, name := range schema.types {
				if !knownTypes[name] {
					return nil, refuse(key, "%q is not a JSON Schema type; use string, number, integer, boolean, object, array or null", name)
				}
			}
		case "properties":
			object, ok := value.(map[string]any)
			if !ok {
				return nil, refuse(key, "is an object of schemas")
			}
			schema.properties = make(map[string]*Schema, len(object))
			for name, inner := range object {
				innerDocument, ok := inner.(map[string]any)
				if !ok {
					return nil, refuse(key+"."+name, "is a schema object")
				}
				compiled, err := compile(innerDocument, where(key)+"."+name, depth+1, nodes)
				if err != nil {
					return nil, err
				}
				schema.properties[name] = compiled
			}
		case "required":
			list, ok := value.([]any)
			if !ok {
				return nil, refuse(key, "is a list of property names")
			}
			for _, entry := range list {
				name, ok := entry.(string)
				if !ok {
					return nil, refuse(key, "is a list of property names")
				}
				schema.required = append(schema.required, name)
			}
		case "additionalProperties":
			switch typed := value.(type) {
			case bool:
				schema.additionalForbidden = !typed
			case map[string]any:
				compiled, err := compile(typed, where(key), depth+1, nodes)
				if err != nil {
					return nil, err
				}
				schema.additional = compiled
			default:
				return nil, refuse(key, "is true, false or a schema")
			}
		case "items":
			typed, ok := value.(map[string]any)
			if !ok {
				return nil, refuse(key, "is one schema every item matches")
			}
			compiled, err := compile(typed, where(key), depth+1, nodes)
			if err != nil {
				return nil, err
			}
			schema.items = compiled
		case "enum":
			list, ok := value.([]any)
			if !ok || len(list) == 0 {
				return nil, refuse(key, "is a non-empty list of values")
			}
			schema.enum = list
			schema.enumKeys = make(map[string]bool, len(list))
			for _, candidate := range list {
				schema.enumKeys[canonical(candidate)] = true
			}
		case "const":
			schema.constValue, schema.constKey, schema.hasConst = value, canonical(value), true
		case "minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties":
			count, ok := wholeNumber(value)
			if !ok || count < 0 {
				return nil, refuse(key, "is a whole number, 0 or more")
			}
			switch key {
			case "minLength":
				schema.minLength = &count
			case "maxLength":
				schema.maxLength = &count
			case "minItems":
				schema.minItems = &count
			case "maxItems":
				schema.maxItems = &count
			case "minProperties":
				schema.minProps = &count
			case "maxProperties":
				schema.maxProps = &count
			}
		case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf":
			number, ok := value.(float64)
			if !ok || math.IsNaN(number) || math.IsInf(number, 0) {
				return nil, refuse(key, "is a number")
			}
			if key == "multipleOf" && number <= 0 {
				return nil, refuse(key, "is greater than 0")
			}
			bound := number
			switch key {
			case "minimum":
				schema.minimum = &bound
			case "maximum":
				schema.maximum = &bound
			case "exclusiveMinimum":
				schema.exclusiveMin = &bound
			case "exclusiveMaximum":
				schema.exclusiveMax = &bound
			case "multipleOf":
				schema.multipleOf = &bound
			}
		case "uniqueItems":
			flag, ok := value.(bool)
			if !ok {
				return nil, refuse(key, "is true or false")
			}
			schema.uniqueItems = flag
		case "pattern":
			source, ok := value.(string)
			if !ok {
				return nil, refuse(key, "is a regular expression")
			}
			if len(source) > maxPatternLength {
				return nil, refuse(key, "is longer than %d characters", maxPatternLength)
			}
			compiled, err := regexp.Compile(source)
			if err != nil {
				return nil, refuse(key, "is not a regular expression this server reads (RE2 syntax): %v", err)
			}
			if size := programSize(source); size > maxPatternProgram {
				return nil, refuse(key, "is too large to run on every request (%d steps, at most %d); use fewer or smaller repeats", size, maxPatternProgram)
			}
			schema.pattern = compiled
		case "format":
			name, ok := value.(string)
			if !ok || !knownFormats[name] {
				return nil, refuse(key, "%v is not a format this server checks; use email, uuid, date, date-time, uri, or binary for a file", value)
			}
			schema.format = name
		default:
			if annotations[key] {
				continue
			}
			return nil, refuse(key, "is not supported in an endpoint schema; supported are type, properties, required, additionalProperties, items, enum, const, "+
				"minLength, maxLength, pattern, format, minimum, maximum, exclusiveMinimum, exclusiveMaximum, multipleOf, minItems, maxItems, uniqueItems, minProperties and maxProperties")
		}
	}
	if schema.format == formatBinary {
		if !schema.has("string") {
			return nil, refuse("format", "binary is a file, whose type is string")
		}
		if schema.pattern != nil || schema.enumKeys != nil || schema.hasConst {
			return nil, refuse("format", "a file's contents are not checked: beside binary only minLength and maxLength, its size in bytes, apply")
		}
	}
	for _, name := range schema.required {
		if _, declared := schema.properties[name]; !declared && schema.additionalForbidden {
			return nil, refuse("required", "%q is required but additionalProperties is false and it is not among properties", name)
		}
	}
	if keyword, reason := schema.unsatisfiable(); keyword != "" {
		return nil, refuse(keyword, "%s", reason)
	}
	return schema, nil
}

// unsatisfiable names a keyword that, with the schema's others, no value can
// meet, and says why. An endpoint with such a schema would refuse every
// request.
func (schema *Schema) unsatisfiable() (keyword, reason string) {
	for _, pair := range []struct {
		low, high   string
		least, most *int
	}{
		{"minLength", "maxLength", schema.minLength, schema.maxLength},
		{"minItems", "maxItems", schema.minItems, schema.maxItems},
		{"minProperties", "maxProperties", schema.minProps, schema.maxProps},
	} {
		if pair.least != nil && pair.most != nil && *pair.least > *pair.most {
			return pair.low, fmt.Sprintf("%d is above %s %d, so nothing can match", *pair.least, pair.high, *pair.most)
		}
	}
	type bound struct {
		keyword string
		value   *float64
		open    bool
	}
	for _, floor := range []bound{{"minimum", schema.minimum, false}, {"exclusiveMinimum", schema.exclusiveMin, true}} {
		for _, roof := range []bound{{"maximum", schema.maximum, false}, {"exclusiveMaximum", schema.exclusiveMax, true}} {
			if floor.value == nil || roof.value == nil {
				continue
			}
			if *floor.value > *roof.value || (floor.open || roof.open) && *floor.value == *roof.value {
				return floor.keyword, fmt.Sprintf("%s and %s %s leave no number between them",
					formatNumber(*floor.value), roof.keyword, formatNumber(*roof.value))
			}
		}
	}
	if len(schema.types) == 0 {
		return "", ""
	}
	if schema.enum != nil && !slices.ContainsFunc(schema.enum, schema.typeMatches) {
		return "enum", "holds no value the type accepts"
	}
	if schema.hasConst && !schema.typeMatches(schema.constValue) {
		return "const", "is not a value the type accepts"
	}
	return "", ""
}

func wholeNumber(value any) (int, bool) {
	number, ok := value.(float64)
	if !ok || number != math.Trunc(number) || number > math.MaxInt32 {
		return 0, false
	}
	return int(number), true
}

// Validate checks a value and returns its failures, at most MaxErrors, each
// located under root ("body", "query", "params").
func (schema *Schema) Validate(root string, value any) []FieldError {
	var failures []FieldError
	schema.check(root, value, &failures)
	return failures
}

func (schema *Schema) check(at string, value any, failures *[]FieldError) {
	fail := func(format string, args ...any) {
		if len(*failures) < MaxErrors {
			*failures = append(*failures, FieldError{Location: at, Message: fmt.Sprintf(format, args...)})
		}
	}
	if len(*failures) >= MaxErrors {
		return
	}
	file, isFile := value.(File)
	if schema.format == formatBinary {
		switch {
		case !isFile && value == nil && schema.has("null"):
		case !isFile:
			fail("must be a file")
		case schema.minLength != nil && file.Size < int64(*schema.minLength):
			fail("must be at least %d bytes", *schema.minLength)
		case schema.maxLength != nil && file.Size > int64(*schema.maxLength):
			fail("must be at most %d bytes", *schema.maxLength)
		}
		return
	}
	if isFile {
		if len(schema.types) > 0 && !schema.has("object") {
			fail("must be %s, not a file", describeTypes(schema.types))
			return
		}
		value = file.Fields
	}
	if len(schema.types) > 0 && !schema.typeMatches(value) {
		fail("must be %s, not %s", describeTypes(schema.types), describeValue(value))
		return
	}
	if schema.hasConst || schema.enumKeys != nil {
		key := canonical(value)
		if schema.hasConst && key != schema.constKey {
			fail("must be %s", describeLiteral(schema.constValue))
		}
		if schema.enumKeys != nil && !schema.enumKeys[key] {
			fail("must be one of %s", describeEnum(schema.enum))
		}
	}
	switch typed := value.(type) {
	case string:
		length := utf8.RuneCountInString(typed)
		if schema.minLength != nil && length < *schema.minLength {
			fail("must be at least %d characters", *schema.minLength)
			return
		}
		if schema.maxLength != nil && length > *schema.maxLength {
			fail("must be at most %d characters", *schema.maxLength)
			return
		}
		if (schema.pattern != nil || schema.format != "") && len(typed) > MaxPatternInput {
			fail("is too long to check (over %d bytes)", MaxPatternInput)
			return
		}
		if schema.pattern != nil && !schema.pattern.MatchString(typed) {
			fail("does not match the pattern %s", schema.pattern.String())
		}
		if schema.format != "" && !formatMatches(schema.format, typed) {
			fail("must be a valid %s", schema.format)
		}
	case float64:
		if schema.minimum != nil && typed < *schema.minimum {
			fail("must be at least %s", formatNumber(*schema.minimum))
		}
		if schema.maximum != nil && typed > *schema.maximum {
			fail("must be at most %s", formatNumber(*schema.maximum))
		}
		if schema.exclusiveMin != nil && typed <= *schema.exclusiveMin {
			fail("must be greater than %s", formatNumber(*schema.exclusiveMin))
		}
		if schema.exclusiveMax != nil && typed >= *schema.exclusiveMax {
			fail("must be less than %s", formatNumber(*schema.exclusiveMax))
		}
		if schema.multipleOf != nil {
			if !isMultiple(typed, *schema.multipleOf) {
				fail("must be a multiple of %s", formatNumber(*schema.multipleOf))
			}
		}
	case []any:
		if schema.minItems != nil && len(typed) < *schema.minItems {
			fail("must hold at least %d items", *schema.minItems)
			return
		}
		if schema.maxItems != nil && len(typed) > *schema.maxItems {
			fail("must hold at most %d items", *schema.maxItems)
			return
		}
		if schema.uniqueItems {
			seen := make(map[string]int, len(typed))
			for index, item := range typed {
				key := canonical(item)
				if first, repeated := seen[key]; repeated {
					fail("must not repeat an item: items %d and %d are the same", first, index)
					break
				}
				seen[key] = index
			}
		}
		if schema.items != nil {
			for index, item := range typed {
				schema.items.check(at+"["+strconv.Itoa(index)+"]", item, failures)
			}
		}
	case map[string]any:
		if schema.minProps != nil && len(typed) < *schema.minProps {
			fail("must hold at least %d fields", *schema.minProps)
		}
		if schema.maxProps != nil && len(typed) > *schema.maxProps {
			fail("must hold at most %d fields", *schema.maxProps)
		}
		for _, name := range schema.required {
			if _, present := typed[name]; !present && len(*failures) < MaxErrors {
				*failures = append(*failures, FieldError{Location: at + "." + name, Message: "is required"})
			}
		}
		names := make([]string, 0, len(typed))
		for name := range typed {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			inner := typed[name]
			if declared, ok := schema.properties[name]; ok {
				declared.check(at+"."+name, inner, failures)
				continue
			}
			if schema.additionalForbidden && len(*failures) < MaxErrors {
				*failures = append(*failures, FieldError{Location: at + "." + echoedName(name), Message: "is not a field this endpoint accepts"})
				continue
			}
			if schema.additional != nil {
				schema.additional.check(at+"."+name, inner, failures)
			}
		}
	}
}

func (schema *Schema) typeMatches(value any) bool {
	for _, name := range schema.types {
		switch name {
		case "string":
			if _, ok := value.(string); ok {
				return true
			}
		case "number":
			if _, ok := value.(float64); ok {
				return true
			}
		case "integer":
			if number, ok := value.(float64); ok && number == math.Trunc(number) && math.Abs(number) <= maxSafeInteger {
				return true
			}
		case "boolean":
			if _, ok := value.(bool); ok {
				return true
			}
		case "object":
			if _, ok := value.(map[string]any); ok {
				return true
			}
		case "array":
			if _, ok := value.([]any); ok {
				return true
			}
		case "null":
			if value == nil {
				return true
			}
		}
	}
	return false
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func formatMatches(format, value string) bool {
	switch format {
	case "email":
		address, err := mail.ParseAddress(value)
		return err == nil && address.Address == value && address.Name == ""
	case "uuid":
		return uuidPattern.MatchString(value)
	case "date":
		_, err := time.Parse(time.DateOnly, value)
		return err == nil
	case "date-time":
		_, err := time.Parse(time.RFC3339, value)
		return err == nil
	case "uri":
		parsed, err := url.Parse(value)
		return err == nil && parsed.Scheme != "" && (parsed.Host != "" || parsed.Opaque != "")
	}
	return true
}

// canonical writes a JSON value as text two equal values share, the way JSON
// Schema compares them: numbers by value (1 and 1.0, 0 and -0 are one),
// object keys in order. Each value is written once, so comparing many items
// costs their size, not its square.
func canonical(value any) string {
	var builder strings.Builder
	writeCanonical(&builder, value)
	return builder.String()
}

func writeCanonical(builder *strings.Builder, value any) {
	switch typed := value.(type) {
	case nil:
		builder.WriteString("null")
	case bool:
		builder.WriteString(strconv.FormatBool(typed))
	case string:
		builder.WriteString(strconv.Quote(typed))
	case float64:
		writeNumber(builder, typed)
	case int:
		writeNumber(builder, float64(typed))
	case int64:
		writeNumber(builder, float64(typed))
	case json.Number:
		if number, err := typed.Float64(); err == nil {
			writeNumber(builder, number)
		} else {
			builder.WriteString(strconv.Quote(typed.String()))
		}
	case File:
		writeCanonical(builder, typed.Fields)
	case []any:
		builder.WriteByte('[')
		for index, item := range typed {
			if index > 0 {
				builder.WriteByte(',')
			}
			writeCanonical(builder, item)
		}
		builder.WriteByte(']')
	case map[string]any:
		names := make([]string, 0, len(typed))
		for name := range typed {
			names = append(names, name)
		}
		sort.Strings(names)
		builder.WriteByte('{')
		for index, name := range names {
			if index > 0 {
				builder.WriteByte(',')
			}
			builder.WriteString(strconv.Quote(name))
			builder.WriteByte(':')
			writeCanonical(builder, typed[name])
		}
		builder.WriteByte('}')
	default:
		// Not a decoded JSON value; nothing a request carries.
		fmt.Fprintf(builder, "?%T", value)
	}
}

func writeNumber(builder *strings.Builder, number float64) {
	if number == 0 {
		number = 0 // -0 is 0
	}
	builder.WriteString(strconv.FormatFloat(number, 'g', -1, 64))
}

// isMultiple reports whether value is a whole multiple of divisor, allowing
// only the rounding error of the division itself: 0.3 is a multiple of 0.1,
// 1.0000000001 is not a multiple of 1. A quotient past the range where a
// float64 still tells whole numbers apart cannot be checked and fails.
func isMultiple(value, divisor float64) bool {
	quotient := value / divisor
	if math.IsInf(quotient, 0) || math.IsNaN(quotient) || math.Abs(quotient) > maxSafeInteger {
		return false
	}
	rounded := math.Round(quotient)
	ulp := math.Nextafter(math.Abs(quotient), math.Inf(1)) - math.Abs(quotient)
	return math.Abs(quotient-rounded) <= 4*ulp
}

// programSize is how many steps a pattern compiles to.
func programSize(source string) int {
	parsed, err := syntax.Parse(source, syntax.Perl)
	if err != nil {
		return 0
	}
	program, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return 0
	}
	return len(program.Inst)
}

// echoedName is a field name the caller sent, cut short so a location never
// carries much of what the caller wrote.
func echoedName(name string) string {
	if len(name) <= maxEchoedName {
		return name
	}
	cut := maxEchoedName
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}
	return name[:cut] + "…"
}

func describeTypes(types []string) string {
	words := make([]string, len(types))
	for index, name := range types {
		words[index] = article(name)
	}
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

func article(name string) string {
	switch name {
	case "integer", "object", "array":
		return "an " + name
	case "null":
		return "null"
	}
	return "a " + name
}

// describeValue names a value's type, never the value: a body field can be a
// secret, and an answer that echoes it puts it in logs on the way back.
func describeValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case float64:
		if math.Abs(typed) > maxSafeInteger {
			return "a number too large to hold exactly"
		}
		if typed == math.Trunc(typed) {
			return "an integer"
		}
		return "a number with a fraction"
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	}
	return "a value of another kind"
}

// describeLiteral prints a value the schema itself declares, which is the
// endpoint's own text and safe to repeat.
func describeLiteral(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "the declared value"
	}
	return string(encoded)
}

func describeEnum(values []any) string {
	parts := make([]string, 0, len(values))
	for index, value := range values {
		if index == 10 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, describeLiteral(value))
	}
	return strings.Join(parts, ", ")
}

func formatNumber(value float64) string {
	if magnitude := math.Abs(value); magnitude != 0 && (magnitude < 1e-6 || magnitude >= 1e21) {
		return strconv.FormatFloat(value, 'g', -1, 64)
	}
	return strconv.FormatFloat(value, 'f', -1, 64)
}

// Coerce converts the text values of a query string or a set of path
// parameters to the types the schema's properties declare, so "42" against
// an integer property is 42 and the workflow reads a number. A value that does
// not convert is left as text for Validate to refuse. A single value for an
// array property becomes a one-item list. The map is changed in place.
func (schema *Schema) Coerce(values map[string]any) {
	if schema == nil {
		return
	}
	for name, value := range values {
		declared, ok := schema.properties[name]
		if !ok {
			declared = schema.additional
		}
		if declared == nil {
			continue
		}
		values[name] = declared.coerce(value)
	}
}

func (schema *Schema) coerce(value any) any {
	if schema.has("array") {
		list, isList := value.([]any)
		if !isList {
			switch value.(type) {
			case string, map[string]any:
				// An object is a file: nothing else in a form or a query is one.
				list = []any{value}
			default:
				return value
			}
		}
		if schema.items == nil {
			return list
		}
		converted := make([]any, len(list))
		for index, item := range list {
			converted[index] = schema.items.coerce(item)
		}
		return converted
	}
	text, isText := value.(string)
	if !isText {
		return value
	}
	if schema.has("string") {
		return text
	}
	if number, ok := schema.textNumber(text); ok {
		return number
	}
	if schema.has("boolean") || (len(schema.types) == 0 && (schema.enumKeys["true"] || schema.enumKeys["false"])) {
		switch strings.ToLower(text) {
		case "true":
			return true
		case "false":
			return false
		}
	}
	if schema.has("null") && text == "" {
		return nil
	}
	return text
}

// textNumber reads text as the number the schema declares. Only plain
// decimal text converts: "42", "-3", "0.5", "1e3" for a number; "42" or "-3"
// for an integer. Hex, underscores, a leading "+", spaces and integers a
// float64 would round are left as text, so the request fails rather than the
// workflow reading a value the caller did not send. A schema with no type
// but an enum converts text that names one of its numbers.
func (schema *Schema) textNumber(text string) (float64, bool) {
	integer, number := schema.has("integer"), schema.has("number")
	if !integer && !number && len(schema.types) == 0 && schema.enumKeys != nil {
		integer, number = true, true
	}
	switch {
	case number && jsonNumber.MatchString(text):
	case integer && decimalInteger.MatchString(text):
	default:
		return 0, false
	}
	parsed, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsInf(parsed, 0) {
		return 0, false
	}
	if !number && math.Abs(parsed) > maxSafeInteger {
		return 0, false
	}
	if len(schema.types) == 0 && !schema.enumKeys[canonical(parsed)] {
		return 0, false
	}
	return parsed, true
}

var (
	decimalInteger = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,15})$`)
	jsonNumber     = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

func (schema *Schema) has(name string) bool {
	for _, candidate := range schema.types {
		if candidate == name {
			return true
		}
	}
	return false
}

// Properties lists the declared property names, sorted.
func (schema *Schema) Properties() []string {
	names := make([]string, 0, len(schema.properties))
	for name := range schema.properties {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Files reports whether the schema asks for files: the whole value as one, or
// some of its properties.
func (schema *Schema) Files() (whole, fields bool) {
	if schema.format == formatBinary {
		return true, false
	}
	for _, property := range schema.properties {
		if property.format == formatBinary || property.items != nil && property.items.format == formatBinary {
			return false, true
		}
	}
	return false, false
}

// IsObject reports whether the schema describes only objects, which is what a
// query string or a set of path parameters is.
func (schema *Schema) IsObject() bool {
	return len(schema.types) == 1 && schema.types[0] == "object"
}

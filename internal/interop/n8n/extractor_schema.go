package n8n

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// n8n's Information Extractor takes what it extracts from a list of
// attributes, from an example answer or from a JSON Schema. The extractor here
// has the list, so an example or a schema becomes one where the list says the
// same: an object of texts, numbers and booleans. Any other is refused, since
// an extractor without part of its shape answers something else.

// extractorAttributeRows reads the attributes of an extractor that names them
// by example or by schema, and what the report has to say about them.
func extractorAttributeRows(node Node, mode string) ([]any, []Unsupported) {
	field, what := "jsonSchemaExample", "an example answer"
	if mode == "manual" {
		field, what = "inputSchema", "a JSON schema"
	}
	refuse := func(reason string) ([]any, []Unsupported) {
		return nil, []Unsupported{{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("this extractor took its attributes from %s, and %s. The extractor here takes a list of texts, numbers "+
				"and booleans: add the attributes on the node before activating, or use a Basic LLM Chain with a Structured Output Parser, "+
				"which takes the example or schema as it is", what, reason),
		}}
	}
	value := constantOrMarker(node.Parameters[field])
	if value == nil || value == "" {
		return refuse("it is n8n's built-in one, which the file does not hold")
	}
	if expression.IsExpression(value) {
		return refuse("an expression builds it (" + shownText(textOf(node.Parameters[field])) + ")")
	}
	source, isText := value.(string)
	if !isText {
		encoded, err := json.Marshal(value)
		if err != nil {
			return refuse("it cannot be read")
		}
		source = string(encoded)
	}
	var document map[string]any
	if json.Unmarshal([]byte(source), &document) != nil || document == nil {
		return refuse("it is not a JSON object")
	}

	var rows []any
	var problem string
	if mode == "manual" {
		rows, problem = rowsFromSchema(document, []byte(source))
	} else {
		rows, problem = rowsFromExample(document, []byte(source))
	}
	if problem == "" && len(rows) == 0 {
		problem = "it names none"
	}
	if problem != "" {
		return refuse(problem)
	}

	var issues []Unsupported
	optional := false
	if mode == "manual" {
		required, _ := document["required"].([]any)
		for _, row := range rows {
			optional = optional || !slices.Contains(required, row.(map[string]any)["name"])
		}
		if description, _ := document["description"].(string); strings.TrimSpace(description) != "" {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: field,
				Reason: "this schema described the whole answer beside its attributes; the attributes were carried and that description was " +
					"not, so put it in the system prompt if the model needs it",
			})
		}
	} else {
		optional = node.TypeVersion < 1.2
	}
	if optional {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: field,
			Reason: "n8n let the model leave out some of these attributes; every attribute is required in this server's output schema, so " +
				"the model is asked for each of them",
		})
	}
	return rows, issues
}

// rowsFromExample is one attribute per field of an example answer, typed as
// the value it shows, or what keeps it from being a list of them.
func rowsFromExample(example map[string]any, source []byte) ([]any, string) {
	rows := make([]any, 0, len(example))
	for _, name := range objectKeys(source) {
		kind := ""
		switch example[name].(type) {
		case string:
			kind = "string"
		case float64:
			kind = "number"
		case bool:
			kind = "boolean"
		case nil:
			return nil, fmt.Sprintf("%s has no value to tell its type from", strconv.Quote(name))
		default:
			return nil, fmt.Sprintf("%s is a list or an object", strconv.Quote(name))
		}
		if strings.TrimSpace(name) != name || name == "" {
			return nil, fmt.Sprintf("%s is not a name an attribute can have", strconv.Quote(name))
		}
		rows = append(rows, map[string]any{"name": name, "type": kind})
	}
	return rows, ""
}

// rowsFromSchema is one attribute per property of a flat object schema, or
// what keeps it from being a list of them.
func rowsFromSchema(schema map[string]any, source []byte) ([]any, string) {
	if kind, typed := schema["type"]; typed && kind != "object" {
		return nil, "it does not describe an object"
	}
	for _, key := range sortedKeys(schema) {
		switch key {
		case "type", "properties", "required", "title", "description", "$schema", "$id", "$comment":
		case "additionalProperties":
			if schema[key] != false {
				return nil, "it lets the model add fields it does not name"
			}
		default:
			return nil, fmt.Sprintf("it uses the rule %q", key)
		}
	}
	properties, _ := schema["properties"].(map[string]any)
	var held struct {
		Properties json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(source, &held)
	rows := make([]any, 0, len(properties))
	for _, name := range objectKeys(held.Properties) {
		property, isObject := properties[name].(map[string]any)
		if !isObject {
			return nil, fmt.Sprintf("%s has no type", strconv.Quote(name))
		}
		if strings.TrimSpace(name) != name || name == "" {
			return nil, fmt.Sprintf("%s is not a name an attribute can have", strconv.Quote(name))
		}
		row := map[string]any{"name": name}
		switch kind, _ := property["type"].(string); kind {
		case "string", "number", "boolean":
			row["type"] = kind
		case "":
			return nil, fmt.Sprintf("%s has no single type", strconv.Quote(name))
		default:
			return nil, fmt.Sprintf("%s has the type %q", strconv.Quote(name), kind)
		}
		for _, key := range sortedKeys(property) {
			switch key {
			case "type", "title", "$comment":
			case "description":
				description, isText := property[key].(string)
				if !isText {
					return nil, fmt.Sprintf("the description of %s is not a text", strconv.Quote(name))
				}
				row["description"] = description
			default:
				return nil, fmt.Sprintf("%s has the rule %q", strconv.Quote(name), key)
			}
		}
		rows = append(rows, row)
	}
	return rows, ""
}

// objectKeys are a JSON object's keys in the order they are written, which is
// the order an attribute list shows them in.
func objectKeys(source []byte) []string {
	decoder := json.NewDecoder(bytes.NewReader(source))
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return nil
	}
	var keys []string
	for decoder.More() {
		token, err := decoder.Token()
		key, isKey := token.(string)
		var value json.RawMessage
		if err != nil || !isKey || decoder.Decode(&value) != nil {
			return keys
		}
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

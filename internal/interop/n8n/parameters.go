package n8n

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/datetime"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8nFromAIMarker is the comment n8n writes into an expression when a user
// clicks "let the model define this parameter".
//
// It is a JavaScript comment, so n8n's own evaluator ignores it — but this
// server's parser is not a JavaScript parser, and `{{ /*…*/ $fromAI(…) }}`
// failed with "expression must start with a supported root". Every parameter
// the model was meant to fill in therefore failed on every tool call, which is
// 27 of the 52 $fromAI parameters in the corpus. Stripped here, at the one
// place n8n expressions are read, so every node type that carries one is fixed
// at once.
const n8nFromAIMarker = "/*n8n-auto-generated-fromAI-override*/"

// expressionValue marks a template as an expression.
func expressionValue(template string) map[string]any {
	template = strings.ReplaceAll(template, n8nFromAIMarker, "")
	// The comment left a run of spaces behind; tidying it keeps the stored
	// template readable and keeps an expression that is *only* the comment from
	// arriving as whitespace.
	if strings.Contains(template, n8nFromAIMarker) {
		template = strings.ReplaceAll(template, n8nFromAIMarker, "")
	}
	return map[string]any{"mode": "expression", "value": template}
}

// fromN8NValue converts one n8n parameter value.
//
// A `=`-prefixed string becomes an explicit expression marker; anything else
// is a fixed value. This is exactly the ambiguity KilasFlow's explicit marker
// exists to avoid: in n8n, a fixed string that genuinely starts with `=` is
// unrepresentable.
func fromN8NValue(value any) any {
	text, ok := value.(string)
	if !ok {
		return value
	}
	if after, found := strings.CutPrefix(text, "="); found {
		return expressionValue(after)
	}
	return text
}

// toN8NValue converts back, re-adding the `=` prefix for an expression.
func toN8NValue(value any) any {
	object, ok := value.(map[string]any)
	if !ok {
		return value
	}
	if mode, _ := object["mode"].(string); mode != "expression" {
		return value
	}
	template, _ := object["value"].(string)
	return "=" + template
}

// stringParameter reads a parameter as n8n's text: a string, or an expression
// under its `=`, so an export writes one back wherever it writes a string.
func stringParameter(parameters map[string]any, key string) string {
	text, _ := parameters[key].(string)
	if expression.IsExpression(parameters[key]) {
		text, _ = toN8NValue(parameters[key]).(string)
	}
	return text
}

// textOf reads any scalar as text, for parameters whose JSON shape varies.
func textOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}
func numberParameter(parameters map[string]any, key string) (float64, bool) {
	switch typed := parameters[key].(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case json.Number:
		value, err := typed.Float64()
		return value, err == nil
	case string:
		return numberInText(typed)
	default:
		return 0, false
	}
}

// numberToN8N is a stored number, or the expression for one, as an export
// writes it.
func numberToN8N(parameters map[string]any, key string) (any, bool) {
	if expression.IsExpression(parameters[key]) {
		return toN8NValue(parameters[key]), true
	}
	return numberParameter(parameters, key)
}

// --- Set --------------------------------------------------------------------

// setToKilas reads n8n's Set node in every shape it has had.
//
// n8n v3 nests assignments under `assignments.assignments` as typed entries;
// v3.0-3.2 used `fields.values` with `<type>Value` keys; v1/v2 used
// `values.<kind>`. All three are read, because an exported workflow in the
// wild may be any of them.
//
// Both are *ordered lists with a declared type per row*, and both are carried
// through as one. The importer used to collapse them into a `map[name]value`,
// which lost the order the author typed and the type of every entry — so a
// boolean returned to n8n as a string and the fields came back alphabetical.
//
// The include half is version-aware: n8n Set >= 3.3 defaults
// includeOtherFields=false (output only the set fields), so a node that
// carries no key at all still means "none". Older versions default to keeping
// the input (v1/v2 keepOnlySet=false, v3.0-3.2 include=all). The executor
// already supports include/mode/options; the importer never filled them, so
// every such node leaked every input field downstream.
func setToKilas(node Node) (map[string]any, []Unsupported) {
	entries := make([]any, 0, 4)
	issues := make([]Unsupported, 0)

	if wrapper, ok := node.Parameters["assignments"].(map[string]any); ok {
		if rows, ok := wrapper["assignments"].([]any); ok {
			for index, entry := range rows {
				fields, ok := entry.(map[string]any)
				if !ok {
					continue
				}
				name, _ := fields["name"].(string)
				if strings.TrimSpace(name) == "" {
					continue
				}
				identifier, _ := fields["id"].(string)
				declared := assignmentTypeOf(fields["type"])
				if assignmentTypeIsNull(fields["type"]) {
					var issue Unsupported
					declared, issue = nullAssignmentType(fields["value"])
					issue.Field = fmt.Sprintf("assignments.assignments[%d].type", index)
					issues = append(issues, issue)
				}
				entries = append(entries, assignmentEntry(node, index, identifier, name,
					declared, fromN8NValue(fields["value"])))
			}
		}
	}

	// Set v3.0-3.2 `fields.values`: the type lives in the *value key* —
	// `stringValue`, `numberValue` — and there is one entry per row.
	if wrapper, ok := node.Parameters["fields"].(map[string]any); ok {
		if rows, ok := wrapper["values"].([]any); ok {
			for _, entry := range rows {
				fields, ok := entry.(map[string]any)
				if !ok {
					continue
				}
				name, _ := fields["name"].(string)
				if strings.TrimSpace(name) == "" {
					continue
				}
				identifier, _ := fields["id"].(string)
				declared, value := fieldsValueOf(fields)
				entries = append(entries, assignmentEntry(node, len(entries), identifier, name,
					declared, fromN8NValue(value)))
			}
		}
	}

	// Set v1 and v2: a fixed collection whose type lives in the *key* the row
	// is listed under. That key only chose the control the value was typed
	// into. The node writes what an expression gives as it arrives, so a list
	// or an object kept under `string` is still one in the output, and the row
	// declares no type here. Version 2 makes one thing of it: a number that
	// arrives as text, under `number`, becomes the number.
	untyped, numbers := false, false
	if values, ok := node.Parameters["values"].(map[string]any); ok {
		for _, kind := range sortedKeys(values) {
			list, ok := values[kind].([]any)
			if !ok {
				continue
			}
			for _, entry := range list {
				fields, ok := entry.(map[string]any)
				if !ok {
					continue
				}
				name, _ := fields["name"].(string)
				if strings.TrimSpace(name) == "" {
					continue
				}
				identifier, _ := fields["id"].(string)
				declared := assignmentTypeOf(kind)
				value, present := fields["value"]
				if !present {
					value = legacyValueDefault(kind)
				}
				if loneExpression(value) {
					if kind == "number" && node.TypeVersion >= 2 {
						numbers = true
					} else {
						declared, untyped = "", true
					}
				}
				entries = append(entries, assignmentEntry(node, len(entries), identifier, name,
					declared, fromN8NValue(value)))
			}
		}
	}
	if untyped {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "values",
			Reason: fmt.Sprintf("version %v of this node writes what an expression gives without converting it, and so do the rows here. "+
				"The editor shows them as text: if you change the fields of this node, choose the type of each list, object, number or boolean again", node.TypeVersion),
		})
	}

	if node.Parameters["duplicateItem"] == true {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "duplicateItem",
			Reason: "n8n duplicates items only in a run started from its editor, to test with; this node does it in every run, so it was " +
				"left off. Turn on Duplicate item to have the copies here",
		})
	}
	converted := map[string]any{"assignments": map[string]any{"assignments": entries}}
	issues = append(issues, setIncludeToKilas(node, converted)...)
	issues = append(issues, setModeToKilas(node, converted)...)
	if numbers {
		// What is no number goes through as it is, and does not fail the item.
		options, _ := converted["options"].(map[string]any)
		if options == nil {
			options = map[string]any{}
			converted["options"] = options
		}
		options["ignoreConversionErrors"] = true
	}
	if len(entries) == 0 && textOf(converted["mode"]) != "raw" {
		issues = append(issues, Unsupported{
			Reason: "this Set node has no readable assignments; add at least one field before running the workflow",
		})
	}
	return converted, issues
}

// loneExpression reports a value that is one expression and no text around it,
// so that what it gives may be anything. With text around it, it is text.
func loneExpression(value any) bool {
	text, _ := value.(string)
	body, found := strings.CutPrefix(text, "=")
	body = strings.TrimSpace(body)
	return found && strings.HasPrefix(body, "{{") && strings.HasSuffix(body, "}}") &&
		strings.Count(body, "{{") == 1 && strings.Count(body, "}}") == 1
}

// fieldsValueOf reads one v3.0-3.2 `fields.values` row: the declared type is
// the key whose name ends in `Value`, and its value is the row's value.
func fieldsValueOf(fields map[string]any) (string, any) {
	for _, key := range sortedKeys(fields) {
		if key == "name" || key == "id" {
			continue
		}
		if strings.HasSuffix(key, "Value") {
			return assignmentTypeOf(key), fields[key]
		}
	}
	declared := assignmentTypeOf(fields["type"])
	if value, ok := fields["value"]; ok {
		return declared, value
	}
	// The value is at its default, which an export leaves out.
	switch property.AssignmentType(declared) {
	case property.AssignmentString:
		return declared, ""
	case property.AssignmentBoolean:
		return declared, true
	case property.AssignmentObject:
		return declared, map[string]any{}
	}
	return declared, nil
}

// setIncludeToKilas maps n8n's keep-only/include surface onto the executor's
// include/includeFields/excludeFields.
func setIncludeToKilas(node Node, converted map[string]any) []Unsupported {
	issues := make([]Unsupported, 0)
	version := node.TypeVersion

	if includeOtherFields, present := node.Parameters["includeOtherFields"].(bool); present {
		if !includeOtherFields {
			converted["include"] = "none"
			return issues
		}
		// Explicitly true: input fields survive, narrowed by include when set.
		switch include := stringParameter(node.Parameters, "include"); include {
		case "selected":
			converted["include"] = "selected"
			converted["includeFields"] = includeFieldList(node.Parameters["includeFields"])
		case "except":
			converted["include"] = "except"
			converted["excludeFields"] = includeFieldList(node.Parameters["excludeFields"])
		default:
			converted["include"] = "all"
		}
		return issues
	}

	// No includeOtherFields key. n8n >= 3.3 omits its own default (false), so
	// a modern Set with no key means "only the set fields".
	if version >= 3.3 {
		converted["include"] = "none"
		return issues
	}

	// Older shapes: v3.0-3.2 include defaults to all; v1/v2 carry keepOnlySet.
	if keepOnly, _ := node.Parameters["keepOnlySet"].(bool); keepOnly {
		converted["include"] = "none"
		return issues
	}
	switch include := stringParameter(node.Parameters, "include"); include {
	case "selected":
		converted["include"] = "selected"
		converted["includeFields"] = includeFieldList(node.Parameters["includeFields"])
	case "except":
		converted["include"] = "except"
		converted["excludeFields"] = includeFieldList(node.Parameters["excludeFields"])
	case "none":
		converted["include"] = "none"
	default:
		converted["include"] = "all"
	}
	return issues
}

// includeFieldList reads n8n's include/exclude field list, which is either a
// comma-separated string or a fixed collection of names.
func includeFieldList(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case map[string]any:
		names := namedList(typed, "field")
		if len(names) == 0 {
			names = namedList(typed, "fieldName")
		}
		return strings.Join(names, ",")
	default:
		return ""
	}
}

// setModeToKilas maps n8n's raw JSON mode and options onto the executor's
// mode/jsonOutput/options.
func setModeToKilas(node Node, converted map[string]any) []Unsupported {
	issues := make([]Unsupported, 0)
	if mode := stringParameter(node.Parameters, "mode"); mode == "raw" {
		converted["mode"] = "raw"
		if body, ok := node.Parameters["jsonOutput"]; ok {
			converted["jsonOutput"] = fromN8NValue(body)
		}
	} else {
		converted["mode"] = "manual"
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		carried := map[string]any{}
		for _, key := range []string{"dotNotation", "ignoreConversionErrors", "includeBinary", "stripBinary"} {
			if value, present := options[key]; present && value != nil {
				carried[key] = value
			}
		}
		if len(carried) > 0 {
			converted["options"] = carried
		}
		for key := range options {
			switch key {
			case "dotNotation", "ignoreConversionErrors", "includeBinary", "stripBinary":
			default:
				issues = append(issues, Unsupported{
					Field:  "options." + key,
					Reason: fmt.Sprintf("the Set option %q has no KilasFlow equivalent and was not carried", key),
				})
			}
		}
	}
	return issues
}

// assignmentEntry builds one row.
//
// n8n's own row id is carried when it has one, so a workflow that goes back is
// the same document rather than a new one. Only a row that never had an id gets
// a minted one.
func assignmentEntry(node Node, index int, identifier, name, declared string, value any) map[string]any {
	if strings.TrimSpace(identifier) == "" {
		base := node.ID
		if base == "" {
			base = node.Name
		}
		identifier = fmt.Sprintf("%s-%d", base, index)
	}
	return map[string]any{"id": identifier, "name": name, "type": declared, "value": value}
}

// assignmentTypeOf reads n8n's declared type in either of the two spellings.
//
// Set v3 writes the bare name — `string`, `number` — while v2 named its value
// *field* `stringValue`, `numberValue` and so on. Both mean the same thing, and
// a type outside the five KilasFlow has a control for degrades to a string
// rather than being carried into a document nothing can render.
func assignmentTypeOf(declared any) string {
	name, _ := declared.(string)
	name = strings.TrimSuffix(strings.TrimSpace(name), "Value")
	switch property.AssignmentType(name) {
	case property.AssignmentString, property.AssignmentNumber, property.AssignmentBoolean,
		property.AssignmentArray, property.AssignmentObject:
		return name
	default:
		// n8n's `null` type lands here too; nullAssignmentType decides how
		// those rows are carried instead.
		return string(property.AssignmentString)
	}
}

// assignmentTypeIsNull reports n8n's null assignment type.
func assignmentTypeIsNull(declared any) bool {
	name, _ := declared.(string)
	return strings.TrimSpace(name) == "null"
}

// nullAssignmentType decides how a row of n8n's `null` assignment type is
// carried, and says so.
//
// n8n has no conversion for that type: its Set writes the value exactly as it
// arrives, so the `{}` template 5170 stores under it comes out as an object.
// This server has no such type. Carrying the row as a string, as it used to,
// wrote the text "{}" while the report claimed the row wrote null.
//
// A literal is carried as the type that already holds it unchanged, which
// writes the same value and gives the editor a control that fits. An
// expression's result is not known until it runs, so its row declares no type
// at all: the executor writes an untyped row as it arrives, which is n8n's
// behaviour exactly, and the exporter writes it back as `null`.
func nullAssignmentType(value any) (string, Unsupported) {
	const prefix = "this field was assigned n8n's null type, which writes its value without converting it; " +
		"this server has no such type, so "
	if text, isText := value.(string); !isText || !strings.HasPrefix(text, "=") {
		if declared := literalAssignmentType(value); declared != "" {
			return declared, Unsupported{Reason: prefix + fmt.Sprintf(
				"it is carried as an assignment of type %q, which writes the same value", declared)}
		}
	}
	return "", Unsupported{Reason: prefix + "the row is carried with no declared type, which also writes the value " +
		"as it arrives; the editor shows the row as a string, and saving the node's fields there makes it one"}
}

// literalAssignmentType is the assignment type whose run-time reading leaves
// this literal exactly as it is, or "" for null, which every type writes as
// null anyway.
func literalAssignmentType(value any) string {
	switch value.(type) {
	case map[string]any:
		return string(property.AssignmentObject)
	case []any:
		return string(property.AssignmentArray)
	case float64, int, json.Number:
		return string(property.AssignmentNumber)
	case bool:
		return string(property.AssignmentBoolean)
	case string:
		return string(property.AssignmentString)
	}
	return ""
}

// setToN8N writes the rows back in the order and with the types they carry.
func setToN8N(node workflow.Node) (map[string]any, []Lossy) {
	wrapper, _ := node.Parameters["assignments"].(map[string]any)
	rows, ordered := wrapper["assignments"].([]any)
	if !ordered {
		// A document saved before assignments had order or types. Its order is
		// a map's, so it is written alphabetically — the only stable answer —
		// and every row goes back as a string, which is what it was stored as.
		names := sortedKeys(wrapper)
		entries := make([]any, 0, len(names))
		for index, name := range names {
			entries = append(entries, map[string]any{
				"id":    fmt.Sprintf("%s-%d", node.ID, index),
				"name":  name,
				"type":  string(property.AssignmentString),
				"value": toN8NValue(wrapper[name]),
			})
		}
		written := map[string]any{
			"assignments": map[string]any{"assignments": entries},
			"options":     setOptionsToN8N(node.Parameters),
		}
		// A node that writes JSON has no assignments, and is not old.
		setIncludeToN8N(node.Parameters, written)
		setModeToN8N(node.Parameters, written)
		return written, setDuplicatesToN8N(node.Parameters, written)
	}

	entries := make([]any, 0, len(rows))
	for index, row := range rows {
		fields, ok := row.(map[string]any)
		if !ok {
			continue
		}
		identifier, _ := fields["id"].(string)
		if identifier == "" {
			identifier = fmt.Sprintf("%s-%d", node.ID, index)
		}
		declared, _ := fields["type"].(string)
		if declared == "" {
			// A row with no declared type is written as it arrives, which is
			// what n8n's `null` type does; it is also how such a row came in.
			declared = "null"
		}
		entries = append(entries, map[string]any{
			"id":    identifier,
			"name":  toN8NValue(fields["name"]),
			"type":  declared,
			"value": toN8NValue(fields["value"]),
		})
	}
	written := map[string]any{
		"assignments": map[string]any{"assignments": entries},
		"options":     setOptionsToN8N(node.Parameters),
	}
	setIncludeToN8N(node.Parameters, written)
	setModeToN8N(node.Parameters, written)
	return written, setDuplicatesToN8N(node.Parameters, written)
}

// setDuplicatesToN8N writes how often an item is repeated: this node counts the
// items that leave, and n8n the ones that are added.
func setDuplicatesToN8N(parameters, written map[string]any) []Lossy {
	count, readable := numberParameter(parameters, "duplicateCount")
	if parameters["duplicateItem"] != true || readable && count <= 1 || parameters["duplicateCount"] == nil {
		return nil
	}
	written["duplicateItem"] = true
	if readable {
		written["duplicateCount"] = count - 1
	} else if marker, isMarker := parameters["duplicateCount"].(map[string]any); isMarker {
		if fewer, scaled := scaledExpression(marker, "- 1"); scaled {
			written["duplicateCount"] = toN8NValue(fewer)
		}
	}
	return []Lossy{{
		Severity: SeverityLossy, Field: "duplicateItem",
		Reason: "this node duplicates items in every run; n8n ignores the setting in a run that was not started from its editor",
	}}
}

// setIncludeToN8N writes the include half back: includeOtherFields plus the
// include selector, so a node imported at >= 3.3 returns to the shape n8n
// reads as keep-only.
func setIncludeToN8N(parameters, written map[string]any) {
	switch textOf(parameters["include"]) {
	case "none":
		written["includeOtherFields"] = false
	case "selected":
		written["includeOtherFields"] = true
		written["include"] = "selected"
		if fields := textOf(parameters["includeFields"]); fields != "" {
			written["includeFields"] = fields
		}
	case "except":
		written["includeOtherFields"] = true
		written["include"] = "except"
		if fields := textOf(parameters["excludeFields"]); fields != "" {
			written["excludeFields"] = fields
		}
	default:
		written["includeOtherFields"] = true
	}
}

// setModeToN8N writes the mode half back: raw carries its JSON body.
func setModeToN8N(parameters, written map[string]any) {
	if textOf(parameters["mode"]) == "raw" {
		written["mode"] = "raw"
		if body, ok := parameters["jsonOutput"]; ok {
			written["jsonOutput"] = toN8NValue(body)
		}
	}
}

// setOptionsToN8N carries the options the executor honours.
func setOptionsToN8N(parameters map[string]any) map[string]any {
	options := map[string]any{}
	if stored, ok := parameters["options"].(map[string]any); ok {
		for _, key := range []string{"dotNotation", "ignoreConversionErrors", "includeBinary", "stripBinary"} {
			if value, present := stored[key]; present && value != nil {
				options[key] = value
			}
		}
	}
	return options
}

// --- IF ---------------------------------------------------------------------

// filterToKilas translates n8n's filter parameter into the shared shape.
//
// The shape is carried rather than reduced. KilasFlow's IF used to accept one
// condition over four operators, so the importer picked the first and reported
// the rest as lost — which meant an "A and B" workflow imported as "A" and ran
// happily on half its own logic. One evaluator with n8n's own shape makes the
// translation a rename rather than a decision.
func filterToKilas(value any) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	declared, ok := value.(map[string]any)
	if !ok {
		return nil, append(issues, Unsupported{Severity: SeverityBlocking, Reason: "this node has no readable conditions; set one before running the workflow"})
	}

	entries, _ := declared["conditions"].([]any)
	grouped, emptyLists := len(entries) == 0, false
	if grouped {
		// n8n v1 grouped conditions by value type instead of listing them.
		for _, group := range []string{"string", "number", "boolean", "dateTime"} {
			list, present := declared[group].([]any)
			if !present {
				continue
			}
			for _, entry := range list {
				row, _ := entry.(map[string]any)
				if row == nil {
					continue
				}
				entries = append(entries, legacyCondition(row, group))
				operation := textOf(row["operation"])
				emptyLists = emptyLists || (group == "string" || group == "number") && (operation == "isEmpty" || operation == "isNotEmpty")
			}
		}
	}
	if len(entries) == 0 {
		return nil, append(issues, Unsupported{Severity: SeverityBlocking, Reason: "this node has no readable conditions; set one before running the workflow"})
	}

	converted := make([]any, 0, len(entries))
	for index, entry := range entries {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		operator, ok := row["operator"].(map[string]any)
		if !ok {
			issues = append(issues, Unsupported{
				Field:  fmt.Sprintf("conditions[%d].operator", index),
				Reason: "this condition names no operator type and was left out",
			})
			continue
		}
		left := row["leftValue"]
		if left == nil {
			left = row["value1"]
		}
		right := row["rightValue"]
		if right == nil {
			right = row["value2"]
		}
		converted = append(converted, map[string]any{
			"id":        row["id"],
			"leftValue": fromN8NValue(left),
			"operator": map[string]any{
				"type":        operator["type"],
				"operation":   operator["operation"],
				"singleValue": operator["singleValue"] == true,
			},
			"rightValue": fromN8NValue(right),
		})
	}
	if len(converted) == 0 {
		return nil, append(issues, Unsupported{Severity: SeverityBlocking, Reason: "none of this node's conditions could be read"})
	}

	filter := map[string]any{"conditions": converted}
	if combinator, ok := declared["combinator"].(string); ok && combinator != "" {
		filter["combinator"] = combinator
	}
	// n8n's own default is case-sensitive; carrying the options rather than
	// assuming keeps a case-insensitive filter case-insensitive.
	options := map[string]any{"caseSensitive": true}
	if declaredOptions, ok := declared["options"].(map[string]any); ok {
		if sensitive, present := declaredOptions["caseSensitive"].(bool); present {
			options["caseSensitive"] = sensitive
		}
		if validation, present := declaredOptions["typeValidation"].(string); present && validation != "" {
			options["typeValidation"] = validation
		}
	}
	if emptyLists {
		options["emptyLists"] = true
	}
	stored, _ := declared["options"].(map[string]any)
	conditionsVersion(options, converted, grouped, stored["version"])
	filter["options"] = options
	return filter, issues
}

// conditionsVersion carries how the version of n8n's conditions compares, where that is
// not how this server does. They hold the version in their options, apart from that of the
// node, and n8n takes conditions without one for the first. In the grouped ones of the
// first If, Filter and Switch "equal" converts nothing.
func conditionsVersion(options map[string]any, converted []any, grouped bool, declared any) {
	version := 1.0
	if number, isNumber := numberParameter(map[string]any{"version": declared}, "version"); isNumber {
		version = number
	} else if declared != nil {
		return
	}
	for _, entry := range converted {
		condition, _ := entry.(map[string]any)
		operator, _ := condition["operator"].(map[string]any)
		kind, operation := operator["type"], textOf(operator["operation"])
		switch {
		case grouped && (operation == "equals" || operation == "notEquals"):
			options["asIs"] = true
		case kind == "number" && version < 3, kind == "boolean" && version < 2 && !grouped:
			options["version"] = max(version, 1)
		}
	}
}

// legacyCondition rewrites n8n v1's type-grouped condition as a v2 one.
//
// v1 had no operator object: the *group* was the type and `operation` sat
// beside the values. Reading it here means the evaluator sees one shape.
// The operation names are translated too: v1 `larger` is v2 `largerEquals`'s
// neighbour `bigger`, v1 `equal` is `equals`, and so on. An untranslated name
// would import cleanly and then fail the run with "not supported".
func legacyCondition(row map[string]any, group string) map[string]any {
	operation, _ := row["operation"].(string)
	if operation == "" {
		operation = legacyDefaultOperation(group)
	} else if mapped, ok := legacyOperations[operation]; ok {
		operation = mapped
	}
	// A value left at its default is not in an export: `value2` of "is true
	// equal to" is false until somebody changes it.
	value := func(key string) any {
		if held, present := row[key]; present {
			return held
		}
		return legacyValueDefault(group)
	}
	return map[string]any{
		"leftValue":  value("value1"),
		"rightValue": value("value2"),
		"operator":   map[string]any{"type": group, "operation": operation},
	}
}

// legacyOperations translates n8n v1 operation names to their v2 equivalents.
// The v2 vocabulary is the evaluator's: equals/notEquals/contains and friends
// for strings, larger/smaller/largerEqual/smallerEqual for numbers, empty and
// notEmpty for presence, after/before for dates. Only the four number names
// actually change spelling; the rest already read the same in both
// generations, and are listed so that a name v1 has and this server does not
// is visible here rather than at run time.
var legacyOperations = map[string]string{
	"equal":         "equals",
	"notEqual":      "notEquals",
	"larger":        "larger",
	"largerEqual":   "largerEqual",
	"smaller":       "smaller",
	"smallerEqual":  "smallerEqual",
	"contains":      "contains",
	"notContains":   "notContains",
	"startsWith":    "startsWith",
	"notStartsWith": "notStartsWith",
	"endsWith":      "endsWith",
	"notEndsWith":   "notEndsWith",
	"regex":         "regex",
	"notRegex":      "notRegex",
	"isEmpty":       "empty",
	"isNotEmpty":    "notEmpty",
	"after":         "after",
	"before":        "before",
}

// legacyDefaultOperation is n8n v1's per-type default when the operation is
// omitted: numbers default to `smaller`, dates to `after`, everything else to
// `equals`. The If and the Switch share these.
func legacyDefaultOperation(group string) string {
	switch group {
	case "number":
		return "smaller"
	case "dateTime":
		return "after"
	}
	return "equals"
}

// filterToN8N writes a filter as n8n's, with the version of its conditions that compares as
// this node does. settings are those of the node.
func filterToN8N(value any, settings map[string]any) map[string]any {
	if flat, isFlat := value.([]any); isFlat {
		return flatFilterToN8N(flat, "condition-")
	}
	declared, ok := value.(map[string]any)
	if !ok {
		return map[string]any{"conditions": []any{}}
	}
	entries, _ := declared["conditions"].([]any)
	converted := make([]any, 0, len(entries))
	for _, entry := range entries {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		converted = append(converted, map[string]any{
			"id":         row["id"],
			"leftValue":  toN8NValue(row["leftValue"]),
			"operator":   operatorToN8N(row["operator"]),
			"rightValue": toN8NValue(row["rightValue"]),
		})
	}
	written := map[string]any{"conditions": converted}
	if combinator, ok := declared["combinator"].(string); ok && combinator != "" {
		written["combinator"] = combinator
	}
	// Without a word about it this server converts a value before it compares
	// it, and n8n refuses one of the wrong type.
	stored, _ := declared["options"].(map[string]any)
	options := mergeOptions(maps.Clone(stored), map[string]any{"typeValidation": "loose"})
	// Of this server's own: the later versions of n8n's node don't have it.
	delete(options, "emptyLists")
	if options["version"] == nil {
		options["version"] = 2
		if !workflow.KeepsOldResults(settings) && comparesNumbers(converted) {
			options["version"] = 3
		}
	}
	written["options"] = options
	return written
}

func comparesNumbers(conditions []any) bool {
	return slices.ContainsFunc(conditions, func(entry any) bool {
		condition, _ := entry.(map[string]any)
		operator, _ := condition["operator"].(map[string]any)
		return operator["type"] == "number"
	})
}

// numberOperationsToN8N are the names version 1's conditions gave their number
// comparisons. This server still runs them under those names. n8n does not
// know them in the list of conditions an export writes, and its node then
// sends every item to false.
var numberOperationsToN8N = map[string]string{
	"larger": "gt", "largerEqual": "gte", "smaller": "lt", "smallerEqual": "lte",
}

func operatorToN8N(value any) any {
	operator, ok := value.(map[string]any)
	if !ok || operator["type"] != "number" {
		return value
	}
	renamed, legacy := numberOperationsToN8N[textOf(operator["operation"])]
	if !legacy {
		return value
	}
	operator = maps.Clone(operator)
	operator["operation"] = renamed
	return operator
}

func ifToKilas(node Node) (map[string]any, []Unsupported) {
	if emptyFilter(node.Parameters["conditions"]) {
		return map[string]any{"conditions": noConditions(node, node.Parameters["conditions"])}, nil
	}
	filter, issues := filterToKilas(node.Parameters["conditions"])
	if filter == nil {
		return map[string]any{}, issues
	}
	legacyCombinator(node, filter)
	return map[string]any{"conditions": filter}, issues
}

// legacyCombinator carries how a version 1 node joins its conditions. That
// stands beside them and not among them: `combineOperation: any` on an If and
// `combineConditions: OR` on a Filter. Both default to all of them.
func legacyCombinator(node Node, filter map[string]any) {
	if _, named := filter["combinator"]; named {
		return
	}
	if stringParameter(node.Parameters, "combineOperation") == "any" ||
		strings.EqualFold(stringParameter(node.Parameters, "combineConditions"), "or") {
		filter["combinator"] = "or"
	}
}

func ifToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written, lossy := conditionsToN8N(node, "the IF node")
	return map[string]any{"conditions": written, "options": map[string]any{}}, lossy
}

// conditionsToN8N writes a node's conditions parameter back out in either of
// the shapes it may be stored in.
//
// The flat shape is what IF stored when it accepted exactly one condition, and
// a workflow saved then still has to export. Its `field` is a path rather than
// a resolved value, so it becomes the expression n8n would have written.
func conditionsToN8N(node workflow.Node, described string) (map[string]any, []Lossy) {
	switch typed := node.Parameters["conditions"].(type) {
	case map[string]any:
		written := filterToN8N(typed, node.Settings)
		written["options"] = mergeOptions(written["options"], map[string]any{"caseSensitive": true})
		return written, nil
	case []any:
		if len(typed) == 0 {
			return map[string]any{}, []Lossy{{Field: "conditions", Reason: described + " had no condition to export"}}
		}
		return flatFilterToN8N(typed, node.ID+"-"), nil
	default:
		return map[string]any{}, []Lossy{{Field: "conditions", Reason: described + " had no condition to export"}}
	}
}

// flatFilterToN8N writes conditions of the flat shape as n8n's.
func flatFilterToN8N(conditions []any, id string) map[string]any {
	entries := make([]any, 0, len(conditions))
	for index, entry := range conditions {
		condition, _ := entry.(map[string]any)
		field, _ := condition["field"].(string)
		operation, _ := condition["operator"].(string)
		entries = append(entries, map[string]any{
			"id":         id + strconv.Itoa(index),
			"leftValue":  "={{ $json." + field + " }}",
			"rightValue": toN8NValue(condition["value"]),
			"operator":   map[string]any{"type": "string", "operation": operation},
		})
	}
	// Loose, as the field may hold a number.
	return map[string]any{
		"options":    map[string]any{"caseSensitive": true, "typeValidation": "loose", "version": 2},
		"conditions": entries,
		"combinator": "and",
	}
}

func mergeOptions(existing any, defaults map[string]any) map[string]any {
	options, _ := existing.(map[string]any)
	if options == nil {
		options = map[string]any{}
	}
	for key, value := range defaults {
		if _, present := options[key]; !present {
			options[key] = value
		}
	}
	return options
}

// --- Merge ------------------------------------------------------------------

// mergeToKilas carries n8n's Merge configuration through.
//
// It used to rewrite every mode to `append` and report an issue whose own words
// were "changes what this node does" — accurate, and useless to somebody who
// imported a `combine`-mode Merge. Every mode now has an implementation, so the
// values travel as themselves.
func mergeToKilas(node Node) (map[string]any, []Unsupported) {
	if converted, issues, legacy := legacyMergeToKilas(node); legacy {
		return converted, issues
	}
	issues := make([]Unsupported, 0)
	mode := defaultString(stringParameter(node.Parameters, "mode"), "append")
	converted := map[string]any{}

	// n8n v2 names the same family differently: `combinationMode` with
	// mergeByFields/mergeByPosition/multiplex. v3 spells it `mode: combine`
	// plus `combineBy`. Both land on the executor's mode vocabulary.
	if combination := stringParameter(node.Parameters, "combinationMode"); combination != "" {
		switch combination {
		case "mergeByFields":
			mode, converted["combineBy"] = "combine", "combineByFields"
		case "mergeByPosition":
			mode, converted["combineBy"] = "combine", "combineByPosition"
		case "multiplex":
			mode, converted["combineBy"] = "combine", "combineAll"
		default:
			issues = append(issues, Unsupported{
				Field:  "combinationMode",
				Reason: fmt.Sprintf("the n8n Merge combination mode %q has no equivalent; the node was imported as append", combination),
			})
			mode = "append"
		}
	}
	if combineBy := stringParameter(node.Parameters, "combineBy"); combineBy != "" {
		converted["combineBy"] = combineBy
		if mode == "append" {
			mode = "combine"
		}
	}
	if mode == "combine" {
		// This server's node has the way to combine as its mode, and its form
		// shows the settings of one by that.
		switch how := defaultString(stringParameter(converted, "combineBy"), nodes.MergeByFields); how {
		case nodes.MergeByFields, nodes.MergeByPosition, nodes.MergeCombineAll:
			mode = how
			delete(converted, "combineBy")
		}
	}
	converted["mode"] = mode

	if count, ok := numberParameter(node.Parameters, "numberInputs"); ok {
		converted["numberInputs"] = count
	}
	// The branch to keep: v3 `useDataOfInput`/`output` names it by input,
	// v2 `output` does too, and `chooseBranch` is the executor's own key.
	if branch, ok := numberParameter(node.Parameters, "chooseBranch"); ok {
		converted["chooseBranch"] = branch
	} else if branch, ok := numberParameter(node.Parameters, "useDataOfInput"); ok {
		converted["chooseBranch"] = branch
	} else if output := stringParameter(node.Parameters, "output"); output != "" {
		if resolved := mergeOutputBranch(output); resolved > 0 {
			converted["chooseBranch"] = float64(resolved)
		}
	}
	if mode == "chooseBranch" && stringParameter(node.Parameters, "output") == "empty" {
		issues = append(issues, mergeOnlyWaits("output"))
	}
	if joinMode := stringParameter(node.Parameters, "joinMode"); joinMode != "" {
		converted["joinMode"] = joinMode
	}
	if from := stringParameter(node.Parameters, "outputDataFrom"); from != "" {
		converted["outputDataFrom"] = from
	}

	// n8n's fields-to-match is a fixed collection of `{field1, field2}` pairs, or
	// one list of the names that both inputs have. Here it is a list of names, and
	// a second one where input 2 calls them otherwise.
	first, second := make([]string, 0, 2), make([]string, 0, 2)
	if fields, ok := node.Parameters["fieldsToMatchString"].(string); ok && strings.TrimSpace(fields) != "" {
		converted["fieldsToMatch"] = fields
		first = strings.Split(fields, ",")
	} else if collection, ok := node.Parameters["mergeByFields"].(map[string]any); ok {
		values, _ := collection["values"].([]any)
		for _, entry := range values {
			pair, _ := entry.(map[string]any)
			one, _ := pair["field1"].(string)
			other, _ := pair["field2"].(string)
			if one == "" {
				continue
			}
			first, second = append(first, one), append(second, defaultString(other, one))
		}
		mergeFieldsToKilas(converted, first, second)
	}

	// n8n keeps some of the Merge's output choice under `options`, under a name
	// that moved between versions: v3 spells it `mergeMode`, v2 `joinMode`, and v2
	// also carries the booleans `keepNonMatches` and `enrichInput2`. All of them
	// mean one thing — which items survive the join — and the executor implements
	// exactly that set as `joinMode`, so they are mapped onto it.
	//
	// They used to be parked in an `options` bag nothing read. That was worse
	// than dropping them: the keys were marked consumed, so the import report
	// stayed clean, and the unpaired items simply disappeared from the output.
	options, _ := node.Parameters["options"].(map[string]any)
	joinMode, unmapped := mergeJoinMode(options)
	switch mode {
	case nodes.MergeByPosition:
		// By position there is no match to keep or drop, only a longer
		// input whose last items have no counterpart.
		delete(converted, "joinMode")
		if optionFlag(options, "includeUnpaired") {
			converted["includeUnpaired"] = true
			if clash, _ := optionAt(options, "clashHandling", "values", "resolveClash"); clash == "addSuffix" {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "options.clashHandling",
					Reason: "besides name_1 and name_2, n8n's node gives the fields of input 2 once more without a number here; read them by their number",
				})
			}
		}
	case nodes.MergeByFields:
		if joinMode != "" {
			converted["joinMode"] = joinMode
		}
		if value := constantOrMarker(options["fuzzyCompare"]); value == true || expression.IsExpression(value) {
			converted["fuzzyCompare"] = value
		}
		if options["multipleMatches"] == nodes.MergeFirstMatch {
			converted["multipleMatches"] = nodes.MergeFirstMatch
		}
		if options["disableDotNotation"] == true {
			issues = append(issues, dotNotationIssue(append(first, second...))...)
		}
	}
	if unmapped != "" {
		issues = append(issues, Unsupported{
			Field: unmapped,
			Reason: fmt.Sprintf("the Merge output type %q is not one this server implements "+
				"(keepMatches, keepEverything, enrichInput1, enrichInput2, keepNonMatches); "+
				"the node keeps matches only, so items that do not match are not carried",
				textOf(options[strings.TrimPrefix(unmapped, "options.")])),
		})
	}
	inputs := 2
	if count, ok := numberParameter(node.Parameters, "numberInputs"); ok {
		inputs = int(count)
	}
	issues = append(issues, mergeClashToKilas(options["clashHandling"], inputs, converted)...)
	for key := range options {
		switch key {
		case "includeUnpaired", "keepNonMatches", "enrichInput2", "clashHandling", "mergeMode", "multipleMatches", "joinMode", "fuzzyCompare", "disableDotNotation":
		default:
			issues = append(issues, Unsupported{
				Field:  "options." + key,
				Reason: fmt.Sprintf("the Merge option %q has no KilasFlow equivalent and was not carried", key),
			})
		}
	}
	if mode == "combineBySql" || stringParameter(node.Parameters, "combineBy") == "combineBySql" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "mode",
			Reason: fmt.Sprintf("the n8n Merge mode %q has no KilasFlow equivalent; replace it before running the workflow", stringParameter(node.Parameters, "mode")),
		})
	}
	return converted, issues
}

// legacyMergeToKilas carries the modes that only version 1 of n8n's Merge has,
// or answers false for the ones it shares with the later versions. They went
// by without a word, and the first sign was that the workflow could not be
// activated.
func legacyMergeToKilas(node Node) (map[string]any, []Unsupported, bool) {
	lossy := func(field, reason string) []Unsupported {
		return []Unsupported{{Severity: SeverityLossy, Field: field, Reason: reason}}
	}
	// The first version compares loosely.
	byField := func(joinMode string) map[string]any {
		first, second := stringParameter(node.Parameters, "propertyName1"), stringParameter(node.Parameters, "propertyName2")
		converted := map[string]any{"mode": nodes.MergeByFields, "joinMode": joinMode, "fuzzyCompare": true}
		if first != "" {
			mergeFieldsToKilas(converted, []string{first}, []string{defaultString(second, first)})
		}
		return converted
	}
	switch stringParameter(node.Parameters, "mode") {
	case "passThrough":
		branch := max(1, mergeOutputBranch(stringParameter(node.Parameters, "output")))
		return map[string]any{"mode": "chooseBranch", "chooseBranch": float64(branch)}, nil, true
	case "wait":
		return map[string]any{"mode": "chooseBranch", "chooseBranch": 1.0}, []Unsupported{mergeOnlyWaits("mode")}, true
	case "mergeByIndex":
		converted := map[string]any{"mode": nodes.MergeByPosition, "mergeNested": false}
		switch defaultString(stringParameter(node.Parameters, "join"), "left") {
		case "inner":
			return converted, nil, true
		case "outer":
			converted["includeUnpaired"] = true
			return converted, nil, true
		}
		converted["includeUnpaired"] = true
		return converted, lossy("join", "this Merge kept every item of input 1 and as many of input 2; here the last items of input 2 pass too when it is the longer one"), true
	case "multiplex":
		return map[string]any{"mode": nodes.MergeCombineAll}, nil, true
	case "mergeByKey":
		// Each item of input 1 takes the last of its matches and stays in its place. An
		// object that both inputs have comes whole from one.
		converted := byField("enrichInput1")
		converted["multipleMatches"], converted["matchesFirst"], converted["mergeNested"] = nodes.MergeLastMatch, false, false
		switch stringParameter(node.Parameters, "overwrite") {
		case "undefined":
			converted["clash"] = nodes.MergeClashFirst
		case "blank":
			converted["clash"], converted["skipEmpty"] = nodes.MergeClashFirst, true
		}
		return converted, nil, true
	case "keepKeyMatches", "removeKeyMatches":
		converted := byField("keepMatches")
		if stringParameter(node.Parameters, "mode") == "removeKeyMatches" {
			converted["joinMode"] = "keepNonMatches"
		}
		converted["outputDataFrom"] = "input1"
		return converted, nil, true
	}
	return nil, nil, false
}

// mergeOnlyWaits is about a Merge that hands on nothing of what it waited for.
func mergeOnlyWaits(field string) Unsupported {
	return Unsupported{
		Severity: SeverityLossy, Field: field,
		Reason: "this Merge waited for its inputs and passed on a single empty item; here it passes on the items of input 1. " +
			"Put a Limit node after it if the next steps have to run once",
	}
}

// mergeClashToKilas reads what happens to two inputs with a field of the same
// name. Left alone, n8n keeps the last input's value as this server does.
func mergeClashToKilas(option any, inputs int, converted map[string]any) []Unsupported {
	wrapper, _ := option.(map[string]any)
	values, _ := wrapper["values"].(map[string]any)
	if len(values) == 0 {
		return nil
	}
	choice := stringParameter(values, "resolveClash")
	switch choice {
	case "":
	case "preferLast", fmt.Sprintf("preferInput%d", inputs):
		converted["clash"] = nodes.MergeClashLast
	case "preferInput1":
		converted["clash"] = nodes.MergeClashFirst
	case "addSuffix":
		converted["clash"] = nodes.MergeClashSuffix
		if inputs > 2 && converted["mode"] == nodes.MergeByFields {
			return []Unsupported{{
				Severity: SeverityBlocking, Field: "options.clashHandling",
				Reason: "a Merge of more than two inputs by fields can't keep both values under the number of their input here; " +
					"merge two inputs at a time, or let the value of the last input stay",
			}}
		}
	default:
		return []Unsupported{{
			Field: "options.clashHandling",
			Reason: fmt.Sprintf("where several inputs have a field of the same name, this Merge settled it by %q; here the value of the last input stays. "+
				"Rename the field with an Edit Fields node before the Merge to keep both", choice),
		}}
	}
	if choice == "addSuffix" {
		// Nothing clashes any more.
		return nil
	}
	if values["mergeMode"] == "shallowMerge" {
		converted["mergeNested"] = false
	}
	if values["overrideEmpty"] == true {
		converted["skipEmpty"] = true
	}
	return nil
}

// mergeFieldsToKilas writes the fields that two inputs are matched by, and input
// 2's names for them where they are others.
func mergeFieldsToKilas(converted map[string]any, first, second []string) {
	if len(first) == 0 {
		return
	}
	converted["fieldsToMatch"] = strings.Join(first, ",")
	if !slices.Equal(first, second) {
		converted["fieldsInInput2"] = strings.Join(second, ",")
	}
}

// mergeJoinMode reads the output choice n8n's Merge keeps under `options`, and
// names the key it could not map.
//
// Three spellings mean the same thing and moved between versions: v3's
// `mergeMode`, v2's `joinMode`, and v2's booleans — `keepNonMatches` keeps only
// what did not match, `enrichInput2` keeps input 2 whole. `includeUnpaired` is
// none of them: n8n reads it when it combines by position, and nowhere else. The executor implements exactly that set, so they are
// mapped onto its `joinMode` rather than parked in a bag nothing reads.
//
// A value this server does not implement is named rather than mapped onto the
// nearest guess: a join that silently drops items is the failure this mapping
// exists to prevent.
func mergeJoinMode(options map[string]any) (mode string, unmapped string) {
	for _, key := range []string{"mergeMode", "joinMode"} {
		value, ok := options[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			continue
		}
		if joinModeIsImplemented(value) {
			return value, ""
		}
		return "", "options." + key
	}
	switch {
	case optionFlag(options, "keepNonMatches"):
		return "keepNonMatches", ""
	case optionFlag(options, "enrichInput2"):
		return "enrichInput2", ""
	}
	return "", ""
}

// joinModeIsImplemented reports whether the merge executor implements this
// output choice. It mirrors the node's own option list.
func joinModeIsImplemented(mode string) bool {
	switch mode {
	case "keepMatches", "keepEverything", "enrichInput1", "enrichInput2", "keepNonMatches":
		return true
	}
	return false
}

// mergeOutputBranch reads n8n's v2/v3 output selector: `input1`/`input2` or a
// bare number. Zero means unrecognized rather than a valid branch.
func mergeOutputBranch(output string) int {
	trimmed := strings.TrimSpace(output)
	if strings.HasPrefix(strings.ToLower(trimmed), "input") {
		if number, err := strconv.Atoi(strings.TrimSpace(trimmed[5:])); err == nil {
			return number
		}
		return 0
	}
	if number, err := strconv.Atoi(trimmed); err == nil {
		return number
	}
	return 0
}

func mergeToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := map[string]any{
		"mode": defaultString(stringParameter(node.Parameters, "mode"), "append"),
	}
	for _, key := range []string{"combineBy", "numberInputs", "joinMode", "outputDataFrom"} {
		if value, present := node.Parameters[key]; present {
			written[key] = value
		}
	}
	// This server's node keeps the way to combine in its mode, and n8n's under
	// a key of its own.
	switch written["mode"] {
	case "combineByFields", "combineByPosition", "combineAll":
		written["mode"], written["combineBy"] = "combine", written["mode"]
	}
	if branch, present := node.Parameters["chooseBranch"]; present {
		written["useDataOfInput"] = branch
	}
	options := map[string]any{}
	if stored, ok := node.Parameters["options"].(map[string]any); ok {
		maps.Copy(options, stored)
	}
	for _, key := range []string{"includeUnpaired", "fuzzyCompare"} {
		if value := node.Parameters[key]; value == true || expression.IsExpression(value) {
			options[key] = toN8NValue(value)
		}
	}
	if clash := mergeClashToN8N(node); len(clash) > 0 {
		options["clashHandling"] = map[string]any{"values": clash}
	}
	var lossy []Lossy
	switch matches := node.Parameters["multipleMatches"]; {
	case matches == nodes.MergeLastMatch:
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "multipleMatches",
			Reason: "this Merge takes the last of several matches; n8n's gives an item for each, or the first. Sort input 2 the other way round there, and let it take the first",
		})
	case matches == nodes.MergeFirstMatch || expression.IsExpression(matches):
		options["multipleMatches"] = toN8NValue(matches)
	}
	if written["combineBy"] == nodes.MergeByFields {
		lossy = append(lossy, mergeOrderToN8N(node)...)
	}
	written["options"] = options
	if fields := stringParameter(node.Parameters, "fieldsToMatch"); fields != "" {
		names := namesBetweenCommas(fields)
		others := namesBetweenCommas(stringParameter(node.Parameters, "fieldsInInput2"))
		if len(others) != len(names) {
			others = names
		}
		values := make([]any, 0, len(names))
		for index, name := range names {
			values = append(values, map[string]any{"field1": name, "field2": others[index]})
		}
		// n8n reads the pairs only from a node set to advanced, and one list of
		// names from any other.
		written["advanced"] = true
		written["mergeByFields"] = map[string]any{"values": values}
	}
	return written, lossy
}

// mergeOrderToN8N names what this Merge can leave out and n8n's always does.
func mergeOrderToN8N(node workflow.Node) (lossy []Lossy) {
	parameters := node.Parameters
	said := func(field, reason string) {
		if value := parameters[field]; value != true && (value != nil || workflow.KeepsOldResults(node.Settings)) {
			lossy = append(lossy, Lossy{Severity: SeverityLossy, Field: field, Reason: reason})
		}
	}
	switch parameters["joinMode"] {
	case "keepEverything", "enrichInput1", "enrichInput2":
		said("matchesFirst", "this Merge can leave an item without a match in its place; n8n's gives those after the combined ones")
	case "keepNonMatches":
		if from := stringParameter(parameters, "outputDataFrom"); from == "" || from == "both" {
			said("markSource", "this Merge can leave out the field _source; n8n's adds it to each item")
		}
	}
	return lossy
}

// mergeClashToN8N is what a Merge says of fields that both inputs have.
func mergeClashToN8N(node workflow.Node) map[string]any {
	parameters := node.Parameters
	values := map[string]any{}
	switch clash := parameters["clash"]; clash {
	case nodes.MergeClashFirst:
		values["resolveClash"] = "preferInput1"
	case nodes.MergeClashLast:
		values["resolveClash"] = "preferLast"
	case nodes.MergeClashSuffix:
		values["resolveClash"] = "addSuffix"
	}
	if parameters["skipEmpty"] == true {
		values["overrideEmpty"] = true
	}
	nested, chosen := parameters["mergeNested"].(bool)
	if chosen && !nested || !chosen && workflow.KeepsOldResults(node.Settings) {
		if values["resolveClash"] != "addSuffix" {
			values["mergeMode"] = "shallowMerge"
		}
	}
	return values
}

// --- Flow control -----------------------------------------------------------

// noConditions is the filter of an If, a Filter or a rule without a condition, which
// every item passes, in n8n as here. It is an empty list because the nodes
// require the parameter. Any of no conditions is another question, and no item passes it.
func noConditions(node Node, value any) map[string]any {
	filter := map[string]any{}
	legacyCombinator(node, filter)
	if declared, _ := value.(map[string]any); declared["combinator"] == "or" || declared["combinator"] == nil && filter["combinator"] == "or" {
		return neverMatches()
	}
	return map[string]any{"combinator": "and", "conditions": []any{}}
}

// neverMatches is a filter that no item passes.
func neverMatches() map[string]any {
	return map[string]any{
		"conditions": []any{map[string]any{
			"leftValue":  false,
			"rightValue": "",
			"operator":   map[string]any{"type": "boolean", "operation": "true", "singleValue": true},
		}},
		"options": map[string]any{"caseSensitive": true},
	}
}

func filterNodeToKilas(node Node) (map[string]any, []Unsupported) {
	if emptyFilter(node.Parameters["conditions"]) {
		return map[string]any{"conditions": noConditions(node, node.Parameters["conditions"])}, nil
	}
	filter, issues := filterToKilas(node.Parameters["conditions"])
	if filter == nil {
		return map[string]any{}, issues
	}
	legacyCombinator(node, filter)
	return map[string]any{"conditions": filter}, issues
}

func filterNodeToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written, lossy := conditionsToN8N(node, "the Filter node")
	return map[string]any{"conditions": written, "options": map[string]any{}}, lossy
}

// switchToKilas carries n8n's rules, in order.
//
// The order is the contract: a Switch's outputs are positional, and a rule that
// moved would move every wire below it.
func switchToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	mode := stringParameter(node.Parameters, "mode")
	if mode == "expression" {
		if rules := switchExpressionRules(node); rules != nil {
			return map[string]any{"rules": rules}, append(issues, Unsupported{
				Severity: SeverityLossy, Field: "mode",
				Reason: "this Switch worked out the number of the output for each item, and here each output is a rule that compares that number. " +
					"A number that no output has stops the run in n8n, and here the item is dropped",
			})
		}
	}
	if mode != "" && mode != "rules" {
		return map[string]any{}, append(issues, Unsupported{
			Field:  "mode",
			Reason: fmt.Sprintf("this Switch routes by %q rather than by rules, which KilasFlow does not support; rebuild it with routing rules", mode),
		})
	}

	rules, _ := node.Parameters["rules"].(map[string]any)
	values, _ := rules["values"].([]any)
	if _, legacy := rules["rules"]; len(values) == 0 && legacy {
		// n8n's Switch v1 and v2 keep their rules under `rules.rules`.
		// Reading only the v3 shape imported those as a node with no rules
		// and one output — so every branch from output 1 onwards was held
		// back and the workflow failed with "switch rules must be a list".
		return legacySwitchToKilas(node)
	}
	if node.Parameters["rules"] == nil && node.TypeVersion >= 3 {
		// The file of a Switch that was added and never set up has no rules: n8n
		// then goes by one rule that compares nothing with nothing.
		values = []any{map[string]any{}}
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "rules",
			Reason: "this Switch has no rules of its own, so every item leaves by its first output, as in n8n; add the rules it is meant to have"})
	}
	converted, unread := make([]any, 0, len(values)), 0
	for index, entry := range values {
		rule, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if emptyFilter(rule["conditions"]) {
			built := map[string]any{"conditions": noConditions(node, rule["conditions"])}
			if name := defaultString(textOf(rule["outputKey"]), textOf(rule["renameOutput"])); name != "" {
				built["outputKey"] = name
			}
			converted = append(converted, built)
			continue
		}
		filter, ruleIssues := filterToKilas(rule["conditions"])
		for _, issue := range ruleIssues {
			if issue.Field == "" {
				issue.Severity, issue.Reason = SeverityLossy, "this rule has no readable conditions, so nothing leaves by its output until you set one"
			}
			issue.Field = strings.TrimSuffix(fmt.Sprintf("rules[%d].%s", index, issue.Field), ".")
			issues = append(issues, issue)
		}
		built := legacySwitchUnusedOutput()
		if filter != nil {
			built = map[string]any{"conditions": filter}
		} else {
			// Its output stays, and nothing leaves by it: without it every
			// output below would move up to another wire.
			unread++
		}
		if name, _ := rule["outputKey"].(string); name != "" {
			built["outputKey"] = name
		} else if name, _ := rule["renameOutput"].(string); name != "" {
			built["outputKey"] = name
		}
		converted = append(converted, built)
	}
	if len(converted) == unread {
		return map[string]any{}, append(issues, Unsupported{
			Severity: SeverityBlocking, Reason: "this Switch has no readable rules; add one before running the workflow",
		})
	}

	built := map[string]any{"rules": converted}
	fallback, fallbackField := switchFallback(node)
	switch fallback {
	case nil, "", "none":
	case "extra":
		built["fallbackOutput"] = "extra"
	default:
		// The number of an output that a rule has too, as a number or as text.
		index, readable := numberParameter(map[string]any{"index": fallback}, "index")
		if readable && index == math.Trunc(index) && index >= 0 && int(index) < len(converted) {
			built["fallbackOutput"], built["fallbackRule"] = "rule", index+1
			break
		}
		issues = append(issues, Unsupported{
			Field:  fallbackField,
			Reason: fmt.Sprintf("this Switch sent unmatched items to output %v, which it does not have; they are dropped", fallback),
		})
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		if all, _ := options["allMatchingOutputs"].(bool); all {
			built["allMatchingOutputs"] = true
		}
	}
	return built, issues
}

// switchExpressionRules are the outputs of a Switch that routes by expression,
// each as the rule that the expression gives the number of it. nil when how many
// outputs it has is not known before a run.
func switchExpressionRules(node Node) []any {
	_, declared := firstPresent(node.Parameters, "numberOutputs", "outputsAmount")
	outputs, readable := numberOrExpression(defaultValue(declared, float64(legacySwitchOutputs)))
	count, fixed := outputs.(float64)
	if !readable || !fixed || count < 1 || count > nodes.MaxSwitchOutputs {
		return nil
	}
	rules := make([]any, 0, int(count))
	for output := range int(count) {
		rules = append(rules, map[string]any{
			"outputKey": fmt.Sprintf("Output %d", output),
			"conditions": map[string]any{
				"conditions": []any{map[string]any{
					"leftValue":  fromN8NValue(node.Parameters["output"]),
					"rightValue": float64(output),
					"operator":   map[string]any{"type": "number", "operation": "equals"},
				}},
				"options": map[string]any{"caseSensitive": true, "typeValidation": "loose"},
			},
		})
	}
	return rules
}

// switchFallback reads the fallback output, which the versions keep in
// different places: v3 under `options.fallbackOutput`, v1/v2 as a top-level
// parameter. Reading only the first lost the branch unmatched items were
// supposed to take, so a legacy Switch silently dropped them.
func switchFallback(node Node) (any, string) {
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		if value := options["fallbackOutput"]; value != nil {
			return value, "options.fallbackOutput"
		}
	}
	if value := node.Parameters["fallbackOutput"]; value != nil {
		return value, "fallbackOutput"
	}
	return nil, ""
}

// legacySwitchOutputs is how many outputs n8n's Switch v1 has: always four,
// whatever its rules use.
const legacySwitchOutputs = 4

// legacySwitchToKilas translates n8n's Switch v1 and v2.
//
// Both keep the left-hand value and its type once, at node level — `value1`
// and `dataType`, which defaults to number — and each `rules.rules` row holds
// only an `operation` and a `value2`. A row is therefore the same comparison a
// v1 If condition is, and is translated by the same code (legacyCondition)
// once the node's left-hand value is put beside it. Reading `value1` and
// `dataType` from the row instead found neither, dropped every row, and cut
// every branch after the first.
//
// The versions route differently. v1 names the output in the row (`output`,
// omitted when 0, one of four fixed outputs) so several rows can share one and
// an output can have none; v2 routes a row to its own position and labels it
// `outputKey`. Both stop at the first matching row, and both send an unmatched
// item to the top-level `fallbackOutput` index, -1 meaning none.
//
// KilasFlow's Switch has one rule per output, in output order, so v1's rows
// are grouped by output: rows sharing one are OR-ed, and an output no row names
// gets a rule that never matches, which keeps the outputs after it on their
// wires.
func legacySwitchToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	dataType := defaultString(stringParameter(node.Parameters, "dataType"), "number")
	value1, present := node.Parameters["value1"]
	if !present {
		value1 = legacyValueDefault(dataType)
	}
	positional := node.TypeVersion >= 2

	rules, _ := node.Parameters["rules"].(map[string]any)
	rows, _ := rules["rules"].([]any)
	groups := map[int][]any{}
	labels := map[int]string{}
	last, reordered := -1, false
	for index, entry := range rows {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		output := index
		if !positional {
			output = 0
			if _, named := row["output"]; named {
				number, ok := numberParameter(row, "output")
				if !ok || number != float64(int(number)) || number < 0 || number >= legacySwitchOutputs {
					issues = append(issues, Unsupported{
						Field: fmt.Sprintf("rules.rules[%d].output", index),
						Reason: fmt.Sprintf("this Switch rule routes to output %v, which is not one of its four; "+
							"the rule was left out", textOf(row["output"])),
					})
					continue
				}
				output = int(number)
			}
		}
		if output < last {
			reordered = true
		}
		last = max(last, output)

		compared := map[string]any{"value1": value1, "operation": row["operation"]}
		if value2, present := row["value2"]; present {
			compared["value2"] = value2
		}
		condition := legacyCondition(compared, dataType)
		// Converted, so an expression in a legacy rule stays an expression
		// rather than arriving as the literal text `={{ … }}`.
		condition["leftValue"] = fromN8NValue(condition["leftValue"])
		condition["rightValue"] = fromN8NValue(condition["rightValue"])
		groups[output] = append(groups[output], condition)
		if name, _ := row["outputKey"].(string); name != "" {
			labels[output] = name
		}
	}
	if len(groups) == 0 {
		if len(rows) == 0 {
			return map[string]any{}, append(issues, Unsupported{
				Severity: SeverityBlocking, Reason: "this Switch has no readable rules; add one before running the workflow",
			})
		}
		return map[string]any{}, append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "rules",
			Reason: "none of this Switch's rules could be read; rebuild them before running the workflow",
		})
	}
	if reordered {
		issues = append(issues, Unsupported{
			Field: "rules",
			Reason: "this Switch's rules are not in the order of the outputs they route to; n8n tries them in " +
				"their own order and this server in output order, so an item that matches rules for two outputs " +
				"now goes to the lower one",
		})
	}

	built := map[string]any{}
	count := last + 1
	if fallback, ok := numberParameter(node.Parameters, "fallbackOutput"); ok && fallback >= 0 {
		index := int(fallback)
		switch {
		case index < count:
			built["fallbackOutput"], built["fallbackRule"] = "rule", float64(index+1)
		case positional || index >= legacySwitchOutputs:
			// v2 has an output per rule and no more, and v1 has four, so n8n
			// itself refuses to route an unmatched item here.
			issues = append(issues, Unsupported{
				Field:  "fallbackOutput",
				Reason: fmt.Sprintf("this Switch sent unmatched items to output %d, which it does not have; they are dropped", index),
			})
		default:
			// v1's fallback is one of its four fixed outputs. Past the last
			// one a rule routes to, it is exactly this server's extra output
			// once every output before it exists.
			count = index
			built["fallbackOutput"] = "extra"
		}
	}

	converted := make([]any, 0, count)
	for output := range count {
		conditions, routed := groups[output]
		if !routed {
			converted = append(converted, legacySwitchUnusedOutput())
			continue
		}
		options := map[string]any{"caseSensitive": true}
		conditionsVersion(options, conditions, true, nil)
		filter := map[string]any{"conditions": conditions, "options": options}
		if len(conditions) > 1 {
			filter["combinator"] = "or"
		}
		rule := map[string]any{"conditions": filter}
		if label := labels[output]; label != "" {
			rule["outputKey"] = label
		}
		converted = append(converted, rule)
	}
	built["rules"] = converted
	return built, issues
}

// legacyValueDefault is the value n8n uses where an export omits one of a given
// type because it is at its default: a `value1` or `value2` of an If, a Filter
// or a Switch of version 1, and a row of a Set of version 1 or 2.
func legacyValueDefault(dataType string) any {
	switch dataType {
	case "number":
		return float64(0)
	case "boolean":
		return false
	default:
		return ""
	}
}

// legacySwitchUnusedOutput is the rule for a v1 output no row routes to. It
// never matches, as nothing reached that output in n8n either; it exists so
// the outputs after it keep their positions.
func legacySwitchUnusedOutput() map[string]any {
	return map[string]any{"outputKey": "Unused", "conditions": neverMatches()}
}

// groupedRows are the rows of a list kept as it is, as an import writes it,
// or under "values", as the editor does.
func groupedRows(value any) []any {
	if wrapper, wrapped := value.(map[string]any); wrapped {
		value = wrapper["values"]
	}
	rows, _ := value.([]any)
	return rows
}

func switchToN8N(node workflow.Node) (map[string]any, []Lossy) {
	rules := groupedRows(node.Parameters["rules"])
	values := make([]any, 0, len(rules))
	for _, entry := range rules {
		rule, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		written := map[string]any{"conditions": filterToN8N(rule["conditions"], node.Settings)}
		if name, _ := rule["outputKey"].(string); name != "" {
			written["outputKey"] = name
			written["renameOutput"] = true
		}
		values = append(values, written)
	}

	options := map[string]any{}
	switch node.Parameters["fallbackOutput"] {
	case "extra":
		options["fallbackOutput"] = "extra"
	case "rule":
		options["fallbackOutput"] = 0.0
		if rule, readable := numberParameter(node.Parameters, "fallbackRule"); readable {
			options["fallbackOutput"] = rule - 1
		}
	}
	if node.Parameters["allMatchingOutputs"] == true {
		options["allMatchingOutputs"] = true
	}
	return map[string]any{
		"mode":    "rules",
		"rules":   map[string]any{"values": values},
		"options": options,
	}, nil
}

func limitToKilas(node Node) (map[string]any, []Unsupported) {
	converted := map[string]any{}
	if maximum, ok := numberOrExpression(node.Parameters["maxItems"]); ok {
		converted["maxItems"] = maximum
	}
	if keep := stringParameter(node.Parameters, "keep"); keep != "" {
		converted["keep"] = keep
	}
	return converted, nil
}

func limitToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := map[string]any{}
	for _, key := range []string{"maxItems", "keep"} {
		if value, present := node.Parameters[key]; present {
			written[key] = toN8NValue(value)
		}
	}
	return written, nil
}

// --- HTTP Request -----------------------------------------------------------

// fromN8NTree converts every value inside a nested parameter tree.
//
// fromN8NValue only reads the top level, which is right for a flat parameter
// and wrong for an option group: `options.responseHeaders.entries[0].value`
// is an expression two levels down, and leaving it unmarked exported it as the
// literal text `={{ … }}`.
func fromN8NTree(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		converted := make(map[string]any, len(typed))
		for key, nested := range typed {
			converted[key] = fromN8NTree(nested)
		}
		return converted
	case []any:
		converted := make([]any, 0, len(typed))
		for _, entry := range typed {
			converted = append(converted, fromN8NTree(entry))
		}
		return converted
	default:
		return fromN8NValue(value)
	}
}

// optionAt reads an option that n8n nests under a group in newer versions and
// wrote flat in older ones.
//
// Both spellings exist in the wild, and reading only the nested one silently
// ignored every option on a node imported from an older n8n.
func optionAt(options map[string]any, path ...string) (any, bool) {
	current := any(options)
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

// optionNumber reads a numeric option wherever its version put it.
func optionNumber(options map[string]any, path ...string) (float64, bool) {
	value, present := optionAt(options, path...)
	if !present {
		return 0, false
	}
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case string:
		return numberInText(strings.TrimSpace(typed))
	default:
		return 0, false
	}
}

// optionFlag reads a boolean option wherever its version put it.
func optionFlag(options map[string]any, path ...string) bool {
	value, present := optionAt(options, path...)
	if !present {
		return false
	}
	flag, _ := value.(bool)
	return flag
}

// httpCollection reads a name/value collection under either of the two names
// n8n gives it: the HTTP Request node's, and the HTTP Request tool's.
func httpCollection(parameters map[string]any, flag string, keys ...string) (map[string]any, bool) {
	for _, key := range keys {
		if values, ok := namedValues(parameters, flag, key); ok {
			return values, true
		}
	}
	return nil, false
}

// reportUnconsumedOptions names every option key nothing read.
//
// The importer promises never to drop a source parameter in silence, and an
// options collection is where the drops hid: the translator read six keys out
// of twenty and said nothing about the rest. `consumed` holds the keys the
// translator read, spelled as the path the choice was made at.
func reportUnconsumedOptions(options map[string]any, consumed map[string]bool, issues []Unsupported) []Unsupported {
	for _, key := range sortedKeys(options) {
		if consumed[key] || options[key] == nil {
			continue
		}
		if nested, isObject := options[key].(map[string]any); isObject {
			// An option group: walked one level deeper, because the outer
			// group being consumed is exactly how a setting two levels down
			// disappears without a word.
			for _, inner := range sortedKeys(nested) {
				child, nestsFurther := nested[inner].(map[string]any)
				if nestsFurther {
					for _, leaf := range sortedKeys(child) {
						if consumed[key+"."+inner+"."+leaf] {
							continue
						}
						issues = append(issues, Unsupported{
							Severity: SeverityDropped, Field: "options." + key + "." + inner + "." + leaf,
							Reason: fmt.Sprintf("the n8n option %q has no KilasFlow equivalent and was not carried", leaf),
						})
					}
					continue
				}
				if consumed[key+"."+inner] {
					continue
				}
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options." + key + "." + inner,
					Reason: fmt.Sprintf("the n8n option %q has no KilasFlow equivalent and was not carried", inner),
				})
			}
			continue
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("the n8n option %q has no KilasFlow equivalent and was not carried", key),
		})
	}
	return issues
}

// jsonParameters reads n8n's JSON spelling of a parameter collection.
//
// `specifyQuery: json` and `specifyHeaders: json` hold the whole collection as
// JSON text, or as an expression that builds it for each item. JSON text of
// plain values becomes the key/value collection, which the editor shows row by
// row. An expression, or text holding a list or a nested value, is carried as
// the node's own JSON field (jsonQuery / jsonHeaders), which the node resolves
// and reads per item: a key/value map cannot hold an expression that returns
// the whole object, and flattening a list into one row would send it as JSON
// text instead of a repeated name.
func jsonParameters(parameters map[string]any, key string, field string, issues []Unsupported) (map[string]any, any, []Unsupported) {
	raw, present := parameters[key]
	if !present || raw == nil {
		return nil, nil, issues
	}
	text, isText := raw.(string)
	if !isText || strings.TrimSpace(text) == "" {
		return nil, nil, issues
	}
	if strings.HasPrefix(text, "=") {
		return nil, fromN8NValue(text), issues
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, nil, append(issues, Unsupported{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("this node's JSON parameters could not be read (%v); fix the JSON before running the workflow", err),
		})
	}
	converted := make(map[string]any, len(parsed))
	for name, value := range parsed {
		switch value.(type) {
		case map[string]any, []any:
			// Kept whole as JSON text: the node sends a list as one value per
			// element, and refuses a nested object per item, as it would
			// from an expression.
			return nil, text, issues
		}
		converted[name] = fromN8NTree(value)
	}
	return converted, nil, issues
}

// httpJSONCollection carries one "Using JSON" collection: as key/value rows
// where JSON text of plain values allows it, else as the node's JSON field.
func httpJSONCollection(node Node, parameters map[string]any, jsonKey, sendKey, specifyKey, rowsKey string, issues []Unsupported) []Unsupported {
	rows, whole, issues := jsonParameters(node.Parameters, jsonKey, jsonKey, issues)
	switch {
	case whole != nil:
		parameters[sendKey] = true
		parameters[specifyKey] = nodes.HTTPSpecifyJSON
		parameters[jsonKey] = whole
	case len(rows) > 0:
		parameters[sendKey] = true
		parameters[rowsKey] = rows
	}
	return issues
}

// httpBodyFields carries n8n's key/value body parameters.
//
// Kept as a map of name → value with expression markers intact rather than
// marshalled into a JSON string. Marshalling turned `={{ $json.id }}` into the
// literal text of the marker, so a body field that was an expression arrived as
// a JSON object describing an expression.
func httpBodyFields(node Node, parameters map[string]any, issues []Unsupported) []Unsupported {
	fields, ok := namedValues(node.Parameters, "sendBody", "bodyParameters")
	issues = append(issues, computedNameIssues(node.Parameters, "sendBody", "bodyParameters")...)
	if !ok || len(fields) == 0 {
		return issues
	}
	parameters["bodyFields"] = fields
	return issues
}

func httpToKilas(node Node) (map[string]any, []Unsupported) {
	if httpBeforeVersion3(node) {
		legacy, legacyIssues := httpLegacyNode(node)
		parameters, issues := httpCurrentToKilas(legacy)
		for index := range issues {
			// "queryParameters.parameters[0]" and "jsonQuery" alike.
			field := issues[index].Field
			name, rest, _ := strings.Cut(field, ".")
			if field == "options.response.outputPropertyName" {
				issues[index].Field = "dataPropertyName"
			} else if field == "options.response.responseFormat" {
				issues[index].Field = "responseFormat"
			} else if original, renamed := httpLegacyFields[name]; renamed {
				if rest != "" {
					original += "." + strings.Replace(rest, "parameters[", "parameter[", 1)
				}
				issues[index].Field = original
			}
		}
		return parameters, append(legacyIssues, issues...)
	}
	return httpCurrentToKilas(node)
}

// httpCurrentToKilas reads the parameters the HTTP Request has had since
// version 3, and its tool form's.
func httpCurrentToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{"url": fromN8NValue(node.Parameters["url"])}
	switch method := constantOrMarker(node.Parameters["method"]).(type) {
	case map[string]any:
		// Upper-casing the template would rewrite the expression in it.
		parameters["method"] = method
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "method",
			Reason: fmt.Sprintf("this node picks its method with the expression %s, and the method here is a fixed choice; "+
				"choose one, or put an If or a Switch before one HTTP Request per method, before activating",
				shownText(stringParameter(node.Parameters, "method"))),
		})
	default:
		parameters["method"] = strings.ToUpper(defaultString(textOf(method), "GET"))
	}

	if stringParameter(node.Parameters, "specifyQuery") == "json" {
		issues = httpJSONCollection(node, parameters, "jsonQuery", "sendQuery", "specifyQuery", "queryParameters", issues)
	} else {
		if query, ok := httpCollection(node.Parameters, "sendQuery", "queryParameters", "parametersQuery"); ok {
			parameters["sendQuery"] = true
			if repeated := httpRepeatedQuery(node); repeated != nil {
				parameters["specifyQuery"], parameters["jsonQuery"] = nodes.HTTPSpecifyJSON, repeated
			} else {
				parameters["queryParameters"] = query
			}
		}
		issues = append(issues, computedNameIssues(node.Parameters, "sendQuery", "queryParameters", "parametersQuery")...)
	}

	if stringParameter(node.Parameters, "specifyHeaders") == "json" {
		issues = httpJSONCollection(node, parameters, "jsonHeaders", "sendHeaders", "specifyHeaders", "headers", issues)
	} else {
		if headers, ok := httpCollection(node.Parameters, "sendHeaders", "headerParameters", "parametersHeaders"); ok {
			parameters["sendHeaders"] = true
			parameters["headers"] = headers
		}
		issues = append(issues, computedNameIssues(node.Parameters, "sendHeaders", "headerParameters", "parametersHeaders")...)
	}

	if send, _ := node.Parameters["sendBody"].(bool); send {
		parameters["sendBody"] = true
		contentType := stringParameter(node.Parameters, "contentType")
		specifyBody := stringParameter(node.Parameters, "specifyBody")
		switch {
		case strings.Contains(contentType, "multipart"):
			// n8n's form upload: text fields and files from the item's binary
			// properties, which the node streams from binary storage.
			parameters["bodyType"] = "multipart"
			issues = httpFormPartsToKilas(node, parameters, issues)
		case contentType == "binaryData":
			// The item's binary property, streamed from binary storage as the
			// whole body. n8n's default property name is `data`, which is the
			// node's own default, so an absent name stays absent.
			parameters["bodyType"] = nodes.HTTPBodyBinary
			if field, present := node.Parameters["inputDataFieldName"]; present && field != "" {
				parameters["inputDataFieldName"] = fromN8NValue(field)
			}
		case contentType == "raw":
			parameters["bodyType"] = "raw"
			if rawContentType := stringParameter(node.Parameters, "rawContentType"); rawContentType != "" {
				parameters["rawContentType"] = fromN8NValue(rawContentType)
			}
			if body, present := node.Parameters["body"]; present {
				parameters["body"] = fromN8NValue(body)
			}
		case contentType == "form-urlencoded":
			parameters["bodyType"] = "form"
			issues = httpBodyFields(node, parameters, issues)
			if _, present := parameters["bodyFields"]; !present {
				issues = append(issues, httpFormBody(node, parameters)...)
			}
		default:
			parameters["bodyType"] = "json"
			if specifyBody == "json" {
				if body, present := node.Parameters["jsonBody"]; present {
					parameters["body"] = fromN8NValue(body)
				}
			} else {
				issues = httpBodyFields(node, parameters, issues)
				if nested := httpNestedBody(node); nested != nil {
					delete(parameters, "bodyFields")
					parameters["body"] = nested
					break
				}
				if _, present := parameters["bodyFields"]; !present {
					// No key/value body was stored either, so the node has an
					// empty body: `jsonBody` may still be there in every shape.
					if body, present := node.Parameters["jsonBody"]; present {
						parameters["body"] = fromN8NValue(body)
					}
				}
			}
		}

	}

	issues = append(issues, httpOptionsToKilas(node, parameters)...)

	issues = append(issues, httpAuthToKilas(node, parameters)...)
	return parameters, issues
}

// httpOptionsToKilas carries the request options this server implements and
// names the ones it does not.
func httpOptionsToKilas(node Node, parameters map[string]any) []Unsupported {
	options, ok := node.Parameters["options"].(map[string]any)
	if !ok || len(options) == 0 {
		// A node with no options at all still has a redirect policy, and the
		// two sides default it differently — so the default is written even
		// when there is nothing else to read.
		applyRedirectDefault(node, parameters)
		return nil
	}
	issues := make([]Unsupported, 0)
	consumed := map[string]bool{}

	// Timeout. n8n renamed this option at 4.2 and changed its unit with the
	// name: `timeout` is milliseconds, `requestTimeout` is seconds. Copying
	// either one into a seconds parameter made a 5000 ms timeout 5000 seconds
	// — clamped to the deployment's ceiling, so the node silently waited far
	// longer than its author asked for.
	if timeout, present := optionNumber(options, "timeout"); present {
		consumed["timeout"] = true
		if timeout > 0 {
			parameters["requestTimeoutSeconds"] = timeout / 1000
		}
	} else if timeout, present := optionNumber(options, "requestTimeout"); present {
		consumed["requestTimeout"] = true
		if timeout > 0 {
			parameters["requestTimeoutSeconds"] = timeout
		}
	}

	for _, path := range [][]string{{"response", "response", "neverError"}, {"response", "neverError"}, {"neverError"}} {
		if optionFlag(options, path...) {
			consumed[strings.Join(path, ".")] = true
			parameters["neverError"] = true
			break
		}
	}
	for _, path := range [][]string{{"response", "response", "responseFormat"}, {"response", "responseFormat"}, {"responseFormat"}} {
		if value, present := optionAt(options, path...); present {
			consumed[strings.Join(path, ".")] = true
			if format := textOf(value); format != "" {
				switch format {
				case "autodetect", "json", "text", "file":
					parameters["responseFormat"] = format
				default:
					issues = append(issues, Unsupported{
						Severity: SeverityBlocking, Field: "options.response.responseFormat",
						Reason: fmt.Sprintf("the n8n response format %q is not one this server reads "+
							"(autodetect, json, text, file); the response would be decoded the wrong way", format),
					})
				}
			}
			break
		}
	}
	for _, path := range [][]string{{"response", "response", "fullResponse"}, {"response", "fullResponse"}, {"fullResponse"}} {
		if optionFlag(options, path...) {
			consumed[strings.Join(path, ".")] = true
			parameters["fullResponse"] = true
			break
		}
	}
	for _, path := range [][]string{{"response", "response", "outputPropertyName"}, {"response", "outputPropertyName"}, {"outputPropertyName"}} {
		if value, present := optionAt(options, path...); present {
			consumed[strings.Join(path, ".")] = true
			if name := textOf(value); name != "" {
				parameters["outputPropertyName"] = name
			}
			break
		}
	}
	if parameters["fullResponse"] != true && parameters["responseFormat"] == "text" {
		if name := textOf(parameters["outputPropertyName"]); name != "" && name != "data" {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.response.outputPropertyName",
				Reason: fmt.Sprintf("this node put the response's text in %q; here it is in \"data\", so change the expressions that read it", name),
			})
		}
	}
	for _, path := range [][]string{{"redirect", "redirect", "followRedirects"}, {"redirect", "followRedirects"}, {"followRedirects"}} {
		if value, present := optionAt(options, path...); present {
			consumed[strings.Join(path, ".")] = true
			if flag, isFlag := value.(bool); isFlag {
				// Both values are carried. Writing only `false` meant a node
				// whose author turned redirects *on* imported as "do not
				// follow", which is the opposite of what it said — and the
				// import report stayed clean.
				parameters["followRedirects"] = flag
			}
			break
		}
	}
	for _, path := range [][]string{{"redirect", "redirect", "maxRedirects"}, {"redirect", "maxRedirects"}, {"maxRedirects"}} {
		if redirects, present := optionNumber(options, path...); present {
			consumed[strings.Join(path, ".")] = true
			if redirects > 0 {
				parameters["maxRedirects"] = redirects
			}
			break
		}
	}
	// n8n's HTTP Request follows redirects by default from v4 on, and that
	// default is what its own description declares. This server's node defaults
	// the other way, so a v4 node that never opened the redirect option — which
	// is nearly every exported one — imported as "do not follow" and stopped at
	// the first 3xx with a body its author never expected.
	applyRedirectDefault(node, parameters)

	if value, present := optionAt(options, "allowUnauthorizedCerts"); present {
		consumed["allowUnauthorizedCerts"] = true
		// Not carried, and not blocking: this server verifies every
		// certificate, which is what a public endpoint needs anyway. Only an
		// endpoint with a self-signed or private certificate fails, and the
		// note says so before the first run does. `false` asks for what
		// happens here already, so it needs no note.
		if flag, isFlag := value.(bool); !isFlag || flag {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.allowUnauthorizedCerts",
				Reason: "this node skipped TLS certificate checks; this server always verifies certificates, so the " +
					"request goes out verified, and an endpoint with a self-signed or private certificate will fail " +
					"until its certificate is trusted",
			})
		}
	}
	if value, present := optionAt(options, "queryParameterArrays"); present {
		consumed["queryParameterArrays"] = true
		// How a list in the query is written. Unset, n8n writes indices
		// (ids[0]=1), which is the node's own default, so only another
		// choice is carried.
		switch format := textOf(value); format {
		case "", nodes.HTTPQueryArraysIndices:
		case nodes.HTTPQueryArraysBrackets, nodes.HTTPQueryArraysRepeat:
			parameters["queryParameterArrays"] = format
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.queryParameterArrays",
				Reason: fmt.Sprintf("the array format %q is not one this server writes (indices, brackets, repeat); "+
					"a list in the query is written with indices (ids[0]=1&ids[1]=2)", format),
			})
		}
	}
	consumed["pagination"], consumed["batching"] = true, true
	issues = append(issues, httpPagesToKilas(options, parameters)...)
	httpBatchesToKilas(options, parameters)

	return reportUnconsumedOptions(options, consumed, issues)
}

func httpToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	parameters := map[string]any{
		"method":  defaultString(stringParameter(node.Parameters, "method"), "GET"),
		"url":     toN8NValue(node.Parameters["url"]),
		"options": httpOptionsToN8N(node.Parameters),
	}

	if enabled, _ := node.Parameters["sendQuery"].(bool); enabled {
		parameters["sendQuery"] = true
		if stringParameter(node.Parameters, "specifyQuery") == nodes.HTTPSpecifyJSON {
			parameters["specifyQuery"] = "json"
			parameters["jsonQuery"] = toN8NValue(node.Parameters["jsonQuery"])
		} else {
			parameters["queryParameters"] = n8nNamedValues(node.Parameters["queryParameters"])
		}
	}
	if enabled, _ := node.Parameters["sendHeaders"].(bool); enabled {
		parameters["sendHeaders"] = true
		if stringParameter(node.Parameters, "specifyHeaders") == nodes.HTTPSpecifyJSON {
			parameters["specifyHeaders"] = "json"
			parameters["jsonHeaders"] = toN8NValue(node.Parameters["jsonHeaders"])
		} else {
			parameters["headerParameters"] = n8nNamedValues(node.Parameters["headers"])
		}
	}
	if enabled, _ := node.Parameters["sendBody"].(bool); enabled {
		parameters["sendBody"] = true
		switch stringParameter(node.Parameters, "bodyType") {
		case "form":
			parameters["contentType"] = "form-urlencoded"
			fields, _ := node.Parameters["bodyFields"].(map[string]any)
			body := toN8NValue(node.Parameters["body"])
			if text, isText := body.(string); isText && len(fields) == 0 {
				// The whole form as one JSON object, which n8n has no field for:
				// a form there is rows, or text that is encoded already.
				if json.Unmarshal([]byte(text), &fields) != nil && strings.TrimSpace(text) != "" {
					parameters["specifyBody"], parameters["body"] = "string", body
					lossy = append(lossy, Lossy{
						Severity: SeverityBlocking, Field: "body",
						Reason: "this form body is JSON built by an expression, and n8n sends the text of a form body as it is; " +
							"in n8n, choose the fields below instead and add each one",
					})
				}
			}
			if len(fields) > 0 {
				parameters["bodyParameters"] = n8nNamedValues(fields)
			}
		case "multipart":
			parameters["contentType"] = "multipart-form-data"
			parameters["bodyParameters"] = httpFormPartsToN8N(node.Parameters["formParts"])
		case nodes.HTTPBodyBinary:
			parameters["contentType"] = "binaryData"
			field := toN8NValue(node.Parameters["inputDataFieldName"])
			if field == nil || field == "" {
				field = "data"
			}
			parameters["inputDataFieldName"] = field
		case "raw":
			parameters["contentType"] = "raw"
			if contentType := stringParameter(node.Parameters, "rawContentType"); contentType != "" {
				parameters["rawContentType"] = contentType
			}
			parameters["body"] = toN8NValue(node.Parameters["body"])
		default:
			parameters["contentType"] = "json"
			if fields, ok := node.Parameters["bodyFields"].(map[string]any); ok && len(fields) > 0 {
				parameters["specifyBody"] = "keypair"
				parameters["bodyParameters"] = n8nNamedValues(fields)
			} else {
				parameters["specifyBody"] = "json"
				parameters["jsonBody"] = toN8NValue(node.Parameters["body"])
			}
		}
	}
	httpAuthToN8N(node, parameters)
	if _, set := node.Parameters["neverError"]; set {
		lossy = append(lossy, Lossy{Field: "neverError", Reason: "n8n expresses this as an error-handling setting rather than a parameter; set \"Continue On Fail\" in n8n if it is needed"})
	}
	return parameters, lossy
}

// applyRedirectDefault writes the redirect policy an n8n HTTP Request node
// implies when its options say nothing about it.
//
// n8n's own node description defaults `followRedirects` to true from
// typeVersion 4 on, and n8n omits a parameter that holds its default, so the
// overwhelming majority of exported v4+ nodes carry no redirect option at all.
// KilasFlow's node defaults it to false, so without this the two sides disagree
// about every one of those nodes and the imported request stops at the first
// 3xx. An explicit option always wins.
func applyRedirectDefault(node Node, parameters map[string]any) {
	if _, set := parameters["followRedirects"]; set {
		return
	}
	if node.TypeVersion >= 4 {
		parameters["followRedirects"] = true
	}
}

// httpOptionsToN8N is the inverse of httpOptionsToKilas, and the same
// principle applies: an option this server read goes back where n8n keeps it,
// and an option it never had is not invented.
func httpOptionsToN8N(source map[string]any) map[string]any {
	options := map[string]any{}
	response := map[string]any{}
	if seconds, ok := source["requestTimeoutSeconds"].(float64); ok && seconds > 0 {
		// Milliseconds, which is the unit of the `timeout` spelling this export
		// writes: n8n reads it as milliseconds and changed both the name and
		// the unit at 4.2 (`requestTimeout`, seconds).
		options["timeout"] = seconds * 1000
	}
	if flag, _ := source["neverError"].(bool); flag {
		response["neverError"] = true
	}
	if format := stringParameter(source, "responseFormat"); format != "" && format != "autodetect" {
		response["responseFormat"] = format
	}
	if name := stringParameter(source, "outputPropertyName"); name != "" {
		response["outputPropertyName"] = name
	}
	if flag, set := source["fullResponse"].(bool); set && flag {
		response["fullResponse"] = true
	}
	if len(response) > 0 {
		options["response"] = map[string]any{"response": response}
	}
	redirect := map[string]any{}
	// Both values go out. Writing only `false` lost the flag in the other
	// direction: a KilasFlow node that follows redirects exported with no
	// option at all, so an n8n instance read its own default instead of the
	// node's.
	if flag, set := source["followRedirects"].(bool); set {
		redirect["followRedirects"] = flag
	}
	if redirects, ok := source["maxRedirects"].(float64); ok && redirects > 0 {
		redirect["maxRedirects"] = redirects
	}
	if len(redirect) > 0 {
		options["redirect"] = map[string]any{"redirect": redirect}
	}
	// Indices is n8n's own default, so it needs no option.
	switch format := stringParameter(source, "queryParameterArrays"); format {
	case nodes.HTTPQueryArraysBrackets, nodes.HTTPQueryArraysRepeat:
		options["queryParameterArrays"] = format
	}
	httpPagesToN8N(source, options)
	return options
}

// namedValues reads n8n's `{parameters: [{name, value}]}` collections.
//
// The HTTP Request *tool* keeps the same list under different names and a
// different wrapper key (`parametersQuery.values`, not
// `queryParameters.parameters`), and it has no sendQuery flag at all — the
// presence of the collection is the flag. Reading only the node's spelling
// imported every tool request with no query parameters and no headers.
func namedValues(parameters map[string]any, flag, key string) (map[string]any, bool) {
	wrapper, ok := parameters[key].(map[string]any)
	if !ok {
		return nil, false
	}
	if enabled, present := parameters[flag].(bool); present && !enabled {
		return nil, false
	}
	entries, ok := wrapper["parameters"].([]any)
	if !ok {
		entries, ok = wrapper["values"].([]any)
	}
	if !ok {
		return nil, false
	}
	values := map[string]any{}
	for _, entry := range entries {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		// A name an expression builds is left out, and computedNameIssues says
		// so: as a key it would be sent as the text of the expression.
		name, _ := constantOrMarker(fields["name"]).(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		values[name] = fromN8NValue(fields["value"])
	}
	if len(values) == 0 {
		return nil, false
	}
	return values, true
}

func n8nNamedValues(value any) map[string]any {
	values, _ := value.(map[string]any)
	entries := make([]any, 0, len(values))
	for _, name := range sortedKeys(values) {
		entries = append(entries, map[string]any{"name": name, "value": toN8NValue(values[name])})
	}
	return map[string]any{"parameters": entries}
}

// --- Webhook and Respond ----------------------------------------------------

func webhookToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{
		"path": strings.Trim(stringParameter(node.Parameters, "path"), "/"),
	}

	// n8n's Webhook defaults to GET, and an export omits a parameter still
	// holding its default — so a method-less webhook is a GET webhook. Reading
	// the absence as POST minted a POST-only endpoint, and every caller the
	// workflow was written for got a 404.
	method := node.Parameters["httpMethod"]
	if method == nil && node.Parameters["multipleMethods"] == true {
		// The list that switch shows has a default of its own.
		method = []any{"GET", "POST"}
	}
	switch method := method.(type) {
	case []any:
		// n8n 2.1 allows several methods on one path.
		methods := make([]any, 0, len(method))
		for _, entry := range method {
			if name := strings.ToUpper(strings.TrimSpace(textOf(entry))); name != "" {
				methods = append(methods, name)
			}
		}
		if len(methods) > 0 {
			parameters["httpMethods"] = methods
		} else {
			parameters["httpMethod"] = "GET"
		}
	case string:
		if trimmed := strings.TrimSpace(method); trimmed == "" {
			parameters["httpMethod"] = "GET"
		} else {
			parameters["httpMethod"] = strings.ToUpper(trimmed)
		}
	default:
		parameters["httpMethod"] = "GET"
	}

	// n8n keeps the response configuration in two places: two keys at the top
	// level and the rest under options. Both are read, and the options travel
	// as they are — the runtime reads the keys n8n wrote, so renaming them here
	// would break the one thing that has to line up.
	if value, present := node.Parameters["responseData"]; present {
		parameters["responseData"] = textOf(value)
	}
	if value, present := node.Parameters["responseCode"]; present {
		parameters["responseCode"] = fromN8NTree(value)
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok && len(options) > 0 {
		carried, optionIssues := webhookOptionsToKilas(options)
		parameters["options"] = carried
		issues = append(append(issues, optionIssues...), repeatedHeadersImported(options)...)
	}
	if webhookTakesBody(parameters) {
		// n8n's Webhook always hands a file over as binary data. This server's
		// does so only when it is told to, because workflows saved before it
		// could read the file from the body.
		options, _ := parameters["options"].(map[string]any)
		if options == nil {
			options = map[string]any{}
		}
		options[webhookReceivesFiles] = true
		parameters["options"] = options
	}

	switch responseMode := stringParameter(node.Parameters, "responseMode"); responseMode {
	case "responseNode":
		parameters["responseMode"] = "responseNode"
	case "lastNode":
		parameters["responseMode"] = "lastNode"
		if parameters["responseData"] == "firstEntryBinary" {
			// Left as it is, this answers with the first item's JSON and a 200.
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "responseData",
				Reason: fmt.Sprintf("this webhook answers with the last node's file (its %q property), and this server's Webhook answers with "+
					"JSON only: set Respond to a Respond to Webhook node, and end the workflow with one that responds with a binary file",
					defaultString(stringParameter(node.Parameters, "responseBinaryPropertyName"), "data")),
			})
		}
	case "", "onReceived":
		parameters["responseMode"] = "immediate"
	default:
		parameters["responseMode"] = "immediate"
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "responseMode",
			Reason: fmt.Sprintf("this webhook answers in the mode %s, which this server's Webhook does not have; it was set to answer at once, "+
				"with none of the workflow's data, so choose how it should answer before activating", shownText(responseMode)),
		})
	}

	switch authentication := stringParameter(node.Parameters, "authentication"); authentication {
	case "", "none":
		parameters["authentication"] = "none"
	case "basicAuth":
		parameters["authentication"] = "basicAuth"
		issues = append(issues, Unsupported{
			Reason: "this Webhook used n8n basic auth. Attach a KilasFlow httpBasicAuth credential before activating the workflow.",
		})
	case "headerAuth":
		parameters["authentication"] = "headerAuth"
		issues = append(issues, Unsupported{
			Reason: "this Webhook used n8n header auth. Attach a KilasFlow httpHeaderAuth credential before activating the workflow.",
		})
	case "jwtAuth":
		// Kept rather than rewritten to none. The mode is what decides which
		// credential has to be attached, and an imported endpoint that says
		// "unauthenticated" is an endpoint somebody will leave open.
		parameters["authentication"] = "jwtAuth"
		issues = append(issues, Unsupported{
			Reason: "this Webhook used n8n JWT auth. Attach a KilasFlow jwtAuth credential (Key type Passphrase or PEM key, with the matching algorithm) before activating the workflow.",
		})
	default:
		parameters["authentication"] = "none"
		issues = append(issues, Unsupported{
			Reason: fmt.Sprintf("the n8n webhook authentication mode %q is not supported; the imported webhook is unauthenticated and should be secured before activation", authentication),
		})
	}
	return parameters, issues
}

// webhookReceivesFiles is this server's Webhook option that hands a file over as
// a file. n8n has no such option: its Webhook always does.
const webhookReceivesFiles = "receiveFiles"

// webhookTakesBody reports whether a converted webhook answers a method that
// sends a body. One that only answers GET is spared an option it cannot use.
func webhookTakesBody(parameters map[string]any) bool {
	methods, isList := parameters["httpMethods"].([]any)
	if !isList {
		methods = []any{parameters["httpMethod"]}
	}
	for _, method := range methods {
		if method != "GET" && method != "HEAD" {
			return true
		}
	}
	return false
}

// webhookOptions are the options this server's Webhook reads, which are n8n's
// by the same names.
var webhookOptions = map[string]bool{
	"responseCode": true, "responseData": true, "responseHeaders": true, "noResponseBody": true,
	"allowedOrigins": true, "ipWhitelist": true, "ignoreBots": true,
	"binaryPropertyName": true,
}

// webhookOptionsToKilas carries the Webhook's options. The ones this server
// reads nothing from travel too, so an export returns them, and are named.
func webhookOptionsToKilas(options map[string]any) (map[string]any, []Unsupported) {
	carried := make(map[string]any, len(options))
	var issues []Unsupported
	for _, key := range sortedKeys(options) {
		value := options[key]
		carried[key] = fromN8NTree(value)
		if key == "responseCode" {
			// Version 2 keeps the status in a collection of its own, where a
			// webhook set to answer 201 was read as naming none.
			if code, nested := webhookResponseCode(value); nested {
				carried[key] = code
			}
		}
		if key == "rawBody" && value == true {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.rawBody",
				Reason: "this webhook also gave the request's body as it was sent, as the file data, which most use to check a signature; " +
					"here it gives only the body it read. Start with an API Endpoint node instead and choose HMAC signature, and the server checks it",
			})
			continue
		}
		if !webhookOptions[key] && value != nil && value != "" && value != false {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options." + key,
				Reason: fmt.Sprintf("this server's Webhook does not read n8n's option %q, so it changes nothing here", key),
			})
		}
	}
	return carried, issues
}

// webhookResponseCode reads version 2's {values: {responseCode, customCode}}.
func webhookResponseCode(value any) (any, bool) {
	wrapper, _ := value.(map[string]any)
	chosen, isNested := wrapper["values"].(map[string]any)
	if !isNested {
		return nil, false
	}
	raw := chosen["responseCode"]
	if raw == "customCode" {
		raw = chosen["customCode"]
	}
	code, readable := numberOrExpression(raw)
	if !readable {
		return 200.0, true
	}
	return code, true
}

// webhookMinimumVersion is the oldest n8n Webhook typeVersion that can express
// this node's method selection.
//
// `multipleMethods` and the array-valued `httpMethod` arrived in 2.1, so a node
// answering several methods exported at the 2.0 pin claimed a version whose
// node has no such parameter — n8n would read the array as a single method or
// refuse the file, and the selection was lost either way.
func webhookMinimumVersion(node workflow.Node) float64 {
	if len(webhookMethodList(node.Parameters)) > 1 {
		return 2.1
	}
	return 0
}

// webhookMethodList is the list of methods a webhook answers, or nil when it
// answers the one in its single field. That one counts unless the switch says
// the list does, and an imported node has the list alone.
func webhookMethodList(parameters map[string]any) []any {
	methods, _ := parameters["httpMethods"].([]any)
	if parameters["multipleMethods"] != true && strings.TrimSpace(stringParameter(parameters, "httpMethod")) != "" {
		return nil
	}
	return methods
}

// webhookToN8N is the exact inverse of webhookToKilas.
//
// The response mode has to be translated rather than passed through. n8n's
// enum is onReceived / lastNode / responseNode; KilasFlow calls the first of
// those `immediate`, and writing that word into an exported workflow produced a
// document n8n rejects. `defaultString` hid it, because it only substitutes
// when the value is empty and `immediate` is not empty.
func webhookToN8N(node workflow.Node) (map[string]any, []ExportIssue) {
	responseMode := "onReceived"
	switch stringParameter(node.Parameters, "responseMode") {
	case "responseNode":
		responseMode = "responseNode"
	case "lastNode":
		responseMode = "lastNode"
	case "immediate", "":
		responseMode = "onReceived"
	}
	written := map[string]any{
		"path":         stringParameter(node.Parameters, "path"),
		"responseMode": responseMode,
		"options":      map[string]any{},
	}
	if methods := webhookMethodList(node.Parameters); len(methods) > 0 {
		// n8n keeps the list in the same `httpMethod` parameter the single
		// form uses and gates it behind `multipleMethods`. Writing the array
		// without the flag produced a node n8n reads as a single method — the
		// selection was not representable in the file at all.
		written["httpMethod"] = methods
		written["multipleMethods"] = true
	} else {
		// Written explicitly rather than left to n8n's default: an imported
		// GET webhook exported without the key is a GET webhook in n8n too,
		// but saying so costs nothing and makes the round trip readable.
		written["httpMethod"] = defaultString(strings.ToUpper(stringParameter(node.Parameters, "httpMethod")), "GET")
	}
	if value, present := node.Parameters["responseData"]; present {
		written["responseData"] = textOf(value)
	}
	if value, present := node.Parameters["responseCode"]; present {
		written["responseCode"] = toN8NTree(value)
	}
	var issues []ExportIssue
	if options, ok := node.Parameters["options"].(map[string]any); ok && len(options) > 0 {
		options = maps.Clone(options)
		delete(options, webhookReceivesFiles)
		exported, _ := toN8NTree(options).(map[string]any)
		// An imported node still holds n8n's list; the editor's own field holds
		// a map, which n8n reads as no headers at all.
		if headers, ok := options["responseHeaders"].(map[string]any); ok && !expression.IsExpression(headers) && len(headers) > 0 {
			if _, listed := headers["entries"].([]any); exported != nil && !listed {
				exported["responseHeaders"], issues = headerEntriesToN8N(headers)
			}
		}
		if code, present := exported["responseCode"]; present {
			if _, nested := code.(map[string]any); !nested && code != nil {
				// The way version 2 stores a status of its author's own.
				exported["responseCode"] = map[string]any{"values": map[string]any{"responseCode": "customCode", "customCode": code}}
			}
		}
		written["options"] = exported
	}
	if authentication := stringParameter(node.Parameters, "authentication"); authentication != "" && authentication != "none" {
		written["authentication"] = authentication
	}
	return written, issues
}

// toN8NTree is the export inverse of fromN8NTree.
//
// An expression marker is itself a map, so it has to be recognised before the
// walk descends: recursing into `{mode: expression, value}` rewrote its two
// keys and handed n8n the marker object, which it reads as literal data
// (BUG-8xz9t1).
func toN8NTree(value any) any {
	if expression.IsExpression(value) {
		return toN8NValue(value)
	}
	switch typed := value.(type) {
	case map[string]any:
		converted := make(map[string]any, len(typed))
		for key, nested := range typed {
			converted[key] = toN8NTree(nested)
		}
		return converted
	case []any:
		converted := make([]any, 0, len(typed))
		for _, entry := range typed {
			converted = append(converted, toN8NTree(entry))
		}
		return converted
	default:
		return toN8NValue(value)
	}
}

// formTriggerToKilas maps n8n's Form Trigger onto this server's.
//
// The two nodes ask for the same thing in the same shape — a path, a title, a
// description, an auth mode and a list of fields — so the mapping is mostly a
// copy. The one structural difference is the field options: n8n keeps each
// choice in its own `{option}` row, and this server reads a list of strings.
func formTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{
		"path": strings.Trim(stringParameter(node.Parameters, "path"), "/"),
	}
	for _, key := range []string{"formTitle", "formDescription"} {
		if value := stringParameter(node.Parameters, key); value != "" {
			parameters[key] = fromN8NValue(value)
		}
	}
	switch responseMode := stringParameter(node.Parameters, "responseMode"); responseMode {
	case "lastNode", "responseNode":
		parameters["responseMode"] = responseMode
	default:
		// n8n's onReceived, and its absence, both mean "answer as soon as the
		// form is submitted", which this server calls immediate.
		parameters["responseMode"] = "immediate"
	}
	switch authentication := stringParameter(node.Parameters, "authentication"); authentication {
	case "basicAuth", "headerAuth":
		parameters["authentication"] = authentication
		issues = append(issues, Unsupported{
			Reason: fmt.Sprintf("this form used n8n %s auth. Attach the matching KilasFlow credential "+
				"before activating the workflow.", authentication),
		})
	default:
		parameters["authentication"] = "none"
	}

	issues = append(issues, answersByLabel(node, "formFields")...)
	if fields, fieldIssues := formFieldsToKilas(node.Parameters["formFields"], "formFields"); len(fields) > 0 || len(fieldIssues) > 0 {
		issues = append(issues, fieldIssues...)
		if len(fields) > 0 {
			parameters["formFields"] = map[string]any{"values": fields}
		}
	}

	// n8n's test mode serves the form on a different URL and does not produce a
	// production webhook; this server has one form endpoint per path.
	if mode := stringParameter(node.Parameters, "formMode"); mode == "test" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "formMode",
			Reason: "this trigger was in n8n's test mode, which serves the form at a test URL; this " +
				"server has one form endpoint, so the form answers on its production path",
		})
	}
	// The native form trigger has the same option, so it is carried rather than
	// reported: an issue here would tell the user something was lost that was
	// not.
	if value, present := node.Parameters["appendAttribution"]; present && value != nil {
		parameters["appendAttribution"] = fromN8NValue(value)
	}
	parameters["typedAnswers"] = true
	options, _ := node.Parameters["options"].(map[string]any)
	return parameters, append(issues, formTriggerOptionsToKilas(options, parameters)...)
}

// formTriggerOptionsToKilas carries the Form Trigger's options into the fields
// this node keeps them in. None of them used to be read, the list of addresses
// allowed to open the form among them.
func formTriggerOptionsToKilas(options, parameters map[string]any) []Unsupported {
	var issues []Unsupported
	carried := map[string]any{}
	for _, key := range sortedKeys(options) {
		value := constantOrMarker(options[key])
		if value == nil || value == "" {
			continue
		}
		switch key {
		case "appendAttribution", "buttonLabel":
			parameters[key] = value
		case "path":
			if text, isText := value.(string); isText && parameters["path"] == "" {
				parameters["path"] = strings.Trim(text, "/")
			}
		case "ipWhitelist", "allowedOrigins", "ignoreBots":
			carried[key] = value
		case "formSubmittedText":
			carried["responseData"] = value
		case "respondWithOptions":
			wrapper, _ := options[key].(map[string]any)
			answer, _ := wrapper["values"].(map[string]any)
			if defaultString(stringParameter(answer, "respondWith"), "text") != "text" {
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: "options.respondWithOptions",
					Reason: fmt.Sprintf("this form sends the visitor to %s after submitting, which this form trigger does not do: "+
						"end the workflow with a Form Page node that redirects there, before activating",
						shownText(textOf(answer["redirectUrl"]))),
				})
				continue
			}
			if text := constantOrMarker(answer["formSubmittedText"]); text != nil && text != "" {
				carried["responseData"] = text
			}
		case "customCss":
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.customCss",
				Reason: "this form sets custom CSS; hosted pages here are styled by the server alone, so the page keeps the standard look",
			})
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + key,
				Reason: fmt.Sprintf("the n8n Form Trigger option %q has no KilasFlow equivalent and was not carried", key),
			})
		}
	}
	if len(carried) > 0 {
		parameters["options"] = carried
	}
	return issues
}

// formTriggerToN8N writes the trigger back in n8n's shape.
func formTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{
		"path": stringParameter(node.Parameters, "path"),
	}
	for _, key := range []string{"formTitle", "formDescription"} {
		if value, present := node.Parameters[key]; present && value != nil {
			parameters[key] = toN8NValue(value)
		}
	}
	responseMode := "onReceived"
	switch stringParameter(node.Parameters, "responseMode") {
	case "lastNode":
		responseMode = "lastNode"
	case "responseNode":
		responseMode = "responseNode"
	}
	parameters["responseMode"] = responseMode
	if authentication := stringParameter(node.Parameters, "authentication"); authentication != "" && authentication != "none" {
		parameters["authentication"] = authentication
	}
	if values := formFieldsToN8N(node.Parameters["formFields"]); len(values) > 0 {
		parameters["formFields"] = map[string]any{"values": values}
	}
	options := map[string]any{}
	stored, _ := node.Parameters["options"].(map[string]any)
	for key, value := range map[string]any{
		"appendAttribution": node.Parameters["appendAttribution"], "buttonLabel": node.Parameters["buttonLabel"],
		"ipWhitelist": stored["ipWhitelist"], "ignoreBots": stored["ignoreBots"],
	} {
		if value != nil && value != "" {
			options[key] = toN8NValue(value)
		}
	}
	if text := toN8NValue(stored["responseData"]); text != nil && text != "" {
		options["respondWithOptions"] = map[string]any{"values": map[string]any{"respondWith": "text", "formSubmittedText": text}}
	}
	if len(options) > 0 {
		parameters["options"] = options
	}
	return parameters, nil
}

// formFieldsToKilas reads the field rows every n8n form declares — the Form
// Trigger's, a Form node's page and a form Wait's — into this server's rows.
//
// The two shapes match but for four things. n8n keeps each choice in its own
// `{option}` row, and this server reads a list of strings. n8n names a hidden
// field by fieldName and a block of HTML by elementName, and this server names
// every field by its label. A file field that hands its files over is an
// `upload` here, because `file` is one that puts them into the item; n8n's takes
// several files unless it says otherwise. And a block of HTML is shown here as its text
// only, which the import says, because a page that relied on its markup —
// a link, an image, a layout — will read differently.
func formFieldsToKilas(raw any, at string) ([]any, []Unsupported) {
	wrapper, ok := raw.(map[string]any)
	if !ok {
		return nil, nil
	}
	rows, _ := wrapper["values"].([]any)
	issues := make([]Unsupported, 0)
	fields := make([]any, 0, len(rows))
	for index, entry := range rows {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		field := map[string]any{}
		for _, key := range []string{"fieldLabel", "fieldType", "placeholder", "fieldValue", "html"} {
			if value, present := row[key]; present && value != nil && textOf(value) != "" {
				field[key] = fromN8NValue(value)
			}
		}
		if _, named := field["fieldLabel"]; !named {
			for _, key := range []string{"fieldName", "elementName"} {
				if value := stringParameter(row, key); value != "" {
					field["fieldLabel"] = fromN8NValue(value)
					break
				}
			}
		}
		for _, key := range []string{"requiredField", "multiselect"} {
			if value, present := row[key]; present && value != nil {
				field[key] = value
			}
		}
		if options, ok := row["fieldOptions"].(map[string]any); ok {
			if values, ok := options["values"].([]any); ok {
				choices := make([]any, 0, len(values))
				for _, choice := range values {
					option, _ := choice.(map[string]any)
					if option == nil {
						continue
					}
					if value, present := option["option"]; present && value != nil {
						choices = append(choices, fromN8NValue(value))
					}
				}
				if len(choices) > 0 {
					field["fieldOptions"] = map[string]any{"values": choices}
				}
			}
		}
		issues = append(issues, droppedFormFieldSettings(row, fmt.Sprintf("%s.values[%d]", at, index))...)
		switch field["fieldType"] {
		case "file", "fileUpload":
			field["fieldType"], field["multipleFiles"] = nodes.FormFieldUpload, true
			if several, present := row["multipleFiles"]; present && several != nil {
				field["multipleFiles"] = several
			}
			if types := row["acceptFileTypes"]; types != nil && textOf(types) != "" {
				field["acceptFileTypes"] = fromN8NValue(types)
			}
			issues = append(issues, fileDetails(fmt.Sprintf("%s.values[%d]", at, index)))
		case "html":
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: fmt.Sprintf("%s.values[%d].html", at, index),
				Reason: "this form shows a block of custom HTML; a hosted form here shows it as its text only, " +
					"so links, images and styling in it are not rendered",
			})
		}
		if len(field) == 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: fmt.Sprintf("%s.values[%d]", at, index),
				Reason: "this form field could not be read and was dropped; add it again before activating",
			})
			continue
		}
		fields = append(fields, field)
	}
	return fields, issues
}

// answersByLabel says that a form's answers arrive under the fields' labels here.
// From version 2.4 of its Form Trigger and its Form node, n8n puts an answer under
// the Custom Field Name where the field has one.
func answersByLabel(node Node, at string) []Unsupported {
	if node.TypeVersion < 2.4 {
		return nil
	}
	wrapper, _ := node.Parameters[at].(map[string]any)
	rows, _ := wrapper["values"].([]any)
	if at == "jsonOutput" {
		rows = gmailLiteralJSONRows(node.Parameters[at])
	}
	var renamed []string
	for _, entry := range rows {
		row, _ := entry.(map[string]any)
		name, label := textOf(row["fieldName"]), textOf(row["fieldLabel"])
		if name != "" && label != "" && name != label && row["fieldType"] != "hiddenField" && row["fieldType"] != "html" {
			renamed = append(renamed, fmt.Sprintf("%q is under %q", name, label))
		}
	}
	if len(renamed) == 0 {
		return nil
	}
	return []Unsupported{{
		Severity: SeverityLossy, Field: at,
		Reason: "a form here puts each answer under its field's label, where n8n uses the Custom Field Name: " +
			strings.Join(renamed, ", ") + ". Change the expressions that read those",
	}}
}

// carriedFormFieldKeys are the n8n field-row settings formFieldsToKilas
// reads; anything else on a row is named as dropped rather than lost quietly.
var carriedFormFieldKeys = map[string]bool{
	"fieldLabel": true, "fieldType": true, "placeholder": true, "fieldValue": true, "html": true,
	"fieldName": true, "elementName": true, "requiredField": true, "multiselect": true, "fieldOptions": true,
	"acceptFileTypes": true, "multipleFiles": true,
}

// droppedFormFieldSettings names the settings on one n8n field row that this
// server does not carry.
func droppedFormFieldSettings(row map[string]any, at string) []Unsupported {
	keys := make([]string, 0, len(row))
	for key, value := range row {
		if text, isText := value.(string); carriedFormFieldKeys[key] || value == nil || (isText && text == "") {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	issues := make([]Unsupported, 0, len(keys))
	for _, key := range keys {
		reason := fmt.Sprintf("the n8n form field setting %q has no KilasFlow equivalent and was not carried", key)
		issues = append(issues, Unsupported{Severity: SeverityDropped, Field: at + "." + key, Reason: reason})
	}
	return issues
}

// jsonFormFilesToKilas is what formFieldsToKilas does to a file field, for a
// form that is defined using JSON. There n8n takes one file unless the field says
// otherwise, as this server does. An expression is left as it is: what it gives
// is known only when the form is shown, and the page then reads n8n's `file` as
// this server's.
func jsonFormFilesToKilas(value any) (any, []Unsupported) {
	rows := gmailLiteralJSONRows(value)
	if rows == nil {
		if text, isText := value.(string); isText && formFileInText.MatchString(text) {
			return value, []Unsupported{{
				Severity: SeverityLossy, Field: "jsonOutput",
				Reason: "this form's JSON is made by an expression and may hold a file field, whose files then reach the workflow as " +
					"base64 text in the item; write its fieldType as \"upload\" to get them as files",
			}}
		}
		return value, nil
	}
	rows, changed := slices.Clone(rows), false
	for index, entry := range rows {
		row, _ := entry.(map[string]any)
		if row["fieldType"] != "file" {
			continue
		}
		row = maps.Clone(row)
		row["fieldType"], changed = nodes.FormFieldUpload, true
		rows[index] = row
	}
	if !changed {
		return value, nil
	}
	return gmailJSONOutput(value, rows), []Unsupported{fileDetails("jsonOutput")}
}

var formFileInText = regexp.MustCompile(`fieldType["']?\s*:\s*["']file`)

// fileDetails says how a form's file reads differently here.
func fileDetails(at string) Unsupported {
	return Unsupported{
		Severity: SeverityLossy, Field: at,
		Reason: "what this form's item says of a file is under fileName, mimeType and fileSize here, where n8n has filename, mimetype and size; " +
			"change the expressions that read those. The files themselves are in the binary fields n8n puts them in",
	}
}

// jsonFormFilesToN8N undoes jsonFormFilesToKilas.
func jsonFormFilesToN8N(value any) any {
	rows, changed := slices.Clone(gmailLiteralJSONRows(value)), false
	for index, entry := range rows {
		if row, _ := entry.(map[string]any); row["fieldType"] == nodes.FormFieldUpload {
			row = maps.Clone(row)
			row["fieldType"], changed = "file", true
			rows[index] = row
		}
	}
	if !changed {
		return value
	}
	return gmailJSONOutput(value, rows)
}

// formFieldsToN8N writes field rows back in n8n's shape, the reverse of
// formFieldsToKilas: choices as `{option}` rows, and a hidden field's or an
// HTML block's label under the name n8n reads for it.
func formFieldsToN8N(raw any) []any {
	wrapper, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	rows, _ := wrapper["values"].([]any)
	values := make([]any, 0, len(rows))
	for _, entry := range rows {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		written := map[string]any{}
		for _, key := range []string{"fieldLabel", "fieldType", "placeholder", "fieldValue", "html"} {
			if value, present := row[key]; present {
				written[key] = toN8NValue(value)
			}
		}
		for _, key := range []string{"requiredField", "multiselect"} {
			if value, present := row[key]; present {
				written[key] = value
			}
		}
		switch row["fieldType"] {
		case nodes.FormFieldUpload:
			written["fieldType"], written["multipleFiles"] = "file", false
			if several, present := row["multipleFiles"]; present {
				written["multipleFiles"] = several
			}
			if types := row["acceptFileTypes"]; types != nil && textOf(types) != "" {
				written["acceptFileTypes"] = toN8NValue(types)
			}
		case "hiddenField":
			if label, present := written["fieldLabel"]; present {
				delete(written, "fieldLabel")
				written["fieldName"] = label
			}
		case "html":
			if label, present := written["fieldLabel"]; present {
				delete(written, "fieldLabel")
				written["elementName"] = label
			}
		}
		if options, ok := row["fieldOptions"].(map[string]any); ok {
			if choices, ok := options["values"].([]any); ok {
				entries := make([]any, 0, len(choices))
				for _, choice := range choices {
					// The node's own control stores `{option}` rows and an
					// import stores the choice itself, text or an expression,
					// which is a map too; both go out as n8n's rows.
					if typed, isMap := choice.(map[string]any); isMap && !expression.IsExpression(choice) {
						choice = typed["option"]
					}
					entries = append(entries, map[string]any{"option": toN8NValue(choice)})
				}
				written["fieldOptions"] = map[string]any{"values": entries}
			}
		}
		values = append(values, written)
	}
	return values
}

// formToKilas maps n8n's Form node — a further page of a form, or its
// ending — onto this server's.
//
// The parameters are n8n's own names on both sides, so the mapping is a copy
// of the ones this server reads, with the field rows converted as the
// trigger's are. What it cannot carry it names: a page's custom CSS (a hosted
// page here is styled by this server alone) and an ending that answers with
// a file, which is refused because the run would otherwise end on a page that
// does not show what the author meant it to.
func formToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	operation := defaultString(stringParameter(node.Parameters, "operation"), "page")
	parameters := map[string]any{"operation": operation}
	switch operation {
	case "page":
		define := defaultString(stringParameter(node.Parameters, "defineForm"), "fields")
		parameters["defineForm"] = define
		if define == "json" {
			if value, present := node.Parameters["jsonOutput"]; present && value != nil {
				value, fileIssues := jsonFormFilesToKilas(value)
				issues = append(issues, fileIssues...)
				parameters["jsonOutput"] = fromN8NValue(value)
			}
			issues = append(issues, answersByLabel(node, "jsonOutput")...)
		} else {
			issues = append(issues, answersByLabel(node, "formFields")...)
		}
		fields, fieldIssues := formFieldsToKilas(node.Parameters["formFields"], "formFields")
		issues = append(issues, fieldIssues...)
		if len(fields) > 0 {
			parameters["formFields"] = map[string]any{"values": fields}
		}
	case "completion":
		respondWith := defaultString(stringParameter(node.Parameters, "respondWith"), "text")
		parameters["respondWith"] = respondWith
		for _, key := range []string{"completionTitle", "completionMessage", "redirectUrl", "responseText"} {
			if value, present := node.Parameters[key]; present && value != nil {
				parameters[key] = fromN8NValue(value)
			}
		}
		if respondWith == "returnBinary" {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "respondWith",
				Reason: "this form ending answers with a file, which a hosted form here cannot return yet; " +
					"show a completion screen instead, with a link to the file if it is stored somewhere",
			})
		}
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("the n8n Form operation %q has no equivalent here; choose a form page or a form ending", operation),
		})
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		carried := map[string]any{}
		for key, value := range options {
			switch key {
			case "formTitle", "formDescription", "buttonLabel", "appendAttribution":
				if value != nil {
					carried[key] = fromN8NValue(value)
				}
			case "customCss":
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options.customCss",
					Reason: "this form page sets custom CSS; hosted pages here are styled by the server alone, " +
						"so the page keeps the standard look",
				})
			default:
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options." + key,
					Reason: fmt.Sprintf("the n8n Form option %q has no KilasFlow equivalent and was not carried", key),
				})
			}
		}
		if len(carried) > 0 {
			parameters["options"] = carried
		}
	}
	if limited, _ := node.Parameters["limitWaitTime"].(bool); limited && operation == "page" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "limitWaitTime",
			Reason: "this form page went on without an answer after a time of its own; here it waits for as long as a run may wait, " +
				"and the run then fails. Use a Wait node that waits for a form and has a limit instead",
		})
	}
	if operation == "page" {
		options, _ := parameters["options"].(map[string]any)
		if options == nil {
			options = map[string]any{}
			parameters["options"] = options
		}
		options["typedAnswers"] = true
	}
	return parameters, issues
}

// formToN8N writes a Form node back in n8n's shape.
func formToN8N(node workflow.Node) (map[string]any, []Lossy) {
	operation := defaultString(stringParameter(node.Parameters, "operation"), "page")
	parameters := map[string]any{"operation": operation}
	if operation == "completion" {
		for _, key := range []string{"respondWith", "completionTitle", "completionMessage", "redirectUrl", "responseText"} {
			if value, present := node.Parameters[key]; present && value != nil {
				parameters[key] = toN8NValue(value)
			}
		}
	} else {
		if define := stringParameter(node.Parameters, "defineForm"); define != "" {
			parameters["defineForm"] = define
		}
		if value, present := node.Parameters["jsonOutput"]; present && value != nil {
			parameters["jsonOutput"] = jsonFormFilesToN8N(toN8NValue(value))
		}
		if values := formFieldsToN8N(node.Parameters["formFields"]); len(values) > 0 {
			parameters["formFields"] = map[string]any{"values": values}
		}
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok && len(options) > 0 {
		written := map[string]any{}
		for key, value := range options {
			if key != "typedAnswers" {
				written[key] = toN8NValue(value)
			}
		}
		if len(written) > 0 {
			parameters["options"] = written
		}
	}
	return parameters, nil
}

// errorTriggerToKilas maps n8n's Error Trigger onto this server's.
//
// The node is where an error workflow begins, and it takes nothing: the
// payload is the failed execution's, which the engine supplies. n8n's
// `workflowId` on the trigger is the id of the workflow it belongs to, which
// this server knows without being told.
func errorTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	if id := locatorName(node.Parameters["workflowId"]); id != "" {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "workflowId",
			Reason: "n8n's error trigger names the workflow it belongs to; this server reads that from " +
				"the workflow itself, so the value was not carried",
		})
	}
	return map[string]any{}, issues
}

func errorTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return map[string]any{}, nil
}

// stopAndErrorToKilas maps n8n's Stop and Error onto this server's.
//
// n8n's `errorType` picks a plain message or JSON the author typed. A document
// may also hold one of three shapes behind `errorObject`, which this server
// wrote before it knew that: a message, an object of message and description,
// or JSON.
// This server's node takes a message and, optionally, JSON text — so an object
// is serialised into that text and a plain message stays a message. The
// alternative, mapping the object mode onto the message alone, would throw away
// the description the author wrote.
func stopAndErrorToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}

	unreadable := Unsupported{
		Severity: SeverityBlocking, Field: "errorObject",
		Reason: "this node throws a JSON error object and its JSON could not be read; fix the JSON " +
			"before activating",
	}
	switch stringParameter(node.Parameters, "errorType") {
	case "errorObject":
		// n8n reads the object alone, whatever message was typed before.
		object := constantOrMarker(node.Parameters["errorObject"])
		if expression.IsExpression(object) {
			return map[string]any{"errorObject": object}, issues
		}
		if encoded := jsonText(object); encoded != "" {
			return map[string]any{"errorObject": encoded}, issues
		}
		return parameters, append(issues, unreadable)
	case "errorMessage":
		if message := node.Parameters["errorMessage"]; message != nil && message != "" {
			return map[string]any{"errorMessage": fromN8NValue(message)}, issues
		}
	}

	message, _ := node.Parameters["errorMessage"]
	if (message == nil || message == "") && stringParameter(node.Parameters, "errorObject") != "json" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "errorMessage",
			Reason: "this node stops the workflow with no message, so nothing would say why; give it a " +
				"message before activating",
		})
	} else if message != nil && message != "" {
		parameters["errorMessage"] = fromN8NValue(message)
	}

	switch mode := stringParameter(node.Parameters, "errorObject"); mode {
	case "", "message":
		// The default: the message is the whole error.
	case "object":
		described := map[string]any{}
		if value := node.Parameters["errorMessage"]; value != nil && value != "" {
			described["errorMessage"] = fromN8NValue(value)
		}
		if value := node.Parameters["errorDescription"]; value != nil && value != "" {
			described["errorDescription"] = fromN8NValue(value)
		}
		if len(described) > 0 {
			if encoded, err := json.Marshal(described); err == nil {
				parameters["errorObject"] = string(encoded)
				// The message lives in the object only. Set on its own as well,
				// it is what the node shows, and the description never is.
				delete(parameters, "errorMessage")
			}
		}
	case "json":
		value := node.Parameters["errorObjectJson"]
		if value == nil {
			value = node.Parameters["errorObject"]
		}
		if encoded := jsonText(value); encoded != "" {
			parameters["errorObject"] = encoded
		} else {
			issues = append(issues, unreadable)
		}
	default:
		issues = append(issues, Unsupported{
			Field:  "errorObject",
			Reason: fmt.Sprintf("the n8n error shape %q has no equivalent; the node throws its message only", mode),
		})
	}
	return parameters, issues
}

// jsonText renders an n8n value as JSON text, or "" when it cannot be.
//
// An expression marker is not JSON and is left to resolve at run time: the
// parameter it was written for is a string, and the evaluator produces the text
// the author's expression returns.
func jsonText(value any) string {
	if value == nil {
		return ""
	}
	if marker, ok := value.(map[string]any); ok {
		if mode, _ := marker["mode"].(string); mode == "expression" {
			return ""
		}
	}
	if text, ok := value.(string); ok {
		if strings.HasPrefix(text, "=") {
			return ""
		}
		if !json.Valid([]byte(text)) {
			return ""
		}
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func stopAndErrorToN8N(node workflow.Node) (map[string]any, []Lossy) {
	// The node reads its object only when there is no message.
	if message, template := stopText(node.Parameters["errorMessage"]); message != "" {
		if template {
			message = "=" + message
		}
		return map[string]any{"errorMessage": message}, nil
	}
	object := node.Parameters["errorObject"]
	if expression.IsExpression(object) {
		return map[string]any{"errorType": "errorObject", "errorObject": toN8NValue(object)}, nil
	}
	if text, isText := object.(string); isText {
		object = nil
		var fields map[string]any
		if json.Unmarshal([]byte(text), &fields) == nil && fields != nil {
			object = fields
		}
	}
	if fields, isObject := object.(map[string]any); isObject {
		if message := stopMessageOf(fields); message != "" {
			return map[string]any{"errorMessage": message}, nil
		}
		document, computed := stopDocument(fields)
		if computed {
			document = "=" + document
		}
		return map[string]any{"errorType": "errorObject", "errorObject": document}, nil
	}
	return map[string]any{}, []Lossy{{
		Severity: SeverityBlocking, Field: "errorMessage",
		Reason: "this node stops the workflow with no message, and n8n requires one; enter it there before running",
	}}
}

// stopText is a message of this node's as text, and whether it is a template:
// the node evaluates {{ }} in a plain text as well.
func stopText(value any) (text string, template bool) {
	if expression.IsExpression(value) {
		text, _ = value.(map[string]any)["value"].(string)
		return text, text != ""
	}
	text = strings.TrimSpace(textOf(value))
	if strings.Contains(text, "{{") {
		return strings.TrimPrefix(text, "="), true
	}
	return text, false
}

// stopMessageOf is the text the node shows for an object with one of this
// server's own names, a message or a description, which n8n does not read
// under those. It is "" for any other object. The order is the node's.
func stopMessageOf(fields map[string]any) string {
	own, _ := stopText(fields["errorMessage"])
	description, computed := stopText(fields["errorDescription"])
	if own == "" && description == "" {
		return ""
	}
	message := ""
	for _, key := range []string{"errorMessage", "message", "description", "error"} {
		text, template := stopText(fields[key])
		if text != "" {
			message, computed = text, computed || template
			break
		}
	}
	switch {
	case message == "":
		message = description
	case description != "":
		message += ": " + description
	}
	if computed {
		return "=" + message
	}
	return message
}

// stopDocument is an error object as the JSON text n8n's field holds. A field
// that is computed here is computed inside the text, which then is a template.
func stopDocument(value any) (document string, computed bool) {
	joined := func(open, end string, parts []string) string { return open + strings.Join(parts, ",") + end }
	if text, template := stopText(value); template {
		if written, err := templateAsJSON(text); err == nil {
			return written, true
		}
		value = text
	}
	switch typed := value.(type) {
	case map[string]any:
		parts := make([]string, 0, len(typed))
		for _, key := range sortedKeys(typed) {
			field, computes := stopDocument(typed[key])
			name, _ := json.Marshal(key)
			parts, computed = append(parts, string(name)+":"+field), computed || computes
		}
		return joined("{", "}", parts), computed
	case []any:
		parts := make([]string, 0, len(typed))
		for _, entry := range typed {
			field, computes := stopDocument(entry)
			parts, computed = append(parts, field), computed || computes
		}
		return joined("[", "]", parts), computed
	}
	encoded, _ := json.Marshal(value)
	return string(encoded), false
}

// templateAsJSON is a template as one that writes the JSON of what it says. An
// expression alone keeps its type; beside text it is part of the text.
func templateAsJSON(template string) (string, error) {
	const between = "\x00"
	var terms []string
	marked, err := expression.RewriteLiterals(strings.ReplaceAll(template, between, ""), func(literal string) string {
		return between + literal + between
	})
	if err != nil {
		return "", err
	}
	for index, part := range strings.Split(marked, between) {
		if index%2 == 1 {
			literal, err := segmentLiteral(part)
			if err != nil {
				return "", err
			}
			terms = append(terms, literal)
			continue
		}
		if part == "" {
			continue
		}
		bodies, err := expression.Bodies(part)
		if err != nil {
			return "", err
		}
		for _, body := range bodies {
			terms = append(terms, "(("+body+`) ?? "")`)
		}
		if part == marked && len(bodies) == 1 {
			return "{{ JSON.stringify((" + bodies[0] + ") ?? null) }}", nil
		}
	}
	return `{{ JSON.stringify("" + ` + strings.Join(terms, " + ") + ") }}", nil
}

func respondToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}
	// n8n keeps the status code under options on this node and at the top level
	// on some versions, so both are read.
	options, _ := node.Parameters["options"].(map[string]any)
	if code, ok := numberOrExpression(node.Parameters["responseCode"]); ok {
		parameters["responseCode"] = code
	} else if code, ok := numberOrExpression(options["responseCode"]); ok {
		parameters["responseCode"] = code
	}
	if body, ok := node.Parameters["responseBody"]; ok {
		parameters["responseBody"] = fromN8NValue(body)
	}
	if url, ok := node.Parameters["redirectURL"]; ok {
		parameters["redirectURL"] = fromN8NValue(url)
	}
	headers, headerIssues := responseHeaderEntries(options)
	if len(headers) > 0 {
		parameters["responseHeaders"] = headers
	}
	issues = append(append(issues, headerIssues...), repeatedHeadersImported(options)...)
	if key := stringParameter(options, "responseKey"); key != "" {
		parameters["responseKey"] = fromN8NValue(key)
	}

	switch respondWith := stringParameter(node.Parameters, "respondWith"); respondWith {
	case "":
		// n8n's own default is the first incoming item, and an export omits a
		// parameter holding its default. Reading the absence as `text` answered
		// every webhook-backed API with an empty body.
		parameters["respondWith"] = "firstIncomingItem"
	case "text", "json", "allIncomingItems", "firstIncomingItem", "noData", "redirect":
		parameters["respondWith"] = respondWith
	case "binary":
		parameters["respondWith"] = respondWith
		issues = append(issues, respondFileToKilas(node.Parameters, parameters)...)
	case "jwt":
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "respondWith",
			Reason: "responding with a signed JWT needs a signing credential type this server does not have; " +
				"build the token in a Code node and respond with text",
		})
		parameters["respondWith"] = respondWith
	default:
		issues = append(issues, Unsupported{Field: "respondWith", Reason: fmt.Sprintf(
			"the n8n Respond to Webhook mode %q has no equivalent; the node was imported as a text response", respondWith)})
		parameters["respondWith"] = "text"
	}
	// The options this node did not read are named rather than forgotten;
	// responseCode, responseHeaders and responseKey are the ones it does.
	if len(options) > 0 {
		consumed := map[string]bool{"responseCode": true, "responseHeaders": true, "responseKey": true}
		issues = reportUnconsumedOptions(options, consumed, issues)
	}
	return parameters, issues
}

// respondFileToKilas carries where a binary response finds its file.
//
// n8n chooses automatically unless told to read a named property, and an
// export omits the choice when it holds that default; the property name in
// turn defaults to "data" and is omitted the same way.
func respondFileToKilas(source, parameters map[string]any) []Unsupported {
	switch dataSource := stringParameter(source, "responseDataSource"); dataSource {
	case "", "automatic":
		parameters["responseDataSource"] = "automatic"
	case "set":
		parameters["responseDataSource"] = "set"
		parameters["inputFieldName"] = "data"
		if name, present := source["inputFieldName"]; present {
			parameters["inputFieldName"] = fromN8NValue(name)
		}
	default:
		// Blocking: guessing which file answers would return the wrong one
		// with a 200.
		parameters["responseDataSource"] = dataSource
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "responseDataSource",
			Reason: fmt.Sprintf("the binary response source %q has no equivalent; choose the item's file "+
				"automatically or name its binary property", dataSource),
		}}
	}
	return nil
}

// responseHeaderEntries reads n8n's `{entries: [{name, value}]}` header list.
//
// A name listed twice, in any spelling, keeps its last value, which is the one
// n8n sends. Set-Cookie keeps them all, in the order they were written: a login
// that sets a session and a refresh cookie lists it twice, and means both.
func responseHeaderEntries(options map[string]any) (map[string]any, []Unsupported) {
	named, issues := namedHeaderEntries(options)
	headers := make(map[string]any, len(named))
	spelled := map[string]string{}
	var cookies []any
	for _, entry := range named {
		canonical := http.CanonicalHeaderKey(strings.TrimSpace(entry.name))
		if _, seen := spelled[canonical]; !seen {
			spelled[canonical] = entry.name
		}
		value := fromN8NValue(entry.value)
		if canonical == "Set-Cookie" {
			if cookies = append(cookies, value); len(cookies) > 1 {
				value = cookies
			}
		}
		headers[spelled[canonical]] = value
	}
	return headers, issues
}

// headerEntry is one row of n8n's header list.
type headerEntry struct {
	name  string
	value any
}

// namedHeaderEntries are the rows of `options.responseHeaders` that name one,
// and what is said of a row whose name is known only when the workflow runs.
func namedHeaderEntries(options map[string]any) ([]headerEntry, []Unsupported) {
	collection, _ := options["responseHeaders"].(map[string]any)
	entries, _ := collection["entries"].([]any)
	named := make([]headerEntry, 0, len(entries))
	var issues []Unsupported
	for index, entry := range entries {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, fixed := constantOrMarker(fields["name"]).(string)
		if !fixed && fields["name"] != nil {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: fmt.Sprintf("options.responseHeaders.entries[%d].name", index),
				Reason: fmt.Sprintf("this header's name is the expression %s, and a header's name here is fixed text, so the header "+
					"was not carried", shownText(textOf(fields["name"]))),
			})
		}
		if strings.TrimSpace(name) != "" {
			named = append(named, headerEntry{name: name, value: fields["value"]})
		}
	}
	return named, issues
}

// repeatedHeadersImported says where an answer will now carry more than it did.
//
// n8n keeps the last value of a header listed twice, so the workflow has been
// answering with one cookie of the two its author wrote.
func repeatedHeadersImported(options map[string]any) []Unsupported {
	cookies := 0
	named, _ := namedHeaderEntries(options)
	for _, entry := range named {
		if http.CanonicalHeaderKey(strings.TrimSpace(entry.name)) == "Set-Cookie" {
			cookies++
		}
	}
	if cookies < 2 {
		return nil
	}
	return []Unsupported{{
		Severity: SeverityLossy, Field: "options.responseHeaders",
		Reason: "n8n sends only the last cookie of a Set-Cookie header listed twice; here every one is sent. " +
			"Remove the ones the caller should not get",
	}}
}

// repeatedHeaderNames are the names given more than once, in any spelling, of
// the headers an answer can carry several times.
func repeatedHeaderNames(names []string) []string {
	seen := map[string]int{}
	repeated := make([]string, 0)
	for _, name := range names {
		canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
		if seen[canonical]++; seen[canonical] == 2 && !webhook.SentOnce(canonical) {
			repeated = append(repeated, canonical)
		}
	}
	return repeated
}

// headerEntriesToN8N writes a header map as n8n's `{entries: [{name, value}]}`.
//
// A header sent several times becomes one row for each value. n8n reads them
// all and sends the last, which is said rather than left to be found out by a
// caller that misses its cookie.
func headerEntriesToN8N(headers map[string]any) (map[string]any, []ExportIssue) {
	entries := make([]any, 0, len(headers))
	names := make([]string, 0, len(headers))
	for _, name := range sortedKeys(headers) {
		values, isList := headers[name].([]any)
		// Numbers and objects in a list are one value, sent as JSON.
		if !isList || slices.ContainsFunc(values, func(value any) bool {
			_, text := value.(string)
			return !text && !expression.IsExpression(value)
		}) {
			values = []any{headers[name]}
		}
		for _, value := range values {
			entries = append(entries, map[string]any{"name": name, "value": toN8NValue(value)})
			names = append(names, name)
		}
	}
	var issues []ExportIssue
	if repeated := repeatedHeaderNames(names); len(repeated) > 0 {
		issues = append(issues, ExportIssue{
			Severity: SeverityLossy, Field: "options.responseHeaders",
			Reason: fmt.Sprintf("n8n sends only the last value of a header listed twice (%s)", strings.Join(repeated, ", ")),
		})
	}
	return map[string]any{"entries": entries}, issues
}

// respondToN8N writes the response mode the node actually holds.
//
// It used to write `respondWith: "text"` unconditionally, which is a value
// invented by the exporter rather than derived from the document: a node
// configured to answer with JSON came back as text. Import already accepts both
// text and json, so the inverse must distinguish them.
func respondToN8N(node workflow.Node) (map[string]any, []ExportIssue) {
	respondWith := stringParameter(node.Parameters, "respondWith")
	if respondWith == "" {
		// A node saved before respondWith existed says which it meant by the
		// shape of its body: a string is text and anything else is JSON.
		respondWith = "text"
		if body, ok := node.Parameters["responseBody"]; ok {
			if _, isText := body.(string); !isText {
				respondWith = "json"
			}
		}
	}
	parameters := map[string]any{"respondWith": respondWith, "options": map[string]any{}}
	options := map[string]any{}
	var issues []ExportIssue
	if code, ok := numberOrExpression(toN8NValue(node.Parameters["responseCode"])); ok {
		options["responseCode"] = toN8NValue(code)
	}
	if headers, ok := node.Parameters["responseHeaders"].(map[string]any); ok && len(headers) > 0 {
		options["responseHeaders"], issues = headerEntriesToN8N(headers)
	}
	if key := stringParameter(node.Parameters, "responseKey"); key != "" {
		options["responseKey"] = key
	}
	if len(options) > 0 {
		parameters["options"] = options
	}
	if body, ok := node.Parameters["responseBody"]; ok {
		parameters["responseBody"] = toN8NValue(body)
	}
	if body := node.Parameters["responseBodyJSON"]; respondWith == nodes.RespondWithJSON && body != nil && body != "" {
		// The form's own field for JSON, which the node reads first; n8n has
		// one field for both.
		parameters["responseBody"] = toN8NValue(body)
	}
	if respondWith == nodes.RespondWithEventStream {
		issues = append(issues, ExportIssue{
			Severity: SeverityBlocking, Field: "respondWith",
			Reason: "this answer keeps the connection open and sends events, which n8n's node cannot; it does not run there until you choose another answer",
		})
	}
	if url, ok := node.Parameters["redirectURL"]; ok {
		parameters["redirectURL"] = toN8NValue(url)
	}
	if respondWith == "binary" {
		if source := stringParameter(node.Parameters, "responseDataSource"); source != "" {
			parameters["responseDataSource"] = source
		}
		if name, ok := node.Parameters["inputFieldName"]; ok {
			parameters["inputFieldName"] = toN8NValue(name)
		}
	}
	return parameters, issues
}

// --- Sub-workflows ----------------------------------------------------------

func executeWorkflowToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}

	// n8n's workflowId is a resource locator, and so is this node's, so the
	// shape carries across rather than being flattened to a string. Only the
	// value is portable — a cached name or a URL means nothing on a server that
	// has never seen that n8n instance, so neither is kept.
	//
	// It always arrives in By ID mode, whatever mode it left n8n in. A list
	// selection there holds an ID from *that* instance, and this server's list
	// will never contain it — so a locator imported in list mode would render
	// as an empty picker with an invisible value behind it, which reads as "no
	// workflow chosen" rather than "the wrong workflow is chosen".
	switch locator := node.Parameters["workflowId"].(type) {
	case map[string]any:
		if mode, _ := locator["mode"].(string); mode != "" && mode != "id" && mode != "list" {
			issues = append(issues, Unsupported{Field: "workflowId", Reason: fmt.Sprintf(
				"the workflow was selected by %q, which names it on the n8n instance it came from; "+
					"set the KilasFlow workflow this should call", mode)})
		}
		parameters["workflowId"] = property.WriteLocator(property.Locator{
			Mode: "id", Value: fromN8NValue(locator["value"]),
		})
	case nil:
	default:
		parameters["workflowId"] = property.WriteLocator(property.Locator{
			Mode: "id", Value: fromN8NValue(locator),
		})
	}
	// The imported ID is n8n's, so it will not resolve here whatever mode it
	// used — unless it names the workflow it sits in, which this server's
	// evaluator resolves at run time exactly as n8n does.
	if n8nSelfWorkflowReference(node.Parameters["workflowId"]) {
		parameters["workflowId"] = property.WriteLocator(property.Locator{
			Mode: "id", Value: expressionValue(n8nSelfWorkflowTemplate),
		})
	} else {
		// Said once, on every import, rather than discovered at run time.
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "workflowId",
			Reason: "the sub-workflow is identified by its n8n workflow ID, which does not exist on this server; " +
				"set this node's Workflow to the KilasFlow workflow that should run",
		})
	}

	// n8n can also take the sub-workflow from a file on its own disk, a URL
	// or JSON typed into the node. None of them is a stored workflow, so the
	// call imports pointing at nothing it could run.
	if source := stringParameter(node.Parameters, "source"); source != "" && source != "database" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "source",
			Reason: fmt.Sprintf("the sub-workflow was taken from %q, which this server does not implement; "+
				"save that workflow here and point this node at it", source),
		})
	}

	if mode := stringParameter(node.Parameters, "mode"); mode == "each" {
		parameters["itemsPerCall"] = "eachItem"
	} else {
		parameters["itemsPerCall"] = "allItems"
	}
	// n8n's "Define using fields below" mapper — what the sub-workflow is told,
	// per item, in the caller's context. It was never read, so every modern
	// sub-workflow call sent its raw items and a sub-workflow that routes on a
	// mapped field suddenly had nothing to route on.
	if fields, _, reported := workflowInputsToKilas(node.Parameters["workflowInputs"]); !reported && len(fields) > 0 {
		parameters["inputFields"] = fields
	} else if reported {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "workflowInputs",
			Reason: "this call mapped its workflow inputs in a shape this importer does not read, so the " +
				"sub-workflow receives the incoming items unchanged: define the fields on the call again",
		})
	}
	options, _ := node.Parameters["options"].(map[string]any)
	// n8n spells "do not wait" as waitForSubWorkflow: false.
	if wait, present := options["waitForSubWorkflow"]; present && wait == false {
		parameters["mode"] = "background"
	} else {
		parameters["mode"] = "each"
	}
	return parameters, issues
}

func executeWorkflowToN8N(node workflow.Node) (map[string]any, []Lossy) {
	locator, _ := property.ReadLocator(node.Parameters["workflowId"])
	if locator.Value == nil {
		locator.Value = ""
	}
	parameters := map[string]any{
		"workflowId": map[string]any{
			property.LocatorSentinel: true,
			"mode":                   defaultString(locator.Mode, "id"),
			"value":                  toN8NValue(locator.Value),
		},
		"options": map[string]any{},
	}
	if stringParameter(node.Parameters, "itemsPerCall") == "eachItem" {
		parameters["mode"] = "each"
	}
	if mode := stringParameter(node.Parameters, "mode"); mode == "background" || mode == "fireAndForget" {
		parameters["options"] = map[string]any{"waitForSubWorkflow": false}
	}
	if fields, ok := node.Parameters["inputFields"].(map[string]any); ok && len(fields) > 0 {
		value := make(map[string]any, len(fields))
		for _, key := range sortedKeys(fields) {
			value[key] = toN8NValue(fields[key])
		}
		parameters["workflowInputs"] = map[string]any{"mappingMode": "defineBelow", "value": value}
	}
	return parameters, nil
}

func executeWorkflowTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	source := stringParameter(node.Parameters, "inputSource")
	inputs, declared := node.Parameters["workflowInputs"].(map[string]any)
	switch source {
	case "workflowInputs", "fields":
		parameters["inputSource"] = "fields"
		if declared {
			parameters["workflowInputs"] = inputs
		}
	case "":
		// n8n 1.1 made workflowInputs the default, and an export omits a
		// parameter still holding its default — so a trigger that declares the
		// fields it expects carries no inputSource at all. Reading only an
		// explicit value imported every one of those as passthrough with its
		// declarations discarded. A trigger with nothing declared is left as
		// passthrough: an empty declaration and no declaration are the same
		// tool, and claiming `fields` for it would describe a contract nobody
		// wrote.
		if declared && declaredFieldCount(inputs) > 0 {
			parameters["inputSource"] = "fields"
			parameters["workflowInputs"] = inputs
		} else {
			parameters["inputSource"] = "passthrough"
		}
	case "jsonExample":
		// The example's keys are the fields, which the caller's form lists and a
		// model is offered as the tool's arguments.
		parameters["inputSource"] = "passthrough"
		if fields := fieldsOfExample(stringParameter(node.Parameters, "jsonExample")); len(fields) > 0 {
			parameters["inputSource"] = "fields"
			parameters["workflowInputs"] = map[string]any{"values": fields}
		}
	default:
		parameters["inputSource"] = "passthrough"
	}
	return parameters, nil
}

// fieldsOfExample declares one field for each key of a JSON example.
func fieldsOfExample(example string) []any {
	var object map[string]any
	if json.Unmarshal([]byte(example), &object) != nil {
		return nil
	}
	fields := make([]any, 0, len(object))
	for _, name := range sortedKeys(object) {
		kind := "any"
		switch object[name].(type) {
		case string:
			kind = "string"
		case float64:
			kind = "number"
		case bool:
			kind = "boolean"
		case []any:
			kind = "array"
		case map[string]any:
			kind = "object"
		}
		fields = append(fields, map[string]any{"name": name, "type": kind})
	}
	return fields
}

// declaredFieldCount counts the entries of an n8n `{values: [{name, type}]}`
// declaration.
func declaredFieldCount(inputs map[string]any) int {
	values, _ := inputs["values"].([]any)
	return len(values)
}

func executeWorkflowTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	if stringParameter(node.Parameters, "inputSource") != "fields" {
		return map[string]any{"inputSource": "passthrough"}, nil
	}
	parameters := map[string]any{"inputSource": "workflowInputs"}
	if inputs, ok := node.Parameters["workflowInputs"].(map[string]any); ok {
		parameters["workflowInputs"] = inputs
	}
	return parameters, nil
}

// --- Schedule ---------------------------------------------------------------

// scheduleToKilas carries a Schedule Trigger's whole rule across.
//
// The rule shape is identical on both sides, so the import is a copy rather
// than a translation — which is the point of having adopted n8n's shape for the
// node rather than inventing one. What the import still owes the user is a
// statement of every place the two schedulers disagree, and that is what the
// diagnostics below are.
//
// Before this, the importer returned on the first interval carrying a cron
// expression and silently dropped every other one, so a rule saying "09:00 and
// 17:00" arrived as one of the two, and a rule built entirely in n8n's visual
// builder arrived as hourly.
func scheduleToKilas(node Node) (map[string]any, []Unsupported) {
	rule, _ := node.Parameters["rule"].(map[string]any)
	entries, _ := rule["interval"].([]any)
	issues := make([]Unsupported, 0)
	for field, value := range map[string]any{"rule": node.Parameters["rule"], "rule.interval": rule["interval"]} {
		if isMarkedExpression(value) {
			// Every day at midnight, the default below, is not what it says.
			return map[string]any{"rule": map[string]any{"interval": []any{}}},
				append(issues, unfixedTime(field, "this schedule", value))
		}
	}

	kept := make([]any, 0, len(entries))
	read := 0
	for index, entry := range entries {
		written, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		read++
		fields, unfixed := fixedTrigger(written, fmt.Sprintf("rule.interval[%d]", index),
			fmt.Sprintf("trigger rule %d", index+1), "field", scheduleRuleFields)
		if len(unfixed) > 0 {
			issues = append(issues, unfixed...)
			continue
		}
		interval := scheduler.ReadRule(map[string]any{"interval": []any{fields}})[0]
		if err := interval.Validate(); err != nil {
			issues = append(issues, Unsupported{
				Field:  "rule.interval",
				Reason: fmt.Sprintf("trigger rule %d (%s) is out of range and was dropped: %v", index+1, interval.Field, err),
			})
			continue
		}
		if note := interval.Anchoring(); note != "" {
			// Named rather than absorbed: the schedule still runs at the right
			// time on the right kind of day, and only which of them is chosen
			// differs. That is a difference the author can accept once they
			// are told about it, and cannot if they are not.
			issues = append(issues, Unsupported{
				Field:  "rule.interval",
				Reason: fmt.Sprintf("trigger rule %d: %s", index+1, note),
			})
		}
		kept = append(kept, fields)
	}
	if read == 0 {
		// A trigger with no rule at all is n8n's default, which is every day.
		return map[string]any{"rule": map[string]any{"interval": []any{
			map[string]any{"field": scheduler.FieldDays, "daysInterval": float64(1),
				"triggerAtHour": float64(0), "triggerAtMinute": float64(0)},
		}}}, nil
	}
	return map[string]any{"rule": map[string]any{"interval": kept}}, issues
}

// intervalToMap renders a decoded interval back into the stored shape, for the
// legacy triggers, whose own shape is another one.
func intervalToMap(interval scheduler.Interval) map[string]any {
	fields := map[string]any{"field": interval.Field}
	for key, value := range map[string]int{
		"secondsInterval": interval.SecondsInterval, "minutesInterval": interval.MinutesInterval,
		"hoursInterval": interval.HoursInterval, "daysInterval": interval.DaysInterval,
		"weeksInterval": interval.WeeksInterval, "monthsInterval": interval.MonthsInterval,
	} {
		if value > 0 {
			fields[key] = float64(value)
		}
	}
	switch interval.Field {
	case scheduler.FieldCronExpression:
		fields["expression"] = interval.Expression
	case scheduler.FieldMonths:
		fields["triggerAtDayOfMonth"] = float64(interval.TriggerAtDayOfMonth)
	case scheduler.FieldWeeks:
		days := make([]any, 0, len(interval.TriggerAtDay))
		for _, day := range interval.TriggerAtDay {
			days = append(days, float64(day))
		}
		fields["triggerAtDay"] = days
	}
	if interval.Field != scheduler.FieldCronExpression {
		fields["triggerAtHour"] = float64(interval.TriggerAtHour)
		fields["triggerAtMinute"] = float64(interval.TriggerAtMinute)
	}
	return fields
}

func scheduleToN8N(node workflow.Node) (map[string]any, []Lossy) {
	if rule, ok := node.Parameters["rule"].(map[string]any); ok {
		if entries, ok := rule["interval"].([]any); ok && len(entries) > 0 {
			return map[string]any{"rule": map[string]any{"interval": entries}}, nil
		}
	}
	// A node saved before Trigger Rules carries one cron string. Exporting it
	// as a custom interval is exact: that is what a custom interval is.
	return map[string]any{
		"rule": map[string]any{
			"interval": []any{map[string]any{
				"field":      scheduler.FieldCronExpression,
				"expression": defaultString(stringParameter(node.Parameters, "cron"), "0 * * * *"),
			}},
		},
	}, nil
}

// --- The legacy Cron and Interval triggers -----------------------------------
//
// n8n hides both — the Schedule Trigger replaced them — but the workflows
// that still use them are among the most-viewed templates there are, and the
// Schedule Trigger runs every schedule either of them could express. The
// translators below read each node's own parameter shape from n8n's Cron and
// Interval node definitions; the mapped node is the same kilasflow.schedule a
// Schedule Trigger imports as, so everything downstream — validation, the
// editor, export — is the one path that already exists.

// cronToKilas carries the legacy Cron node's trigger times onto a Schedule
// rule.
//
// The Cron node stores its times as a list of items, each a mode plus that
// mode's fields (`{mode: "everyDay", hour: 9, minute: 30}`, `{mode: "custom",
// cronExpression: "0 12 * * *"}`), where the Schedule Trigger stores one rule
// of intervals. The translation is one mode to one interval, validated by the
// scheduler's own ranges exactly as a Schedule Trigger's rule is, so an entry
// this server cannot schedule is dropped and named rather than silently
// mis-scheduled.
//
// Every default is n8n's own (scheduler.ReadTriggerTime holds them): a mode
// the item leaves out is everyDay, an hour left out is 14, and an everyX
// without a unit or value means every 2 hours. Applying them is what makes the
// import match what n8n actually ran, because n8n omits a parameter held at
// its default when it saves the workflow.
func cronToKilas(node Node) (map[string]any, []Unsupported) {
	wrapper, _ := node.Parameters["triggerTimes"].(map[string]any)
	entries, _ := wrapper["item"].([]any)
	if len(entries) == 0 {
		// The parameter's default is one everyDay item at 14:00; a workflow
		// with no items at all is that untouched default.
		entries = []any{map[string]any{"mode": "everyDay"}}
	}

	issues := make([]Unsupported, 0)
	intervals := make([]any, 0, len(entries))
	for index, entry := range entries {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		fields, unfixed := fixedTrigger(fields, fmt.Sprintf("triggerTimes.item[%d]", index),
			fmt.Sprintf("trigger time %d", index+1), "mode", cronTimeFields)
		if len(unfixed) > 0 {
			issues = append(issues, unfixed...)
			continue
		}
		interval, note, err := cronInterval(fields)
		if err == nil {
			err = interval.Validate()
		}
		if err != nil {
			issues = append(issues, Unsupported{
				Field:  "triggerTimes",
				Reason: fmt.Sprintf("trigger time %d is out of range and was dropped: %v", index+1, err),
			})
			continue
		}
		intervals = append(intervals, intervalToMap(interval))
		if note != "" {
			issues = append(issues, Unsupported{
				Field:  "triggerTimes",
				Reason: fmt.Sprintf("trigger time %d: %s", index+1, note),
			})
		}
	}
	return map[string]any{"rule": map[string]any{"interval": intervals}}, issues
}

// cronInterval decodes one Cron trigger time into a schedule interval and
// reports how the two schedulers differ. The reader, n8n's defaults included,
// is the one a polling trigger's Poll Times go through: n8n keeps both in the
// same shape.
func cronInterval(fields map[string]any) (scheduler.Interval, string, error) {
	interval, err := scheduler.ReadTriggerTime(fields)
	if err != nil {
		return interval, "", err
	}

	// Every non-custom cron n8n builds from these items starts at a randomly
	// chosen second, so two workflows with the same time do not fire together.
	// Cron has no such offset: the imported schedule fires exactly on the
	// calendar, which is a difference the author should hear about once
	// rather than never.
	note := ""
	if interval.Field != scheduler.FieldCronExpression {
		note = "n8n offset this time by a randomly chosen second so instances do not fire together; the imported schedule fires exactly on the calendar instead"
	}
	if interval.Field == scheduler.FieldHours && interval.Every() > 1 {
		// This node begins again at midnight. The Schedule trigger would count on.
		spec, err := interval.Cron()
		return scheduler.Interval{Field: scheduler.FieldCronExpression, Expression: spec}, note, err
	}
	return interval, note, nil
}

// intervalToKilas carries the legacy Interval node onto a Schedule rule.
//
// The node is one interval and one unit, which is exactly what a seconds,
// minutes or hours interval is. The scheduler's own ranges decide whether the
// value can run: the Interval node accepted any positive number (every 90
// minutes, every 2 hours), and a value outside the range would otherwise be
// scheduled as something its author never wrote.
func intervalToKilas(node Node) (map[string]any, []Unsupported) {
	empty := map[string]any{"rule": map[string]any{"interval": []any{}}}
	amount, unitValue := settledValue(node.Parameters["interval"]), settledValue(node.Parameters["unit"])
	var unfixed []Unsupported
	if !fixedTime("interval", amount) {
		unfixed = append(unfixed, unfixedTime("interval", "this trigger", node.Parameters["interval"]))
	}
	if !fixedTime("unit", unitValue) {
		unfixed = append(unfixed, unfixedTime("unit", "this trigger", node.Parameters["unit"]))
	}
	if len(unfixed) > 0 {
		return empty, unfixed
	}
	value := schedulerWhole(amount)
	if value <= 0 {
		value = 1
	}
	unit := defaultString(textOf(unitValue), "seconds")
	interval := scheduler.Interval{}
	switch unit {
	case "minutes":
		interval = scheduler.Interval{Field: scheduler.FieldMinutes, MinutesInterval: value}
	case "hours":
		interval = scheduler.Interval{Field: scheduler.FieldHours, HoursInterval: value}
	default:
		interval = scheduler.Interval{Field: scheduler.FieldSeconds, SecondsInterval: value}
	}
	if err := interval.Validate(); err != nil {
		return empty, []Unsupported{{
			Severity: SeverityBlocking, Field: "interval",
			Reason: fmt.Sprintf("this node triggered every %d %s, which the scheduler cannot express (each unit runs up to one below the next one: %v); "+
				"the rule was imported empty and the workflow cannot run until it is rescheduled", value, unit, err),
		}}
	}
	return map[string]any{"rule": map[string]any{"interval": []any{intervalToMap(interval)}}}, nil
}

// schedulerWhole reads a number the file may have written as a number or a
// string, yielding zero when it is neither. The scheduler's own whole() is
// unexported, and the cron node's fields cross as either spelling.
func schedulerWhole(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0
		}
		return parsed
	default:
		return 0
	}
}

// --- Date & Time and Wait ---------------------------------------------------
//
// The vendored reference checkout carries only four node sources — HttpRequest,
// If, Schedule and Set — so these two are mapped from n8n's published parameter
// surface rather than from its code. That is stated here because it changes how
// the mapping is written: every key it does not recognise produces a named
// diagnostic instead of being assumed away, so a workflow that used something
// this pair got wrong says so on import rather than running differently.

// dateTimeToKilas maps n8n's Date & Time node, which has two quite different
// generations under one type.
//
// v1 has an `action` of format-or-calculate; v2 replaced it with the operation
// set this node implements. They are told apart structurally — by which key is
// present — rather than by typeVersion, because a hand-written or
// partially-migrated document can carry either.
func dateTimeToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}
	options, _ := node.Parameters["options"].(map[string]any)
	operation := defaultString(stringParameter(node.Parameters, "operation"), "getCurrentDate")
	// v1 is detected by typeVersion, not by the `action` key: a v1 node at
	// the default action stores no `action` at all, and keying on it imports
	// a "format MMMM DD YYYY" node as "get current date".
	if action, isV1 := node.Parameters["action"].(string); isV1 || node.TypeVersion < 2 {
		switch action {
		case "", "format":
			parameters["operation"] = "formatDate"
			parameters["date"] = fromN8NValue(node.Parameters["value"])
			// The first choice of n8n's list, which an export leaves out. A
			// custom format left empty is Moment's own ISO text.
			layout := constantOrMarker(node.Parameters["toFormat"])
			if number, isNumber := layout.(float64); isNumber {
				layout = textOf(number)
			}
			if layout == nil || layout == "" {
				layout = "MM/DD/YYYY"
				if node.Parameters["custom"] == true {
					layout = "YYYY-MM-DDTHH:mm:ssZ"
				}
			}
			if text, fixed := layout.(string); fixed {
				translated, differs := momentToLuxon(text)
				parameters["format"] = translated
				if len(differs) > 0 {
					issues = append(issues, Unsupported{
						Severity: SeverityLossy, Field: "toFormat",
						Reason: "this node has no token that writes the same as these of the format's: " + strings.Join(differs, "; "),
					})
				}
			} else if !expression.IsExpression(layout) {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "toFormat",
					Reason: "this node's format is no text, so none was carried; the date is written as ISO 8601 until you fill in Format",
				})
			} else {
				parameters["format"] = layout
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "toFormat",
					Reason: "this node's format comes from an expression, and version 1 reads Moment's tokens (YYYY-MM-DD) where this node " +
						"reads Luxon's (yyyy-MM-dd); check that the expression writes Luxon's",
				})
			}
		case "calculate":
			parameters["operation"] = "addToDate"
			parameters["date"] = fromN8NValue(node.Parameters["value"])
			issues = append(issues, dateShiftToKilas(node.Parameters, parameters)...)
			if stringParameter(node.Parameters, "operation") == "subtract" {
				parameters["operation"] = "subtractFromDate"
			}
		default:
			// Carried as written, which the node refuses to activate with.
			issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "action", Reason: fmt.Sprintf(
				"the n8n Date & Time action %q has no equivalent; choose the operation this node should run before activating", action)})
			parameters["operation"] = action
		}
		issues = append(issues, dateFromFormatIssue(node.Parameters, options)...)
		if stringParameter(node.Parameters, "action") == "calculate" {
			// n8n writes this one as ISO text in UTC and reads neither zone.
			parameters["timezone"] = "UTC"
		} else {
			issues = append(issues, dateTimezonesToKilas(node, options, parameters)...)
		}
		// v1 writes its result to `data`, not `date`.
		name := defaultString(stringParameter(node.Parameters, "dataPropertyName"), stringParameter(options, "outputFieldName"))
		parameters["outputField"] = fromN8NValue(defaultString(name, "data"))
		return parameters, issues
	}
	// `magnitude` is v2's name for the date being worked on; `date` is what
	// extractDate calls the same thing, and `startDate` what the comparison
	// does. One field here, three names there.
	switch operation {
	case "getCurrentDate", "addToDate", "subtractFromDate", "formatDate", "roundDate", "extractDate", "getTimeBetweenDates":
		parameters["operation"] = operation
	default:
		// Carried as written, which the node refuses to activate with.
		issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "operation", Reason: fmt.Sprintf(
			"the n8n Date & Time operation %q has no equivalent; choose the operation this node should run before activating", operation)})
		parameters["operation"] = operation
	}
	for _, key := range []string{"magnitude", "date", "startDate"} {
		if value, present := node.Parameters[key]; present && value != nil {
			parameters["date"] = fromN8NValue(value)
			break
		}
	}
	if value, present := node.Parameters["endDate"]; present {
		parameters["endDate"] = fromN8NValue(value)
	}
	// Singular units (`day`, `month`) are n8n's own vocabulary beside the
	// plural; both land on the executor's plural units. Arithmetic reads
	// `timeUnit`; a comparison reads `units`, a list (see dateTimeUnits).
	switch operation {
	case "addToDate", "subtractFromDate":
		issues = append(issues, dateShiftToKilas(node.Parameters, parameters)...)
	case "getTimeBetweenDates":
		if unit := dateTimeUnits(node.Parameters["units"]); unit != nil {
			parameters["unit"] = unit
		}
		if options["isoString"] == true {
			parameters["isoString"] = true
		}
	case "extractDate":
		// n8n's own default, which is not this node's.
		parameters["part"] = fromN8NValue(defaultString(stringParameter(node.Parameters, "part"), "month"))
	case "getCurrentDate":
		if node.Parameters["includeTime"] == false {
			// The start of today, which here is today rounded down.
			parameters["operation"], parameters["date"] = "roundDate", expressionValue("{{ $now }}")
			parameters["roundMode"], parameters["roundTo"] = "roundDown", "days"
		}
	}
	if operation == "roundDate" {
		// n8n reads `toNearest` when rounding down and `to` when rounding
		// up, each a singular unit defaulting to month, and leaves out a
		// setting at its default: an absent unit is a month, not this
		// node's default day.
		mode := defaultString(stringParameter(node.Parameters, "mode"), "roundDown")
		parameters["roundMode"] = fromN8NValue(mode)
		key := "toNearest"
		if mode == "roundUp" {
			key = "to"
		}
		parameters["roundTo"] = dateUnitValue(defaultString(stringParameter(node.Parameters, key), "month"))
	}
	layout := ""
	if operation == "formatDate" {
		// n8n's own default, which an export leaves out and which is not this
		// node's. The custom format is read only when it is chosen.
		layout = defaultString(stringParameter(node.Parameters, "format"), "MM/dd/yyyy")
		if layout == "custom" {
			layout = stringParameter(node.Parameters, "customFormat")
		}
		if missing := datetime.MissingTokens(layout); len(missing) > 0 && !strings.HasPrefix(layout, "=") {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "customFormat",
				Reason: fmt.Sprintf("this node has no token that writes the same as %s of the format's, and writes the letters instead: "+
					"take another token, or format the date in a Code node", strings.Join(missing, ", ")),
			})
		}
		if layout != "" {
			parameters["format"] = fromN8NValue(layout)
		} else {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "customFormat",
				Reason: "this node's custom format is empty, which writes an empty text in n8n; here the date is written as ISO 8601 " +
					"until you fill in Format",
			})
		}
	}
	issues = append(issues, dateFromFormatIssue(node.Parameters, options)...)
	parameters["timezone"] = workflowZoneOf(node)
	if operation == "formatDate" {
		zone, zoneIssues := formatDateZone(node, options, layout)
		parameters["timezone"] = zone
		issues = append(issues, zoneIssues...)
	} else if zone := constantOrMarker(stringParameter(options, "timezone")); zone != "" {
		// Settled, because the node checks a fixed zone's name before a run.
		parameters["timezone"] = zone
	}
	// n8n's default keeps only the new field, and this node's the whole item. The tool
	// answers with its result alone.
	if !strings.HasSuffix(node.Type, "Tool") {
		parameters["includeInputFields"] = false
		if include := constantOrMarker(options["includeInputFields"]); include == true || expression.IsExpression(include) {
			parameters["includeInputFields"] = include
		}
	}
	return withDateOutputField(parameters, options, node, defaultString(stringParameter(node.Parameters, "operation"), "getCurrentDate")), issues
}

// dateFromFormatIssue is about a node told how to read its date, which this one
// works out itself. Version 1 has kept the setting in both places.
func dateFromFormatIssue(parameters, options map[string]any) []Unsupported {
	field, from := "options.fromFormat", stringParameter(options, "fromFormat")
	if from == "" {
		field, from = "fromFormat", stringParameter(parameters, "fromFormat")
	}
	if from == "" {
		return nil
	}
	return []Unsupported{{Severity: SeverityLossy, Field: field, Reason: fmt.Sprintf(
		"the input format %s was not carried; this node reads ISO 8601, Unix timestamps and the common human forms without being "+
			"told which one to expect, and 01/02/2026 as the first of February", shownText(from))}}
}

// workflowZoneExpression reads the zone the workflow runs in: its own setting,
// or the server's when it has none.
const workflowZoneExpression = "{{ $now.zoneName }}"

// workflowZoneOf is the zone n8n's Date & Time works in when the node names
// none, for this server's node, which works in UTC then. A workflow that names
// no zone runs in its instance's, which only the run knows.
func workflowZoneOf(node Node) any {
	if node.workflowZone != "" {
		return node.workflowZone
	}
	return expressionValue(workflowZoneExpression)
}

// inWorkflowZone writes a Date & Time node's zone as the workflow's where it is
// that one, so that an export need not compare the two.
func inWorkflowZone(parameters, settings map[string]any) map[string]any {
	zone := defaultString(strings.TrimSpace(stringParameter(parameters, "timezone")), "UTC")
	if own, _ := settings["timezone"].(string); zone != strings.TrimSpace(own) || writesUTCInN8N(parameters) {
		return parameters
	}
	settled := maps.Clone(parameters)
	if settled == nil {
		settled = map[string]any{}
	}
	settled["timezone"] = expressionValue(workflowZoneExpression)
	return settled
}

// dateTimezonesToKilas carries version 1's two zones, the one a date is read
// in and the one it is written in, onto this node's one. Each is the workflow's
// when the node does not name it.
func dateTimezonesToKilas(node Node, options, parameters map[string]any) []Unsupported {
	read := func(key string) any {
		if zone := stringParameter(options, key); zone != "" {
			// Settled, because the node checks a fixed zone's name before a run.
			return constantOrMarker(zone)
		}
		return workflowZoneOf(node)
	}
	from, to := read("fromTimezone"), read("toTimezone")
	zone, field := to, "options.toTimezone"
	if stringParameter(options, "toTimezone") == "" {
		zone, field = from, "options.fromTimezone"
	}
	parameters["timezone"] = zone
	if stringParameter(options, "fromTimezone")+stringParameter(options, "toTimezone") == "" {
		return processZoneIssue(node, parameters["format"])
	}
	if reflect.DeepEqual(from, to) {
		return nil
	}
	shown := func(zone any) string {
		if reflect.DeepEqual(zone, workflowZoneOf(node)) {
			return "the workflow's zone"
		}
		text, _ := toN8NValue(zone).(string)
		return shownText(text)
	}
	return []Unsupported{{Severity: SeverityLossy, Field: field, Reason: fmt.Sprintf(
		"n8n read a date without an offset in %s and wrote it in %s; this node does both in one zone, set to %s. Give the date its "+
			"offset, or shift it with a node before this one", shown(from), shown(to), shown(zone))}}
}

// dateShiftToKilas reads how far a date is moved. n8n's own defaults, zero and
// days, are written down, because an export leaves them out and this node's
// amount is one.
func dateShiftToKilas(source, parameters map[string]any) []Unsupported {
	amount := dateDuration(source["duration"])
	if amount == nil {
		amount = float64(0)
	}
	unit := dateUnitValue(defaultString(stringParameter(source, "timeUnit"), "days"))
	parameters["duration"], parameters["unit"] = amount, unit
	if unit != "quarters" && unit != "quarter" {
		return nil
	}
	parameters["unit"] = "months"
	if count, fixed := amount.(float64); fixed {
		parameters["duration"] = 3 * count
		return nil
	}
	return []Unsupported{{
		Severity: SeverityBlocking, Field: "duration",
		Reason: "this node moves the date by quarters, which this server counts as months: multiply the expression in Amount by 3 before activating",
	}}
}

// dateDuration is the amount of a date calculation. The node counts anything
// but a number as zero, so an amount written as text is read as the number it
// is, and one from an expression crosses as the expression.
func dateDuration(value any) any {
	if number, readable := numberOrExpression(value); readable {
		return number
	}
	return value
}

// dateUnitValue is dateUnit for a parameter that may be an expression,
// which crosses as one.
func dateUnitValue(unit string) any {
	if strings.HasPrefix(unit, "=") {
		return fromN8NValue(unit)
	}
	return dateUnit(unit)
}

// dateTimeUnits reads Get Time Between Dates' `units`, which n8n keeps as a
// list of singular units. Here they are one text with commas. nil is no units,
// n8n's default of a day.
func dateTimeUnits(raw any) any {
	switch typed := raw.(type) {
	case string:
		if strings.TrimSpace(typed) != "" {
			return dateUnitValue(typed)
		}
	case []any:
		units := make([]string, 0, len(typed))
		for _, entry := range typed {
			if text, isText := entry.(string); isText && strings.TrimSpace(text) != "" {
				units = append(units, dateUnit(text))
			}
		}
		if len(units) > 0 {
			return strings.Join(units, ",")
		}
	}
	return nil
}

// dateUnit normalises n8n's singular units onto the executor's plural ones.
func dateUnit(unit string) string {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "millisecond":
		return "milliseconds"
	case "day":
		return "days"
	case "month":
		return "months"
	case "year":
		return "years"
	case "hour":
		return "hours"
	case "minute":
		return "minutes"
	case "second":
		return "seconds"
	case "week":
		return "weeks"
	default:
		return unit
	}
}

// withDateOutputField carries n8n's output field name, under either of the two
// spellings it has used. Absent, each operation keeps n8n's own default:
// formattedDate for a format, newDate for arithmetic, timeDifference for a
// comparison and so on — because a downstream `{{ $json.formattedDate }}` that
// resolves empty is a silent break.
func withDateOutputField(parameters map[string]any, options map[string]any, node Node, operation string) map[string]any {
	name := defaultString(stringParameter(node.Parameters, "outputFieldName"), stringParameter(options, "outputFieldName"))
	if name == "" {
		name = dateDefaultOutputField(operation)
	}
	parameters["outputField"] = fromN8NValue(defaultString(name, "date"))
	return parameters
}

// dateDefaultOutputField is n8n's per-operation default output field.
func dateDefaultOutputField(operation string) string {
	switch operation {
	case "formatDate":
		return "formattedDate"
	case "addToDate", "subtractFromDate":
		return "newDate"
	case "getTimeBetweenDates":
		return "timeDifference"
	case "extractDate":
		return "datePart"
	case "roundDate":
		return "roundedDate"
	default:
		return "currentDate"
	}
}

func dateTimeToN8N(node workflow.Node) (map[string]any, []Lossy) {
	operation := defaultString(stringParameter(node.Parameters, "operation"), "getCurrentDate")
	parameters := map[string]any{
		"operation":       operation,
		"outputFieldName": defaultString(stringParameter(node.Parameters, "outputField"), "date"),
	}
	// The one date has three names in n8n (see dateTimeToKilas): arithmetic
	// reads magnitude, a comparison startDate, the rest date.
	if value, present := node.Parameters["date"]; present {
		key := "date"
		switch operation {
		case "addToDate", "subtractFromDate":
			key = "magnitude"
		case "getTimeBetweenDates":
			key = "startDate"
		}
		parameters[key] = toN8NValue(value)
	}
	if value, present := node.Parameters["endDate"]; present {
		parameters["endDate"] = toN8NValue(value)
	}
	if value, present := node.Parameters["duration"]; present {
		parameters["duration"] = toN8NValue(value)
	}
	// Each setting below may be an expression (a tool's model fills one
	// through $fromAI), which goes out as n8n's `=` string rather than being
	// left behind.
	var issues []Lossy
	set := func(kilasKey string, write func(value any)) {
		if value, present := node.Parameters[kilasKey]; present && value != nil && value != "" {
			write(value)
		}
	}
	switch operation {
	case "extractDate":
		// This node's default, which is not n8n's, as the two below.
		parameters["part"] = "year"
		set("part", func(value any) { parameters["part"] = toN8NValue(value) })
	case "addToDate", "subtractFromDate":
		// Without an amount the node moves the date by none.
		if parameters["duration"] == nil {
			parameters["duration"] = float64(0)
		}
		parameters["timeUnit"] = "days"
		set("unit", func(value any) { parameters["timeUnit"] = toN8NValue(value) })
	case "formatDate":
		// n8n reads Custom Format only when Format is set to custom.
		parameters["format"], parameters["customFormat"] = "custom", "yyyy-MM-dd'T'HH:mm:ssZZ"
		set("format", func(value any) {
			if layout, isText := value.(string); isText && !strings.HasPrefix(layout, "=") {
				// The T that needs no quotes here is the time in n8n.
				value = datetime.ForLuxon(layout)
			}
			parameters["customFormat"] = toN8NValue(value)
		})
	case "getTimeBetweenDates":
		// n8n reads `units`, a list of singular units.
		set("unit", func(value any) {
			if text, isText := value.(string); isText {
				units := []any{}
				for _, unit := range namesBetweenCommas(text) {
					units = append(units, dateUnitSingular(unit))
				}
				parameters["units"] = units
				return
			}
			parameters["units"] = toN8NValue(value)
		})
	case "roundDate":
		// n8n reads the unit from `toNearest` when rounding down and from
		// `to` when rounding up, singular, and both default to a month
		// where this node defaults to a day: written out either way.
		mode := defaultString(stringParameter(node.Parameters, "roundMode"), "roundDown")
		if value, present := node.Parameters["roundMode"]; present && value != nil && value != "" {
			parameters["mode"] = toN8NValue(value)
		} else {
			parameters["mode"] = mode
		}
		key := "toNearest"
		if mode == "roundUp" {
			key = "to"
		}
		var unit any = "day"
		set("roundTo", func(value any) {
			if text, isText := value.(string); isText {
				unit = dateUnitSingular(text)
				return
			}
			unit = toN8NValue(value)
		})
		parameters[key] = unit
		if text, isText := unit.(string); isText && key == "to" && text != "month" {
			issues = append(issues, Lossy{Severity: SeverityLossy, NodeName: node.Name, Field: "roundTo", Reason: fmt.Sprintf(
				"rounds up to the start of the next %s; n8n computes that from the same setting, but its editor offers rounding up to a month only "+
					"and shows %q as an unknown choice", text, text)})
		}
	}
	switch operation {
	case "getCurrentDate", "addToDate", "subtractFromDate", "roundDate":
		if milliseconds, set := node.Parameters["milliseconds"]; set && milliseconds != nil && milliseconds != true {
			issues = append(issues, Lossy{Severity: SeverityLossy, NodeName: node.Name, Field: "milliseconds",
				Reason: "this node can leave the milliseconds out of the date; n8n's always writes them, as in 2026-02-01T09:30:00.000+07:00"})
		}
	}
	issues = append(issues, dateZoneToN8N(node, operation, parameters)...)
	options, _ := parameters["options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
	}
	if include, set := node.Parameters["includeInputFields"]; node.Type != nodes.DateTimeToolNodeType && include != false {
		// n8n's node drops the item's fields unless it is told to keep them.
		options["includeInputFields"] = true
		if set {
			options["includeInputFields"] = toN8NValue(include)
		}
	}
	if iso := node.Parameters["isoString"]; iso == true || expression.IsExpression(iso) {
		options["isoString"] = toN8NValue(iso)
	}
	if len(options) > 0 {
		parameters["options"] = options
	}
	return parameters, issues
}

// namesBetweenCommas reads a comma-separated list of names, such as this
// node's unit, which is one or several.
func namesBetweenCommas(text string) []string {
	units := []string{}
	for _, unit := range strings.Split(text, ",") {
		if unit = strings.TrimSpace(unit); unit != "" {
			units = append(units, unit)
		}
	}
	return units
}

// dateUnitSingular is n8n's singular name for this node's plural unit.
func dateUnitSingular(unit string) string {
	unit = strings.ToLower(strings.TrimSpace(unit))
	switch unit {
	case "years", "months", "weeks", "days", "hours", "minutes", "seconds", "milliseconds":
		return strings.TrimSuffix(unit, "s")
	}
	return unit
}

// waitDefaults are n8n's own Wait defaults for a node version.
//
// n8n omits a parameter that still holds its default, so an export usually says
// nothing about the amount or the unit — and the two versions disagree about
// both. v1 waits one hour; v1.1 changed the default to five seconds, which is
// what every "pause for a moment" node in the corpus relies on. Reading either
// through one hard-coded pair turned "wait three seconds" into three hours and
// an omitted amount into no pause at all.
func waitDefaults(version float64) (float64, string) {
	if version >= 1.1 {
		return 5, "seconds"
	}
	return 1, "hours"
}

// waitUnits are the units n8n's Wait accepts, and therefore the ones this
// server must know.
var waitUnits = map[string]bool{"seconds": true, "minutes": true, "hours": true, "days": true}

// readableAsNumber reports whether a converted n8n value is something the
// executor can read as a number: a number, an expression, or numeric text.
func readableAsNumber(value any) bool {
	switch typed := value.(type) {
	case float64, int, int64, json.Number:
		return true
	case string:
		_, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return err == nil
	case map[string]any:
		// An expression marker. Whether it resolves to a number is only
		// knowable per item, at run time.
		mode, _ := typed["mode"].(string)
		return mode == "expression"
	default:
		return false
	}
}

// waitToKilas maps n8n's Wait node, refusing the two durable resume modes.
func waitToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	resume := defaultString(stringParameter(node.Parameters, "resume"), "timeInterval")
	parameters := map[string]any{"resume": resume}

	switch resume {
	case "timeInterval":
		defaultAmount, defaultUnit := waitDefaults(node.TypeVersion)
		// Converted, not copied: an amount written as `={{ $json.w }}` is a
		// string, and a string that reached the executor's number reader was
		// read as zero — a rate-limit pause that silently did not happen.
		amount := fromN8NValue(node.Parameters["amount"])
		if amount == nil {
			amount = defaultAmount
		} else if !readableAsNumber(amount) {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "amount",
				Reason: fmt.Sprintf("this Wait's amount %q is neither a number nor an expression this "+
					"server can read, so the pause would be zero; set a fixed amount or an expression",
					textOf(node.Parameters["amount"])),
			})
		}
		parameters["amount"] = amount

		unit := fromN8NValue(node.Parameters["unit"])
		if unit == nil {
			unit = defaultUnit
		} else if text, isText := unit.(string); isText && !waitUnits[strings.TrimSpace(text)] {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "unit",
				Reason: fmt.Sprintf("the n8n wait unit %q is not one this server knows (seconds, minutes, "+
					"hours, days); the pause would be wrong, so set the unit explicitly", text),
			})
		}
		parameters["unit"] = unit
	case "specificTime":
		parameters["dateTime"] = fromN8NValue(node.Parameters["dateTime"])
	case "webhook":
		// Carried as itself: the execution parks in storage and wakes on the
		// resume URL, which is what n8n's mode means. The method is written out
		// always: n8n waits for a GET when there is none, this node for a POST.
		parameters["httpMethod"] = defaultValue(fromN8NValue(node.Parameters["httpMethod"]), "GET")
		if parameters["httpMethod"] == "HEAD" {
			parameters["httpMethod"] = "GET"
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "httpMethod",
				Reason: "this Wait went on with a HEAD request, which programs send to look at a link; here no such request ends a wait, and it takes a GET",
			})
		}
	case "form":
		// The form is carried with its fields: the run parks on a hosted page
		// that shows them, and the submission is the node's output, as in
		// n8n. A form with no fields still parks, on the approval page, which
		// is named because the page is different from n8n's empty form.
		for _, key := range []string{"formTitle", "formDescription"} {
			if value, present := node.Parameters[key]; present && value != nil {
				parameters[key] = fromN8NValue(value)
			}
		}
		fields, fieldIssues := formFieldsToKilas(node.Parameters["formFields"], "formFields")
		issues = append(issues, fieldIssues...)
		if len(fields) > 0 {
			parameters["formFields"] = map[string]any{"values": fields}
			parameters["typedAnswers"] = true
		} else {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "resume",
				Reason: "this form wait declares no fields, so it resumes on the approval page, where the " +
					"run is approved or denied, rather than on an empty form",
			})
		}
	default:
		issues = append(issues, Unsupported{Field: "resume", Reason: fmt.Sprintf(
			"the n8n Wait resume mode %q has no equivalent; the node was imported as a time interval", resume)})
		parameters["resume"] = "timeInterval"
	}

	if resume == "webhook" || resume == "form" {
		issues = append(issues, waitAnswerIssues(node.Parameters, resume)...)
	}
	// n8n's own bound on how long the wait may last, which only a wait for a
	// call or a form has.
	if resume == "webhook" || resume == "form" {
		issues = append(issues, waitLimitToKilas(node.Parameters, parameters)...)
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		carried := map[string]any{}
		for key := range options {
			switch key {
			case "limitWaitTime", "limitType", "limitAmount", "limitUnit", "limitAt", "resumeAmount", "resumeUnit", "maxDateAndTime":
				// Read by waitLimitToKilas.
			case "appendAttribution", "buttonLabel":
				// A form wait's page options, carried as the Form node's are.
				if resume == "form" && options[key] != nil {
					carried[key] = fromN8NValue(options[key])
					continue
				}
				fallthrough
			default:
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options." + key,
					Reason: fmt.Sprintf("the n8n Wait option %q has no KilasFlow equivalent and was not carried", key),
				})
			}
		}
		if len(carried) > 0 {
			for key, value := range carried {
				parameters[key] = value
			}
		}
	}
	return parameters, issues
}

// waitAnswerIssues names what an address that resumes a run does not do here:
// ask who calls, or keep the caller until the workflow has an answer.
func waitAnswerIssues(source map[string]any, resume string) []Unsupported {
	var issues []Unsupported
	if authentication := defaultString(stringParameter(source, "incomingAuthentication"), "none"); authentication != "none" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "incomingAuthentication",
			Reason: "this Wait asked who calls for a name and a password or a key; here the address alone lets a caller resume the run, " +
				"so send it only to whom it is for",
		})
	}
	if resume != "webhook" {
		return issues
	}
	if mode := defaultString(stringParameter(source, "responseMode"), "onReceived"); mode != "onReceived" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "responseMode",
			Reason: "this Wait answered its caller with what the workflow made; here the caller is answered at once, " +
				"with no data of the workflow",
		})
	}
	if code, present := source["responseCode"]; present && code != nil && textOf(code) != "200" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "responseCode",
			Reason: fmt.Sprintf("this Wait answered its caller with the status %s; the status of the address that resumes a run is fixed here", shownText(textOf(code))),
		})
	}
	return issues
}

// waitLimitToKilas carries the limit of a wait for a call or a form.
//
// n8n keeps it at the top level, as limitWaitTime, limitType, resumeAmount,
// resumeUnit and maxDateAndTime. It used to be looked for only under options,
// where this server's own exports put it under this node's names, so a wait
// that gave up after a day in n8n waited for as long as an execution may here.
// Both places and both sets of names are read.
func waitLimitToKilas(source, parameters map[string]any) []Unsupported {
	options, _ := source["options"].(map[string]any)
	read := func(names ...string) any {
		for _, from := range []map[string]any{source, options} {
			for _, name := range names {
				if value, present := from[name]; present && value != nil && value != "" {
					return value
				}
			}
		}
		return nil
	}
	switch limited := constantOrMarker(read("limitWaitTime")).(type) {
	case bool:
		if !limited {
			return nil
		}
		parameters["limitWaitTime"] = true
	case map[string]any:
		parameters["limitWaitTime"] = limited
	default:
		return nil
	}
	// The defaults are n8n's, which an export leaves out, and are written
	// because this node reads a missing amount as a limit already reached.
	kind := constantOrMarker(defaultValue(read("limitType"), "afterTimeInterval"))
	parameters["limitType"] = kind
	at := read("limitAt", "maxDateAndTime")
	if kind != "afterTimeInterval" && at != nil {
		parameters["limitAt"] = fromN8NValue(at)
	}
	if kind == "atSpecifiedTime" {
		return nil
	}
	raw := defaultValue(read("limitAmount", "resumeAmount"), 1.0)
	amount, readable := numberOrExpression(raw)
	if !readable {
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "resumeAmount",
			Reason: fmt.Sprintf("this Wait's limit %q is neither a number nor an expression, so the wait would end at once; "+
				"set the limit's amount", textOf(raw)),
		}}
	}
	parameters["limitAmount"] = amount
	parameters["limitUnit"] = constantOrMarker(defaultValue(read("limitUnit", "resumeUnit"), "hours"))
	return nil
}

func waitToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{
		"resume": defaultString(stringParameter(node.Parameters, "resume"), "timeInterval"),
	}
	if value, present := node.Parameters["amount"]; present {
		// Converted, not copied: the amount may be an expression marker, and
		// n8n reads a fixed value there — writing the marker object back
		// exported a node whose amount was a JSON object.
		parameters["amount"] = toN8NValue(value)
	}
	if value, present := node.Parameters["unit"]; present {
		parameters["unit"] = toN8NValue(value)
	}
	if value, present := node.Parameters["dateTime"]; present {
		parameters["dateTime"] = toN8NValue(value)
	}
	for _, key := range []string{"formTitle", "formDescription"} {
		if value, present := node.Parameters[key]; present && value != nil {
			parameters[key] = toN8NValue(value)
		}
	}
	if values := formFieldsToN8N(node.Parameters["formFields"]); len(values) > 0 {
		parameters["formFields"] = map[string]any{"values": values}
	}
	var lossy []Lossy
	if parameters["resume"] == "webhook" {
		// Written out always: without one this node takes a POST, and n8n a GET.
		parameters["httpMethod"] = defaultValue(toN8NValue(node.Parameters["httpMethod"]), "POST")
		if parameters["httpMethod"] == engine.ResumeAnyMethod {
			parameters["httpMethod"] = "POST"
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "httpMethod",
				Reason: "this Wait goes on with any method, and n8n's takes one: it was exported to take a POST",
			})
		}
	}
	// A form wait's page options live in n8n's options with the limit.
	formOptions := map[string]any{}
	for _, key := range []string{"buttonLabel", "appendAttribution"} {
		if value, present := node.Parameters[key]; present && value != nil {
			formOptions[key] = toN8NValue(value)
		}
	}
	// The wait's own limit goes back where n8n keeps it, under n8n's names.
	// Written only when the document has it, because n8n's default is "no
	// limit" and writing the default back would be inventing a setting.
	if limit := node.Parameters["limitWaitTime"]; limit == true || expression.IsExpression(limit) {
		for key, name := range map[string]string{
			"limitWaitTime": "limitWaitTime", "limitType": "limitType", "limitAmount": "resumeAmount",
			"limitUnit": "resumeUnit", "limitAt": "maxDateAndTime",
		} {
			if value, present := node.Parameters[key]; present && value != nil {
				parameters[name] = toN8NValue(value)
			}
		}
	}
	if len(formOptions) > 0 {
		parameters["options"] = formOptions
	}
	return parameters, lossy
}

// --- Code -------------------------------------------------------------------

// unsupportedScript is the one refusal for code this server will not run.
// subject completes "this node's code …", such as "is written in Python".
//
// It is jsrun.Refusal, so a Python Code node, a JavaScript construct the
// engine cannot run faithfully (in a Code node or a Sort comparator), the
// node's own validation and a run all say the same thing in the same words.
// Three wordings for one situation is how a user concludes the three are
// different problems.
//
// Blocking, always. A script this server cannot run is not a detail that was
// lost in translation; it is work the workflow was relying on that will not
// happen, and a workflow that activates without it produces plausible output
// with a hole in it.
func unsupportedScript(field, subject, alternative string) Unsupported {
	return Unsupported{
		Severity: SeverityBlocking, Field: field,
		Reason: jsrun.Refusal(subject, alternative),
	}
}

// codeKilasType routes an n8n Code node by its language: JavaScript, which is
// also what a Code node without one is (typeVersion 1 has no language), runs
// as a Code (JavaScript) node; anything else is kept as the placeholder.
func codeKilasType(node Node) string {
	if codeIsJavaScript(stringParameter(node.Parameters, "language")) {
		return JSCodeNodeType
	}
	return ForeignCodeNodeType
}

func codeIsJavaScript(language string) bool {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "", "javascript":
		return true
	}
	return false
}

// codeToKilas carries an imported Code node over.
//
// JavaScript is copied exactly as it arrived and runs as JavaScript; nothing
// is translated. The import flags only what the engine cannot run faithfully,
// found by the same analysis the node's validation and a run use, so the
// importer and the editor say the same thing.
//
// Python is kept rather than discarded, and refused *well*: the source is
// kept and visible, the language is kept, and the diagnostic names the native
// node that most likely replaces it. Translating it into anything else would
// be a compiler project whose failure mode is code that runs and computes
// something else.
func codeToKilas(node Node) (map[string]any, []Unsupported) {
	language := stringParameter(node.Parameters, "language")
	if codeIsJavaScript(language) {
		return javaScriptCodeToKilas(node)
	}
	// The refusal points at the field that holds the code.
	field, source := "pythonCode", stringParameter(node.Parameters, "pythonCode")
	if source == "" {
		field, source = "jsCode", stringParameter(node.Parameters, "jsCode")
	}
	suggestion := nodes.SuggestReplacement(source)

	parameters := map[string]any{
		"language":    language,
		"mode":        defaultString(stringParameter(node.Parameters, "mode"), "runOnceForAllItems"),
		"replacement": suggestion,
	}
	if value, present := node.Parameters["jsCode"]; present {
		parameters["jsCode"] = fromN8NValue(value)
	}
	if value, present := node.Parameters["pythonCode"]; present {
		parameters["pythonCode"] = fromN8NValue(value)
	}
	return parameters, []Unsupported{unsupportedScript(field, "is written in "+codeLanguageName(language), suggestion)}
}

// javaScriptCodeToKilas copies a JavaScript Code node's parameters under
// n8n's own names. The source is taken raw, not read as a possible
// expression, so it exports back byte for byte.
func javaScriptCodeToKilas(node Node) (map[string]any, []Unsupported) {
	source, _ := node.Parameters["jsCode"].(string)
	mode := defaultString(stringParameter(node.Parameters, "mode"), "runOnceForAllItems")
	parameters := map[string]any{"mode": mode, "jsCode": source}
	if language, present := node.Parameters["language"]; present {
		parameters["language"] = language
	}
	return parameters, analysedScript("jsCode", source, jsrun.Mode(mode))
}

// analysedScript is what the importer says about JavaScript it carries over
// to run: nothing, when it can run; the runtime's own refusal, in the one
// sentence, for a construct it cannot run faithfully; and that it does not
// parse, which would fail its first run just the same, so saying so now is
// the same answer, sooner.
func analysedScript(field, source string, mode jsrun.Mode) []Unsupported {
	_, err := jsrun.Analyze(source, mode)
	if err == nil {
		return nil
	}
	var refused *jsrun.UnsupportedError
	if errors.As(err, &refused) {
		return []Unsupported{{Severity: SeverityBlocking, Field: field, Reason: refused.Error()}}
	}
	return []Unsupported{{Severity: SeverityBlocking, Field: field, Reason: "this node's code does not parse: " + err.Error()}}
}

func codeToN8N(node workflow.Node) (map[string]any, []Lossy) {
	language := "javaScript"
	if node.Type == PyCodeNodeType {
		// n8n's own word for Python since its version 2.
		language = "pythonNative"
	}
	parameters := map[string]any{
		"language": defaultString(stringParameter(node.Parameters, "language"), language),
		"mode":     defaultString(stringParameter(node.Parameters, "mode"), "runOnceForAllItems"),
	}
	// The source goes back exactly as it arrived, which is the point of having
	// kept it: a round trip through this server must not cost a user their code.
	for _, key := range []string{"jsCode", "pythonCode"} {
		if value, present := node.Parameters[key]; present {
			parameters[key] = toN8NValue(value)
		}
	}
	return parameters, nil
}

func codeLanguageName(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "python", "pythonNative", "pythonnative":
		return "Python"
	case "javascript", "":
		return "JavaScript"
	default:
		return language
	}
}

// --- The legacy Function nodes -----------------------------------------------
//
// n8n's Function and Function Item nodes are the Code node's ancestors: real
// JavaScript, written against that node's own sandbox ($items, $node,
// getWorkflowStaticData and friends), which the Code node here does not
// provide. They therefore land on the Code path's placeholder —
// kilasflow.foreignCode — with the source preserved and one refusal, exactly
// as a Python Code node does, rather than running as a Code node and
// executing code the author never wrote (FEAT-8qyfh1's mechanism, extended to
// the escape hatch it had not reached).

// functionToKilas preserves a Function node's body and refuses it.
func functionToKilas(node Node) (map[string]any, []Unsupported) {
	return legacyFunctionToKilas(node, nodes.CodeModeAllItems)
}

// functionItemToKilas preserves a Function Item node's body and refuses it.
// The Function Item node ran once per item, which is the mode its body is
// written for and the mode it goes back out as.
func functionItemToKilas(node Node) (map[string]any, []Unsupported) {
	return legacyFunctionToKilas(node, nodes.CodeModeEachItem)
}

func legacyFunctionToKilas(node Node, mode string) (map[string]any, []Unsupported) {
	source := stringParameter(node.Parameters, "functionCode")
	suggestion := nodes.SuggestReplacement(source)
	parameters := map[string]any{
		"language":     "javaScript",
		"mode":         mode,
		"functionCode": source,
		"replacement":  suggestion,
	}
	return parameters, []Unsupported{{
		Severity: SeverityBlocking, Field: "functionCode",
		Reason: nodes.FunctionNodeRefusal(source),
	}}
}

// functionToN8N writes the Function nodes' one parameter back, exactly as it
// arrived — the round trip must not cost a user their code.
func functionToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := map[string]any{}
	if source, present := node.Parameters["functionCode"]; present {
		written["functionCode"] = toN8NValue(source)
	}
	return written, nil
}

// legacyFunctionMapping sends a foreignCode node that came from a legacy
// Function node back out as that node, chosen by the parameters its import
// wrote. providerModelMapping is the precedent: the export table is keyed by
// type alone, and two n8n nodes share this one target — a Code node's
// placeholder and a Function node's are the same type, so the entry the table
// finds would speak for both and only the parameters say which.
func legacyFunctionMapping(node workflow.Node) (mapping, bool) {
	if strings.TrimSpace(stringParameter(node.Parameters, "functionCode")) == "" {
		return mapping{}, false
	}
	entry := mapping{
		n8nType: "n8n-nodes-base.function", kilasType: ForeignCodeNodeType,
		kilasVersion: workflow.V(1), exportTypeVersion: 1, toN8N: functionToN8N,
	}
	if mode, _ := node.Parameters["mode"].(string); mode == nodes.CodeModeEachItem {
		entry.n8nType = "n8n-nodes-base.functionItem"
	}
	return entry, true
}

// --- SQL --------------------------------------------------------------------

// postgresToKilas maps n8n's whole PostgreSQL operation set.
//
// Every operation but executeQuery used to return `{"operation": "query"}` with
// no statement at all, so an imported insert arrived as an empty query — a node
// that activated, ran, and did nothing. The six values are n8n's own, and this
// node's are the same six, so the operation carries across as itself.
// mysqlToKilas maps n8n's MySQL node, which has the same six operations and no
// schema.
//
// A thin wrapper rather than a copy: the two nodes differ in the schema field
// and the default operation, and copying two hundred lines to express that is
// how the second copy stops matching the first.
func mysqlToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := postgresToKilas(node)
	// MySQL has no schema separate from a database, so "public" — which the
	// PostgreSQL default supplies — would address a database literally called
	// public if it were carried across.
	delete(parameters, "schema")
	if parameters["operation"] == "executeQuery" && node.Parameters["operation"] == nil {
		// n8n's MySQL node defaults to insert where its PostgreSQL node
		// defaults to executeQuery, so a node that names no operation gets the
		// one n8n would have given it.
		parameters["operation"] = "insert"
	}
	for _, note := range credentialNotes(node, "kilasflow.mysql") {
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "credentials", Reason: note})
	}
	return parameters, issues
}

func mysqlToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := postgresToN8N(node)
	delete(parameters, "schema")
	return parameters, append(lossy, mysqlColumnsToN8N(parameters)...)
}

func postgresToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	// n8n's own default is insert, and an export omits a parameter still
	// holding its default — so a node whose author never opened the dropdown
	// carries no `operation` at all. Reading that as executeQuery produced a
	// node with no query, a discarded column mapping and a blocking "an execute
	// query needs a query" at activation, for a node that was written to insert
	// rows. The MySQL translator already patches the same default.
	operation := defaultString(stringParameter(node.Parameters, "operation"), "insert")
	parameters := map[string]any{"operation": operation}

	switch operation {
	case "executeQuery":
		// Settled first: `=SELECT 1` is fixed text, and SQL under an
		// expression marker is refused whatever it holds.
		parameters["query"] = sqlQueryText(node)
		issues = append(issues, sqlQueryIssue(node, parameters["query"])...)
	case "deleteTable", "insert", "upsert", "select", "update":
		parameters["schema"] = locatorFromN8N(node.Parameters["schema"], "public")
		parameters["table"] = locatorFromN8N(node.Parameters["table"], "")
		if operation == "deleteTable" {
			// Written whether or not n8n stored it, and this is the whole
			// point. n8n's own default is "truncate" and this node's is
			// "delete"; a node whose author never opened the dropdown carries
			// no key at all, so letting the absence cross the boundary means
			// each side reads its own default and an "empty this table"
			// becomes a row delete. Never let a default cross.
			parameters["deleteCommand"] = defaultString(
				stringParameter(node.Parameters, "deleteCommand"), sqlbuild.DeleteTruncate)
			if restart, present := node.Parameters["restartSequences"]; present {
				parameters["restartSequences"] = restart
			}
		}
		columns, columnIssues := sqlColumnsToKilas(node, operation)
		if columns != nil {
			parameters["columns"] = columns
		}
		issues = append(issues, columnIssues...)
		if where, ok := node.Parameters["where"].(map[string]any); ok {
			converted, whereIssues := postgresWhereToKilas(where)
			parameters["where"] = converted
			issues = append(issues, whereIssues...)
		}
		if combine := stringParameter(node.Parameters, "combineConditions"); combine != "" {
			parameters["combineConditions"] = fromN8NValue(combine)
			if !strings.HasPrefix(combine, "=") {
				parameters["combineConditions"] = strings.ToUpper(combine)
			}
		}
		if sorting, ok := node.Parameters["sort"].(map[string]any); ok {
			// The stored shape is n8n's, so it carries across whole. Dropping
			// it was silent and changed the answer: an imported
			// "ORDER BY created_at DESC LIMIT 50" became an arbitrary fifty
			// rows, which looks like data rather than like a defect.
			parameters["sort"] = fromN8NTree(sorting)
		}
		if returnAll, present := node.Parameters["returnAll"]; present {
			parameters["returnAll"] = fromN8NValue(returnAll)
		}
		if limit, ok := numberOrExpression(node.Parameters["limit"]); ok {
			parameters["limit"] = limit
		}
	default:
		// Carried as written, which the node refuses to activate with: any
		// operation put in its place is one the author never chose.
		issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "operation", Reason: fmt.Sprintf(
			"the n8n database operation %q has no equivalent here; choose the operation this node should run before activating", operation)})
	}

	options, optionIssues := sqlVersionOneOptions(node, operation, parameters)
	issues = append(issues, optionIssues...)
	if len(options) > 0 {
		// n8n reads an expression replacement one {{ }} segment at a time from
		// PostgreSQL 2.5 on; before it, and in the MySQL node, it resolves the
		// whole replacement and splits the result on its commas.
		perSegment := strings.Contains(strings.ToLower(node.Type), "postgres") && node.TypeVersion >= 2.5
		carried, bound, optionIssues := sqlOptionsToKilas(options, perSegment)
		if len(carried) > 0 {
			parameters["options"] = carried
		}
		if bound != nil {
			// Translated rather than kept in both places. n8n binds from
			// options.queryReplacement and this node binds from
			// queryParameters, so a stored copy of the first would go stale
			// the moment somebody edited the second — and the export derives
			// it back, so nothing is lost by moving it.
			parameters["queryParameters"] = bound
		}
		issues = append(issues, optionIssues...)
	}
	return parameters, issues
}

// sqlOptionsToKilas carries the options collection across.
//
// Filtered to the set the node declares rather than passed through: the node's
// own validator refuses a key this server does not know, so passing a newer
// n8n's option straight through would turn an import into a workflow that
// cannot be saved. What is dropped is named.
func sqlOptionsToKilas(options map[string]any, perSegment bool) (map[string]any, any, []Unsupported) {
	declared := map[string]bool{}
	for _, key := range nodes.DeclaredSQLOptions() {
		declared[key] = true
	}

	issues := make([]Unsupported, 0)
	carried := make(map[string]any, len(options))
	unknown := make([]string, 0)
	for key, value := range options {
		switch {
		case key == "queryReplacement":
			// Handled below, and deliberately not carried: keeping it here as
			// well would leave two copies of one thing to disagree.
		case declared[key]:
			carried[key] = fromN8NTree(value)
		default:
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		issues = append(issues, Unsupported{Field: "options", Severity: SeverityDropped, Reason: fmt.Sprintf(
			"these n8n options have no equivalent and were dropped: %s", strings.Join(unknown, ", "))})
	}

	bound, replacementIssues := queryReplacementToKilas(options["queryReplacement"], perSegment)
	issues = append(issues, replacementIssues...)
	return carried, bound, issues
}

// queryReplacementToKilas turns n8n's replacement list into bound values.
//
// n8n stores them as one comma-separated string and splits on the comma at run
// time, which means a value containing a comma is two values over there and
// there is nothing in the stored document that could say otherwise. So a split
// that changes the count is reported rather than guessed at: binding the wrong
// number of values would run a different query, silently.
func queryReplacementToKilas(value any, perSegment bool) (any, []Unsupported) {
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case []any:
		// Already a list, which newer n8n versions accept. Nothing to split,
		// and each value may be an expression of its own.
		return fromN8NTree(typed), nil
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil, nil
		}
		// An expression is not split on its commas. From PostgreSQL 2.5 n8n
		// resolves each {{ }} segment of it on its own and binds each result as
		// one value, ignoring the text between segments; splitting the stored
		// text first bound the expressions' source as literal strings. Before
		// 2.5, and in the MySQL node, n8n resolves the whole replacement and
		// splits the result on its commas, which no stored value can express
		// here: it is bound per segment all the same and reported.
		if template, isExpression := strings.CutPrefix(typed, "="); isExpression {
			template = strings.TrimLeft(template, "=")
			if bodies, err := expression.Bodies(template); err == nil && len(bodies) > 0 {
				if list := strings.TrimSpace(bodies[0]); len(bodies) == 1 && isListLiteral(list) {
					// A list is the values themselves, at every version.
					return expressionValue("{{ " + list + " }}"), nil
				}
				bound := make([]any, 0, len(bodies))
				for _, body := range bodies {
					bound = append(bound, expressionValue("{{ "+strings.TrimSpace(body)+" }}"))
				}
				if perSegment {
					return bound, nil
				}
				return bound, []Unsupported{{Field: "options.queryReplacement", Severity: SeverityLossy, Reason: fmt.Sprintf(
					"this node resolves its query replacements as one string and splits the result on every comma; "+
						"they were bound as %d values, one per {{ }} segment, which differs only when a value "+
						"holds a comma or the text between the segments matters", len(bound))}}
			}
			// No segment: n8n splits the text as it does a fixed value.
			typed = template
		}
		// Split, filter, then trim — n8n's own stringToArray, in that order.
		// The order is observable: it drops an empty entry from "a,,b" but
		// keeps a whitespace-only one from "a, ,b", which trims to the empty
		// string and binds as one. Reproduced rather than tidied, because the
		// point is to bind what n8n would have bound.
		parts := strings.Split(typed, ",")
		bound := make([]any, 0, len(parts))
		for _, part := range parts {
			if part == "" {
				continue
			}
			bound = append(bound, strings.TrimSpace(part))
		}
		if len(bound) == 0 {
			return nil, nil
		}
		return bound, []Unsupported{{Field: "options.queryReplacement", Severity: SeverityLossy, Reason: fmt.Sprintf(
			"n8n's query replacements were split on the comma into %d bound values, which is what n8n "+
				"itself does with them — its format has no escape, so a value containing a comma was "+
				"already two values there and is two here", len(bound))}}
	default:
		return nil, []Unsupported{{Field: "options.queryReplacement", Severity: SeverityDropped, Reason: fmt.Sprintf(
			"n8n query replacements of type %T were not imported; set Query parameters to a JSON array", value)}}
	}
}

// locatorFromN8N carries a resource locator across, or builds one from a bare
// string — which is the shape older n8n versions stored.
func locatorFromN8N(value any, fallback string) map[string]any {
	switch typed := value.(type) {
	case map[string]any:
		mode, _ := typed["mode"].(string)
		if mode != "name" && mode != "list" {
			mode = "name"
		}
		return property.WriteLocator(property.Locator{Mode: mode, Value: fromN8NValue(typed["value"])})
	case nil:
		if fallback == "" {
			return nil
		}
		return property.WriteLocator(property.Locator{Mode: "name", Value: fallback})
	default:
		return property.WriteLocator(property.Locator{Mode: "name", Value: fromN8NValue(typed)})
	}
}

// postgresWhereToKilas maps n8n's WHERE builder rows onto the condition rows
// this node's control writes.
func postgresWhereToKilas(where map[string]any) ([]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	entries, _ := where["values"].([]any)
	rows := make([]any, 0, len(entries))
	for _, entry := range entries {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		// An absent condition is n8n's own default, which is equality. Only a
		// condition that is present and unrecognised is worth a diagnostic:
		// reporting the default as lossy fills the list with rows where nothing
		// was lost, and a diagnostic list nobody reads is the same as none.
		condition := stringParameter(row, "condition")
		operator, mapped := postgresConditionOperators[condition]
		if !mapped {
			if condition != "" {
				issues = append(issues, Unsupported{Field: "where", Reason: fmt.Sprintf(
					"the n8n condition %q has no equivalent; that row was imported as an equality", condition)})
			}
			operator = "equals"
		}
		rows = append(rows, map[string]any{
			"field":    fromN8NValue(row["column"]),
			"operator": operator,
			"value":    fromN8NValue(row["value"]),
		})
	}
	return rows, issues
}

// postgresConditionOperators is n8n's WHERE vocabulary mapped onto this one.
//
// The null pair is the one worth reading twice. In this product's shared
// condition vocabulary `exists` means the value is present — see
// internal/conditions, and the isNotEmpty mapping above — so n8n's `IS NULL` is
// `notExists` and its `IS NOT NULL` is `exists`. Written the other way round,
// an imported `WHERE col IS NULL` builds `WHERE col IS NOT NULL` and a delete
// removes the exact complement of the rows it was meant to.
//
// A round-trip test cannot catch that: n8nConditionName is the literal inverse
// of this map, so an inversion here is undone symmetrically on the way out and
// the exported workflow matches the imported one. The test that catches it
// asserts the SQL the builder emits.
var postgresConditionOperators = map[string]string{
	"equal": "equals", "!=": "notEquals", "LIKE": "like", "ILIKE": "ilike",
	">": "gt", ">=": "gte", "<": "lt", "<=": "lte",
	"IS NULL": "notExists", "IS NOT NULL": "exists",
}

// postgresToN8N writes the operation set back out.
//
// The values are the same on both sides, so this is a copy rather than a
// translation — which is what makes an imported node round-trip unchanged.
func postgresToN8N(node workflow.Node) (map[string]any, []Lossy) {
	// Written explicitly, and defaulted the same way the import does: the two
	// sides default this key differently, so an absent key means "insert" in
	// n8n and something else here. Never let a default cross.
	operation := defaultString(stringParameter(node.Parameters, "operation"), "insert")
	options, lossy := sqlOptionsToN8N(node.Parameters)
	parameters := map[string]any{"operation": operation, "options": options}
	if operation == "executeQuery" {
		parameters["query"] = toN8NValue(node.Parameters["query"])
		return parameters, lossy
	}
	for _, key := range []string{"schema", "table"} {
		locator, ok := property.ReadLocator(node.Parameters[key])
		if !ok {
			continue
		}
		parameters[key] = map[string]any{
			property.LocatorSentinel: true,
			"mode":                   defaultString(locator.Mode, "name"),
			"value":                  toN8NValue(locator.Value),
		}
	}
	for _, key := range []string{"columns", "returnAll", "limit", "combineConditions", "sort", "restartSequences"} {
		if value, present := node.Parameters[key]; present {
			parameters[key] = toN8NTree(value)
		}
	}
	if operation == "deleteTable" {
		// Always written, for the reason the importer always writes it: the
		// two systems default this key differently, so an absent key means
		// "empty the whole table" over there and "delete matching rows" here.
		// Exporting the absence would hand n8n a TRUNCATE nobody asked for.
		parameters["deleteCommand"] = defaultString(
			stringParameter(node.Parameters, "deleteCommand"), sqlbuild.DeleteRows)
	}
	if rows, ok := node.Parameters["where"].([]any); ok {
		values := make([]any, 0, len(rows))
		for _, entry := range rows {
			row, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			values = append(values, map[string]any{
				"column":    toN8NValue(row["field"]),
				"condition": n8nConditionName(stringParameter(row, "operator")),
				"value":     toN8NValue(row["value"]),
			})
		}
		parameters["where"] = map[string]any{"values": values}
	}
	return parameters, lossy
}

// sqlOptionsToN8N writes the options collection back.
//
// The stored collection carries across whole, and queryReplacement is derived
// from the bound Query Parameters rather than stored alongside them. Derived,
// because n8n binds from the option and this node binds from the field: a
// stored copy would go stale the moment somebody edited the field here, and
// n8n would then run the query with the older values without saying so.
func sqlOptionsToN8N(parameters map[string]any) (map[string]any, []Lossy) {
	options := map[string]any{}
	if stored, ok := parameters["options"].(map[string]any); ok {
		for key, value := range stored {
			options[key] = toN8NTree(value)
		}
	}
	replacement, lossy := queryReplacementToN8N(parameters["queryParameters"])
	if replacement != "" {
		options["queryReplacement"] = replacement
	}
	return options, lossy
}

// queryReplacementToN8N joins bound values the way n8n stores them.
//
// A value containing a comma cannot survive this, because n8n's own format has
// no way to escape one — it splits on every comma at run time. Joined, it would
// silently become two values on arrival, so the export names it as lossy.
func queryReplacementToN8N(value any) (string, []Lossy) {
	if expression.IsExpression(value) {
		if bodies, err := expression.Bodies(textOf(value.(map[string]any)["value"])); err == nil && len(bodies) == 1 && strings.HasPrefix(strings.TrimSpace(bodies[0]), "[") {
			return "={{ " + strings.TrimSpace(bodies[0]) + " }}", nil
		}
		return "", []Lossy{{
			Severity: SeverityBlocking, Field: "queryParameters",
			Reason: "the values of this query come from one expression, and n8n takes them one by one; enter them under " +
				"Query Parameters in n8n before running it",
		}}
	}
	var bound []any
	switch typed := value.(type) {
	case []any:
		bound = typed
	case string:
		// The editor stores this field as the JSON text somebody typed, so a
		// string here is the ordinary case rather than the exception.
		if strings.TrimSpace(typed) == "" {
			return "", nil
		}
		// A number keeps the digits it was typed with.
		decoder := json.NewDecoder(strings.NewReader(typed))
		decoder.UseNumber()
		err := decoder.Decode(&bound)
		if _, after := decoder.Token(); err != nil || after != io.EOF {
			return "", []Lossy{{Field: "queryParameters", Severity: SeverityDropped, Reason: "the query " +
				"parameters are not a JSON array, so they could not be written as n8n query replacements"}}
		}
	default:
		return "", nil
	}
	if slices.ContainsFunc(bound, expression.IsExpression) {
		return queryReplacementSegments(bound)
	}
	parts := make([]string, 0, len(bound))
	for _, entry := range bound {
		text, reason := replacementText(entry)
		if reason != "" {
			// Left out entirely rather than joined into something that would
			// run a different query without saying so.
			return "", []Lossy{replacementsLeftOut(reason)}
		}
		parts = append(parts, text)
	}
	if len(parts) == 0 {
		return "", nil
	}
	return strings.Join(parts, ","), nil
}

// replacementText is a fixed bound value as n8n's comma-separated list holds
// it, or why the list cannot: n8n splits it on every comma without an escape,
// trims each part and drops an empty one, and every part is a text.
func replacementText(value any) (text, reason string) {
	switch typed := value.(type) {
	case string:
		text = typed
	case json.Number:
		text = typed.String()
	case bool, float64:
		text = textOf(typed)
	case int, int64:
		text = fmt.Sprint(typed)
	case nil:
		return "", "is null, which n8n's query replacements cannot carry — every value in them is a text"
	default:
		return "", "is an object or a list, which n8n's query replacements cannot carry — every value in them is a text"
	}
	switch {
	case strings.Contains(text, ","):
		return "", "contains a comma, which n8n's query replacements cannot carry — they are split on every comma and have no escape"
	case text == "" || strings.TrimSpace(text) != text:
		return "", "is empty, or starts or ends with a space, which n8n's query replacements cannot carry — they are trimmed, and an empty one is left out"
	case strings.HasPrefix(text, "="):
		return "", "starts with =, which n8n reads as an expression"
	}
	return text, ""
}

// replacementsLeftOut is about bound values that were not written because of
// one of them.
func replacementsLeftOut(reason string) Lossy {
	return Lossy{Field: "queryParameters", Severity: SeverityDropped, Reason: "a bound value " + reason +
		", so the replacements were left out and the query will run unbound"}
}

// queryReplacementSegments writes bound values that include expressions as
// n8n's expression replacement: one {{ }} segment per value, which n8n
// resolves one by one. A fixed value becomes a segment holding its JSON
// literal, because n8n ignores the text between segments.
func queryReplacementSegments(bound []any) (string, []Lossy) {
	segments := make([]string, 0, len(bound))
	for _, entry := range bound {
		if entry == nil {
			return "", []Lossy{replacementsLeftOut("is null, which n8n's query replacements cannot carry — every value in them is a text")}
		}
		if !expression.IsExpression(entry) {
			literal, err := segmentLiteral(entry)
			if err != nil {
				return "", []Lossy{replacementsLeftOut("could not be written as an n8n query replacement")}
			}
			segments = append(segments, "{{ "+literal+" }}")
			continue
		}
		template := strings.TrimSpace(entry.(map[string]any)["value"].(string))
		bodies, err := expression.Bodies(template)
		if err != nil || len(bodies) != 1 || !strings.HasPrefix(template, "{{") || !strings.HasSuffix(template, "}}") {
			return "", []Lossy{replacementsLeftOut("is an expression that is not exactly one {{ }} segment, which n8n's query replacements cannot carry")}
		}
		segments = append(segments, template)
	}
	return "=" + strings.Join(segments, ", "), nil
}

// segmentLiteral writes a fixed value as a JavaScript literal that holds no
// `{{` or `}}`. n8n ends a segment at the first `}}` after its opener, so a
// nested object's closing braces, or braces inside a string, would end it
// early. Braces inside strings become \u escapes, which JSON and JavaScript
// read back as the same characters, and two structural braces in a row get a
// space between them.
func segmentLiteral(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	var builder strings.Builder
	inString, escaped := false, false
	var previous byte
	for index := 0; index < len(encoded); index++ {
		char := encoded[index]
		switch {
		case inString && escaped:
			escaped = false
		case inString && char == '\\':
			escaped = true
		case inString && char == '"':
			inString = false
		case inString && char == '{':
			builder.WriteString("\\u007b")
			previous = 0
			continue
		case inString && char == '}':
			builder.WriteString("\\u007d")
			previous = 0
			continue
		case !inString && char == '"':
			inString = true
		case !inString && (char == '{' || char == '}') && previous == char:
			builder.WriteByte(' ')
		}
		builder.WriteByte(char)
		previous = char
	}
	return builder.String(), nil
}

// n8nConditionName is the inverse of postgresConditionOperators.
func n8nConditionName(operator string) string {
	for name, mapped := range postgresConditionOperators {
		if mapped == operator {
			return name
		}
	}
	return "equal"
}

// --- helpers ----------------------------------------------------------------

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// stickyToKilas carries an annotation across unchanged.
//
// Every field is geometry or presentation, so there is nothing to translate and
// nothing that can be unsupported: a note that arrives with a colour KilasFlow
// draws differently is still the same note. Absent fields are left absent so
// the node definition's defaults apply, rather than being pinned to n8n's.
func stickyToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	if content := stringParameter(node.Parameters, "content"); content != "" {
		parameters["content"] = content
	}
	for _, key := range []string{"width", "height", "color"} {
		if value, ok := numberParameter(node.Parameters, key); ok {
			parameters[key] = value
		}
	}
	return parameters, nil
}

// stickyToN8N is the exact inverse, so an annotation round-trips byte for byte
// in the fields n8n reads.
func stickyToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	if content := stringParameter(node.Parameters, "content"); content != "" {
		parameters["content"] = content
	}
	for _, key := range []string{"width", "height", "color"} {
		if value, ok := numberParameter(node.Parameters, key); ok {
			parameters[key] = value
		}
	}
	return parameters, nil
}

func embeddingsOpenAiToKilas(node Node) (map[string]any, []Unsupported) {
	converted, _ := packToKilas(node)
	if converted == nil {
		converted = map[string]any{}
	}
	converted["mode"] = "cluster"
	var issues []Unsupported
	if name := locatorName(node.Parameters["model"]); name != "" {
		converted["model"] = name
	} else {
		// n8n omits a model left at its default, and the default changed after
		// version 1, so the absent key is read at the node's own version.
		fallback := "text-embedding-3-small"
		if node.TypeVersion != 0 && node.TypeVersion < 1.1 {
			fallback = "text-embedding-ada-002"
		}
		converted["model"] = fallback
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "model",
			Reason: fmt.Sprintf("the node names no model, which n8n reads as its default at this version, %s; "+
				"that model was written explicitly, because vectors from another model would not match the stored ones", fallback),
		})
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		if raw, present := options["baseURL"]; present {
			if base := strings.TrimSpace(fmt.Sprint(raw)); base != "" && base != "<nil>" {
				converted["baseUrl"] = base
			}
		}
	}
	kept, _ := converted["options"].(map[string]any)
	if kept["dimensions"] != nil && kept["dimensions"] != "" {
		converted[nodes.EmbeddingsDimensionsKey] = kept["dimensions"]
		delete(kept, "dimensions")
	}
	if size := kept["batchSize"]; size != nil && size != 512.0 {
		issues = append(issues, Unsupported{Severity: SeverityDropped, Field: "options.batchSize",
			Reason: fmt.Sprintf("this node sent %v texts in a request, and the size of a request is the server's own choice here; "+
				"a provider that takes fewer at a time refuses it", size)})
	}
	if limit := kept["timeout"]; limit != nil && limit != -1.0 {
		issues = append(issues, Unsupported{Severity: SeverityDropped, Field: "options.timeout",
			Reason: "this node limited the time of a request, which is not carried; set Timeout (ms) on it if 60 seconds are not right"})
	}
	return converted, issues
}

func extractFromFileToKilas(node Node) (map[string]any, []Unsupported) {
	converted, issues := packToKilas(node)
	if converted == nil {
		converted = map[string]any{}
	}
	// n8n keeps the CSV delimiter among the options; the native node has it
	// as a parameter of its own. A CSV, XLSX or ODS read's other options are
	// the ones the legacy Spreadsheet File node has, and one the native
	// readers do not implement blocks the node, because the run would read
	// other data.
	sourceOperation := strings.ToLower(strings.TrimSpace(fmt.Sprint(converted["operation"])))
	readsCSV := converted["operation"] == nil || sourceOperation == "csv"
	readsSpreadsheet := readsCSV || sourceOperation == "xlsx" || sourceOperation == "ods"
	rawOptions, _ := node.Parameters["options"].(map[string]any)
	// Read before the lift below, which may share the map.
	rawDelimiter := rawOptions["delimiter"]
	if readsSpreadsheet {
		if unsupported := spreadsheetReadUnsupportedOptions(rawOptions); len(unsupported) > 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "options",
				Reason: "this Extract From File sets the option " + strings.Join(unsupported, ", ") +
					", which the native Extract From File does not implement, so it would read different data; remove the option or rebuild the step without it",
			})
		}
	}
	if options, ok := converted["options"].(map[string]any); ok {
		// RAW Data is a parameter of the native node's own; on, it reads a
		// workbook's cells typed as n8n's does, and off is its default.
		if rawData, set := options["rawData"]; set && (rawData == true || rawData == false) {
			delete(options, "rawData")
			if len(options) == 0 {
				delete(converted, "options")
			}
			if rawData == true && readsSpreadsheet {
				converted["rawData"] = true
			}
		}
		if delimiter, set := options["delimiter"]; set {
			delete(options, "delimiter")
			if len(options) == 0 {
				delete(converted, "options")
			}
			if delimiter != nil && delimiter != "" {
				if readsCSV {
					if reason := spreadsheetFileDelimiterRefusal("this Extract From File", rawDelimiter); reason != "" {
						issues = append(issues, Unsupported{
							Severity: SeverityBlocking, Field: "options.delimiter",
							Reason: reason + "; set one character (or \\t for a tab) or the run fails",
						})
					} else {
						// The options came through as n8n wrote them, so an
						// expression is still in n8n's dialect here.
						converted["delimiter"] = fromN8NValue(delimiter)
					}
				} else {
					issues = append(issues, Unsupported{
						Severity: SeverityDropped, Field: "options.delimiter",
						Reason: fmt.Sprintf("a column delimiter applies to CSV only, and this node reads %q, so it was not carried", strings.ToLower(strings.TrimSpace(fmt.Sprint(converted["operation"])))),
					})
				}
			}
		}
	}
	// n8n defaults a missing operation to its CSV reader; fmt.Sprint of an
	// absent key prints "<nil>", so presence is checked before the text form.
	raw, present := converted["operation"]
	if !present {
		converted["operation"] = "csv"
		return converted, issues
	}
	switch strings.ToLower(strings.TrimSpace(fmt.Sprint(raw))) {
	case "pdf", "extractfrompdf":
		converted["operation"] = "pdf"
	case "text", "fromfile", "extractfromfile":
		converted["operation"] = "text"
	case "json", "extractfromjson", "fromjson":
		// n8n spells the JSON operation `fromJson`; a template such as 3647
		// uses it and the node runs it.
		converted["operation"] = "json"
	case "xml":
		// n8n's Extract From XML moves the file's text into a field, as the
		// text operation does; turning it into JSON is the XML node's job,
		// which the templates chain after it.
		converted["operation"] = "text"
	case "xls":
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking,
			Field:    "operation",
			Reason: "this Extract From File reads an Excel 97-2003 workbook (.xls, the binary BIFF format), which this server has no reader for: " +
				"it reads XLSX, ODS and CSV. Save the file in one of those formats where it is made and choose that operation, or the run fails",
		})
	case "csv", "xlsx", "ods", "binarytoproperty", "binarytopropery":
		// n8n spells the operation binaryToPropery (one r); both spellings
		// normalise to the canonical one the node declares.
		converted["operation"] = "binarytoproperty"
		if strings.ToLower(strings.TrimSpace(fmt.Sprint(raw))) != "binarytopropery" {
			converted["operation"] = strings.ToLower(strings.TrimSpace(fmt.Sprint(raw)))
		}
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking,
			Field:    "operation",
			Reason:   fmt.Sprintf("this Extract From File reads %q, which this server has no reader for; rebuild the step around an operation the node runs (csv, xlsx, ods, json, text, xml, pdf or binaryToProperty) or the run fails", strings.TrimSpace(fmt.Sprint(raw))),
		})
	}
	if converted["operation"] == "binarytoproperty" {
		// n8n writes the base64 text itself.
		converted["base64As"] = nodes.ExtractBase64Text
	}
	if field := textOf(converted["destinationKey"]); strings.Contains(field, ".") {
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "destinationKey",
			Reason: fmt.Sprintf("n8n writes the file's content to a field inside another one, and here the field is named %q: write a name without a dot, and read that name in the later steps", field)})
	}
	// n8n's text, JSON, XML and base64 reads write to the field named data unless
	// told otherwise, and leave that default out of the file; the native
	// node's own default is text, the field a PDF read fills in both. Writing
	// n8n's default down keeps every later $json.data pointing at the file.
	if operation := converted["operation"]; operation == "text" || operation == "json" || operation == "binarytoproperty" {
		if _, named := converted["destinationKey"]; !named {
			converted["destinationKey"] = "data"
		}
	}
	return converted, issues
}

// extractFromFileToN8N writes the delimiter and RAW Data back among n8n's
// options.
func extractFromFileToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written, issues := packToN8N(node)
	if written == nil {
		written = map[string]any{}
	}
	// Written out always: n8n reads a CSV when there is none, this node a PDF.
	switch operation := strings.TrimSpace(textOf(written["operation"])); strings.ToLower(operation) {
	case "":
		written["operation"] = nodes.ExtractOperationPDF
	case nodes.ExtractOperationDOCX:
		issues = append(issues, Lossy{Severity: SeverityBlocking, Field: "operation",
			Reason: "n8n's Extract From File reads no Word document: convert the file to PDF or text before this step in n8n"})
	case nodes.ExtractOperationJSON:
		written["operation"] = "fromJson"
	case strings.ToLower(nodes.ExtractOperationToBinary), "binarytopropery":
		// Spelled as n8n spells it.
		written["operation"] = "binaryToPropery"
		if textOf(written["base64As"]) != nodes.ExtractBase64Text {
			issues = append(issues, Lossy{Severity: SeverityLossy, Field: "base64As",
				Reason: "this step writes an object with the base64 text in dataBase64 and the file's type in mimeType, and n8n writes the base64 text alone: a later node that reads the object has to read the field itself"})
		}
	}
	delete(written, "base64As")
	// n8n has no such setting: it writes a date the way the sheet shows it.
	delete(written, "dates")
	lifted := map[string]any{}
	if rawData, present := written["rawData"]; present {
		delete(written, "rawData")
		if rawData == true {
			lifted["rawData"] = true
		}
	}
	if delimiter, present := written["delimiter"]; present {
		delete(written, "delimiter")
		if delimiter != nil && delimiter != "" {
			lifted["delimiter"] = toN8NValue(delimiter)
		}
	}
	if len(lifted) == 0 {
		return written, issues
	}
	options, _ := written["options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
	}
	for key, value := range lifted {
		options[key] = value
	}
	written["options"] = options
	return written, issues
}

// packToKilas carries a generated pack's parameters through unchanged.
//
// A pack node's parameter *names* are the ones the package it mirrors chose —
// that is the whole point of generating from the same document — so there is
// nothing to rename. What does change is the expression dialect: n8n marks an
// expression with a leading `=` on a plain string, KilasFlow with an explicit
// marker, and a template that omitted a parameter to rely on its default has
// nothing here at all and picks the pack's own default up at run time.
func packToKilas(node Node) (map[string]any, []Unsupported) {
	if len(node.Parameters) == 0 {
		return nil, nil
	}
	converted := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		converted[key] = nestedFixedText(fromN8NValue(value))
	}
	return converted, nil
}

// nestedFixedText takes the `=` off a string inside value that has no template
// in it. In n8n such a string is an expression that says its own text, as in a
// folder's `"value": "=1AbC"`; carried as it is, the `=` would be part of the id.
// A nested template keeps its `=`: the nodes that take one read it there.
func nestedFixedText(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		if mode, _ := typed["mode"].(string); mode == "expression" {
			return value
		}
		out := make(map[string]any, len(typed))
		for key, nested := range typed {
			out[key] = nestedFixedText(nested)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, nested := range typed {
			out[index] = nestedFixedText(nested)
		}
		return out
	case string:
		if after, found := strings.CutPrefix(typed, "="); found && !strings.Contains(after, "{{") {
			return after
		}
	}
	return value
}

// packToN8N carries them back out, restoring the `=` prefix.
func packToN8N(node workflow.Node) (map[string]any, []Lossy) {
	if len(node.Parameters) == 0 {
		return nil, nil
	}
	converted := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		converted[key] = toN8NValue(value)
	}
	return converted, nil
}

// telegramToN8N writes the pack's parameters back into n8n's shape.
//
// The Additional Fields go back under the collection n8n reads, in its own
// snake_case names; a pack key with no n8n equivalent is named rather than
// dropped quietly, because the alternative is a round trip that looks clean and
// sends different messages.
func telegramToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, _ := packToN8N(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	additional := map[string]any{}
	for n8nKey, packKey := range telegramAdditionalFieldKeys {
		if packKey == "text" && node.Parameters["resource"] != "callback" {
			continue // a message's text is the node's own setting
		}
		if value, present := node.Parameters[packKey]; present && value != nil && value != "" {
			additional[n8nKey] = toN8NValue(value)
			delete(parameters, packKey)
		}
	}
	if len(additional) > 0 {
		parameters["additionalFields"] = additional
	}
	for key, value := range telegramKeyboardFields(node.Parameters["replyMarkup"]) {
		parameters[key] = value
	}
	if name, _ := node.Parameters["binaryPropertyName"].(string); name != "" {
		parameters["binaryData"] = true
	}
	// A send and wait's collections nest their expressions (a wait limit's
	// time, a label): each goes back with its own `=`.
	for _, key := range []string{"approvalOptions", "options"} {
		if value, present := node.Parameters[key]; present {
			parameters[key] = deepToN8NValue(value)
		}
	}
	return parameters, nil
}

// telegramOperations mirrors the operations packs/telegram declares, resource
// by resource.
//
// Mirrored rather than imported for the same reason the node-type constants
// are: the adapter must not depend on the node pack. TestTelegramOperationsMatch
// ThePack keeps the two in step, so a pack that gains an operation and a
// mapping that forgets it cannot drift apart silently.
var telegramOperations = map[string][]string{
	"message": {"sendMessage", "sendPhoto", "sendDocument", "sendAnimation", "sendAudio", "sendVideo",
		"sendSticker", "sendMediaGroup", "sendLocation", "sendChatAction", "editMessageText",
		"deleteMessage", "pinChatMessage", "unpinChatMessage", "sendAndWait"},
	"chat":     {"get", "administrators", "member", "leave", "setTitle", "setDescription"},
	"callback": {"answerQuery", "answerInlineQuery"},
	"file":     {"get"},
}

// telegramAdditionalFieldKeys maps n8n's Additional Fields members onto the
// pack's parameter names.
//
// n8n stores per-send options under `additionalFields` with the Bot API's own
// snake_case names, and the pack reads them at the top level in camel case.
// Copying the collection through verbatim meant HTML formatting was silently
// dropped and messages arrived with raw tags.
var telegramAdditionalFieldKeys = map[string]string{
	"parse_mode":               "parseMode",
	"caption":                  "caption",
	"disable_notification":     "disableNotification",
	"reply_to_message_id":      "replyToMessageId",
	"message_thread_id":        "messageThreadId",
	"disable_web_page_preview": "disableLinkPreview",
	"text":                     "text",
	"show_alert":               "showAlert",
	"url":                      "url",
	"cache_time":               "cacheTime",
	"protect_content":          "protectContent",
	"fileName":                 "fileName",
	"duration":                 "duration",
	"width":                    "width",
	"height":                   "height",
	"performer":                "performer",
	"title":                    "trackTitle",
}

// telegramDefaultOperations are what n8n runs for a resource whose node names
// no operation: an export leaves out every setting that is still at its
// default, so "get file" comes without one.
var telegramDefaultOperations = map[string]string{
	"message": "sendMessage", "chat": "get", "callback": "answerQuery", "file": "get",
}

// telegramToKilas maps n8n's Telegram node onto the pack.
//
// Two things the verbatim copy got wrong, and both of them changed what the
// workflow did: an operation the pack does not have activated and then failed
// at run time, and every Additional Field was dropped because the two nodes
// keep them in different places.
func telegramToKilas(node Node) (map[string]any, []Unsupported) {
	converted, _ := packToKilas(node)
	issues := make([]Unsupported, 0)
	if converted == nil {
		converted = map[string]any{}
	}

	resource := stringParameter(node.Parameters, "resource")
	operation := stringParameter(node.Parameters, "operation")
	if resource == "" {
		resource = "message"
	}
	if operation == "" {
		operation = telegramDefaultOperations[resource]
		if resource != "message" && operation != "" {
			converted["operation"] = operation
		}
	}
	if operation != "" && !telegramOperationKnown(resource, operation) {
		// Blocking, and it blocks *before* the node can activate: n8n's
		// rich-message operations have no pack request, so the node would
		// activate and then fail on its first run.
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("the n8n Telegram operation %q on resource %q has no equivalent in this "+
				"server's Telegram node; replace the node or rebuild the call as an HTTP Request before "+
				"activating", operation, resource),
		})
	}

	additional, _ := node.Parameters["additionalFields"].(map[string]any)
	for _, key := range sortedKeys(additional) {
		if value := additional[key]; value != nil && value != "" {
			if mapped, known := telegramAdditionalFieldKeys[key]; known {
				converted[mapped] = fromN8NValue(value)
				continue
			}
		}
		// Off is what this server's node does anyway.
		if additional[key] == nil || (key == "appendAttribution" && additional[key] == false) {
			continue
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "additionalFields." + key,
			Reason: fmt.Sprintf("the n8n Telegram option %q has no equivalent in this server's Telegram "+
				"node and was not carried", key),
		})
	}
	if resource == "message" && operation == "sendMessage" {
		// Two things n8n does without saying so in the node: a text with no
		// Parse Mode is read as Markdown, and from version 1.2 on a link gets
		// no preview.
		if converted["parseMode"] == nil {
			converted["parseMode"] = "Markdown"
		}
		if converted["disableLinkPreview"] == nil && node.TypeVersion >= 1.2 {
			converted["disableLinkPreview"] = true
		}
	}
	if media := telegramMediaGroup(node.Parameters["media"]); media != nil {
		converted["media"] = media
	}

	// The binary attachment: n8n uploads the field named here, `data` unless
	// the node says otherwise, when Binary File is on, and sends the File
	// setting when it is off. The pack uploads whenever a field is named.
	delete(converted, "binaryData")
	if upload, isFixed := node.Parameters["binaryData"].(bool); upload {
		if converted["binaryPropertyName"] == nil || converted["binaryPropertyName"] == "" {
			converted["binaryPropertyName"] = "data"
		}
		delete(converted, "file")
	} else if isFixed || node.Parameters["binaryData"] == nil {
		delete(converted, "binaryPropertyName")
	}

	// The reply markup: n8n selects a keyboard *type* and keeps each type's
	// rows in its own collection, while the pack takes the Bot API's JSON.
	if kind, chosen := node.Parameters["replyMarkup"].(string); chosen {
		if markup, known := telegramReplyMarkup(kind, node.Parameters); known {
			delete(converted, "replyMarkup")
			for _, key := range []string{"inlineKeyboard", "replyKeyboard", "replyKeyboardOptions", "forceReply", "replyKeyboardRemove"} {
				delete(converted, key)
			}
			if markup != nil {
				converted["replyMarkup"] = markup
			}
		}
	}
	if resource == "message" && operation == "sendAndWait" {
		issues = append(issues, telegramSendAndWaitToKilas(node, converted)...)
	}
	if _, present := node.Parameters["appendAttribution"]; present {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "appendAttribution",
			Reason: "n8n appends an attribution line to the message; this server's Telegram node does not, " +
				"and the option was not carried",
		})
	}
	return converted, issues
}

// telegramHitlParameters are n8n's "Approve Within Chat" settings that only
// shape how the chat behaves around its callback buttons (answered through the
// bot's own webhook, which this server's node does not offer). They are not
// carried. chatApproval and approverIds are: they say who may approve, and
// dropping them would let a node that only named approvers could answer run
// with link buttons anyone in the chat can press once the advisory blocking
// issue is overridden. Carried, chatApproval keeps the node's own rule
// (packs/telegram Validate) refusing activation until it is switched off.
var telegramHitlParameters = []string{"unauthorizedReplyText", "postDecisionBehavior", "advancedInteractivityNotice"}

// telegramSendAndWaitToKilas reads a Telegram send and wait: the response
// settings every channel shares, its options (the same ones Gmail's reads),
// and n8n's in-chat approval, which is refused when it is on.
func telegramSendAndWaitToKilas(node Node, converted map[string]any) []Unsupported {
	issues := sendAndWaitToKilas("Telegram", false, node, converted)
	delete(converted, "options")
	if options, _ := node.Parameters["options"].(map[string]any); len(options) > 0 {
		carried := map[string]any{}
		for _, key := range sortedKeys(options) {
			value := options[key]
			if value == nil {
				continue
			}
			if !gmailSendAndWaitOptions[key] {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options." + key,
					Reason: fmt.Sprintf("the n8n send-and-wait option %q has no equivalent in this server's Telegram node and was not carried", key),
				})
				continue
			}
			carried[key] = deepFromN8NValue(value)
		}
		if len(carried) > 0 {
			converted["options"] = carried
		}
	}
	if approval, _ := node.Parameters["chatApproval"].(bool); approval {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "chatApproval",
			Reason: "this node approves within the Telegram chat, which takes the bot's webhook over; this server's " +
				"Telegram send and wait approves through link buttons that open the run's response page. Turn Approve " +
				"Within Chat off before activating; until then the node is refused, so approvers it named are not " +
				"replaced by anyone who can press a link",
		})
	}
	for _, key := range telegramHitlParameters {
		delete(converted, key)
	}
	return issues
}

// TelegramOperationKnown reports whether the pack declares a resource/operation
// pair. Exported so the mirror above can be pinned against the pack itself.
func TelegramOperationKnown(resource, operation string) bool {
	return telegramOperationKnown(resource, operation)
}

// telegramOperationKnown reports whether the pack declares a resource/operation
// pair.
func telegramOperationKnown(resource, operation string) bool {
	for _, candidate := range telegramOperations[strings.ToLower(resource)] {
		if candidate == operation {
			return true
		}
	}
	return false
}

// telegramReplyMarkup is the Bot API's reply_markup for the keyboard type a
// node chose, nil when it chose none. A type this does not know stays as it is.
func telegramReplyMarkup(kind string, parameters map[string]any) (markup map[string]any, known bool) {
	settings := func(key string) map[string]any {
		markup := map[string]any{}
		stored, _ := parameters[key].(map[string]any)
		for name, value := range stored {
			if value != nil {
				markup[name] = fromN8NValue(value)
			}
		}
		return markup
	}
	switch kind {
	case "", "none":
		return nil, true
	case "inlineKeyboard":
		if rows := telegramKeyboardRows(parameters["inlineKeyboard"]); len(rows) > 0 {
			return map[string]any{"inline_keyboard": rows}, true
		}
		return nil, true
	case "replyKeyboard":
		rows := telegramKeyboardRows(parameters["replyKeyboard"])
		if len(rows) == 0 {
			return nil, true
		}
		markup = settings("replyKeyboardOptions")
		markup["keyboard"] = rows
		return markup, true
	case "forceReply":
		markup = settings("forceReply")
		markup["force_reply"] = true
		return markup, true
	case "replyKeyboardRemove":
		markup = settings("replyKeyboardRemove")
		markup["remove_keyboard"] = true
		return markup, true
	}
	return nil, false
}

// telegramKeyboardRows turns n8n's keyboard collection into the Bot API's rows.
//
// n8n's shape is a list of rows, each holding a list of buttons, each with a
// text and its own additional fields; the Bot API wants an array of arrays of
// button objects, for an inline keyboard and a reply keyboard alike.
func telegramKeyboardRows(value any) []any {
	collection, _ := value.(map[string]any)
	rows, _ := collection["rows"].([]any)
	keyboard := make([]any, 0, len(rows))
	for _, entry := range rows {
		row, _ := entry.(map[string]any)
		buttons, _ := row["row"].(map[string]any)
		list, _ := buttons["buttons"].([]any)
		converted := make([]any, 0, len(list))
		for _, item := range list {
			button, _ := item.(map[string]any)
			built := map[string]any{}
			if text, present := button["text"]; present {
				built["text"] = fromN8NValue(text)
			}
			if extra, ok := button["additionalFields"].(map[string]any); ok {
				for key, extraValue := range extra {
					if extraValue != nil {
						built[key] = deepFromN8NValue(extraValue)
					}
				}
			}
			if len(built) > 0 {
				converted = append(converted, built)
			}
		}
		if len(converted) > 0 {
			keyboard = append(keyboard, converted)
		}
	}
	return keyboard
}

// telegramKeyboardFields turns the pack's reply markup back into n8n's keyboard
// type and the collections that go with it, nil when it is none that n8n has.
func telegramKeyboardFields(value any) map[string]any {
	markup, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	rest := func(leftOut ...string) map[string]any {
		settings := map[string]any{}
		for key, value := range markup {
			if !slices.Contains(leftOut, key) {
				settings[key] = deepToN8NValue(value)
			}
		}
		return settings
	}
	rows := func(list any) map[string]any {
		keyboard, _ := list.([]any)
		collection := make([]any, 0, len(keyboard))
		for _, entry := range keyboard {
			row, _ := entry.([]any)
			buttons := make([]any, 0, len(row))
			for _, item := range row {
				button, isObject := item.(map[string]any)
				if !isObject {
					button = map[string]any{"text": item}
				}
				extra := map[string]any{}
				for key, value := range button {
					if key != "text" {
						extra[key] = deepToN8NValue(value)
					}
				}
				buttons = append(buttons, map[string]any{"text": toN8NValue(button["text"]), "additionalFields": extra})
			}
			collection = append(collection, map[string]any{"row": map[string]any{"buttons": buttons}})
		}
		return map[string]any{"rows": collection}
	}
	switch {
	case markup["inline_keyboard"] != nil:
		return map[string]any{"replyMarkup": "inlineKeyboard", "inlineKeyboard": rows(markup["inline_keyboard"])}
	case markup["keyboard"] != nil:
		return map[string]any{"replyMarkup": "replyKeyboard", "replyKeyboard": rows(markup["keyboard"]), "replyKeyboardOptions": rest("keyboard")}
	case markup["force_reply"] != nil:
		return map[string]any{"replyMarkup": "forceReply", "forceReply": rest()}
	case markup["remove_keyboard"] != nil:
		return map[string]any{"replyMarkup": "replyKeyboardRemove", "replyKeyboardRemove": rest()}
	}
	return nil
}

// telegramMediaGroup is the Bot API's media list for an album: n8n keeps each
// entry's caption and parse mode in a collection of their own.
func telegramMediaGroup(value any) []any {
	collection, _ := value.(map[string]any)
	rows, isList := collection["media"].([]any)
	if !isList {
		return nil
	}
	media := make([]any, 0, len(rows))
	for _, entry := range rows {
		row, _ := entry.(map[string]any)
		built := map[string]any{"type": "photo"}
		extra, _ := row["additionalFields"].(map[string]any)
		for _, fields := range []map[string]any{row, extra} {
			for key, value := range fields {
				if key != "additionalFields" && value != nil {
					built[key] = fromN8NValue(value)
				}
			}
		}
		media = append(media, built)
	}
	return media
}

// telegramTriggerToKilas carries the trigger's parameters and names the ones
// KilasFlow does not have.
//
// n8n's Telegram trigger stores its Additional Fields under the same key this
// one does, so the shape carries straight through. What does not carry is
// reported rather than dropped: a parameter that silently disappears leaves a
// workflow that looks identical to the one it came from and behaves differently.
func telegramTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	converted, _ := packToKilas(node)
	var issues []Unsupported

	additional, _ := node.Parameters["additionalFields"].(map[string]any)
	for key, reason := range map[string]string{
		"restrictToChatIds": "KilasFlow names this Restrict to chat IDs and reads it from `additionalFields.chatIds`",
		"restrictToUserIds": "KilasFlow names this Restrict to user IDs and reads it from `additionalFields.userIds`",
	} {
		if _, present := additional[key]; present {
			issues = append(issues, Unsupported{Field: "additionalFields." + key, Reason: reason})
		}
	}
	return converted, issues
}

// splitInBatchesToKilas maps n8n's Loop Over Items onto the bounded loop.
//
// The versions do not agree about what the node's outputs are. v3 split one
// batch output into `done` (0) and `loop` (1); v1/v2 have a single output that
// emits each batch, and the loop ends when an If node reads
// `$node["…"].context["noItemsLeft"]`. The port is remapped where the ports are
// resolved (see legacyOutputPort), and that If works as it is.
func splitInBatchesToKilas(node Node) (map[string]any, []Unsupported) {
	converted := map[string]any{}
	if size, ok := numberOrExpression(node.Parameters["batchSize"]); ok {
		converted["batchSize"] = size
	} else if node.TypeVersion > 0 && node.TypeVersion < 3 {
		// The default of versions 1 and 2, which an export leaves out. Version 3
		// has this node's, one.
		converted["batchSize"] = 10.0
	}
	// n8n's loop has no iteration bound: it runs until its items are exhausted.
	// This server's fails rather than truncating, so the bound is written
	// explicitly at the instance-wide ceiling — an imported loop that would
	// legitimately run a few hundred batches must not inherit a lower default
	// and die halfway, which reads as a defect in the data rather than a
	// limit nobody chose.
	converted["maxIterations"] = float64(workflow.MaxLoopIterations)
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		if reset := options["reset"]; reset != nil && reset != false {
			converted["reset"] = constantOrMarker(reset)
		}
	}
	return converted, nil
}

func splitInBatchesToN8N(node workflow.Node) (map[string]any, []Lossy) {
	var lossy []Lossy
	written := map[string]any{"options": map[string]any{}}
	if size, present := node.Parameters["batchSize"]; present {
		written["batchSize"] = toN8NValue(size)
	}
	if reset, present := node.Parameters["reset"]; present {
		written["options"] = map[string]any{"reset": toN8NValue(reset)}
		if reset != false && workflow.KeepsOldResults(node.Settings) {
			lossy = append(lossy, oldResultsLossy("reset", "does not read Start again, and n8n starts the loop again on it"))
		}
	}
	// maxIterations is KilasFlow's own bound and has no n8n equivalent; n8n
	// loops until the items run out. The ceiling this importer writes itself
	// carries no information n8n lacks, so it goes quietly; a bound somebody
	// lowered is named, because n8n will run past it.
	if max, present := node.Parameters["maxIterations"]; present {
		if numberSetting(max) != float64(workflow.MaxLoopIterations) {
			lossy = append(lossy, Lossy{
				Field:  "maxIterations",
				Reason: "KilasFlow's iteration bound has no n8n equivalent; the exported loop runs until its items are exhausted",
			})
		}
	}
	return written, lossy
}

// --- Data shaping -------------------------------------------------------------

// namedList reads n8n's `{values: [...]}` fixed collection into names.
func namedList(value any, key string) []string {
	wrapper, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	entries, _ := wrapper["values"].([]any)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		row, _ := entry.(map[string]any)
		if name, _ := row[key].(string); strings.TrimSpace(name) != "" {
			names = append(names, strings.TrimSpace(name))
		}
	}
	return names
}

func aggregateToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	converted := map[string]any{
		"aggregate": defaultString(stringParameter(node.Parameters, "aggregate"), "aggregateIndividualFields"),
	}
	// n8n's key is `fieldToAggregate` (singular), not `values`: a fixed
	// collection read under the wrong key imports empty and then fails
	// activation with "needs at least one field name" — with no issue
	// saying why.
	if wrapper, ok := node.Parameters["fieldsToAggregate"].(map[string]any); ok {
		entries, _ := wrapper["fieldToAggregate"].([]any)
		if len(entries) == 0 {
			entries, _ = wrapper["values"].([]any)
		}
		fields := make([]string, 0, len(entries))
		outputs, renames := make([]string, 0, len(entries)), false
		for _, entry := range entries {
			row, _ := entry.(map[string]any)
			if row == nil {
				continue
			}
			name, _ := row["fieldToAggregate"].(string)
			if strings.TrimSpace(name) == "" {
				continue
			}
			fields = append(fields, strings.TrimSpace(name))
			// n8n reads the name only where its switch is on, and keeps one
			// that somebody filled in before switching it off.
			renamed := ""
			if row["renameField"] == true {
				given, fixed := constantOrMarker(row["outputFieldName"]).(string)
				if renamed = strings.TrimSpace(given); strings.Contains(renamed, ",") || !fixed && row["outputFieldName"] != nil {
					issues = append(issues, Unsupported{
						Severity: SeverityLossy, Field: "fieldsToAggregate",
						Reason: fmt.Sprintf("the list of %q was called %s in n8n, and this server's Aggregate takes a fixed name without a comma; "+
							"set Output field names, and change what reads it", strings.TrimSpace(name), shownText(textOf(row["outputFieldName"]))),
					})
					renamed = ""
				}
				renames = renames || renamed != ""
			}
			outputs = append(outputs, renamed)
		}
		if len(fields) == 0 && len(wrapper) > 0 {
			issues = append(issues, Unsupported{
				Field:  "fieldsToAggregate",
				Reason: "this Aggregate lists fields in a shape the importer could not read; add the field names before running the workflow",
			})
		}
		if len(fields) > 0 {
			converted["fieldsToAggregate"] = joinedNames(fields)
		}
		if renames {
			converted["outputNames"] = strings.Join(outputs, ",")
		}
	}
	if converted["aggregate"] == "aggregateAllItemData" {
		choice, key := "", ""
		switch stringParameter(node.Parameters, "include") {
		case "specifiedFields":
			choice, key = "selectedFields", "fieldsToInclude"
		case "allFieldsExcept":
			choice, key = "allFieldsExcept", "fieldsToExclude"
		}
		if key != "" {
			converted["itemFields"] = choice
			if fields := namedList(node.Parameters[key], "field"); len(fields) > 0 {
				converted["itemFieldNames"] = joinedNames(fields)
			} else if fields := stringParameter(node.Parameters, key); fields != "" {
				converted["itemFieldNames"] = constantOrMarker(fields)
			} else {
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: key,
					Reason: "this node keeps some of each item's fields, and none is named; name them under Field names, or choose every field",
				})
			}
		}
	}
	options, _ := node.Parameters["options"].(map[string]any)
	for key, own := range aggregateSwitches {
		if value := constantOrMarker(options[key]); value == true || expression.IsExpression(value) {
			converted[own] = value
		}
	}
	if options["disableDotNotation"] == true {
		converted["dotNotation"] = false
	}
	if options["includeBinaries"] == true && options["keepOnlyUnique"] == true {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "options.keepOnlyUnique",
			Reason: "this node left out a file that was the same as an earlier one; here every file is kept",
		})
	}
	if name := stringParameter(node.Parameters, "destinationFieldName"); name != "" {
		converted["destinationFieldName"] = constantOrMarker(name)
	} else if node.Parameters["destinationFieldName"] == "" && converted["aggregate"] == "aggregateAllItemData" {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "destinationFieldName",
			Reason: "n8n put the list in a field without a name; here the field is called data",
		})
	}
	return converted, issues
}

// aggregateSwitches are the options of n8n's Aggregate that are a switch of
// this server's node, by its name for them.
var aggregateSwitches = map[string]string{"mergeLists": "mergeLists", "keepMissing": "keepMissing", "includeBinaries": "includeFiles"}

func aggregateToN8N(node workflow.Node) (map[string]any, []Lossy) {
	options := map[string]any{}
	written := map[string]any{
		"aggregate": defaultString(stringParameter(node.Parameters, "aggregate"), "aggregateIndividualFields"),
		"options":   options,
	}
	values := make([]any, 0, 2)
	// An import from before this node had names for its lists kept them as
	// `source>output` pairs, which only an export reads.
	renames := map[string]string{}
	for _, pair := range strings.Split(stringParameter(node.Parameters, "outputFieldNames"), ",") {
		if source, output, found := strings.Cut(pair, ">"); found {
			renames[strings.TrimSpace(source)] = strings.TrimSpace(output)
		}
	}
	names := strings.Split(textOf(toN8NValue(node.Parameters["outputNames"])), ",")
	if expression.IsExpression(node.Parameters["outputNames"]) {
		names = []string{}
	}
	for position, field := range namesOf(node.Parameters["fieldsToAggregate"]) {
		if trimmed := strings.TrimSpace(field); trimmed != "" {
			row := map[string]any{"fieldToAggregate": trimmed}
			renamed := renames[trimmed]
			if position < len(names) && strings.TrimSpace(names[position]) != "" {
				renamed = strings.TrimSpace(names[position])
			}
			if renamed != "" {
				row["renameField"], row["outputFieldName"] = true, renamed
			}
			values = append(values, row)
		}
	}
	// n8n's key is `fieldToAggregate`: writing `values` produces a node n8n
	// opens with "No fields specified".
	written["fieldsToAggregate"] = map[string]any{"fieldToAggregate": values}
	if name, _ := toN8NValue(node.Parameters["destinationFieldName"]).(string); name != "" {
		written["destinationFieldName"] = name
	}
	if include := stringParameter(node.Parameters, "include"); include != "" {
		written["include"] = include
		if fields := stringParameter(node.Parameters, "fieldsToInclude"); fields != "" {
			written["fieldsToInclude"] = fields
		}
	}
	fields := textOf(toN8NValue(node.Parameters["itemFieldNames"]))
	switch stringParameter(node.Parameters, "itemFields") {
	case "selectedFields":
		written["include"], written["fieldsToInclude"] = "specifiedFields", fields
	case "allFieldsExcept":
		written["include"], written["fieldsToExclude"] = "allFieldsExcept", fields
	}
	if stored, ok := node.Parameters["options"].(map[string]any); ok {
		maps.Copy(options, stored)
	}
	for key, own := range aggregateSwitches {
		if value := node.Parameters[own]; value == true || expression.IsExpression(value) {
			options[key] = toN8NValue(value)
		}
	}
	if node.Parameters["dotNotation"] == false {
		options["disableDotNotation"] = true
	}
	return written, namesCutLossy("fieldsToAggregate", node.Parameters["fieldsToAggregate"])
}

func splitOutToKilas(node Node) (map[string]any, []Unsupported) {
	converted := map[string]any{
		"fieldToSplitOut": splitOutFields(constantOrMarker(stringParameter(node.Parameters, "fieldToSplitOut"))),
		"include":         defaultString(stringParameter(node.Parameters, "include"), "noOtherFields"),
	}
	if fields := stringParameter(node.Parameters, "fieldsToInclude"); fields != "" {
		converted["fieldsToInclude"] = constantOrMarker(fields)
	}
	issues := make([]Unsupported, 0)
	options, _ := node.Parameters["options"].(map[string]any)
	if name, _ := options["destinationFieldName"].(string); name != "" {
		converted["destinationFieldName"] = constantOrMarker(name)
	}
	if value := constantOrMarker(options["includeBinary"]); value == true || expression.IsExpression(value) {
		converted["includeFiles"] = value
	}
	fields, _ := converted["fieldToSplitOut"].(string)
	if _, named := converted["destinationFieldName"]; !named && converted["include"] != "noOtherFields" && fields != "" && !strings.Contains(fields, ",") {
		// Beside other fields n8n keeps an element under the name of its list,
		// where this node makes an object's fields the item's unless the
		// element has a name of its own.
		converted["destinationFieldName"] = strings.TrimSpace(fields)
	}
	if options["disableDotNotation"] == true {
		issues = append(issues, dotNotationIssue(strings.Split(fields, ","))...)
	}
	return converted, issues
}

// splitOutFields is the list of fields without the "$json." a name may be
// written with, which n8n takes off as well.
func splitOutFields(value any) any {
	text, isText := value.(string)
	if !isText || !strings.Contains(text, "$json.") {
		return value
	}
	names := strings.Split(text, ",")
	for index, name := range names {
		names[index] = strings.TrimPrefix(strings.TrimSpace(name), "$json.")
	}
	return strings.Join(names, ",")
}

func splitOutToN8N(node workflow.Node) (map[string]any, []Lossy) {
	written := map[string]any{
		"fieldToSplitOut": textOf(toN8NValue(node.Parameters["fieldToSplitOut"])),
		"include":         defaultString(stringParameter(node.Parameters, "include"), "noOtherFields"),
	}
	options := map[string]any{}
	written["options"] = options
	if files := node.Parameters["includeFiles"]; files == true || expression.IsExpression(files) {
		options["includeBinary"] = toN8NValue(files)
	}
	if fields := textOf(toN8NValue(node.Parameters["fieldsToInclude"])); fields != "" {
		written["fieldsToInclude"] = fields
	}
	var lossy []Lossy
	if workflow.KeepsOldResults(node.Settings) {
		lossy = append(lossy, oldResultsLossy("fieldToSplitOut", "gives one item for a field that holds an object, and n8n splits it into its values"))
	}
	if name := textOf(toN8NValue(node.Parameters["destinationFieldName"])); name != "" {
		options["destinationFieldName"] = name
	} else if field := textOf(written["fieldToSplitOut"]); written["include"] != "noOtherFields" && !strings.Contains(field, ",") {
		return written, append(lossy, Lossy{
			Severity: SeverityLossy, Field: "include",
			Reason: fmt.Sprintf("beside other fields n8n keeps an object of the list under %q, where this node puts its fields on the item: "+
				"in n8n, read {{ $json.%s.name }} where this workflow reads {{ $json.name }}", field, field),
		})
	}
	return written, lossy
}

// sortToKilas carries a field sort, a random one, or a JavaScript comparator.
//
// n8n's third mode is a comparator, which runs on the same JavaScript runtime
// as a Code node. It is copied exactly as it arrived, under n8n's own name and
// never read as an expression, so it exports back byte for byte; the import
// flags only what the runtime cannot run, in the words a run would use.
func sortToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	mode := defaultString(stringParameter(node.Parameters, "type"), "simple")
	if mode == "code" {
		// n8n leaves a comparator still at its default out of an export. It
		// stays out here too: the node runs the same default, and the export
		// then writes back no code the source did not have.
		raw, present := node.Parameters["code"]
		if !present {
			return map[string]any{"type": mode}, issues
		}
		comparator, _ := raw.(string)
		return map[string]any{"type": mode, "code": comparator}, append(issues, analysedScript("code", comparator, jsrun.ModeComparator)...)
	}

	converted := map[string]any{"type": mode}
	keys := make([]string, 0, 2)
	// n8n's key is `sortFieldsUi` with a lower-case i. Reading only the
	// camel-cased `sortFieldsUI` imports an empty sort that then fails
	// activation — with no issue saying why.
	wrapper, _ := node.Parameters["sortFieldsUi"].(map[string]any)
	if wrapper == nil {
		wrapper, _ = node.Parameters["sortFieldsUI"].(map[string]any)
	}
	entries, _ := wrapper["sortField"].([]any)
	for _, entry := range entries {
		row, _ := entry.(map[string]any)
		name, _ := row["fieldName"].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		if order, _ := row["order"].(string); order == "descending" {
			name += ":desc"
		}
		keys = append(keys, name)
	}
	if len(keys) > 0 {
		converted["sortFieldsUI"] = joinedNames(keys)
	} else if wrapper != nil {
		issues = append(issues, Unsupported{
			Field:  "sortFieldsUi",
			Reason: "this Sort lists fields in a shape the importer could not read; add the field names before running the workflow",
		})
	}
	if options, _ := node.Parameters["options"].(map[string]any); options["disableDotNotation"] == true {
		issues = append(issues, dotNotationIssue(keys)...)
	}
	return converted, issues
}

// dotNotationIssue is about a node that reads `a.b` as the name of a field and
// not as the field b of a, whose equal here reads it both ways: the field with
// that name first.
func dotNotationIssue(names []string) []Unsupported {
	for _, name := range names {
		if name = strings.TrimSuffix(name, ":desc"); strings.Contains(name, ".") {
			return []Unsupported{{
				Severity: SeverityLossy, Field: "options.disableDotNotation",
				Reason: fmt.Sprintf("n8n reads %q as the name of a field only; here an item without such a field gives the field inside of the object, if it has that", name),
			}}
		}
	}
	return nil
}

func sortToN8N(node workflow.Node) (map[string]any, []Lossy) {
	mode := defaultString(stringParameter(node.Parameters, "type"), "simple")
	if mode == "code" {
		// The comparator goes back exactly as it arrived.
		written := map[string]any{"type": mode}
		if comparator, present := node.Parameters["code"]; present {
			written["code"] = toN8NValue(comparator)
		}
		return written, nil
	}
	written := map[string]any{
		"type":    mode,
		"options": map[string]any{},
	}
	entries := make([]any, 0, 2)
	for _, key := range namesOf(node.Parameters["sortFieldsUI"]) {
		name, order := key, "ascending"
		// Only a direction is one: a field can be called "Start: time".
		if colon := strings.LastIndex(key, ":"); colon >= 0 {
			switch strings.ToLower(strings.TrimSpace(key[colon+1:])) {
			case "desc":
				name, order = strings.TrimSpace(key[:colon]), "descending"
			case "asc":
				name = strings.TrimSpace(key[:colon])
			}
		}
		entries = append(entries, map[string]any{"fieldName": name, "order": order})
	}
	// n8n's key is `sortFieldsUi` with a lower-case i: writing `sortFieldsUI`
	// produces a node n8n opens with "No sorting specified".
	written["sortFieldsUi"] = map[string]any{"sortField": entries}
	lossy := namesCutLossy("sortFieldsUI", node.Parameters["sortFieldsUI"])
	if mode == "simple" && workflow.KeepsOldResults(node.Settings) && len(entries) > 0 {
		lossy = append(lossy, oldResultsLossy("sortFieldsUI", "sorts texts with capital letters first here (Zoe, adam), and n8n ignores case (adam, Zoe)"))
	}
	return written, lossy
}

func summarizeToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	converted := map[string]any{}
	var names []string
	if wrapper, ok := node.Parameters["fieldsToSummarize"].(map[string]any); ok {
		entries, _ := wrapper["values"].([]any)
		columns := make([]any, 0, len(entries))
		for _, entry := range entries {
			row, _ := entry.(map[string]any)
			if row == nil {
				continue
			}
			field, _ := row["field"].(string)
			if field == "" {
				continue
			}
			column := map[string]any{
				"aggregation": defaultString(stringText(row["aggregation"]), "count"),
				"field":       constantOrMarker(field),
			}
			if value := constantOrMarker(row["includeEmpty"]); value == true || expression.IsExpression(value) {
				column["includeEmpty"] = value
			}
			columns, names = append(columns, column), append(names, field)
		}
		converted["fieldsToSummarize"] = columns
		separator, separatorIssues := summarizeSeparator(entries)
		if separator != nil {
			converted["separator"] = separator
		}
		issues = append(issues, separatorIssues...)
	}
	if fields := namedList(node.Parameters["fieldsToSplitBy"], "fieldName"); len(fields) > 0 {
		converted["fieldsToSplitBy"] = joinedNames(fields)
		names = append(names, fields...)
	} else if fields := stringParameter(node.Parameters, "fieldsToSplitBy"); fields != "" {
		converted["fieldsToSplitBy"] = constantOrMarker(fields)
		names = append(names, strings.Split(fields, ",")...)
	}
	// The concatenate separator: n8n's default is a bare comma, and the
	// author may set a custom one. Dropped, every concatenation joins with
	// ", " instead.
	if separator := stringParameter(node.Parameters, "separateBy"); separator != "" {
		converted["separator"] = separator
	} else if separator := stringParameter(node.Parameters, "customSeparator"); separator != "" {
		converted["separator"] = separator
	}
	// The first version wrote every group's value as a text, and the next one
	// tells null from a field that is not there.
	converted["emptyGroups"] = nodes.SummarizeEmptyApart
	if node.TypeVersion < 1.1 || strings.HasSuffix(node.Type, ".itemLists") {
		converted["emptyGroups"] = nodes.SummarizeEmptyText
	}
	options, _ := node.Parameters["options"].(map[string]any)
	switch goesOn := constantOrMarker(options["continueIfFieldNotFound"]); {
	case expression.IsExpression(goesOn):
		converted["stopOnMissing"] = false
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "options.continueIfFieldNotFound",
			Reason: "an expression decided whether a missing field stops this node; here it goes on, and Stop when a field is missing is the setting",
		})
	default:
		converted["stopOnMissing"] = goesOn != true
	}
	format := constantOrMarker(options["outputFormat"])
	if format == nil {
		format = constantOrMarker(node.Parameters["outputFormat"])
	}
	if format == nodes.SummarizeSingleItem || expression.IsExpression(format) {
		converted["output"] = format
	}
	if value := constantOrMarker(options["skipEmptySplitFields"]); value == true || expression.IsExpression(value) {
		converted["skipEmptyGroups"] = value
	}
	if options["disableDotNotation"] == true {
		issues = append(issues, dotNotationIssue(names)...)
	}
	if separateBy, _ := options["separateBy"].(string); separateBy != "" {
		converted["separator"] = separateBy
	}
	if custom, _ := options["customSeparator"].(string); custom != "" {
		converted["separator"] = custom
	}
	return converted, issues
}

// summarizeVersionFor is the version of n8n's node that groups as this one does:
// the first one groups by text.
func summarizeVersionFor(node workflow.Node, _ float64) float64 {
	if stringParameter(node.Parameters, "emptyGroups") == nodes.SummarizeEmptyText {
		return 1
	}
	return 1.1
}

// summarizeSeparator is what a Concatenate joins with. n8n keeps it on each
// concatenated field and this server's node has one for all of them; it used
// to be looked for beside the list, where n8n does not write it, so a list
// joined by lines arrived joined by commas.
func summarizeSeparator(entries []any) (any, []Unsupported) {
	var separators []string
	for _, entry := range entries {
		row, _ := entry.(map[string]any)
		if stringText(row["aggregation"]) != "concatenate" {
			continue
		}
		separator, isSet := row["separateBy"].(string)
		if separator == "other" {
			separator, isSet = row["customSeparator"].(string)
		}
		if !isSet {
			separator = ","
		}
		if !slices.Contains(separators, separator) {
			separators = append(separators, separator)
		}
	}
	if len(separators) == 0 || len(separators) == 1 && separators[0] == "," {
		return nil, nil
	}
	issue := Unsupported{Severity: SeverityLossy, Field: "fieldsToSummarize"}
	switch {
	case len(separators) > 1:
		issue.Reason = fmt.Sprintf("the concatenated fields are joined in different ways (%q), and this node joins all of them the same way; "+
			"%q was kept, so use a Summarize node per separator", separators, separators[0])
	case separators[0] == "":
		issue.Reason = "the concatenated values were joined with nothing between them, and this node puts a comma there when no separator is set"
	default:
		return constantOrMarker(separators[0]), nil
	}
	if separators[0] == "" {
		return nil, []Unsupported{issue}
	}
	return constantOrMarker(separators[0]), []Unsupported{issue}
}

func summarizeToN8N(node workflow.Node) (map[string]any, []Lossy) {
	columns := groupedRows(node.Parameters["fieldsToSummarize"])
	values := make([]any, 0, len(columns))
	nested := strings.Contains(textOf(toN8NValue(node.Parameters["fieldsToSplitBy"])), ".")
	for _, entry := range columns {
		row, _ := entry.(map[string]any)
		if row == nil {
			continue
		}
		column := map[string]any{"aggregation": row["aggregation"], "field": toN8NValue(row["field"])}
		if value := row["includeEmpty"]; value == true || expression.IsExpression(value) {
			column["includeEmpty"] = toN8NValue(value)
		}
		if separator := textOf(toN8NValue(node.Parameters["separator"])); separator != "" && row["aggregation"] == "concatenate" {
			column["separateBy"], column["customSeparator"] = "other", separator
		}
		nested = nested || strings.Contains(textOf(column["field"]), ".")
		values = append(values, column)
	}
	options := map[string]any{}
	written := map[string]any{
		"fieldsToSummarize": map[string]any{"values": values},
		"options":           options,
	}
	if fields := textOf(toN8NValue(node.Parameters["fieldsToSplitBy"])); fields != "" {
		written["fieldsToSplitBy"] = fields
	}
	if output := node.Parameters["output"]; output == nodes.SummarizeSingleItem || expression.IsExpression(output) {
		options["outputFormat"] = toN8NValue(output)
	}
	if skip := node.Parameters["skipEmptyGroups"]; skip == true || expression.IsExpression(skip) {
		options["skipEmptySplitFields"] = toN8NValue(skip)
	}
	if node.Parameters["stopOnMissing"] != true {
		// n8n's node stops unless it is told to go on.
		options["continueIfFieldNotFound"] = true
	}
	var lossy []Lossy
	if nested && workflow.KeepsOldResults(node.Settings) {
		lossy = append(lossy, oldResultsLossy("fieldsToSummarize", "calls the sum of order.total sum_total, and n8n calls it sum_order_total: change what reads it"))
	}
	return written, lossy
}

// removeDuplicatesToKilas carries all three operations: within one input,
// against what earlier executions let through, and clearing that history.
// n8n keeps the history's scope and size under options; here they are
// top-level fields.
func removeDuplicatesToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	operation := defaultString(stringParameter(node.Parameters, "operation"), "removeDuplicateInputItems")
	converted := map[string]any{"operation": operation}
	switch operation {
	case "removeDuplicateInputItems":
		if compare := stringParameter(node.Parameters, "compare"); compare != "" {
			converted["compare"] = compare
		}
		for _, key := range []string{"fieldsToExclude", "fieldsToCompare"} {
			if fields := stringParameter(node.Parameters, key); fields != "" {
				converted[key] = constantOrMarker(fields)
			}
		}
		if options, _ := node.Parameters["options"].(map[string]any); options["removeOtherFields"] == true && converted["compare"] != nil && converted["compare"] != "allFields" {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.removeOtherFields",
				Reason: "this node gave only the fields it compared, and here an item keeps all of its fields; " +
					"put an Edit Fields node after it to keep the ones you want",
			})
		}
		return converted, issues
	case "removeItemsSeenInPreviousExecutions", "clearDeduplicationHistory":
	default:
		// Carried as written, so unknownOperation refuses the node.
		return converted, append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("operation %q is not one KilasFlow knows", operation),
		})
	}

	options, _ := node.Parameters["options"].(map[string]any)
	if scope := stringParameter(options, "scope"); scope != "" {
		converted["scope"] = scope
	}
	if operation == "clearDeduplicationHistory" {
		if mode := stringParameter(node.Parameters, "mode"); mode != "" {
			converted["mode"] = mode
		}
		return converted, issues
	}
	logic := defaultString(stringParameter(node.Parameters, "logic"), "removeItemsWithAlreadySeenKeys")
	converted["logic"] = logic
	valueKey := map[string]string{
		"removeItemsWithAlreadySeenKeys":      "dedupeValue",
		"removeItemsUpToStoredIncrementalKey": "incrementalDedupeValue",
		"removeItemsUpToStoredDate":           "dateDedupeValue",
	}[logic]
	if valueKey == "" {
		return converted, append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "logic",
			Reason: fmt.Sprintf("deduplication logic %q is not one KilasFlow knows", logic),
		})
	}
	if value, ok := node.Parameters[valueKey]; ok && value != nil && value != "" {
		converted[valueKey] = fromN8NValue(value)
	}
	if logic == "removeItemsWithAlreadySeenKeys" {
		if size, ok := numberParameter(options, "historySize"); ok {
			converted["historySize"] = size
		} else if raw, present := options["historySize"]; present {
			converted["historySize"] = fromN8NValue(raw)
		}
	}
	return converted, issues
}

func removeDuplicatesToN8N(node workflow.Node) (map[string]any, []Lossy) {
	operation := defaultString(stringParameter(node.Parameters, "operation"), "removeDuplicateInputItems")
	written := map[string]any{"operation": operation, "options": map[string]any{}}
	if operation == "removeDuplicateInputItems" {
		for _, key := range []string{"compare", "fieldsToExclude", "fieldsToCompare"} {
			if value := textOf(toN8NValue(node.Parameters[key])); value != "" {
				written[key] = value
			}
		}
		return written, nil
	}
	options := map[string]any{}
	if scope := stringParameter(node.Parameters, "scope"); scope != "" {
		options["scope"] = scope
	}
	for _, key := range []string{"logic", "mode"} {
		if value := stringParameter(node.Parameters, key); value != "" {
			written[key] = value
		}
	}
	for _, key := range []string{"dedupeValue", "incrementalDedupeValue", "dateDedupeValue"} {
		if value, ok := node.Parameters[key]; ok && value != nil && value != "" {
			written[key] = toN8NValue(value)
		}
	}
	if size, ok := node.Parameters["historySize"]; ok && size != nil {
		options["historySize"] = toN8NValue(size)
	}
	written["options"] = options
	return written, nil
}

// --- The Item Lists node ------------------------------------------------------
//
// n8n's Item Lists node is six operations behind one selector, and every one
// of them is a native node here: the aggregate half is Aggregate, the split
// half is Split Out, and Sort, Limit, Remove Duplicates and Summarize are
// themselves. The v1 node spells the concatenate operation `aggregateItems`
// and v3 `concatenateItems`; both are listed rather than normalised, the way
// the WAHA spellings are, so a workflow authored against either finds its
// node. The v1 node also stores its field lists as fixed collections where
// the standalone nodes store comma-separated strings, so the translators
// below rewrite those two shapes and hand the rest to the mapped node's own
// translator.

// itemListsOperation reads the operation selector, applying n8n's own default
// (splitOutItems) the way its editor does when the file omits it.
func itemListsOperation(node Node) string {
	if operation := strings.TrimSpace(stringParameter(node.Parameters, "operation")); operation != "" {
		return operation
	}
	return "splitOutItems"
}

// itemListsKilasType picks the native node an Item Lists operation maps onto,
// the same role kilasTypeFor plays for the Code node's languages.
func itemListsKilasType(node Node) string {
	switch itemListsOperation(node) {
	case "aggregateItems", "concatenateItems":
		return AggregateNodeType
	case "sort":
		return SortNodeType
	case "limit":
		return LimitNodeType
	case "removeDuplicates":
		return RemoveDuplicatesNodeType
	case "summarize":
		return SummarizeNodeType
	default: // splitOutItems and its older splitOut spelling
		return SplitOutNodeType
	}
}

// refuseUnknownItemListsOperation names the operations this server does not
// map, and the closest native node where one exists. The mapped operations
// are checked in one place with the type selector so the two can never name a
// different set.
func refuseUnknownItemListsOperation(node Node) string {
	operation := itemListsOperation(node)
	switch operation {
	case "aggregateItems", "concatenateItems", "splitOutItems", "splitOut", "sort", "limit", "removeDuplicates", "summarize":
		return ""
	case "append", "concatItems", "appendAttribute", "itemIndexOf":
		closest := "Aggregate (kilasflow.aggregate), which combines items into one"
		if operation == "append" {
			closest = "Merge (kilasflow.merge) in append mode"
		}
		return fmt.Sprintf("this Item Lists node uses the %q operation, which KilasFlow does not map; the closest native node is %s. "+
			"It was kept as an unsupported placeholder: the workflow can be edited, but it cannot run until this node is replaced.",
			operation, closest)
	default:
		return fmt.Sprintf("this Item Lists node uses the %q operation, which KilasFlow does not map. The operations that map are "+
			"aggregate, split out, sort, limit, remove duplicates and summarize; this one is not among them. "+
			"It was kept as an unsupported placeholder: the workflow can be edited, but it cannot run until this node is replaced.", operation)
	}
}

// itemListsToKilas hands an operation to its native node's own translator,
// after rewriting the v1 fixed-collection field lists into the strings those
// translators read.
func itemListsToKilas(node Node) (map[string]any, []Unsupported) {
	switch itemListsOperation(node) {
	case "aggregateItems", "concatenateItems":
		return aggregateToKilas(itemListsWithFieldLists(node))
	case "splitOutItems", "splitOut":
		return splitOutToKilas(itemListsWithFieldLists(node))
	case "sort":
		return sortToKilas(node)
	case "limit":
		return limitToKilas(node)
	case "removeDuplicates":
		deduplicated := itemListsWithFieldLists(node)
		// The selector keys must not reach this translator: the standalone
		// node has an `operation` of its own, and the itemLists selector's
		// value would read as its cross-execution mode.
		delete(deduplicated.Parameters, "operation")
		delete(deduplicated.Parameters, "resource")
		return removeDuplicatesToKilas(deduplicated)
	default: // summarize; refuseUnknownItemListsOperation gates the rest
		return summarizeToKilas(node)
	}
}

// itemListsWithFieldLists rewrites the v1 Item Lists node's fixed-collection
// field lists ({fields: [{fieldName: …}]}) into the comma-separated strings
// the standalone nodes store, leaving every other parameter as it arrived.
func itemListsWithFieldLists(node Node) Node {
	replacement := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		if list, ok := itemListFieldList(value); ok {
			replacement[key] = list
			continue
		}
		replacement[key] = value
	}
	node.Parameters = replacement
	return node
}

// itemListFieldList reads one v1 fixed-collection field list, reporting
// whether it found one. A value that is already a string is left alone: it is
// the v3 and standalone-node spelling, and reading it here keeps the two
// version's shapes from needing separate translators.
func itemListFieldList(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return "", false
	case map[string]any:
		entries, _ := typed["fields"].([]any)
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			row, _ := entry.(map[string]any)
			if name := strings.TrimSpace(stringText(row["fieldName"])); name != "" {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			return "", false
		}
		// Under n8n's own mark, for the standalone node's translator to read.
		return textOf(toN8NValue(joinedNames(names))), true
	default:
		return "", false
	}
}

func stringText(value any) string {
	text, _ := value.(string)
	return text
}

// --- The LangChain cluster --------------------------------------------------
//
// n8n models an AI agent as a cluster: a root node with sub-nodes attached on
// typed channels. The direction is worth naming, because the picture and the
// JSON disagree. In a stored n8n workflow the *sub-node* is the source key of
// the connection and the root agent is the target — the chat model connects to
// the agent, not the other way round — which is the same direction
// workflow.Connection uses. So these are type and parameter mappings only, with
// no rewiring; a translator written from the drawing rather than from the JSON
// would reverse them and produce a graph that compiles and never delivers a
// descriptor to the agent at all.
//
// Every parameter name, option value string and default below is n8n's own,
// transcribed into testdata/n8n_cluster_nodes.json with the file it was read
// from and the date. The reference checkout is never a build input.

// refuseNonToolsAgent names why a pre-1.82 agent selector value other than
// the Tools Agent must not import as this server's AI Agent.
//
// n8n removed the selector in 1.82 and only the Tools Agent remains, so an
// absent key is a Tools Agent by construction. The Conversational and OpenAI
// Functions agents are tool-calling loops over one chat model — n8n itself
// documents OpenAI Functions as superseded by the Tools Agent — so they
// import as it, with the note legacyAgentNote writes. The SQL, ReAct and
// Plan and Execute agents run a different loop and would silently run as
// another agent if carried across.
func refuseNonToolsAgent(node Node) string {
	agent := stringParameter(node.Parameters, "agent")
	switch agent {
	case "", "toolsAgent", "conversationalAgent", "openAiFunctionsAgent":
		return ""
	default:
		return fmt.Sprintf("this node uses the %q agent, which KilasFlow does not implement. Only the Tools Agent imports: the node was kept as a placeholder and cannot run until it is replaced or rebuilt as a Tools Agent.", agent)
	}
}

// legacyAgentNote is the lossy note for an agent that ran as the
// Conversational or OpenAI Functions agent in n8n and imports as the Tools
// Agent. An agent at typeVersion 1.5 or below with no selector is one of
// them too: the selector defaulted to the Conversational agent until 1.6,
// and n8n omits a parameter left at its default.
func legacyAgentNote(node Node) (Unsupported, bool) {
	agent := stringParameter(node.Parameters, "agent")
	if agent == "" {
		if _, present := node.Parameters["agent"]; present || node.TypeVersion <= 0 || node.TypeVersion > 1.5 {
			return Unsupported{}, false
		}
		agent = "conversationalAgent"
	}
	var name string
	switch agent {
	case "conversationalAgent":
		name = "Conversational"
	case "openAiFunctionsAgent":
		name = "OpenAI Functions"
	default:
		return Unsupported{}, false
	}
	return Unsupported{
		Severity: SeverityLossy, Field: "agent",
		Reason: fmt.Sprintf("this agent ran as n8n's %s agent, which KilasFlow does not have; it was imported as the Tools Agent. "+
			"Both call the connected tools through the chat model, so the prompt, system message, model, memory and tools carry over, "+
			"but the wording of its answers and when it calls a tool may differ: check its replies before relying on them.", name),
	}, true
}

// agentToKilas maps n8n's Tools Agent onto this server's AI Agent.
func agentToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}
	if note, legacy := legacyAgentNote(node); legacy {
		issues = append(issues, note)
	}

	// n8n splits the user turn in two: `promptType` names where it comes from
	// and `text` carries it. `text` holds the value in every mode — under
	// "auto" it holds the chatInput expression n8n defaults it to — so the
	// prompt is `text` whenever there is one.
	if text := node.Parameters["text"]; text != nil && text != "" {
		parameters["prompt"] = fromN8NValue(text)
	} else {
		// A field left at its default is not stored, so n8n's default has to be
		// materialised here. An empty prompt is a required parameter this
		// server refuses to compile, which would turn "the author never touched
		// this field" into an import that cannot be activated.
		parameters["prompt"] = expressionValue("{{ $json.chatInput }}")
	}
	if promptType := stringParameter(node.Parameters, "promptType"); promptType == "guardrails" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "promptType",
			Reason: "this agent took its prompt from a connected Guardrails node, which this server has no equivalent for. " +
				"The expression was carried across so the prompt is visible, but it will not resolve until the prompt is rewritten.",
		})
	}

	options, _ := node.Parameters["options"].(map[string]any)
	if system := options["systemMessage"]; system != nil && system != "" {
		parameters["systemMessage"] = fromN8NValue(system)
	}
	if iterations, ok := numberOrExpression(options["maxIterations"]); ok {
		parameters["maxIterations"] = iterations
	}
	// The toggles this server's agent carries under the same names.
	for _, key := range []string{"returnIntermediateSteps", "passthroughBinaryImages", "enableStreaming"} {
		if value, present := options[key]; present && value != nil {
			parameters[key] = fromN8NValue(value)
		}
	}
	// The Conversational agent's template for the user turn, with {tools} and
	// {format_instructions} slots its own loop fills. The Tools Agent sends
	// the prompt as written and describes its tools natively.
	if human, present := options["humanMessage"]; present && human != nil && human != "" {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options.humanMessage",
			Reason: "this agent wrapped each prompt in a Conversational-agent template, which the Tools Agent does not use. " +
				"The template was dropped: the prompt is sent as written and the tools are described to the model directly.",
		})
	}
	if force, present := options["forceToolCallOnFirstIteration"]; present && force != nil {
		// The same option under the same name, in this agent's own Options.
		if force != false {
			parameters["options"] = map[string]any{"forceToolCallOnFirstIteration": fromN8NValue(force)}
		}
	}
	// Batching is accepted into neither document: this server runs items in
	// order, so a batch size n8n ran in parallel would silently become
	// sequential. Reported as dropped rather than carried.
	if batching, present := options["batching"]; present && batching != nil {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options.batching",
			Reason: "this agent processed items in parallel batches, which this server does not implement. " +
				"The batching options were dropped and items run in order.",
		})
	}
	issues = reportUnconsumedOptions(options, map[string]bool{
		"systemMessage": true, "maxIterations": true, "returnIntermediateSteps": true, "passthroughBinaryImages": true,
		"enableStreaming": true, "humanMessage": true, "forceToolCallOnFirstIteration": true, "batching": true,
	}, issues)

	// Reported rather than ignored: an agent that silently stops parsing its
	// output still answers — it just answers differently from the workflow
	// that was imported.
	if parser, _ := node.Parameters["hasOutputParser"].(bool); parser {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "hasOutputParser",
			Reason: "this agent parsed its answer through a connected output parser sub-node, which imports as its own output-parser node. " +
				"The agent was imported without it and returns the model's text unparsed until the parser is wired back up.",
		})
	}
	carryFallbackSwitch(parameters, node.Parameters)
	return parameters, issues
}

// carryFallbackSwitch carries the switch that gives an agent or a chain its
// Fallback Model input, which is the same setting under the same name on both
// sides. Off is the default of both, and is not written.
func carryFallbackSwitch(target, source map[string]any) {
	if fallback, _ := source["needsFallback"].(bool); fallback {
		target["needsFallback"] = true
	}
}

// agentToN8N writes the agent back.
func agentToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	options := map[string]any{}
	// systemMessage first, with the legacy alias behind it for documents
	// imported while the importer still wrote systemPrompt.
	system := node.Parameters["systemMessage"]
	if system == nil || system == "" {
		system = node.Parameters["systemPrompt"]
	}
	if system != nil && system != "" {
		options["systemMessage"] = toN8NValue(system)
	}
	if iterations, ok := numberOrExpression(toN8NValue(node.Parameters["maxIterations"])); ok {
		options["maxIterations"] = toN8NValue(iterations)
	}
	for _, key := range []string{"returnIntermediateSteps", "passthroughBinaryImages", "enableStreaming"} {
		if value, present := node.Parameters[key]; present && value != nil {
			options[key] = value
		}
	}
	own, _ := node.Parameters["options"].(map[string]any)
	for _, key := range sortedKeys(own) {
		if key == "forceToolCallOnFirstIteration" {
			options[key] = toN8NValue(own[key])
			continue
		}
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "options." + key,
			Reason: fmt.Sprintf("this agent sets the option %q, which n8n's agent does not have; the exported agent runs without it.", key),
		})
	}
	parameters := map[string]any{
		// "define" rather than "auto": the prompt is written on this node, and
		// telling n8n to take it from a connected chat trigger instead would
		// discard the text being exported.
		"promptType": "define",
		"text":       toN8NValue(node.Parameters["prompt"]),
		"options":    options,
	}
	carryFallbackSwitch(parameters, node.Parameters)
	return parameters, lossy
}

// chainToKilas maps n8n's Basic LLM Chain onto this server's. The prompt
// surface crosses almost verbatim — promptType, text and the messageValues
// rows share names and shapes on both sides — so the translator mostly
// reports what has no equivalent.
func chainToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}

	if promptType := stringParameter(node.Parameters, "promptType"); promptType != "" {
		parameters["promptType"] = promptType
	}
	if text := node.Parameters["text"]; text != nil && text != "" {
		parameters["text"] = fromN8NValue(text)
	}
	if carried, rowIssues := chainMessagesToKilas(node.Parameters["messages"]); carried != nil || len(rowIssues) > 0 {
		if carried != nil {
			parameters["messages"] = carried
		}
		issues = append(issues, rowIssues...)
	}
	// n8n's chain versions below 1.4 keep the user prompt in a single `prompt`
	// field, and the importer read only `text` — so an imported chain lost its
	// question and ran on its system message alone.
	if _, present := node.Parameters["text"]; !present {
		if prompt, ok := node.Parameters["prompt"]; ok && prompt != nil && prompt != "" {
			parameters["promptType"] = "define"
			parameters["text"] = fromN8NValue(prompt)
		}
	}
	// A top-level batching collection n8n runs in parallel from version 1.7.
	// Dropped, with the same reasoning as the agent's: items run in order.
	if batching, present := node.Parameters["batching"]; present && batching != nil {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "batching",
			Reason: "this chain processed items in parallel batches, which this server does not implement. " +
				"The batching options were dropped and items run in order.",
		})
	}
	if parser, _ := node.Parameters["hasOutputParser"].(bool); parser {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "hasOutputParser",
			Reason: "this chain parsed its answer through a connected output parser sub-node, which imports as its own output-parser node. " +
				"The chain was imported without it and returns the model's text unparsed until the parser is wired back up.",
		})
	}
	carryFallbackSwitch(parameters, node.Parameters)
	return parameters, issues
}

// chainToN8N writes the chain back.
func chainToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	parameters := map[string]any{}
	if promptType := stringParameter(node.Parameters, "promptType"); promptType != "" {
		parameters["promptType"] = promptType
	}
	if text := node.Parameters["text"]; text != nil && text != "" {
		parameters["text"] = toN8NValue(text)
	}
	if messages := chainMessagesToN8N(node.Parameters["messages"]); messages != nil {
		parameters["messages"] = messages
	}
	carryFallbackSwitch(parameters, node.Parameters)
	// n8n's auto mode always reads chatInput; a renamed field cannot be
	// expressed there.
	if field := stringParameter(node.Parameters, "inputField"); field != "" && field != "chatInput" {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "inputField",
			Reason: fmt.Sprintf(
				"this chain read its prompt from field %q. n8n's automatic prompt always reads chatInput, "+
					"so the exported chain reads chatInput instead.", field),
		})
	}
	return parameters, lossy
}

// chainMessagesToKilas carries a chain's messageValues rows, converting the
// text of each row, or the picture of an image row, the way any other
// expression-valued parameter converts.
func chainMessagesToKilas(value any) (any, []Unsupported) {
	collection, ok := value.(map[string]any)
	if !ok || collection == nil {
		return nil, nil
	}
	raw, present := collection["messageValues"]
	if !present {
		return nil, nil
	}
	rows, ok := raw.([]any)
	if !ok {
		return nil, nil
	}
	issues := make([]Unsupported, 0)
	carried := make([]any, 0, len(rows))
	for index, row := range rows {
		fields, ok := row.(map[string]any)
		if !ok {
			continue
		}
		role, _ := fields["type"].(string)
		if strings.TrimSpace(role) == "" {
			// n8n omits the type when it holds its default, which is the
			// system prompt.
			role = "SystemMessagePromptTemplate"
		}
		mapped, known := kilasChainRoles[role]
		if !known {
			issues = append(issues, Unsupported{
				Field: fmt.Sprintf("messages.messageValues[%d].type", index),
				Reason: fmt.Sprintf("the prompt row's role %q is not one this server knows (system, human, "+
					"ai); the row was imported as a system message", role),
			})
			mapped = "system"
		}
		message := chainRow(mapped, fromN8NValue(fields["message"]))
		if mapped == "human" {
			// n8n offers an image on a human row alone, and keeps what was
			// chosen there when the row becomes another.
			copyChainImage(message, fields, fromN8NValue)
			if detail := stringParameter(fields, "imageDetail"); message["messageType"] != nil && detail != "" && detail != "auto" {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: fmt.Sprintf("messages.messageValues[%d].imageDetail", index),
					Reason: fmt.Sprintf("this prompt row asked the model to look at its image in %s detail; here the model decides", detail),
				})
			}
		}
		carried = append(carried, message)
	}
	return map[string]any{"messageValues": carried}, issues
}

// chainRow is a prompt row with its text. An image row has none.
func chainRow(role string, text any) map[string]any {
	row := map[string]any{"type": role}
	if text != nil {
		row["message"] = text
	}
	return row
}

// copyChainImage copies what makes a chain's prompt row an image, which both
// servers keep under the same names. A text row has none of it.
func copyChainImage(target, source map[string]any, convert func(any) any) {
	kind := stringParameter(source, "messageType")
	if kind == "" || kind == "text" {
		return
	}
	target["messageType"] = kind
	for _, key := range []string{"binaryImageDataKey", "imageUrl"} {
		if value, present := source[key]; present && value != nil && value != "" {
			target[key] = convert(value)
		}
	}
}

// kilasChainRoles translates n8n's prompt-template class names to the role
// names this server's chain accepts.
//
// The two vocabularies are the same idea spelled differently: n8n stores the
// LangChain class name, this server stores the role. Copying the class name
// through verbatim imported a chain that could not activate — "message 1 has
// type HumanMessagePromptTemplate, want system, human, or ai" — which is a
// failure that names a shape rather than the mapping nobody wrote.
var kilasChainRoles = map[string]string{
	"SystemMessagePromptTemplate": "system",
	"HumanMessagePromptTemplate":  "human",
	"AIMessagePromptTemplate":     "ai",
}

// n8nChainRoles is the inverse, for export.
var n8nChainRoles = map[string]string{
	"system": "SystemMessagePromptTemplate",
	"human":  "HumanMessagePromptTemplate",
	"ai":     "AIMessagePromptTemplate",
}

// chainMessagesToN8N writes the rows back, re-adding n8n's expression prefix.
func chainMessagesToN8N(value any) any {
	collection, ok := value.(map[string]any)
	if !ok || collection == nil {
		return nil
	}
	raw, present := collection["messageValues"]
	if !present {
		return nil
	}
	rows, ok := raw.([]any)
	if !ok {
		return nil
	}
	carried := make([]any, 0, len(rows))
	for _, row := range rows {
		fields, ok := row.(map[string]any)
		if !ok {
			continue
		}
		role, _ := fields["type"].(string)
		if mapped, known := n8nChainRoles[role]; known {
			role = mapped
		}
		message := chainRow(role, toN8NValue(fields["message"]))
		if role == n8nChainRoles["human"] {
			copyChainImage(message, fields, toN8NValue)
		}
		carried = append(carried, message)
	}
	return map[string]any{"messageValues": carried}
}

// n8nChatModelOptionKeys are the sampling and transport options both servers
// carry under the same names. They are n8n's names on this side too — see the
// option key constants in nodes/ai.go — so the collection maps across as a
// whole rather than key by key.
var n8nChatModelOptionKeys = []string{
	"frequencyPenalty", "maxTokens", "maxRetries",
	"presencePenalty", "temperature", "timeout", "topP",
}

// n8nReasoningEffortOption is the one word-valued option the provider chat
// models share with n8n's OpenAI node, under the same name on both sides.
const n8nReasoningEffortOption = "reasoningEffort"

// openAICompatibleProvider is one n8n chat-model node whose provider publishes
// an OpenAI-compatible endpoint, so the node is a model name, a base URL and
// the same sampling options, and the mapping costs one table entry rather
// than a provider implementation.
type openAICompatibleProvider struct {
	n8nType string
	// baseURL is written explicitly because n8n keeps it in the credential,
	// which never imports. It is also how export finds the provider again.
	baseURL string
	// modelField is where n8n keeps the model: modelName on Gemini, model on
	// the rest.
	modelField string
	// modelPrefix is part of n8n's model name and not of the endpoint's:
	// Gemini lists models/<id>, and its OpenAI-compatible path takes <id>.
	modelPrefix string
	// defaultModel is n8n's default at a typeVersion. n8n omits a parameter
	// left at its default, so an absent model means this one.
	defaultModel func(version float64) string
	// tokenOption is the provider's own name for the token budget, which the
	// shared vocabulary calls maxTokens.
	tokenOption string
	// laterVersions are the versions n8n's node has beside its first.
	laterVersions []float64
}

// exportVersion is the node's own version when it is one of the provider's. A
// model imported from another n8n node and pointed at this provider since
// carries that node's number, which n8n would refuse the file over.
func (provider openAICompatibleProvider) exportVersion(node workflow.Node) float64 {
	if version := node.TypeVersion.Float(); slices.Contains(provider.laterVersions, version) {
		return version
	}
	return 1
}

func fixedModel(name string) func(float64) string {
	return func(float64) string { return name }
}

// openAICompatibleProviders lists the providers. Ollama's chat node comes
// before its plain-LLM node, so export chooses the chat node for that host.
var openAICompatibleProviders = []openAICompatibleProvider{
	{n8nType: "@n8n/n8n-nodes-langchain.lmChatOllama", baseURL: "http://localhost:11434/v1",
		modelField: "model", defaultModel: fixedModel("llama3.2"), tokenOption: "numPredict"},
	{n8nType: "@n8n/n8n-nodes-langchain.lmOllama", baseURL: "http://localhost:11434/v1",
		modelField: "model", defaultModel: fixedModel("llama3.2"), tokenOption: "numPredict"},
	{n8nType: "@n8n/n8n-nodes-langchain.lmChatGoogleGemini", baseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
		modelField: "modelName", modelPrefix: "models/", tokenOption: "maxOutputTokens", laterVersions: []float64{1.1},
		defaultModel: func(version float64) string {
			if version >= 1.1 {
				return "models/gemini-3-flash-preview"
			}
			return "models/gemini-2.5-flash"
		}},
	{n8nType: "@n8n/n8n-nodes-langchain.lmChatDeepSeek", baseURL: "https://api.deepseek.com/v1",
		modelField: "model", defaultModel: fixedModel("deepseek-chat"), tokenOption: "maxTokens"},
	{n8nType: "@n8n/n8n-nodes-langchain.lmChatGroq", baseURL: "https://api.groq.com/openai/v1",
		modelField: "model", defaultModel: fixedModel("llama3-8b-8192"), tokenOption: "maxTokensToSample"},
	{n8nType: "@n8n/n8n-nodes-langchain.lmChatMistralCloud", baseURL: "https://api.mistral.ai/v1",
		modelField: "model", defaultModel: fixedModel("mistral-small"), tokenOption: "maxTokens"},
	{n8nType: "@n8n/n8n-nodes-langchain.lmChatXAiGrok", baseURL: "https://api.x.ai/v1",
		modelField: "model", defaultModel: fixedModel("grok-2-vision-1212"), tokenOption: "maxTokens"},
}

func openAICompatibleProviderFor(n8nType string) openAICompatibleProvider {
	for _, provider := range openAICompatibleProviders {
		if provider.n8nType == n8nType {
			return provider
		}
	}
	panic("no OpenAI-compatible provider registered for " + n8nType)
}

// chatModelTopLevelOptions are the options the OpenAI-compatible chat model's
// form shows as fields of their own. The runtime prefers a top-level value to
// the collection's, so an option written there is the one the editor shows
// and the run sends.
var chatModelTopLevelOptions = []string{"temperature", "maxTokens"}

// providerModelToKilas maps a provider's chat-model node onto this server's
// OpenAI-compatible model.
//
// Every option is accounted for: carried under the shared name, or reported
// as dropped. The model is always written, n8n's default included, because
// an empty one fails validation with nothing to say it was ever there.
func providerModelToKilas(n8nType string) func(Node) (map[string]any, []Unsupported) {
	provider := openAICompatibleProviderFor(n8nType)
	return func(node Node) (map[string]any, []Unsupported) {
		issues := make([]Unsupported, 0)
		parameters := map[string]any{"baseUrl": provider.baseURL}

		raw := constantOrMarker(locatorName(node.Parameters[provider.modelField]))
		switch name, _ := raw.(string); {
		case expression.IsExpression(raw):
			parameters["model"] = raw
		case name != "":
			parameters["model"] = strings.TrimPrefix(name, provider.modelPrefix)
		default:
			fallback := provider.defaultModel(node.TypeVersion)
			parameters["model"] = strings.TrimPrefix(fallback, provider.modelPrefix)
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: provider.modelField,
				Reason: fmt.Sprintf("the node names no model, which n8n reads as its default at this version, %s; "+
					"that model was written explicitly so the node names what it will call", fallback),
			})
		}

		options, _ := node.Parameters["options"].(map[string]any)
		keys := make([]string, 0, len(options))
		for key := range options {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		carried := map[string]any{}
		for _, key := range keys {
			name := key
			if key == provider.tokenOption {
				name = "maxTokens"
			}
			if slices.Contains(n8nChatModelOptionKeys, name) {
				if value, ok := numberOrExpression(options[key]); ok {
					if slices.Contains(chatModelTopLevelOptions, name) {
						parameters[name] = value
					} else {
						carried[name] = value
					}
					continue
				}
			}
			// n8n's own default for the format: asking for text loses nothing.
			if key == nodes.ModelOptionResponseFormat && options[key] == "text" || key == "format" && options[key] == "default" {
				continue
			}
			if key == nodes.ModelOptionResponseFormat && options[key] == nodes.ModelFormatJSON || key == "format" && options[key] == "json" {
				carried[nodes.ModelOptionResponseFormat] = nodes.ModelFormatJSON
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + key,
				Reason: fmt.Sprintf("the %q option has no counterpart on this server's OpenAI-compatible chat model and was not carried; "+
					"the model runs with the provider's own default for it", key),
			})
		}
		if len(carried) > 0 {
			parameters["options"] = carried
		}
		reason := fmt.Sprintf("this model's endpoint came from an n8n credential, which does not import; "+
			"the base URL was set to %s — point it at your deployment before running the workflow",
			provider.baseURL)
		if strings.Contains(provider.n8nType, "Ollama") {
			// n8n's ollamaApi credential holds the address alone, so there
			// is nothing to attach here: the node runs with no credential.
			reason += ". No credential is needed: Ollama authenticates nobody"
		}
		for _, note := range credentialNotes(node, "kilasflow.chatModel") {
			reason += "; " + note
		}
		return parameters, append(issues, Unsupported{
			Severity: SeverityLossy, Field: "credentials", Reason: reason,
		})
	}
}

// providerModelMapping finds the n8n provider node an OpenAI-compatible chat
// model goes back out as, by the base URL its import wrote. A model pointed
// anywhere else stays this server's own node, because nothing says which
// provider it is.
func providerModelMapping(node workflow.Node) (mapping, bool) {
	if node.Type != "kilasflow.chatModel" {
		return mapping{}, false
	}
	base := strings.TrimRight(stringParameter(node.Parameters, "baseUrl"), "/")
	for _, provider := range openAICompatibleProviders {
		if provider.baseURL != base {
			continue
		}
		return mapping{
			n8nType: provider.n8nType, kilasType: node.Type, kilasVersion: workflow.V(1),
			versionFor: provider.exportVersion, toN8N: providerModelToN8N(provider),
		}, true
	}
	return mapping{}, false
}

func providerModelToN8N(provider openAICompatibleProvider) func(workflow.Node) (map[string]any, []Lossy) {
	return func(node workflow.Node) (map[string]any, []Lossy) {
		parameters := map[string]any{}
		if name, ok := node.Parameters["model"].(string); ok && name != "" && !strings.HasPrefix(name, "=") {
			if !strings.HasPrefix(name, provider.modelPrefix) {
				name = provider.modelPrefix + name
			}
			parameters[provider.modelField] = name
		} else if node.Parameters["model"] != nil {
			parameters[provider.modelField] = toN8NValue(node.Parameters["model"])
		}
		options := map[string]any{}
		stored, _ := node.Parameters["options"].(map[string]any)
		for _, key := range n8nChatModelOptionKeys {
			if value, ok := numberToN8N(stored, key); ok {
				options[key] = value
			}
		}
		for _, key := range chatModelTopLevelOptions {
			if value, ok := numberToN8N(node.Parameters, key); ok {
				options[key] = value
			}
		}
		if budget, ok := options["maxTokens"]; ok && provider.tokenOption != "maxTokens" {
			delete(options, "maxTokens")
			options[provider.tokenOption] = budget
		}
		var lossy []Lossy
		if stored[nodes.ModelOptionResponseFormat] == nodes.ModelFormatJSON {
			switch {
			case strings.HasSuffix(provider.n8nType, "Ollama"):
				options["format"] = "json"
			case strings.HasSuffix(provider.n8nType, "DeepSeek"):
				options[nodes.ModelOptionResponseFormat] = nodes.ModelFormatJSON
			default:
				lossy = append(lossy, Lossy{
					Severity: SeverityLossy, Field: "options." + nodes.ModelOptionResponseFormat,
					Reason: "this model answers in JSON only; n8n's node for its provider has no such option, so ask for JSON in the prompt there",
				})
			}
		}
		parameters["options"] = options
		return parameters, lossy
	}
}

// toolCalculatorToKilas maps n8n's Calculator tool.
//
// It has no parameters the model does not supply: the expression arrives in the
// tool call, so only the model-facing description crosses.
func toolCalculatorToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{
		"toolName": nodes.NormalizeToolName(node.Name),
	}
	if description := node.Parameters["description"]; description != nil && description != "" {
		parameters["toolDescription"] = fromN8NValue(description)
	} else {
		parameters["toolDescription"] = "Evaluates an arithmetic expression."
	}
	return parameters, nil
}

func toolCalculatorToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return map[string]any{
		"description": toN8NValue(node.Parameters["toolDescription"]),
	}, toolNameLossy(node)
}

// toolThinkToKilas maps n8n's Think tool. Its only parameter is the
// model-facing description; with none, the node's default (n8n's own wording)
// applies, so nothing is written and the import stays faithful.
func toolThinkToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{
		"toolName": nodes.NormalizeToolName(node.Name),
	}
	if description := node.Parameters["description"]; description != nil && description != "" {
		parameters["toolDescription"] = fromN8NValue(description)
	} else {
		parameters["toolDescription"] = nodes.DefaultThinkToolDescription
	}
	return parameters, nil
}

func toolThinkToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return map[string]any{
		"description": toN8NValue(node.Parameters["toolDescription"]),
	}, toolNameLossy(node)
}

// serpAPIOptionKeys are the options n8n's SerpAPI tool stores, by SerpAPI's
// own request parameter names, which the native tool uses too.
var serpAPIOptionKeys = map[string]bool{"gl": true, "hl": true, "google_domain": true, "device": true, "no_cache": true}

// toolSerpAPIToKilas maps n8n's SerpAPI tool. Its options carry over under
// the same keys; one this server does not send is named instead of dropped
// in silence. The serpApi credential reference is reported by the importer
// like every other, and the node arrives unbound.
func toolSerpAPIToKilas(node Node) (map[string]any, []Unsupported) {
	description := nodes.DefaultSerpAPIToolDescription
	if text, _ := node.Parameters["toolDescription"].(string); strings.TrimSpace(text) != "" {
		description = text
	}
	options := map[string]any{}
	var issues []Unsupported
	if raw, ok := node.Parameters["options"].(map[string]any); ok {
		keys := make([]string, 0, len(raw))
		for key := range raw {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if serpAPIOptionKeys[key] {
				options[key] = raw[key]
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + key,
				Reason: fmt.Sprintf("the SerpAPI tool does not send the %q option; the search runs without it", key),
			})
		}
	}
	return map[string]any{
		"toolName":        nodes.NormalizeToolName(node.Name),
		"toolDescription": description,
		"options":         options,
	}, issues
}

// toolSerpAPIToN8N writes n8n's node: the options as they are, and the
// description only when it differs from LangChain's, which n8n's node then
// has no field for.
func toolSerpAPIToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := toolNameLossy(node)
	if description, _ := node.Parameters["toolDescription"].(string); description != "" && description != nodes.DefaultSerpAPIToolDescription {
		lossy = append(lossy, Lossy{Field: "toolDescription", Reason: "n8n's SerpAPI tool has no description of its own; the model gets LangChain's"})
	}
	options := map[string]any{}
	if raw, ok := node.Parameters["options"].(map[string]any); ok {
		for key, value := range raw {
			options[key] = value
		}
	}
	return map[string]any{"options": options}, lossy
}

// mcpTriggerToKilas maps n8n's MCP Server Trigger.
//
// The path is the route label, as a Webhook's is. The authentication modes are
// n8n's own three, and the credential each needs is re-bound like any other.
// What does not carry is n8n's legacy transport: before version 2 the node
// served server-sent events at <path>/sse, and this server speaks Streamable
// HTTP alone, so a client configured for the SSE address has to be pointed at
// the new one.
func mcpTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{"path": strings.Trim(stringParameter(node.Parameters, "path"), "/")}
	switch authentication := stringParameter(node.Parameters, "authentication"); authentication {
	case "", "none":
		parameters["authentication"] = "none"
	case "bearerAuth", "headerAuth":
		parameters["authentication"] = authentication
	default:
		// Kept, so validation refuses to activate it, rather than opened up
		// as an unauthenticated endpoint.
		parameters["authentication"] = authentication
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "authentication",
			Reason: fmt.Sprintf("the MCP Server Trigger authentication mode %q is not supported; choose None, Bearer auth or Header auth", authentication),
		})
	}
	if version := node.TypeVersion; version > 0 && version < 2 {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "typeVersion",
			Reason: "this MCP Server Trigger served n8n's legacy SSE transport at <path>/sse; this server speaks " +
				"Streamable HTTP only, at the trigger's own URL, so point MCP clients at that URL",
		})
	}
	return parameters, issues
}

// mcpTriggerToN8N writes the trigger back at n8n's current version, which
// serves Streamable HTTP as this one does.
func mcpTriggerToN8N(node workflow.Node) (map[string]any, []ExportIssue) {
	return map[string]any{
		"path":           stringParameter(node.Parameters, "path"),
		"authentication": defaultString(stringParameter(node.Parameters, "authentication"), "none"),
	}, nil
}

// codeToolSchemaKeys are the Code Tool's input-schema parameters, which carry
// over under n8n's own names in both directions.
var codeToolSchemaKeys = []string{"specifyInputSchema", "schemaType", "jsonSchemaExample", "inputSchema"}

// toolCodeToKilas maps n8n's Code Tool onto the native one, parameter for
// parameter: n8n's `name` and `description` become the tool name and the
// description every tool here carries, and the code and its schema are copied
// raw, so an export gives them back byte for byte.
//
// JavaScript runs, on the Code node's runtime. A Python tool is kept, source
// and all, and refused the way a Python Code node is: blocking, in the same
// sentence the node's validation gives, because a tool the agent relies on
// that quietly did nothing would leave a hole in every answer.
func toolCodeToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	// n8n's typeVersion 1 and 1.1 carry the name; later ones take it from
	// the canvas name, which is also what a blank one means.
	if name := strings.TrimSpace(stringParameter(node.Parameters, "name")); name != "" {
		parameters["toolName"] = nodes.NormalizeToolName(name)
	} else {
		parameters["toolName"] = nodes.NormalizeToolName(node.Name)
	}
	if description := node.Parameters["description"]; description != nil && description != "" {
		parameters["toolDescription"] = fromN8NValue(description)
	} else {
		// Required here, and n8n's own default is empty: the same stand-in the
		// Workflow Tool gets, so the tool still activates.
		parameters["toolDescription"] = "Calls " + node.Name + "."
	}
	for _, key := range codeToolSchemaKeys {
		if value, present := node.Parameters[key]; present {
			parameters[key] = withConstantsSettled(fromN8NValue(value))
		}
	}
	language := stringParameter(node.Parameters, "language")
	if language != "" {
		parameters["language"] = language
	}
	var issues []Unsupported
	if codeIsJavaScript(language) {
		// No jsCode is n8n's default body, which its export leaves out;
		// writing it in shows the author what runs.
		source := nodes.DefaultCodeToolJS
		if value, present := node.Parameters["jsCode"]; present {
			source, _ = value.(string)
		}
		parameters["jsCode"] = source
		if err := nodes.AnalyzeCodeTool(source); err != nil {
			var refused *jsrun.UnsupportedError
			if errors.As(err, &refused) {
				issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "jsCode", Reason: refused.Error()})
			} else {
				issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "jsCode", Reason: "this tool's code does not parse: " + err.Error()})
			}
		}
	} else {
		for _, key := range []string{"jsCode", "pythonCode"} {
			if value, present := node.Parameters[key]; present {
				parameters[key] = value
			}
		}
		issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "pythonCode", Reason: nodes.CodeToolPythonRefusal()})
	}
	if _, err := nodes.CodeToolInputSchema(parameters); err != nil {
		issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "inputSchema", Reason: "this tool's " + err.Error()})
	}
	return parameters, issues
}

// toolCodeToN8N writes n8n's Code Tool back at typeVersion 1.1, the newest
// that still stores the tool's name, so a name that differs from the canvas
// name survives the trip.
func toolCodeToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{
		"name":        defaultString(stringParameter(node.Parameters, "toolName"), nodes.NormalizeToolName(node.Name)),
		"description": toN8NValue(node.Parameters["toolDescription"]),
		"language":    defaultString(stringParameter(node.Parameters, "language"), nodes.CodeToolLanguageJavaScript),
	}
	for _, key := range append([]string{"jsCode", "pythonCode"}, codeToolSchemaKeys...) {
		if value, present := node.Parameters[key]; present {
			parameters[key] = toN8NValue(value)
		}
	}
	return parameters, nil
}

// toolWikipediaToKilas maps n8n's Wikipedia tool. n8n's node has no
// parameters: the model-facing description is LangChain's, and the edition is
// English, which is what this server's node defaults to as well.
func toolWikipediaToKilas(node Node) (map[string]any, []Unsupported) {
	return map[string]any{
		"toolName":        nodes.NormalizeToolName(node.Name),
		"toolDescription": nodes.DefaultWikipediaToolDescription,
		"language":        "en",
	}, nil
}

// toolWikipediaToN8N writes n8n's parameterless node. A description or an
// edition other than n8n's fixed ones has nowhere to go, and is named.
func toolWikipediaToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := toolNameLossy(node)
	if description, _ := node.Parameters["toolDescription"].(string); description != "" && description != nodes.DefaultWikipediaToolDescription {
		lossy = append(lossy, Lossy{Field: "toolDescription", Reason: "n8n's Wikipedia tool has no description of its own; the model gets LangChain's"})
	}
	if language, _ := node.Parameters["language"].(string); language != "" && language != "en" {
		lossy = append(lossy, Lossy{Field: "language", Reason: "n8n's Wikipedia tool always searches English Wikipedia"})
	}
	return map[string]any{}, lossy
}

// mcpClientToolToKilas maps n8n's MCP Client tool onto this server's.
//
// n8n names the endpoint `sseEndpoint` at version 1, which speaks only SSE, and
// `endpointUrl` from 1.1, where `serverTransport` picks the transport: SSE by
// default at 1.1, streamable HTTP from 1.2. This server's client speaks the
// streamable transport, so an SSE endpoint carries over with a lossy note — the
// run would fail naming SSE, but the author should hear it at import.
//
// The tool selection is n8n's `include` (all, selected, except) with
// `includeTools` and `excludeTools`. Documents this server's exporter wrote
// before it learned n8n's names carry `toolsToInclude`, read as a fallback.
func mcpClientToolToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{
		"toolName": nodes.NormalizeToolName(node.Name),
	}
	if description := node.Parameters["description"]; description != nil && description != "" {
		parameters["toolDescription"] = fromN8NValue(description)
	} else {
		parameters["toolDescription"] = "Calls the MCP server " + node.Name + "."
	}
	sseNote := Unsupported{
		Severity: SeverityLossy, Field: "serverTransport",
		Reason: "this tool reached its MCP server over SSE; this server's client speaks " +
			"the streamable HTTP transport, so point the Server URL at the server's streamable HTTP endpoint (usually /mcp)",
	}
	endpoint := stringParameter(node.Parameters, "endpointUrl")
	if endpoint == "" {
		endpoint = stringParameter(node.Parameters, "sseEndpoint")
		if endpoint != "" {
			sseNote.Field = "sseEndpoint"
			issues = append(issues, sseNote)
		}
	} else if mcpTransportOf(node) == "sse" {
		issues = append(issues, sseNote)
	}
	if endpoint == "" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "endpointUrl",
			Reason: "this MCP tool named no server endpoint, so it imports with nothing to call; " +
				"set the Server URL before activating.",
		})
	} else {
		parameters["serverUrl"] = fromN8NValue(endpoint)
	}

	include := stringParameter(node.Parameters, "include")
	if include == "" {
		include = stringParameter(node.Parameters, "toolsToInclude")
	}
	switch include {
	case "selected":
		names := stringList(node.Parameters["includeTools"])
		if len(names) == 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "includeTools",
				Reason: "this tool was set to expose only the tools it lists, and the list is empty; " +
					"name the tools to expose before activating.",
			})
		}
		parameters["tools"] = strings.Join(names, ",")
	case "except", "allExcept":
		// An exclusion is carried as one. Before Tools to hide existed it
		// imported as "expose everything", which handed the agent exactly
		// the tools its author had taken away.
		if names := stringList(node.Parameters["excludeTools"]); len(names) > 0 {
			parameters["excludeTools"] = strings.Join(names, ",")
		}
	}
	options, _ := node.Parameters["options"].(map[string]any)
	if limit, set := numberOrExpression(options["timeout"]); set {
		// Milliseconds there, seconds here.
		if marker, computed := limit.(map[string]any); computed {
			if seconds, scaled := scaledExpression(marker, "/ 1000"); scaled {
				parameters["requestTimeoutSeconds"] = seconds
			}
		} else if milliseconds, _ := limit.(float64); milliseconds > 0 {
			parameters["requestTimeoutSeconds"] = milliseconds / 1000
		}
	}
	issues = reportUnconsumedOptions(options, map[string]bool{"timeout": parameters["requestTimeoutSeconds"] != nil}, issues)
	if authentication := stringParameter(node.Parameters, "authentication"); authentication != "" && authentication != "none" {
		issues = append(issues, Unsupported{
			Reason: "this MCP tool authenticated with an n8n credential. Credentials are not imported; " +
				"attach a KilasFlow HTTP credential before running the workflow.",
		})
	}
	return parameters, issues
}

// mcpTransportOf is the transport an n8n MCP Client tool at version 1.1 or
// later uses: its `serverTransport`, or the version's default when the
// document leaves it out, as n8n writes only values that differ from it.
func mcpTransportOf(node Node) string {
	if transport := stringParameter(node.Parameters, "serverTransport"); transport != "" {
		return transport
	}
	if node.TypeVersion < 1.2 {
		return "sse"
	}
	return "httpStreamable"
}

// mcpClientToolToN8N writes n8n's MCP Client tool at version 1.2, naming the
// streamable transport explicitly so the document does not depend on n8n's
// per-version default.
//
// n8n picks one mode, where this node applies an include list and then an
// exclude list. Both together export as the selection with the hidden names
// taken out, which exposes exactly the same tools.
func mcpClientToolToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{
		"description":     toN8NValue(node.Parameters["toolDescription"]),
		"endpointUrl":     toN8NValue(node.Parameters["serverUrl"]),
		"serverTransport": "httpStreamable",
		"include":         "all",
	}
	var lossy []Lossy
	included := splitList(stringParameter(node.Parameters, "tools"))
	excluded := splitList(stringParameter(node.Parameters, "excludeTools"))
	switch {
	case len(included) > 0:
		hidden := make(map[string]bool, len(excluded))
		for _, name := range excluded {
			hidden[name] = true
		}
		selected := make([]any, 0, len(included))
		for _, name := range included {
			if !hidden[name] {
				selected = append(selected, name)
			}
		}
		parameters["include"] = "selected"
		parameters["includeTools"] = selected
		if len(selected) == 0 {
			lossy = append(lossy, Lossy{Field: "excludeTools",
				Reason: "every tool this node exposes is also hidden, so n8n's tool exports with an empty selection"})
		}
	case len(excluded) > 0:
		parameters["include"] = "except"
		parameters["excludeTools"] = splitListAny(stringParameter(node.Parameters, "excludeTools"))
	}
	if seconds, set := numberParameter(node.Parameters, "requestTimeoutSeconds"); set && seconds > 0 {
		parameters["options"] = map[string]any{"timeout": seconds * 1000}
	} else if marker := node.Parameters["requestTimeoutSeconds"]; expression.IsExpression(marker) {
		if milliseconds, scaled := scaledExpression(marker.(map[string]any), "* 1000"); scaled {
			parameters["options"] = map[string]any{"timeout": toN8NValue(milliseconds)}
		}
	}
	return parameters, lossy
}

// stringList reads n8n's array-of-strings parameter, which a hand-written
// document may hold as a comma-separated string.
func stringList(value any) []string {
	switch typed := value.(type) {
	case []any:
		names := make([]string, 0, len(typed))
		for _, entry := range typed {
			if name := strings.TrimSpace(textOf(entry)); name != "" {
				names = append(names, name)
			}
		}
		return names
	case string:
		return splitList(typed)
	default:
		return nil
	}
}

// splitList splits a comma-separated list, dropping empty entries.
func splitList(value string) []string {
	parts := strings.Split(value, ",")
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			names = append(names, trimmed)
		}
	}
	return names
}

// splitListAny is splitList for a parameter the exporter writes as JSON.
func splitListAny(value string) []any {
	names := splitList(value)
	entries := make([]any, 0, len(names))
	for _, name := range names {
		entries = append(entries, name)
	}
	return entries
}

func openAIModelToKilas(node Node) (map[string]any, []Unsupported) {
	const ours = "gpt-5-mini"
	parameters, issues := chatModelToKilas(node, ours)
	if node.Parameters["model"] == nil {
		issues = append(issues, Unsupported{Severity: SeverityLossy, Field: "model",
			Reason: "this step names no model. n8n then takes a default that changes with its version, and here it is " + ours + "; choose the model that the workflow is meant for"})
	}
	return parameters, issues
}

func openRouterModelToKilas(node Node) (map[string]any, []Unsupported) {
	return chatModelToKilas(node, "openai/gpt-4.1-mini")
}

func chatModelToKilas(node Node, defaultModel string) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{"model": modelLocator(node.Parameters["model"], defaultModel)}

	options, _ := node.Parameters["options"].(map[string]any)
	carried := map[string]any{}
	for _, key := range n8nChatModelOptionKeys {
		if value, ok := numberOrExpression(options[key]); ok {
			carried[key] = value
		}
	}
	// A word, so it is not among the numeric keys. n8n declares it on its
	// OpenAI node only; both provider nodes here carry it under the same name.
	if effort := constantOrMarker(stringParameter(options, n8nReasoningEffortOption)); effort != "" {
		carried[n8nReasoningEffortOption] = effort
	}
	// n8n carried the address inside the options collection on its OpenAI node
	// below typeVersion 1.1. Here it is top level, because the model-list loader
	// reads parameters and cannot see a collection member.
	if base := stringParameter(options, "baseURL"); base != "" {
		parameters["baseUrl"] = constantOrMarker(base)
	}
	format, readText := stringParameter(options, nodes.ModelOptionResponseFormat), false
	// From version 1.3 the format is in a group, beside how long an answer is.
	if group, _ := options["textFormat"].(map[string]any); group != nil {
		asked := onlyRow(group["textOptions"])
		kind, verbosity := stringParameter(asked, "type"), stringParameter(asked, "verbosity")
		if kind != "json_schema" {
			format, readText = kind, verbosity == "" || verbosity == "medium"
		}
	}
	switch format {
	case "", "text":
	case nodes.ModelFormatJSON:
		carried[nodes.ModelOptionResponseFormat] = format
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + nodes.ModelOptionResponseFormat,
			Reason: fmt.Sprintf("this model was asked for %s output, and the model here answers in text or in JSON. The option was "+
				"dropped; ask for the format in the prompt instead", shownText(format)),
		})
	}
	if tools, _ := node.Parameters["builtInTools"].(map[string]any); len(tools) > 0 {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "builtInTools",
			Reason: "the tools that OpenAI runs itself (" + strings.Join(sortedKeys(tools), ", ") + ") are not in the chat model here, " +
				"which answers without them. Give the agent a tool of its own for that, such as an HTTP Request Tool on a search API",
		})
	}
	if len(carried) > 0 {
		parameters["options"] = carried
	}
	// Anything else in the collection is named, not lost quietly.
	leftovers := make([]string, 0)
	for key := range options {
		if !slices.Contains(n8nChatModelOptionKeys, key) && key != "baseURL" && key != "responseFormat" &&
			key != n8nReasoningEffortOption && (key != "textFormat" || !readText) {
			leftovers = append(leftovers, key)
		}
	}
	sort.Strings(leftovers)
	for _, key := range leftovers {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options." + key,
			Reason: fmt.Sprintf("the %q option has no counterpart on this server's chat model and was not carried; "+
				"the model runs with the provider's own default for it", key),
		})
	}
	return parameters, issues
}

// modelLocator normalises n8n's two model shapes into the resource locator this
// server stores.
//
// n8n's OpenAI node writes a locator from typeVersion 1.2 upwards and a bare
// string below it, and its OpenRouter node writes a bare string at every
// published version, so both shapes appear in real documents and both have to
// be read.
func modelLocator(value any, fallback string) map[string]any {
	switch typed := value.(type) {
	case map[string]any:
		mode, _ := typed["mode"].(string)
		if mode == "" {
			mode = "id"
		}
		if name, _ := typed["value"].(string); name != "" {
			return map[string]any{property.LocatorSentinel: true, "mode": mode, "value": constantOrMarker(name)}
		}
	case string:
		if typed != "" {
			// "id" rather than "list": a name read out of a document is a name
			// somebody typed, and claiming it was chosen from a catalogue this
			// server has not fetched would show a selection it cannot verify.
			return map[string]any{property.LocatorSentinel: true, "mode": "id", "value": constantOrMarker(typed)}
		}
	}
	return map[string]any{property.LocatorSentinel: true, "mode": "list", "value": fallback}
}

// locatorName reads a model name back out of whichever shape it is stored in,
// an expression under n8n's `=`.
func locatorName(value any) string {
	if expression.IsExpression(value) {
		return textOf(toN8NValue(value))
	}
	switch typed := value.(type) {
	case map[string]any:
		name, _ := toN8NValue(typed["value"]).(string)
		return name
	case string:
		return typed
	}
	return ""
}

func openAIModelToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return chatModelToN8N(node, true, "https://api.openai.com/v1")
}

func openRouterModelToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return chatModelToN8N(node, false, "https://openrouter.ai/api/v1")
}

func chatModelToN8N(node workflow.Node, asLocator bool, defaultBaseURL string) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	name := locatorName(node.Parameters["model"])
	parameters := map[string]any{}
	if asLocator {
		mode := "id"
		if stored, ok := node.Parameters["model"].(map[string]any); ok {
			if declared, _ := stored["mode"].(string); declared != "" {
				mode = declared
			}
		}
		parameters["model"] = map[string]any{property.LocatorSentinel: true, "mode": mode, "value": name}
	} else {
		// n8n's OpenRouter node stores a bare string at every published
		// version, so writing a locator here would produce a document its own
		// editor could not read.
		parameters["model"] = name
	}

	options := map[string]any{}
	if stored, ok := node.Parameters["options"].(map[string]any); ok {
		for _, key := range n8nChatModelOptionKeys {
			if value, ok := numberToN8N(stored, key); ok {
				options[key] = value
			}
		}
		if effort := stringParameter(stored, n8nReasoningEffortOption); effort != "" {
			// n8n's OpenAI node reads it; its OpenRouter node has no such
			// option, so there the effort is named rather than written into a
			// collection n8n's editor would not show.
			if asLocator {
				options[n8nReasoningEffortOption] = effort
			} else {
				lossy = append(lossy, Lossy{
					Severity: SeverityLossy, Field: "options." + n8nReasoningEffortOption,
					Reason: fmt.Sprintf("this model was given a reasoning effort of %q. n8n's OpenRouter Chat Model has no "+
						"Reasoning effort option, so the export leaves it out and the model uses its own default.", effort),
				})
			}
		}
	}
	if stored := mapValue(node.Parameters["options"]); stored[nodes.ModelOptionResponseFormat] == nodes.ModelFormatJSON {
		options[nodes.ModelOptionResponseFormat] = nodes.ModelFormatJSON
	}
	parameters["options"] = options

	// n8n hides the base URL on these nodes at the versions exported here, so a
	// deployment pointed at a gateway goes back out pointed at the vendor.
	// Named rather than dropped quietly: the exported workflow would otherwise
	// send its traffic somewhere the author did not choose.
	if base := stringParameter(node.Parameters, "baseUrl"); base != "" && base != defaultBaseURL {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "baseUrl",
			Reason: fmt.Sprintf(
				"this model called %s. n8n's chat model nodes have no visible base URL at the exported version, "+
					"so the export addresses %s instead.", base, defaultBaseURL),
		})
	}
	return parameters, lossy
}

// defaultContextWindowLength is n8n's own default for a Buffer Window Memory.
//
// n8n omits a parameter still holding its default, so a memory node authored
// without touching the field carries no key at all — and the absence has to be
// read as this, not as "remember nothing".
const defaultContextWindowLength = 5

// memoryToKilas maps n8n's Buffer Window Memory onto this server's memory.
func memoryToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}

	// The modes cross under their own names, so the scoping rule travels
	// with the key: a fromInput key stays node-scoped here exactly as it
	// was there, instead of collapsing into one shared conversation under
	// the legacy sessionId.
	if stringParameter(node.Parameters, "sessionIdType") == "customKey" {
		parameters["sessionIdType"] = "customKey"
		parameters["sessionKey"] = fromN8NValue(node.Parameters["sessionKey"])
	} else if key := node.Parameters["sessionKey"]; key != nil && key != "" {
		parameters["sessionIdType"] = "fromInput"
		parameters["sessionKey"] = fromN8NValue(key)
	} else {
		// "fromInput", and every n8n version below 1.2, which had no selector
		// at all. The default is materialised for the same reason the agent's
		// prompt is: sessionKey is required here, and a field the author never
		// edited was never stored.
		parameters["sessionIdType"] = "fromInput"
		parameters["sessionKey"] = expressionValue("{{ $json.sessionId }}")
	}

	// n8n counts *interactions* — one human turn and one AI turn — where this
	// server counts messages, so the window is doubled rather than copied. A
	// contextWindowLength of 10 means ten exchanges, and importing it as ten
	// messages silently halved every conversation an imported agent could
	// remember. The default is materialised for the same reason the session key
	// is: n8n omits a parameter still holding its default, and this node's own
	// default is a different number of turns.
	parameters["maxMessages"] = float64(defaultContextWindowLength) * 2
	if length, readable := numberOrExpression(node.Parameters["contextWindowLength"]); readable {
		switch length := length.(type) {
		case float64:
			parameters["maxMessages"] = length * 2
		case map[string]any:
			if computed, scaled := scaledExpression(length, "* 2"); scaled {
				parameters["maxMessages"] = computed
			}
		}
	}
	return parameters, issues
}

// scaledExpression applies an arithmetic step to an expression that is one
// {{ }} and nothing else, for a number the two sides count in different units.
func scaledExpression(marker map[string]any, step string) (map[string]any, bool) {
	template, _ := marker["value"].(string)
	template = strings.TrimSpace(template)
	bodies, err := expression.Bodies(template)
	if err != nil || len(bodies) != 1 || !strings.HasPrefix(template, "{{") || !strings.HasSuffix(template, "}}") {
		return nil, false
	}
	return expressionValue("{{ (" + strings.TrimSpace(bodies[0]) + ") " + step + " }}"), true
}

func memoryToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	mode := stringParameter(node.Parameters, "sessionIdType")
	key := node.Parameters["sessionKey"]
	if mode != "fromInput" && mode != "customKey" {
		// A legacy sessionId is written on this node. "customKey" rather
		// than "fromInput": the session is written on this node, and
		// fromInput would have n8n read it from a connected chat trigger's
		// payload instead — silently loading a different conversation.
		mode = "customKey"
		if key == nil || key == "" {
			key = node.Parameters["sessionId"]
		}
	}
	parameters := map[string]any{
		"sessionIdType": mode,
		"sessionKey":    toN8NValue(key),
	}
	// Halved, the exact inverse of the import: this server counts messages and
	// n8n counts interactions.
	if length, ok := numberParameter(node.Parameters, "maxMessages"); ok {
		parameters["contextWindowLength"] = length / 2
	} else if marker := node.Parameters["maxMessages"]; expression.IsExpression(marker) {
		if halved, scaled := scaledExpression(marker.(map[string]any), "/ 2"); scaled {
			parameters["contextWindowLength"] = toN8NValue(halved)
		}
	}
	return parameters, lossy
}

// httpToolToKilas maps n8n's HTTP Request Tool onto this server's, reusing the
// HTTP Request translation the two nodes share.
func httpToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := httpToKilas(node)
	issues = append(issues, httpToolBatches(parameters)...)

	// The tool's name derives from the node's canvas name, as n8n's does, and
	// a missing description is filled visibly rather than failing compilation
	// with nothing for the author to look at (withToolFields). Not reported:
	// n8n's own default for this tool is the node's generic description.
	issues = append(issues, withToolFields(node, parameters, false)...)

	// n8n lets the model fill {placeholder} segments of the URL, declared in a
	// placeholderDefinitions collection. This server's tool takes its arguments
	// as an expression over the model's JSON instead, so a placeholder URL would
	// be requested literally.
	if placeholders, ok := node.Parameters["placeholderDefinitions"].(map[string]any); ok && len(placeholders) > 0 {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "placeholderDefinitions",
			Reason: "this tool let the model fill {placeholder} segments of its request. " +
				"This server's tool reads the model's arguments through an expression such as {{ $json.city }}, " +
				"so rewrite the URL that way before activating.",
		})
	} else {
		// `$json` in an n8n tool is the item its agent is answering. Left at
		// this server's default it would be the model's arguments, and a field
		// such as {{ $json.chatId }} would be sent as nothing.
		parameters[nodes.ToolItemSourceKey] = nodes.ToolItemSourceAgent
	}
	if issue, cut := toolResponseIssue(node); cut {
		issues = append(issues, issue)
	}
	return parameters, issues
}

// toolResponseFields are where n8n's HTTP tool keeps how it cuts a response
// down before the model reads it. It reads them only with Optimize Response on.
var toolResponseFields = []string{
	"responseType", "dataField", "fieldsToInclude", "fields", "cssSelector", "onlyContent", "elementsToOmit", "truncateResponse", "maxLength",
}

// toolResponseIssue names what Optimize Response did to a tool's answer. The
// tool here hands the model the whole response: nothing it asked for is
// missing, but a long page or list costs the tokens the author saved.
func toolResponseIssue(node Node) (Unsupported, bool) {
	optimize := constantOrMarker(node.Parameters["optimizeResponse"])
	if optimize == nil || optimize == false || optimize == "" || optimize == "false" {
		return Unsupported{}, false
	}
	set := func(key string) string { return shownText(textOf(node.Parameters[key])) }
	var did []string
	switch kind := defaultString(stringParameter(node.Parameters, "responseType"), "json"); kind {
	case "json":
		if textOf(node.Parameters["dataField"]) != "" {
			did = append(did, "only the part under "+set("dataField"))
		}
		switch stringParameter(node.Parameters, "fieldsToInclude") {
		case "selected":
			did = append(did, "only the fields "+set("fields"))
		case "except":
			did = append(did, "every field but "+set("fields"))
		}
	case "html":
		did = append(did, "only the elements "+shownText(defaultString(stringParameter(node.Parameters, "cssSelector"), "body")))
	case "text":
		did = append(did, "the page as plain text")
	}
	if node.Parameters["truncateResponse"] == true {
		did = append(did, "cut to a maximum length")
	}
	what := ""
	if len(did) > 0 {
		what = " (" + strings.Join(did, ", ") + ")"
	}
	return Unsupported{
		Severity: SeverityLossy, Field: "optimizeResponse",
		Reason: "n8n's Optimize Response made this tool's answer shorter before the model read it" + what + ". The tool here gives the " +
			"model the whole response, which uses more tokens: if it is long, ask the service for less, or do the request in a " +
			"workflow the agent calls as a tool",
	}, true
}

func httpToolToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := httpToN8N(node)
	// n8n's tool node has no options collection of its own.
	delete(parameters, "options")
	parameters["toolDescription"] = toN8NValue(node.Parameters["toolDescription"])

	// The name the model calls is the node's canvas name in n8n and a parameter
	// here, so a tool renamed away from its node name cannot be expressed.
	return parameters, append(lossy, toolNameLossy(node)...)
}

// --- Workflow Tool and Structured Output Parser --------------------------------
//
// The last two LangChain mappings, after the agent, the chain, the chat
// models, the memory and the HTTP tool. The workflow tool wraps another
// workflow as a callable tool; the structured parser forces model output
// into a JSON shape. Both are sub-nodes: the tool emits ai_tool, the parser
// emits ai_outputParser, and neither takes a main-channel input.

// workflowToolToKilas maps n8n's Call n8n Workflow Tool onto this server's
// workflow tool. The name and description cross directly; the workflow
// reference and its inputs cross when they name a stored workflow.
func workflowToolToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}

	// Unlike the HTTP tool this node names itself: `name` is an explicit
	// parameter, so an author-set name is honoured and only a blank one is
	// derived from the canvas name the way the HTTP tool always is.
	if name := node.Parameters["name"]; name != nil && name != "" {
		parameters["toolName"] = fromN8NValue(name)
		if text, isText := parameters["toolName"].(string); isText {
			// n8n takes a hyphen and, in its first version, any character.
			parameters["toolName"] = nodes.NormalizeToolName(strings.TrimSpace(text))
		}
	} else {
		parameters["toolName"] = nodes.NormalizeToolName(node.Name)
	}
	if description := node.Parameters["description"]; description != nil && description != "" {
		parameters["toolDescription"] = fromN8NValue(description)
	} else {
		// Required here, and a model given no description cannot know when
		// to call the tool. Same defaulting as the HTTP tool.
		parameters["toolDescription"] = "Calls " + node.Name + "."
	}

	// n8n's default when the author never touched the selector.
	source := stringParameter(node.Parameters, "source")
	if source == "" {
		source = "database"
	}
	switch source {
	case "database":
		if n8nSelfWorkflowReference(node.Parameters["workflowId"]) {
			// `{{ $workflow.id }}` means "call this workflow", which n8n
			// resolves at run time — a recursive agent is the usual reason.
			// It is carried as the same expression, which this server's
			// evaluator resolves to the running workflow's own ID, so the
			// self-reference keeps working instead of blocking activation.
			// Inside a By ID locator, as the Execute Workflow translator
			// writes it: a bare expression is not a locator, so the tool
			// imported clean and then failed validation as unset.
			parameters["workflowId"] = property.WriteLocator(property.Locator{
				Mode: "id", Value: expressionValue(n8nSelfWorkflowTemplate),
			})
		} else if id := locatorName(node.Parameters["workflowId"]); id != "" {
			// Stored as a locator object ({value}) at every published version,
			// and as a bare string in older or hand-written documents. Either
			// way only the identifier crosses: the referenced workflow lives in
			// n8n's database, not in this one.
			parameters["workflowId"] = fromN8NValue(id)
			// The ID is n8n's, and calling it here would fail when the agent
			// picks the tool, mid-conversation. Said on import, as the
			// Execute Workflow node says it.
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "workflowId",
				Reason: "the tool calls its workflow by its n8n workflow ID, which does not exist on this server; " +
					"point the tool at the KilasFlow workflow that should run, or import with the ID mapped",
			})
		} else {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "workflowId",
				Reason: "this tool named no workflow to call, so it imports with nothing to execute. " +
					"Point it at a workflow before activating.",
			})
		}
		if node.TypeVersion < 2 {
			carried, issue := workflowToolQueryToKilas(node)
			if issue != nil {
				issues = append(issues, *issue)
			}
			parameters["workflowInputs"] = carried
		} else if carried, present, reported := workflowToolInputsToKilas(node.Parameters["workflowInputs"]); reported {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "workflowInputs",
				Reason: "this tool declared its workflow inputs in a shape this importer does not read. " +
					"The inputs were dropped: declare them on the tool again before activating.",
			})
		} else if present && carried != nil {
			parameters["workflowInputs"] = carried
		}
	case "parameter":
		// An inline workflow document has no native equivalent: this
		// server's tool calls a stored workflow by reference.
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "workflowJson",
			Reason: "this tool carried its workflow as inline JSON, which this server's workflow tool does not implement. " +
				"Save the JSON as a workflow and point the tool at it before activating.",
		})
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "source",
			Reason: fmt.Sprintf("this tool took its workflow from %q, which this server does not implement. "+
				"Only a stored workflow imports: reconfigure the source before activating.", source),
		})
	}

	// `$json` in the inputs is the item the agent is answering, as it was there.
	parameters[nodes.ToolItemSourceKey] = nodes.ToolItemSourceAgent
	if propertyName := stringParameter(node.Parameters, "responsePropertyName"); propertyName != "" {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "responsePropertyName",
			Reason: "this tool read its answer from a named response property, which this server's tool does not implement. " +
				"The tool returns the whole result instead.",
		})
	}
	return parameters, issues
}

// workflowToolToN8N writes the workflow tool back.
// n8nSelfWorkflowTemplate is how n8n writes "the workflow this node is in".
const n8nSelfWorkflowTemplate = "{{ $workflow.id }}"

// n8nSelfWorkflowReference reports whether a workflow reference points at the
// workflow it sits in rather than at another one.
//
// n8n writes it as `={{ $workflow.id }}` inside a resource locator, and a
// hand-written document may carry the bare expression. Only an exact match
// counts: anything else is an identifier from another instance, which this
// server cannot resolve and must not pretend to.
func n8nSelfWorkflowReference(value any) bool {
	text := locatorName(value)
	if text == "" {
		text = textOf(value)
	}
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "="))
	text = strings.TrimSpace(strings.TrimPrefix(text, "{{"))
	text = strings.TrimSpace(strings.TrimSuffix(text, "}}"))
	return text == "$workflow.id"
}

func workflowToolToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	parameters := map[string]any{
		"name":        toN8NValue(node.Parameters["toolName"]),
		"description": toN8NValue(node.Parameters["toolDescription"]),
		"source":      "database",
		"workflowId":  map[string]any{"value": workflowReferenceToN8N(node.Parameters["workflowId"])},
	}
	lossy = append(lossy, workflowToolInputsToN8N(node, parameters)...)
	return parameters, lossy
}

// workflowReferenceToN8N renders a stored workflow reference back into the
// `={{ }}` form n8n's locator holds, or the plain identifier it usually is.
func workflowReferenceToN8N(value any) string {
	if stored, ok := value.(map[string]any); ok {
		if mode, _ := stored["mode"].(string); mode == "expression" {
			if template, _ := stored["value"].(string); template != "" {
				return "=" + template
			}
			return ""
		}
		// A By ID locator holding an expression, which is how a
		// self-reference is stored: the expression is the reference.
		if locator, ok := property.ReadLocator(value); ok {
			if inner, isMap := locator.Value.(map[string]any); isMap {
				return workflowReferenceToN8N(inner)
			}
		}
		return locatorName(value)
	}
	if name, ok := value.(string); ok {
		return name
	}
	return ""
}

// outputParserToKilas maps n8n's Structured Output Parser onto this server's
// output parser. The mode translates rather than crossing: n8n says
// fromJson/manual, this server says exampleJson/jsonSchema.
// n8nStructuredParserExample is n8n's built-in default example for the
// Structured Output Parser.
//
// Its field default is this JSON text, and n8n omits a parameter still holding
// its default — so a parser whose author never filled the example in carries
// nothing, and the parser asks the model for this shape. Applying the same
// example here is what keeps such a node working; leaving it empty refused
// activation instead.
const n8nStructuredParserExample = `{"example":"value"}`

// parserExampleNote says that a parser runs on that example.
var parserExampleNote = Unsupported{
	Severity: SeverityLossy, Field: "jsonSchemaExample",
	Reason: "this parser used n8n's built-in example, which was not stored in the export; " +
		"n8n's own default example was applied, so edit it to the shape this parser should return",
}

func outputParserToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}

	example := node.Parameters["jsonSchemaExample"]
	manual, hasManual := node.Parameters["inputSchema"]
	if !hasManual {
		// Below typeVersion 1.2 there is no mode selector and the schema
		// lives under `jsonSchema` instead.
		manual, hasManual = node.Parameters["jsonSchema"]
	}
	switch mode := stringParameter(node.Parameters, "schemaType"); mode {
	case "manual":
		parameters["schemaType"] = "jsonSchema"
		if hasManual && manual != nil && manual != "" {
			parameters["jsonSchema"] = fromN8NValue(manual)
		} else {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "inputSchema",
				Reason: "this parser used n8n's built-in JSON schema, which the file does not hold: write the schema of the answer on " +
					"the node before activating",
			})
		}
	case "fromJson":
		parameters["schemaType"] = "exampleJson"
		if example != nil && example != "" {
			parameters["exampleJson"] = fromN8NValue(example)
		} else {
			// n8n fills its built-in example in when the author never touched
			// the field, and an export omits a parameter holding its default —
			// so the absence is n8n's example, not "no example". Importing it
			// as empty failed activation with "exampleJson is required when the
			// schema type is example JSON" for a node that worked in n8n.
			parameters["exampleJson"] = n8nStructuredParserExample
			issues = append(issues, parserExampleNote)
		}
	case "":
		// No selector: either a pre-1.2 document, or a mode the author
		// never touched. Whichever key is populated decides.
		if hasManual && manual != nil && manual != "" {
			parameters["schemaType"] = "jsonSchema"
			parameters["jsonSchema"] = fromN8NValue(manual)
		} else {
			parameters["schemaType"] = "exampleJson"
			if example != nil && example != "" {
				parameters["exampleJson"] = fromN8NValue(example)
			} else {
				parameters["exampleJson"] = n8nStructuredParserExample
				issues = append(issues, parserExampleNote)
			}
		}
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "schemaType",
			Reason: fmt.Sprintf("this parser specified its schema %q, which this server does not implement. "+
				"Only a JSON example or a JSON schema imports: choose one before activating.", mode),
		})
		parameters["schemaType"] = "exampleJson"
	}

	// n8n retries through a model call; here that is a retry count. Absent
	// means the author never touched it, which is n8n's own default of off.
	// A float64, like every number this importer emits: the stored document
	// is JSON, where there is no integer type.
	if fixed, _ := node.Parameters["autoFix"].(bool); fixed {
		parameters["maxRetries"] = float64(2)
	} else {
		parameters["maxRetries"] = float64(0)
	}
	// The retry prompt only fires when auto-fix does, so both are reported
	// together with it rather than as two more mysteries.
	if _, custom := node.Parameters["customizeRetryPrompt"].(bool); custom {
		if fixed, _ := node.Parameters["autoFix"].(bool); fixed {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "customizeRetryPrompt",
				Reason: "this parser customised its retry prompt, which this server's parser does not implement. " +
					"The default retry prompt applies instead.",
			})
		}
	}
	if prompt := node.Parameters["prompt"]; prompt != nil && prompt != "" {
		if fixed, _ := node.Parameters["autoFix"].(bool); fixed {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "prompt",
				Reason: "this parser carried a custom retry prompt, which this server's parser does not implement. " +
					"The prompt was dropped and the default retry prompt applies instead.",
			})
		}
	}
	return parameters, issues
}

// outputParserToN8N writes the parser back, restoring n8n's mode names.
func outputParserToN8N(node workflow.Node) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	parameters := map[string]any{}
	mode, field := stringParameter(node.Parameters, "schemaType"), "jsonSchema"
	switch mode {
	case ai.OutputSchemaJSONSchema, ai.OutputSchemaItemList, "":
		parameters["schemaType"] = "manual"
		schema := parserDocumentText(node.Parameters["jsonSchema"])
		if mode == ai.OutputSchemaItemList {
			schema = itemListSchema(node)
		}
		parameters["inputSchema"] = schema
	default:
		// exampleJson, and anything a hand-built document holds instead:
		// n8n's default mode is the example, so that is what an unknown
		// mode degrades to rather than a version n8n cannot open.
		field = "exampleJson"
		parameters["schemaType"] = "fromJson"
		parameters["jsonSchemaExample"] = parserDocumentText(node.Parameters["exampleJson"])
	}
	if parameters["inputSchema"] == nil && parameters["jsonSchemaExample"] == nil {
		// n8n runs its own built-in document in place of a missing one.
		lossy = append(lossy, Lossy{
			Severity: SeverityBlocking, Field: field,
			Reason: "this parser says nothing about the shape of the answer that can be written out; enter it in n8n, which uses an " +
				"example of its own until then",
		})
	}
	// This server counts retries; n8n toggles a model call. Any nonzero
	// count is auto-fix on.
	if retries, ok := numberParameter(node.Parameters, "maxRetries"); ok {
		parameters["autoFix"] = retries != 0
	} else {
		parameters["autoFix"] = true
	}
	return parameters, lossy
}

// --- Data Table ---------------------------------------------------------------
//
// The Data Table node (n8n-nodes-base.dataTable) reads and writes n8n's
// project-scoped data tables, and n8n-nodes-base.dataTableTool exposes the
// same surface as an agent tool. Both map onto this server's datastore node
// family, whose own parameter names deliberately mirror n8n's.
//
// Three translations below are load-bearing rather than cosmetic. The node's
// filter rows are keyName/condition/keyValue, which differ from the
// service-layer columnName/condition/value the same workflow would meet over
// the API — the importer carries the node names verbatim and never assumes
// one shape. The table-level update operation is surfaced as Rename, never
// as a generic update. And a carried table reference is always somebody
// else's catalogue id, so it arrives with a blocking diagnostic rather than
// a silent bind.
//
// Every parameter name, option value and default below is n8n's own,
// transcribed from the reference checkout's data-table.types.ts (row and
// table operation unions, filter shape, system columns at 2.34.0) and the
// design-refs captures of the node's own surface (shots 26-32, n8n 2.33.7).
// The node's parameter descriptions are absent from the sparse checkout, so
// anything structural the captures do not evidence produces a named
// diagnostic instead of being assumed away.

// dataTableRowOperations maps n8n's row operation names onto this server's.
// n8n says deleteRows where this server says delete, and rowExists and
// rowNotExists where this server branches as ifExists and ifNotExists.
var dataTableRowOperations = map[string]string{
	"insert": "insert", "get": "get", "update": "update", "upsert": "upsert",
	"deleteRows": "delete", "rowExists": "ifExists", "rowNotExists": "ifNotExists",
}

// dataTableTableOperations maps n8n's table operation names onto this
// server's. The update operation is surfaced as Rename, never as a generic
// update, on both sides.
var dataTableTableOperations = map[string]string{
	"create": "create", "list": "list", "clear": "clear",
	"update": "rename", "delete": "deleteTable",
}

// dataTableToolOperations are the operations this server's data table tool
// performs, in this server's names.
var dataTableToolOperations = map[string]bool{
	"get": true, "insert": true, "update": true, "upsert": true, "delete": true,
}

// datastoreRowOperationsToN8N is the inverse of dataTableRowOperations.
var datastoreRowOperationsToN8N = map[string]string{
	"insert": "insert", "get": "get", "update": "update", "upsert": "upsert",
	"delete": "deleteRows", "ifExists": "rowExists", "ifNotExists": "rowNotExists",
}

// datastoreTableOperationsToN8N is the inverse of dataTableTableOperations.
var datastoreTableOperationsToN8N = map[string]string{
	"create": "create", "list": "list", "clear": "clear",
	"rename": "update", "deleteTable": "delete",
}

// dataTableConditionOperations are the filter conditions both servers spell
// the same way. The node's Column select offers the system columns id,
// createdAt and updatedAt alongside the user columns, and the operator set
// is n8n's own filter union — eq, neq, like, ilike, gt, gte, lt, lte — with
// isEmpty and isNotEmpty.
var dataTableConditionOperations = map[string]bool{
	"eq": true, "neq": true, "like": true, "ilike": true,
	"gt": true, "gte": true, "lt": true, "lte": true,
	"isEmpty": true, "isNotEmpty": true,
}

// dataTableToKilas maps n8n's Data Table node onto this server's datastore
// node. The resource, operation, locator, mapper and filter panel all cross;
// the table reference always arrives with a blocking diagnostic, because an
// n8n table id names a row in somebody else's catalogue.
func dataTableToKilas(node Node) (map[string]any, []Unsupported) {
	return dataTableParams(node, false)
}

// dataTableParams carries a Data Table node's parameters, with tool carrying
// the toolDescription key the tool variant owns.
func dataTableParams(node Node, tool bool) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}

	resource := stringParameter(node.Parameters, "resource")
	if resource == "" {
		resource = "row"
	}
	operation := stringParameter(node.Parameters, "operation")
	mapped := ""
	switch resource {
	case "row":
		mapped = dataTableRowOperations[operation]
	case "table":
		mapped = dataTableTableOperations[operation]
	default:
		// Carried as written, so unknownOperation refuses the node: any
		// resource or operation put in its place could write to a table.
		return map[string]any{"resource": resource, "operation": operation}, append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "resource",
			Reason: fmt.Sprintf("this node read resource %q, which this server does not implement", resource),
		})
	}
	switch {
	case operation == "" && !tool:
		// n8n's own defaults, which an export leaves out.
		mapped = "insert"
		if resource == "table" {
			mapped = "list"
		}
	case operation == "":
		// A tool falls back to its own default, the read: a blocked tool
		// that is activated anyway must not be the one that writes.
		resource, mapped = "row", "get"
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("this node named no operation. It was imported as %q: set the operation before activating.", mapped),
		})
	case mapped == "":
		return map[string]any{"resource": resource, "operation": operation}, append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("this node ran operation %q, which this server does not implement", operation),
		})
	case tool && !dataTableToolOperations[mapped]:
		// This server's tool gets, inserts, updates, upserts, increments and deletes rows.
		// The row-exists branches fork, which a tool's one output cannot, and a
		// tool never manages tables — so any of those arrives as a read.
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("this tool ran the %s operation %q, which this server's data table tool does not perform: "+
				"it gets, inserts, updates, upserts, increments or deletes rows. It was imported as a get: set the operation before activating.",
				resource, operation),
		})
		resource, mapped = "row", "get"
	}
	parameters["resource"] = resource
	parameters["operation"] = mapped

	// Only create and list run without a table. Every other operation names
	// one, and the reference is always carried with a blocking diagnostic:
	// the id is n8n-local, no table is ever created as a side effect of an
	// import, and the cached name is a display string n8n never guarantees
	// is current — so matching it against a same-named local table would be
	// a write to the wrong table that succeeds.
	if mapped != "create" && mapped != "list" {
		locator, tableIssue := dataTableLocatorToKilas(node.Parameters["dataTableId"])
		if locator != nil {
			parameters["dataTableId"] = locator
		}
		if tableIssue != nil {
			issues = append(issues, *tableIssue)
		}
	} else if raw, ok := node.Parameters["dataTableId"]; ok && raw != nil {
		carried, tableIssue := dataTableLocatorToKilas(raw)
		if carried != nil {
			parameters["dataTableId"] = carried
		}
		if tableIssue != nil {
			issues = append(issues, *tableIssue)
		}
	} else {
		// Create and list run without a table, but the parameter key itself
		// is required: the compiler refuses a node that omits it outright.
		// An empty locator is what the editor stores before a table is
		// picked, so that is what an n8n node without a table slot becomes.
		parameters["dataTableId"] = property.WriteLocator(property.Locator{Mode: "list"})
	}

	nameField, name := firstPresent(node.Parameters, "tableName", "newName", "name")
	if name != nil && name != "" {
		if tool {
			// The name is what a table operation creates or renames to, and a
			// tool performs none: it is hidden for row operations, so a
			// diagnostic pointing at it would point at nothing the author
			// can see, and carried it would change nothing the tool does.
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: nameField,
				Reason: "this tool carried a table name, which only creating or renaming a table reads, and a data table tool does neither. " +
					"It was dropped.",
			})
		} else {
			parameters["name"] = fromN8NValue(name)
		}
	}
	if columns, present := node.Parameters["columns"]; present && columns != nil && mapped == "create" {
		wrapper, _ := columns.(map[string]any)
		if rows, _ := wrapper["column"].([]any); len(rows) > 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "columns",
				Reason: fmt.Sprintf("this node made its table with %d columns, and this server's node makes an empty one: "+
					"make the table under Data tables instead, with its columns", len(rows)),
			})
		}
	} else if present && columns != nil {
		carried, columnIssues := dataTableColumnsToKilas(columns)
		if carried != nil {
			parameters["columns"] = carried
		}
		issues = append(issues, columnIssues...)
	}
	if filters, present := node.Parameters["filters"]; present && filters != nil {
		carried, filterIssues := dataTableFiltersToKilas(filters)
		if carried != nil {
			parameters["filters"] = carried
		}
		issues = append(issues, filterIssues...)
	}
	// Must Match: Any Condition or All Conditions. Absent is n8n's own
	// default, which is Any — the same default this server applies — so only
	// a present and unrecognised value is worth a diagnostic. `match` with any
	// and all is what this server's own exports used to write.
	matchField, _ := firstPresent(node.Parameters, "matchType", "match")
	writes := mapped == "update" || mapped == "upsert" || mapped == "delete"
	switch match := stringParameter(node.Parameters, matchField); match {
	case "":
	case "anyCondition", "any":
		parameters["match"] = "any"
	case "allConditions", "all":
		parameters["match"] = "all"
	default:
		if writes {
			// Of the two, all touches the fewer rows, so a write whose match
			// cannot be carried narrows to it rather than widening to any, and
			// is blocking: which rows a write touches is for the author to
			// confirm. In a tool it is typically the model's choice.
			parameters["match"] = "all"
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: matchField,
				Reason: fmt.Sprintf("this node writes, and it matched rows with %q, which this server does not take on a write. "+
					"It was imported matching all conditions, the narrower of the two: set Must match before activating.", match),
			})
			break
		}
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: matchField,
			Reason: fmt.Sprintf("this node matched rows with %q, which this server does not implement. "+
				"It was imported matching any condition instead.", match),
		})
	}
	if mapped == "get" {
		if order, issue := dataTableOrderToKilas(node.Parameters); order != nil {
			parameters["orderBy"] = order
		} else if issue != nil {
			issues = append(issues, *issue)
		}
	}
	if value, present := node.Parameters["returnAll"]; present {
		if fixed, ok := value.(bool); ok {
			parameters["returnAll"] = fixed
		} else {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "returnAll",
				Reason: "this node carried Return all in a shape this server does not read. " +
					"It was dropped: set Return all again before activating.",
			})
		}
	}
	if limitField, value := firstPresent(node.Parameters, "limit", "limitPerInputRow"); value != nil && mapped != "list" {
		if limit, ok := numberOrExpression(value); ok {
			parameters["limitPerInputRow"] = limit
		} else {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: limitField,
				Reason: "this node carried its per-row limit in a shape this server does not read. " +
					"It was dropped and the default limit applies instead.",
			})
		}
	}
	if options, present := node.Parameters["options"]; present && options != nil {
		collection, ok := options.(map[string]any)
		if dry := collection["dryRun"]; dry != nil && dry != false {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "options.dryRun",
				Reason: "this node only tried its change out (Dry Run), and this server's Data table node changes the rows: " +
					"switch the node off, or set it to Get with the same conditions, before activating.",
			})
			if collection = maps.Clone(collection); collection != nil {
				delete(collection, "dryRun")
			}
		}
		if !ok || len(collection) > 0 && collection["dryRun"] == nil {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options",
				Reason: "this node carried an Options collection, which this server's datastore node does not implement. " +
					"The options were dropped.",
			})
		}
	}
	// Anything else present is a parameter this importer does not read.
	// Reported rather than dropped silently: a parameter that disappears
	// leaves a workflow that looks identical to the one it came from and
	// behaves differently.
	known := map[string]bool{
		"resource": true, "operation": true, "dataTableId": true, "columns": true,
		"filters": true, "matchType": true, "match": true, "returnAll": true,
		"name": true, "tableName": true, "newName": true, "options": true,
	}
	if mapped != "list" {
		known["limit"], known["limitPerInputRow"] = true, true
	}
	if mapped == "get" {
		known["orderBy"], known["orderByColumn"], known["orderByDirection"] = true, true, true
	}
	if tool {
		known["toolDescription"] = true
	}
	for _, key := range sortedKeys(node.Parameters) {
		if !known[key] {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("this node carried %q, which this server's datastore node does not implement. "+
					"It was dropped: check the node before activating.", key),
			})
		}
	}
	return parameters, issues
}

// firstPresent is the first of the named parameters that is set, and its name:
// the first name when none is.
func firstPresent(parameters map[string]any, names ...string) (string, any) {
	for _, name := range names {
		if value := parameters[name]; value != nil {
			return name, value
		}
	}
	return names[0], nil
}

// dataTableOrderToKilas reads the order n8n's Get returns rows in: a switch, a
// column and a direction. Once the switch is on the newest row comes first, and
// an export leaves both of these defaults out.
func dataTableOrderToKilas(source map[string]any) (map[string]any, *Unsupported) {
	if order, native := source["orderBy"].(map[string]any); native {
		// This server's own shape.
		return order, nil
	}
	settings := map[string]any{"orderBy": false, "orderByColumn": "createdAt", "orderByDirection": "DESC"}
	for _, field := range []string{"orderBy", "orderByColumn", "orderByDirection"} {
		settings[field] = constantOrMarker(defaultValue(source[field], settings[field]))
		if settings["orderBy"] == false {
			return nil, nil
		}
		if expression.IsExpression(settings[field]) {
			return nil, &Unsupported{
				Severity: SeverityLossy, Field: field,
				Reason: "this node chose the order of its rows with an expression, and the order here is a fixed choice: set Order by again",
			}
		}
	}
	return map[string]any{"values": []any{map[string]any{
		"keyName": settings["orderByColumn"], "direction": strings.ToLower(textOf(settings["orderByDirection"])),
	}}}, nil
}

// dataTableLocatorToKilas carries n8n's data-table resource locator across.
// All three modes — From list, By Name and By ID — are kept, with the cached
// name travelling as display data only. The second return is always non-nil
// when a locator was needed: a carried reference reports the n8n id it came
// from, and an empty one reports what was missing.
func dataTableLocatorToKilas(value any) (map[string]any, *Unsupported) {
	raw, ok := value.(map[string]any)
	if !ok {
		// A bare string is the shape older documents stored: a table id with
		// no mode and no cached name.
		if text, ok := value.(string); ok && text != "" {
			return property.WriteLocator(property.Locator{Mode: "id", Value: fromN8NValue(text)}),
				&Unsupported{
					Severity: SeverityBlocking, Field: "dataTableId",
					Reason: fmt.Sprintf("this node addressed the n8n data table %q, which names a table in n8n's catalogue "+
						"and has no local counterpart. No table was created: rebind this node to a KilasFlow data table before activating.", text),
				}
		}
		return nil, &Unsupported{
			Severity: SeverityBlocking, Field: "dataTableId",
			Reason: "this node named no data table, so it imports with nothing to act on. " +
				"Point it at a data table before activating.",
		}
	}
	mode, _ := raw["mode"].(string)
	if mode != "list" && mode != "name" && mode != "id" {
		mode = "list"
	}
	cached, _ := raw["cachedResultName"].(string)
	locator := property.Locator{Mode: mode, Value: fromN8NValue(raw["value"]), CachedResultName: cached}
	if !property.LocatorIsSet(property.WriteLocator(locator)) {
		return property.WriteLocator(property.Locator{Mode: mode, CachedResultName: cached}), &Unsupported{
			Severity: SeverityBlocking, Field: "dataTableId",
			Reason: fmt.Sprintf("this node named no data table, so it imports with nothing to act on. "+
				"Point it at a data table before activating%s.", quotedCachedName(cached)),
		}
	}
	described := locatorDescription(raw["value"], cached)
	return property.WriteLocator(locator), &Unsupported{
		Severity: SeverityBlocking, Field: "dataTableId",
		Reason: fmt.Sprintf("this node addressed the n8n data table %s, which names a table in n8n's catalogue "+
			"and has no local counterpart. No table was created: rebind this node to a KilasFlow data table before activating.", described),
	}
}

// quotedCachedName renders the cached name a locator carried, or nothing when
// it carried none.
func quotedCachedName(cached string) string {
	if cached == "" {
		return ""
	}
	return fmt.Sprintf(" (it last showed %q)", cached)
}

// locatorDescription names the n8n table id and the cached name together, so
// the diagnostic identifies the table both systems would recognise.
func locatorDescription(value any, cached string) string {
	identifier, _ := value.(string)
	if identifier == "" {
		identifier = "an unrecorded id"
	} else {
		identifier = fmt.Sprintf("%q", identifier)
	}
	if cached == "" {
		return identifier
	}
	return fmt.Sprintf("%s (last shown as %q)", identifier, cached)
}

// dataTableColumnsToKilas carries the mapping-column panel across. The stored
// shape already uses n8n's names — mappingMode of defineBelow or
// autoMapInputData, with value, matchingColumns and a schema copy — so the
// panel is carried rather than translated, and each mapped value converts
// the way any other expression-valued parameter does.
func dataTableColumnsToKilas(value any) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	collection, ok := value.(map[string]any)
	if !ok {
		if text, ok := value.(string); ok {
			if carried := fromN8NValue(text); carried != text {
				return carried.(map[string]any), []Unsupported{{
					Severity: SeverityBlocking, Field: "columns",
					Reason: "this node built its column mapping from an expression, and column names cannot be expressions. " +
						"Map each column explicitly and keep expressions in the values.",
				}}
			}
		}
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "columns",
			Reason: "this node carried its column mapping in a shape this importer does not read. " +
				"Map the columns again before activating.",
		})
		return nil, issues
	}
	// n8n's own modes, verbatim: Map Each Column Manually sets the value for
	// each column, while Map Automatically looks for incoming data matching
	// the data table's columns. An absent mode is n8n's default, which is
	// manual; only a present and unrecognised one is worth a diagnostic.
	mode, _ := collection["mappingMode"].(string)
	if mode == "" {
		mode = property.MappingManual
	}
	if mode != property.MappingManual && mode != property.MappingAuto {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "columns",
			Reason: fmt.Sprintf("this node mapped its columns with mode %q, which this server does not implement. "+
				"It was imported mapping each column manually instead.", mode),
		})
		mode = property.MappingManual
	}
	values := map[string]any{}
	if raw, ok := collection["value"].(map[string]any); ok {
		for _, key := range sortedKeys(raw) {
			values[key] = fromN8NValue(raw[key])
		}
	} else if collection["value"] != nil {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "columns",
			Reason: "this node carried its mapped column values in a shape this importer does not read. " +
				"The values were dropped: map the columns again before activating.",
		})
	}
	matching := make([]string, 0)
	if raw, ok := collection["matchingColumns"].([]any); ok {
		for _, entry := range raw {
			if name, ok := entry.(string); ok {
				matching = append(matching, name)
			} else {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "columns",
					Reason: "this node matched rows on a column this importer does not read. " +
						"The entry was dropped: check the matching columns before activating.",
				})
			}
		}
	}
	mapping := property.Mapping{Mode: mode, Values: values, MatchingColumns: matching}
	if raw, ok := collection["schema"].([]any); ok {
		for _, entry := range raw {
			if row, ok := entry.(map[string]any); ok {
				mapping.Schema = append(mapping.Schema, property.MapperField{
					ID:               fieldString(row["id"]),
					DisplayName:      fieldString(row["displayName"]),
					Type:             fieldString(row["type"]),
					Required:         fieldFlag(row["required"]),
					CanBeUsedToMatch: fieldFlag(row["canBeUsedToMatch"]),
					DefaultMatch:     fieldFlag(row["defaultMatch"]),
					ReadOnly:         fieldFlag(row["readOnly"]),
				})
			}
		}
	}
	return property.WriteMapping(mapping), issues
}

// fieldString reads a mapper schema field's text.
func fieldString(value any) string {
	text, _ := value.(string)
	return text
}

// fieldFlag reads a mapper schema field's flag.
func fieldFlag(value any) bool {
	fixed, _ := value.(bool)
	return fixed
}

// dataTableFiltersToKilas carries the Conditions panel across. The row paths
// are the node's own — filters.conditions[i].keyName, .condition defaulting
// to eq, and .keyValue — and they differ from the service layer's
// columnName/condition/value, so the rows cross under the node names rather
// than being reshaped. Only the value converts as an expression; the column
// slot is literal-only, and an expression there is refused by name.
func dataTableFiltersToKilas(value any) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	if text, ok := value.(string); ok {
		if carried := fromN8NValue(text); carried != text {
			return carried.(map[string]any), []Unsupported{{
				Severity: SeverityBlocking, Field: "filters",
				Reason: "this node built its conditions from an expression, and column names cannot be expressions. " +
					"Add the conditions explicitly and keep expressions in the values.",
			}}
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "filters",
			Reason: "this node carried its conditions in a shape this importer does not read. " +
				"The conditions were dropped: add them again before activating.",
		})
		return nil, issues
	}
	collection, ok := value.(map[string]any)
	if !ok {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "filters",
			Reason: "this node carried its conditions in a shape this importer does not read. " +
				"The conditions were dropped: add them again before activating.",
		})
		return nil, issues
	}
	entries, _ := collection["conditions"].([]any)
	rows := make([]any, 0, len(entries))
	for index, entry := range entries {
		row, ok := entry.(map[string]any)
		if !ok {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "filters",
				Reason: fmt.Sprintf("this node carried its condition row %d in a shape this importer does not read. "+
					"The row was dropped: check the conditions before activating.", index),
			})
			continue
		}
		carried := map[string]any{}
		// The column slot is literal-only. An expression here would hand the
		// choice of column to the incoming item, so it is named rather than
		// converted — and the marker is kept, so the compiler refuses the
		// node even if the diagnostic is never read.
		if text, ok := row["keyName"].(string); ok && strings.HasPrefix(text, "=") {
			carried["keyName"] = fromN8NValue(row["keyName"])
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "filters",
				Reason: fmt.Sprintf("this node's condition row %d chose its column from an expression, and a column name cannot be one. "+
					"Resolve the column to a literal name and keep the expression in the value.", index),
			})
		} else {
			carried["keyName"] = defaultValue(row["keyName"], "id")
		}
		// An absent condition is n8n's own default, which is equality. Only
		// a condition that is present and unrecognised is worth a
		// diagnostic: reporting the default as lossy fills the list with
		// rows where nothing was lost.
		condition := stringParameter(row, "condition")
		value := row["keyValue"]
		switch condition {
		case "":
			condition = "eq"
		case "isTrue", "isFalse":
			condition, value = "eq", condition == "isTrue"
		}
		if !dataTableConditionOperations[condition] {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "filters",
				Reason: fmt.Sprintf("this node's condition row %d used condition %q, which this server does not implement. "+
					"The row was imported as an equality instead.", index, condition),
			})
			condition = "eq"
		}
		carried["condition"] = condition
		carried["keyValue"] = fromN8NValue(value)
		rows = append(rows, carried)
	}
	return map[string]any{"conditions": rows}, issues
}

// dataTableToolToKilas maps n8n's Data Table Tool onto this server's
// datastore tool, reusing the Data Table translation the two nodes share.
func dataTableToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := dataTableParams(node, true)

	// This server's tool answers an insert that declares nothing to write
	// with a read — the rule that keeps tools built before writes existed
	// reading. An n8n insert tool that maps no column, typically one mapping
	// automatically from the agent's input, would arrive as that read, so it
	// is blocking rather than a silent change of what the tool does.
	if parameters["operation"] == "insert" && nodes.DatastoreToolOperation(parameters) != "insert" {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "columns",
			Reason: "this tool inserts without mapping any column, and this server's data table tool reads rows " +
				"when an insert has nothing to write. Map each column, with $fromAI for what the model supplies, before activating.",
		})
	}

	// A tool that writes has its structure written literally here: only a
	// mapped column's value and a condition's value may be expressions. The
	// operator and match already arrive as literals with their own
	// diagnostics, and a column name or a whole panel as an expression is
	// already blocking; any other slot carried as an expression is blocking
	// too, rather than an import that looks clean and that save refuses.
	if nodes.DatastoreToolOperation(parameters) != "get" {
		issues = append(issues, dataTableToolStructureIssues(parameters, issues)...)
	}

	// n8n has no tool-name parameter at all: the name a model calls is derived
	// from the node's own canvas name. Deriving it the same way is what keeps
	// an imported system prompt that named the tool still naming the same
	// tool.
	parameters["toolName"] = nodes.NormalizeToolName(node.Name)

	description := node.Parameters["toolDescription"]
	if description == nil || description == "" {
		// Required here, and a model given no description cannot know when to
		// call the tool. Filling the gap visibly beats failing compilation
		// with nothing for the author to look at.
		parameters["toolDescription"] = "Calls " + node.Name + "."
	} else {
		parameters["toolDescription"] = fromN8NValue(description)
	}
	return parameters, issues
}

// dataTableToolStructureIssues is one blocking diagnostic for every structure
// slot of a writing tool that is still an expression, except in a field the
// importer has already blocked: that field's own diagnostic already stops the
// tool and says why. Every slot is reported, not the first, because a slot
// behind one the author is already fixing would otherwise surface only when
// save refused it, one refusal at a time — or, behind an already-blocked
// field, not in the import at all.
func dataTableToolStructureIssues(parameters map[string]any, issues []Unsupported) []Unsupported {
	blocked := map[string]bool{}
	for _, issue := range issues {
		if issue.Severity == SeverityBlocking {
			blocked[issue.Field] = true
		}
	}
	reported := make([]Unsupported, 0)
	for _, path := range nodes.DatastoreToolStructureExpressions(parameters) {
		field := path
		if end := strings.IndexAny(path, ".["); end >= 0 {
			field = path[:end]
		}
		if blocked[field] {
			continue
		}
		reported = append(reported, Unsupported{
			Severity: SeverityBlocking, Field: field,
			Reason: fmt.Sprintf("this tool writes, and its %s is an expression. This server's data table tool takes "+
				"the structure of a write literally, with expressions only in a mapped column's value or a condition's value: "+
				"write it as a fixed value before activating.", path),
		})
	}
	return reported
}

// dataTableToN8N writes a datastore node back out as n8n's Data Table node.
// Operations translate back to n8n's names — delete to deleteRows, the
// branches to rowExists and rowNotExists, rename to update and deleteTable
// to delete — and the filter rows go back under the node's own
// keyName/condition/keyValue paths.
func dataTableToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return dataTableToN8NParams(node, false)
}

// dataTableToN8NParams writes either datastore flavour back, with the tool
// carrying the description n8n's tool node owns.
func dataTableToN8NParams(node workflow.Node, tool bool) (map[string]any, []Lossy) {
	lossy := make([]Lossy, 0)
	parameters := map[string]any{}

	resource := defaultString(stringParameter(node.Parameters, "resource"), "row")
	if resource != "row" && resource != "table" {
		resource = "row"
	}
	parameters["resource"] = resource
	operation := stringParameter(node.Parameters, "operation")
	if tool && resource == "row" {
		// The tool leaves as what it does here, which is not always what it
		// stores: one naming no operation, or an insert with nothing to
		// write, reads — and n8n would run either as an insert.
		operation = nodes.DatastoreToolOperation(node.Parameters)
	}
	if resource == "row" {
		// An operation n8n has no equivalent for — Increment is the one
		// today — leaves as an insert, which changes what the workflow
		// does rather than what it looks like. It is reported as blocking:
		// a counter exported as an append must be replaced, not run.
		if _, known := datastoreRowOperationsToN8N[operation]; operation != "" && !known {
			lossy = append(lossy, Lossy{
				Severity: SeverityBlocking, Field: "operation",
				Reason: fmt.Sprintf("KilasFlow's %s has no n8n Data Table equivalent and was exported as insert: "+
					"replace the node before importing into n8n", operation),
			})
		}
		operation = defaultString(datastoreRowOperationsToN8N[operation], "insert")
	} else {
		operation = defaultString(datastoreTableOperationsToN8N[operation], "create")
	}
	parameters["operation"] = operation

	if locator, ok := property.ReadLocator(node.Parameters["dataTableId"]); ok {
		exported := map[string]any{
			property.LocatorSentinel: true,
			"mode":                   defaultString(locator.Mode, "list"),
			"value":                  toN8NValue(locator.Value),
		}
		if locator.CachedResultName != "" {
			exported["cachedResultName"] = locator.CachedResultName
		}
		parameters["dataTableId"] = exported
		// A KilasFlow table id names a row in this server's catalogue and
		// means nothing in an n8n instance, so it is named as lost rather
		// than emitted as a reference that resolves nowhere — in the same
		// terms the exporter names a credential reference.
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "dataTableId",
			Reason: "data table references are KilasFlow identifiers and were not exported; " +
				"reattach the data table in n8n before running the workflow",
		})
	}
	if name := node.Parameters["name"]; name != nil && name != "" {
		field := "tableName"
		if operation == "update" {
			field = "newName"
		}
		parameters[field] = toN8NValue(name)
	}
	if mapping, ok := property.ReadMapping(node.Parameters["columns"]); ok {
		values := make(map[string]any, len(mapping.Values))
		for _, key := range sortedKeys(mapping.Values) {
			values[key] = toN8NValue(mapping.Values[key])
		}
		exported := property.WriteMapping(property.Mapping{
			Mode: mapping.Mode, Values: values,
			MatchingColumns: mapping.MatchingColumns, Schema: mapping.Schema,
		})
		parameters["columns"] = exported
	} else if columns, present := node.Parameters["columns"]; present && columns != nil {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "columns",
			Reason: "this node carried its column mapping in a shape n8n does not read. " +
				"It was not exported; map the columns again in n8n",
		})
	}
	// n8n's Data table node is flat: one list of conditions under one Any
	// or All. A KilasFlow filter with condition groups leaves as that flat
	// list when it has an exact flat equivalent — every group joining the
	// way its parent does, or holding one condition — and otherwise keeps
	// its top-level conditions with a blocking diagnostic, because n8n
	// would then read or write other rows than this node does.
	flatMatch := ""
	exportFilters := node.Parameters["filters"]
	if datastoreHasFilterGroups(node.Parameters["filterGroups"]) {
		filter, err := nodes.DatastoreParametersFilter(node.Parameters)
		flat, flattens := filter.Flatten()
		switch {
		case err != nil:
			lossy = append(lossy, Lossy{
				Severity: SeverityBlocking, Field: "filterGroups",
				Reason: "this node carried condition groups this exporter cannot read (" + err.Error() + "). " +
					"They were not exported: n8n would match other rows than this node does, so rebuild the conditions in n8n",
			})
		case flattens && flat != nil:
			rows := make([]any, 0, len(flat.Conditions))
			for _, condition := range flat.Conditions {
				rows = append(rows, map[string]any{
					"keyName": condition.Column, "condition": defaultString(string(condition.Condition), "eq"), "keyValue": condition.Value,
				})
			}
			exportFilters = map[string]any{"conditions": rows}
			flatMatch = "any"
			if flat.Type == "and" {
				flatMatch = "all"
			}
		default:
			lossy = append(lossy, Lossy{
				Severity: SeverityBlocking, Field: "filterGroups",
				Reason: "this node's condition groups mix any and all, which n8n's Data table node cannot express: it takes one flat list of conditions. " +
					"Only the top-level conditions were exported, so n8n would match other rows than this node does; rebuild the conditions in n8n before running it",
			})
		}
	}
	if filters, ok := exportFilters.(map[string]any); ok {
		entries, _ := filters["conditions"].([]any)
		rows := make([]any, 0, len(entries))
		for _, entry := range entries {
			row, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, map[string]any{
				"keyName":   toN8NValue(row["keyName"]),
				"condition": defaultString(stringParameter(row, "condition"), "eq"),
				"keyValue":  toN8NValue(row["keyValue"]),
			})
		}
		parameters["filters"] = map[string]any{"conditions": rows}
	} else if filters, present := node.Parameters["filters"]; present && filters != nil {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "filters",
			Reason: "this node carried its conditions in a shape n8n does not read. " +
				"It was not exported; add the conditions again in n8n",
		})
	}
	if flatMatch == "" {
		flatMatch = stringParameter(node.Parameters, "match")
	}
	if named, known := map[string]string{"any": "anyCondition", "all": "allConditions"}[flatMatch]; known {
		parameters["matchType"] = named
	} else if flatMatch != "" {
		parameters["matchType"] = flatMatch
	}
	if value, present := node.Parameters["returnAll"]; present {
		parameters["returnAll"] = value
	}
	if value, present := node.Parameters["limitPerInputRow"]; present {
		parameters["limit"] = toN8NValue(value)
	}
	// n8n orders by one column, so a second key is named: which rows a limited
	// read returns depends on it.
	if orderBy, ok := node.Parameters["orderBy"].(map[string]any); ok {
		keys, _ := orderBy["values"].([]any)
		for index, entry := range keys {
			key, _ := entry.(map[string]any)
			if index > 0 {
				lossy = append(lossy, Lossy{
					Severity: SeverityLossy, Field: "orderBy",
					Reason: "this node orders its rows by more than one column and n8n's Data table node by one; only the first was exported",
				})
				break
			}
			parameters["orderBy"], parameters["orderByColumn"] = true, toN8NValue(key["keyName"])
			parameters["orderByDirection"] = strings.ToUpper(defaultString(stringParameter(key, "direction"), "asc"))
		}
	}
	if tool {
		parameters["toolDescription"] = toN8NValue(node.Parameters["toolDescription"])
		// The name the model calls is the node's canvas name in n8n and a
		// parameter here, so a tool renamed away from its node name cannot
		// be expressed.
		if name := stringParameter(node.Parameters, "toolName"); name != "" && name != nodes.NormalizeToolName(node.Name) {
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "toolName",
				Reason: fmt.Sprintf(
					"the model called this tool %q. n8n derives a tool's name from the node's own name, "+
						"so after export it is called %q; rename the node to keep the old name.", name, nodes.NormalizeToolName(node.Name)),
			})
		}
	}
	return parameters, lossy
}

// datastoreHasFilterGroups reports whether a datastore node's Condition
// Groups panel holds anything, so a node with an empty panel exports as it
// always has. Anything that is not an empty panel counts, an unreadable one
// included: the exporter is to say what it cannot carry, not to skip it.
func datastoreHasFilterGroups(value any) bool {
	if value == nil {
		return false
	}
	panel, ok := value.(map[string]any)
	if !ok {
		return true
	}
	if panel["groups"] == nil {
		return false
	}
	groups, isList := panel["groups"].([]any)
	return !isList || len(groups) > 0
}

// dataTableToolToN8N writes the datastore tool back as n8n's Data Table Tool.
func dataTableToolToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return dataTableToN8NParams(node, true)
}

// --- The email pair ----------------------------------------------------------

// emailSendToKilas carries n8n's Send Email parameters across. Every key is
// the same on both sides — v1's top-level ccEmail, bccEmail and attachments
// and v2's options members are all spellings the target node reads — so for a
// send the one thing to report is n8n's attribution footer, which this server
// will not append to anybody's mail. A send and wait is Gmail's, under the same
// keys, and does carry the footer: it is this server's own line there.
func emailSendToKilas(node Node) (map[string]any, []Unsupported) {
	converted, _ := packToKilas(node)
	options, _ := node.Parameters["options"].(map[string]any)
	if stringParameter(node.Parameters, "operation") == "sendAndWait" {
		issues := sendAndWaitToKilas("Send Email", true, node, converted)
		carried := map[string]any{}
		for _, key := range sortedKeys(options) {
			switch {
			case options[key] == nil:
			case gmailSendAndWaitOptions[key] || key == "allowUnauthorizedCerts":
				carried[key] = deepFromN8NValue(options[key])
			default:
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options." + key,
					Reason: fmt.Sprintf("the n8n send-and-wait option %q has no equivalent in this server's Send Email node and was not carried", key),
				})
			}
		}
		converted["options"] = carried
		return converted, issues
	}
	// Version 1 sends whatever bodies it has, version 2.0 text when it does not
	// say, and the later ones HTML, which is this node's own default.
	if _, chosen := node.Parameters["emailFormat"]; !chosen && node.TypeVersion <= 2 {
		html := node.TypeVersion < 2 && stringParameter(node.Parameters, "html") != ""
		switch {
		case html && stringParameter(node.Parameters, "text") != "":
			converted["emailFormat"] = "both"
		case !html:
			converted["emailFormat"] = "text"
		}
	}
	if len(options) > 0 {
		converted["options"] = deepFromN8NValue(options)
	}
	issues := make([]Unsupported, 0)
	if value, present := options["appendAttribution"]; present && value != false {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options.appendAttribution",
			Reason: "this node appended n8n's own attribution footer to the mail it sent. " +
				"This server sends the body as written and appends nothing.",
		})
	}
	return converted, issues
}

// refuseUnsupportedEmailSend refuses a Send Email node that works on something
// other than mail, or whose operation is only known when it runs. An operation
// the node does not have is unknownOperation's.
func refuseUnsupportedEmailSend(node Node) string {
	if resource, _ := chatSelector(node, "resource", "email"); resource != "email" {
		return "this Send Email node's resource is not email, and KilasFlow's Send Email node sends mail and nothing else" + chatOpsRefusalTail
	}
	if _, expression := chatSelector(node, "operation", ""); expression {
		return "this Send Email node picks its operation with an expression, and KilasFlow's Send Email node runs the one its author chose" + chatOpsRefusalTail
	}
	return ""
}

// emailSendToN8N writes them back; the keys round-trip as themselves.
func emailSendToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, issues := packToN8N(node)
	for _, collection := range []string{"options", "approvalOptions"} {
		if nested, present := parameters[collection]; present {
			parameters[collection] = deepToN8NValue(nested)
		}
	}
	if stringParameter(node.Parameters, "operation") != "sendAndWait" {
		return parameters, issues
	}
	if _, present := parameters["formFields"]; present {
		values := formFieldsToN8N(node.Parameters["formFields"])
		gmailWriteFieldNames(node.Parameters["formFields"], values)
		parameters["formFields"] = map[string]any{"values": values}
	}
	if value, present := parameters["jsonOutput"]; present {
		parameters["jsonOutput"] = jsonFormFilesToN8N(value)
	}
	return parameters, append(issues, multipleChoiceLossy(node, "Send Email", emailSendFieldNameVersion)...)
}

// emailReadImapToKilas carries the IMAP trigger across. mailbox, action,
// format and pollTimes are n8n's own keys and cross unchanged; the parts of
// the surface this server's trigger does not implement are reported rather
// than silently changed.
func emailReadImapToKilas(node Node) (map[string]any, []Unsupported) {
	converted, _ := packToKilas(node)
	issues := make([]Unsupported, 0)
	if converted == nil {
		converted = map[string]any{}
	}
	switch format := stringParameter(node.Parameters, "format"); format {
	case "resolved":
		// n8n's resolved format resolves the whole mail into items with
		// attachments as binary; this server's poll framework has no binary
		// store, so the trigger answers in its simple shape instead.
		converted["format"] = "simple"
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "format",
			Reason: "this trigger's resolved format resolves attachments into binary data, which this server's " +
				"polling framework does not store; it emits the simple shape instead (headers, text and HTML)",
		})
	case "raw", "simple", "":
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "format",
			Reason: fmt.Sprintf("format %q is not one this trigger reads; it emits the simple shape", format),
		})
	}
	if options, _ := node.Parameters["options"].(map[string]any); options != nil {
		if value, present := options["customEmailConfig"]; present && value != nil && value != "" && value != `["UNSEEN"]` {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.customEmailConfig",
				Reason: "this trigger's custom IMAP search rules were not carried: it watches for every message " +
					"above its UID watermark instead. Rebuild the filter around the workflow if the rules mattered",
			})
		}
		if value, _ := options["trackLastMessageId"].(bool); !value {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.trackLastMessageId",
				Reason: "this trigger was set to fetch every matching mail on every poll; the leased cursor's UID " +
					"watermark is always on here, so each mail is emitted once",
			})
		}
	}
	if value, _ := node.Parameters["downloadAttachments"].(bool); value {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "downloadAttachments",
			Reason: "this trigger downloaded attachments as binary data, which this server's polling framework does " +
				"not store; only the headers and the text and HTML bodies are emitted",
		})
	}
	return converted, issues
}

// emailReadImapToN8N writes the trigger back; the keys round-trip as
// themselves.
func emailReadImapToN8N(node workflow.Node) (map[string]any, []Lossy) {
	return packToN8N(node)
}

// --- The RSS pair ------------------------------------------------------------

// rssFeedReadToKilas carries n8n's RSS Read across. url and options cross as
// themselves; the one member with no equivalent here is ignoreSSL, because
// this server's outbound policy checks certificates on every request and an
// import that silently dropped the flag would claim a connection shape the
// policy never allows.
func rssFeedReadToKilas(node Node) (map[string]any, []Unsupported) {
	converted, _ := packToKilas(node)
	if converted == nil {
		converted = map[string]any{}
	}
	converted["entryText"] = "feed"
	issues := make([]Unsupported, 0)
	if options, _ := node.Parameters["options"].(map[string]any); options != nil {
		if value, _ := options["ignoreSSL"].(bool); value {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.ignoreSSL",
				Reason: "this node ignored the feed server's certificate, which this server's outbound policy never " +
					"does: every request checks certificates. The feed is read only over a connection the policy trusts",
			})
		}
	}
	return converted, issues
}

// rssFeedReadToolToKilas is the tool form's import. A model reads the feed as it
// is: every entry's texts twice, with tags and without, only cost tokens.
func rssFeedReadToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: rssFeedReadToKilas})(node)
	delete(parameters, "entryText")
	return parameters, issues
}

// rssFeedReadToN8N writes the read node and its trigger back; the keys
// round-trip, but for the one that says where an entry's texts go.
func rssFeedReadToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, issues := packToN8N(node)
	delete(parameters, "entryText")
	return parameters, issues
}

// rssFeedReadTriggerToKilas carries the trigger across; feedUrl and pollTimes
// cross as themselves, and the read node's ignoreSSL note applies here too.
//
// An export leaves out a value that is the default, and n8n's trigger starts
// on n8n's own feed. The node here starts empty, so the address is written out.
func rssFeedReadTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	converted, _ := packToKilas(node)
	if converted == nil {
		converted = map[string]any{}
	}
	if _, named := converted["feedUrl"]; !named {
		converted["feedUrl"] = "https://blog.n8n.io/rss/"
	}
	converted["entryText"] = "feed"
	issues := make([]Unsupported, 0)
	if options, _ := node.Parameters["options"].(map[string]any); options != nil {
		if value, _ := options["ignoreSSL"].(bool); value {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.ignoreSSL",
				Reason: "this trigger ignored the feed server's certificate, which this server's outbound policy " +
					"never does: every poll checks certificates",
			})
		}
	}
	return converted, issues
}

// --- The provider app nodes and the root chains (PR #36 follow-up) ----------
//
// The nodes landed in PR #36 under n8n's own parameter keys — modelId, the
// messages fixed collection, options on the app nodes; the attributes,
// categories and mode selectors on the chains — so these translators are
// mostly renames between the two spellings of the same shape, plus the
// refusals for the operations this server does not run.

// geminiAppToKilas maps n8n's Google Gemini node, which stores its rows under
// `values` too and spells the assistant role `model`.
func geminiAppToKilas(node Node) (map[string]any, []Unsupported) {
	converted, issues := appModelToKilas(node, true)
	if node.Parameters["modelId"] == nil && node.TypeVersion >= 1.2 {
		converted["modelId"] = modelLocator(nil, geminiAppModelFrom12)
	}
	// The steps after it read the answer where n8n's node puts it.
	converted[nodes.AppAnswerKey] = nodes.AppAnswerParts
	if node.Parameters["simplify"] == false {
		converted[nodes.AppAnswerKey] = nodes.AppAnswerCandidates
	}
	options, _ := node.Parameters["options"].(map[string]any)
	messages, _ := converted["messages"].(map[string]any)
	if rows, _ := messages["messageValues"].([]any); len(rows) > 0 && !blankSetting(options["systemMessage"]) {
		messages["messageValues"] = append([]any{map[string]any{"role": "system", "content": fromN8NValue(options["systemMessage"])}}, rows...)
	}
	if issue := geminiThinkingToKilas(options["thinkingBudget"], converted); issue != nil {
		issues = append(issues, *issue)
	}
	return converted, issues
}

// geminiAppModelFrom12 is the model n8n's Gemini node has chosen from version
// 1.2 on, and leaves out of the file.
const geminiAppModelFrom12 = "models/gemini-3-flash-preview"

// geminiThinkingBudgets are the tokens that Google says a Gemini 2.5 model may
// think for at each reasoning effort.
var geminiThinkingBudgets = map[string]float64{"none": 0, "low": 1024, "medium": 8192, "high": 24576}

// geminiThinkingToKilas writes a thinking budget as the reasoning effort that
// Google's OpenAI-compatible endpoint has in its place.
func geminiThinkingToKilas(budget any, converted map[string]any) *Unsupported {
	tokens, isNumber := budget.(float64)
	if budget == nil || tokens < 0 {
		// The model decides, as it does by itself.
		return nil
	}
	if !isNumber {
		return &Unsupported{Severity: SeverityDropped, Field: "options.thinkingBudget",
			Reason: "this step read its thinking budget from an expression, which is not carried; set Reasoning effort if the model should think more or less"}
	}
	effort := "high"
	switch {
	case tokens == 0:
		effort = "none"
	case tokens <= geminiThinkingBudgets["low"]:
		effort = "low"
	case tokens <= geminiThinkingBudgets["medium"]:
		effort = "medium"
	}
	options, _ := converted["options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
		converted["options"] = options
	}
	options[nodes.ModelOptionReasoningEffort] = effort
	if tokens == geminiThinkingBudgets[effort] {
		return nil
	}
	return &Unsupported{Severity: SeverityLossy, Field: "options.thinkingBudget",
		Reason: fmt.Sprintf("this step gave the model %v tokens to think; here that is the reasoning effort %q, the nearest that Google's OpenAI-compatible endpoint has", tokens, effort)}
}

// appOptionMaxToolsIterations is the OpenAI node's bound on its tool loop,
// under the same key on both sides.
const appOptionMaxToolsIterations = "maxToolsIterations"

// appModelOptions maps n8n's OpenAI-family option keys onto this server's
// own spellings. Everything carried is renamed; everything dropped is named.
var appModelOptions = map[string]string{
	"frequency_penalty":         "frequencyPenalty",
	"presence_penalty":          "presencePenalty",
	"temperature":               "temperature",
	"maxTokens":                 "maxTokens",
	"topP":                      "topP",
	"timeout":                   "timeout",
	"reasoning_effort":          "reasoningEffort",
	appOptionMaxToolsIterations: appOptionMaxToolsIterations,
}

// geminiModelOptions is the same for n8n's Gemini node, which has names of its
// own. It takes no tools here, so the bound on them is not one of these.
var geminiModelOptions = map[string]string{
	"frequencyPenalty": "frequencyPenalty",
	"presencePenalty":  "presencePenalty",
	"temperature":      "temperature",
	"maxOutputTokens":  "maxTokens",
	"topP":             "topP",
}

func appModelToKilas(node Node, gemini bool) (map[string]any, []Unsupported) {
	converted := map[string]any{}
	issues := make([]Unsupported, 0)
	for _, key := range []string{"resource", "operation", "modelId", "jsonOutput", "text", "language", "baseUrl"} {
		if value, present := node.Parameters[key]; present {
			converted[key] = fromN8NValue(value)
		}
	}
	// The message rows: n8n stores them under `values`, this server's own
	// form under `messageValues`; and Gemini's assistant role is `model`.
	if messages, present := node.Parameters["messages"]; present {
		if collection, isCollection := messages.(map[string]any); isCollection {
			rewritten := map[string]any{}
			for name, rows := range collection {
				if name == "values" || name == "messageValues" {
					name = "messageValues"
				}
				rewritten[name] = appMessageRowsToKilas(rows, gemini)
			}
			converted["messages"] = rewritten
		} else {
			converted["messages"] = fromN8NValue(messages)
		}
	}
	// The binary field: n8n's name is binaryPropertyName on both resources
	// that read one; the target node spells it binaryInput.
	for _, key := range []string{"binaryPropertyName", "binaryInput"} {
		if value, present := node.Parameters[key]; present {
			converted["binaryInput"] = fromN8NValue(value)
		}
	}
	options, _ := node.Parameters["options"].(map[string]any)
	known := appModelOptions
	if gemini {
		known = geminiModelOptions
	}
	carried, left := map[string]any{}, map[string]bool{}
	for key, value := range options {
		switch kilasKey, maps := known[key]; {
		case value == nil || appOptionSaysNothing(node, key, value, gemini):
		case maps:
			carried[kilasKey] = fromN8NValue(value)
		default:
			left[key] = true
		}
	}
	if len(carried) > 0 {
		converted["options"] = carried
	}
	return converted, append(issues, droppedOptions(left, "the model call")...)
}

// appOptionSaysNothing reports an option that is read elsewhere, or that asks
// for what happens anyway.
func appOptionSaysNothing(node Node, key string, value any, gemini bool) bool {
	if gemini {
		switch key {
		case "systemMessage", "thinkingBudget", "includeMergedResponse", appOptionMaxToolsIterations:
			return true
		case "candidateCount":
			return value == 1.0
		case "codeExecution":
			return value == false
		}
		return false
	}
	switch key {
	case "language":
		return stringParameter(node.Parameters, "resource") == "audio"
	case "detail":
		return value == "auto"
	case "n":
		return value == 1.0
	}
	return false
}

// appMessageRowsToKilas renames the assistant role on Gemini rows and carries
// the rest as themselves.
func appMessageRowsToKilas(rows any, gemini bool) any {
	list, isList := rows.([]any)
	if !isList {
		return fromN8NValue(rows)
	}
	out := make([]any, 0, len(list))
	// The editor leaves an empty row behind easily, and it says nothing. It
	// refused the whole step here. A step with empty rows alone keeps them, so
	// that it is refused by its own name.
	said := slices.ContainsFunc(list, func(entry any) bool { return !saysNothing(entry) })
	for _, entry := range list {
		if said && saysNothing(entry) {
			continue
		}
		row, isMap := entry.(map[string]any)
		if !isMap {
			out = append(out, fromN8NValue(entry))
			continue
		}
		copied := map[string]any{}
		for key, value := range row {
			copied[key] = fromN8NValue(value)
		}
		if gemini && copied["role"] == "model" {
			copied["role"] = "assistant"
		}
		out = append(out, copied)
	}
	return out
}

// saysNothing reports a message row without content.
func saysNothing(entry any) bool {
	row, isMap := entry.(map[string]any)
	return isMap && strings.TrimSpace(textOf(row["content"])) == ""
}

// appModelToN8N writes the app node back in n8n's spelling: the rows return
// to `values`, the binary field to `binaryPropertyName`, the penalties to
// snake case.
func appModelToN8N(node workflow.Node, gemini bool) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	for _, key := range []string{"resource", "operation", "modelId", "jsonOutput", "text", "language"} {
		if value, present := node.Parameters[key]; present {
			parameters[key] = toN8NValue(value)
		}
	}
	// n8n keeps the address in the credential.
	var lossy []Lossy
	own := "https://api.openai.com/v1"
	if gemini {
		own = geminiEmbeddingsBaseURL
	}
	if base := strings.TrimRight(stringParameter(node.Parameters, "baseUrl"), "/"); base != "" && base != own {
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: "baseUrl",
			Reason: fmt.Sprintf("this node calls %s; n8n takes the address from the credential, so set it there", shownText(base)),
		})
	}
	if messages, present := node.Parameters["messages"]; present {
		if collection, isCollection := messages.(map[string]any); isCollection {
			rewritten := map[string]any{}
			for name, rows := range collection {
				if name == "messageValues" || name == "values" {
					name = "values"
				}
				rewritten[name] = appMessageRowsToN8N(rows, gemini)
			}
			parameters["messages"] = rewritten
		} else {
			parameters["messages"] = toN8NValue(messages)
		}
	}
	if value, present := node.Parameters["binaryInput"]; present {
		parameters["binaryPropertyName"] = toN8NValue(value)
	}
	options, _ := node.Parameters["options"].(map[string]any)
	if options != nil {
		known := appModelOptions
		if gemini {
			known = geminiModelOptions
		}
		carried := map[string]any{}
		for n8nKey, kilasKey := range known {
			if value, present := options[kilasKey]; present && value != nil {
				carried[n8nKey] = toN8NValue(value)
			}
		}
		if len(carried) > 0 {
			parameters["options"] = carried
		}
	}
	return parameters, lossy
}

func appMessageRowsToN8N(rows any, gemini bool) any {
	list, isList := rows.([]any)
	if !isList {
		return toN8NValue(rows)
	}
	out := make([]any, 0, len(list))
	for _, entry := range list {
		row, isMap := entry.(map[string]any)
		if !isMap {
			out = append(out, toN8NValue(entry))
			continue
		}
		copied := map[string]any{}
		for key, value := range row {
			copied[key] = toN8NValue(value)
		}
		if gemini && copied["role"] == "assistant" {
			copied["role"] = "model"
		}
		out = append(out, copied)
	}
	return out
}

func openAiAppToN8N(node workflow.Node) (map[string]any, []Lossy) {
	node = openAiNativeOperation(node)
	if parameters, lossy, handled := openAiMediaToN8N(node); handled {
		return parameters, lossy
	}
	parameters, lossy := appModelToN8N(node, false)
	if value := node.Parameters["imageUrls"]; strings.EqualFold(textOf(node.Parameters["resource"]), "image") {
		// Written out: what n8n reads in a file that does not say is the address.
		parameters["inputType"] = "base64"
		if value != nil && value != "" {
			parameters["inputType"], parameters["imageUrls"] = "url", toN8NValue(value)
		}
	}
	if node.Parameters[nodes.AppAnswerKey] == nodes.AppAnswerChoices {
		parameters["simplify"] = false
	}
	switch answer := node.Parameters[nodes.AppAnswerKey]; answer {
	case nodes.AppAnswerOutput, nodes.AppAnswerEntries:
		lossy = append(lossy, Lossy{Severity: SeverityLossy, Field: nodes.AppAnswerKey,
			Reason: fmt.Sprintf("the steps after this one read its answer where version 2 of n8n's node has it (answerAs is %v), and the step is written for version %v: "+
				"let them read $json.message.content, or $json.content after Analyze image", answer, openAiExportVersion)})
	}
	return parameters, lossy
}

func geminiAppToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := appModelToN8N(node, true)
	options, _ := parameters["options"].(map[string]any)
	if options == nil {
		options = map[string]any{}
	}
	own, _ := node.Parameters["options"].(map[string]any)
	if budget, known := geminiThinkingBudgets[textOf(own[nodes.ModelOptionReasoningEffort])]; known {
		options["thinkingBudget"] = budget
	}
	// n8n's messages have no system role: what the system says is an option.
	if messages, _ := parameters["messages"].(map[string]any); messages != nil {
		rows, _ := messages["values"].([]any)
		said, kept := make([]string, 0, 1), make([]any, 0, len(rows))
		for _, entry := range rows {
			if row, _ := entry.(map[string]any); row["role"] == "system" {
				said = append(said, textOf(row["content"]))
				continue
			}
			kept = append(kept, entry)
		}
		if len(said) > 0 {
			messages["values"], options["systemMessage"] = kept, joinedTexts(said)
		}
	}
	switch answer := node.Parameters[nodes.AppAnswerKey]; answer {
	case nodes.AppAnswerParts, nodes.AppAnswerCandidates:
		options["includeMergedResponse"] = true
		if answer == nodes.AppAnswerCandidates {
			parameters["simplify"] = false
		}
	}
	if len(options) > 0 {
		parameters["options"] = options
	}
	return parameters, lossy
}

// joinedTexts joins n8n texts with an empty line between them. One that is an
// expression makes the whole one.
func joinedTexts(texts []string) string {
	expressed := slices.ContainsFunc(texts, func(text string) bool { return strings.HasPrefix(text, "=") })
	parts := make([]string, len(texts))
	for index, text := range texts {
		parts[index] = strings.TrimPrefix(text, "=")
	}
	joined := strings.Join(parts, "\n\n")
	if expressed {
		return "=" + joined
	}
	return joined
}

// refuseUnsupportedOpenAiOperation names the resource/operation pairs this
// server's app node does not run. An unset operation is read as the default
// n8n gives its resource and version (openAiResourceOperation).
func refuseUnsupportedOpenAiOperation(node Node) string {
	resource, operation := openAiResourceOperation(node)
	switch resource + "/" + operation {
	case "text/message", "image/analyze", "image/generate", "audio/transcribe", "audio/translate", "audio/generate":
		return ""
	case "text/response":
		return refuseOpenAiResponse(node)
	}
	if resource == "assistant" || resource == "thread" {
		// Not a gap here but a service that no longer exists: OpenAI shut the
		// Assistants API (assistants, threads, runs) down on August 26, 2026,
		// so the step fails in n8n too. The report says what replaces it
		// rather than pointing at an HTTP Request that would call a dead
		// endpoint.
		return fmt.Sprintf(
			"the n8n OpenAI node's %s/%s operation calls OpenAI's Assistants API, which OpenAI shut down on August 26, 2026, "+
				"so this step no longer runs anywhere. Rebuild it as an AI Agent with an OpenAI Chat Model: "+
				"put the assistant's instructions in the agent's system message, its file search in a vector store tool, "+
				"and its conversation in a chat memory",
			resource, operation)
	}
	return fmt.Sprintf(
		"the n8n OpenAI node's %s/%s operation has no equivalent on this server's OpenAI node. "+
			"It messages a model (text/message), reads or draws an image (image/analyze, image/generate), and "+
			"transcribes, translates or speaks audio (audio/transcribe, audio/translate, audio/generate); "+
			"rebuild the step around one of those or an HTTP Request before activating",
		resource, operation)
}

// refuseUnsupportedGeminiOperation keeps the Gemini node on the one operation
// its target runs, and refuses the built-in tools: search grounding and code
// execution change what the model answers, which a plain completion through
// the OpenAI-compatible endpoint cannot stand in for.
func refuseUnsupportedGeminiOperation(node Node) string {
	resource := strings.ToLower(stringParameter(node.Parameters, "resource"))
	if resource == "" {
		resource = "text"
	}
	if resource != "text" {
		return fmt.Sprintf(
			"the n8n Google Gemini node's %s resource has no equivalent on this server's Gemini node, which runs "+
				"the chat message only; rebuild the step around the message operation or an HTTP Request before activating", resource)
	}
	tools, _ := node.Parameters["builtInTools"].(map[string]any)
	options, _ := node.Parameters["options"].(map[string]any)
	// Version 1 had code execution among its options.
	if geminiToolsEnabled(tools) || node.TypeVersion < 1.1 && options["codeExecution"] == true {
		return "this Gemini node switched on built-in tools (Google Search, Maps, URL context, file search or code " +
			"execution), which this server's Gemini node does not implement: its completion runs without them and would " +
			"answer differently. Rebuild the step around an HTTP Request or a model with its own tools before activating"
	}
	return ""
}

// geminiToolsEnabled reports whether the builtInTools collection holds a tool.
// One without settings is on: n8n gives the model each that is there, and a
// switch only when it is not off.
func geminiToolsEnabled(tools map[string]any) bool {
	for _, value := range tools {
		if value != nil && value != false {
			return true
		}
	}
	return false
}

// fixedCollectionUnder renames one fixed collection's row list: n8n stores
// the rows under the group the node declared (attributes, categories), this
// server's forms under `values`.
func fixedCollectionUnder(value any, from, to string, row func(map[string]any) map[string]any) any {
	collection, isCollection := value.(map[string]any)
	if !isCollection {
		return fromN8NValue(value)
	}
	rewritten := map[string]any{}
	for name, rows := range collection {
		if name == from {
			name = to
		}
		if list, isList := rows.([]any); isList && row != nil {
			out := make([]any, 0, len(list))
			for _, entry := range list {
				if entryMap, isMap := entry.(map[string]any); isMap {
					out = append(out, row(entryMap))
					continue
				}
				out = append(out, fromN8NValue(entry))
			}
			rewritten[name] = out
			continue
		}
		rewritten[name] = fromN8NValue(rows)
	}
	return rewritten
}

// informationExtractorToKilas renames the attribute rows' list and keeps the
// shape the target node reads; an example or a schema crosses as it is.
func informationExtractorToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	converted := map[string]any{}
	for _, key := range []string{"text"} {
		if value, present := node.Parameters[key]; present {
			converted[key] = fromN8NValue(value)
		}
	}
	switch mode := stringParameter(node.Parameters, "schemaType"); mode {
	case "", "fromAttributes":
	case "fromJson", "manual":
		shape, reported := extractorShapeToKilas(node, mode)
		issues = append(issues, reported...)
		maps.Copy(converted, shape)
	default:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "schemaType",
			Reason: fmt.Sprintf("this extractor took its attributes from %s, which this server does not implement: add the attributes on "+
				"the node before activating", shownText(mode)),
		})
	}
	// n8n does not read the list while another source is chosen.
	if attributes, present := node.Parameters["attributes"]; present && extractorReadsAttributes(node) {
		converted["attributes"] = fixedCollectionUnder(attributes, "attributes", "values", func(row map[string]any) map[string]any {
			copied := map[string]any{}
			for key, value := range row {
				copied[key] = fromN8NValue(value)
			}
			// n8n leaves a switch that is off out of the file, so an attribute
			// that says nothing is an optional one.
			copied["required"] = copied["required"] == true
			return copied
		})
	}
	if options, present := node.Parameters["options"]; present {
		converted["options"] = fromN8NValue(options)
	}
	return converted, issues
}

// extractorReadsAttributes reports an extractor that takes what it extracts
// from its attribute list, n8n's default.
func extractorReadsAttributes(node Node) bool {
	mode := stringParameter(node.Parameters, "schemaType")
	return mode == "" || mode == "fromAttributes"
}

// informationExtractorToN8N writes the extractor back in n8n's spelling.
func informationExtractorToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := map[string]any{}, []Lossy(nil)
	source := stringParameter(node.Parameters, "schemaType")
	fromList := source != nodes.ExtractorFromExample && source != nodes.ExtractorFromSchema
	if !fromList {
		parameters, lossy = extractorShapeToN8N(node, source)
	}
	if value, present := node.Parameters["text"]; present {
		parameters["text"] = toN8NValue(value)
	}
	if attributes, present := node.Parameters["attributes"]; present && fromList {
		renamed := fixedCollectionToN8N(attributes, "values", "attributes")
		held, _ := renamed.(map[string]any)
		rows, _ := held["attributes"].([]any)
		for index, entry := range rows {
			// An attribute that does not say is required here and optional in
			// n8n. The row is still the workflow's own.
			if row, isRow := entry.(map[string]any); isRow && row["required"] != false {
				rows[index] = withSetting(row, "required", true, true)
			}
		}
		parameters["attributes"] = renamed
	}
	if options, present := node.Parameters["options"]; present {
		parameters["options"] = toN8NValue(options)
	}
	return parameters, lossy
}

// fixedCollectionToN8N is the export half of fixedCollectionUnder.
func fixedCollectionToN8N(value any, from, to string) any {
	collection, isCollection := value.(map[string]any)
	if !isCollection {
		return toN8NValue(value)
	}
	rewritten := map[string]any{}
	for name, rows := range collection {
		if name == from {
			name = to
		}
		if list, isList := rows.([]any); isList {
			out := make([]any, 0, len(list))
			for _, entry := range list {
				out = append(out, toN8NValue(entry))
			}
			rewritten[name] = out
			continue
		}
		rewritten[name] = toN8NValue(rows)
	}
	return rewritten
}

// textClassifierToKilas renames the category rows' list. A classifier that
// may return several categories has no single-output equivalent here, so it
// is refused in the mapping table rather than quietly re-routed.
func textClassifierToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	converted := map[string]any{}
	if value, present := node.Parameters["inputText"]; present {
		converted["inputText"] = fromN8NValue(value)
	}
	if categories, present := node.Parameters["categories"]; present {
		converted["categories"] = fixedCollectionUnder(categories, "categories", "values", func(row map[string]any) map[string]any {
			copied := make(map[string]any, len(row))
			for key, value := range row {
				copied[key] = fromN8NValue(value)
			}
			return copied
		})
	}
	if options, present := node.Parameters["options"]; present {
		carried := map[string]any{}
		if collection, isCollection := options.(map[string]any); isCollection {
			if value, present := collection["systemPromptTemplate"]; present {
				carried["systemPromptTemplate"] = fromN8NValue(value)
			}
			// n8n's "Output on Extra 'Other' Branch" is this classifier's own
			// option, so the branch, and the edge on it, carry across.
			if fallback := stringParameter(collection, "fallback"); fallback == "other" {
				carried["fallback"] = fallback
			}
			if fix, present := collection["enableAutoFixing"]; present && fix == false {
				issues = append(issues, Unsupported{
					Severity: SeverityLossy, Field: "options.enableAutoFixing",
					Reason: "this classifier turned auto-fixing off; the schema repair loop is always available here, so a " +
						"repairable answer is repaired rather than failing the run",
				})
			}
			// multiClass is refuseMultiClassClassification's.
			issues = reportUnconsumedOptions(collection, map[string]bool{
				"systemPromptTemplate": true, "fallback": true, "enableAutoFixing": true, "multiClass": true,
			}, issues)
		}
		if len(carried) > 0 {
			converted["options"] = carried
		}
	}
	return converted, issues
}

// textClassifierToN8N writes the classifier back in n8n's spelling.
func textClassifierToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	if value, present := node.Parameters["inputText"]; present {
		parameters["inputText"] = toN8NValue(value)
	}
	if categories, present := node.Parameters["categories"]; present {
		parameters["categories"] = fixedCollectionToN8N(categories, "values", "categories")
	}
	var lossy []Lossy
	if options, present := node.Parameters["options"]; present {
		exported, left := ownOptionLeftOut(toN8NValue(options), "fallbackCategory",
			"an item that the model cannot classify goes to a category of this classifier; n8n's has no such choice")
		lossy = left
		// n8n's classifier has no "pick the closest category": its default,
		// Discard Item, is the nearest, and the report says so.
		if collection, isCollection := exported.(map[string]any); isCollection && collection["fallback"] == nodes.ClassifierFallbackClosest {
			collection = maps.Clone(collection)
			delete(collection, "fallback")
			exported = collection
			lossy = append(lossy, Lossy{
				Severity: SeverityLossy, Field: "options.fallback",
				Reason: "this classifier picks the closest category for a text that fits none; n8n has no such choice, " +
					"so it discards that item instead",
			})
		}
		parameters["options"] = exported
	}
	return parameters, lossy
}

// refuseMultiClassClassification refuses the one classifier shape with no
// equivalent: several true categories per text.
func refuseMultiClassClassification(node Node) string {
	options, _ := node.Parameters["options"].(map[string]any)
	if multi, _ := options["multiClass"].(bool); multi {
		return "this classifier was allowed to return several categories for one text. This server's classifier routes " +
			"each item to exactly one output, so running it as imported would drop every category after the first. " +
			"Split the step or drop the multi-class option before activating"
	}
	return ""
}

// chainRetrievalQaToKilas maps the question-and-answer chain. n8n's versions
// moved the question between `query` and a prompted `text`; whichever is set
// becomes the prompt. The retriever needs no parameter: a Vector Store
// Retriever imports as its own node, and its ai_retriever edge lands on the
// chain's retriever port. Any other retriever type imports as a placeholder,
// whose edge still lands there, so the chain is blocked by the placeholder
// rather than quietly answering without its documents.
func chainRetrievalQaToKilas(node Node) (map[string]any, []Unsupported) {
	converted := map[string]any{}
	issues := make([]Unsupported, 0)
	prompt := stringParameter(node.Parameters, "text")
	if prompt == "" {
		prompt = stringParameter(node.Parameters, "query")
	}
	if prompt != "" {
		converted["prompt"] = fromN8NValue(prompt)
	}
	if options, present := node.Parameters["options"]; present {
		if collection, isCollection := options.(map[string]any); isCollection {
			carried := map[string]any{}
			if value, present := collection["systemPromptTemplate"]; present {
				template, issue := legacyQaQuestionSlot(node, fromN8NValue(value))
				carried["systemPromptTemplate"] = template
				if issue != nil {
					issues = append(issues, *issue)
				}
			}
			if len(carried) > 0 {
				converted["options"] = carried
			}
			issues = reportUnconsumedOptions(collection, map[string]bool{"systemPromptTemplate": true}, issues)
		}
	}
	return converted, issues
}

// legacyQaQuestionSlot renames the question's slot in a template written for
// the chain's versions before 1.5, which spelled it {question}; n8n renames it
// to {input} when it runs one of those versions, once, at its first place.
// The rename is made here, in the template's own text and never inside an
// expression's code, so the chain fills the slot the version had in mind.
func legacyQaQuestionSlot(node Node, template any) (any, *Unsupported) {
	if node.TypeVersion == 0 || node.TypeVersion >= 1.5 {
		return template, nil
	}
	const legacy, current = "{question}", "{input}"
	if text, isText := template.(string); isText {
		return strings.Replace(text, legacy, current, 1), nil
	}
	marker, isMarker := template.(map[string]any)
	if !isMarker {
		return template, nil
	}
	text, _ := marker["value"].(string)
	renamed := false
	rewritten, err := expression.RewriteLiterals(text, func(literal string) string {
		if renamed || !strings.Contains(literal, legacy) {
			return literal
		}
		renamed = true
		return strings.Replace(literal, legacy, current, 1)
	})
	if err != nil {
		return template, &Unsupported{
			Severity: SeverityLossy, Field: "options.systemPromptTemplate",
			Reason: "this template's {question} placeholder could not be renamed to {input} because its expression does not " +
				"parse; fix the expression, then write {input} where the question goes",
		}
	}
	copied := make(map[string]any, len(marker))
	for key, value := range marker {
		copied[key] = value
	}
	copied["value"] = rewritten
	return copied, nil
}

// chainRetrievalQaToN8N writes the chain back with the newest version's key.
func chainRetrievalQaToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	if value, present := node.Parameters["prompt"]; present {
		parameters["query"] = toN8NValue(value)
	}
	options, lossy := ownOptionLeftOut(toN8NValue(node.Parameters["options"]), "contextField",
		"this chain reads its reference text from a field of the item; n8n's answers from a retriever alone, so connect one there")
	if options != nil {
		parameters["options"] = options
	}
	return parameters, lossy
}

// ownOptionLeftOut takes an option that n8n's node does not have out of what an
// export writes, with its line for the report.
func ownOptionLeftOut(written any, option, reason string) (any, []Lossy) {
	options, isCollection := written.(map[string]any)
	if !isCollection || options[option] == nil || options[option] == "" {
		return written, nil
	}
	options = maps.Clone(options)
	delete(options, option)
	return options, []Lossy{{Severity: SeverityLossy, Field: "options." + option, Reason: reason}}
}

// sentimentTargetVersion is where every n8n Sentiment Analysis lands: this
// server's version 2, which has one output per category as n8n's analyser
// does at 1 and 1.1 alike. Version 1 here is the older single-output shape
// only native workflows use.
var sentimentTargetVersion = workflow.V(2)

// sentimentImportVersion lands every n8n version on version 2. Keeping n8n's
// own 1 or 1.1 would resolve down to this server's version 1, whose single
// output cannot take the template's per-category wires.
func sentimentImportVersion(Node) workflow.TypeVersion {
	return sentimentTargetVersion
}

// sentimentExportVersion writes n8n's version 1. Both of n8n's versions read
// the same four options (categories, system prompt, detailed results and
// auto-fixing); 1.1 adds batching, which is on by default there and sends
// five items at a time in parallel, where this server analyses them one after
// another. Version 1 runs them in order, as this server does.
func sentimentExportVersion(workflow.Node) float64 {
	return 1
}

// sentimentAutoFixingKey is the option that turns the repair loop on. Its
// absence means off in n8n, whose code reads it as a plain truthy value, and
// on here, where the field defaults to true; each side writes it explicitly
// for the other.
const sentimentAutoFixingKey = "enableAutoFixing"

// sentimentAnalysisToKilas maps the analyser. The categories, the system
// prompt (whose {categories} both sides fill the same way), the detailed
// results and auto-fixing carry under their own names; the outputs follow
// from the categories, so n8n's output indexes land on the same categories.
// Auto-fixing absent is off in n8n, so it imports as false, explicitly.
func sentimentAnalysisToKilas(node Node) (map[string]any, []Unsupported) {
	converted := map[string]any{}
	issues := make([]Unsupported, 0)
	if value, present := node.Parameters["inputText"]; present {
		converted["inputText"] = fromN8NValue(value)
	}
	options, _ := node.Parameters["options"].(map[string]any)
	carried := map[string]any{}
	consumed := map[string]bool{}
	for _, key := range []string{"categories", "systemPromptTemplate", "includeDetailedResults", sentimentAutoFixingKey} {
		if value, present := options[key]; present {
			consumed[key] = true
			carried[key] = fromN8NValue(value)
		}
	}
	if _, present := carried[sentimentAutoFixingKey]; !present {
		carried[sentimentAutoFixingKey] = false
	}
	if batching, present := options["batching"]; present {
		consumed["batching"] = true
		if settings, isMap := batching.(map[string]any); batching != nil && (!isMap || len(settings) > 0) {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.batching",
				Reason: "this analyser ran its items in parallel batches, which this server does not implement. " +
					"The batching options were dropped and items run in order; each still goes to its own category",
			})
		}
	}
	converted["options"] = carried
	return converted, reportUnconsumedOptions(options, consumed, issues)
}

// sentimentAnalysisToN8N writes the analyser back. Version 2 goes out as it
// is. Version 1 has one output where n8n's has one per category, so its wires
// land on n8n's first category only; that is reported rather than hidden.
// Both repair an answer outside the categories unless auto-fixing is set off,
// so an absent option goes out as true, which is how n8n reads it as on.
func sentimentAnalysisToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	if value, present := node.Parameters["inputText"]; present {
		parameters["inputText"] = toN8NValue(value)
	}
	options, _ := node.Parameters["options"].(map[string]any)
	written := map[string]any{}
	if node.TypeVersion.Compare(sentimentTargetVersion) >= 0 {
		for key, value := range options {
			written[key] = toN8NValue(value)
		}
		if _, present := written[sentimentAutoFixingKey]; !present {
			written[sentimentAutoFixingKey] = true
		}
		parameters["options"] = written
		return parameters, nil
	}
	if template, present := options["systemPromptTemplate"]; present {
		written["systemPromptTemplate"] = toN8NValue(template)
	}
	written[sentimentAutoFixingKey] = true
	parameters["options"] = written
	return parameters, []Lossy{{
		NodeName: node.Name, Field: "outputs", Severity: SeverityLossy,
		Reason: "this is the version 1 analyser, with one output and its answer under output.sentiment. n8n's analyser " +
			"routes each item to one output per category and writes sentimentAnalysis.category, so the exported wires " +
			"leave from its first category (Positive) only. Wire the Neutral and Negative outputs in n8n, and read " +
			"sentimentAnalysis.category downstream",
	}}
}

// sentimentMaxCategories is the analyser's own ceiling on categories
// (nodes.MaxSentimentCategories), restated here because the adapter does not
// import the node package.
const sentimentMaxCategories = 16

// refuseUnbuildableSentimentCategories refuses categories this server cannot
// build outputs from. Each category is one output, so the list must be one
// fixed text of distinct, non-blank names within the ceiling: the analyser's
// own validation, stated at import so the report names the list rather than
// the wires that could not land.
func refuseUnbuildableSentimentCategories(node Node) string {
	options, _ := node.Parameters["options"].(map[string]any)
	value, present := options["categories"]
	if !present || value == nil {
		return ""
	}
	text, isText := value.(string)
	if !isText {
		return "this analyser's categories are not a comma-separated text, so its outputs cannot be built from them. " +
			"Set Sentiment categories to the categories, separated by commas, before activating"
	}
	if strings.HasPrefix(text, "=") {
		return "this analyser's categories are an expression, which this server's Sentiment Analysis cannot follow: " +
			"each category is one of its outputs. Set Sentiment categories to fixed text before activating"
	}
	entries := strings.Split(text, ",")
	if strings.TrimSpace(text) == "" {
		return "this analyser names no category. Set Sentiment categories, or remove the option to use Positive, Neutral, Negative"
	}
	if len(entries) > sentimentMaxCategories {
		return fmt.Sprintf("this analyser names %d categories; this server's Sentiment Analysis builds at most %d outputs. "+
			"Split the categories across two analysers before activating", len(entries), sentimentMaxCategories)
	}
	seen := map[string]bool{}
	for index, entry := range entries {
		name := strings.TrimSpace(entry)
		if name == "" {
			return fmt.Sprintf("this analyser's category %d is blank, which gives it an output no item can reach. "+
				"Remove the empty entry from Sentiment categories before activating", index+1)
		}
		if seen[strings.ToLower(name)] {
			return fmt.Sprintf("this analyser names the category %q twice, so an answer could not tell its outputs apart. "+
				"Name each category once before activating", name)
		}
		seen[strings.ToLower(name)] = true
	}
	return ""
}

// itemListParserToKilas maps n8n's Item List Output Parser onto the item-list
// schema source. n8n's parser splits a separator-separated answer and counts
// the parts; this server's asks the model for a JSON array of items, which is
// the same list read a different way — the count and the separator are the
// difference, and both are named rather than guessed at.
func itemListParserToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	converted := map[string]any{
		"schemaType": "itemList",
		"jsonSchema": `{"type":"string"}`,
		"maxRetries": float64(0),
	}
	if options, _ := node.Parameters["options"].(map[string]any); options != nil {
		if count, ok := options["numberOfItems"].(float64); ok && count > 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.numberOfItems",
				Reason: fmt.Sprintf("this parser demanded at least %v items. This server's item-list parser does not count "+
					"the parts; add a Limit or an If behind the chain if the count matters", count),
			})
		}
		if separator, ok := options["separator"].(string); ok && separator != "" && separator != "\\n" {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "options.separator",
				Reason: fmt.Sprintf("this parser split its answer on %q. This server's item-list parser asks the model for "+
					"a JSON array instead, so no separator applies", separator),
			})
		}
	}
	return converted, issues
}

// autofixParserToKilas maps the Auto-fixing Output Parser itself. The node
// wraps another parser and calls a model to repair its failures, and this
// server's parser carries that repair loop in its own retries — so the
// wrapper's own parameters are all superseded, and the splice in the import
// merges it into the parser it wrapped.
func autofixParserToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	if options, _ := node.Parameters["options"].(map[string]any); options != nil {
		if prompt, present := options["prompt"]; present && prompt != nil && prompt != "" {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options.prompt",
				Reason: "this auto-fixing parser carried its own repair prompt. This server's parser repairs with the schema's " +
					"own validation errors, so the custom prompt was not carried",
			})
		}
	}
	return map[string]any{}, issues
}

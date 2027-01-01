package n8n

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// From version 4 on, n8n reads the name of a JSON body row as a path: the rows
// `customer.name` and `items[0].id` build an object in the body and a list in
// it. From 4.3 on, a query name on two rows is a list. The rows here hold one
// value under the name as written, so both are imported as the JSON text a
// person would write for them, with each expression in its place.

// jsonMember is one place of that JSON: an object, a list or a row's value.
type jsonMember struct {
	names   []string
	members map[string]*jsonMember
	list    []*jsonMember
	isList  bool
	value   any
}

// No body that a person fills in row by row is deeper than this, or has more
// places in its lists. The names of one that is stay as they are written.
const (
	maximumPathSteps  = 32
	maximumListPlaces = 20_000
)

// namedRow is one row of a `{parameters: [{name, value}]}` list.
type namedRow struct {
	name  string
	value any
}

// namedRows reads the rows whose names are written out, in their order.
func namedRows(parameters map[string]any, key string) []namedRow {
	wrapper, _ := parameters[key].(map[string]any)
	entries, _ := wrapper["parameters"].([]any)
	rows := make([]namedRow, 0, len(entries))
	for _, entry := range entries {
		fields, _ := entry.(map[string]any)
		name, _ := constantOrMarker(fields["name"]).(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		rows = append(rows, namedRow{name, fromN8NValue(fields["value"])})
	}
	return rows
}

// httpNestedBody is the JSON body of rows whose names are paths, or nil where
// every name is a plain one.
func httpNestedBody(node Node) any {
	if node.TypeVersion < 4 {
		return nil
	}
	rows := namedRows(node.Parameters, "bodyParameters")
	nested, places := false, 0
	root := &jsonMember{}
	for _, row := range rows {
		path := memberPath(row.name)
		nested = nested || len(path) > 1
		for _, step := range path {
			if index, isIndex := step.(int); isIndex {
				places += index
			}
		}
		if len(path) > maximumPathSteps || places > maximumListPlaces {
			return nil
		}
		// A later row takes the place of what an earlier one put there.
		*root.at(path) = jsonMember{value: row.value}
	}
	if !nested {
		return nil
	}
	return root.parameter()
}

// httpRepeatedQuery is the JSON query of rows that use a name more than once,
// or nil where none does.
func httpRepeatedQuery(node Node) any {
	if node.TypeVersion < 4.3 {
		return nil
	}
	repeated := false
	root := &jsonMember{}
	for _, row := range namedRows(node.Parameters, "queryParameters") {
		if member, seen := root.members[row.name]; seen {
			if !member.isList {
				member.isList, member.list = true, []*jsonMember{{value: member.value}}
			}
			member.list = append(member.list, &jsonMember{value: row.value})
			repeated = true
			continue
		}
		root.at([]any{row.name}).value = row.value
	}
	if !repeated {
		return nil
	}
	return root.parameter()
}

// memberPath splits a name at its dots and brackets: an int is a place in a
// list. A name that is no path comes back whole.
func memberPath(name string) []any {
	path := []any{}
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '.' || r == '[' || r == ']' }) {
		part = strings.Trim(part, `"'`)
		// A list no one writes out by hand is a name that is a number.
		if index, err := strconv.Atoi(part); err == nil && index >= 0 && index < 100 && len(path) > 0 {
			path = append(path, index)
			continue
		}
		path = append(path, part)
	}
	if len(path) == 0 {
		return []any{name}
	}
	return path
}

// at is the member a path leads to, made on the way where it is missing.
func (member *jsonMember) at(path []any) *jsonMember {
	for _, step := range path {
		index, isIndex := step.(int)
		if isIndex && member.members == nil {
			member.isList = true
			for len(member.list) <= index {
				member.list = append(member.list, &jsonMember{})
			}
			member = member.list[index]
			continue
		}
		if isIndex {
			step = strconv.Itoa(index)
		}
		name := step.(string)
		next, present := member.members[name]
		if !present {
			if member.members == nil {
				member.members = map[string]*jsonMember{}
			}
			next = &jsonMember{}
			member.members[name] = next
			member.names = append(member.names, name)
		}
		member = next
	}
	return member
}

// parameter is the JSON as a parameter: an expression when a value is one.
func (member *jsonMember) parameter() any {
	computed := member.computed()
	text := &strings.Builder{}
	member.write(text, "", computed)
	if computed {
		return map[string]any{"mode": "expression", "value": text.String()}
	}
	return text.String()
}

func (member *jsonMember) computed() bool {
	for _, next := range member.list {
		if next.computed() {
			return true
		}
	}
	for _, next := range member.members {
		if next.computed() {
			return true
		}
	}
	_, isExpression := markerTemplate(member.value)
	return isExpression
}

func (member *jsonMember) write(text *strings.Builder, indent string, computed bool) {
	inner := indent + "  "
	switch {
	case member.members != nil:
		text.WriteString("{")
		for index, name := range member.names {
			if index > 0 {
				text.WriteString(",")
			}
			text.WriteString("\n" + inner + jsonLiteral(name, computed) + ": ")
			member.members[name].write(text, inner, computed)
		}
		text.WriteString("\n" + indent + "}")
	case member.isList:
		text.WriteString("[")
		for index, next := range member.list {
			if index > 0 {
				text.WriteString(",")
			}
			text.WriteString("\n" + inner)
			next.write(text, inner, computed)
		}
		text.WriteString("\n" + indent + "]")
	default:
		if template, isExpression := markerTemplate(member.value); isExpression {
			text.WriteString(jsonOfTemplate(template))
			return
		}
		text.WriteString(jsonLiteral(member.value, computed))
	}
}

// markerTemplate is the template of an expression parameter.
func markerTemplate(value any) (string, bool) {
	marker, _ := value.(map[string]any)
	template, isText := marker["value"].(string)
	return template, isText && marker["mode"] == "expression"
}

// jsonLiteral is a fixed value as JSON, in text that is a template or not. A
// fixed `{{` must not start an expression there.
func jsonLiteral(value any, inTemplate bool) string {
	text := &strings.Builder{}
	encoder := json.NewEncoder(text)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(value) != nil {
		return "null"
	}
	encoded := strings.TrimSuffix(text.String(), "\n")
	if inTemplate {
		encoded = strings.ReplaceAll(encoded, "{{", `\u007b\u007b`)
	}
	return encoded
}

// jsonOfTemplate is a template whose result is a JSON value: a lone expression
// keeps its type, and one inside text is a part of that text.
func jsonOfTemplate(template string) string {
	runs, err := expression.Runs(template)
	if err != nil {
		return jsonLiteral(template, true)
	}
	if len(runs) == 1 && runs[0].IsExpression {
		return "{{ JSON.stringify((" + strings.TrimSpace(runs[0].Text) + ") ?? null) }}"
	}
	text := &strings.Builder{}
	text.WriteString(`"`)
	for _, run := range runs {
		if run.IsExpression {
			text.WriteString("{{ JSON.stringify(String((" + strings.TrimSpace(run.Text) + ") ?? '')).slice(1, -1) }}")
			continue
		}
		quoted := jsonLiteral(run.Text, true)
		text.WriteString(quoted[1 : len(quoted)-1])
	}
	text.WriteString(`"`)
	return text.String()
}

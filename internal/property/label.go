package property

import (
	"fmt"
	"strings"
)

// LabelSeparator joins the steps of a parameter label, as the editor's
// breadcrumb does.
const LabelSeparator = " → "

// ParameterLabel names a place in a node's stored parameters the way the
// editor labels it, for a message a person reads: `Fields to Set → x` for the
// value of the Set node's row named x, rather than the stored path
// `assignments.assignments[0].value`.
//
// The path is the parameter's key followed by the keys and list positions
// below it, as the parameters are stored. Each step is named by what the
// definition declares there: a property or a field by its label, a row by
// the name it carries (an assignment, a key/value pair, a mapped column) or
// else by its position, counted from 1, and a fixed collection's group by its
// label where the collection has more than one group. A step the definition
// does not describe, such as the inside of a JSON value, is not named. Empty
// means the path's first key is no property this node declares, and the
// caller keeps the stored path.
//
// Several properties may share a key under different visibility rules, as in
// n8n, so the one shown for these parameters is the one named.
func ParameterLabel(properties []PropertyDefinition, parameters map[string]any, typeVersion string, path []any) string {
	if len(path) == 0 {
		return ""
	}
	key, ok := path[0].(string)
	if !ok {
		return ""
	}
	declared, found := shownProperty(properties, parameters, typeVersion, key)
	if !found {
		return ""
	}
	steps := []string{labelOf(declared)}
	steps = append(steps, nestedLabel(declared, parameters[key], path[1:])...)
	return strings.Join(steps, LabelSeparator)
}

// shownProperty is the property with this key that the parameters show, or
// the first with the key when none is shown: a hidden field still has a name,
// and the stored value says the author filled it in.
func shownProperty(properties []PropertyDefinition, parameters map[string]any, typeVersion, key string) (PropertyDefinition, bool) {
	filled := WithDefaults(properties, parameters)
	var first *PropertyDefinition
	for index := range properties {
		candidate := properties[index]
		if candidate.Key != key {
			continue
		}
		if VisibleProperty(candidate, filled, typeVersion) {
			return candidate, true
		}
		if first == nil {
			first = &properties[index]
		}
	}
	if first == nil {
		return PropertyDefinition{}, false
	}
	return *first, true
}

func labelOf(declared PropertyDefinition) string {
	if strings.TrimSpace(declared.Label) != "" {
		return declared.Label
	}
	return declared.Key
}

// nestedLabel names the steps of path below a property holding value.
func nestedLabel(declared PropertyDefinition, value any, path []any) []string {
	if len(path) == 0 {
		return nil
	}
	multiple := declared.TypeOptions != nil && declared.TypeOptions.MultipleValues
	switch declared.Kind {
	case KindCollection:
		if multiple {
			return rowLabel(declared.Fields, value, path)
		}
		return fieldLabel(declared.Fields, value, path)
	case KindFixedCollection:
		groupKey, ok := path[0].(string)
		if !ok {
			return nil
		}
		group, found := findGroup(declared.Groups, groupKey)
		if !found {
			return nil
		}
		// A group is named only where there is a choice of groups: a lone
		// group's label ("Part" under "Form parts") is the property's again.
		var steps []string
		if len(declared.Groups) > 1 && strings.TrimSpace(group.Label) != "" &&
			!strings.EqualFold(strings.TrimSpace(group.Label), strings.TrimSpace(labelOf(declared))) {
			steps = append(steps, group.Label)
		}
		inner := mapValue(value)[groupKey]
		if _, list := inner.([]any); list {
			return append(steps, rowLabel(group.Fields, inner, path[1:])...)
		}
		return append(steps, fieldLabel(group.Fields, inner, path[1:])...)
	case KindAssignmentCollection:
		// Stored as {"assignments": [{name, type, value}, …]}.
		if key, ok := path[0].(string); !ok || key != "assignments" {
			return nil
		}
		return rowLabel(nil, mapValue(value)["assignments"], path[1:])
	case KindKeyValue:
		// Stored as an object of name → value: the name is the row.
		if name, ok := path[0].(string); ok {
			return []string{name}
		}
		return nil
	case KindResourceMapper:
		// Stored as {"mappingMode", "value": {column → value}}.
		if key, ok := path[0].(string); ok && key == "value" && len(path) > 1 {
			if column, ok := path[1].(string); ok {
				return []string{column}
			}
		}
		return nil
	case KindConditions:
		// A filter's rows are its conditions, which carry no name.
		if key, ok := path[0].(string); ok && key == "conditions" && len(path) > 1 {
			if index, ok := path[1].(int); ok {
				return []string{fmt.Sprintf("condition %d", index+1)}
			}
		}
		return nil
	default:
		return nil
	}
}

// fieldLabel names a field of an object holding value, and what is below it.
// An empty path names nothing: the place is the object itself, as when a
// group's whole value is one expression.
func fieldLabel(fields []PropertyDefinition, value any, path []any) []string {
	if len(path) == 0 {
		return nil
	}
	key, ok := path[0].(string)
	if !ok {
		return nil
	}
	object := mapValue(value)
	for _, field := range fields {
		if field.Key == key {
			return append([]string{labelOf(field)}, nestedLabel(field, object[key], path[1:])...)
		}
	}
	return nil
}

// rowLabel names one row of a list and the field within it.
//
// A row is named by the name it carries, which is what the author typed and
// what they will look for: the Set node's row `x`, a header `Authorization`.
// The row's own value field is then not named again — `Fields to Set → x` is
// the value of x. A row without a name is named by its position. An empty
// path names nothing: the place is the whole list, as when an imported
// `=…` makes the list one expression.
func rowLabel(fields []PropertyDefinition, value any, path []any) []string {
	if len(path) == 0 {
		return nil
	}
	index, ok := path[0].(int)
	if !ok {
		return nil
	}
	rows, _ := value.([]any)
	var row map[string]any
	if index >= 0 && index < len(rows) {
		row = mapValue(rows[index])
	}
	name, _ := row["name"].(string)
	if strings.TrimSpace(name) == "" {
		steps := []string{fmt.Sprintf("row %d", index+1)}
		if len(path) > 1 {
			steps = append(steps, fieldLabel(fields, row, path[1:])...)
		}
		return steps
	}
	if len(path) > 1 {
		if field, ok := path[1].(string); ok && field != "value" {
			if named := fieldLabel(fields, row, path[1:]); len(named) > 0 {
				return append([]string{name}, named...)
			}
			return []string{name, field}
		}
	}
	return []string{name}
}

func findGroup(groups []PropertyGroup, key string) (PropertyGroup, bool) {
	for _, group := range groups {
		if group.Key == key {
			return group, true
		}
	}
	return PropertyGroup{}, false
}

func mapValue(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}
